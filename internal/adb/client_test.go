package adb

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func mock(t *testing.T, serve func(net.Conn)) Client {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); serve(c) }()
		}
	}()
	return Client{Address: l.Addr().String()}
}
func requestString(c net.Conn) (string, error) {
	var b [4]byte
	if _, e := io.ReadFull(c, b[:]); e != nil {
		return "", e
	}
	n, e := strconv.ParseInt(string(b[:]), 16, 32)
	if e != nil {
		return "", e
	}
	out := make([]byte, n)
	_, e = io.ReadFull(c, out)
	return string(out), e
}
func syncHello(c net.Conn) bool {
	if _, e := requestString(c); e != nil {
		return false
	}
	_, _ = c.Write([]byte("OKAY"))
	if _, e := requestString(c); e != nil {
		return false
	}
	_, _ = c.Write([]byte("OKAY"))
	return true
}
func syncName(c net.Conn) (string, string) {
	var b [8]byte
	if _, e := io.ReadFull(c, b[:]); e != nil {
		return "", ""
	}
	out := make([]byte, binary.LittleEndian.Uint32(b[4:]))
	_, _ = io.ReadFull(c, out)
	return string(b[:4]), string(out)
}
func fragmented(c net.Conn, b []byte) {
	for len(b) > 0 {
		n := 3
		if len(b) < n {
			n = len(b)
		}
		_, _ = c.Write(b[:n])
		b = b[n:]
	}
}
func TestStatAndListPreserve64BitSize(t *testing.T) {
	const size = uint64(7)*1024*1024*1024 + 123
	c := mock(t, func(n net.Conn) {
		if !syncHello(n) {
			return
		}
		id, _ := syncName(n)
		var b bytes.Buffer
		if id == "LST2" {
			b.WriteString("LST2")
		} else {
			b.WriteString("DNT2")
		}
		_ = binary.Write(&b, binary.LittleEndian, statFields{Mode: 0100664, Size: size, Mtime: 1789250000})
		if id == "LIS2" {
			name := []byte("видео ' &.mp4")
			_ = binary.Write(&b, binary.LittleEndian, uint32(len(name)))
			b.Write(name)
			b.WriteString("DONE")
		}
		fragmented(n, b.Bytes())
	})
	i, e := c.Stat(context.Background(), "serial", "/storage/emulated/0/movie")
	if e != nil || i.Size() != int64(size) {
		t.Fatal(i, e)
	}
	a, e := c.List(context.Background(), "serial", "/storage/emulated/0")
	if e != nil || len(a) != 1 || a[0].Size() != int64(size) || a[0].Name() != "видео ' &.mp4" {
		t.Fatal(a, e)
	}
}
func TestReceiveFragmentedBinary(t *testing.T) {
	payload := []byte{0, 1, 2, 255, 128, 0, 9, 10}
	c := mock(t, func(n net.Conn) {
		if !syncHello(n) {
			return
		}
		_, _ = syncName(n)
		var b bytes.Buffer
		b.WriteString("DATA")
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
		b.Write(payload)
		b.WriteString("DONE")
		_ = binary.Write(&b, binary.LittleEndian, uint32(0))
		fragmented(n, b.Bytes())
	})
	r, e := c.Read(context.Background(), "serial", "/file")
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	b, e := io.ReadAll(r)
	if e != nil || !bytes.Equal(b, payload) {
		t.Fatal(b, e)
	}
}
func TestSendPreservesBinaryAndDetectsFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			payload := bytes.Repeat([]byte{0, 255, 10, 128}, 40000)
			received := make(chan []byte, 1)
			c := mock(t, func(n net.Conn) {
				if !syncHello(n) {
					return
				}
				_, _ = syncName(n)
				var out bytes.Buffer
				for {
					var h [8]byte
					if _, e := io.ReadFull(n, h[:]); e != nil {
						return
					}
					if string(h[:4]) == "DONE" {
						break
					}
					size := binary.LittleEndian.Uint32(h[4:])
					_, _ = io.CopyN(&out, n, int64(size))
				}
				received <- out.Bytes()
				if fail {
					_, _ = n.Write([]byte("FAIL\x11\x00\x00\x00Permission denied"))
				} else {
					_, _ = n.Write([]byte("OKAY\x00\x00\x00\x00"))
				}
			})
			e := c.Write(context.Background(), "serial", "/file", bytes.NewReader(payload), time.Now())
			if fail && e == nil {
				t.Fatal("failure ignored")
			}
			if !fail && e != nil {
				t.Fatal(e)
			}
			if !bytes.Equal(<-received, payload) {
				t.Fatal("binary mismatch")
			}
		})
	}
}
func TestContextCancellationClosesBlockedConnection(t *testing.T) {
	c := mock(t, func(n net.Conn) { _, _ = requestString(n); _, _ = io.Copy(io.Discard, n) })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, e := c.Devices(ctx)
	if e == nil || time.Since(start) > time.Second {
		t.Fatal("connection did not cancel", e)
	}
}
func TestShellQuoteTreatsNamesAsData(t *testing.T) {
	for _, name := range []string{"normal", "Привет & фильм.mp4", "single'quote", "$HOME `id` $(id)", "line\nbreak"} {
		b, e := exec.Command("/bin/sh", "-c", "printf %s "+Quote(name)).Output()
		if e != nil || string(b) != name {
			t.Fatalf("%q became %q: %v", name, b, e)
		}
	}
}
