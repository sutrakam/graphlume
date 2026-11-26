// Package phasetrace records where a command's time goes, as a Chrome trace
// (the JSON chrome://tracing and Perfetto open), when the user asks for one
// with --trace-file.
//
// It is local and explicit: nothing is recorded unless Enable was called, and
// the file is written only where the user said. That is why it may carry
// project directories, which GraphLume's telemetry never does: it is the
// user's own file on their own disk, not something sent anywhere.
//
// Off, every call is one atomic load.
package phasetrace

import (
	"encoding/json"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type event struct {
	Name string            `json:"name"`
	Cat  string            `json:"cat,omitempty"`
	Ph   string            `json:"ph"`
	TS   int64             `json:"ts"`
	Dur  int64             `json:"dur"`
	PID  int               `json:"pid"`
	TID  int               `json:"tid"`
	Args map[string]string `json:"args,omitempty"`
}

var (
	on     atomic.Bool
	mu     sync.Mutex
	events []event
	start  time.Time
	lanes  = map[int]bool{}
	whole  string
)

// Enable starts recording. command names the whole run: Write records it as
// the outermost phase, from Enable to Write, so every other phase nests in it.
func Enable(command string) {
	mu.Lock()
	defer mu.Unlock()
	events, start, lanes, whole = nil, time.Now(), map[int]bool{}, command
	on.Store(true)
}

// Disable stops recording and drops what was recorded.
func Disable() {
	mu.Lock()
	defer mu.Unlock()
	on.Store(false)
	events, lanes, whole = nil, map[int]bool{}, ""
}

// Enabled reports whether recording is on.
func Enabled() bool { return on.Load() }

// Begin starts a phase on the main lane and returns the function that ends
// it. kv are key, value pairs shown with the phase.
func Begin(cat, name string, kv ...string) func() { return begin(cat, name, false, kv) }

// BeginParallel starts a phase that runs beside others (a compiler indexer):
// it gets a lane of its own so the viewer draws them side by side.
func BeginParallel(cat, name string, kv ...string) func() { return begin(cat, name, true, kv) }

func begin(cat, name string, parallel bool, kv []string) func() {
	if !on.Load() {
		return func() {}
	}
	t0 := time.Now()
	lane := 1
	if parallel {
		mu.Lock()
		lane = 2
		for lanes[lane] {
			lane++
		}
		lanes[lane] = true
		mu.Unlock()
	}
	args := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		args[kv[i]] = kv[i+1]
	}
	return func() {
		t1 := time.Now()
		mu.Lock()
		defer mu.Unlock()
		if parallel {
			delete(lanes, lane)
		}
		events = append(events, event{Name: name, Cat: cat, Ph: "X",
			TS: t0.Sub(start).Microseconds(), Dur: t1.Sub(t0).Microseconds(), PID: 1, TID: lane, Args: args})
	}
}

// Write saves the recorded phases to path as Chrome trace JSON.
func Write(path string) error {
	mu.Lock()
	defer mu.Unlock()
	all := events
	if whole != "" {
		all = append([]event{{Name: whole, Cat: "command", Ph: "X", TS: 0,
			Dur: time.Since(start).Microseconds(), PID: 1, TID: 1}}, events...)
	}
	b, err := json.Marshal(map[string]any{"traceEvents": all, "displayTimeUnit": "ms"})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
