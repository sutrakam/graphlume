package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
)

// slowFrom is fakeGit whose steps named in slow wait for the git budget to end.
func slowFrom(slow ...string) handoffGit {
	g := fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA, "main": builtSHA}, editMiddle, nil)
	is := func(step string) bool {
		for _, s := range slow {
			if s == step {
				return true
			}
		}
		return false
	}
	rev, diff, status := g.revParse, g.diff, g.status
	g.revParse = func(ctx context.Context, root, r string) (string, error) {
		if is("rev") && r != "HEAD" {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return rev(ctx, root, r)
	}
	g.diff = func(ctx context.Context, root, base string) ([]byte, error) {
		if is("diff") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return diff(ctx, root, base)
	}
	g.status = func(ctx context.Context, root string) ([]acquiregit.StatusEntry, []byte, error) {
		if is("status") {
			<-ctx.Done()
			return nil, nil, ctx.Err()
		}
		return status(ctx, root)
	}
	return g
}

// TestHandoffGitTimeoutIsNotAZeroOrAMissingRevision: git passed its time limit
// and the capsule said "Changed files (0)", or that the revision the index was
// built at "is not in this repository" (audit F16). Both are false: nothing was
// counted, and nobody looked.
func TestHandoffGitTimeoutIsNotAZeroOrAMissingRevision(t *testing.T) {
	parallelTest(t)
	for name, tc := range map[string]struct {
		args handoffArgs
		git  handoffGit
	}{
		"diff":           {handoffArgs{}, slowFrom("diff")},
		"built revision": {handoffArgs{}, slowFrom("rev")},
		"given base":     {handoffArgs{Base: "main"}, slowFrom("rev")},
	} {
		srv := newHandoffServer(t)
		srv.handoffGitBudget = 20 * time.Millisecond
		res, resp, err := srv.buildHandoffWith(context.Background(), nil, tc.args, tc.git)
		if err != nil || res != nil && res.IsError || resp == nil {
			t.Fatalf("%s: a slow git is an answer, not an error: %v %+v", name, err, res)
		}
		text := resp.Summary + "\n" + strings.Join(resp.Notes, "\n")
		if strings.Contains(text, "is not in this repository") || strings.Contains(text, "context deadline exceeded") {
			t.Errorf("%s: a timeout is not reported as one:\n%s", name, text)
		}
		if !strings.Contains(text, "## Changed files (unknown)\n") || !strings.Contains(text, "## Changed definitions (unknown)\n") {
			t.Errorf("%s: what was never counted has a count:\n%s", name, text)
		}
		if lead := resp.lead(); !strings.HasPrefix(lead, leadIncomplete+" — ") || !strings.Contains(lead, "git did not answer within 20ms") {
			t.Errorf("%s: the first line does not name the git failure: %q", name, lead)
		}
	}
}

// TestHandoffFirstLineNamesAFailedStatus: the diff was read and git status was
// not, so untracked files are what is missing.
func TestHandoffFirstLineNamesAFailedStatus(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	srv.handoffGitBudget = 50 * time.Millisecond
	_, resp, err := srv.buildHandoffWith(context.Background(), nil, handoffArgs{}, slowFrom("status"))
	if err != nil {
		t.Fatal(err)
	}
	if lead := resp.lead(); !strings.Contains(lead, "untracked files are not listed") {
		t.Errorf("lead = %q", lead)
	}
	if !strings.Contains(resp.Summary, "## Changed files (1)\n") || strings.Contains(resp.Summary, "## Changed files (unknown)") {
		t.Errorf("the diff was read and its files are not counted:\n%s", resp.Summary)
	}
	if !strings.Contains(resp.Summary, "## Changes outside indexed definitions (unknown)\n") {
		t.Errorf("untracked files were not listed and the section says 0:\n%s", resp.Summary)
	}
}
