// Package adb implements the public ADB host and file-sync protocols.
// File lengths use sync v2's 64-bit metadata; file contents are streamed.
package adb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"path"
	"strconv"
	"strings"
	"time"
)

type Client struct{ Address string }
type Device struct {
	Serial      string `json:"serial"`
	State       string `json:"state"`
	Model       string `json:"model"`
	USB         bool   `json:"usb"`
	TransportID string `json:"transport_id,omitempty"`
}

// conn has an inactivity timeout, not a total transfer timeout.
type conn struct {
	net.Conn
	stop func() bool
}

func (c *conn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(45 * time.Second))
	return c.Conn.Read(p)
}
func (c *conn) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(45 * time.Second))
	return c.Conn.Write(p)
}
func (c *conn) Close() error {
	if c.stop != nil {
		c.stop()
	}
	return c.Conn.Close()
}

func (c Client) dial(ctx context.Context) (*conn, error) {
	addr := c.Address
	if addr == "" {
		addr = "127.0.0.1:5037"
	}
	n, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	x := &conn{Conn: n}
	x.stop = context.AfterFunc(ctx, func() { _ = n.Close() })
	return x, nil
}
func sendHost(c io.ReadWriter, request string) error {
	if len(request) > 65535 {
		return errors.New("ADB request too long")
	}
	if _, err := io.WriteString(c, fmt.Sprintf("%04x%s", len(request), request)); err != nil {
		return err
	}
	var status [4]byte
	if _, err := io.ReadFull(c, status[:]); err != nil {
		return err
	}
	switch string(status[:]) {
	case "OKAY":
		return nil
	case "FAIL":
		b, err := readString(c)
		if err != nil {
			return err
		}
		return fmt.Errorf("ADB: %s", b)
	default:
		return fmt.Errorf("invalid ADB response %q", status)
	}
}
func readString(r io.Reader) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(string(h[:]), 16, 16)
	if err != nil {
		return nil, err
	}
	b := make([]byte, n)
	_, err = io.ReadFull(r, b)
	return b, err
}
func (c Client) host(ctx context.Context, request string) ([]byte, error) {
	n, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer n.Close()
	if err = sendHost(n, request); err != nil {
		return nil, err
	}
	return readString(n)
}
func (c Client) Devices(ctx context.Context) ([]Device, error) {
	b, err := c.host(ctx, "host:devices-l")
	if err != nil {
		return nil, err
	}
	var devices []Device
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		d := Device{Serial: f[0], State: f[1]}
		for _, s := range f[2:] {
			if strings.HasPrefix(s, "model:") {
				d.Model = strings.ReplaceAll(strings.TrimPrefix(s, "model:"), "_", " ")
			}
			if strings.HasPrefix(s, "usb:") {
				d.USB = true
			}
			if strings.HasPrefix(s, "transport_id:") {
				d.TransportID = strings.TrimPrefix(s, "transport_id:")
			}
		}
		devices = append(devices, d)
	}
	return devices, nil
}
func (c Client) Features(ctx context.Context, serial string) (map[string]bool, error) {
	b, err := c.host(ctx, "host-serial:"+serial+":features")
	if err != nil {
		return nil, err
	}
	f := map[string]bool{}
	for _, v := range strings.Split(strings.TrimSpace(string(b)), ",") {
		f[v] = true
	}
	return f, nil
}
func (c Client) service(ctx context.Context, serial, service string) (*conn, error) {
	n, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	if err = sendHost(n, "host:transport:"+serial); err == nil {
		err = sendHost(n, service)
	}
	if err != nil {
		n.Close()
		return nil, err
	}
	return n, nil
}
func syncRequest(w io.Writer, id, name string) error {
	if len(name) > 1024 || strings.IndexByte(name, 0) >= 0 {
		return fs.ErrInvalid
	}
	b := make([]byte, 8+len(name))
	copy(b, id)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(name)))
	copy(b[8:], name)
	_, err := w.Write(b)
	return err
}
func remoteError(n uint32) error {
	switch n {
	case 2, 20:
		return fs.ErrNotExist
	case 1, 13:
		return fs.ErrPermission
	case 17:
		return fs.ErrExist
	case 22:
		return fs.ErrInvalid
	}
	return fmt.Errorf("Android errno %d", n)
}
func syncFailure(r io.Reader) error {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return err
	}
	if n > 65536 {
		return errors.New("oversized ADB failure")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	s := string(b)
	switch {
	case strings.Contains(s, "Permission denied"):
		return fs.ErrPermission
	case strings.Contains(s, "No such file"):
		return fs.ErrNotExist
	case strings.Contains(s, "File exists"):
		return fs.ErrExist
	}
	return fmt.Errorf("Android: %s", s)
}

