package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

const (
	builtSHA = "1111111111111111111111111111111111111111"
	headSHA  = "2222222222222222222222222222222222222222"
)

func TestHandoffParseUnifiedDiff(t *testing.T) {
	parallelTest(t)
	diff := `diff --git a/pkg/auth/login.go b/pkg/auth/login.go
index 111..222 100644
--- a/pkg/auth/login.go
+++ b/pkg/auth/login.go
@@ -42,3 +42,5 @@ func Login() {
@@ -80,0 +82,4 @@ func NewHelper() {
diff --git a/pkg/auth/old.go b/pkg/auth/old.go
deleted file mode 100644
--- a/pkg/auth/old.go
+++ /dev/null
@@ -1,10 +0,0 @@
diff --git a/pkg/a.go b/pkg/b.go
similarity index 100%
rename from pkg/a.go
rename to pkg/b.go
diff --git a/new.go b/new.go
new file mode 100644
--- /dev/null
+++ b/new.go
@@ -0,0 +1,3 @@
`
	files := parseUnifiedDiff(diff)
	if len(files) != 4 {
		t.Fatalf("want 4 files, got %d: %+v", len(files), files)
	}
	login := files[0]
	if login.OldPath != "pkg/auth/login.go" || len(login.Hunks) != 2 ||
		login.Hunks[0] != (diffHunk{42, 3, 42, 5}) || login.Hunks[1] != (diffHunk{80, 0, 82, 4}) {
		t.Fatalf("login.go: %+v", login)
	}
	if old := files[1]; !old.deleted() || old.OldPath != "pkg/auth/old.go" || len(old.Hunks) != 1 {
		t.Fatalf("a deleted file must keep its old path and hunks: %+v", old)
	}
	if mv := files[2]; !mv.renamed() || mv.OldPath != "pkg/a.go" || mv.NewPath != "pkg/b.go" {
		t.Fatalf("rename: %+v", mv)
	}
	if nw := files[3]; !nw.added() || nw.NewPath != "new.go" {
		t.Fatalf("added: %+v", nw)
	}
}

// TestHandoffParseUnifiedDiffIgnoresHeaderLikeBodyLines: with --unified=0
// a removed SQL/Lua/Haskell comment ("-- text") is emitted as "--- text" and
// an added "++ text" as "+++ text". Inside a hunk those are content, not file
// headers, and must not overwrite the file's paths.
func TestHandoffParseUnifiedDiffIgnoresHeaderLikeBodyLines(t *testing.T) {
	parallelTest(t)
	diff := `diff --git a/m.lua b/m.lua
index 111..222 100644
--- a/m.lua
+++ b/m.lua
@@ -3 +2,0 @@ local M = {}
--- Greets a user.
@@ -8 +7 @@ function M.bye(name)
-  return "bye " .. name
+  return "goodbye " .. name
diff --git a/m.sql b/m.sql
index 333..444 100644
--- a/m.sql
+++ b/m.sql
@@ -2 +2 @@ CREATE TABLE a (id int);
--- drop the old index
+++ keep the old index
`
	files := parseUnifiedDiff(diff)
	if len(files) != 2 {
		t.Fatalf("want 2 files, got %d: %+v", len(files), files)
	}
	lua := files[0]
	if lua.OldPath != "m.lua" || lua.NewPath != "m.lua" || lua.renamed() {
		t.Fatalf("a removed '-- ' line rewrote the file's paths: %+v", lua)
	}
	if len(lua.Hunks) != 2 || lua.Hunks[0] != (diffHunk{3, 1, 2, 0}) || lua.Hunks[1] != (diffHunk{8, 1, 7, 1}) {
		t.Fatalf("m.lua hunks: %+v", lua.Hunks)
	}
	sql := files[1]
	if sql.OldPath != "m.sql" || sql.NewPath != "m.sql" || sql.renamed() || len(sql.Hunks) != 1 {
		t.Fatalf("header-like body lines rewrote m.sql: %+v", sql)
	}
}

