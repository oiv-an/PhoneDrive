package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fake storage uses real local files and can inject failures at the same
// boundaries as a cable disconnect, failed remote write, or failed rename.
type diskStorage struct {
	root                  string
	failWrite, failRename bool
	truncate              string
}

func (s *diskStorage) p(n string) string {
	return filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(n, "/")))
}
func (s *diskStorage) Stat(_ context.Context, n string) (fs.FileInfo, error) { return os.Stat(s.p(n)) }
func (s *diskStorage) List(_ context.Context, n string) ([]fs.FileInfo, error) {
	a, e := os.ReadDir(s.p(n))
	if e != nil {
		return nil, e
	}
	out := make([]fs.FileInfo, 0, len(a))
	for _, d := range a {
		i, e := d.Info()
		if e != nil {
			return nil, e
		}
		out = append(out, i)
	}
	return out, nil
}

type limitedCloser struct {
	io.Reader
	io.Closer
}

func (s *diskStorage) Read(_ context.Context, n string) (io.ReadCloser, error) {
	f, e := os.Open(s.p(n))
	if e != nil {
		return nil, e
	}
	if n == s.truncate {
		return limitedCloser{io.LimitReader(f, 2), f}, nil
	}
	return f, nil
}
func (s *diskStorage) Write(_ context.Context, n string, r io.Reader, _ time.Time) error {
	f, e := os.Create(s.p(n))
	if e != nil {
		return e
	}
	_, e = io.Copy(f, r)
	ce := f.Close()
	if e != nil {
		return e
	}
	if s.failWrite {
		return errors.New("simulated cable disconnect")
	}
	return ce
}
func (s *diskStorage) Mkdir(_ context.Context, n string) error  { return os.Mkdir(s.p(n), 0700) }
func (s *diskStorage) Remove(_ context.Context, n string) error { return os.RemoveAll(s.p(n)) }
func (s *diskStorage) Rename(_ context.Context, a, b string) error {
	if s.failRename {
		return errors.New("simulated rename failure")
	}
	i, e := os.Stat(s.p(b))
	if e == nil && i.IsDir() {
		backup := s.p(b) + ".backup"
		if e = os.Rename(s.p(b), backup); e != nil {
			return e
		}
		if e = os.Rename(s.p(a), s.p(b)); e != nil {
			_ = os.Rename(backup, s.p(b))
			return e
		}
		return os.RemoveAll(backup)
	}
	return os.Rename(s.p(a), s.p(b))
}
func testHandler(t *testing.T) (*Handler, *diskStorage) {
	t.Helper()
	s := &diskStorage{root: t.TempDir()}
	return NewHandler(s, "", "/secret", "localhost:1234"), s
}
func request(h *Handler, method, name, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:1234/secret"+name, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func content(t *testing.T, s *diskStorage, name string) string {
	t.Helper()
	b, e := os.ReadFile(s.p(name))
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func put(t *testing.T, h *Handler, name, body string) {
	t.Helper()
	r := request(h, "PUT", name, body, nil)
	if r.Code != 201 {
		t.Fatalf("PUT: %d %s", r.Code, r.Body.String())
	}
}
func noTemps(t *testing.T, s *diskStorage) {
	t.Helper()
	_ = filepath.WalkDir(s.root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			t.Fatal(e)
		}
		if strings.HasPrefix(d.Name(), tempPrefix) {
			t.Errorf("leftover temporary file: %s", p)
		}
		return nil
	})
}

