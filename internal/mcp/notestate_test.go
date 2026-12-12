package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// noteFileSyms is pay/charge.go's definitions; bodies maps a name to its body
// hash, and a name it leaves out is not defined.
func noteFileSyms(bodies map[string]int64) []model.Symbol {
	var out []model.Symbol
	for i, name := range []string{"Charge", "Refund"} {
		body, ok := bodies[name]
		if !ok {
			continue
		}
		s := model.Symbol{Kind: model.KindFunction, Name: name, FQN: "pay." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3 + 10*i}, End: model.Position{Line: 9 + 10*i}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		s.SigHash, s.BodyHash = int64(100+i), body
		out = append(out, s)
	}
	return out
}

func reindexNoteFile(t *testing.T, reg *registry.Registry, runID int64, hash string, bodies map[string]int64) {
	t.Helper()
	ctx := context.Background()
	f := model.File{Path: "pay/charge.go", Language: "go", ContentHash: hash, ParseStatus: "ok", SizeBytes: 400}
	if err := reg.ReplaceFile(ctx, runID, &f, noteFileSyms(bodies), nil, registry.WithStableIdentity(), registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	// What an index pass does after publishing.
	if _, err := reg.ReconcileNotes(ctx, runID); err != nil {
		t.Fatal(err)
	}
}

// TestNoteGoesStaleWhenItsSymbolChanges: a note about Charge stays current
// while only Refund changes, is shown marked stale once Charge's body changes,
// is current again after a confirm, and is listed as orphaned once Charge is
// deleted. A note that is not current is never shown without its marker.
func TestNoteGoesStaleWhenItsSymbolChanges(t *testing.T) {
	_, fs := listedToolNames(t, withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true })
	ctx := context.Background()
	run, err := fs.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runID := run.ID
	reindexNoteFile(t, fs.reg, runID, "h1", map[string]int64{"Charge": 1, "Refund": 2})
	const text = "Charge retries the gateway once on timeout"
	stored := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "note", "name": "Charge", "path": "pay/charge.go", "content": text,
	}))
	if !strings.Contains(stored, "Stored a note") {
		t.Fatalf("note not stored: %s", stored)
	}
	pack := func() string {
		t.Helper()
		out := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "pack", "symbols": []string{"Charge"}}))
		if !strings.Contains(out, text) {
			t.Fatalf("pack does not show the note:\n%s", out)
		}
		return out
	}
	if got := pack(); strings.Contains(got, "STALE") {
		t.Fatalf("a fresh note is marked stale:\n%s", got)
	}

	// Another function's body changes: the note stays current.
	reindexNoteFile(t, fs.reg, runID, "h2", map[string]int64{"Charge": 1, "Refund": 22})
	if got := pack(); strings.Contains(got, "STALE") {
		t.Fatalf("editing Refund marked Charge's note stale:\n%s", got)
	}

	// Charge's body changes: the next answer citing the note marks it stale.
	reindexNoteFile(t, fs.reg, runID, "h3", map[string]int64{"Charge": 11, "Refund": 22})
	got := pack()
	at := strings.Index(got, text)
	if m := strings.LastIndex(got[:at], "[STALE: Charge changed"); m < 0 {
		t.Fatalf("a note about a changed Charge is not marked stale before its text:\n%s", got)
	}
	ctxText := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "context", "query": "Charge"}))
	if at := strings.Index(ctxText, text); at >= 0 && !strings.Contains(ctxText[:at], "STALE") {
		t.Errorf("context shows the stale note without its marker:\n%s", ctxText)
	}

	// Confirm: current again.
	confirmed := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "note", "name": "Charge", "path": "pay/charge.go", "kind": "confirm",
	}))
	if !strings.Contains(confirmed, "Confirmed 1 note") {
		t.Fatalf("confirm answer: %s", confirmed)
	}
	if got := pack(); strings.Contains(got, "STALE") {
		t.Fatalf("a confirmed note is still marked stale:\n%s", got)
	}

	// Charge is deleted: the note is listed as orphaned.
	reindexNoteFile(t, fs.reg, runID, "h4", map[string]int64{"Refund": 22})
	listed := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "note", "path": "pay/charge.go", "kind": "list",
	}))
	at = strings.Index(listed, text)
	if at < 0 || !strings.Contains(listed[:at], "[ORPHANED: Charge") {
		t.Fatalf("the note about a deleted Charge is not listed as orphaned:\n%s", listed)
	}
	if !strings.Contains(listed, "note_state=orphaned") {
		t.Errorf("list answer carries no note_state field: %s", listed)
	}
}
