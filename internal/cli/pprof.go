package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"sync"
	"time"
)

// A Go profile of one command, for a slow run reported with numbers rather
// than a description. --pprof picks the kind; the file is written when the
// command ends, successful or not, and read with `go tool pprof`.
//
// heap-peak is the heap profile at the moment the live heap was largest, for
// a run whose memory peaks mid-way and falls back by the end: a sampler reads
// the live heap every heapPeakEvery and keeps a profile each time it grows by
// a tenth over the last one kept.

var (
	pprofMu   sync.Mutex
	pprofKind string
	pprofPath string
	pprofFile *os.File
	pprofPeak *heapPeak
)

// heapPeakEvery is how often heap-peak reads the live heap.
const heapPeakEvery = 20 * time.Millisecond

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
	case "heap-peak":
		pprofPeak = startHeapPeak()
	case "block":
		runtime.SetBlockProfileRate(1)
	case "mutex":
		runtime.SetMutexProfileFraction(1)
	default:
		return fmt.Errorf("--pprof %q: want cpu, heap, heap-peak, block or mutex", kind)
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
	case "heap-peak":
		prof := pprofPeak.stop()
		pprofPeak = nil
		f, err := os.Create(path) //nolint:gosec // G304: the path the user gave --pprof-out
		if err != nil {
			return "", err
		}
		_, werr := f.Write(prof)
		return path, errors.Join(werr, f.Close())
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

// heapPeak samples the live heap and keeps the heap profile of its peak.
type heapPeak struct {
	done chan struct{}
	wg   sync.WaitGroup
	mu   sync.Mutex
	peak uint64 // the largest live heap seen
	kept uint64 // the live heap when prof was taken
	prof []byte
}

const liveHeapMetric = "/gc/heap/live:bytes"

func liveHeap() uint64 {
	s := []metrics.Sample{{Name: liveHeapMetric}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}

func startHeapPeak() *heapPeak {
	h := &heapPeak{done: make(chan struct{})}
	h.sample()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		t := time.NewTicker(heapPeakEvery)
		defer t.Stop()
		for {
			select {
			case <-h.done:
				return
			case <-t.C:
				h.sample()
			}
		}
	}()
	return h
}

// sample reads the live heap and, when it is a tenth over the profile kept
// (or none is), keeps a new one. The live heap and the heap profile are both
// as of the last collection, so the two agree.
func (h *heapPeak) sample() {
	live := liveHeap()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.peak = max(h.peak, live)
	if h.prof != nil && live <= h.kept+h.kept/10 {
		return
	}
	var buf bytes.Buffer
	if err := pprof.Lookup("heap").WriteTo(&buf, 0); err != nil {
		return
	}
	h.prof, h.kept = buf.Bytes(), live
}

// stop ends the sampling and returns the profile of the peak.
func (h *heapPeak) stop() []byte {
	close(h.done)
	h.wg.Wait()
	h.sample()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prof
}

// heapPeakBytes is the largest live heap the running heap-peak profile has
// seen, or 0 when none runs.
func heapPeakBytes() uint64 {
	pprofMu.Lock()
	h := pprofPeak
	pprofMu.Unlock()
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.peak
}