// newHandoffServer is a server over seedChain whose index was built at
// builtSHA.
func newHandoffServer(t *testing.T) *Server {
	t.Helper()
	return newHandoffServerWith(t, nil)
}

// newHandoffServerWith is newHandoffServer with a Refresher.
func newHandoffServerWith(t *testing.T, refresher Refresher) *Server {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", builtSHA)
	if err != nil {
		t.Fatal(err)
	}
	seedChain(ctx, reg, run.ID)
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.MCPProfile = config.MCPFull
	srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: cfg, Refresher: refresher})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

// fakeGit answers rev-parse from refs (a missing ref fails), and returns
// diff for any base.
func fakeGit(refs map[string]string, diff string, diffedAgainst *string) handoffGit {
	return handoffGit{
		revParse: func(_ context.Context, _, rev string) (string, error) {
			if sha, ok := refs[rev]; ok {
				return sha, nil
			}
			return "", errors.New("unknown revision")
		},
		diff: func(_ context.Context, _, base string) ([]byte, error) {
			if diffedAgainst != nil {
				*diffedAgainst = base
			}
			return []byte(diff), nil
		},
		status: func(context.Context, string) ([]acquiregit.StatusEntry, []byte, error) {
			return []acquiregit.StatusEntry{{X: '?', Y: '?', Path: "scratch.go"}}, nil, nil
		},
		// The base holds what seedChain indexed.
		baseHashes: func(_ context.Context, _, _ string, paths []string) (map[string][]string, error) {
			seeded := map[string]string{"svc/flow.go": "c1", "svc/store.go": "c2"}
			out := map[string][]string{}
			for _, p := range paths {
				if h, ok := seeded[p]; ok {
					out[p] = []string{h}
				}
			}
			return out, nil
		},
	}
}

func runHandoff(t *testing.T, srv *Server, args handoffArgs, g handoffGit) (*HandoffCapsule, string) {
	t.Helper()
	res, resp, err := srv.buildHandoffWith(context.Background(), nil, args, g)
	if err != nil {
		t.Fatal(err)
	}
	if res != nil && res.IsError {
		t.Fatalf("handoff failed: %+v", res.Content)
	}
	if resp == nil || resp.Handoff == nil {
		t.Fatal("no capsule in the response")
	}
	// The structured answer holds the whole capsule, which the portal shows
	// and copies; the text prints each line, with no U+FFFD where a line
	// break was (E2E D19).
	if !strings.Contains(resp.Summary, "\n") {
		t.Errorf("the structured summary is not the whole capsule: %q", resp.Summary)
	}
	text := resp.RenderText()
	if strings.Contains(text, controlReplacement) {
		t.Errorf("the handoff text has U+FFFD where a line break was:\n%s", text)
	}
	for _, l := range reportLines(resp.Summary)[1:] {
		if !strings.Contains(text, "note: "+singleLine(l)+"\n") {
			t.Errorf("the handoff text lacks the capsule line %q", l)
		}
	}
	return resp.Handoff, strings.Join(append([]string{resp.Summary}, resp.Notes...), "\n") + "\n"
}

// The middle function (svc/flow.go:20-30) is edited.
const editMiddle = `diff --git a/svc/flow.go b/svc/flow.go
--- a/svc/flow.go
+++ b/svc/flow.go
@@ -22,2 +22,3 @@ func middle() {
`

