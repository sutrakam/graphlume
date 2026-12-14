package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedTaintEstate: four routes in api/routes.go and a ServeHTTP, each
// reaching a different part of the repository.
//
//	GET /orders -> HOrders -> store.Save -> db.Exec (a sink definition)
//	GET /users  -> HUsers  -> util.Format, db.Query (a sink definition)
//	GET /admin  -> HAdmin  -> run.Shell, whose body calls exec.Command
//	GET /health -> HHealth (reaches nothing)
//	Mux.ServeHTTP          -> run.Shell
func seedTaintEstate(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	fileIDs := map[string]int64{}
	file := func(p string) int64 {
		if id, ok := fileIDs[p]; ok {
			return id
		}
		f := model.File{Path: p, Language: "go", ContentHash: "h-" + p, ParseStatus: "ok", SizeBytes: 100}
		id, err := w.AddFile(ctx, &f)
		if err != nil {
			panic(err)
		}
		fileIDs[p] = id
		return id
	}
	ids := map[string]int64{}
	add := func(p string, kind model.EntityKind, name, fqn string, line, end int) {
		s := model.Symbol{FileID: file(p), Kind: kind, Name: name, FQN: fqn,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, err := w.AddSymbol(ctx, &s)
		if err != nil {
			panic(err)
		}
		ids[fqn] = id
	}
	for i, r := range []string{"GET /orders", "GET /users", "GET /admin", "GET /health"} {
		add("api/routes.go", model.KindEndpoint, r, "api/routes.go#"+r, i+1, i+1)
	}
	add("api/orders.go", model.KindFunction, "HOrders", "api/orders.go:HOrders", 1, 10)
	add("api/users.go", model.KindFunction, "HUsers", "api/users.go:HUsers", 1, 10)
	add("api/admin.go", model.KindFunction, "HAdmin", "api/admin.go:HAdmin", 1, 10)
	add("api/health.go", model.KindFunction, "HHealth", "api/health.go:HHealth", 1, 10)
	add("srv/mux.go", model.KindMethod, "ServeHTTP", "srv/mux.go:Mux.ServeHTTP", 1, 10)
	add("store/store.go", model.KindFunction, "Save", "store/store.go:Save", 1, 10)
	add("db/sql.go", model.KindFunction, "Exec", "db/sql.go:Exec", 1, 10)
	add("db/sql.go", model.KindFunction, "Query", "db/sql.go:Query", 20, 30)
	add("util/fmt.go", model.KindFunction, "Format", "util/fmt.go:Format", 1, 10)
	add("run/shell.go", model.KindFunction, "Shell", "run/shell.go:Shell", 1, 10)
	if err := w.AddReference(ctx, fileIDs["run/shell.go"], registry.Reference{Name: "Command", Receiver: "exec", Kind: "reference.call", Line: 5}); err != nil {
		panic(err)
	}
	if err := w.Flush(ctx); err != nil {
		panic(err)
	}
	_ = w.Close()

	ev := model.Evidence{FilePath: "api/routes.go", Range: model.Range{Start: model.Position{Line: 1}}, Source: model.SourceSourceCode}
	edge := func(src, dst string, kind model.EdgeKind) model.Edge {
		return model.Edge{SrcID: ids[src], DstID: ids[dst], Kind: kind, Confidence: model.ConfidenceHigh, Evidence: ev}
	}
	if _, err := reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge("api/routes.go#GET /orders", "api/orders.go:HOrders", model.EdgeExposes),
		edge("api/routes.go#GET /users", "api/users.go:HUsers", model.EdgeExposes),
		edge("api/routes.go#GET /admin", "api/admin.go:HAdmin", model.EdgeExposes),
		edge("api/routes.go#GET /health", "api/health.go:HHealth", model.EdgeExposes),
		edge("api/orders.go:HOrders", "store/store.go:Save", model.EdgeCalls),
		edge("store/store.go:Save", "db/sql.go:Exec", model.EdgeCalls),
		edge("api/users.go:HUsers", "util/fmt.go:Format", model.EdgeCalls),
		edge("api/users.go:HUsers", "db/sql.go:Query", model.EdgeCalls),
		edge("api/admin.go:HAdmin", "run/shell.go:Shell", model.EdgeCalls),
		edge("srv/mux.go:Mux.ServeHTTP", "run/shell.go:Shell", model.EdgeCalls),
	}); err != nil {
		panic(err)
	}
}

