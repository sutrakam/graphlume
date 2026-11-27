package mcp

import (
	"context"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
)

// SiblingWorktreeAdvisory says which files an answer is about also have
// uncommitted edits in another worktree of the repository, where a parallel
// agent or person is working. It is advice, never a refusal.
type SiblingWorktreeAdvisory struct {
	// Overlaps are the files, each with the sibling worktrees editing it.
	Overlaps []acquiregit.SiblingOverlap `json:"overlaps,omitempty"`
	// Skipped says why the check did not cover every sibling (a deadline,
	// an unreadable sibling, more siblings than the cap). Siblings it did
	// not cover may edit these files too: unknown, not absent.
	Skipped string `json:"worktree_check_skipped,omitempty"`
}

// startSiblingCheck starts reading what sibling worktrees edit, so it runs
// alongside the rest of the request. The returned function waits for the
// result, which the check's own deadlines bound within ctx; a request that
// returns without calling it leaves nothing behind once those pass.
func (s *Server) startSiblingCheck(ctx context.Context) func() acquiregit.SiblingEdits {
	root := s.deps.Config.RepoRoot
	if root == "" || s.siblingEdits == nil {
		return func() acquiregit.SiblingEdits { return acquiregit.SiblingEdits{} }
	}
	ch := make(chan acquiregit.SiblingEdits, 1)
	go func() { ch <- s.siblingEdits(ctx, root) }()
	return func() acquiregit.SiblingEdits { return <-ch }
}

// applySiblingAdvisory adds to resp one note per file of paths a sibling
// worktree edits, and one when the check was incomplete, with the same in
// resp.SiblingWorktrees. Nothing is added when paths is empty or there is
// nothing to say.
func applySiblingAdvisory(resp *Response, edits acquiregit.SiblingEdits, paths []string) {
	if len(paths) == 0 {
		return
	}
	adv := SiblingWorktreeAdvisory{Overlaps: edits.Overlap(paths), Skipped: edits.Skipped}
	if len(adv.Overlaps) == 0 && adv.Skipped == "" {
		return
	}
	for _, o := range adv.Overlaps {
		resp.Notes = append(resp.Notes, "Sibling worktree: "+o.Advisory()+".")
	}
	if adv.Skipped != "" {
		resp.Notes = append(resp.Notes, "worktree_check_skipped: "+adv.Skipped+
			". Edits in the worktrees not checked are unknown, not absent.")
	}
	resp.SiblingWorktrees = &adv
}