// TestHandoffStaleFallbackDoesNotMapLines: the revision the index was built
// at is gone, so the diff falls back to HEAD, whose line numbers are not the
// index's. Nothing may be mapped onto indexed definitions.
func TestHandoffStaleFallbackDoesNotMapLines(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	var against string
	c, text := runHandoff(t, srv, handoffArgs{}, fakeGit(map[string]string{"HEAD": headSHA}, editMiddle, &against))
	if against != headSHA {
		t.Fatalf("diffed against %q, want the HEAD fallback", against)
	}
	if c.LineMapping != mappingUnaligned || len(c.ChangedSymbols) != 0 {
		t.Fatalf("stale fallback mapped lines: mapping %q, changed %+v", c.LineMapping, c.ChangedSymbols)
	}
	if len(c.ChangedFiles) != 1 || c.ChangedFiles[0] != "modified svc/flow.go" {
		t.Fatalf("changed files = %v, want svc/flow.go listed", c.ChangedFiles)
	}
	if !strings.Contains(text, mappingUnaligned) || !strings.Contains(text, "not in this repository") {
		t.Fatalf("the text must say why nothing was mapped:\n%s", text)
	}
	for _, k := range []string{"changed_symbols", "exact_callers", "inferred_callers", "recommended_tests"} {
		if !strings.Contains(strings.Join(c.Unresolved, ","), k) {
			t.Errorf("section %s must be marked unresolved: %v", k, c.Unresolved)
		}
	}

	// Aligned: the built revision is reachable, and the same diff maps.
	c, _ = runHandoff(t, srv, handoffArgs{}, fakeGit(map[string]string{"HEAD": headSHA, builtSHA: builtSHA}, editMiddle, &against))
	if against != builtSHA || c.LineMapping != mappingAligned || len(c.ChangedSymbols) != 1 || c.ChangedSymbols[0].Name != "middle" {
		t.Fatalf("aligned diff: against %q, mapping %q, changed %+v", against, c.LineMapping, c.ChangedSymbols)
	}
	if !c.IndexStale {
		t.Fatal("HEAD differs from the built revision: the capsule must say the index is stale")
	}

	// An explicit base other than the built revision is unaligned too.
	c, _ = runHandoff(t, srv, handoffArgs{Base: "HEAD"}, fakeGit(map[string]string{"HEAD": headSHA, builtSHA: builtSHA}, editMiddle, nil))
	if c.LineMapping != mappingUnaligned || len(c.ChangedSymbols) != 0 {
		t.Fatalf("base HEAD != built revision: mapping %q, changed %+v", c.LineMapping, c.ChangedSymbols)
	}
}

// TestHandoffDeletedFunctionReportsCallers: a deleted file's definitions and
// a function removed from a file are reported as deleted, first, with the
// callers that now call nothing.
func TestHandoffDeletedFunctionReportsCallers(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	refs := map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}

	// svc/store.go, which holds leaf (called by middle), is deleted.
	deleteFile := `diff --git a/svc/store.go b/svc/store.go
deleted file mode 100644
--- a/svc/store.go
+++ /dev/null
@@ -1,12 +0,0 @@
`
	c, text := runHandoff(t, srv, handoffArgs{}, fakeGit(refs, deleteFile, nil))
	if len(c.ChangedSymbols) == 0 || c.ChangedSymbols[0].Change != "deleted" {
		t.Fatalf("changed = %+v, want deleted definitions first", c.ChangedSymbols)
	}
	if !hasCaller(c, "middle", "leaf") {
		t.Fatalf("leaf was deleted; its caller middle must be reported: exact %+v inferred %+v", c.ExactCallers, c.InferredCallers)
	}
	if !strings.Contains(text, "deleted leaf") || !strings.Contains(text, "deleted svc/store.go") {
		t.Fatalf("text:\n%s", text)
	}

	// middle (svc/flow.go:20-30) is removed by a pure deletion.
	removeMiddle := `diff --git a/svc/flow.go b/svc/flow.go
--- a/svc/flow.go
+++ b/svc/flow.go
@@ -20,11 +19,0 @@ func entry() {
`
	c, _ = runHandoff(t, srv, handoffArgs{}, fakeGit(refs, removeMiddle, nil))
	if len(c.ChangedSymbols) != 1 || c.ChangedSymbols[0].Name != "middle" || c.ChangedSymbols[0].Change != "deleted" {
		t.Fatalf("changed = %+v, want middle deleted", c.ChangedSymbols)
	}
	if !hasCaller(c, "entry", "middle") {
		t.Fatalf("middle was removed; its caller entry must be reported: %+v %+v", c.ExactCallers, c.InferredCallers)
	}

	// A rename keeps the old path for mapping and names both.
	rename := `diff --git a/svc/flow.go b/svc/flow2.go
similarity index 90%
rename from svc/flow.go
rename to svc/flow2.go
--- a/svc/flow.go
+++ b/svc/flow2.go
@@ -22,2 +22,3 @@ func middle() {
`
	c, _ = runHandoff(t, srv, handoffArgs{}, fakeGit(refs, rename, nil))
	if len(c.ChangedSymbols) != 1 || c.ChangedSymbols[0].Name != "middle" {
		t.Fatalf("a renamed file's edit must map onto its old path's definitions: %+v", c.ChangedSymbols)
	}
	if len(c.ChangedFiles) != 1 || c.ChangedFiles[0] != "renamed svc/flow.go -> svc/flow2.go" {
		t.Fatalf("changed files = %v", c.ChangedFiles)
	}
}

