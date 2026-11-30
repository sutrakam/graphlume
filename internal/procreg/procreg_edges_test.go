package procreg

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// List keeps this process's own entry and skips, without deleting, what is
// not an entry: a file it cannot parse, one whose name and pid disagree, one
// too large to be an entry, another extension, a directory. Only an entry for
// a process that is gone is removed (TestADeadOrForeignEntryIsDropped).
func TestListSkipsWhatIsNotAnEntryAndKeepsThisProcess(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	done, err := Register(Entry{Command: "ui", Project: "/r", Version: "t", Started: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	me := strconv.Itoa(os.Getpid())
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("garbage.json", "{not json")
	write("12345.json", `{"pid":54321,"command":"ui"}`)
	write("notes.txt", "x")
	// Named like an entry of a gone process, but too large to be one: it is
	// skipped unread, so it is not removed either.
	write("999998.json", strings.Repeat(" ", 70<<10)+`{"pid":999998,"command":"ui"}`)
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || strconv.Itoa(got[0].PID) != me || got[0].Started != 100 || got[0].Command != "ui" {
		t.Fatalf("listed %+v; want this process's entry alone", got)
	}
	for _, name := range []string{"garbage.json", "12345.json", "notes.txt", "999998.json", "sub.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed; List skips what it cannot trust as an entry and removes only entries of gone processes", name)
		}
	}
}

func TestRegisterRefusesARegistryPathThatIsAFile(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	done, err := Register(Entry{Command: "serve"})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("Register = %v; want a refusal naming the file", err)
	}
	done() // the no-op remover is safe to call
	if _, err := List(); err == nil {
		t.Error("List read a registry that is a file")
	}
}

// No registry yet is no processes, not an error: `graphlume ps` on a fresh
// machine says nothing is running.
func TestListWithNoRegistryIsEmpty(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	got, err := List()
	if err != nil || got != nil {
		t.Errorf("List = %v, %v; want nothing and no error", got, err)
	}
}

// A registry Register cannot write is reported, never half-written: no temp
// file is left behind, and the remover it returns is safe to call.
func TestRegisterReportsARegistryItCannotWriteAndLeavesNothing(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes through any permission")
	}
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	// The entry's own name is taken by a directory: the rename fails.
	blocked := filepath.Join(dir, strconv.Itoa(os.Getpid())+".json")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	done, err := Register(Entry{Command: "serve"})
	if err == nil {
		t.Error("Register over a directory named like its entry succeeded")
	}
	done()
	if left, _ := filepath.Glob(filepath.Join(dir, ".entry-*")); len(left) != 0 {
		t.Errorf("a failed Register left %v", left)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}

	// The directory cannot be written or read.
	if err := os.Chmod(dir, 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := Register(Entry{Command: "serve"}); err == nil {
		t.Error("Register into a directory it cannot write succeeded")
	}
	if _, err := List(); err == nil {
		t.Error("List of a directory it cannot read reported no error")
	}
}