type statFields struct {
	Error                 uint32
	Dev, Ino              uint64
	Mode, Nlink, UID, GID uint32
	Size                  uint64
	Atime, Mtime, Ctime   int64
}
type Info struct {
	FileName string
	Bytes    int64
	Bits     fs.FileMode
	Modified time.Time
}

func (i Info) Name() string       { return i.FileName }
func (i Info) Size() int64        { return i.Bytes }
func (i Info) Mode() fs.FileMode  { return i.Bits }
func (i Info) ModTime() time.Time { return i.Modified }
func (i Info) IsDir() bool        { return i.Bits.IsDir() }
func (i Info) Sys() any           { return nil }

// Do not open every file just to determine its content type during PROPFIND.
func (i Info) ContentType(context.Context) (string, error) {
	if i.IsDir() {
		return "httpd/unix-directory", nil
	}
	t := mime.TypeByExtension(path.Ext(i.FileName))
	if t == "" {
		t = "application/octet-stream"
	}
	return t, nil
}
func info(name string, s statFields) (Info, error) {
	if s.Error != 0 {
		return Info{}, remoteError(s.Error)
	}
	if s.Size > 1<<63-1 {
		return Info{}, errors.New("unsupported file size")
	}
	m := fs.FileMode(s.Mode & 0777)
	switch s.Mode & 0170000 {
	case 0040000:
		m |= fs.ModeDir
	case 0120000:
		m |= fs.ModeSymlink
	case 0010000:
		m |= fs.ModeNamedPipe
	case 0020000:
		m |= fs.ModeDevice | fs.ModeCharDevice
	case 0060000:
		m |= fs.ModeDevice
	case 0140000:
		m |= fs.ModeSocket
	}
	return Info{FileName: path.Base(name), Bytes: int64(s.Size), Bits: m, Modified: time.Unix(s.Mtime, 0)}, nil
}
func (c Client) Stat(ctx context.Context, serial, name string) (Info, error) {
	n, err := c.service(ctx, serial, "sync:")
	if err != nil {
		return Info{}, err
	}
	defer n.Close()
	if err = syncRequest(n, "LST2", name); err != nil {
		return Info{}, err
	}
	var id [4]byte
	if _, err = io.ReadFull(n, id[:]); err != nil {
		return Info{}, err
	}
	if string(id[:]) == "FAIL" {
		return Info{}, syncFailure(n)
	}
	if string(id[:]) != "LST2" {
		return Info{}, fmt.Errorf("unsupported ADB stat response %q", id)
	}
	var s statFields
	if err = binary.Read(n, binary.LittleEndian, &s); err != nil {
		return Info{}, err
	}
	return info(name, s)
}
func (c Client) List(ctx context.Context, serial, name string) ([]Info, error) {
	n, err := c.service(ctx, serial, "sync:")
	if err != nil {
		return nil, err
	}
	defer n.Close()
	if err = syncRequest(n, "LIS2", name); err != nil {
		return nil, err
	}
	var result []Info
	for {
		var id [4]byte
		if _, err = io.ReadFull(n, id[:]); err != nil {
			return nil, err
		}
		switch string(id[:]) {
		case "DONE":
			return result, nil
		case "FAIL":
			return nil, syncFailure(n)
		case "DNT2":
		default:
			return nil, fmt.Errorf("invalid ADB list response %q", id)
		}
		var s statFields
		var size uint32
		if err = binary.Read(n, binary.LittleEndian, &s); err != nil {
			return nil, err
		}
		if err = binary.Read(n, binary.LittleEndian, &size); err != nil {
			return nil, err
		}
		if size > 65536 {
			return nil, errors.New("oversized ADB filename")
		}
		b := make([]byte, size)
		if _, err = io.ReadFull(n, b); err != nil {
			return nil, err
		}
		if string(b) == "." || string(b) == ".." {
			continue
		}
		f, err := info(string(b), s)
		if err != nil {
			return nil, err
		}
		result = append(result, f)
	}
}