// TestHandoffIndexOfOtherContentIsNotAligned: the index was built at the
// base revision's commit, but from a working tree whose files differed from
// it (index, watch and refresh read the disk and stamp HEAD). Its line
// numbers are not the base's, so nothing may be mapped, and a failed check is
// not taken as a match.
func TestHandoffIndexOfOtherContentIsNotAligned(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	refs := map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}

	g := fakeGit(refs, editMiddle, nil)
	g.baseHashes = func(context.Context, string, string, []string) (map[string][]string, error) {
		return map[string][]string{"svc/flow.go": {"not-c1"}}, nil
	}
	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingUnaligned || len(c.ChangedSymbols) != 0 {
		t.Fatalf("index of other content mapped lines: mapping %q, changed %+v", c.LineMapping, c.ChangedSymbols)
	}
	if !strings.Contains(text, "svc/flow.go") || !strings.Contains(text, "uncommitted") {
		t.Fatalf("the text must name the file and why:\n%s", text)
	}
	if !strings.Contains(strings.Join(c.Unresolved, ","), "changed_symbols") {
		t.Fatalf("changed definitions must be unresolved: %v", c.Unresolved)
	}

	g.baseHashes = func(context.Context, string, string, []string) (map[string][]string, error) {
		return nil, errors.New("cat-file boom")
	}
	c, text = runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingUnaligned || len(c.ChangedSymbols) != 0 || !strings.Contains(text, "cat-file boom") {
		t.Fatalf("an unverifiable index was mapped: mapping %q, changed %+v\n%s", c.LineMapping, c.ChangedSymbols, text)
	}
}

func TestHandoffContentHashCandidates(t *testing.T) {
	parallelTest(t)
	lf := []byte("a\nb\n")
	got := contentHashCandidates(lf)
	if len(got) != 2 || got[0] != fs.HashBytes(lf) || got[1] != fs.HashBytes([]byte("a\r\nb\r\n")) {
		t.Fatalf("candidates for an LF blob = %v", got)
	}
	if got := contentHashCandidates([]byte("no newline")); len(got) != 1 {
		t.Fatalf("a blob with no newline has one form: %v", got)
	}
}

func hasCaller(c *HandoffCapsule, name, of string) bool {
	for _, x := range append(append([]HandoffCaller(nil), c.ExactCallers...), c.InferredCallers...) {
		if x.Name == name && x.Of == of {
			return true
		}
	}
	return false
}

// A failed git step is a caveat, and untracked files are listed.
func TestHandoffSurfacesGitFailures(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	g := fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, "", nil)
	g.diff = func(context.Context, string, string) ([]byte, error) { return nil, errors.New("boom") }
	g.status = func(context.Context, string) ([]acquiregit.StatusEntry, []byte, error) {
		return nil, nil, errors.New("status boom")
	}
	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingUnavailable {
		t.Fatalf("mapping = %q, want unavailable", c.LineMapping)
	}
	for _, want := range []string{"git diff against", "boom", "git status failed"} {
		if !strings.Contains(text, want) {
			t.Errorf("text does not carry %q:\n%s", want, text)
		}
	}

	c, _ = runHandoff(t, srv, handoffArgs{}, fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, "", nil))
	if len(c.UnindexedChanges) != 1 || !strings.Contains(c.UnindexedChanges[0], "scratch.go") {
		t.Fatalf("untracked files must be listed: %v", c.UnindexedChanges)
	}
}

