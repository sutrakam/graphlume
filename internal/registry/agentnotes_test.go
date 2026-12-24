package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// noteFixture: a.go defines Save, Load and Keep, each with signature and body
// hashes; b.go defines Other.
func noteFixture(t *testing.T) (*Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	a := noteSyms(map[string]int64{"Save": 1, "Load": 2, "Keep": 3})
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "a1"}, a, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	b := []model.Symbol{inplaceSym(-1, model.KindFunction, "Other", 1, 4, 0)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "b.go", Language: "go", ContentHash: "b1"}, b, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	return r, run.ID, map[string]int64{"Save": a[0].ID, "Load": a[1].ID, "Keep": a[2].ID, "Other": b[0].ID}
}

// noteSyms builds a.go's definitions; bodies maps a name to its body hash, and
// a name it leaves out is not defined.
func noteSyms(bodies map[string]int64) []model.Symbol {
	var out []model.Symbol
	for i, name := range []string{"Save", "Load", "Keep"} {
		body, ok := bodies[name]
		if !ok {
			continue
		}
		s := inplaceSym(int64(-1-i), model.KindFunction, name, 3+4*i, 5+4*i, 0)
		s.SigHash, s.BodyHash = int64(100+i), body
		out = append(out, s)
	}
	return out
}

func noteTexts(t *testing.T, r *Registry, runID, symID int64) []string {
	t.Helper()
	notes, err := r.AgentNotesFor(context.Background(), runID, symID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range notes {
		out = append(out, n.Text)
	}
	return out
}

func TestNoteKeptWhenSymbolUnchanged(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Keep"], Text: "keeps the cache warm", Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	// An incremental pass over b.go only.
	b := []model.Symbol{inplaceSym(-1, model.KindFunction, "Other", 1, 9, 2)}
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "b.go", Language: "go", ContentHash: "b2"}, b, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if rec, err := r.ReconcileNotes(ctx, runID); err != nil || rec != (NoteReconcile{}) {
		t.Fatalf("reconcile = %+v, %v; want nothing stale, orphaned or deleted", rec, err)
	}
	if got := noteTexts(t, r, runID, ids["Keep"]); len(got) != 1 || got[0] != "keeps the cache warm" {
		t.Fatalf("notes of Keep = %v", got)
	}
}

func TestNoteRedactsSecrets(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	secret := "AKIAIOSFODNN7EXAMPLE"
	n, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Save"], Text: "reads key " + secret + " from env", Session: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	got := noteTexts(t, r, runID, ids["Save"])
	if strings.Contains(n.Text, secret) || len(got) != 1 || strings.Contains(got[0], secret) || !strings.Contains(got[0], "[REDACTED:") {
		t.Fatalf("stored note not redacted: %q / %v", n.Text, got)
	}
}

func TestNoteSizeAndCountCapped(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Save"], Text: strings.Repeat("x", MaxAgentNoteLen+1), Session: "s1"}); err == nil {
		t.Errorf("a note over %d characters was accepted", MaxAgentNoteLen)
	}
	if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Save"], Text: "  ", Session: "s1"}); err == nil {
		t.Errorf("an empty note was accepted")
	}
	if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Save"], Text: strings.Repeat("é", MaxAgentNoteLen), Session: "s1"}); err != nil {
		t.Errorf("a note of exactly %d characters was refused: %v", MaxAgentNoteLen, err)
	}
	for i := 1; i <= MaxAgentNotesPerSymbol+1; i++ {
		r.now = func() int64 { return 1_700_000_000 + int64(i) }
		if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Save"], Text: "note " + string(rune('a'+i)), Session: "s1"}); err != nil {
			t.Fatal(err)
		}
	}
	got := noteTexts(t, r, runID, ids["Save"])
	if len(got) != MaxAgentNotesPerSymbol {
		t.Fatalf("%d notes kept, want %d", len(got), MaxAgentNotesPerSymbol)
	}
	if got[0] != "note c" || got[len(got)-1] != "note "+string(rune('a'+MaxAgentNotesPerSymbol+1)) {
		t.Errorf("oldest were not the ones dropped: first %q last %q", got[0], got[len(got)-1])
	}
}
