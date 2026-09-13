package drive

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/net/webdav"
)

// Finder's creation dates and other DAV extension attributes live on the Mac.
// The storage is private to this user and survives agent restarts.
type Properties struct {
	mu     sync.Mutex
	file   string
	values map[string][]webdav.Property
}

func NewProperties(file string) *Properties {
	p := &Properties{file: file, values: map[string][]webdav.Property{}}
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			_ = json.Unmarshal(b, &p.values)
		}
	}
	if p.values == nil {
		p.values = map[string][]webdav.Property{}
	}
	return p
}
func (p *Properties) save() error {
	if p.file == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p.file), 0700); err != nil {
		return err
	}
	b, err := json.Marshal(p.values)
	if err != nil {
		return err
	}
	tmp := p.file + ".tmp"
	if err = os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p.file)
}
func (p *Properties) Remove(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for n := range p.values {
		if n == name || strings.HasPrefix(n, name+"/") {
			delete(p.values, n)
		}
	}
	_ = p.save()
}
func (p *Properties) Move(old, new string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	moved := map[string][]webdav.Property{}
	for n, v := range p.values {
		if n == old || strings.HasPrefix(n, old+"/") {
			moved[new+strings.TrimPrefix(n, old)] = v
			delete(p.values, n)
		}
	}
	for n := range p.values {
		if n == new || strings.HasPrefix(n, new+"/") {
			delete(p.values, n)
		}
	}
	for n, v := range moved {
		p.values[n] = v
	}
	_ = p.save()
}
func (f *File) DeadProps() (map[xml.Name]webdav.Property, error) {
	p := f.fs.Props
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[xml.Name]webdav.Property{}
	for _, v := range p.values[f.name] {
		v.InnerXML = append([]byte(nil), v.InnerXML...)
		out[v.XMLName] = v
	}
	if f.name == "/" {
		if q, ok := f.fs.Storage.(interface {
			Quota(context.Context) (uint64, uint64, error)
		}); ok {
			used, free, err := q.Quota(f.ctx)
			if err != nil {
				return nil, err
			}
			for name, value := range map[string]uint64{"quota-used-bytes": used, "quota-available-bytes": free, "quota": (used + free) / 512, "quotaused": used / 512} {
				n := xml.Name{Space: "DAV:", Local: name}
				out[n] = webdav.Property{XMLName: n, InnerXML: []byte(strconv.FormatUint(value, 10))}
			}
		}
	}
	return out, nil
}
func (f *File) Patch(patches []webdav.Proppatch) ([]webdav.Propstat, error) {
	p := f.fs.Props
	p.mu.Lock()
	defer p.mu.Unlock()
	m := map[xml.Name]webdav.Property{}
	for _, v := range p.values[f.name] {
		m[v.XMLName] = v
	}
	var applied []webdav.Property
	for _, patch := range patches {
		for _, v := range patch.Props {
			if patch.Remove {
				delete(m, v.XMLName)
			} else {
				m[v.XMLName] = v
			}
			applied = append(applied, v)
		}
	}
	old := p.values[f.name]
	next := make([]webdav.Property, 0, len(m))
	for _, v := range m {
		next = append(next, v)
	}
	p.values[f.name] = next
	if err := p.save(); err != nil {
		p.values[f.name] = old
		return nil, err
	}
	return []webdav.Propstat{{Props: applied, Status: 200}}, nil
}
