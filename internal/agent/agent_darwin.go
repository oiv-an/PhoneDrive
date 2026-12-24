package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"phonedrive/internal/adb"
	"phonedrive/internal/drive"
)

var Version = "0.3.0"

type Config struct {
	StateDir, ADBPath string
	NoMount, Wireless bool
	// ExternalMount: the sandboxed owning app mounts the served URL itself.
	ExternalMount bool
}
type Mount struct {
	Serial      string `json:"serial"`
	Model       string `json:"model"`
	Root        string `json:"android_root"`
	Path        string `json:"mount_path"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
	URL         string `json:"mount_url,omitempty"`
	TransportID string `json:"transport_id,omitempty"`
	seenMount   bool
	nextAttempt time.Time
}
type State struct {
	Version string       `json:"version"`
	PID     int          `json:"pid"`
	Updated time.Time    `json:"updated"`
	Status  string       `json:"status"`
	Devices []adb.Device `json:"devices"`
	Mounts  []*Mount     `json:"mounts"`
}

// Finder bookmarks the server URL, so persist the private endpoint across logins.
type endpointConfig struct {
	Port   int               `json:"port"`
	Tokens map[string]string `json:"tokens"`
}

func readEndpoints(dir string) (endpointConfig, error) {
	c := endpointConfig{Tokens: map[string]string{}}
	b, e := os.ReadFile(filepath.Join(dir, "endpoints.json"))
	if errors.Is(e, os.ErrNotExist) {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	if c.Port < 0 || c.Port > 65535 {
		return c, errors.New("invalid saved listener port")
	}
	if c.Tokens == nil {
		c.Tokens = map[string]string{}
	}
	return c, nil
}
func saveEndpoints(dir string, c endpointConfig) error {
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	p := filepath.Join(dir, "endpoints.json")
	if e = os.WriteFile(p+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(p+".tmp", p)
}

type router struct {
	mu     sync.RWMutex
	routes map[string]http.Handler
}

func (r *router) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	key := strings.SplitN(strings.TrimPrefix(q.URL.Path, "/"), "/", 2)[0]
	r.mu.RLock()
	h := r.routes[key]
	r.mu.RUnlock()
	if h == nil {
		http.NotFound(w, q)
		return
	}
	h.ServeHTTP(w, q)
}
func (r *router) add(key string, h http.Handler) { r.mu.Lock(); defer r.mu.Unlock(); r.routes[key] = h }
func (r *router) remove(key string)              { r.mu.Lock(); defer r.mu.Unlock(); delete(r.routes, key) }
func DefaultStateDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "PhoneDrive")
}
func FindADB(stateDir string) string {
	for _, p := range []string{filepath.Join(stateDir, "bin", "adb"), "/opt/homebrew/share/android-commandlinetools/platform-tools/adb", "/opt/homebrew/bin/adb", "/usr/local/bin/adb"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Android", "sdk", "platform-tools", "adb")
}
func ReadState(dir string) (State, error) {
	var s State
	b, err := os.ReadFile(filepath.Join(dir, "status.json"))
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	return s, err
}
func saveState(dir string, s State) {
	s.Version = Version
	s.PID = os.Getpid()
	s.Updated = time.Now()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	p := filepath.Join(dir, "status.json")
	if err = os.WriteFile(p+".tmp", b, 0600); err == nil {
		err = os.Rename(p+".tmp", p)
	}
	if err != nil {
		log.Printf("status: %v", err)
	}
}

// The app polls this file to show which files are being copied.
func saveTransfers(dir string, snapshot drive.TransferSnapshot) {
	b, err := json.Marshal(struct {
		PID     int       `json:"pid"`
		Updated time.Time `json:"updated"`
		drive.TransferSnapshot
	}{os.Getpid(), time.Now(), snapshot})
	if err != nil {
		return
	}
	p := filepath.Join(dir, "transfers.json")
	if err = os.WriteFile(p+".tmp", b, 0600); err == nil {
		err = os.Rename(p+".tmp", p)
	}
	if err != nil {
		log.Printf("transfers: %v", err)
	}
}
func startADB(ctx context.Context, p string) error {
	c := exec.CommandContext(ctx, p, "start-server")
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("start ADB: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
func cString(b []int8) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		out = append(out, byte(c))
	}
	return string(out)
}
func mounted() map[string]string {
	out := map[string]string{}
	const mntNowait = 2 // Darwin sys/mount.h; avoid probing a disconnected mount.
	n, err := syscall.Getfsstat(nil, mntNowait)
	if err != nil {
		return out
	}
	buf := make([]syscall.Statfs_t, n+8)
	n, err = syscall.Getfsstat(buf, mntNowait)
	if err != nil {
		return out
	}
	for _, v := range buf[:n] {
		if cString(v.Fstypename[:]) == "webdav" {
			out[cString(v.Mntonname[:])] = cString(v.Mntfromname[:])
		}
	}
	return out
}

// The kernel keeps at most about 90 bytes of the mount source. A longer URL
// (the NetFS variant appends the volume name) is reported truncated; the kept
// part still contains the whole private token.
func sameSource(source, url string) bool {
	return source == url || (len(source) >= 88 && strings.HasPrefix(url, source))
}
func mountVolume(ctx context.Context, m *Mount) error {
	if err := os.MkdirAll(m.Path, 0700); err != nil {
		return err
	}
	c := exec.CommandContext(ctx, "/sbin/mount_webdav", "-S", "-v", m.Model, "-o", "nodev,nosuid", m.URL, m.Path)
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mount_webdav: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
func unmountVolume(m *Mount) {
	source, ok := mounted()[m.Path]
	if !ok || !sameSource(source, m.URL) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/sbin/umount", "-f", m.Path).CombinedOutput(); err != nil {
		log.Printf("unmount %s: %v %s", m.Model, err, strings.TrimSpace(string(out)))
	}
}
func idFor(serial, root string) string {
	s := sha256.Sum256([]byte(serial + "\x00" + root))
	return hex.EncodeToString(s[:6])
}
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == ':' || r < 32 {
			return '-'
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" {
		s = "Android"
	}
	return s
}

func Run(ctx context.Context, cfg Config) error {
	if cfg.StateDir == "" {
		cfg.StateDir = DefaultStateDir()
	}
	if cfg.ADBPath == "" {
		cfg.ADBPath = FindADB(cfg.StateDir)
	}
	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(cfg.StateDir, "agent.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("PhoneDrive is already running")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if previous, e := ReadState(cfg.StateDir); e == nil {
		for _, m := range previous.Mounts {
			if strings.HasPrefix(m.Path, filepath.Join(cfg.StateDir, "Volumes")+"/") {
				unmountVolume(m)
			}
		}
	}
	if err = startADB(ctx, cfg.ADBPath); err != nil {
		return err
	}
	endpoints, err := readEndpoints(cfg.StateDir)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(endpoints.Port))
	if err != nil {
		return err
	}
	endpoints.Port = listener.Addr().(*net.TCPAddr).Port
	if err = saveEndpoints(cfg.StateDir, endpoints); err != nil {
		listener.Close()
		return err
	}
	routes := &router{routes: map[string]http.Handler{}}
	server := &http.Server{Handler: routes, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 * 1024}
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.Serve(listener) }()
	mounts := map[string]*Mount{}
	keys := map[string]string{}
	defer func() {
		for _, m := range mounts {
			unmountVolume(m)
		}
		_ = server.Close()
		saveState(cfg.StateDir, State{Status: "stopped"})
	}()
	client := adb.Client{}
	lastMessage := ""
	nextADB := time.Time{}
	nextDiscovery := map[string]time.Time{}
	log.Printf("PhoneDrive %s started (no user interface)", Version)
	poll := func() {
		pollCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		devices, err := client.Devices(pollCtx)
		state := State{Status: "waiting_for_phone", Devices: devices}
		if err != nil {
			state.Status = "adb_unavailable"
			if time.Now().After(nextADB) {
				if e := startADB(pollCtx, cfg.ADBPath); e != nil {
					log.Printf("ADB unavailable: %v", e)
				}
				nextADB = time.Now().Add(30 * time.Second)
			}
		}
		connected := map[string]bool{}
		for _, d := range devices {
			if !d.USB && !cfg.Wireless {
				continue
			}
			if d.State != "device" {
				if d.State == "unauthorized" {
					state.Status = "allow_usb_debugging_on_phone"
				}
				continue
			}
			connected[d.Serial] = true
			// Catch fast reconnects and wake events between discovery polls.
			for id, m := range mounts {
				if m.Serial == d.Serial && m.TransportID != d.TransportID {
					unmountVolume(m)
					routes.remove(keys[id])
					delete(keys, id)
					delete(mounts, id)
					delete(nextDiscovery, d.Serial)
				}
			}
			if time.Now().Before(nextDiscovery[d.Serial]) {
				continue
			}
			has := false
			for _, m := range mounts {
				if m.Serial == d.Serial {
					has = true
					break
				}
			}
			if has {
				continue
			}
			features, e := client.Features(pollCtx, d.Serial)
			if e != nil || !features["stat_v2"] || !features["ls_v2"] || !features["shell_v2"] {
				state.Status = "phone_protocol_unavailable"
				nextDiscovery[d.Serial] = time.Now().Add(15 * time.Second)
				continue
			}
			roots, e := storageRoots(pollCtx, client, d.Serial)
			if e != nil || len(roots) == 0 {
				state.Status = "unlock_phone_to_access_storage"
				nextDiscovery[d.Serial] = time.Now().Add(5 * time.Second)
				continue
			}
			displayName := d.Model
			if b, e := client.Shell(pollCtx, d.Serial, "getprop ro.product.manufacturer; getprop ro.product.model"); e == nil {
				displayName = strings.Join(strings.Fields(string(b)), " ")
			}
			for _, root := range roots {
				id := idFor(d.Serial, root)
				name := safeName(displayName)
				if root != "/storage/emulated/0" {
					name += " SD"
				}
				mountPath := filepath.Join(cfg.StateDir, "Volumes", name)
				for _, other := range mounts {
					if other.Path == mountPath {
						mountPath += " " + id
						break
					}
				}
				m := &Mount{Serial: d.Serial, Model: name, Root: root, Path: mountPath, Status: "connecting", TransportID: d.TransportID}
				key := endpoints.Tokens[id]
				if key == "" {
					var er error
					key, er = randomKey()
					if er != nil {
						log.Print(er)
						continue
					}
					endpoints.Tokens[id] = key
					if er = saveEndpoints(cfg.StateDir, endpoints); er != nil {
						log.Print(er)
						delete(endpoints.Tokens, id)
						continue
					}
				}
				keys[id] = key
				prefix := "/" + key
				if cfg.ExternalMount {
					// NetFS names the volume after the last URL path segment.
					prefix += "/" + name
				}
				m.URL = (&url.URL{Scheme: "http", Host: listener.Addr().String(), Path: prefix + "/"}).String()
				s := &drive.ADBStorage{Client: client, Serial: d.Serial, Root: root}
				handler := drive.NewHandler(s, filepath.Join(cfg.StateDir, "properties", id+".json"), prefix, listener.Addr().String())
				handler.FS.Label = name
				routes.add(key, handler)
				mounts[id] = m
			}
		}
		live := mounted()
		for id, m := range mounts {
			if !connected[m.Serial] {
				unmountVolume(m)
				routes.remove(keys[id])
				delete(keys, id)
				delete(mounts, id)
				delete(nextDiscovery, m.Serial)
				continue
			}
			if cfg.NoMount {
				m.Status = "serving"
				continue
			}
			if source, ok := live[m.Path]; ok && sameSource(source, m.URL) {
				m.seenMount = true
				m.Status = "mounted"
				m.Error = ""
				continue
			}
			if m.seenMount {
				m.Status = "ejected"
				continue
			}
			if cfg.ExternalMount {
				// App Sandbox forbids mount_webdav; the app mounts through NetFS.
				if e := os.MkdirAll(m.Path, 0700); e != nil {
					m.Status = "mount_failed"
					m.Error = e.Error()
				} else {
					m.Status = "awaiting_mount"
				}
				continue
			}
			if time.Now().Before(m.nextAttempt) {
				continue
			}
			// Record ownership before mounting, so an abrupt termination is recoverable.
			state.Mounts = nil
			for _, existing := range mounts {
				state.Mounts = append(state.Mounts, existing)
			}
			saveState(cfg.StateDir, state)
			mountCtx, stop := context.WithTimeout(ctx, 30*time.Second)
			e := mountVolume(mountCtx, m)
			stop()
			if e != nil {
				m.Status = "mount_failed"
				m.Error = e.Error()
				m.nextAttempt = time.Now().Add(15 * time.Second)
			} else {
				m.Status = "mounted"
				m.seenMount = true
				m.Error = ""
				log.Printf("mounted %s", m.Model)
			}
		}
		state.Mounts = nil
		for _, m := range mounts {
			state.Mounts = append(state.Mounts, m)
			if m.Status == "mounted" || m.Status == "serving" {
				state.Status = "ready"
			} else if state.Status != "ready" {
				state.Status = m.Status
			}
		}
		if state.Status != lastMessage {
			log.Printf("status: %s", state.Status)
			lastMessage = state.Status
		}
		saveState(cfg.StateDir, state)
	}
	go func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		last, written := uint64(0), false
		for {
			if seq := drive.Transfers.Seq(); seq != last || !written {
				last, written = seq, true
				saveTransfers(cfg.StateDir, drive.Transfers.Snapshot())
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	poll()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-serverErr:
			if e != http.ErrServerClosed {
				return e
			}
			return nil
		case <-ticker.C:
			poll()
		}
	}
}

var sdName = regexp.MustCompile(`^[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}$`)

func storageRoots(ctx context.Context, c adb.Client, serial string) ([]string, error) {
	var roots []string
	if i, err := c.Stat(ctx, serial, "/storage/emulated/0"); err == nil && i.IsDir() {
		roots = append(roots, "/storage/emulated/0")
	}
	items, err := c.List(ctx, serial, "/storage")
	if err != nil && len(roots) == 0 {
		return nil, err
	}
	for _, i := range items {
		if sdName.MatchString(i.Name()) && i.IsDir() {
			roots = append(roots, "/storage/"+i.Name())
		}
	}
	return roots, nil
}