func TestHandoffRefusesBadArguments(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	for _, args := range []handoffArgs{{Base: "--output=/tmp/x"}, {Budget: 5}, {Budget: 1 << 20}} {
		res, _, _ := srv.buildHandoffWith(context.Background(), nil, args, realHandoffGit)
		if res == nil || !res.IsError {
			t.Errorf("handoff %+v was accepted", args)
		}
	}
}

// TestHandoffRefusesAnUnresolvableBase: a base git cannot resolve while git
// works (HEAD resolves) is a wrong argument, refused as invalid_argument, not
// a git_unavailable caveat on an answer that exits 0. With git itself failing
// it stays a caveat.
func TestHandoffRefusesAnUnresolvableBase(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	res, _, err := srv.buildHandoffWith(context.Background(), nil, handoffArgs{Base: "no-such-branch"},
		fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, "", nil))
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || !res.IsError {
		t.Fatal("an unresolvable base was answered, not refused")
	}
	text := resultText(res)
	if !strings.Contains(text, "invalid_argument") || !strings.Contains(text, "no-such-branch") ||
		strings.Contains(text, "git_unavailable") {
		t.Fatalf("refusal = %s", text)
	}

	// No git at all: nothing resolves, so this is a caveat, not the argument.
	c, text := runHandoff(t, srv, handoffArgs{Base: "main"}, fakeGit(map[string]string{}, "", nil))
	if c.LineMapping != mappingUnavailable || !strings.Contains(text, "git_unavailable") {
		t.Fatalf("git failing outright must stay a caveat: mapping %q\n%s", c.LineMapping, text)
	}
}

// TestHandoffProvenanceDoesNotDenyTheWorkingTree: handoff is built from the
// working tree's diff and status, yet its footer said staged, unstaged and
// untracked changes were invisible and not reflected, contradicting the
// changed files listed above it.
func TestHandoffProvenanceDoesNotDenyTheWorkingTree(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	_, resp, err := srv.buildHandoffWith(context.Background(), nil, handoffArgs{},
		fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil))
	if err != nil || resp == nil || resp.Provenance == nil {
		t.Fatalf("no provenance: %v", err)
	}
	caveat := resp.Provenance.Caveat
	if strings.Contains(caveat, "invisible") || strings.Contains(caveat, "NOT reflected") {
		t.Fatalf("the handoff's provenance denies the working tree it was built from: %q", caveat)
	}
	for _, want := range []string{"working tree", "untracked", "index"} {
		if !strings.Contains(caveat, want) {
			t.Errorf("the caveat does not say %q: %q", want, caveat)
		}
	}
}

func TestShortSHAShortensOnlyCommitIDs(t *testing.T) {
	parallelTest(t)
	for in, want := range map[string]string{
		builtSHA:         "11111111",
		"no-such-branch": "no-such-branch",
		"origin/main":    "origin/main",
		"HEAD":           "HEAD",
	} {
		if got := shortSHA(in); got != want {
			t.Errorf("shortSHA(%q) = %q, want %q", in, got, want)
		}
	}
}

