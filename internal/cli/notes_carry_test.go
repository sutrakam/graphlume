package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// withIndex opens the index at path for one test step and closes it after.
func withIndex(t *testing.T, path string, fn func(ctx context.Context, db *store.DB, reg *registry.Registry)) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	fn(ctx, db, registry.New(db))
}

// addNoteOnSave stores an agent note and an annotate note about shop.go's Save.
func addNoteOnSave(t *testing.T, path, text string) {
	t.Helper()
	withIndex(t, path, func(ctx context.Context, _ *store.DB, reg *registry.Registry) {
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			t.Fatal(err)
		}
		hits, err := reg.FindSymbolsByName(ctx, run.ID, "Save", "", 1)
		if err != nil || len(hits) == 0 {
			t.Fatalf("find Save: %v %v", hits, err)
		}
		if _, err := reg.BackfillStableKeys(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddAgentNote(ctx, run.ID, registry.NewNote{SymbolID: hits[0].ID, Text: text, Session: "s1"}); err != nil {
			t.Fatal(err)
		}
		key, digest, err := reg.NoteIdentity(ctx, run.ID, hits[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddLLMNote(ctx, registry.LLMNote{SymbolKey: key, Digest: digest, Text: text + " (llm)"}); err != nil {
			t.Fatal(err)
		}
	})
}

// shopNotes is every agent note in shop.go with its state, and the state of
// each annotate note about Save, keyed by text.
func shopNotes(t *testing.T, path string) map[string]string {
	t.Helper()
	out := map[string]string{}
	withIndex(t, path, func(ctx context.Context, db *store.DB, reg *registry.Registry) {
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			t.Fatal(err)
		}
		notes, err := reg.AgentNotesInFile(ctx, run.ID, "shop.go")
		if err != nil {
			t.Fatal(err)
		}
		keys := map[string]bool{}
		for _, n := range notes {
			out[n.Text] = n.State
			keys[n.SymbolKey] = true
		}
		for k := range keys {
			llm, err := reg.LLMNotesFor(ctx, run.ID, k)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range llm {
				out[n.Text] = n.State
			}
		}
	})
	return out
}

// TestInitForceKeepsNotes: agent and annotate notes are carried across
// init --force like invariants, and read current against the rebuilt index.
func TestInitForceKeepsNotes(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	addNoteOnSave(t, dbPath, "Save never retries")
	if out, err := run(t, root, "init", "--force"); err != nil {
		t.Fatalf("init --force: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	got := shopNotes(t, dbPath)
	if got["Save never retries"] != registry.NoteCurrent || got["Save never retries (llm)"] != registry.NoteCurrent {
		t.Fatalf("notes after init --force and index = %v, want both current", got)
	}
}

// TestPullKeepsYourNotesNotTheirs: installing a pulled index carries this
// machine's notes into it, and drops the notes the pulled index brought.
func TestPullKeepsYourNotesNotTheirs(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	art := exportTo(t, root)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	addNoteOnSave(t, filepath.Join(art, "index.db"), "theirs: Save is slow")
	addNoteOnSave(t, dbPath, "mine: Save never retries")

	raw, err := os.ReadFile(filepath.Join(art, "index.db"))
	must(t, err)
	candidate := filepath.Join(root, IndexDir, "candidate.db")
	must(t, os.WriteFile(candidate, raw, 0o600))
	if err := installIndex(context.Background(), candidate, dbPath); err != nil {
		t.Fatalf("install: %v", err)
	}
	got := shopNotes(t, dbPath)
	if got["mine: Save never retries"] != registry.NoteCurrent || got["mine: Save never retries (llm)"] != registry.NoteCurrent {
		t.Errorf("your notes after the pull = %v, want both current", got)
	}
	for _, theirs := range []string{"theirs: Save is slow", "theirs: Save is slow (llm)"} {
		if _, ok := got[theirs]; ok {
			t.Errorf("the pulled index's note %q was installed: %v", theirs, got)
		}
	}
}

// TestPullDropsThePublishersInvariants: a pulled index arrives with the
// invariants of whoever exported it; installing it drops them and carries
// this machine's in.
func TestPullDropsThePublishersInvariants(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	art := exportTo(t, root)
	withIndex(t, filepath.Join(art, "index.db"), func(ctx context.Context, db *store.DB, _ *registry.Registry) {
		if _, err := db.Writer().ExecContext(ctx, `
			INSERT INTO invariants(id, target_kind, target_key, title, body, severity, status, proposed_by, approved_by, created_at, updated_at)
			VALUES ('inv_theirs', 'repo', '*', 'theirs-rule', 'their rule', 'warn', 'approved', 'human:them', 'human:them', 1, 1)`); err != nil {
			t.Fatal(err)
		}
	})
	addInvariant(t, root, "mine-rule")
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	raw, err := os.ReadFile(filepath.Join(art, "index.db"))
	must(t, err)
	candidate := filepath.Join(root, IndexDir, "candidate.db")
	must(t, os.WriteFile(candidate, raw, 0o600))
	if err := installIndex(context.Background(), candidate, dbPath); err != nil {
		t.Fatalf("install: %v", err)
	}
	got := listInvariants(t, root)
	if !strings.Contains(got, "mine-rule") {
		t.Errorf("your invariant was lost on install: %s", got)
	}
	if strings.Contains(got, "theirs-rule") {
		t.Errorf("the pulled index's invariant was installed: %s", got)
	}
}
