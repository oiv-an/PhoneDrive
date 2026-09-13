package drive

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"phonedrive/internal/adb"
)

type Storage interface {
	Stat(context.Context, string) (fs.FileInfo, error)
	List(context.Context, string) ([]fs.FileInfo, error)
	Read(context.Context, string) (io.ReadCloser, error)
	Write(context.Context, string, io.Reader, time.Time) error
	Mkdir(context.Context, string) error
	Remove(context.Context, string) error
	Rename(context.Context, string, string) error
}

type ADBStorage struct {
	Client               adb.Client
	Serial, Root         string
	quotaMu              sync.Mutex
	quotaAt              time.Time
	quotaUsed, quotaFree uint64
}

func (s *ADBStorage) Quota(ctx context.Context) (uint64, uint64, error) {
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	if time.Since(s.quotaAt) < 10*time.Second {
		return s.quotaUsed, s.quotaFree, nil
	}
	b, err := s.Client.Shell(ctx, s.Serial, "df -k "+adb.Quote(s.Root))
	if err != nil {
		return 0, 0, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0, 0, fmt.Errorf("unrecognized Android free-space response")
	}
	used, err := strconv.ParseUint(fields[2], 10, 64)
	if err != nil {
		return 0, 0, err
	}
	free, err := strconv.ParseUint(fields[3], 10, 64)
	if err != nil {
		return 0, 0, err
	}
	s.quotaUsed = used * 1024
	s.quotaFree = free * 1024
	s.quotaAt = time.Now()
	return s.quotaUsed, s.quotaFree, nil
}

func cleanName(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", fs.ErrInvalid
	}
	for _, s := range strings.Split(name, "/") {
		if s == ".." {
			return "", fs.ErrPermission
		}
	}
	return path.Clean("/" + name), nil
}

// Android's shared storage normally disallows symlinks. Also check every
// ancestor, so an unexpected link cannot expose another storage tree.
func (s *ADBStorage) resolve(ctx context.Context, name string, leaf bool) (string, error) {
	n, err := cleanName(name)
	if err != nil {
		return "", err
	}
	p := s.Root
	parts := strings.Split(strings.TrimPrefix(n, "/"), "/")
	for i, part := range parts {
		if part == "" {
			continue
		}
		p = path.Join(p, part)
		if i == len(parts)-1 && !leaf {
			break
		}
		f, e := s.Client.Stat(ctx, s.Serial, p)
		if e != nil {
			return "", e
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return "", fs.ErrPermission
		}
		if i < len(parts)-1 && !f.IsDir() {
			return "", fs.ErrNotExist
		}
	}
	return p, nil
}
func (s *ADBStorage) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	p, err := s.resolve(ctx, name, false)
	if err != nil {
		return nil, err
	}
	f, err := s.Client.Stat(ctx, s.Serial, p)
	if err == nil && f.Mode()&fs.ModeSymlink != 0 {
		return nil, fs.ErrPermission
	}
	return f, err
}
func (s *ADBStorage) List(ctx context.Context, name string) ([]fs.FileInfo, error) {
	p, err := s.resolve(ctx, name, true)
	if err != nil {
		return nil, err
	}
	// ADB LIST returns an empty list for an unreadable directory on some devices.
	// Check access first so Finder never mistakes denial for an empty folder.
	if _, err = s.Client.Shell(ctx, s.Serial, "test -r "+adb.Quote(p)+" -a -x "+adb.Quote(p)+" || { echo 'Permission denied' >&2; exit 1; }"); err != nil {
		return nil, err
	}
	items, err := s.Client.List(ctx, s.Serial, p)
	if err != nil {
		return nil, err
	}
	out := make([]fs.FileInfo, 0, len(items))
	for _, f := range items {
		if f.Mode()&fs.ModeSymlink == 0 {
			out = append(out, f)
		}
	}
	return out, nil
}
func (s *ADBStorage) Read(ctx context.Context, name string) (io.ReadCloser, error) {
	p, err := s.resolve(ctx, name, true)
	if err != nil {
		return nil, err
	}
	return s.Client.Read(ctx, s.Serial, p)
}
func (s *ADBStorage) Write(ctx context.Context, name string, r io.Reader, t time.Time) error {
	p, err := s.resolve(ctx, name, false)
	if err != nil {
		return err
	}
	return s.Client.Write(ctx, s.Serial, p, r, t)
}
func (s *ADBStorage) Mkdir(ctx context.Context, name string) error {
	p, err := s.resolve(ctx, name, false)
	if err != nil {
		return err
	}
	_, err = s.Client.Shell(ctx, s.Serial, "mkdir -- "+adb.Quote(p))
	return err
}
func (s *ADBStorage) Remove(ctx context.Context, name string) error {
	p, err := s.resolve(ctx, name, false)
	if err != nil {
		return err
	}
	if p == s.Root {
		return fs.ErrPermission
	}
	_, err = s.Client.Shell(ctx, s.Serial, "rm -rf -- "+adb.Quote(p))
	return err
}
func (s *ADBStorage) Rename(ctx context.Context, oldName, newName string) error {
	old, err := s.resolve(ctx, oldName, true)
	if err != nil {
		return err
	}
	dst, err := s.resolve(ctx, newName, false)
	if err != nil {
		return err
	}
	if old == s.Root || dst == s.Root {
		return fs.ErrPermission
	}
	if old == dst {
		return nil
	}
	if strings.HasPrefix(dst, old+"/") {
		return fs.ErrInvalid
	}
	// -T prevents mv from silently placing a source inside an existing folder.
	// Existing directories are backed up until the replacement is in place.
	backup := path.Join(path.Dir(dst), tempPrefix+randomID())
	q := adb.Quote
	command := fmt.Sprintf("if [ -d %s ]; then mv -T -- %s %s && { mv -fT -- %s %s && { rm -rf -- %s; exit 0; }; rc=$?; mv -T -- %s %s; exit $rc; }; else mv -fT -- %s %s; fi", q(dst), q(dst), q(backup), q(old), q(dst), q(backup), q(backup), q(dst), q(old), q(dst))
	_, err = s.Client.Shell(ctx, s.Serial, command)
	return err
}
