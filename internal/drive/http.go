package drive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/webdav"
)

type trackedBody struct {
	io.ReadCloser
	expected, n int64
	eof         bool
	err         error
	beforeRead  func()
}

func (b *trackedBody) Read(p []byte) (int, error) {
	if b.beforeRead != nil {
		b.beforeRead()
	}
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	if err == io.EOF {
		b.eof = true
	} else if err != nil {
		b.err = err
	}
	return n, err
}
func (b *trackedBody) complete() bool {
	if b.err != nil {
		return false
	}
	if b.expected >= 0 {
		return b.n == b.expected
	}
	return b.eof
}

type Handler struct {
	FS           *FS
	Prefix, Host string
	dav          *webdav.Handler
	mu           sync.Mutex
	active       map[string]bool
}

func NewHandler(storage Storage, props, prefix, host string) *Handler {
	f := NewFS(storage, props)
	h := &Handler{FS: f, Prefix: strings.TrimSuffix(prefix, "/"), Host: host, active: map[string]bool{}}
	h.dav = &webdav.Handler{Prefix: h.Prefix, FileSystem: f, LockSystem: webdav.NewMemLS()}
	h.dav.Logger = func(r *http.Request, err error) {
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
			log.Printf("webdav %s %s: %v", r.Method, strings.TrimPrefix(r.URL.Path, h.Prefix), err)
		}
	}
	return h
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("PHONEDRIVE_TRACE") == "1" {
		started := time.Now()
		log.Printf("request %s %s length=%d encoding=%v expect=%q", r.Method, strings.TrimPrefix(r.URL.Path, h.Prefix), r.ContentLength, r.TransferEncoding, r.Header.Get("Expect"))
		defer func() {
			log.Printf("finished %s %s after %s", r.Method, strings.TrimPrefix(r.URL.Path, h.Prefix), time.Since(started))
		}()
	}
	if os.Getenv("PHONEDRIVE_TRACE") == "1" && r.Method == "PROPFIND" {
		b, err := io.ReadAll(io.LimitReader(r.Body, 1024*1024))
		if err != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		log.Printf("PROPFIND %s depth=%q body=%s", strings.TrimPrefix(r.URL.Path, h.Prefix), r.Header.Get("Depth"), b)
	}
	// The service only listens on loopback. Require the exact host and a random
	// 256-bit path as well; browser origins cannot call the file operations.
	if r.Host != h.Host || r.Header.Get("Origin") != "" || (r.URL.Path != h.Prefix && !strings.HasPrefix(r.URL.Path, h.Prefix+"/")) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	n, err := cleanName(strings.TrimPrefix(r.URL.Path, h.Prefix))
	if err != nil {
		http.Error(w, "Invalid path", 403)
		return
	}
	if r.Method == "PROPFIND" && r.Header.Get("Depth") != "0" && r.Header.Get("Depth") != "1" {
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(403)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><d:error xmlns:d="DAV:"><d:propfind-finite-depth/></d:error>`)
		return
	}
	o := &operation{method: r.Method}
	if r.Method == "PUT" {
		if n == "/" {
			http.Error(w, "Cannot replace storage root", 403)
			return
		}
		controller := http.NewResponseController(w)
		o.body = &trackedBody{ReadCloser: r.Body, expected: r.ContentLength, beforeRead: func() { _ = controller.SetReadDeadline(time.Now().Add(60 * time.Second)) }}
		r.Body = o.body
		if !h.preconditions(w, r, n) {
			return
		}
	} else if r.Method == "PROPFIND" || r.Method == "PROPPATCH" || r.Method == "LOCK" {
		r.Body = http.MaxBytesReader(w, r.Body, 1024*1024)
	}
	if r.Method == "MOVE" || r.Method == "COPY" {
		if r.Header.Get("Overwrite") == "" {
			r.Header.Set("Overwrite", "T")
		}
		d, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || d.Host != r.Host || d.Scheme != "http" || d.RawQuery != "" || d.Fragment != "" || !strings.HasPrefix(d.Path, h.Prefix+"/") {
			http.Error(w, "Invalid destination", 400)
			return
		}
		o.destination, err = cleanName(strings.TrimPrefix(d.Path, h.Prefix))
		if err != nil || n == "/" || o.destination == "/" || n == o.destination || strings.HasPrefix(o.destination, n+"/") {
			http.Error(w, "Invalid destination", 403)
			return
		}
	}
	// Finder interleaves streaming PUTs, AppleDouble files and metadata calls.
	// A volume-wide queue deadlocks that sequence. Reserve only conflicting
	// content paths, and reject conflicts promptly instead of waiting on a PUT.
	var paths []string
	switch r.Method {
	case "PUT", "DELETE", "MKCOL":
		paths = []string{n}
	case "MOVE":
		paths = []string{n, o.destination}
	case "COPY":
		paths = []string{o.destination}
	}
	if len(paths) > 0 {
		release, ok := h.reserve(paths)
		if !ok {
			http.Error(w, "Resource busy", 423)
			return
		}
		defer release()
	}
	if r.Method == "COPY" {
		h.copy(w, r, o)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), requestKey{}, o))
	h.dav.ServeHTTP(w, r)
}

func (h *Handler) reserve(paths []string) (func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range paths {
		for a := range h.active {
			if p == a || p == "/" || a == "/" || strings.HasPrefix(p, a+"/") || strings.HasPrefix(a, p+"/") {
				return nil, false
			}
		}
	}
	for _, p := range paths {
		h.active[p] = true
	}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, p := range paths {
			delete(h.active, p)
		}
	}, true
}
func (h *Handler) preconditions(w http.ResponseWriter, r *http.Request, name string) bool {
	i, err := h.FS.Storage.Stat(r.Context(), name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "Storage unavailable", 503)
		return false
	}
	exists := err == nil
	etag := ""
	if exists {
		etag = fmt.Sprintf(`"%x%x"`, i.ModTime().UnixNano(), i.Size())
	}
	if v := r.Header.Get("If-None-Match"); v != "" && exists && (v == "*" || v == etag) {
		w.WriteHeader(412)
		return false
	}
	if v := r.Header.Get("If-Match"); v != "" && (!exists || (v != "*" && v != etag)) {
		w.WriteHeader(412)
		return false
	}
	return true
}

type responseBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *responseBuffer) Header() http.Header { return b.header }
func (b *responseBuffer) WriteHeader(n int) {
	if b.status == 0 {
		b.status = n
	}
}
func (b *responseBuffer) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = 200
	}
	return b.body.Write(p)
}
func (h *Handler) copy(w http.ResponseWriter, r *http.Request, o *operation) {
	_, err := h.FS.Storage.Stat(r.Context(), o.destination)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "Storage unavailable", 503)
		return
	}
	if existed && r.Header.Get("Overwrite") == "F" {
		w.WriteHeader(412)
		return
	}
	o.stage = path.Join(path.Dir(o.destination), tempPrefix+randomID())
	h.FS.mark(o.stage, true)
	defer h.FS.mark(o.stage, false)
	r = r.WithContext(context.WithValue(r.Context(), requestKey{}, o))
	b := &responseBuffer{header: make(http.Header)}
	h.dav.ServeHTTP(b, r)
	if b.status >= 200 && b.status < 300 {
		err = h.FS.Storage.Rename(r.Context(), o.stage, o.destination)
		if err == nil {
			h.FS.Props.Move(o.stage, o.destination)
			if existed {
				b.status = 204
			}
		}
	}
	if err != nil || b.status < 200 || b.status >= 300 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = h.FS.Storage.Remove(ctx, o.stage)
		cancel()
		h.FS.Props.Remove(o.stage)
	}
	if err != nil {
		log.Printf("copy commit failed: %v", err)
		http.Error(w, "Copy failed; previous destination preserved", 500)
		return
	}
	for k, v := range b.header {
		w.Header()[k] = v
	}
	if b.status == 0 {
		b.status = 500
	}
	w.WriteHeader(b.status)
	_, _ = w.Write(b.body.Bytes())
}
