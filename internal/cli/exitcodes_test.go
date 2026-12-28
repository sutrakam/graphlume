package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
)

// runCode runs args through the real root the way main does and returns the
// process exit code.
func runCode(t *testing.T, args ...string) int {
	t.Helper()
	root := NewRoot()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	return executeRootArgs(context.Background(), root, args, &out, &errOut)
}

func TestExitCodeTable(t *testing.T) {
	dir := t.TempDir()
	// Real commands: a usage mistake is 2, a missing index is 3.
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"unknown flag", []string{"--project", dir, "status", "--no-such-flag"}, 2},
		{"unknown command", []string{"--project", dir, "no-such-command"}, 2},
		{"vulns bad flag value", []string{"--project", dir, "vulns", "--fail-on", "bogus"}, 2},
		{"no index", []string{"--project", dir, "callers", "foo"}, 3},
	} {
		if got := runCode(t, tc.args...); got != tc.want {
			t.Errorf("%s: exit %d, want %d", tc.name, got, tc.want)
		}
	}

	// Each class of error a command can return maps to its one code.
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"verdict", exitVerdict(errors.New("gate failed")), 1},
		{"usage", exitUsage(errors.New("bad flag")), 2},
		{"operational", exitOperational(errors.New("disk")), 3},
		{"refused", exitRefused(errors.New("policy")), 4},
		{"unclassified", errors.New("something broke"), 3},
		{"not found", fmt.Errorf("x: %w", errNotFound), 1},
		{"refused sentinel", fmt.Errorf("x: %w", errRefused), 4},
		{"invalid argument", fmt.Errorf("x: %w", errInvalidArgument), 2},
		{"not indexed", fmt.Errorf("x: %w", errNotIndexed), 3},
		{"ambiguous name", fmt.Errorf("x: %w", &capability.AmbiguousTargetError{Query: "Save"}), 1},
		{"unknown revision", fmt.Errorf("x: %w", &git.UnknownRevisionError{Revision: "nope", Err: errors.New("reference not found")}), 2},
		{"shallow history", fmt.Errorf("x: %w", git.ErrShallowHistory), 3},
		{"flag value", errors.New(`--min-confidence "bogus": want exact, high, medium or low`), 2},
		{"flag value, number", errors.New("--limit 0: want 1 to 1000"), 2},
		{"flag value, command named", errors.New("system impact: --depth must be positive, got -1"), 2},
		{"flags must not", errors.New("--limit, --commits, --months, --min-commits and --depth must not be negative"), 2},
		{"flag needs another", errors.New("--check needs --out: it compares against files on disk"), 2},
		{"advice naming a flag", errors.New("the export failed: disk full; run it again with --out DIR, which must be writable"), 3},
		{"a file a flag names", errors.New(`--evidence "e.json": permission denied`), 3},
	} {
		root := &cobra.Command{Use: "t", SilenceUsage: true, SilenceErrors: true}
		root.PersistentFlags().String("exit-codes", "", "")
		root.PersistentFlags().Bool("json", false, "")
		root.AddCommand(&cobra.Command{Use: "go", RunE: func(*cobra.Command, []string) error { return tc.err }})
		var out, errOut bytes.Buffer
		root.SetArgs([]string{"go"})
		if got := executeRootJSON(context.Background(), root, false, &out, &errOut); got != tc.want {
			t.Errorf("%s: exit %d, want %d", tc.name, got, tc.want)
		}
	}
}

// Real commands over a real index: the same mistake has the same code
// whichever command it is made to.
func TestExitCodesAgreeAcrossCommands(t *testing.T) {
	root := indexedRepo(t)
	writeFiles(t, root, map[string]string{"other/other.go": "package other\n\nfunc Save() int { return 2 }\n"})
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"callers", "Save", "--min-confidence", "bogus"}, 2},
		{[]string{"tour", "--min-confidence", "bogus"}, 2},
		{[]string{"query", "SELECT 1", "--limit", "0"}, 2},
		{[]string{"policy", "check", "--format", "bogus"}, 2},
		{[]string{"ci", "check", "--base", "nosuchref"}, 2},
		{[]string{"pr-impact", "--base", "nosuchref"}, 2},
		{[]string{"handoff", "--base", "nosuchref"}, 2},
		{[]string{"tests", "Save"}, 1},
		{[]string{"tests", "NoSuchName"}, 1},
	} {
		if got := runCode(t, append([]string{"--project", root}, tc.args...)...); got != tc.want {
			t.Errorf("%v: exit %d, want %d", tc.args, got, tc.want)
		}
	}
}

// Claude Code takes exit 2 from a prompt hook as "block this prompt", so input
// the hook cannot read must exit 1, as its help says.
func TestPromptHookNeverBlocksThePrompt(t *testing.T) {
	cmd := newPromptCmd(&Global{})
	cmd.SetIn(strings.NewReader("not JSON"))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--hook"})
	err := cmd.Execute()
	if err == nil || exitFor(err, false) != 1 {
		t.Fatalf("prompt --hook on unreadable input: %v (exit %d), want exit 1", err, exitFor(err, false))
	}
}

func TestLegacyExitCodes(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	// The old behaviour: every unclassified failure and usage mistake was 1.
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"unknown flag", []string{"--exit-codes=legacy", "--project", dir, "status", "--no-such-flag"}, 1},
		{"no index", []string{"--exit-codes=legacy", "--project", dir, "callers", "foo"}, 1},
	} {
		if got := runCode(t, tc.args...); got != tc.want {
			t.Errorf("%s: exit %d, want %d", tc.name, got, tc.want)
		}
	}
	// A gate keeps the code it had.
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"refused was 2", exitRefused(errors.New("r")).withLegacy(2), 2},
		{"unverified was 2", exitOperational(errors.New("u")).withLegacy(2), 2},
		{"verdict unchanged", exitVerdict(errors.New("v")), 1},
	} {
		root := &cobra.Command{Use: "t", SilenceUsage: true, SilenceErrors: true}
		root.PersistentFlags().String("exit-codes", "", "")
		root.PersistentFlags().Bool("json", false, "")
		root.AddCommand(&cobra.Command{Use: "go", RunE: func(*cobra.Command, []string) error { return tc.err }})
		var out, errOut bytes.Buffer
		root.SetArgs([]string{"--exit-codes=legacy", "go"})
		if got := executeRootJSON(context.Background(), root, false, &out, &errOut); got != tc.want {
			t.Errorf("%s: exit %d, want %d", tc.name, got, tc.want)
		}
	}
	// A real gate, through the root: rename's refusal was 2 and is 4.
	repo := seedVerifyRepo(t)
	if got := runCode(t, "--project", repo, "--quiet", "rename", "CreateOrder", "InsertOrder"); got != 4 {
		t.Errorf("rename refused: exit %d, want 4", got)
	}
	if got := runCode(t, "--exit-codes=legacy", "--project", repo, "--quiet", "rename", "CreateOrder", "InsertOrder"); got != 2 {
		t.Errorf("rename refused under legacy: exit %d, want 2", got)
	}
	root := NewRoot()
	root.SetArgs([]string{"--exit-codes=bogus", "version"})
	var out, errOut bytes.Buffer
	if got := executeRootJSON(context.Background(), root, false, &out, &errOut); got != 2 {
		t.Errorf("--exit-codes=bogus: exit %d, want 2", got)
	}
}
