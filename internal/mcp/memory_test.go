package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
)

// memoryServer is a compact server with edits on, over two definitions with
// known bodies.
func memoryServer(t *testing.T, opts ...fullOption) (fullServer, int64) {
	t.Helper()
	_, fs := listedToolNames(t, append([]fullOption{withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true }}, opts...)...)
	run, err := fs.reg.CurrentRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	reindexNoteFile(t, fs.reg, run.ID, "h1", map[string]int64{"Charge": 1, "Refund": 2})
	return fs, run.ID
}

func (fs fullServer) remember(t *testing.T, args map[string]any) string {
	t.Helper()
	args["action"], args["path"] = "note", "pay/charge.go"
	out := resultText(callTool(t, fs.sess, "graphlume_edit", args))
	if !strings.Contains(out, "Stored note") {
		t.Fatalf("not stored: %s", out)
	}
	return out
}

func (fs fullServer) ask(t *testing.T, args map[string]any) string {
	t.Helper()
	return resultText(callTool(t, fs.sess, "graphlume", args))
}

// TestMemorySearchFindsNotes: a stored note is found by any of its words, its
// tags and its subject's name, filtered by kind, and read whole by number.
func TestMemorySearchFindsNotes(t *testing.T) {
	parallelTest(t)
	fs, _ := memoryServer(t)
	fs.remember(t, map[string]any{"name": "Charge", "type": "gotcha", "tags": []string{"idempotency"}, "content": "The gateway retries once on timeout"})
	fs.remember(t, map[string]any{"type": "decision", "content": "Kept in one file because the ledger lock spans it"})

	for q, want := range map[string]string{
		"why does it retry on timeouts": "gateway retries once",
		"idempotency":                   "gateway retries once",
		"charge gateway":                "gateway retries once",
		"ledger":                        "ledger lock spans",
	} {
		if got := fs.ask(t, map[string]any{"action": "memory_search", "query": q}); !strings.Contains(got, want) {
			t.Errorf("memory_search %q does not find %q:\n%s", q, want, got)
		}
	}
	got := fs.ask(t, map[string]any{"action": "memory_search", "kind": "decision"})
	if !strings.Contains(got, "ledger lock") || strings.Contains(got, "gateway retries") {
		t.Errorf("kind does not filter:\n%s", got)
	}
	if got := fs.ask(t, map[string]any{"action": "memory_search", "name": "1"}); !strings.Contains(got, "gateway retries once on timeout") {
		t.Errorf("a note is not read by its number:\n%s", got)
	}
	if got := fs.ask(t, map[string]any{"action": "memory_search", "name": "99"}); !strings.Contains(got, "not_found") {
		t.Errorf("a missing note is not refused:\n%s", got)
	}
	if got := fs.ask(t, map[string]any{"action": "memory_search", "query": "ledger", "within": "other/"}); strings.Contains(got, "ledger lock") {
		t.Errorf("within does not filter:\n%s", got)
	}
}

// TestMemoryFollowsTheCode: a note about changed code is found below one that
// holds and is marked, and is current again when the change is undone.
func TestMemoryFollowsTheCode(t *testing.T) {
	parallelTest(t)
	fs, runID := memoryServer(t)
	fs.remember(t, map[string]any{"name": "Charge", "content": "settlement window closes at midnight"})
	fs.remember(t, map[string]any{"name": "Refund", "content": "settlement window reopens for one hour after midnight for refunds"})
	search := func() string {
		return fs.ask(t, map[string]any{"action": "memory_search", "query": "settlement window midnight"})
	}
	order := func(out string) bool {
		return strings.Index(out, "closes at midnight") < strings.Index(out, "reopens for one hour")
	}
	if out := search(); strings.Contains(out, "note_state=stale") || !order(out) {
		t.Fatalf("fresh notes:\n%s", out)
	}
	reindexNoteFile(t, fs.reg, runID, "h2", map[string]int64{"Charge": 11, "Refund": 2})
	if out := search(); !strings.Contains(out, "note_state=stale") || order(out) {
		t.Fatalf("Charge's note is not marked stale and ranked lower:\n%s", out)
	}
	reindexNoteFile(t, fs.reg, runID, "h1", map[string]int64{"Charge": 1, "Refund": 2})
	if out := search(); strings.Contains(out, "note_state=stale") || !order(out) {
		t.Fatalf("undoing the change does not make the note current:\n%s", out)
	}
}

// TestMemoryHint: an answer about code with notes says so, without quoting
// them, and an answer about code with none does not.
func TestMemoryHint(t *testing.T) {
	parallelTest(t)
	fs, _ := memoryServer(t)
	ask := func(action, name string) string {
		return fs.ask(t, map[string]any{"action": action, "name": name, "path": "pay/charge.go"})
	}
	if got := ask("symbol", "Charge"); strings.Contains(got, "Agents left") {
		t.Fatalf("a hint with no notes:\n%s", got)
	}
	fs.remember(t, map[string]any{"name": "Charge", "type": "gotcha", "content": "retries the gateway once"})
	for _, action := range []string{"symbol", "callers", "impact"} {
		got := ask(action, "Charge")
		if !strings.Contains(got, "Agents left 1 note about Charge") || !strings.Contains(got, `memory_search`) {
			t.Errorf("%s gives no hint of the note:\n%s", action, got)
		}
	}
	if got := ask("callers", "Refund"); strings.Contains(got, "Agents left") {
		t.Errorf("a hint about code with no notes:\n%s", got)
	}
}

// TestNotesWriteThroughTheirOwnHandle: a server whose index is open to read
// stores a note through the handle WriteNotes gives it.
func TestNotesWriteThroughTheirOwnHandle(t *testing.T) {
	parallelTest(t)
	var fs fullServer
	calls := 0
	fs, _ = memoryServer(t, func(d *Deps) {
		reg := d.Registry
		d.WriteNotes = func(_ context.Context, fn func(*registry.Registry) error) error {
			calls++
			return fn(reg)
		}
	})
	fs.remember(t, map[string]any{"name": "Charge", "content": "kept"})
	if calls == 0 {
		t.Error("the note was not written through WriteNotes")
	}
}