func taintCall(t *testing.T, fs fullServer, args map[string]any) (Response, string) {
	t.Helper()
	res := callTool(t, fs.sess, "taint", args)
	text := resultText(res)
	if res.IsError {
		t.Fatalf("taint %v failed:\n%s", args, text)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var r Response
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r, text
}

// findingKeys returns each finding as its rule and path, sorted.
func findingKeys(r Response) []string {
	out := make([]string, 0, len(r.Items))
	for _, it := range r.Items {
		out = append(out, it.Name+" "+it.Why)
	}
	sort.Strings(out)
	return out
}

// TestTaintDiffScopedMatchesFullOnChangedEntries: a diff-scoped call walks
// the entry points that reach a changed file, and reports for each exactly
// the findings a whole-index walk reports for it; the other entry points'
// findings are left out.
func TestTaintDiffScopedMatchesFullOnChangedEntries(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedTaintEstate)
	full, text := taintCall(t, fs, map[string]any{"scope": "full"})
	if len(full.Items) != 4 {
		t.Fatalf("whole index: want 4 findings (HOrders, HUsers, HAdmin, ServeHTTP), got:\n%s", text)
	}
	for _, tc := range []struct {
		changed []string
		entries []string // the entry points that reach the change
	}{
		{[]string{"store/store.go"}, []string{"HOrders"}},
		{[]string{"util/fmt.go"}, []string{"HUsers"}}, // its db.Query finding does not pass through the change
		{[]string{"run/shell.go"}, []string{"HAdmin", "ServeHTTP"}},
		{[]string{"db/sql.go"}, []string{"HOrders", "HUsers"}},
		{[]string{"api/routes.go"}, []string{"HAdmin", "HHealth", "HOrders", "HUsers"}}, // routes bind their handlers
		{[]string{"api/health.go", "util/fmt.go"}, []string{"HHealth", "HUsers"}},
	} {
		diff, text := taintCall(t, fs, map[string]any{"files": tc.changed})
		var want []string
		for _, k := range findingKeys(full) {
			for _, e := range tc.entries {
				if strings.Contains(k, "call path from "+e+" to") {
					want = append(want, k)
				}
			}
		}
		sort.Strings(want)
		if got := findingKeys(diff); !reflect.DeepEqual(got, want) {
			t.Errorf("changed %v:\n got %q\nwant %q\n%s", tc.changed, got, want, text)
		}
		if !strings.Contains(diff.Summary, "entry point(s)") || !strings.Contains(text, "Diff-scoped") {
			t.Errorf("changed %v: the answer does not say it was diff-scoped:\n%s", tc.changed, text)
		}
		if !strings.Contains(diff.Summary, " "+strconv.Itoa(len(tc.entries))+" entry point(s)") {
			t.Errorf("changed %v: want %d entry points walked:\n%s", tc.changed, len(tc.entries), diff.Summary)
		}
	}
}

// A changed file the index holds nothing for walks nothing, and says so: it
// is unresolved, not clean.
func TestTaintDiffScopedNamesUnindexedFiles(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedTaintEstate)
	r, text := taintCall(t, fs, map[string]any{"files": []string{"docs/readme.md"}})
	notes := strings.Join(r.Notes, "\n")
	if len(r.Items) != 0 || !strings.Contains(text, "unresolved") ||
		!strings.Contains(notes, "docs/readme.md") || !strings.Contains(notes, "No entry point reaches") {
		t.Fatalf("want no findings, unresolved, the file named:\n%s", text)
	}
}

// With no files named, the working tree's changes scope the call; a clean
// tree, or one whose changes cannot be read, walks every entry point, and
// scope 'full' always does.
func TestTaintScopesToTheWorkingTreesChanges(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedTaintEstate)
	var changes []string
	var readErr error
	reads := 0
	fs.srv.workingChanges = func(context.Context, string) ([]string, error) {
		reads++
		return changes, readErr
	}

	changes = []string{"store/store.go"}
	r, text := taintCall(t, fs, map[string]any{})
	if len(r.Items) != 1 || !strings.Contains(r.Items[0].Why, "HOrders") || !strings.Contains(text, "Diff-scoped") {
		t.Fatalf("working tree changed store/store.go: want HOrders's finding only:\n%s", text)
	}

	changes = nil
	if r, text = taintCall(t, fs, map[string]any{}); len(r.Items) != 4 || strings.Contains(text, "Diff-scoped") {
		t.Fatalf("clean working tree: want every entry point walked:\n%s", text)
	}

	changes, readErr = []string{"store/store.go"}, errors.New("not a git repository")
	if r, text = taintCall(t, fs, map[string]any{}); len(r.Items) != 4 ||
		!strings.Contains(text, "could not be read (not a git repository)") {
		t.Fatalf("unreadable working tree: want every entry point walked and the reason:\n%s", text)
	}

	readErr = nil
	before := reads
	if r, text = taintCall(t, fs, map[string]any{"scope": "full"}); len(r.Items) != 4 || reads != before {
		t.Fatalf("scope full: want every entry point walked without reading the tree (%d reads):\n%s", reads-before, text)
	}
}

func TestTaintRefusesBadScopes(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedTaintEstate)
	for _, args := range []map[string]any{
		{"scope": "diff-only"},
		{"scope": "full", "files": []string{"store/store.go"}},
		{"files": []string{"../outside.go"}},
		{"files": []string{"/etc/passwd"}},
		{"files": []string{""}},
	} {
		if res := callTool(t, fs.sess, "taint", args); !res.IsError || !strings.Contains(resultText(res), "invalid_argument") {
			t.Errorf("taint %v was not refused as invalid_argument:\n%s", args, resultText(res))
		}
	}
}
