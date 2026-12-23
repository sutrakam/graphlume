package governor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSlotsBoundConcurrency(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	a, err := Acquire(ctx, dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Acquire(ctx, dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(ctx, dir, 2, 50*time.Millisecond); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("third acquire: %v, want ErrNoSlot", err)
	}
	a.Release()
	c, err := Acquire(ctx, dir, 2, time.Second)
	if err != nil {
		t.Fatalf("after a release: %v", err)
	}
	b.Release()
	c.Release()
}

func TestZeroSlotsIsUnbounded(t *testing.T) {
	s, err := Acquire(context.Background(), t.TempDir(), 0, 0)
	if err != nil || s == nil {
		t.Fatalf("%v %v", s, err)
	}
	s.Release()
}

// TestPassesSerialise: with N slots, N+1 concurrent passes never overlap more
// than N at a time, and every one of them finishes.
func TestPassesSerialise(t *testing.T) {
	const slots, passes = 2, 5
	dir := t.TempDir()
	var running, peak, done atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < passes; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Acquire(context.Background(), dir, slots, 30*time.Second)
			if err != nil {
				t.Error(err)
				return
			}
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(150 * time.Millisecond)
			running.Add(-1)
			s.Release()
			done.Add(1)
		}()
	}
	wg.Wait()
	if peak.Load() > slots || done.Load() != passes {
		t.Fatalf("peak %d (max %d), finished %d of %d", peak.Load(), slots, done.Load(), passes)
	}
}

const holderEnv = "GRAPHLUME_GOVERNOR_TEST_HOLDER"

// TestMain lets the test binary act as a holder process: it takes the only
// slot, says so, and waits to be killed.
func TestMain(m *testing.M) {
	if dir := os.Getenv(budgetHolderEnv); dir != "" {
		holdBudget(dir)
	}
	if dir := os.Getenv(holderEnv); dir != "" {
		s, err := Acquire(context.Background(), dir, 1, 0)
		if err != nil {
			os.Exit(2)
		}
		fmt.Println("held")
		time.Sleep(time.Hour)
		s.Release() // keeps the slot reachable, so a finalizer cannot free it
	}
	os.Exit(m.Run())
}

// TestKilledHolderSlotIsReclaimed: a process killed while it holds a slot
// frees it; nothing has to clean up after it.
func TestKilledHolderSlotIsReclaimed(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=XXX_none")
	cmd.Env = append(os.Environ(), holderEnv+"="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("holder said %q, %v", line, err)
	}
	if _, err := Acquire(context.Background(), dir, 1, 100*time.Millisecond); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("while held: %v, want ErrNoSlot", err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	s, err := Acquire(context.Background(), dir, 1, 5*time.Second)
	if err != nil {
		t.Fatalf("after the holder was killed: %v", err)
	}
	s.Release()
}
