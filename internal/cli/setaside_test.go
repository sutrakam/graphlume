package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSetAside(t *testing.T, primary, kind string, at time.Time, sidecars ...string) string {
	t.Helper()
	p := primary + "." + kind + "-" + at.UTC().Format(setAsideStamp)
	for _, name := range append([]string{p}, sidecars...) {
		if name != p {
			name = p + name
		}
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestSetAsidePruned(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	t.Run("newest kept, rest deleted", func(t *testing.T) {
		dir := t.TempDir()
		primary := filepath.Join(dir, "index.db")
		if err := os.WriteFile(primary, []byte("live"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := writeSetAside(t, primary, "damaged", now.Add(-10*24*time.Hour), "-wal", "-shm")
		mid := writeSetAside(t, primary, "untrusted", now.Add(-3*24*time.Hour))
		newest := writeSetAside(t, primary, "damaged", now.Add(-2*24*time.Hour), "-wal")
		other := filepath.Join(dir, "other.db.damaged-"+now.Format(setAsideStamp))
		if err := os.WriteFile(other, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		removed := pruneSetAside(primary, now)
		if len(removed) != 2 {
			t.Fatalf("removed %v, want the two older copies", removed)
		}
		for _, p := range []string{old, old + "-wal", old + "-shm", mid} {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Errorf("%s still exists", p)
			}
		}
		for _, p := range []string{primary, newest, newest + "-wal", other} {
			if _, err := os.Lstat(p); err != nil {
				t.Errorf("%s was removed: %v", p, err)
			}
		}
		left := listSetAside(primary)
		if len(left) != 1 || left[0].Path != newest {
			t.Fatalf("listSetAside = %+v, want only %s", left, newest)
		}
		c, ok := setAsideCheck(primary)
		if !ok || !strings.Contains(c.Detail, filepath.Base(newest)) {
			t.Fatalf("doctor check = %+v, %v; want it to name %s", c, ok, newest)
		}
	})

	t.Run("newest older than seven days deleted too", func(t *testing.T) {
		dir := t.TempDir()
		primary := filepath.Join(dir, "index.db")
		stale := writeSetAside(t, primary, "untrusted", now.Add(-8*24*time.Hour))
		if got := pruneSetAside(primary, now); len(got) != 1 || got[0] != stale {
			t.Fatalf("removed %v, want %s", got, stale)
		}
		if left := listSetAside(primary); len(left) != 0 {
			t.Fatalf("left %+v, want none", left)
		}
		if _, ok := setAsideCheck(primary); ok {
			t.Fatal("doctor reports set-aside copies when none remain")
		}
	})

	t.Run("set aside by init prunes the older ones", func(t *testing.T) {
		dir := t.TempDir()
		primary := filepath.Join(dir, "index.db")
		old := writeSetAside(t, primary, "damaged", time.Now().Add(-24*time.Hour))
		if err := os.WriteFile(primary, []byte("not a database"), 0o600); err != nil {
			t.Fatal(err)
		}
		aside, err := setAsideForeignIndex(primary)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(old); !os.IsNotExist(err) {
			t.Errorf("older copy %s survived a new set-aside", old)
		}
		if _, err := os.Lstat(aside); err != nil {
			t.Errorf("new copy %s removed: %v", aside, err)
		}
	})
}
