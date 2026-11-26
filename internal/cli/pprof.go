package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"sync"
)

// A Go profile of one command, for a slow run reported with numbers rather
// than a description. --pprof picks the kind; the file is written when the
// command ends, successful or not, and read with `go tool pprof`.

var (
	pprofMu   sync.Mutex
	pprofKind string
	pprofPath string
	pprofFile *os.File
)

func pprofDefaultPath(kind string) string { return "graphlume-" + kind + ".pprof" }

// startPprof begins the profile kind, to be written to path.
func startPprof(kind, path string) error {
	pprofMu.Lock()
	defer pprofMu.Unlock()
	if path == "" {
		path = pprofDefaultPath(kind)
	}
	switch kind {
	case "cpu":
		f, err := os.Create(path) //nolint:gosec // G304: the path the user gave --pprof-out
		if err != nil {
			return err
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			_ = f.Close()
			return err
		}
		pprofFile = f
	case "heap":
	case "block":
		runtime.SetBlockProfileRate(1)
	case "mutex":
		runtime.SetMutexProfileFraction(1)
	default:
		return fmt.Errorf("--pprof %q: want cpu, heap, block or mutex", kind)
	}
	pprofKind, pprofPath = kind, path
	return nil
}

// stopPprof writes the profile started by startPprof, if any, and returns
// where it went.
func stopPprof() (string, error) {
	pprofMu.Lock()
	defer pprofMu.Unlock()
	kind, path := pprofKind, pprofPath
	pprofKind, pprofPath = "", ""
	switch kind {
	case "":
		return "", nil
	case "cpu":
		pprof.StopCPUProfile()
		err := pprofFile.Close()
		pprofFile = nil
		return path, err
	}
	defer func() {
		runtime.SetBlockProfileRate(0)
		runtime.SetMutexProfileFraction(0)
	}()
	if kind == "heap" {
		runtime.GC() // the profile then shows what is live at the end, not garbage
	}
	p := pprof.Lookup(kind)
	if p == nil {
		return "", errors.New("no " + kind + " profile in this runtime")
	}
	f, err := os.Create(path) //nolint:gosec // G304: the path the user gave --pprof-out
	if err != nil {
		return "", err
	}
	werr := p.WriteTo(f, 0)
	return path, errors.Join(werr, f.Close())
}
