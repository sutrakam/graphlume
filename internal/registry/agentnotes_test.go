package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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

func TestNoteDroppedWhenSymbolChanges(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	for _, name := range []string{"Save", "Load", "Keep"} {
		if _, err := r.AddAgentNote(ctx, runID, ids[name], name+" note", "s1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := noteTexts(t, r, runID, ids["Save"]); len(got) != 1 || got[0] != "Save note" {
		t.Fatalf("notes of Save = %v", got)
	}
	// Save's body changes, Load is deleted, Keep is untouched.
	edited := noteSyms(map[string]int64{"Save": 99, "Keep": 3})
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if edited[0].ID != ids["Save"] {
		t.Fatalf("Save did not keep its id: %d vs %d", edited[0].ID, ids["Save"])
	}
	// Never shown, even before the prune runs.
	if got := noteTexts(t, r, runID, ids["Save"]); len(got) != 0 {
		t.Fatalf("a changed symbol still shows its note: %v", got)
	}
	n, err := r.PruneAgentNotes(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("pruned %d notes, want 2 (Save changed, Load deleted)", n)
	}
	var left int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM agent_notes`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Errorf("%d notes left, want Keep's 1", left)
	}
	if got := noteTexts(t, r, runID, ids["Keep"]); len(got) != 1 || got[0] != "Keep note" {
		t.Errorf("notes of Keep = %v", got)
	}
}

func TestNoteKeptWhenSymbolUnchanged(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	if _, err := r.AddAgentNote(ctx, runID, ids["Keep"], "keeps the cache warm", "s1"); err != nil {
		t.Fatal(err)
	}
	// An incremental pass over b.go only.
	b := []model.Symbol{inplaceSym(-1, model.KindFunction, "Other", 1, 9, 2)}
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "b.go", Language: "go", ContentHash: "b2"}, b, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if n, err := r.PruneAgentNotes(ctx, runID); err != nil || n != 0 {
		t.Fatalf("prune = %d, %v; want nothing pruned", n, err)
	}
	if got := noteTexts(t, r, runID, ids["Keep"]); len(got) != 1 || got[0] != "keeps the cache warm" {
		t.Fatalf("notes of Keep = %v", got)
	}
}

func TestNoteRedactsSecrets(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	secret := "AKIAIOSFODNN7EXAMPLE"
	n, err := r.AddAgentNote(ctx, runID, ids["Save"], "reads key "+secret+" from env", "s1")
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
	if _, err := r.AddAgentNote(ctx, runID, ids["Save"], strings.Repeat("x", MaxAgentNoteLen+1), "s1"); err == nil {
		t.Errorf("a note over %d characters was accepted", MaxAgentNoteLen)
	}
	if _, err := r.AddAgentNote(ctx, runID, ids["Save"], "  ", "s1"); err == nil {
		t.Errorf("an empty note was accepted")
	}
	if _, err := r.AddAgentNote(ctx, runID, ids["Save"], strings.Repeat("é", MaxAgentNoteLen), "s1"); err != nil {
		t.Errorf("a note of exactly %d characters was refused: %v", MaxAgentNoteLen, err)
	}
	for i := 1; i <= MaxAgentNotesPerSymbol+1; i++ {
		r.now = func() int64 { return 1_700_000_000 + int64(i) }
		if _, err := r.AddAgentNote(ctx, runID, ids["Save"], "note "+string(rune('a'+i)), "s1"); err != nil {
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
