package drive

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"phonedrive/internal/adb"

	"golang.org/x/net/webdav"
)

const tempPrefix = ".phonedrive-upload-"

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type requestKey struct{}
type operation struct {
	method, destination, stage string
	body                       *trackedBody
	err                        error
}

func opFrom(ctx context.Context) *operation { o, _ := ctx.Value(requestKey{}).(*operation); return o }

type FS struct {
	Storage Storage
	Props   *Properties
	// Label is the volume name shown next to transfers in the user interface.
	Label string
	// Only currently active uploads are hidden. A leftover from a disconnected
	// transfer stays visible, so users can recover or remove it themselves.
	mu     sync.Mutex
	active map[string]bool
}

func NewFS(s Storage, props string) *FS {
	return &FS{Storage: s, Props: NewProperties(props), active: map[string]bool{}}
}
func (f *FS) mapName(ctx context.Context, name string) (string, error) {
	n, err := cleanName(name)
	if err != nil {
		return "", err
	}
	if o := opFrom(ctx); o != nil && o.stage != "" && (n == o.destination || strings.HasPrefix(n, o.destination+"/")) {
		n = o.stage + strings.TrimPrefix(n, o.destination)
	}
	return n, nil
}
func (f *FS) mark(name string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if on {
		f.active[name] = true
	} else {
		delete(f.active, name)
	}
}
func (f *FS) hidden(name string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.active[name] }
func (f *FS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	n, err := f.mapName(ctx, name)
	if err != nil {
		return nil, err
	}
	return f.Storage.Stat(ctx, n)
}
func (f *FS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	n, err := f.mapName(ctx, name)
	if err != nil {
		return err
	}
	if n == "/" {
		return fs.ErrExist
	}
	return f.Storage.Mkdir(ctx, n)
}
func (f *FS) RemoveAll(ctx context.Context, name string) error {
	n, err := f.mapName(ctx, name)
	if err != nil {
		return err
	}
	if n == "/" {
		return fs.ErrPermission
	}
	// The WebDAV handler normally deletes the target before MOVE. Defer that
	// replacement to Storage.Rename so a failed move preserves the old file.
	if o := opFrom(ctx); o != nil && o.method == "MOVE" && n == o.destination {
		return nil
	}
	if err = f.Storage.Remove(ctx, n); err == nil {
		f.Props.Remove(n)
	}
	return err
}
func (f *FS) Rename(ctx context.Context, oldName, newName string) error {
	a, err := f.mapName(ctx, oldName)
	if err != nil {
		return err
	}
	b, err := f.mapName(ctx, newName)
	if err != nil {
		return err
	}
	if a == "/" || b == "/" {
		return fs.ErrPermission
	}
	if err = f.Storage.Rename(ctx, a, b); err == nil {
		f.Props.Move(a, b)
	}
	return err
}
func (f *FS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	n, err := f.mapName(ctx, name)
	if err != nil {
		return nil, err
	}
	writable := flag&(os.O_WRONLY|os.O_RDWR) != 0
	info, statErr := f.Storage.Stat(ctx, n)
	if statErr != nil && (!errors.Is(statErr, fs.ErrNotExist) || flag&os.O_CREATE == 0) {
		return nil, statErr
	}
	if statErr == nil && flag&os.O_EXCL != 0 && flag&os.O_CREATE != 0 {
		return nil, fs.ErrExist
	}
	display, _ := cleanName(name)
	file := &File{fs: f, ctx: ctx, name: n, info: info, display: display}
	if !writable {
		return file, nil
	}
	// PROPPATCH opens an existing resource O_RDWR to update its properties.
	// It must not truncate or upload the contents (including for directories).
	if flag&os.O_TRUNC == 0 && info != nil {
		return file, nil
	}
	if n == "/" || (info != nil && info.IsDir()) {
		return nil, fs.ErrPermission
	}
	p, err := f.Storage.Stat(ctx, path.Dir(n))
	if err != nil {
		return nil, err
	}
	if !p.IsDir() {
		return nil, fs.ErrNotExist
	}
	file.info = adb.Info{FileName: path.Base(n), Bits: 0666, Modified: time.Now()}
	file.temp = path.Join(path.Dir(n), tempPrefix+randomID())
	f.mark(file.temp, true)
	total := int64(-1)
	if o := opFrom(ctx); o != nil && o.body != nil {
		total = o.body.expected
	}
	file.transfer = Transfers.Begin(f.Label, display, true, total)
	file.tracked = true
	reader, writer := io.Pipe()
	file.writer = writer
	file.result = make(chan error, 1)
	go func() {
		err := f.Storage.Write(ctx, file.temp, reader, file.info.ModTime())
		_ = reader.CloseWithError(err)
		file.result <- err
	}()
	return file, nil
}

