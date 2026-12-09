package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// TestActivityLeavesNonTerminalOutputAlone: with output going to a buffer
// (a pipe, a test, a script) the command runs exactly as before.
func TestActivityLeavesNonTerminalOutputAlone(t *testing.T) {
	parallelTest(t)
	g := &Global{}
	root := &cobra.Command{Use: "graphlume"}
	ran := false
	root.AddCommand(&cobra.Command{Use: "callers", RunE: func(cmd *cobra.Command, _ []string) error {
		ran = true
		_, _ = cmd.OutOrStdout().Write([]byte("answer\n"))
		return nil
	}})
	addActivity(root, g)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"callers"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !ran || out.String() != "answer\n" {
		t.Fatalf("ran=%v out=%q", ran, out.String())
	}
}

// TestActivityEndsBeforeTheFirstWrite: the spinner is stopped before an
// answer's first byte, and a stopped activity never starts late.
func TestActivityEndsBeforeTheFirstWrite(t *testing.T) {
	parallelTest(t)
	var term bytes.Buffer
	a := &activity{bar: newProgressBar(&term, "x", false), msgs: []string{"working"}}
	a.start()
	var sink bytes.Buffer
	w := &stopOnWrite{w: &sink, a: a}
	_, _ = w.Write([]byte("answer"))
	time.Sleep(activityDelay + 200*time.Millisecond)
	if strings.Contains(term.String(), "working") {
		t.Errorf("spinner started after the answer began: %q", term.String())
	}
	if sink.String() != "answer" {
		t.Errorf("sink = %q", sink.String())
	}
}

// TestEveryActivityMessageNamesACommand: a message for a command that does
// not exist, or that is excluded, is dead text.
func TestEveryActivityMessageNamesACommand(t *testing.T) {
	parallelTest(t)
	root := NewRoot()
	have := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		have[c.Name()] = true
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(root)
	for name := range activityMessages {
		if !have[name] {
			t.Errorf("activity message for %q, which is not a command", name)
		}
		if noActivity[name] {
			t.Errorf("activity message for %q, which is excluded", name)
		}
	}
}