// The text never exceeds the budget when the never-dropped part fits, every
// cut is counted, and a budget too small for that part says so.
func TestHandoffBudgetCountsEveryByte(t *testing.T) {
	parallelTest(t)
	c := HandoffCapsule{
		BaseRef: builtSHA, LineMapping: mappingAligned, Goal: "refactor auth",
		Caveats:         []string{"The index was built at 1111111; HEAD is 2222222."},
		TruncatedCounts: map[string]int{},
	}
	for i := 0; i < 40; i++ {
		c.ChangedSymbols = append(c.ChangedSymbols, HandoffSymbol{Name: fmt.Sprintf("Fn%d", i), File: "pkg/auth/login.go", StartLine: i * 10, EndLine: i*10 + 5, Change: "modified", Confidence: "high"})
		c.ExactCallers = append(c.ExactCallers, HandoffCaller{Name: "CallerVeryLongSymbolName", File: "pkg/api/handler_very_long_path.go", Line: 100 + i, Confidence: "exact", Of: "Fn0"})
		c.InferredCallers = append(c.InferredCallers, HandoffCaller{Name: "Inferred", File: "pkg/worker/job.go", Line: 10 + i, Confidence: "medium", Of: "Fn1"})
	}
	for _, budget := range []int{150, 200, 400, 800, 3000} {
		cc := c
		cc.TruncatedCounts = map[string]int{}
		out := formatHandoffCapsule(&cc, budget)
		if len(out) > budget*4 {
			t.Errorf("budget %d: %d bytes, over the %d allowed", budget, len(out), budget*4)
		}
		if !strings.Contains(out, "HEAD is 2222222") || !strings.Contains(out, "## Changed definitions (40)") {
			t.Errorf("budget %d: the caveat or a heading was dropped:\n%s", budget, out)
		}
		shown := strings.Count(out, "- modified Fn")
		if shown < 40 && cc.TruncatedCounts["changed_symbols"] != 40-shown {
			t.Errorf("budget %d: %d shown, truncated count %d", budget, shown, cc.TruncatedCounts["changed_symbols"])
		}
	}

	cc := c
	cc.TruncatedCounts = map[string]int{}
	out := formatHandoffCapsule(&cc, 20)
	if !strings.Contains(out, "budget_too_small") || strings.Contains(out, "- modified Fn") {
		t.Fatalf("a budget below the headings must say so and list nothing:\n%s", out)
	}
}

