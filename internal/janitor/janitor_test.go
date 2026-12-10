package janitor

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// deadPID is a process id no system hands out, so it is never alive.
const deadPID = 1 << 30

func age(t *testing.T, dir string, d time.Duration) {
	t.Helper()
	old := time.Now().Add(-d)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
}

func ownedBy(t *testing.T, dir string, pid int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, OwnerFile), []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestJanitorRemovesDeadOwnerDirs(t *testing.T) {
	root := t.TempDir()
	dead := filepath.Join(root, "graphlume-work-1")
	ownedBy(t, dead, deadPID)
	age(t, dead, 2*time.Hour)

	young := filepath.Join(root, "graphlume-work-2")
	ownedBy(t, young, deadPID)

	other := filepath.Join(root, "someone-else-1")
	ownedBy(t, other, deadPID)
	age(t, other, 2*time.Hour)

	// A dead owner whose process lock file is still there, free.
	stale := filepath.Join(root, "graphlume-scip-3")
	ownedBy(t, stale, deadPID+1)
	age(t, stale, 2*time.Hour)
	if err := os.MkdirAll(filepath.Join(root, ownersDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ownersDir, strconv.Itoa(deadPID+1)+".lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// A free lock file whose process exited after removing its own dir.
	orphanLock := filepath.Join(root, ownersDir, strconv.Itoa(deadPID+2)+".lock")
	if err := os.WriteFile(orphanLock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, orphanLock, 2*time.Hour)
	// A lock file only just made: its process may not have locked it yet.
	newLock := filepath.Join(root, ownersDir, strconv.Itoa(deadPID+3)+".lock")
	if err := os.WriteFile(newLock, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// No owner file (made before owners were written): kept for a day.
	legacy := filepath.Join(root, "graphlume-work-4")
	if err := os.MkdirAll(legacy, 0o750); err != nil {
		t.Fatal(err)
	}
	age(t, legacy, 2*time.Hour)
	legacyOld := filepath.Join(root, "graphlume-work-5")
	if err := os.MkdirAll(legacyOld, 0o750); err != nil {
		t.Fatal(err)
	}
	age(t, legacyOld, 25*time.Hour)

	removed := SweepIn(root, []string{"graphlume-work-", "graphlume-scip-"}, time.Now())
	if len(removed) != 3 {
		t.Fatalf("removed %v, want the dead, stale and old legacy dirs", removed)
	}
	for _, gone := range []string{dead, stale, legacyOld} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s still there (err %v)", gone, err)
		}
	}
	if _, err := os.Stat(orphanLock); !os.IsNotExist(err) {
		t.Errorf("free lock file %s still there (err %v)", orphanLock, err)
	}
	for _, kept := range []string{young, other, legacy, newLock} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s removed: %v", kept, err)
		}
	}
}

func TestJanitorSkipsLiveOwner(t *testing.T) {
	root := t.TempDir()
	dir, release, err := MkdirTemp(root, "graphlume-work-")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	age(t, dir, 3*time.Hour)

	// A directory naming a live pid is kept even when no lock is found.
	alive := filepath.Join(root, "graphlume-work-alive")
	ownedBy(t, alive, os.Getpid())
	age(t, alive, 3*time.Hour)
	other := t.TempDir()
	alive2 := filepath.Join(other, "graphlume-work-alive")
	ownedBy(t, alive2, os.Getpid())
	age(t, alive2, 3*time.Hour)
	if removed := SweepIn(other, []string{"graphlume-work-"}, time.Now()); len(removed) != 0 {
		t.Fatalf("removed %v, want nothing: the pid is alive", removed)
	}

	if removed := SweepIn(root, []string{"graphlume-work-"}, time.Now()); len(removed) != 0 {
		t.Fatalf("removed %v, want nothing: their owner is alive", removed)
	}
	for _, d := range []string{dir, alive} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s removed: %v", d, err)
		}
	}
}

func TestJanitorReleaseRemovesDir(t *testing.T) {
	root := t.TempDir()
	dir, release, err := MkdirTemp(root, "graphlume-work-")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	age(t, dir, 3*time.Hour)
	if removed := SweepIn(root, []string{"graphlume-work-"}, time.Now()); len(removed) != 0 {
		t.Fatalf("removed %v while this process holds the owner lock", removed)
	}
	release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("release should remove the directory, err %v", err)
	}
}
