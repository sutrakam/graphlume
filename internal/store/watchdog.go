package store

import (
	"database/sql/driver"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// DefaultReaderWatchdog is the age past which an open read is reported.
const DefaultReaderWatchdog = 30 * time.Second

type readerEntry struct {
	site   string
	began  time.Time
	pcs    []uintptr
	logged bool
}

// readerTable tracks every open read of one DB and reports the old ones.
type readerTable struct {
	threshold time.Duration
	logPath   string

	mu   sync.Mutex
	next int64
	open map[int64]*readerEntry
	out  io.Writer
	file *os.File

	long  atomic.Int64
	stopc chan struct{}
	done  chan struct{}
}

func newReaderTable(threshold time.Duration, dbPath string) *readerTable {
	r := &readerTable{threshold: threshold, open: map[int64]*readerEntry{},
		stopc: make(chan struct{}), done: make(chan struct{})}
	if dbPath != "" {
		r.logPath = filepath.Join(filepath.Dir(dbPath), "logs", "reader-watchdog.log")
	}
	go r.run()
	return r
}

func (r *readerTable) begin(site string) int64 {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(3, pcs)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	r.open[r.next] = &readerEntry{site: site, began: time.Now(), pcs: pcs[:n]}
	return r.next
}

func (r *readerTable) end(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.open[id]
	if !ok {
		return
	}
	delete(r.open, id)
	if e.logged {
		r.writeLocked(fmt.Sprintf("%s reader-watchdog: read from %s closed after %s\n",
			time.Now().Format(time.RFC3339), e.site, time.Since(e.began).Round(time.Millisecond)))
	}
}

func (r *readerTable) scan(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.open {
		age := now.Sub(e.began)
		if e.logged || age < r.threshold {
			continue
		}
		e.logged = true
		r.long.Add(1)
		var b []byte
		b = fmt.Appendf(b, "%s reader-watchdog: read open %s at %s (pid %d)\n",
			now.Format(time.RFC3339), age.Round(time.Millisecond), e.site, os.Getpid())
		frames := runtime.CallersFrames(e.pcs)
		for {
			f, more := frames.Next()
			b = fmt.Appendf(b, "\t%s\n\t\t%s:%d\n", f.Function, f.File, f.Line)
			if !more {
				break
			}
		}
		r.writeLocked(string(b))
	}
}

func (r *readerTable) writeLocked(s string) {
	if r.out == nil {
		r.out = os.Stderr
		if r.logPath != "" {
			if err := os.MkdirAll(filepath.Dir(r.logPath), 0o700); err == nil {
				f, err := safefile.OpenNoFollow(r.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
				if err == nil {
					r.file, r.out = f, f
				}
			}
		}
	}
	_, _ = io.WriteString(r.out, s)
}

func (r *readerTable) run() {
	tick := time.NewTicker(max(r.threshold/10, 10*time.Millisecond))
	defer tick.Stop()
	defer close(r.done)
	for {
		select {
		case <-r.stopc:
			return
		case now := <-tick.C:
			r.scan(now)
		}
	}
}

func (r *readerTable) stop() {
	close(r.stopc)
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

// observedRows ends its read when closed.
type observedRows struct {
	driver.Rows
	end func()
}

func (r *observedRows) Close() error {
	err := r.Rows.Close()
	if r.end != nil {
		r.end()
		r.end = nil
	}
	return err
}

// LongReaders is how many reads the watchdog has reported as open past its
// threshold since the DB was opened; 0 when the watchdog is off.
func (d *DB) LongReaders() int64 {
	if d.obs == nil || d.obs.readers == nil {
		return 0
	}
	return d.obs.readers.long.Load()
}
