package cli

import (
	"context"
	"io"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

func newHookPostToolCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "post-tool",
		Short: "Record what a GraphLume answer named and what a Read returned (PostToolUse)",
		Long: `Reads a PostToolUse event as JSON on standard input and prints nothing.

  mcp__graphlume__*  The files and lines the answer named are kept, per
                     session, so the Read guard can point at the part of a
                     file the agent just asked about.
  Read               The size of what the Read returned is kept, so 'gain'
                     can subtract the reads that followed an outline.

It keeps hashes, line numbers and byte counts in .graphlume/hooks.db: never a
path, a name or file contents. It always exits 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			postTool(cmd.Context(), g, cmd.InOrStdin(), time.Now())
			return nil
		},
	}
}

// postTool records one PostToolUse event, best effort and bounded.
func postTool(ctx context.Context, g *Global, stdin io.Reader, now time.Time) {
	defer func() { _ = recover() }() // a recorder must never fail the user's call
	if g.hookReadOnly {
		return // as root, a record would leave a root-owned ledger behind
	}
	ctx, cancel := context.WithTimeout(ctx, hookWallLimit)
	defer cancel()
	in, ok := readPostTool(stdin)
	if !ok || in.SessionID == "" {
		return
	}
	root := hookRoot(g, in.CWD)
	if root == "" {
		return
	}
	switch {
	case hookrouter.GraphLumeTool(in.ToolName):
		var fs []hookledger.Focus
		for _, h := range hookrouter.FocusHits(in.ToolResponse) {
			rel := h.Path
			if filepath.IsAbs(rel) {
				r, ok := hookindex.Rel(root, rel)
				if !ok {
					continue
				}
				rel = r
			}
			fs = append(fs, hookledger.Focus{Session: in.SessionID, Time: now, PathKey: hookledger.PathKey(rel), Line: h.Line})
		}
		hookledger.RecordFocus(ctx, root, fs)
	case in.ToolName == "Read":
		captureReadResponse(root, in, now)
		p, ok := in.ToolInput["file_path"].(string)
		if !ok || p == "" {
			return
		}
		hookledger.RecordRead(ctx, root, hookledger.ReadRow{Session: in.SessionID, Time: now,
			Hash: hookledger.Hash(p), Bytes: int64(len(in.ToolResponse)), Ranged: hookrouter.Ranged(in.ToolInput)})
	}
}

func readPostTool(r io.Reader) (hookrouter.PostInput, bool) {
	type result struct {
		in  hookrouter.PostInput
		err error
	}
	ch := make(chan result, 1)
	go func() {
		in, err := hookrouter.ReadPostInput(r)
		ch <- result{in, err}
	}()
	select {
	case res := <-ch:
		return res.in, res.err == nil
	case <-time.After(hookInputWait):
		return hookrouter.PostInput{}, false
	}
}
