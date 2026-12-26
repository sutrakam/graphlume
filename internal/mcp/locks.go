package mcp

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// lockArgs is the 'lock' action: what the calling agent is about to change,
// for the agents in the repository's other worktrees to see. An empty Kind
// takes the lock (or extends the one LockID names), 'release' gives it up and
// 'list' shows what is locked now.
type lockArgs struct {
	Path, Name string
	Note       string
	Kind       string
	LockID     string
}

// maxLocksNoted is how many locks an answer's notes name.
const maxLocksNoted = 3

func (s *Server) lockCode(ctx context.Context, req *sdk.CallToolRequest, args lockArgs) (*sdk.CallToolResult, *Response, error) {
	root := s.deps.Config.RepoRoot
	if root == "" {
		return failWith("unsupported", "Serve a project to lock its files.", "this server has no project directory")
	}
	scope, now := sharedstore.LockScopeOf(root), time.Now()
	kind, id := strings.ToLower(strings.TrimSpace(args.Kind)), strings.TrimSpace(args.LockID)
	resp := &Response{}
	switch kind {
	case "list":
		live, err := sharedstore.LiveLocks(ctx, scope.Common, now)
		if err != nil {
			return failFrom(err, "read the locks: %v", err)
		}
		live = s.showLocks(scope.Project(live))
		resp.Summary = fmt.Sprintf("%s in this repository's worktrees.", pluralCount(len(live), "live lock"))
		resp.Items = lockItems(live, scope.Worktree)
		return s.reply(ctx, req, resp)
	case "release", "":
	default:
		return failWith("invalid_argument", "Pass kind: '' to take or extend a lock, 'release' with lock_id, or 'list'.", "unknown lock kind: %s", args.Kind)
	}

	if kind == "release" && id == "" {
		return failWith("invalid_argument", "Pass lock_id: the id the lock action answered with.", "lock_id must not be empty")
	}
	locks, err := sharedstore.OpenLocks(ctx, scope.Common)
	if err != nil {
		return failFrom(err, "open the locks: %v", err)
	}
	defer func() { _ = locks.Close() }()
	if kind == "release" {
		n, err := locks.Release(ctx, id, now)
		if err != nil {
			return lockFailure(err)
		}
		resp.Summary = fmt.Sprintf("Released %s.", pluralCount(n, "locked target"))
		return s.reply(ctx, req, resp)
	}

	r := sharedstore.LockRequest{ID: id, Worktree: scope.Worktree, Note: args.Note}
	if p := strings.TrimSpace(args.Path); p != "" {
		if sharedstore.OutsidePath(p) {
			return failWith("invalid_argument", "Pass the path as the index names it, relative to the project's root.", "path must be inside the project")
		}
		if !inPathScope(s.deps.PathScope, p) {
			return failWith("permission_denied", "Lock a path this server serves.", "the path is outside this server's scope")
		}
		r.Targets = []sharedstore.LockTarget{{Path: scope.Prefix + p, Symbol: args.Name}}
	} else if id == "" || strings.TrimSpace(args.Name) != "" {
		return failWith("invalid_argument", "Pass path: the file, or a directory ending in '/'; add name to lock one symbol of the file.", "path must not be empty")
	}
	held, conflicts, err := locks.Acquire(ctx, r, now)
	if err != nil {
		return lockFailure(err)
	}
	if len(conflicts) > 0 {
		conflicts = s.showLocks(scope.Project(conflicts))
		resp.Summary = "Not locked: another agent holds a lock on this code. Work on something else, or wait until it is released or expires."
		resp.Items = lockItems(conflicts, scope.Worktree)
		return s.reply(ctx, req, resp)
	}
	resp.Summary = fmt.Sprintf("Locked until %s. lock_id: %s", held[0].Expires.Format("15:04 MST"), held[0].ID)
	resp.Items = lockItems(s.showLocks(scope.Project(held)), scope.Worktree)
	resp.Notes = append(resp.Notes, "The lock is advice to the other agents and stops no edit. Pass lock_id to extend it or add a path, "+
		"and kind 'release' with it when you are done.")
	return s.reply(ctx, req, resp)
}

func lockFailure(err error) (*sdk.CallToolResult, *Response, error) {
	switch {
	case errors.Is(err, sharedstore.ErrLockNotHeld):
		return failWith("not_found", "The lock expired or was released. Call lock with a path to take a new one.", "no lock is held under that lock_id")
	case errors.Is(err, sharedstore.ErrLockTarget):
		return failEcho("invalid_argument", "The text under SOURCE EVIDENCE says what is wrong with the request.", "the lock was refused"+errEvidenceTail, err.Error())
	}
	return failFrom(err, "write the lock: %v", err)
}

// showLocks is what this server's client may see of locks: those on paths it
// is served, and, unless the client is the person at this machine, a holder's
// folder by its name and not by its place on the disk.
func (s *Server) showLocks(locks []sharedstore.Lock) []sharedstore.Lock {
	var out []sharedstore.Lock
	own := ""
	if !s.deps.KeepOutputs {
		own = sharedstore.LockScopeOf(s.deps.Config.RepoRoot).Worktree
	}
	for _, k := range locks {
		if len(s.deps.PathScope) > 0 && !inPathScope(s.deps.PathScope, k.Path) {
			continue
		}
		if own != "" && k.Worktree != own {
			k.Worktree = path.Base(strings.ReplaceAll(k.Worktree, `\`, "/"))
		}
		out = append(out, k)
	}
	return out
}

// lockItems lists locks. The holder's note is another agent's text, so it is
// shown as evidence and never in a sentence of the answer's own.
func lockItems(locks []sharedstore.Lock, worktree string) []Item {
	out := make([]Item, 0, len(locks))
	for _, k := range locks {
		why := "locked in this worktree"
		if k.Worktree != worktree {
			why = "locked in worktree " + k.Worktree
		}
		out = append(out, Item{Kind: "lock", Name: cmpOrName(k.Symbol, k.Path), Path: k.Path,
			Why: why + " until " + k.Expires.Format("15:04 MST"), Excerpt: k.Note})
	}
	return out
}

func cmpOrName(symbol, path string) string {
	if symbol != "" {
		return symbol
	}
	return path
}

// noteLocks adds a note for each lock another worktree holds on one of paths.
// It is advice: locks that cannot be read are left out.
func (s *Server) noteLocks(ctx context.Context, resp *Response, paths []string) {
	root := s.deps.Config.RepoRoot
	if root == "" || len(paths) == 0 {
		return
	}
	scope := sharedstore.LockScopeOf(root)
	live, err := sharedstore.LiveLocks(ctx, scope.Common, time.Now())
	if err != nil || len(live) == 0 {
		return
	}
	resp.Notes = append(resp.Notes, sharedstore.LockAdvice(s.showLocks(scope.Project(sharedstore.LocksElsewhere(live, scope.Worktree, scope.Paths(paths)))), maxLocksNoted)...)
}
