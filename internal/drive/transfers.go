package drive

import (
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// Transfer is one file currently streaming between the Mac and the phone.
type Transfer struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Volume string `json:"volume"`
	Upload bool   `json:"upload"`
	Done   int64  `json:"done"`
	Total  int64  `json:"total"` // -1 when the length is not known in advance
}

// Finished is a recently completed transfer, kept for the user interface.
type Finished struct {
	Name   string `json:"name"`
	Volume string `json:"volume"`
	Upload bool   `json:"upload"`
	Bytes  int64  `json:"bytes"`
	OK     bool   `json:"ok"`
}

// TransferSnapshot describes the current batch: everything transferred since
// the tracker was last idle for longer than batchIdle.
type TransferSnapshot struct {
	Active     []Transfer `json:"active"`
	Recent     []Finished `json:"recent"`
	FilesDone  int        `json:"files_done"`
	FilesError int        `json:"files_failed"`
	BytesDone  int64      `json:"bytes_done"`
	Started    time.Time  `json:"started"`
	Finished   time.Time  `json:"finished"`
}

const (
	batchIdle   = 20 * time.Second
	recentLimit = 8
)

// Tracker aggregates transfers of every mounted volume.
type Tracker struct {
	mu         sync.Mutex
	next       int64
	seq        uint64
	active     map[int64]*Transfer
	counted    map[string]bool
	recent     []Finished
	filesDone  int
	filesError int
	bytesDone  int64
	started    time.Time
	finished   time.Time
}

// Transfers is the process-wide tracker shared by all volume handlers.
var Transfers = &Tracker{active: map[int64]*Transfer{}}

// Finder metadata would only add noise to the progress display.
func trackable(name string) bool {
	base := path.Base(name)
	return base != ".DS_Store" && !strings.HasPrefix(base, "._") && !strings.HasPrefix(base, tempPrefix)
}

// Begin registers a transfer. It returns 0 for files that are not displayed.
func (t *Tracker) Begin(volume, name string, upload bool, total int64) int64 {
	if !trackable(name) {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if len(t.active) == 0 && (t.finished.IsZero() || now.Sub(t.finished) > batchIdle) {
		t.recent = nil
		t.counted = nil
		t.filesDone, t.filesError, t.bytesDone = 0, 0, 0
		t.started = now
	}
	t.next++
	t.seq++
	t.active[t.next] = &Transfer{ID: t.next, Name: path.Base(name), Path: name, Volume: volume, Upload: upload, Total: total}
	return t.next
}

// Progress records the absolute number of bytes transferred so far.
func (t *Tracker) Progress(id, done int64) {
	if id == 0 {
		return
	}
	t.mu.Lock()
	if x := t.active[id]; x != nil && done > x.Done {
		x.Done = done
		t.seq++
	}
	t.mu.Unlock()
}

// End completes a transfer and moves it to the recent list. The macOS WebDAV
// client fetches one file with several range requests, so a successful
// transfer is counted only when it reached the end of the file (complete),
// and only once per file in a batch.
func (t *Tracker) End(id int64, ok, complete bool) {
	if id == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.active[id]
	if x == nil {
		return
	}
	delete(t.active, id)
	t.seq++
	t.finished = time.Now()
	if ok {
		key := x.Volume + "\x00" + x.Path
		if x.Upload {
			key = "u" + key
		}
		if !complete || t.counted[key] {
			return
		}
		if t.counted == nil {
			t.counted = map[string]bool{}
		}
		t.counted[key] = true
		t.filesDone++
		t.bytesDone += x.Done
	} else {
		t.filesError++
	}
	t.recent = append(t.recent, Finished{Name: x.Name, Volume: x.Volume, Upload: x.Upload, Bytes: x.Done, OK: ok})
	if len(t.recent) > recentLimit {
		t.recent = t.recent[len(t.recent)-recentLimit:]
	}
}

// Seq changes whenever the snapshot would differ.
func (t *Tracker) Seq() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seq
}

func (t *Tracker) Snapshot() TransferSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := TransferSnapshot{Active: make([]Transfer, 0, len(t.active)), Recent: append([]Finished{}, t.recent...),
		FilesDone: t.filesDone, FilesError: t.filesError, BytesDone: t.bytesDone, Started: t.started, Finished: t.finished}
	// Parallel range requests for one file are a single transfer to the user.
	merged := map[string]int{}
	ids := make([]int64, 0, len(t.active))
	for id := range t.active {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		x := t.active[id]
		key := x.Volume + "\x00" + x.Path
		if x.Upload {
			key = "u" + key
		}
		if i, ok := merged[key]; ok {
			if x.Done > s.Active[i].Done {
				s.Active[i].Done = x.Done
			}
			continue
		}
		merged[key] = len(s.Active)
		s.Active = append(s.Active, *x)
	}
	return s
}
