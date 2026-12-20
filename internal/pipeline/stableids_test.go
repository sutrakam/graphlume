package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// Stable symbol ids across an incremental update (engine v2): a changed
// file's definitions stay on their rows, so edges from files that did not
// change stay too.

var stableTree = map[string]string{
	"go.mod": "module example.com/p\n\ngo 1.22\n",
	"a.go":   "package p\n\nfunc Target() int {\n\treturn 1\n}\n\nfunc Other() int {\n\treturn 2\n}\n",
	"b.go":   "package p\n\nfunc Caller() int {\n\treturn Target()\n}\n",
}

// idsIn is the id of every definition of path, by name.
func (h *harness) idsIn(path string) map[string]int64 {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT s.name, s.id FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND f.path = ? AND s.stable_key IS NOT NULL`, h.runID, path)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var id int64
		if err := rows.Scan(&name, &id); err != nil {
			h.t.Fatal(err)
		}
		out[name] = id
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// callEdges is every CALLS edge from src to a definition named dst, as
// "dst id/source".
func (h *harness) callEdges(src, dst string) []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT e.dst_id, e.source FROM edges_v e
		  JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'CALLS' AND s.name = ? AND d.name = ?
		 ORDER BY e.dst_id`, h.runID, src, dst)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id int64
		var source string
		if err := rows.Scan(&id, &source); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d/%s", id, source))
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func stableHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, stableTree)
	h.resolveAll()
	if got := h.callEdges("Caller", "Target"); len(got) != 1 {
		t.Fatalf("before any edit: Caller -> Target edges %v, want one", got)
	}
	return h
}

func TestEditKeepsSymbolIDs(t *testing.T) {
	h := stableHarness(t)
	before := h.idsIn("a.go")
	edges := h.callEdges("Caller", "Target")
	// Body edits, and every line moves down.
	h.write("a.go", "package p\n\n// Target is edited.\nfunc Target() int {\n\tx := 1\n\treturn x\n}\n\nfunc Other() int {\n\treturn 3\n}\n")
	stats := h.syncWith(EngineV2)
	if stats.IdentityFallbacks != 0 {
		t.Fatalf("%d identity fallbacks, want none", stats.IdentityFallbacks)
	}
	after := h.idsIn("a.go")
	if len(before) == 0 || len(after) != len(before) {
		t.Fatalf("a.go definitions %v after the edit, want the same set as %v", after, before)
	}
	for name, id := range before {
		if after[name] != id {
			t.Errorf("%s: id %d after a body edit, want its old %d", name, after[name], id)
		}
	}
	if got := h.callEdges("Caller", "Target"); !slices.Equal(got, edges) {
		t.Errorf("Caller -> Target %v after the edit, want the kept %v", got, edges)
	}
}

