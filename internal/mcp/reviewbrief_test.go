package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/hotspots"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// seedBriefRepo indexes hub.go (Hub, called by two proven callers and one
// inferred one), leaf.go (Leaf, reached by a test) and the callers.
func seedBriefRepo(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	ids := map[string]int64{}
	sym := func(path, name string, conf model.Confidence) {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: path, ParseStatus: "ok"})
		if err != nil {
			panic(err)
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: "pkg." + name,
			Exported: true, Range: model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: conf, Source: sourceFor(conf)})
		if err != nil {
			panic(err)
		}
		ids[name] = id
	}
	sym("hub.go", "Hub", model.ConfidenceExact)
	sym("leaf.go", "Leaf", model.ConfidenceExact)
	sym("a.go", "A", model.ConfidenceExact)
	sym("b.go", "B", model.ConfidenceExact)
	sym("guess.go", "Guess", model.ConfidenceHigh)
	sym("leaf_test.go", "TestLeaf", model.ConfidenceExact)
	if err := w.Flush(ctx); err != nil {
		panic(err)
	}
	_ = w.Close()
	var edges []model.Edge
	for _, e := range []struct {
		from, to string
		conf     model.Confidence
	}{
		{"A", "Hub", model.ConfidenceExact}, {"B", "Hub", model.ConfidenceExact},
		{"Guess", "Hub", model.ConfidenceHigh}, {"TestLeaf", "Leaf", model.ConfidenceExact},
	} {
		edges = append(edges, model.Edge{SrcID: ids[e.from], DstID: ids[e.to], Kind: model.EdgeCalls, Confidence: e.conf,
			Evidence: model.Evidence{FilePath: "x.go", Range: model.Range{Start: model.Position{Line: 4}}, Source: sourceFor(e.conf)}})
	}
	if _, err := reg.AddResolvedEdges(ctx, runID, edges); err != nil {
		panic(err)
	}
}

// briefRepo is a repository whose last commit changes hub.go and leaf.go.
func briefRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"hub.go", "leaf.go", "a.go", "b.go", "guess.go", "leaf_test.go"} {
		write(f, "package pkg\n")
	}
	gitInit(t, root)
	write("hub.go", "package pkg\n\nfunc Hub() {}\n")
	write("leaf.go", "package pkg\n\nfunc Leaf() {}\n")
	cmd := exec.Command("git", "-C", root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-am", "change hub and leaf")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
	return root
}

type briefHistory []hotspots.Commit

func (h briefHistory) Commits(_ context.Context, limit int) ([]hotspots.Commit, error) {
	return h[:min(limit, len(h))], nil
}

// TestReviewBriefPromptOrdersByRawFactors: the review_brief prompt lists the
// range's changed symbols with their four factors as measured, proven
// callers first, then walks the review down that order.
func TestReviewBriefPromptOrdersByRawFactors(t *testing.T) {
	parallelTest(t)
	root := briefRepo(t)
	hist := briefHistory{
		{SHA: "5", Paths: []string{"leaf.go"}}, {SHA: "4", Paths: []string{"leaf.go"}},
		{SHA: "3", Paths: []string{"leaf.go", "hub.go"}}, {SHA: "2", Paths: []string{"leaf.go"}},
		{SHA: "1", Paths: []string{"leaf.go"}},
	}
	reports := &fakeReports{out: map[string]ReportOutput{
		"policy check|json": {ExitCode: 1, Stdout: []byte(`{"evaluated":["forbid_edge"],"violations":[` +
			`{"rule":"forbid_edge","rule_id":"graphlume.policy.forbid-edge","severity":"error","message":"leaf imports db","path":"leaf.go","line":3}]}`)},
	}}
	fs := newFullServer(t, seedBriefRepo, withRepoRoot(root), withHistory(hist), withReports(reports))

	got, err := fs.sess.GetPrompt(context.Background(), &sdk.GetPromptParams{
		Name: "review_brief", Arguments: map[string]string{"base": "HEAD~1"},
	})
	if err != nil {
		t.Fatalf("review_brief: %v", err)
	}
	text := got.Messages[0].Content.(*sdk.TextContent).Text
	hub := "1. pkg.Hub (hub.go) modified: proven_callers=2 churn=1 tests=0 (untested) policy_violations=0"
	leaf := "2. pkg.Leaf (leaf.go) modified: proven_callers=0 churn=5 tests=1 policy_violations=1 [graphlume.policy.forbid-edge]"
	for _, want := range []string{"Review brief for HEAD~1..HEAD: 2 changed symbol(s).", "No weighted score.", hub, leaf,
		"Churn: commits among the last 5 that touched the file.", "Use the GraphLume tools, in this order:"} {
		if !strings.Contains(text, want) {
			t.Errorf("the brief lacks %q:\n%s", want, text)
		}
	}
	if c := reports.jsonCall("policy"); !containsStr(c, "--base=HEAD~1") || !containsStr(c, "--head=HEAD") {
		t.Errorf("policy check ran as %v, want the brief's range", c)
	}

	if _, err := fs.sess.GetPrompt(context.Background(), &sdk.GetPromptParams{Name: "review_brief"}); err == nil {
		t.Error("review_brief without base must be an error")
	}
}

// TestReviewBriefPromptSaysWhatItCannotRead: outside a git repository the
// prompt answers with why there is no brief, not an empty one.
func TestReviewBriefPromptSaysWhatItCannotRead(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedBriefRepo)
	_, err := fs.sess.GetPrompt(context.Background(), &sdk.GetPromptParams{
		Name: "review_brief", Arguments: map[string]string{"base": "main"},
	})
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("review_brief outside a repository = %v, want it to say there is no git repository", err)
	}
}
