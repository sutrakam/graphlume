package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// TestNoteCommands: a note is written, found, shown stale after its code
// changes, and current again when the change is undone.
func TestNoteCommands(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	src := filepath.Join(root, "pay.go")
	const body = "package pay\n\nfunc Settle(id string) error { return nil }\n\nfunc Refund() {}\n"
	write := func(text string) {
		t.Helper()
		must(t, os.WriteFile(src, []byte(text), 0o600))
	}
	do := func(args ...string) string {
		t.Helper()
		out, err := run(t, root, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	write(body)
	do("init")
	do("index")
	do("note", "add", "pay.go::Settle", "retries twice, so callers must be idempotent", "--type", "gotcha", "--tag", "retries")
	do("note", "add", "pay.go", "one file on purpose")
	if out := do("note", "search", "idempotent"); !strings.Contains(out, "#1 gotcha, current: pay.go::Settle [retries]") || strings.Contains(out, "on purpose") {
		t.Fatalf("search: %s", out)
	}
	if out := do("note", "search", "--within", "pay.go"); !strings.Contains(out, "on purpose") {
		t.Errorf("without words, not every note is listed: %s", out)
	}
	write(strings.Replace(body, "return nil", `return errors.New("x")`, 1))
	do("index")
	if out := do("note", "show", "1"); !strings.Contains(out, "stale") {
		t.Errorf("a note about changed code is not stale: %s", out)
	}
	write(body)
	do("index")
	if out := do("note", "show", "1"); !strings.Contains(out, "current") {
		t.Errorf("a note is not current once the change is undone: %s", out)
	}
	for _, bad := range [][]string{
		{"note", "add", "pay.go::Nothing", "x"},
		{"note", "add", "none.go", "x"},
		{"note", "add", "pay.go", "x", "--type", "rumour"},
		{"note", "confirm", "pay.go"},
		{"note", "show", "77"},
	} {
		if out, err := run(t, root, bad...); err == nil {
			t.Errorf("%v succeeded: %s", bad, out)
		}
	}

	// What the agent's server uses: a handle held for one write.
	err := withWritableNotes(context.Background(), filepath.Join(root, ".graphlume", "index.db"), func(reg *registry.Registry) error {
		cur, err := reg.CurrentRun(context.Background())
		if err != nil {
			return err
		}
		_, err = reg.AddAgentNote(context.Background(), cur.ID, registry.NewNote{Path: "pay.go", Text: "from the server", Session: "s"})
		return err
	})
	must(t, err)
	if out := do("note", "search", "server"); !strings.Contains(out, "from the server") {
		t.Errorf("a note written through the server's handle is not found: %s", out)
	}
}

// TestSearchInPlainWords: a phrase no file holds in full lists the
// definitions that match some of it.
func TestSearchInPlainWords(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	must(t, os.WriteFile(filepath.Join(root, "hook.go"), []byte("package hook\n\n// Verify checks a webhook's signature.\nfunc Verify() bool { return true }\n"), 0o600))
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "search", "validate webhook signatures")
	if err != nil || !strings.Contains(out, "Verify") || !strings.Contains(out, "hook.go:4") {
		t.Fatalf("search: %v\n%s", err, out)
	}
	if out, err := run(t, root, "search", "refund ledger rows"); err != nil || !strings.Contains(out, "No files match") {
		t.Errorf("a phrase about nothing here: %v\n%s", err, out)
	}
}
