package uihub

import (
	"os"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// Live is the catalog the hub consults on every request. It reloads only when
// registry.json or hub.json changed (size, mtime or file identity; both are
// replaced by rename on every write), so a lookup costs two stats. onDetach is
// called, outside the lock, for every ID that stops being attached, which is
// how a `graphlume ui detach` in another terminal closes the hub's runtime.
type Live struct {
	cat      Catalog
	onDetach func(id string)

	mu       sync.Mutex
	regStamp stamp
	hubStamp stamp
	byID     map[string]Project
	loaded   bool
}

type stamp struct {
	ok   bool
	size int64
	mod  time.Time
	info os.FileInfo
}

func (a stamp) same(b stamp) bool {
	if a.ok != b.ok {
		return false
	}
	if !a.ok {
		return true
	}
	return a.size == b.size && a.mod.Equal(b.mod) && os.SameFile(a.info, b.info)
}

func statStamp(path string) stamp {
	fi, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{ok: true, size: fi.Size(), mod: fi.ModTime(), info: fi}
}

// NewLive returns a live view over c.
func NewLive(c Catalog, onDetach func(id string)) *Live {
	return &Live{cat: c, onDetach: onDetach}
}

// Refresh reloads when either file changed. A load that fails keeps the last
// good view: a half-written file is never observed (writes are renames), so a
// failure is a real problem the next successful write clears.
func (l *Live) Refresh() {
	r := statStamp(multirepo.GlobalRegistryPath(l.cat.Home))
	h := statStamp(multirepo.HubStatePath(l.cat.Home))
	l.mu.Lock()
	if l.loaded && r.same(l.regStamp) && h.same(l.hubStamp) {
		l.mu.Unlock()
		return
	}
	ps, err := l.cat.Load()
	if err != nil {
		l.mu.Unlock()
		return
	}
	next := make(map[string]Project, len(ps))
	for _, p := range ps {
		next[p.ID] = p
	}
	var gone []string
	for id, p := range l.byID {
		if p.Attached && !next[id].Attached {
			gone = append(gone, id)
		}
	}
	l.byID, l.regStamp, l.hubStamp, l.loaded = next, r, h, true
	l.mu.Unlock()
	if l.onDetach != nil {
		for _, id := range gone {
			l.onDetach(id)
		}
	}
}

// Lookup returns an attached project by ID.
func (l *Live) Lookup(id string) (Project, bool) {
	l.Refresh()
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.byID[id]
	return p, ok && p.Attached
}

// Registered returns a project the registry has, attached or not.
func (l *Live) Registered(id string) (Project, bool) {
	l.Refresh()
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.byID[id]
	return p, ok && p.Path != ""
}
