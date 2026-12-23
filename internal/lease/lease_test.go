package lease

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOneLeaderAtATime(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := New(dir, 20*time.Millisecond), New(dir, 20*time.Millisecond)
	go a.Run(ctx)
	waitFor(t, a.IsLeader)
	go b.Run(ctx)
	waitTries(t, b, 5)
	if b.IsLeader() {
		t.Fatal("two leaders")
	}
	if pid, ok := Holder(dir); !ok || pid != os.Getpid() {
		t.Errorf("Holder = %d %v", pid, ok)
	}
	a.Release()
	waitFor(t, b.IsLeader)
}

// TestADeadLeaderIsReplaced: the leader is another process, killed with
// SIGKILL; this process takes over within a poll period.
func TestADeadLeaderIsReplaced(t *testing.T) {
	if os.Getenv("GRAPHLUME_LEASE_HELPER") != "" {
		l := New(os.Getenv("GRAPHLUME_LEASE_HELPER"), 10*time.Millisecond)
		go l.Run(context.Background())
		for !l.IsLeader() {
			time.Sleep(5 * time.Millisecond)
		}
		_ = os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_LEASE_HELPER"), "ready"), nil, 0o600)
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=TestADeadLeaderIsReplaced$")
	cmd.Env = append(os.Environ(), "GRAPHLUME_LEASE_HELPER="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "ready")); return err == nil })
	if pid, ok := Holder(dir); !ok || pid != cmd.Process.Pid {
		t.Fatalf("Holder = %d %v, want the helper %d", pid, ok, cmd.Process.Pid)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	me := New(dir, 20*time.Millisecond)
	go me.Run(ctx)
	waitTries(t, me, 3)
	if me.IsLeader() {
		t.Fatal("took the lease from a live leader")
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	waitFor(t, me.IsLeader)
	if b, _ := os.ReadFile(filepath.Join(dir, leaseFile+".pid")); strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		t.Errorf("pid file %q after takeover", b)
	}
}

// waitTries waits until l has tried for the lease n times, so a check that
// it is still a follower follows real attempts rather than a guessed delay.
func waitTries(t *testing.T, l *Lease, n int64) {
	t.Helper()
	waitFor(t, func() bool { return l.tries.Load() >= n })
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDeadHolderLeaseTakenImmediately: the follower's poll period is far
// longer than the test allows, yet once the recorded holder is dead the
// follower takes the lease at once rather than at its next poll.
func TestDeadHolderLeaseTakenImmediately(t *testing.T) {
	if os.Getenv("GRAPHLUME_LEASE_HELPER") != "" {
		l := New(os.Getenv("GRAPHLUME_LEASE_HELPER"), 10*time.Millisecond)
		go l.Run(context.Background())
		for !l.IsLeader() {
			time.Sleep(5 * time.Millisecond)
		}
		_ = os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_LEASE_HELPER"), "ready"), nil, 0o600)
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=TestDeadHolderLeaseTakenImmediately$")
	cmd.Env = append(os.Environ(), "GRAPHLUME_LEASE_HELPER="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "ready")); return err == nil })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	me := New(dir, time.Hour)
	go me.Run(ctx)
	waitTries(t, me, 1)
	if me.IsLeader() {
		t.Fatal("took the lease from a live leader")
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	start := time.Now()
	waitFor(t, me.IsLeader)
	if d := time.Since(start); d >= 200*time.Millisecond {
		t.Errorf("took %v to replace a dead holder, want under 200ms", d)
	}
}

// Held is decided by the lock alone, so a holder whose pid file is missing
// still counts.
func TestHeldWithoutPID(t *testing.T) {
	dir := t.TempDir()
	if Held(dir) {
		t.Fatal("Held reports a lease nobody took")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := New(dir, 20*time.Millisecond)
	go l.Run(ctx)
	waitFor(t, l.IsLeader)
	if err := os.Remove(filepath.Join(dir, leaseFile+".pid")); err != nil {
		t.Fatal(err)
	}
	if !Held(dir) {
		t.Error("Held misses a lease whose pid file is missing")
	}
	if _, ok := Holder(dir); ok {
		t.Error("Holder names a pid that was never recorded")
	}
	l.Release()
	if Held(dir) {
		t.Error("Held reports a released lease")
	}
}
