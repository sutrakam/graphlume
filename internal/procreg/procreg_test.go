package procreg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterListAndRemove(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	done, err := Register(Entry{Command: "serve", Project: "/r", Addr: "127.0.0.1:7788", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].PID != os.Getpid() || got[0].Addr != "127.0.0.1:7788" {
		t.Fatalf("listed %+v", got)
	}
	done()
	if got, _ := List(); len(got) != 0 {
		t.Fatalf("after removal: %+v", got)
	}
}

// TestADeadOrForeignEntryIsDropped: an entry whose pid is gone, or is not a
// GraphLume process, is removed and never listed.
func TestADeadOrForeignEntryIsDropped(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	dir, _ := Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []string{"999999", "1"} {
		p := filepath.Join(dir, pid+".json")
		if err := os.WriteFile(p, []byte(`{"pid":`+pid+`,"command":"serve"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("listed %+v", got)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 0 {
		t.Errorf("stale entries left: %d", len(left))
	}
}
