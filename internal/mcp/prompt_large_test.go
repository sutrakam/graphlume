package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/capability/captest"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// movedSHA is the HEAD of the large index's checkout: a commit after the
// one the index was built at (builtSHA).
const movedSHA = "3333333333333333333333333333333333333333"

// statusReply is one `git status` answer a test hands the grounding tree.
type statusReply struct{ files []string }

// TestGroundingTimeoutMeaningfulOnLargeIndex: on a 17,700-file repository the
// grounding budget (200 ms by default) was spent on git before the lookup
// began: `git status` took 70-180 ms and `git rev-parse HEAD` 30-50 ms, git
// had half the budget, and the lookup the rest, so 75 of 200 prompts fell
// back ungrounded, and a status cut off at its share never listed a changed
// file. On a large index with a git status that does not answer inside the
// call, the prompt must be grounded inside the default budget, judged
// against HEAD read from the git directory, and the status must reach the
// next answer once it finishes, marked as older than that answer.
func TestGroundingTimeoutMeaningfulOnLargeIndex(t *testing.T) {
	t.Parallel()
	spec := captest.DefaultSyntheticSpec()
	spec.Symbols, spec.LocalFan, spec.Hubs, spec.HubFan, spec.Files = 10_000, 1, 1, 10, 2_000
	spec.TextFiles, spec.TextLines = spec.Files, 20
	spec.Refs = captest.Refs{}
	deps, runID, _ := captest.BuildSynthetic(t, spec)
	reg := deps.Registry.(*registry.Registry)
	if err := reg.StampGitRevision(context.Background(), runID, builtSHA); err != nil {
		t.Fatal(err)
	}
	root := checkoutOf(t, reg, runID, movedSHA)

	cfg := config.Defaults()
	cfg.ProjectName, cfg.MCPProfile, cfg.RepoRoot = "large", config.MCPFull, root
	cfg.PromptGrounding.Enabled = true
	srv, err := New(Deps{Registry: reg, Graph: deps.Graph.(*graph.Graph), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	replies := make(chan statusReply)
	srv.worktree.read = func(ctx context.Context, _ string) ([]string, error) {
		select {
		case r := <-replies:
			return r.files, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	sess := connectTo(t, srv)
	ask := func(task string) (Response, time.Duration) {
		t.Helper()
		start := time.Now()
		res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "prompt", Arguments: map[string]any{"task": task}})
		took := time.Since(start)
		if err != nil {
			t.Fatalf("prompt: %v", err)
		}
		if res.IsError {
			t.Fatalf("prompt failed: %s", resultText(res))
		}
		raw, _ := json.Marshal(res.StructuredContent)
		var r Response
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		return r, took
	}

	// git status does not answer during this call.
	// The budget is a promise about the work, not about a busy machine: one of
	// a few asks must be grounded inside it.
	var first Response
	var took time.Duration
	for range 5 {
		first, took = ask("fix the bug in sym4321 when the input is empty")
		if strings.Contains(first.Summary, "candidate: sym4321 (") && took <= 2*time.Second {
			break
		}
	}
	if !strings.Contains(first.Summary, "candidate: sym4321 (") {
		t.Fatalf("not grounded inside the default budget with git still reading (%v):\n%s", took, first.Summary)
	}
	if !strings.Contains(first.Summary, "[Index stale: built at 1111111, HEAD is 3333333]") {
		t.Fatalf("HEAD was not read from the git directory:\n%s", first.Summary)
	}
	if strings.Contains(first.Summary, "uncommitted:") {
		t.Fatalf("listed changed files no git status had reported:\n%s", first.Summary)
	}
	if limit := 2 * time.Second; took > limit {
		t.Fatalf("the call took %v waiting on git; the budget is 200 ms", took)
	}

	// The rest is about which status an answer lists, not the budget.
	srv.deps.Config.PromptGrounding.TimeoutMS = 3_000

	// The status finishes after the call that started it; the next call's
	// own read does not answer in time, so it lists the earlier read's files
	// and says they are older than this answer.
	replies <- statusReply{files: []string{"pkg1/file11.go"}}
	waitForTreeRead(t, srv.worktree)
	second, _ := ask("add retry with backoff to sym1234")
	if !strings.Contains(second.Summary, "uncommitted: pkg1/file11.go") {
		t.Fatalf("a status that finished after its call never reached a later answer:\n%s", second.Summary)
	}
	if !strings.Contains(second.Summary, "[Uncommitted files as git status listed them ") {
		t.Fatalf("an earlier read's files were listed as this call's:\n%s", second.Summary)
	}

	// A status that answers inside the call is listed as this call's.
	replies <- statusReply{files: []string{"pkg1/file11.go"}}
	var third Response
	for range 5 {
		waitForTreeRead(t, srv.worktree)
		go func() { replies <- statusReply{files: []string{"pkg2/file22.go"}} }()
		third, _ = ask("explain how sym2222 works")
		if strings.Contains(third.Summary, "uncommitted: pkg2/file22.go") && !strings.Contains(third.Summary, "[Uncommitted files as") {
			break
		}
	}
	if !strings.Contains(third.Summary, "uncommitted: pkg2/file22.go") || strings.Contains(third.Summary, "[Uncommitted files as") {
		t.Fatalf("a status that answered in time was not listed as current:\n%s", third.Summary)
	}
}

// checkoutOf writes every file of the run, empty, under a new directory with
// a git directory whose HEAD is head: a working tree as grounding reads it,
// without git objects, so only the git directory says what HEAD is.
func checkoutOf(t *testing.T, reg *registry.Registry, runID int64, head string) string {
	t.Helper()
	root := t.TempDir()
	files, err := reg.Files(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		write(f.Path, "")
	}
	write(".git/HEAD", "ref: refs/heads/main\n")
	write(".git/refs/heads/main", head+"\n")
	write(".git/config", "[core]\n\trepositoryformatversion = 0\n\tbare = false\n")
	if err := os.MkdirAll(filepath.Join(root, ".git", "objects"), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

// waitForTreeRead waits until no status read is in flight.
func waitForTreeRead(t *testing.T, tree *groundingTree) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		tree.mu.Lock()
		idle := tree.pending == nil
		tree.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the status read never finished")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
