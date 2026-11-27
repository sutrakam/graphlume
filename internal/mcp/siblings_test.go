package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

// TestSiblingWorktreeAdvisoryOnContextHandoffAndPrompt: context, handoff and
// prompt each name the files of their answer that a sibling worktree edits,
// say when the check was incomplete, and say nothing when there is nothing
// to say.
func TestSiblingWorktreeAdvisoryOnContextHandoffAndPrompt(t *testing.T) {
	ctx := context.Background()
	side := acquiregit.SiblingWorktree{Path: "/work/side", Branch: "side"}
	editsFlow := acquiregit.SiblingEdits{Checked: 1, Files: map[string][]acquiregit.SiblingWorktree{
		"svc/flow.go":  {side},
		"elsewhere.go": {side},
	}}
	wantNote := "Sibling worktree: svc/flow.go also has uncommitted edits in sibling worktree /work/side (branch side)."

	check := func(t *testing.T, resp *Response, tool string) {
		t.Helper()
		adv := resp.SiblingWorktrees
		if adv == nil || len(adv.Overlaps) != 1 || adv.Overlaps[0].File != "svc/flow.go" || adv.Skipped != "" {
			t.Fatalf("%s: sibling_worktrees = %+v, want svc/flow.go only", tool, adv)
		}
		if !contains(resp.Notes, wantNote) {
			t.Fatalf("%s: notes %q lack the advisory", tool, resp.Notes)
		}
		raw, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"sibling_worktrees":{"overlaps":[{"file":"svc/flow.go","siblings":[{"path":"/work/side","branch":"side"}]}]}`) {
			t.Fatalf("%s: JSON does not carry the advisory:\n%s", tool, raw)
		}
	}

	t.Run("context", func(t *testing.T) {
		srv := newHandoffServer(t)
		srv.siblingEdits = func(context.Context, string) acquiregit.SiblingEdits { return editsFlow }
		_, resp, err := srv.getTaskContext(ctx, nil, taskContextArgs{Task: "change middle in svc/flow.go"})
		if err != nil || resp == nil {
			t.Fatalf("context: %v", err)
		}
		check(t, resp, "context")
	})

	t.Run("handoff", func(t *testing.T) {
		srv := newHandoffServer(t)
		srv.siblingEdits = func(context.Context, string) acquiregit.SiblingEdits { return editsFlow }
		_, resp, err := srv.buildHandoffWith(ctx, nil, handoffArgs{},
			fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil))
		if err != nil || resp == nil {
			t.Fatalf("handoff: %v", err)
		}
		check(t, resp, "handoff")
	})

	t.Run("prompt", func(t *testing.T) {
		srv := newHandoffServer(t)
		srv.deps.Config.PromptGrounding.Enabled = true
		srv.deps.Config.PromptGrounding.TimeoutMS = 2000
		// Grounding names only files that are on disk.
		if err := os.MkdirAll(filepath.Join(srv.deps.Config.RepoRoot, "svc"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srv.deps.Config.RepoRoot, "svc", "flow.go"), []byte("package svc\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var deadline time.Time
		srv.siblingEdits = func(ctx context.Context, _ string) acquiregit.SiblingEdits {
			deadline, _ = ctx.Deadline()
			return editsFlow
		}
		start := time.Now()
		_, resp, err := srv.runPromptGrounding(ctx, nil, promptArgs{Task: "refactor orphanHelper to take a context", Mode: string(devctx.PromptModeAlways)})
		if err != nil || resp == nil {
			t.Fatalf("prompt: %v", err)
		}
		if deadline.IsZero() || deadline.Sub(start) > 2*time.Second+time.Second {
			t.Fatalf("the check ran outside the grounding budget (deadline %v)", deadline)
		}
		check(t, resp, "prompt")
	})

	t.Run("prompt_off_reads_no_siblings", func(t *testing.T) {
		srv := newHandoffServer(t)
		srv.siblingEdits = func(context.Context, string) acquiregit.SiblingEdits {
			t.Error("the sibling check ran with prompt grounding off")
			return acquiregit.SiblingEdits{}
		}
		if _, _, err := srv.runPromptGrounding(ctx, nil, promptArgs{Task: "fix the middle function"}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("skipped_is_said", func(t *testing.T) {
		srv := newHandoffServer(t)
		srv.siblingEdits = func(context.Context, string) acquiregit.SiblingEdits {
			return acquiregit.SiblingEdits{Skipped: "listing worktrees did not finish within 150ms"}
		}
		_, resp, err := srv.buildHandoffWith(ctx, nil, handoffArgs{},
			fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil))
		if err != nil || resp == nil {
			t.Fatalf("handoff: %v", err)
		}
		if resp.SiblingWorktrees == nil || resp.SiblingWorktrees.Skipped == "" || len(resp.SiblingWorktrees.Overlaps) != 0 {
			t.Fatalf("sibling_worktrees = %+v, want the skip and no overlaps", resp.SiblingWorktrees)
		}
		want := "worktree_check_skipped: listing worktrees did not finish within 150ms. Edits in the worktrees not checked are unknown, not absent."
		if !contains(resp.Notes, want) {
			t.Fatalf("notes %q do not say the check was skipped", resp.Notes)
		}
	})

	t.Run("no_siblings_says_nothing", func(t *testing.T) {
		srv := newHandoffServer(t)
		srv.siblingEdits = func(context.Context, string) acquiregit.SiblingEdits { return acquiregit.SiblingEdits{} }
		_, resp, err := srv.getTaskContext(ctx, nil, taskContextArgs{Task: "change middle in svc/flow.go"})
		if err != nil || resp == nil {
			t.Fatalf("context: %v", err)
		}
		if resp.SiblingWorktrees != nil {
			t.Fatalf("sibling_worktrees = %+v with no siblings", resp.SiblingWorktrees)
		}
		for _, n := range resp.Notes {
			if strings.Contains(n, "worktree") {
				t.Fatalf("note %q with no siblings", n)
			}
		}
	})
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