func TestFileRoundTripAndRange(t *testing.T) {
	h, s := testHandler(t)
	name := "/Русский%20файл%20%27%24%28x%29%20%26.txt"
	put(t, h, name, "0123456789 Привет\n")
	r := request(h, "GET", name, "", nil)
	if r.Code != 200 || r.Body.String() != "0123456789 Привет\n" {
		t.Fatalf("GET: %d %q", r.Code, r.Body.String())
	}
	r = request(h, "GET", name, "", map[string]string{"Range": "bytes=3-6"})
	if r.Code != 206 || r.Body.String() != "3456" {
		t.Fatalf("range: %d %q", r.Code, r.Body.String())
	}
	r = request(h, "HEAD", name, "", nil)
	if r.Code != 200 || r.Body.Len() != 0 {
		t.Fatalf("HEAD: %d %s", r.Code, r.Body.String())
	}
	noTemps(t, s)
}
func TestZeroByteFile(t *testing.T) {
	h, s := testHandler(t)
	put(t, h, "/empty", "")
	if content(t, s, "/empty") != "" {
		t.Fatal("not empty")
	}
}
func TestIncompletePutPreservesExistingFile(t *testing.T) {
	h, s := testHandler(t)
	put(t, h, "/existing.txt", "original")
	r := httptest.NewRequest("PUT", "http://localhost:1234/secret/existing.txt", strings.NewReader("partial"))
	r.ContentLength = 999
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code < 400 {
		t.Fatalf("incomplete write reported success: %d", w.Code)
	}
	if content(t, s, "/existing.txt") != "original" {
		t.Fatal("original overwritten")
	}
	noTemps(t, s)
}
func TestFailedRemoteWritePreservesExistingFile(t *testing.T) {
	for _, failure := range []string{"write", "rename"} {
		t.Run(failure, func(t *testing.T) {
			h, s := testHandler(t)
			put(t, h, "/existing", "original")
			s.failWrite = failure == "write"
			s.failRename = failure == "rename"
			r := request(h, "PUT", "/existing", "replacement", nil)
			if r.Code < 400 {
				t.Fatalf("reported success: %d", r.Code)
			}
			if content(t, s, "/existing") != "original" {
				t.Fatal("original overwritten")
			}
			noTemps(t, s)
		})
	}
}
func TestCancelledPutPreservesExistingFile(t *testing.T) {
	h, s := testHandler(t)
	put(t, h, "/existing", "original")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("PUT", "http://localhost:1234/secret/existing", strings.NewReader("bad")).WithContext(ctx)
	h.ServeHTTP(httptest.NewRecorder(), r)
	if content(t, s, "/existing") != "original" {
		t.Fatal("original overwritten")
	}
	noTemps(t, s)
}
func TestCopyAndMoveAreTransactional(t *testing.T) {
	for _, method := range []string{"COPY", "MOVE"} {
		t.Run(method, func(t *testing.T) {
			h, s := testHandler(t)
			put(t, h, "/source", "new")
			put(t, h, "/destination", "old")
			s.failRename = true
			r := request(h, method, "/source", "", map[string]string{"Destination": "http://localhost:1234/secret/destination"})
			if r.Code < 400 {
				t.Fatalf("expected failure: %d", r.Code)
			}
			if content(t, s, "/destination") != "old" {
				t.Fatal("destination lost")
			}
			if content(t, s, "/source") != "new" {
				t.Fatal("source lost")
			}
			noTemps(t, s)
			s.failRename = false
			r = request(h, method, "/source", "", map[string]string{"Destination": "http://localhost:1234/secret/destination"})
			if r.Code < 200 || r.Code >= 300 {
				t.Fatalf("%s failed: %d %s", method, r.Code, r.Body.String())
			}
			if content(t, s, "/destination") != "new" {
				t.Fatal("wrong destination")
			}
		})
	}
}
func TestFailedDirectoryCopyPreservesEntireDestination(t *testing.T) {
	h, s := testHandler(t)
	for _, n := range []string{"/source", "/destination"} {
		if r := request(h, "MKCOL", n, "", nil); r.Code != 201 {
			t.Fatal(r.Code)
		}
	}
	put(t, h, "/source/a", "first")
	put(t, h, "/source/b", "second")
	put(t, h, "/destination/original", "keep")
	s.truncate = "/source/b"
	r := request(h, "COPY", "/source", "", map[string]string{"Destination": "http://localhost:1234/secret/destination"})
	if r.Code < 400 {
		t.Fatalf("reported success: %d", r.Code)
	}
	if content(t, s, "/destination/original") != "keep" {
		t.Fatal("destination lost")
	}
	if _, e := os.Stat(s.p("/destination/a")); !errors.Is(e, fs.ErrNotExist) {
		t.Fatal("partial copy became visible")
	}
	noTemps(t, s)
}
func TestLocksPreconditionsAndProperties(t *testing.T) {
	h, _ := testHandler(t)
	put(t, h, "/file", "content")
	r := request(h, "LOCK", "/file", `<d:lockinfo xmlns:d="DAV:"><d:lockscope><d:exclusive/></d:lockscope><d:locktype><d:write/></d:locktype></d:lockinfo>`, nil)
	if r.Code != 200 {
		t.Fatalf("LOCK: %d %s", r.Code, r.Body.String())
	}
	token := r.Header().Get("Lock-Token")
	if r = request(h, "PUT", "/file", "fail", nil); r.Code != 423 {
		t.Fatalf("unlocked write: %d", r.Code)
	}
	if r = request(h, "PUT", "/file", "success", map[string]string{"If": "(" + token + ")"}); r.Code != 201 {
		t.Fatalf("locked write: %d %s", r.Code, r.Body.String())
	}
	if r = request(h, "UNLOCK", "/file", "", map[string]string{"Lock-Token": token}); r.Code != 204 {
		t.Fatal(r.Code)
	}
	if r = request(h, "PUT", "/file", "bad", map[string]string{"If-None-Match": "*"}); r.Code != 412 {
		t.Fatal(r.Code)
	}
	r = request(h, "PROPPATCH", "/file", `<d:propertyupdate xmlns:d="DAV:" xmlns:m="urn:schemas-microsoft-com:"><d:set><d:prop><m:Win32CreationTime>2026-09-13T00:00:00Z</m:Win32CreationTime></d:prop></d:set></d:propertyupdate>`, nil)
	if r.Code != 207 {
		t.Fatalf("PROPPATCH: %d %s", r.Code, r.Body.String())
	}
	r = request(h, "PROPFIND", "/file", `<d:propfind xmlns:d="DAV:" xmlns:m="urn:schemas-microsoft-com:"><d:prop><m:Win32CreationTime/></d:prop></d:propfind>`, map[string]string{"Depth": "0"})
	if r.Code != 207 || !strings.Contains(r.Body.String(), "2026-09-13") {
		t.Fatalf("properties: %d %s", r.Code, r.Body.String())
	}
}
func TestConfinementAndOrigin(t *testing.T) {
	h, _ := testHandler(t)
	for _, u := range []string{"http://localhost:1234/secret/../escape", "http://localhost:1234/secret/%2e%2e/escape", "http://localhost:1234/wrong/file", "http://evil.example/secret/file"} {
		r := httptest.NewRequest("PUT", u, strings.NewReader("no"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code < 400 {
			t.Errorf("allowed %s: %d", u, w.Code)
		}
	}
	if r := request(h, "PUT", "/file", "no", map[string]string{"Origin": "https://example.com"}); r.Code < 400 {
		t.Fatal("browser write allowed")
	}
	if r := request(h, "DELETE", "/", "", nil); r.Code < 400 {
		t.Fatal("root deletion allowed")
	}
	put(t, h, "/source", "x")
	if r := request(h, "COPY", "/source", "", map[string]string{"Destination": "http://elsewhere/secret/dest"}); r.Code < 400 {
		t.Fatal("cross-host destination allowed")
	}
}
func TestDirectoryEnumerationStopsAtEnd(t *testing.T) {
	h, _ := testHandler(t)
	put(t, h, "/a", "a")
	put(t, h, "/b", "b")
	f, e := h.FS.OpenFile(context.Background(), "/", os.O_RDONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	a, e := f.Readdir(1)
	if e != nil || len(a) != 1 {
		t.Fatal(a, e)
	}
	a, e = f.Readdir(-1)
	if e != nil || len(a) != 1 {
		t.Fatal(a, e)
	}
	a, e = f.Readdir(1)
	if e != io.EOF || len(a) != 0 {
		t.Fatal(a, e)
	}
}

var _ http.Handler = (*Handler)(nil)

func TestIndependentUploadDoesNotWaitForStreamingPut(t *testing.T) {
	h, s := testHandler(t)
	reader, writer := io.Pipe()
	first := httptest.NewRequest("PUT", "http://localhost:1234/secret/main-file", reader)
	first.ContentLength = -1
	result := make(chan int, 1)
	go func() { w := httptest.NewRecorder(); h.ServeHTTP(w, first); result <- w.Code }()
	// Wait until the first PUT is streaming, as macOS does before creating
	// AppleDouble metadata. The second path must finish before the first EOF.
	deadline := time.Now().Add(time.Second)
	for {
		h.mu.Lock()
		active := h.active["/main-file"]
		h.mu.Unlock()
		if active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upload did not start")
		}
		time.Sleep(time.Millisecond)
	}
	second := make(chan int, 1)
	go func() { second <- request(h, "PUT", "/._main-file", "metadata", nil).Code }()
	select {
	case status := <-second:
		if status != 201 {
			t.Fatalf("metadata PUT: %d", status)
		}
	case <-time.After(time.Second):
		writer.CloseWithError(errors.New("test stopped blocked upload"))
		t.Fatal("independent upload deadlocked")
	}
	if _, e := writer.Write([]byte("contents")); e != nil {
		t.Fatal(e)
	}
	writer.Close()
	if status := <-result; status != 201 {
		t.Fatal(status)
	}
	if content(t, s, "/main-file") != "contents" || content(t, s, "/._main-file") != "metadata" {
		t.Fatal("incomplete writes")
	}
}
