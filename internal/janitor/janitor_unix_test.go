//go:build unix

package janitor

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// sweepWithin runs SweepIn and fails the test when it has not returned in
// a few seconds, as a sweep blocked on an owner file would not.
func sweepWithin(t *testing.T, root string) []string {
	t.Helper()
	done := make(chan []string, 1)
	go func() { done <- SweepIn(root, []string{"graphlume-work-"}, time.Now()) }()
	select {
	case r := <-done:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("sweep blocked on an owner file")
		return nil
	}
}

func TestJanitorOwnerFileNotTrusted(t *testing.T) {
	root := t.TempDir()

	fifo := filepath.Join(root, "graphlume-work-fifo")
	if err := os.MkdirAll(fifo, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(fifo, OwnerFile), 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, fifo, 2*time.Hour)

	// A link to a file naming a dead pid is not followed.
	target := filepath.Join(t.TempDir(), "pid")
	if err := os.WriteFile(target, []byte(strconv.Itoa(deadPID)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "graphlume-work-link")
	if err := os.MkdirAll(link, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(link, OwnerFile)); err != nil {
		t.Fatal(err)
	}
	age(t, link, 2*time.Hour)

	// An oversized owner file is no owner file: kept until the legacy age.
	big := filepath.Join(root, "graphlume-work-big")
	if err := os.MkdirAll(big, 0o750); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(strconv.Itoa(deadPID)+"\n"), bytes.Repeat([]byte(" "), 1<<20)...)
	if err := os.WriteFile(filepath.Join(big, OwnerFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, big, 2*time.Hour)

	if removed := sweepWithin(t, root); len(removed) != 0 {
		t.Fatalf("removed %v, want nothing: no owner file could be trusted", removed)
	}
}

func TestJanitorRefusesForeignOwnersDir(t *testing.T) {
	// An owners directory others can enter is not used: no lock is taken in
	// it and no lock file in it is removed.
	root := t.TempDir()
	open := filepath.Join(root, ownersDir)
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil { //nolint:gosec // G302: the open mode is the case under test
		t.Fatal(err)
	}
	stale := filepath.Join(open, strconv.Itoa(deadPID+1)+".lock")
	if err := os.WriteFile(stale, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(root, "graphlume-work-dead")
	ownedBy(t, dead, deadPID+1)
	age(t, dead, 2*time.Hour)

	dir, release, err := MkdirTemp(root, "graphlume-work-")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := os.Stat(filepath.Join(open, strconv.Itoa(os.Getpid())+".lock")); !os.IsNotExist(err) {
		t.Errorf("lock taken in an open owners directory (err %v)", err)
	}
	age(t, dir, 3*time.Hour)
	removed := sweepWithin(t, root)
	if len(removed) != 1 || removed[0] != dead {
		t.Fatalf("removed %v, want only %s (its pid is gone)", removed, dead)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Errorf("lock file in an open owners directory removed: %v", err)
	}

	// An owners directory that is a link is not followed.
	root2 := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(root2, ownersDir)); err != nil {
		t.Fatal(err)
	}
	_, release2, err := MkdirTemp(root2, "graphlume-work-")
	if err != nil {
		t.Fatal(err)
	}
	defer release2()
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("lock written through a linked owners directory: %v", entries)
	}
}