// TestRenameRebindsCallers: a renamed function has a new stable key, so its
// old row goes and its callers lose their edge; renamed back it is a new row,
// and the unchanged caller binds to it, never to the deleted id.
func TestRenameRebindsCallers(t *testing.T) {
	h := stableHarness(t)
	oldID := h.idsIn("a.go")["Target"]

	h.write("a.go", "package p\n\nfunc Renamed() int {\n\treturn 1\n}\n\nfunc Other() int {\n\treturn 2\n}\n")
	h.syncWith(EngineV2)
	if _, ok := h.idsIn("a.go")["Target"]; ok {
		t.Fatal("Target is still defined after the rename")
	}
	if got := h.callEdges("Caller", "Target"); len(got) != 0 {
		t.Errorf("Caller -> Target %v after the rename, want none", got)
	}
	if got := h.callEdges("Caller", "Renamed"); len(got) != 0 {
		t.Errorf("Caller -> Renamed %v: the caller still calls Target", got)
	}
	var dangling int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT count(*) FROM edges_v WHERE index_run_id = ? AND (src_id = ?1 OR dst_id = ?1)`, h.runID, oldID).Scan(&dangling); err != nil {
		t.Fatal(err)
	}
	if dangling != 0 {
		t.Errorf("%d edges still point at the deleted row %d", dangling, oldID)
	}

	h.write("a.go", stableTree["a.go"])
	h.syncWith(EngineV2)
	newID := h.idsIn("a.go")["Target"]
	if newID == 0 || newID == oldID {
		t.Fatalf("Target id %d after the rename back; want a new row (old %d)", newID, oldID)
	}
	got := h.callEdges("Caller", "Target")
	if len(got) != 1 || !strings.HasPrefix(got[0], fmt.Sprintf("%d/", newID)) {
		t.Errorf("Caller -> Target %v after the rename back, want one edge to the new row %d", got, newID)
	}
}

// TestOldIndexStillAnswers: an index written before stable keys existed (every
// key NULL) is brought up to date in place; the symbol and callers answers
// read the same before and after an edit, ids included.
func TestOldIndexStillAnswers(t *testing.T) {
	h := stableHarness(t)
	ctx := context.Background()
	if _, err := h.db.ExecContext(ctx, `UPDATE symbols SET stable_key = NULL`); err != nil {
		t.Fatal(err)
	}
	answers := func() (registry.SymbolHit, []string) {
		t.Helper()
		hits, err := h.reg.FindSymbolsByName(ctx, h.runID, "Target", "", 10)
		if err != nil || len(hits) != 1 {
			t.Fatalf("symbol Target: %v, %v; want one hit", hits, err)
		}
		in, err := h.reg.IncomingEdges(ctx, h.runID, hits[0].ID, 50, registry.EdgeFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var callers []string
		for _, e := range in {
			callers = append(callers, fmt.Sprintf("%d %s %s %s %s", e.SrcID, e.SrcQualified, e.SrcPath, e.Kind, e.Confidence))
		}
		return hits[0], callers
	}
	symBefore, callersBefore := answers()

	// Other's body, below Target: Target's lines do not move.
	h.write("a.go", "package p\n\nfunc Target() int {\n\treturn 1\n}\n\nfunc Other() int {\n\treturn 4\n}\n")
	if st := h.syncWith(EngineV2); st.IdentityFallbacks != 0 {
		t.Fatalf("%d identity fallbacks", st.IdentityFallbacks)
	}
	symAfter, callersAfter := answers()
	if fmt.Sprintf("%+v", symAfter) != fmt.Sprintf("%+v", symBefore) {
		t.Errorf("symbol Target\n after:  %+v\n before: %+v", symAfter, symBefore)
	}
	if len(callersBefore) == 0 || !slices.Equal(callersAfter, callersBefore) {
		t.Errorf("callers of Target\n after:  %v\n before: %v", callersAfter, callersBefore)
	}
}

// TestEditKeepsIncomingExactEdges: a compiler-proven edge from an unchanged
// file into an edited one keeps its row and source=compiler, lowered to high
// with the reason (the proof predates the edit; registry.LowerEdited), and the
// cached compiler index is not read again: there is nothing to restore.
func TestEditKeepsIncomingExactEdges(t *testing.T) {
	h, _ := restoreRepo(t)
	ctx := context.Background()
	var edgeID int64
	if err := h.db.QueryRowContext(ctx, `
		SELECT e.id FROM edges_v e JOIN symbols s ON s.id = e.src_id
		 WHERE e.index_run_id = ? AND s.name = 'caller' AND e.source = 'compiler'`, h.runID).Scan(&edgeID); err != nil {
		t.Fatal(err)
	}
	// A line added above the definition, and a body edit.
	h.write("src/other.rs", "// edited\npub fn target() {\n    let _x = 1;\n}\n")
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Root: h.root, Engine: EngineV2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Modified != 1 {
		t.Fatalf("stats = %+v, want one file modified", stats)
	}
	var source, confidence string
	if err := h.db.QueryRowContext(ctx, `SELECT source, confidence FROM edges_v WHERE id = ?`, edgeID).Scan(&source, &confidence); err != nil {
		t.Fatalf("the compiler edge %d is gone: %v", edgeID, err)
	}
	if source != "compiler" || confidence != "high" {
		t.Errorf("edge %d is %s/%s, want compiler/high: its proof predates the edit", edgeID, source, confidence)
	}
	if n, d := h.pendingFrom("caller"); n != 1 || d != restoredDetail {
		t.Errorf("lowered edges from caller: %d %q, want 1 %q", n, d, restoredDetail)
	}
	if stats.CompilerProofProjects != 0 || stats.CompilerProofRestored != 0 {
		t.Errorf("restore read %d indexes and put back %d edges; want none: no edge was lost",
			stats.CompilerProofProjects, stats.CompilerProofRestored)
	}
}

// Child process of TestCrashDuringInPlaceUpdateLeavesOldState.
const envStableChild = "GRAPHLUME_STABLEID_CHILD"

// TestCrashDuringInPlaceUpdateLeavesOldState: a process killed just before
// the in-place write of a changed file commits leaves the file's rows, ids,
// keys and every edge as they were, and the next update completes it.
func TestCrashDuringInPlaceUpdateLeavesOldState(t *testing.T) {
	if os.Getenv(envStableChild) != "" {
		h := openAt(t, os.Getenv(envCrashDB), os.Getenv(envCrashRoot))
		run, err := h.reg.CurrentRun(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Refresh(context.Background(), h.reg, run.ID, h.walker,
			RefreshOptions{RunningAs: harnessBuild, Engine: EngineV2}); err != nil {
			t.Fatal(err)
		}
		return
	}
	root := t.TempDir()
	writeTree(t, root, stableTree)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	h := fullIndexAt(t, dbPath, root)
	snapshot := func(h *harness) []string {
		t.Helper()
		rows, err := h.db.QueryContext(context.Background(), `
			SELECT 's', id, COALESCE(stable_key, ''), start_line, name FROM symbols
			UNION ALL
			SELECT 'e', id, kind || ' ' || src_id || '>' || dst_id, evidence_line, source FROM edges_v
			ORDER BY 1, 2`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var tag, key, name string
			var id, line int64
			if err := rows.Scan(&tag, &id, &key, &line, &name); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s %d %q %d %s", tag, id, key, line, name))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := snapshot(h)
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}

	writeTree(t, root, map[string]string{"a.go": "package p\n\n// edited\nfunc Target() int {\n\treturn 5\n}\n\nfunc Other() int {\n\treturn 2\n}\n"})
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashDuringInPlaceUpdateLeavesOldState$", "-test.count=1") //nolint:gosec // G204: this test binary
	cmd.Env = append(os.Environ(), envStableChild+"=1", envCrashDB+"="+dbPath, envCrashRoot+"="+root,
		store.EnvCrashpoint+"=registry.(*Registry).ApplyFile|pre-commit|1")
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != store.CrashExitCode {
		t.Fatalf("child did not stop at the crash point (err %v):\n%s", err, out)
	}

	h = openAt(t, dbPath, root)
	if after := snapshot(h); !slices.Equal(after, before) {
		t.Fatalf("the index changed under a crashed update:\n after:  %v\n before: %v", after, before)
	}
	run, err := h.reg.CurrentRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	ids := h.idsIn("a.go")
	h.syncWith(EngineV2)
	for name, id := range ids {
		if got := h.idsIn("a.go")[name]; got != id {
			t.Errorf("%s: id %d after the update completed, want %d", name, got, id)
		}
	}
}

// TestEditThatAddsADefinitionStillRestores: when an in-place replacement
// creates a definition, the cached index is still read, as engine v1 always
// did, and the compiler's edge stays in place, lowered to high with the reason
// until a resolve proves it against the edited file.
func TestEditThatAddsADefinitionStillRestores(t *testing.T) {
	h, _ := restoreRepo(t)
	h.write("src/other.rs", "// edited\npub fn target() {\n}\nmod inner {\n    pub fn target() {\n    }\n}\n")
	stats, err := Refresh(context.Background(), h.reg, h.runID, h.walker,
		RefreshOptions{RunningAs: harnessBuild, Root: h.root, Engine: EngineV2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.CompilerProofProjects != 1 {
		t.Errorf("restore read %d indexes, want the one project: a definition was added", stats.CompilerProofProjects)
	}
	if n, d := h.pendingFrom("caller"); n != 1 || d != restoredDetail {
		t.Errorf("lowered edges from caller: %d %q, want 1 %q", n, d, restoredDetail)
	}
}
