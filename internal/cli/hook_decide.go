package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/hashcache"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

// decidePreTool is the PreToolUse decision for one call: the answer to give,
// or nil to let the call through. The command hook and the resident
// hook_pre_tool tool share it. hashes, when set, is the resident server's
// hash cache. served, when set, is the repository the resident server serves.
func decidePreTool(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache, served string) []byte {
	answer, _, _, _ := decidePreToolRecord(ctx, g, in, hashes, served)
	return answer
}

// residentPreTool is the hook_pre_tool tool's decision for one call. It is
// the command hook's decision, kept in the same ledger: without its rows the
// resident form had no second-Read rule (every whole-file Read of a long file
// was narrowed again) and no Write interlock (nothing said a Read was
// narrowed). The row is spooled before the answer goes out, as the command
// hook spools it (hookledger/spool.go): both forms write a decision the same
// way, and the session's next call, which opens the ledger and so moves the
// spool in first, finds it.
func residentPreTool(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache, served string) []byte {
	answer, root, row, record := decidePreToolRecord(ctx, g, in, hashes, served)
	if record && root != "" {
		hookledger.Spool(root, row)
	}
	return answer
}

// decidePreToolRecord is decidePreTool with the ledger row to record.
//
// The command hook runs as the user, in the user's directory, so it finds the
// project from cwd. A server takes cwd from its caller, who could name any
// directory on the machine and so have the server open another project's
// index and settings. A served root is therefore the only project a server
// answers for; a call from outside it is let through unanswered.
func decidePreToolRecord(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache, served string) (answer []byte, root string, row hookledger.Row, record bool) {
	if served != "" {
		if in.CWD != "" && !dirWithin(in.CWD, served) {
			return nil, "", row, false
		}
		root = served
	} else {
		root = hookRoot(g, in.CWD)
	}
	if root == "" {
		return nil, "", row, false
	}
	cfg, err := hookrouter.LoadConfig(root)
	if err != nil {
		return nil, "", row, false // doctor says why
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", row, false
	}
	var closeIndex func()
	defer func() {
		if closeIndex != nil {
			closeIndex()
		}
	}()
	session := &hookSessionLedger{root: root}
	defer session.close()
	r := hookrouter.Router{
		Root: root, Config: cfg, Binary: hookBinary(),
		Rules: func() hookrouter.Rules { return hookRules(home, root, in.CWD) },
		Index: func(ctx context.Context) hookrouter.Index {
			ix, stop := openHookIndex(ctx, root)
			closeIndex = stop
			if ix != nil {
				ix.Hashes = hashes
			}
			if ix == nil {
				return nil // not ix: a nil *Index in the interface is not nil
			}
			return ix
		},
		SemanticDiff: semanticDiffAvailable(g),
		PrecheckRead: true,
		Ledger:       func(context.Context) hookrouter.SessionLedger { return session },
	}
	out, row, record := r.Dispatch(ctx, in)
	if out != nil {
		encoded, err := hookrouter.ClaudeCode.Encode(out)
		if err != nil {
			return nil, "", row, false
		}
		answer = encoded
	}

	return answer, root, row, record
}

// dirWithin reports whether dir is root or a folder below it. Both are
// resolved through links first, so a checkout reached by a linked path still
// counts, and a link inside root that leads out of it does not.
func dirWithin(dir, root string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	rel, err := filepath.Rel(resolveExisting(root), resolveExisting(dir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveExisting resolves the symlinks of the longest part of p that exists
// and keeps the rest as written. Both sides of dirWithin go through it, so a
// directory not yet created under a linked root (macOS's /var is
// /private/var) compares as the root does, while a link that exists is still
// followed to wherever it points.
func resolveExisting(p string) string {
	p = filepath.Clean(p)
	var tail []string
	for cur := p; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(append([]string{r}, tail...)...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}

// residentHookInstalled reports whether the project's Claude settings hold
// the mcp_tool form of the hook, which is when serve offers hook_pre_tool.
func residentHookInstalled(root string) bool {
	for _, name := range []string{"settings.json", "settings.local.json"} {
		b, err := claudeconfig.ReadFile(filepath.Join(root, ".claude", name))
		if err != nil {
			continue
		}
		hooks, err := claudeconfig.PreToolHooks(b)
		if err != nil {
			continue
		}
		for _, h := range hooks {
			if h.MCP {
				return true
			}
		}
	}
	return false
}
