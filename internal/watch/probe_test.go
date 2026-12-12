package watch

import (
	"os"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// silentBackend accepts watches and never reports anything: a file system
// without change events.
type silentBackend struct {
	ev   chan fsnotify.Event
	errs chan error
}

func newSilentBackend() *silentBackend {
	return &silentBackend{ev: make(chan fsnotify.Event), errs: make(chan error)}
}
func (b *silentBackend) Add(string) error              { return nil }
func (b *silentBackend) Remove(string) error           { return nil }
func (b *silentBackend) Events() <-chan fsnotify.Event { return b.ev }
func (b *silentBackend) Errors() <-chan error          { return b.errs }
func (b *silentBackend) Close() error                  { return nil }

func TestProbeFallsBackToPolling(t *testing.T) {
	root := t.TempDir()
	if probeEvents(newSilentBackend(), root, 50*time.Millisecond) {
		t.Fatal("silent backend: probe reported events")
	}

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		t.Skip("no fsnotify here:", err)
	}
	b := fsnotifyBackend{w: fsw}
	defer b.Close()
	if !probeEvents(b, t.TempDir(), 5*time.Second) {
		t.Fatal("working backend: probe saw no event for its own file")
	}
}

func TestPollingSweepRateLimited(t *testing.T) {
	poll := 2 * time.Second
	if g := sweepGap(poll, time.Millisecond); g != poll {
		t.Fatalf("fast sweep gap = %v, want the %v minimum", g, poll)
	}
	if g := sweepGap(poll, 500*time.Millisecond); g != 10*time.Second {
		t.Fatalf("slow sweep gap = %v, want 20x the sweep = 10s", g)
	}
	if g := sweepGap(poll, time.Minute); g != maxPollInterval {
		t.Fatalf("huge sweep gap = %v, want the %v cap", g, maxPollInterval)
	}

	// The poll backend notices an in-place write with no hints at all.
	dir := t.TempDir()
	pb := newPollBackend(20 * time.Millisecond)
	defer pb.Close()
	if err := pb.Add(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/a.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-pb.Events():
		if ev.Name != dir+"/a.txt" {
			t.Fatalf("event for %q", ev.Name)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll backend reported nothing")
	}
}
