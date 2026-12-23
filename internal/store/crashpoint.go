package store

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// CrashExitCode is the exit status of a process a crash point stopped.
const CrashExitCode = 86

// crashExit ends the process at a crash point; a test replaces it.
var crashExit = os.Exit

// crashSpec is a parsed GRAPHLUME_CRASHPOINT: either list (a file to append
// every boundary to) or site, when and n (the boundary to stop at).
type crashSpec struct {
	list string
	site string
	when string
	n    int
}

var crashWhens = map[string]bool{"pre-commit": true, "post-commit": true, "pre-stmt": true, "post-stmt": true, "step": true}

func parseCrashSpec(s string) (*crashSpec, error) {
	if path, ok := strings.CutPrefix(s, "list:"); ok {
		if path == "" {
			return nil, fmt.Errorf("%s: list: needs a file", EnvCrashpoint)
		}
		return &crashSpec{list: path}, nil
	}
	parts := strings.Split(s, "|")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%s=%q: want list:<file> or <site>|<when>|<n>", EnvCrashpoint, s)
	}
	if !crashWhens[parts[1]] {
		return nil, fmt.Errorf("%s=%q: when must be pre-commit, post-commit, pre-stmt, post-stmt or step", EnvCrashpoint, s)
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil || n < 1 {
		return nil, fmt.Errorf("%s=%q: n must be a positive integer", EnvCrashpoint, s)
	}
	return &crashSpec{site: parts[0], when: parts[1], n: n}, nil
}

// crashSeen counts the occurrences of the boundary GRAPHLUME_CRASHPOINT names.
var crashSeen struct {
	mu sync.Mutex
	n  int
}

// boundary is called at each write-transaction boundary.
func (o *observer) boundary(site, when string) {
	c := o.cfg.crash
	if c == nil {
		return
	}
	o.mu.Lock()
	if c.list != "" {
		if o.crashList == nil {
			f, err := os.OpenFile(c.list, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the developer names
			if err == nil {
				o.crashList = f
			}
		}
		if o.crashList != nil {
			_, _ = fmt.Fprintf(o.crashList, "%s|%s\n", site, when)
		}
		o.mu.Unlock()
		return
	}
	o.mu.Unlock()
	if site != c.site || when != c.when {
		return
	}
	// Counted for the process, not the store: a command that opens the
	// index more than once (migrate, then index) passes one boundary on
	// several stores, and the list counts them all.
	crashSeen.mu.Lock()
	crashSeen.n++
	fire := crashSeen.n == c.n
	crashSeen.mu.Unlock()
	if fire {
		_, _ = fmt.Fprintf(os.Stderr, "graphlume: crash point %s|%s|%d\n", site, when, c.n)
		crashExit(CrashExitCode)
	}
}

// stepObserver holds the state of the boundaries Step names: the same
// configuration as the connector's, counted on its own.
var stepObserver struct {
	once sync.Once
	obs  *observer
}

// Step marks a named boundary that is not a write transaction: a file written
// beside the index between two steps that belong together. With
// GRAPHLUME_CRASHPOINT set it is listed as "<name>|step" and can be crashed at
// as "<name>|step|<n>"; without it Step does nothing.
func Step(name string) {
	cfg := loadObserveConfig()
	if cfg.crash == nil {
		return
	}
	stepObserver.once.Do(func() { stepObserver.obs = &observer{cfg: cfg} })
	stepObserver.obs.boundary(name, "step")
}
