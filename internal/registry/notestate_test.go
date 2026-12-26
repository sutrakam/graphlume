package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func noteStates(t *testing.T, r *Registry, runID, symID int64) []string {
	t.Helper()
	notes, err := r.AgentNotesFor(context.Background(), runID, symID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range notes {
		out = append(out, n.Text+"="+n.State)
	}
	return out
}

func fileNoteStates(t *testing.T, r *Registry, runID int64, path string) map[string]string {
	t.Helper()
	notes, err := r.AgentNotesInFile(context.Background(), runID, path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, n := range notes {
		out[n.Text] = n.State
	}
	return out
}

// TestNoteStaleOrphanedAndConfirmed: a note whose symbol's body changed reads
// stale (shown, never as current), one whose symbol is gone reads orphaned,
// one on an untouched symbol stays current, and a confirm makes a stale note
// current again.
func TestNoteStaleOrphanedAndConfirmed(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	for _, name := range []string{"Save", "Load", "Keep"} {
		if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids[name], Text: name + " note", Session: "s1"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := noteStates(t, r, runID, ids["Save"]); len(got) != 1 || got[0] != "Save note=current" {
		t.Fatalf("notes of Save = %v", got)
	}
	// Save's body changes, Load is deleted, Keep is untouched.
	edited := noteSyms(map[string]int64{"Save": 99, "Keep": 3})
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	// Stale before any index pass reconciles: the read compares digests.
	if got := noteStates(t, r, runID, ids["Save"]); len(got) != 1 || got[0] != "Save note=stale" {
		t.Fatalf("notes of a changed Save = %v, want stale", got)
	}
	if got := noteStates(t, r, runID, ids["Keep"]); len(got) != 1 || got[0] != "Keep note=current" {
		t.Fatalf("notes of an untouched Keep = %v, want current", got)
	}
	rec, err := r.ReconcileNotes(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if rec != (NoteReconcile{Stale: 1, Orphaned: 1}) {
		t.Errorf("reconcile = %+v, want 1 stale (Save) and 1 orphaned (Load), none deleted", rec)
	}
	want := map[string]string{"Save note": NoteStale, "Load note": NoteOrphaned, "Keep note": NoteCurrent}
	if got := fileNoteStates(t, r, runID, "a.go"); len(got) != 3 || got["Save note"] != want["Save note"] ||
		got["Load note"] != want["Load note"] || got["Keep note"] != want["Keep note"] {
		t.Errorf("notes in a.go = %v, want %v", got, want)
	}
	if got := fileNoteStates(t, r, runID, "b.go"); len(got) != 0 {
		t.Errorf("notes in b.go = %v, want none", got)
	}
	n, err := r.ConfirmNotes(ctx, runID, ids["Save"])
	if err != nil || n != 1 {
		t.Fatalf("confirm = %d, %v; want 1", n, err)
	}
	if got := noteStates(t, r, runID, ids["Save"]); len(got) != 1 || got[0] != "Save note=current" {
		t.Fatalf("notes of Save after confirm = %v, want current", got)
	}
	notes, _ := r.AgentNotesFor(ctx, runID, ids["Save"])
	if notes[0].ConfirmedAt == 0 {
		t.Error("a confirmed note has no confirmed_at")
	}
}

// TestOrphanedNoteKeptThenDeleted: an orphaned note survives passes inside the
// retention, comes back if its symbol does, and is deleted after it.
func TestOrphanedNoteKeptThenDeleted(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	if _, err := r.AddAgentNote(ctx, runID, NewNote{SymbolID: ids["Load"], Text: "Load note", Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	gone := noteSyms(map[string]int64{"Save": 1, "Keep": 3})
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, gone, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if rec, err := r.ReconcileNotes(ctx, runID); err != nil || rec.Orphaned != 1 || rec.Deleted != 0 {
		t.Fatalf("first pass = %+v, %v", rec, err)
	}
	// Back again within the retention: current, orphan time cleared.
	back := noteSyms(map[string]int64{"Save": 1, "Load": 2, "Keep": 3})
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a1"}, back, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if rec, err := r.ReconcileNotes(ctx, runID); err != nil || rec != (NoteReconcile{}) {
		t.Fatalf("pass with Load back = %+v, %v", rec, err)
	}
	if got := fileNoteStates(t, r, runID, "a.go"); got["Load note"] != NoteCurrent {
		t.Fatalf("Load note = %q, want current", got["Load note"])
	}
	// Gone again, and still gone past the retention: deleted.
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, noteSyms(map[string]int64{"Save": 1}), nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReconcileNotes(ctx, runID); err != nil {
		t.Fatal(err)
	}
	r.now = func() int64 { return 1_700_000_000 + NoteOrphanRetention + 1 }
	if rec, err := r.ReconcileNotes(ctx, runID); err != nil || rec.Deleted != 1 {
		t.Fatalf("pass past the retention = %+v, %v; want 1 deleted", rec, err)
	}
	if got := fileNoteStates(t, r, runID, "a.go"); len(got) != 0 {
		t.Errorf("notes left in a.go = %v", got)
	}
}

// TestLLMNoteStates: a model-written note carries the symbol's digest; it
// reads stale once the symbol changes, unverified when it has no digest (one
// written before digests were kept), and current again after a confirm.
func TestLLMNoteStates(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := noteFixture(t)
	key, digest, err := r.NoteIdentity(ctx, runID, ids["Save"])
	if err != nil || key == "" || digest == "" {
		t.Fatalf("identity = %q %q %v", key, digest, err)
	}
	if _, err := r.AddLLMNote(ctx, LLMNote{SymbolKey: key, Digest: digest, Text: "saves the order"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddLLMNote(ctx, LLMNote{SymbolKey: key, Kind: LLMNoteRemark, Text: "older remark"}); err != nil {
		t.Fatal(err)
	}
	states := func() map[string]string {
		notes, err := r.LLMNotesFor(ctx, runID, key)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, n := range notes {
			out[n.Kind] = n.State
		}
		return out
	}
	if got := states(); got[LLMNoteSummary] != NoteCurrent || got[LLMNoteRemark] != NoteUnverified {
		t.Fatalf("states = %v, want summary current and remark unverified", got)
	}
	edited := noteSyms(map[string]int64{"Save": 99, "Load": 2, "Keep": 3})
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil, WithStableIdentity()); err != nil {
		t.Fatal(err)
	}
	if got := states(); got[LLMNoteSummary] != NoteStale || got[LLMNoteRemark] != NoteUnverified {
		t.Fatalf("states after the edit = %v, want summary stale and remark unverified", got)
	}
	if n, err := r.ConfirmNotes(ctx, runID, ids["Save"]); err != nil || n != 2 {
		t.Fatalf("confirm = %d, %v; want 2", n, err)
	}
	if got := states(); got[LLMNoteSummary] != NoteCurrent || got[LLMNoteRemark] != NoteCurrent {
		t.Fatalf("states after confirm = %v, want both current", got)
	}
}
