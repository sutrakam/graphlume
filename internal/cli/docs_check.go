package cli

import (
	"fmt"
	"path"
	"strings"
	"text/tabwriter"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/doclink"
	"github.com/satyendrakumarsingh/graphlume/internal/security"

	"github.com/spf13/cobra"
)

// docsCheckMaxBytes bounds how much of one Markdown file is read.
const docsCheckMaxBytes = 4 << 20

// docsFinding is a reference in a document that matches nothing in the index.
type docsFinding struct {
	Kind    string `json:"kind"` // "symbol" or "path"
	Text    string `json:"text"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Closest string `json:"closest,omitempty"`
}

type docsCheckReport struct {
	Findings []docsFinding `json:"findings"`
	Files    int           `json:"files_checked"`
	Refs     int           `json:"references_checked"`
}

func newDocsCheckCmd(g *Global) *cobra.Command {
	var failOn string
	cmd := &cobra.Command{
		Use:   "docs-check",
		Short: "Find names and paths in Markdown and instruction files that match nothing",
		Long: `Reads the Markdown files in the index (READMEs, docs, ADRs and the files that
instruct agents) and reports each backticked reference that no longer matches
the code: a code-shaped name that no definition has, and a repository path that
is neither a file nor a directory.

  graphlume docs-check
  graphlume docs-check --fail-on any

Each finding gives file:line and, for a name, the closest name the index has
now. Plain words, commands, URLs, globs, placeholders and fenced code blocks
are prose and are not judged. A name used in the document for something that
is not a definition (a config key, a column) can still be reported; the check
says the index has no such definition, not that the document is wrong.

The command only reads. It never edits a document.

--fail-on any|symbol|path exits non-zero when a finding of that kind exists,
so a pipeline can gate on it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch failOn {
			case "", "any", "symbol", "path":
			default:
				return exitUsage(fmt.Errorf("--fail-on %q: want any, symbol or path", failOn))
			}
			return runDocsCheck(cmd, g, failOn)
		},
	}
	cmd.Flags().StringVar(&failOn, "fail-on", "", "exit non-zero when a finding of this kind exists (any|symbol|path)")
	return cmd
}

func isMarkdownPath(p string) bool {
	l := strings.ToLower(p)
	return strings.HasSuffix(l, ".md") || strings.HasSuffix(l, ".markdown") || strings.HasSuffix(l, ".mdx")
}

func runDocsCheck(cmd *cobra.Command, g *Global, failOn string) error {
	ctx := cmd.Context()
	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()

	files, err := s.reg.Files(ctx, s.runID)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, f := range files {
		known[f.Path] = true
		for d := path.Dir(f.Path); d != "." && d != "/" && !known[d+"/"]; d = path.Dir(d) {
			known[d+"/"] = true
		}
	}

	cfg := g.Config()
	rep := docsCheckReport{Findings: []docsFinding{}}
	symbolOK := map[string]bool{}
	closest := map[string]string{}

	for _, f := range files {
		if !isMarkdownPath(f.Path) {
			continue
		}
		if _, err := security.ValidatePath(cfg.RepoRoot, f.Path); err != nil {
			g.Log().Warn("refusing to read a file that resolves outside the repository", "path", f.Path, "error", err)
			continue
		}
		src, err := readDocHead(cfg.RepoRoot, f.Path, docsCheckMaxBytes)
		if err != nil {
			continue
		}
		rep.Files++
		for _, ref := range doclink.ExtractRefs(src) {
			rep.Refs++
			switch ref.Kind {
			case doclink.RefPath:
				if docPathExists(known, f.Path, ref.Text) {
					continue
				}
				rep.Findings = append(rep.Findings, docsFinding{Kind: "path", Text: ref.Text, File: f.Path, Line: ref.Line})
			case doclink.RefSymbol:
				name := ref.Text
				if i := strings.LastIndex(name, "."); i >= 0 {
					name = name[i+1:]
				}
				ok, seen := symbolOK[name]
				if !seen {
					hits, err := s.reg.FindSymbolsByName(ctx, s.runID, name, "", 1)
					if err != nil {
						return err
					}
					ok = len(hits) > 0
					symbolOK[name] = ok
					if !ok {
						if fz, err := s.reg.FuzzySymbols(ctx, s.runID, name, "", 5); err == nil {
							if names := suggestionNames(fz); len(names) > 0 {
								closest[name] = names[0]
							}
						}
					}
				}
				if ok {
					continue
				}
				rep.Findings = append(rep.Findings, docsFinding{
					Kind: "symbol", Text: ref.Text, File: f.Path, Line: ref.Line, Closest: closest[name],
				})
			}
		}
	}

	out := cmd.OutOrStdout()
	if g.JSON {
		if err := emitJSON(out, rep); err != nil {
			return err
		}
	} else {
		renderDocsCheck(cmd, rep)
	}
	for _, f := range rep.Findings {
		if failOn == "any" || failOn == f.Kind {
			return exitVerdict(fmt.Errorf("%d reference(s) in documents match nothing (--fail-on %s)", len(rep.Findings), failOn))
		}
	}
	return nil
}

// docPathExists reports whether ref names a file or directory in the index,
// from the repository root or from the document's own directory.
func docPathExists(known map[string]bool, doc, ref string) bool {
	dir := strings.HasSuffix(ref, "/")
	for _, base := range []string{"", path.Dir(doc)} {
		p := path.Clean(path.Join(base, strings.TrimPrefix(ref, "./")))
		if p == "." {
			return true
		}
		if dir {
			p += "/"
		}
		if known[p] || (!dir && known[p+"/"]) {
			return true
		}
	}
	return false
}

// readDocHead is the first limit bytes of the document at rel (relative to
// root). The file may have changed since it was indexed, so it is read through
// the root: a link leading outside it is refused at open time, and a FIFO is
// refused rather than waited on.
func readDocHead(root, rel string, limit int64) ([]byte, error) {
	head, _, err := security.ReadHeadContained(root, rel, int(limit))
	return head, err
}

func renderDocsCheck(cmd *cobra.Command, rep docsCheckReport) {
	out := cmd.OutOrStdout()
	if len(rep.Findings) == 0 {
		fmt.Fprintf(out, "No reference in %d document(s) matches nothing (%d checked).\n", rep.Files, rep.Refs)
		return
	}
	fmt.Fprintf(out, "%d reference(s) match nothing in %d document(s):\n\n", len(rep.Findings), rep.Files)
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, "WHERE\tKIND\tREFERENCE\tCLOSEST")
	for _, f := range rep.Findings {
		fmt.Fprintf(tw, "%s:%d\t%s\t%s\t%s\n", f.File, f.Line, f.Kind, f.Text, f.Closest)
	}
	_ = tw.Flush()
	fmt.Fprintln(out, "\nA name here has no definition in the index; it may still be right (a config key, a column).")
}