type recvReader struct {
	c         *conn
	remaining uint32
	done      bool
}

func (r *recvReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.done {
		return 0, io.EOF
	}
	for r.remaining == 0 {
		var h [8]byte
		if _, err := io.ReadFull(r.c, h[:]); err != nil {
			return 0, err
		}
		size := binary.LittleEndian.Uint32(h[4:])
		switch string(h[:4]) {
		case "DONE":
			r.done = true
			return 0, io.EOF
		case "FAIL":
			return 0, syncFailure(io.MultiReader(bytes.NewReader(h[4:]), r.c))
		case "DATA":
			if size > 65536 {
				return 0, errors.New("oversized ADB data packet")
			}
			r.remaining = size
		default:
			return 0, fmt.Errorf("invalid ADB data response %q", h[:4])
		}
	}
	if len(p) > int(r.remaining) {
		p = p[:r.remaining]
	}
	n, err := r.c.Read(p)
	r.remaining -= uint32(n)
	return n, err
}
func (r *recvReader) Close() error { return r.c.Close() }
func (c Client) Read(ctx context.Context, serial, name string) (io.ReadCloser, error) {
	n, err := c.service(ctx, serial, "sync:")
	if err != nil {
		return nil, err
	}
	if err = syncRequest(n, "RECV", name); err != nil {
		n.Close()
		return nil, err
	}
	return &recvReader{c: n}, nil
}
func (c Client) Write(ctx context.Context, serial, name string, r io.Reader, mtime time.Time) error {
	n, err := c.service(ctx, serial, "sync:")
	if err != nil {
		return err
	}
	defer n.Close()
	if err = syncRequest(n, "SEND", name+",33206"); err != nil {
		return err
	}
	b := make([]byte, 65536+8)
	copy(b, "DATA")
	for {
		size, re := r.Read(b[8:])
		if size > 0 {
			binary.LittleEndian.PutUint32(b[4:8], uint32(size))
			if _, err = n.Write(b[:size+8]); err != nil {
				return err
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
	}
	copy(b, "DONE")
	binary.LittleEndian.PutUint32(b[4:8], uint32(mtime.Unix()))
	if _, err = n.Write(b[:8]); err != nil {
		return err
	}
	var id [4]byte
	if _, err = io.ReadFull(n, id[:]); err != nil {
		return err
	}
	if string(id[:]) == "FAIL" {
		return syncFailure(n)
	}
	if string(id[:]) != "OKAY" {
		return fmt.Errorf("invalid ADB send response %q", id)
	}
	var unused uint32
	return binary.Read(n, binary.LittleEndian, &unused)
}

// Quote is POSIX shell quoting, including embedded quotes and line breaks.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func (c Client) Shell(ctx context.Context, serial, command string) ([]byte, error) {
	n, err := c.service(ctx, serial, "shell,v2,raw:"+command)
	if err != nil {
		return nil, err
	}
	defer n.Close()
	var out, stderr bytes.Buffer
	for {
		var h [5]byte
		if _, err = io.ReadFull(n, h[:]); err != nil {
			return nil, err
		}
		size := binary.LittleEndian.Uint32(h[1:])
		if size > 1024*1024 {
			return nil, errors.New("oversized ADB shell packet")
		}
		b := make([]byte, size)
		if _, err = io.ReadFull(n, b); err != nil {
			return nil, err
		}
		switch h[0] {
		case 1:
			if out.Len()+len(b) > 4*1024*1024 {
				return nil, errors.New("ADB shell output limit")
			}
			out.Write(b)
		case 2:
			if stderr.Len()+len(b) < 65536 {
				stderr.Write(b)
			}
		case 3:
			if len(b) == 0 {
				return nil, errors.New("missing ADB exit status")
			}
			if b[0] != 0 {
				s := stderr.String()
				switch {
				case strings.Contains(s, "Permission denied"), strings.Contains(s, "Read-only file system"):
					return nil, fs.ErrPermission
				case strings.Contains(s, "No such file"):
					return nil, fs.ErrNotExist
				case strings.Contains(s, "File exists"):
					return nil, fs.ErrExist
				}
				return nil, fmt.Errorf("Android command exit %d: %s", b[0], strings.TrimSpace(s))
			}
			return out.Bytes(), nil
		}
	}
}