type File struct {
	fs         *FS
	ctx        context.Context
	name, temp string
	display    string
	transfer   int64
	tracked    bool
	readFailed bool
	info       fs.FileInfo
	pos        int64
	reader     io.ReadCloser
	readerPos  int64
	writer     *io.PipeWriter
	result     chan error
	writeErr   error
	entries    []os.FileInfo
	listed     bool
	index      int
	closed     bool
}

func (f *File) Stat() (os.FileInfo, error) {
	if f.writer != nil {
		i := f.info.(adb.Info)
		i.Bytes = f.pos
		return i, nil
	}
	return f.info, nil
}
func (f *File) Readdir(count int) ([]os.FileInfo, error) {
	if !f.info.IsDir() {
		return nil, fs.ErrInvalid
	}
	if !f.listed {
		a, err := f.fs.Storage.List(f.ctx, f.name)
		if err != nil {
			return nil, err
		}
		for _, entry := range a {
			if !f.fs.hidden(path.Join(f.name, entry.Name())) {
				f.entries = append(f.entries, entry)
			}
		}
		sort.Slice(f.entries, func(i, j int) bool { return f.entries[i].Name() < f.entries[j].Name() })
		f.listed = true
	}
	if f.index >= len(f.entries) {
		if count > 0 {
			return nil, io.EOF
		}
		return []os.FileInfo{}, nil
	}
	end := len(f.entries)
	if count > 0 && f.index+count < end {
		end = f.index + count
	}
	out := f.entries[f.index:end]
	f.index = end
	return out, nil
}
func (f *File) Read(p []byte) (int, error) {
	if f.closed || f.writer != nil || f.info.IsDir() {
		return 0, fs.ErrInvalid
	}
	if f.pos >= f.info.Size() {
		return 0, io.EOF
	}
	if f.reader == nil || f.readerPos > f.pos {
		if f.reader != nil {
			f.reader.Close()
		}
		r, err := f.fs.Storage.Read(f.ctx, f.name)
		if err != nil {
			f.recordReadError(err)
			return 0, err
		}
		f.reader = r
		f.readerPos = 0
	}
	if f.readerPos < f.pos {
		n, err := io.CopyN(io.Discard, f.reader, f.pos-f.readerPos)
		f.readerPos += n
		if err != nil {
			f.recordReadError(err)
			return 0, err
		}
	}
	if remaining := f.info.Size() - f.pos; int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := f.reader.Read(p)
	f.pos += int64(n)
	f.readerPos += int64(n)
	if n > 0 {
		if !f.tracked {
			f.tracked = true
			f.transfer = Transfers.Begin(f.fs.Label, f.display, false, f.info.Size())
		}
		Transfers.Progress(f.transfer, f.pos)
	}
	if err == io.EOF && f.pos < f.info.Size() {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		f.recordReadError(err)
	}
	return n, err
}
func (f *File) recordReadError(err error) {
	f.readFailed = true
	if o := opFrom(f.ctx); o != nil {
		o.err = err
	}
}
func (f *File) Seek(offset int64, whence int) (int64, error) {
	if f.writer != nil {
		return 0, fs.ErrInvalid
	}
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = f.pos
	case io.SeekEnd:
		base = f.info.Size()
	default:
		return 0, fs.ErrInvalid
	}
	n := base + offset
	if n < 0 || (offset > 0 && n < base) {
		return 0, fs.ErrInvalid
	}
	f.pos = n
	return n, nil
}
func (f *File) Write(p []byte) (int, error) {
	if f.writer == nil || f.closed {
		return 0, fs.ErrInvalid
	}
	n, err := f.writer.Write(p)
	f.pos += int64(n)
	Transfers.Progress(f.transfer, f.pos)
	if err != nil {
		f.writeErr = err
	}
	return n, err
}
func (f *File) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	if f.reader != nil {
		f.reader.Close()
	}
	if f.writer == nil {
		Transfers.End(f.transfer, !f.readFailed, f.info != nil && f.pos >= f.info.Size())
		return nil
	}
	err := f.writeErr
	if err == nil {
		err = f.ctx.Err()
	}
	if o := opFrom(f.ctx); o != nil {
		if err == nil {
			err = o.err
		}
		if err == nil && o.body != nil && !o.body.complete() {
			err = io.ErrUnexpectedEOF
		}
	}
	if err != nil {
		_ = f.writer.CloseWithError(err)
	} else {
		_ = f.writer.Close()
	}
	if sendErr := <-f.result; err == nil {
		err = sendErr
	}
	if err == nil {
		err = f.fs.Storage.Rename(f.ctx, f.temp, f.name)
	}
	if err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = f.fs.Storage.Remove(ctx, f.temp)
		cancel()
	}
	f.fs.mark(f.temp, false)
	Transfers.End(f.transfer, err == nil, true)
	return err
}
