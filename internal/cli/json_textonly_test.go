package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestTextOnlyCommandsRefuseJSON: the CLI audit ran every command with
// --json and found these printing text on stdout, which a script cannot
// parse. They now refuse --json as an invalid argument (exit 2, and under
// --json the refusal is printed as a JSON error document).
func TestTextOnlyCommandsRefuseJSON(t *testing.T) {
	for _, args := range [][]string{
		{"migrate"}, {"clean"}, {"uninstall"}, {"enrich", "wait"}, {"enrich", "stop"},
		{"logs"}, {"indexers", "fix"}, {"statusline", "install"},
		{"statusline", "remove"}, {"policy", "explain"}, {"install"}, {"bundle"},
		{"hook", "wrap", "--", "true"}, {"report", "pr", "--arch", "missing.json"},
		{"indexers", "bundle", "--out", "x.tar.gz"}, {"indexers", "stage", "--from", "x", "--into", "y"},
	} {
		_, err := runRoot(t, append([]string{"--json", "--project", t.TempDir()}, args...)...)
		if err == nil || !errors.Is(err, errInvalidArgument) || !strings.Contains(err.Error(), "has no --json output") {
			t.Errorf("%v --json: err = %v, want the text-only refusal", args, err)
		}
	}
}

// TestTextOnlyMarkIsOnlyOnRunnableLeaves keeps the annotation
// honest: every marked command is a runnable leaf, and the set changes only
// on purpose.
func TestTextOnlyMarkIsOnlyOnRunnableLeaves(t *testing.T) {
	parallelTest(t)
	var walk func(c *cobra.Command)
	marked := 0
	walk = func(c *cobra.Command) {
		if c.Annotations[textOnlyOutput] == "true" {
			marked++
			if c.RunE == nil && c.Run == nil {
				t.Errorf("%s is marked text-only but runs nothing", c.CommandPath())
			}
		}
		for _, k := range c.Commands() {
			walk(k)
		}
	}
	walk(NewRoot())
	// 20 commands in total (install answers --json for --list and refuses it otherwise, like clean). Additions with reasons: report pr (prints its
	// Markdown comment under --json, found by the JSON key audit); indexers
	// bundle and stage (printed prose under --json, skipped by the key
	// audit); clean (answers --json only for --list and --dry-run, it refuses
	// a real cleanup); indexers uninstall (a plain removal report, no JSON
	// form); edge dispute (records a dispute in links.yml and says so);
	// wiki (writes Markdown pages and names the directory); completion and
	// its four shells (a shell script has no JSON form); exec (hook wrap by
	// another name: it prints another program's output).
	if marked != 26 {
		t.Errorf("%d commands marked text-only, want 26; update this test with the reason when the set changes", marked)
	}
}

// The early answers of init (already set up) and deps prune (no deps.db)
// are JSON under --json like the rest of each command's output.
func TestEarlyAnswersAreJSON(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	if _, err := runRoot(t, "--project", dir, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	for _, args := range [][]string{{"init"}, {"deps", "prune"}} {
		out, err := runRoot(t, append([]string{"--json", "--project", dir}, args...)...)
		if err != nil {
			t.Fatalf("%v --json: %v", args, err)
		}
		var v map[string]any
		if jerr := json.Unmarshal([]byte(out), &v); jerr != nil {
			t.Errorf("%v --json printed non-JSON: %q", args, out)
		}
	}
}

// CLI end-to-end M2: completion printed its script under --json, and
// licenses --notice wrote a file and printed text.
func TestCompletionAndNoticeRefuseJSON(t *testing.T) {
	for _, args := range [][]string{
		{"completion", "zsh", "--json"},
		{"completion", "bash", "--json"},
		{"licenses", "--notice", "--json"},
	} {
		out, err := runRoot(t, args...)
		if err == nil || !strings.Contains(err.Error()+out, "--json") {
			t.Errorf("%v: want a refusal naming --json, got err=%v\n%s", args, err, out)
		}
	}
}
