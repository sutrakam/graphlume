package cli

import (
	"strings"
	"testing"
)

func TestDefaultHelpListsAtMostFortyCommands(t *testing.T) {
	parallelTest(t)
	root := NewRoot()
	n := 0
	for _, c := range root.Commands() {
		if c.Hidden || c.Name() == "help" {
			continue
		}
		n++
	}
	if n == 0 || n > 40 {
		t.Fatalf("default help lists %d commands, want 1 to 40", n)
	}
	for _, name := range []string{"init", "index", "resolve", "status", "context", "tests", "impact", "serve", "doctor"} {
		found := false
		for _, c := range root.Commands() {
			if c.Name() == name && !c.Hidden {
				found = true
			}
		}
		if !found {
			t.Errorf("default help hides %s", name)
		}
	}
}

func TestHelpAllListsAHiddenCommand(t *testing.T) {
	parallelTest(t)
	root := NewRoot()
	hidden := ""
	for _, c := range root.Commands() {
		if c.Hidden {
			hidden = c.Name()
			break
		}
	}
	if hidden == "" {
		t.Fatal("no command is hidden from default help")
	}
	out, err := run(t, t.TempDir(), "help", "--all")
	if err != nil {
		t.Fatalf("help --all: %v\n%s", err, out)
	}
	if !strings.Contains(out, hidden) {
		t.Errorf("help --all does not list hidden command %s:\n%s", hidden, out)
	}
}

func TestHiddenCommandStillRuns(t *testing.T) {
	parallelTest(t)
	out, err := run(t, t.TempDir(), "version")
	if err != nil {
		t.Fatalf("version: %v\n%s", err, out)
	}
}
