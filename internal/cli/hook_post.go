package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/repeats"
)

func newHookPostToolCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "post-tool",
		Short: "Record what a GraphLume answer named and what a Read returned, and name callers an edit may have broken (PostToolUse)",
		Long: `Reads a PostToolUse event as JSON on standard input.

  mcp__graphlume__*  The files and lines the answer named are kept, per
                     session, so the Read guard can point at the part of a
                     file the agent just asked about.
  Read               The size of what the Read returned is kept, so 'gain'
                     can subtract the reads that followed an outline. Of a
                     large one, a hash of the lines is kept too, so the
                     same Read of unchanged lines is not sent twice.
  Bash               Lines the same agent was already shown in the last 30
                     minutes, 20 or more in a row and unchanged, are left out
                     of the result with a note in their place. The same
                     command run again is answered whole. Only for a Claude
                     Code version known to accept a changed result, and off
                     with repeat_guard_enabled = false.
  Edit, Write,       The edited file is parsed once and its definitions
  MultiEdit          compared with the ones the index recorded. A definition
                     whose parameter count or signature changed, or that is
                     gone, and that other files call at high or exact
                     confidence, is named with those call sites (up to 10 per
                     definition) as context added to the call. Nothing is
                     printed when nothing may be broken. Nothing is
                     re-indexed.

It keeps hashes, line numbers and byte counts in .graphlume/hooks.db, and
salted hashes of the lines shown in ~/.graphlume/shown for a day at most: never
a path, a name or file contents. It never blocks or changes a call, prints
nothing on any error or past its time bound, and always exits 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out := postTool(cmd.Context(), g, cmd.InOrStdin(), time.Now()); len(out) > 0 {
				_, _ = cmd.OutOrStdout().Write(out)
			}
			return nil
		},
	}
}

// postTool records one PostToolUse event, best effort and bounded by the
// bounds in ctx (preToolTimes). Its answer is the note to add to the call, nil
// for none: after an Edit, Write or MultiEdit of an indexed file, the callers
// it may have broken (editAnswer); and in hook_mode = "enrich", on a Read of a
// file the index parsed in part.
func postTool(ctx context.Context, g *Global, stdin io.Reader, now time.Time) (answer []byte) {
	defer func() {
		if recover() != nil {
			answer = nil // a recorder must never fail the user's call
		}
	}()
	times := preToolTimes(ctx)
	ctx, cancel := context.WithTimeout(ctx, times.wall)
	defer cancel()
	in, ok := readPostTool(stdin, times.input)
	if !ok || in.SessionID == "" {
		return nil
	}
	root := hookRoot(g, in.CWD)
	if root == "" {
		return nil
	}
	if editTool(in.ToolName) {
		return editAnswer(ctx, root, in) // reads the index and writes nothing
	}
	if g.hookReadOnly {
		return nil // as root, a record would leave a root-owned ledger behind
	}
	switch {
	case hookrouter.GraphLumeTool(in.ToolName):
		hookledger.RecordGraph(ctx, root, in.SessionID, now)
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
		if text := hookrouter.ReadText(in.ToolResponse); strings.Count(text, "\n") >= repeats.MinLines-1 && repeatsLeftOut(root) {
			repeats.Update(ctx, in.SessionID, now, func(m *repeats.Memory) bool { m.Shown(text, now); return true })
		}
		p, ok := in.ToolInput["file_path"].(string)
		if !ok || p == "" {
			return nil
		}
		hookledger.RecordRead(ctx, root, hookledger.ReadRow{Session: in.SessionID, Time: now,
			Hash: hookledger.FileKey(cmpOr(in.CWD, root), p), Bytes: hookrouter.ReadResponseBytes(in.ToolResponse), Ranged: hookrouter.Ranged(in.ToolInput),
			Part: hookrouter.ShownBy(root, in), FileHash: hookrouter.FileHash(root, in)})
		return readCoverageAnswer(ctx, root, in)
	case in.ToolName == "Bash":
		return repeatAnswer(ctx, root, in, now)
	}
	return nil
}

// readCoverageAnswer is the PostToolUse note for a Read of a partly parsed
// file, when the project asks for enrich mode. It fails open: any error, and
// the 2 s deadline, leave the call as it was.
func readCoverageAnswer(ctx context.Context, root string, in hookrouter.PostInput) []byte {
	cfg, err := hookrouter.LoadConfig(root)
	if err != nil || cfg.HookMode != hookrouter.ModeEnrich {
		return nil
	}
	p, _ := in.ToolInput["file_path"].(string)
	if !filepath.IsAbs(p) {
		p = filepath.Join(cmpOr(in.CWD, root), p)
	}
	ctx, cancel := context.WithTimeout(ctx, hookrouter.EnrichDeadline)
	defer cancel()
	ix, stop := openHookIndex(ctx, root)
	if ix == nil {
		return nil
	}
	defer stop()
	status, err := ix.ParseStatus(ctx, p)
	if err != nil {
		return nil
	}
	note := hookrouter.ReadCoverageNote(in, status)
	if note == nil {
		return nil
	}
	out, err := note.Encode()
	if err != nil {
		return nil
	}
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func readPostTool(r io.Reader, wait time.Duration) (hookrouter.PostInput, bool) {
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
	case <-time.After(wait):
		return hookrouter.PostInput{}, false
	}
}
