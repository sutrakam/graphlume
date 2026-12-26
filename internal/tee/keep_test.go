package tee

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKeepAndReadBack(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	secret := "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	id, err := Keep(root, "line one\ntoken "+secret+"\nline three\n", now)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Keep(root, "line one\ntoken "+secret+"\nline three\n", now); err != nil || again != id {
		t.Errorf("the same text was kept as %s and %s (%v)", id, again, err)
	}
	got, err := ReadKept(root, id)
	if err != nil || strings.Contains(got, secret) || !strings.Contains(got, "line three") {
		t.Fatalf("read back %q, %v", got, err)
	}
	file := filepath.Join(root, filepath.FromSlash(AnswersDir), id+".log")
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("kept with mode %v, readable by others", fi.Mode().Perm())
	}
	kept, err := ListKept(root)
	if err != nil || len(kept) != 1 || kept[0].ID != id {
		t.Errorf("listed %+v, %v", kept, err)
	}
}

func TestReadKeptReachesOnlyKeptTexts(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(RawDir)), 0o750); err != nil {
		t.Fatal(err)
	}
	const name = "20260102-030405-0a1b2c3d"
	write := func(rel, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(Dir+"/"+name+".log", "ok\n")
	write(RawDir+"/"+name+".log", "raw\n")
	write("outside.log", "outside\n")
	for _, id := range []string{name, name + ".log", Dir + "/" + name + ".log"} {
		if got, err := ReadKept(root, id); err != nil || got != "ok\n" {
			t.Errorf("%s: %q, %v", id, got, err)
		}
	}
	for _, id := range []string{"", "../outside", "raw/" + name, RawDir + "/" + name + ".log", "../../outside.log", "ans-0123456789abcdef", "/etc/passwd"} {
		if got, err := ReadKept(root, id); !errors.Is(err, ErrNotKept) {
			t.Errorf("%q reads %q, %v", id, got, err)
		}
	}
	// A log from before logs were redacted.
	write(Dir+"/"+name+".log", "token ghp_abcdefghijklmnopqrstuvwxyz0123456789\n")
	if _, err := ReadKept(root, name); !errors.Is(err, ErrNotRedacted) {
		t.Errorf("an unredacted log: %v", err)
	}
}

func TestKeptAnswersArePruned(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old, err := Keep(root, "old", now)
	if err != nil {
		t.Fatal(err)
	}
	past := now.Add(-MaxAge - time.Hour)
	if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(AnswersDir), old+".log"), past, past); err != nil {
		t.Fatal(err)
	}
	for i := range MaxLogs + 5 {
		if _, err := Keep(root, fmt.Sprintf("text %d", i), now.Add(time.Duration(i)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := ListKept(root)
	if err != nil || len(kept) != MaxLogs {
		t.Errorf("%d texts are kept, want %d (%v)", len(kept), MaxLogs, err)
	}
	if _, err := ReadKept(root, old); !errors.Is(err, ErrNotKept) {
		t.Errorf("a text past its age is still served: %v", err)
	}
}
