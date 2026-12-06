package multirepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

func TestHubStateMissingFileIsEmpty(t *testing.T) {
	t.Parallel()
	s, err := LoadHubState(t.TempDir())
	if err != nil || len(s.Attached) != 0 || s.SchemaVersion != HubStateCurrentVersion {
		t.Fatalf("got %+v, %v", s, err)
	}
}

func TestHubStateAttachDetachRoundTrip(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	ctx := context.Background()
	for _, id := range []string{"a", "b", "a"} {
		if err := MutateHubState(ctx, home, func(s *HubState) error { s.Attach(id); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := MutateHubState(ctx, home, func(s *HubState) error { s.Detach("b"); return nil }); err != nil {
		t.Fatal(err)
	}
	s, err := LoadHubState(home)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Attached, []string{"a"}) {
		t.Fatalf("attached = %v, want [a]", s.Attached)
	}
	if s.UpdatedAt == "" {
		t.Error("updated_at was not set")
	}
}

// Every mutation from every process lands: the lock serialises
// read-modify-write, so none is lost to a concurrent save.
func TestHubStateConcurrentMutationsAllLand(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("p%02d", i)
			if err := MutateHubState(context.Background(), home, func(s *HubState) error { s.Attach(id); return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s, err := LoadHubState(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Attached) != 20 {
		t.Fatalf("attached %d, want 20: %v", len(s.Attached), s.Attached)
	}
}

// A file that does not parse holds nothing the registry cannot rebuild, so
// the next mutation replaces it instead of leaving the hub unusable.
func TestHubStateCorruptFileIsRewritten(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, GlobalRegistryDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HubStatePath(home), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHubState(home); err == nil {
		t.Fatal("corrupt file loaded without error")
	}
	if err := MutateHubState(context.Background(), home, func(s *HubState) error { s.Attach("x"); return nil }); err != nil {
		t.Fatal(err)
	}
	s, err := LoadHubState(home)
	if err != nil || !s.IsAttached("x") {
		t.Fatalf("after rewrite: %+v %v", s, err)
	}
}

// A file from a newer GraphLume is refused, never overwritten.
func TestHubStateNewerSchemaIsNotOverwritten(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, GlobalRegistryDir), 0o750); err != nil {
		t.Fatal(err)
	}
	newer := []byte(`{"schema_version": 99, "attached": ["keep"]}`)
	if err := os.WriteFile(HubStatePath(home), newer, 0o600); err != nil {
		t.Fatal(err)
	}
	err := MutateHubState(context.Background(), home, func(s *HubState) error { s.Attach("x"); return nil })
	if !errors.Is(err, ErrHubStateNewer) {
		t.Fatalf("err = %v, want ErrHubStateNewer", err)
	}
	if got, _ := os.ReadFile(HubStatePath(home)); string(got) != string(newer) {
		t.Errorf("newer file was rewritten: %s", got)
	}
}

// A queue of quick holders that together take longer than the lock wait is
// moving, not stuck: every mutation lands. Under load this lost 12 of 20
// mutations when the wait was a flat deadline.
func TestHubStateLongQueueOfQuickHoldersAllLand(t *testing.T) {
	defer func(w time.Duration) { registryLockWait = w }(registryLockWait)
	// The wait must outlast one holder even on a saturated machine (the full
	// suite under -race); the queue is still three waits long.
	registryLockWait = 600 * time.Millisecond
	home := t.TempDir()
	const n = 36 // 36 holders of 50ms each: about 1.8s of queue, over 3 waits
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("q%02d", i)
			if err := MutateHubState(context.Background(), home, func(s *HubState) error {
				time.Sleep(50 * time.Millisecond)
				s.Attach(id)
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s, err := LoadHubState(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Attached) != n {
		t.Fatalf("attached %d, want %d: %v", len(s.Attached), n, s.Attached)
	}
}

// A holder that writes nothing is stuck: a waiter gives up after the lock
// wait instead of hanging.
func TestHubStateStuckHolderFailsTheWaiter(t *testing.T) {
	defer func(w time.Duration) { registryLockWait = w }(registryLockWait)
	registryLockWait = 150 * time.Millisecond
	home := t.TempDir()
	dir := filepath.Join(home, GlobalRegistryDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	held, err := fs.TryLock(filepath.Join(dir, HubStateLockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	start := time.Now()
	err = MutateHubState(context.Background(), home, func(s *HubState) error { s.Attach("x"); return nil })
	if err == nil {
		t.Fatal("a mutation succeeded while another holder kept the lock")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the waiter took %s to give up", took)
	}
}