// Over MCP, the structured result carries the whole capsule.
func TestHandoffJSONCarriesTheCapsule(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "handoff", map[string]any{"budget": 400})
	if res.IsError {
		t.Fatalf("handoff failed:\n%s", resultText(res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var r struct {
		Handoff *HandoffCapsule `json:"handoff"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Handoff == nil {
		t.Fatalf("no handoff capsule in the structured result (%v):\n%s", err, raw)
	}
	if r.Handoff.BudgetTokens != 400 || r.Handoff.EstimatedTokens == 0 || r.Handoff.LineMapping == "" {
		t.Fatalf("capsule = %+v", r.Handoff)
	}
}

// TestHandoffGitBudgetDoesNotBoundIndexReads: the git reads share a budget,
// and spending it all (git status crawling a large tree) must not fail the
// index reads after it. On a 258,000-symbol index the definitions read ran
// under the git budget and failed one call in five with "context deadline
// exceeded".
func TestHandoffGitBudgetDoesNotBoundIndexReads(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	srv.handoffGitBudget = 20 * time.Millisecond

	g := fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil)
	g.status = func(ctx context.Context, _ string) ([]acquiregit.StatusEntry, []byte, error) {
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingAligned || len(c.ChangedSymbols) != 1 || c.ChangedSymbols[0].Name != "middle" {
		t.Fatalf("mapping %q, changed %+v\n%s", c.LineMapping, c.ChangedSymbols, text)
	}
	if !strings.Contains(text, "git status failed") {
		t.Fatalf("the spent git budget must still be a caveat:\n%s", text)
	}
}

// TestHandoffGitBudgetFromDeps: a server whose caller bounds the whole call
// (the session-start capsule) gives handoff that bound for its git reads, so
// a slow git is not cut off at the server's own handoffGitBudget while the call still has time.
func TestHandoffGitBudgetFromDeps(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	srv.handoffGitBudget = 20 * time.Millisecond
	srv.deps.HandoffGitBudget = time.Minute

	g := fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil)
	g.status = func(ctx context.Context, _ string) ([]acquiregit.StatusEntry, []byte, error) {
		select {
		case <-time.After(200 * time.Millisecond):
			return nil, nil, nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if len(c.ChangedSymbols) != 1 || strings.Contains(text, "git status failed") {
		t.Fatalf("git was cut off at handoffGitBudget, not Deps.HandoffGitBudget: changed %+v\n%s", c.ChangedSymbols, text)
	}
}

// TestHandoffMapsEachFileOnTheSideTheIndexHolds: one changed file the index
// holds as committed, another it holds in a version that is neither the
// base's nor the working tree's (edited again after serve re-indexed it).
// The first is mapped; only the second is left unmapped, by name. The whole
// capsule used to go line_mapping_unaligned and name nothing.
func TestHandoffMapsEachFileOnTheSideTheIndexHolds(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	twoFiles := editMiddle + `diff --git a/svc/store.go b/svc/store.go
--- a/svc/store.go
+++ b/svc/store.go
@@ -3 +3 @@ func leaf() {
`
	g := fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, twoFiles, nil)
	g.baseHashes = func(context.Context, string, string, []string) (map[string][]string, error) {
		return map[string][]string{"svc/flow.go": {"c1"}, "svc/store.go": {"committed-store"}}, nil
	}
	g.worktreeHashes = func(string, []string) map[string]string {
		return map[string]string{"svc/flow.go": "c1-edited", "svc/store.go": "edited-twice"}
	}
	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingAligned || len(c.ChangedSymbols) != 1 || c.ChangedSymbols[0].Name != "middle" {
		t.Fatalf("mapping %q, changed %+v\n%s", c.LineMapping, c.ChangedSymbols, text)
	}
	if !strings.Contains(strings.Join(c.UnindexedChanges, "\n"), "svc/store.go") || !strings.Contains(text, "svc/store.go") {
		t.Fatalf("the unmapped file must be named: %v\n%s", c.UnindexedChanges, text)
	}
	if !strings.Contains(strings.Join(c.Unresolved, ","), "changed_symbols") {
		t.Fatalf("a changed file was not mapped, so changed definitions are unresolved: %v", c.Unresolved)
	}

	// Neither file held on either side: nothing is mapped.
	g.baseHashes = func(context.Context, string, string, []string) (map[string][]string, error) {
		return map[string][]string{"svc/flow.go": {"other"}, "svc/store.go": {"other"}}, nil
	}
	if c, _ = runHandoff(t, srv, handoffArgs{}, g); c.LineMapping != mappingUnaligned || len(c.ChangedSymbols) != 0 {
		t.Fatalf("no file aligned: mapping %q, changed %+v", c.LineMapping, c.ChangedSymbols)
	}
}

// The index records a symlink without its bytes, as the walk does, so the
// working tree's side of a linked path is not the target's content. Hashing
// through the link would claim the index holds a file it never read.
func TestHandoffDiskHashesNeverReadThroughASymlink(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "real.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Relative, as a committed link is: os.Root follows one that stays inside.
	if err := os.Symlink("real.go", filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}
	got := diskHashes(root, []string{"real.go", "link.go"})
	if got["real.go"] == "" {
		t.Fatal("a regular file was not hashed")
	}
	if h, ok := got["link.go"]; ok {
		t.Errorf("link.go hashed through its link as %s, want it left out", h)
	}
}

// TestHandoffFromPRBrief: from_pr turns the capsule into a task brief in the
// target client's format, with the findings and the graph context in it.
func TestHandoffFromPRBrief(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	refs := map[string]string{"HEAD": builtSHA, builtSHA: builtSHA, "refs/pull/42/head": "2222222222222222222222222222222222222222"}

	var against string
	_, text := runHandoff(t, srv, handoffArgs{FromPR: "42", Client: "cursor"}, fakeGit(refs, editMiddle, &against))
	if against != "2222222222222222222222222222222222222222" {
		t.Fatalf("diffed against %q, want the PR's head ref", against)
	}
	for _, want := range []string{"alwaysApply: false", "# Task brief", "## Findings", "svc/flow.go", "line_mapping_unaligned", "## Graph context", "## Tests to run"} {
		if !strings.Contains(text, want) {
			t.Fatalf("cursor brief lacks %q:\n%s", want, text)
		}
	}

	// The brief's own text counts against the budget; a budget too small for
	// it is reported, not silently exceeded.
	for _, b := range []int{400, 1500} {
		cap, txt := runHandoff(t, srv, handoffArgs{FromPR: "diff", Budget: b}, fakeGit(refs, editMiddle, nil))
		if cap.EstimatedTokens > b || (len(txt)+3)/4 > b {
			t.Errorf("budget %d: brief is %d tokens, over budget", b, (len(txt)+3)/4)
		}
	}
	cap, txt := runHandoff(t, srv, handoffArgs{FromPR: "diff", Budget: 100}, fakeGit(refs, editMiddle, nil))
	if cap.EstimatedTokens > 100 && !strings.Contains(txt, "budget_too_small") {
		t.Errorf("budget 100: %d tokens emitted with no overrun reported:\n%s", cap.EstimatedTokens, txt)
	}
	// The caller the fixture holds appears with its entry (it holds no test).
	_, txt = runHandoff(t, srv, handoffArgs{FromPR: "diff"}, fakeGit(refs, editMiddle, nil))
	if !strings.Contains(txt, "entry (svc/flow.go:5, high) calls middle") {
		t.Errorf("brief lacks the fixture's caller entry:\n%s", txt)
	}

	_, text = runHandoff(t, srv, handoffArgs{FromPR: "diff", Client: "codex"}, fakeGit(refs, editMiddle, nil))
	if !strings.Contains(text, "# Task brief") || strings.Contains(text, "alwaysApply") || !strings.Contains(text, "AGENTS.md") {
		t.Fatalf("codex brief:\n%s", text)
	}
	_, text = runHandoff(t, srv, handoffArgs{FromPR: "diff"}, fakeGit(refs, editMiddle, nil))
	if !strings.Contains(text, "Claude Code") || !strings.Contains(text, "modified middle") {
		t.Fatalf("default client is Claude Code:\n%s", text)
	}

	for _, bad := range []handoffArgs{{FromPR: "abc"}, {FromPR: "diff", Client: "vim"}, {FromPR: "42", Base: "HEAD"}, {Client: "cursor"}} {
		res, _, err := srv.buildHandoffWith(context.Background(), nil, bad, fakeGit(refs, editMiddle, nil))
		if err != nil || res == nil || !res.IsError {
			t.Fatalf("%+v must be refused as invalid_argument (res %v, err %v)", bad, res, err)
		}
	}
}

// TestHandoffResolvesTheBuiltRevisionOnce: an index built at HEAD needs one git
// to name its base; one built elsewhere needs its own.
func TestHandoffResolvesTheBuiltRevisionOnce(t *testing.T) {
	parallelTest(t)
	for _, c := range []struct {
		head string
		want []string
	}{
		{builtSHA, []string{"HEAD"}},
		{headSHA, []string{"HEAD", builtSHA}},
	} {
		g := fakeGit(map[string]string{"HEAD": c.head, builtSHA: builtSHA}, editMiddle, nil)
		var asked []string
		rev := g.revParse
		g.revParse = func(ctx context.Context, root, r string) (string, error) {
			asked = append(asked, r)
			return rev(ctx, root, r)
		}
		capsule, _ := runHandoff(t, newHandoffServer(t), handoffArgs{}, g)
		if !slices.Equal(asked, c.want) {
			t.Errorf("HEAD at %s: resolved %v, want %v", c.head, asked, c.want)
		}
		if len(capsule.ChangedSymbols) != 1 {
			t.Errorf("HEAD at %s: changed definitions %+v, want middle", c.head, capsule.ChangedSymbols)
		}
	}
}
