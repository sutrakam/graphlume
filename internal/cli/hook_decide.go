package cli

import (
	"context"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
	"github.com/satyendrakumarsingh/graphlume/internal/hashcache"
	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// decidePreTool is the PreToolUse decision for one call: the answer to give,
// or nil to let the call through. The command hook and the resident
// hook_pre_tool tool share it. hashes, when set, is the resident server's
// hash cache.
func decidePreTool(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache) []byte {
	answer, _, _, _ := decidePreToolRecord(ctx, g, in, hashes)
	return answer
}

// decidePreToolRecord is decidePreTool with the ledger row to record.
func decidePreToolRecord(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache) (answer []byte, root string, row hookledger.Row, record bool) {
	root = hookRoot(g, in.CWD)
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
		Ledger:       func(context.Context) hookrouter.SessionLedger { return hookSessionLedger{root: root} },
	}
	out, row, record := r.Dispatch(ctx, in)
	if out != nil {
		encoded, err := out.Encode()
		if err != nil {
			return nil, "", row, false
		}
		answer = encoded
	}

	return answer, root, row, record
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
