package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/edit"
	"github.com/satyendrakumarsingh/graphlume/internal/pattern"

	"github.com/spf13/cobra"
)

// # Pattern
//
// Structural search: a code snippet with placeholders, matched against the
// parse trees of the indexed files of one language. With --rewrite the
// command prints the rewrite as a plan and writes nothing; a plan is applied
// through the MCP pattern action's plan_token, which re-checks every file and
// its parse first.

type patternOptions struct {
	snippet string
	lang    string
	within  string
	limit   int
	rewrite string
	json    bool
}

func newPatternCmd(g *Global) *cobra.Command {
	var o patternOptions
	cmd := &cobra.Command{
		Use:   "pattern <snippet>",
		Short: "Find code by its shape: a snippet with placeholders, matched on the parse tree",
		Long: `Searches the indexed files of one language for code shaped like the snippet.

  graphlume pattern --lang go 'os.Remove($P);'          calls whose result is ignored
  graphlume pattern --lang go 'log($$$ARGS)'           every call to log, any arguments
  graphlume pattern --lang python 'if $A == $A: $$$B'  a comparison of a thing with itself
  graphlume pattern --lang go 'log($$$A)' --rewrite 'logf(ctx, $$$A)'

$NAME matches one node and $$$NAME a run of nodes; $_ and $$$ match without
capturing. A call snippet ending in ";" matches only where the call stands as a
statement, so its result is ignored. Files, matches, time per file and node
visits are bounded; a search that hit a bound says so.

--rewrite prints the planned change of every file and writes nothing. A file
whose rewritten content would not parse is refused. To apply a plan, use the
MCP pattern action: it returns a plan_token that writes exactly the plan.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			o.snippet = args[0]
			o.json = g.JSON
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()
			files, err := s.reg.FolderFiles(ctx, s.runID)
			if err != nil {
				return err
			}
			cands := make([]pattern.Candidate, len(files))
			for i, f := range files {
				cands[i] = pattern.Candidate{Path: f.Path, Lang: f.Language}
			}
			return runPattern(ctx, cmd.OutOrStdout(), g.Config().RepoRoot, cands, o)
		},
	}
	cmd.Flags().StringVar(&o.lang, "lang", "", "language of the snippet: "+strings.Join(pattern.Languages(), ", "))
	cmd.Flags().StringVar(&o.within, "within", "", "search only paths starting with this prefix")
	cmd.Flags().IntVarP(&o.limit, "limit", "n", 0, "maximum matches (default 200)")
	cmd.Flags().StringVar(&o.rewrite, "rewrite", "", "print the plan to replace each match with this template; nothing is written")
	return cmd
}

// runPattern searches cands under root and prints the matches, or the
// rewrite plan. It never writes a file.
func runPattern(ctx context.Context, out io.Writer, root string, cands []pattern.Candidate, o patternOptions) error {
	if strings.TrimSpace(o.lang) == "" {
		return errors.New("give --lang: " + strings.Join(pattern.Languages(), ", "))
	}
	p, err := pattern.Compile(o.lang, o.snippet)
	if err != nil {
		return err
	}
	var rw *pattern.Rewriter
	if o.rewrite != "" {
		if rw, err = p.Rewriter(o.rewrite); err != nil {
			return err
		}
	}
	lim := pattern.DefaultLimits()
	if o.limit > 0 {
		lim.MaxMatches = o.limit
	}
	ed := edit.New(root, edit.WithMaxFileBytes(lim.MaxFileBytes))
	res := pattern.Run(ctx, p, cands, o.within, lim, func(path string) ([]byte, error) {
		f, prob, err := ed.Load(path)
		switch {
		case err != nil:
			return nil, err
		case prob != nil:
			return nil, errors.New(prob.Reason)
		case !f.Exists:
			return nil, errors.New("no longer exists")
		}
		return f.Data, nil
	})
	if rw == nil {
		if o.json {
			if res.Matches == nil {
				res.Matches = []pattern.Match{}
			}
			return emitJSON(out, res)
		}
		writePatternMatches(out, res)
		return nil
	}
	plan := rw.Plan(res)
	if o.json {
		type file struct {
			pattern.FileRewrite
			Diff string `json:"diff"`
		}
		files := make([]file, 0, len(plan.Files))
		for _, f := range plan.Files {
			files = append(files, file{FileRewrite: f, Diff: f.Diff()})
		}
		return emitJSON(out, map[string]any{"written": false, "applyable": plan.Applyable() && !res.Truncated,
			"files": files, "truncated": res.Truncated, "truncated_reasons": res.Reasons})
	}
	writePatternPlan(out, plan, res)
	return nil
}

func writePatternMatches(out io.Writer, res pattern.Result) {
	for _, m := range res.Matches {
		first, _, _ := strings.Cut(m.Text, "\n")
		_, _ = fmt.Fprintf(out, "%s:%d  %s\n", m.Path, m.Line, first)
	}
	_, _ = fmt.Fprintf(out, "%d match(es) in %d file(s) searched\n", len(res.Matches), res.Files)
	writePatternTruncation(out, res)
}

func writePatternPlan(out io.Writer, plan pattern.Plan, res pattern.Result) {
	refused := 0
	for _, f := range plan.Files {
		if f.Refused != "" {
			refused++
			_, _ = fmt.Fprintf(out, "%s: refused: %s\n", f.Path, f.Refused)
			continue
		}
		_, _ = io.WriteString(out, f.Diff())
	}
	_, _ = fmt.Fprintf(out, "rewrite plan, nothing written: %d file(s), %d refused because they would not parse\n", len(plan.Files), refused)
	writePatternTruncation(out, res)
}

func writePatternTruncation(out io.Writer, res pattern.Result) {
	if res.Truncated {
		_, _ = fmt.Fprintf(out, "stopped early, there may be more matches: %s\n", strings.Join(res.Reasons, "; "))
	}
}
