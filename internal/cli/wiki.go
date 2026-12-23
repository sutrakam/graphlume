package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/capability/communities"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

const (
	// wikiMembers bounds the files read for one page.
	wikiMembers = 400
	// wikiKeySymbols bounds the symbols, routes and tables listed on a page.
	wikiKeySymbols = 12
	wikiListed     = 20
)

func newWikiCmd(g *Global) *cobra.Command {
	var out string
	var limit int
	cmd := &cobra.Command{
		Use:   "wiki",
		Short: "Write one Markdown page per community of files, from the index alone",
		Long: `Writes docs/wiki (or --out): an index page and one page for each community
of files that refer to each other (the same groups as 'graphlume communities'),
listing its entry points, key symbols, routes, tables and files.

Every line comes from the index. No model is called and nothing is fetched. A
page describes how the indexed code refers to itself today; it is not a design
document, and the same index writes the same bytes.

  graphlume wiki
  graphlume wiki --out docs/wiki --limit 40`,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{textOnlyOutput: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if limit < 1 {
				return fmt.Errorf("--limit must be at least 1")
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			rep, err := communities.Detect(ctx, s.reg, s.runID, communities.Options{Limit: limit, Members: wikiMembers})
			if err != nil {
				return err
			}
			pages, err := buildWikiPages(ctx, s.reg, s.runID, rep)
			if err != nil {
				return err
			}

			dir := out
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(g.Config().RepoRoot, dir)
			}
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return fmt.Errorf("wiki: create %s: %w", out, err)
			}
			names := make([]string, 0, len(pages))
			for name := range pages {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if err := writeFileAtomicMode(filepath.Join(dir, name), []byte(pages[name]), 0o644); err != nil {
					return fmt.Errorf("wiki: write %s: %w", name, err)
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Wrote %d page(s) to %s\n", len(pages), out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "docs/wiki", "directory the pages are written to")
	cmd.Flags().IntVarP(&limit, "limit", "n", communities.DefaultLimit, "maximum communities to write a page for, largest first")
	return cmd
}

// wikiGraph is what a page is built from.
type wikiGraph interface {
	DefinitionsInFiles(ctx context.Context, runID int64, paths []string) (map[string]*registry.FileDefinitions, error)
	EndpointReport(ctx context.Context, runID int64) ([]registry.Endpoint, error)
	DataTouchedBy(ctx context.Context, runID int64, symbolIDs []int64, paths []string) ([]registry.DataTouch, []registry.DataTouch, error)
}

// buildWikiPages returns file name to content: index.md and one page for each
// community. It reads the index only.
func buildWikiPages(ctx context.Context, src wikiGraph, runID int64, rep *communities.Report) (map[string]string, error) {
	pages := map[string]string{}
	endpoints, err := src.EndpointReport(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("wiki: routes: %w", err)
	}

	var idx strings.Builder
	idx.WriteString("# Code wiki\n\nGenerated from the GraphLume index. Each page is one community of files that refer to each other; it describes how the indexed code refers to itself today, not a design.\n\n")
	used := map[string]bool{"index": true}
	for _, c := range rep.Communities {
		name := wikiPageName(c.Label, used)
		paths := make([]string, 0, len(c.Members))
		for _, m := range c.Members {
			paths = append(paths, m.Path)
		}
		page, err := wikiPage(ctx, src, runID, c, paths, endpoints)
		if err != nil {
			return nil, err
		}
		pages[name] = page
		fmt.Fprintf(&idx, "- [%s](%s): %d file(s)\n", wikiInline(c.Label), name, c.Files)
	}
	switch {
	case rep.Truncated:
		idx.WriteString("\nNo pages: the file graph is too large to partition in one request.\n")
	case len(rep.Communities) == 0:
		idx.WriteString("\nNo communities were found, so there are no pages.\n")
	}
	if rep.Omitted > 0 {
		fmt.Fprintf(&idx, "\n%d more %s, holding %d file(s), %s not written; raise --limit.\n", rep.Omitted, plural(rep.Omitted, "community", "communities"), rep.OmittedFiles, plural(rep.Omitted, "is", "are"))
	}
	pages["index.md"] = idx.String()
	return pages, nil
}

func wikiPage(ctx context.Context, src wikiGraph, runID int64, c communities.Community, paths []string, endpoints []registry.Endpoint) (string, error) {
	inMembers := make(map[string]bool, len(paths))
	for _, p := range paths {
		inMembers[p] = true
	}
	defs, err := src.DefinitionsInFiles(ctx, runID, paths)
	if err != nil {
		return "", fmt.Errorf("wiki: symbols of %s: %w", c.Label, err)
	}

	var entry, key []string
	for _, p := range paths {
		fd := defs[p]
		if fd == nil {
			continue
		}
		for _, sym := range fd.Symbols {
			line := fmt.Sprintf("`%s` (%s) at %s:%d", sym.Name, sym.Kind, p, sym.Range.Start.Line)
			if sym.Name == "main" && (sym.Kind == model.KindFunction || sym.Kind == model.KindMethod) {
				entry = append(entry, line)
			}
			if sym.Exported && isWikiKind(sym.Kind) {
				key = append(key, line)
			}
		}
	}

	var routes []string
	for _, e := range endpoints {
		if !inMembers[e.FilePath] && !inMembers[e.HandlerPath] {
			continue
		}
		line := fmt.Sprintf("`%s` at %s:%d", wikiInline(e.Signature), e.FilePath, e.Line)
		if e.Handler != "" {
			line += fmt.Sprintf(", handler `%s` (%s)", e.Handler, orWord(e.Confidence, "unbound"))
			entry = append(entry, fmt.Sprintf("`%s` handles `%s`", e.Handler, wikiInline(e.Signature)))
		}
		routes = append(routes, line)
	}

	tables := map[string]map[string]bool{}
	for start := 0; start < len(paths); start += 300 {
		t, _, err := src.DataTouchedBy(ctx, runID, nil, paths[start:min(start+300, len(paths))])
		if err != nil {
			return "", fmt.Errorf("wiki: tables of %s: %w", c.Label, err)
		}
		for _, d := range t {
			if tables[d.Name] == nil {
				tables[d.Name] = map[string]bool{}
			}
			tables[d.Name][d.Access] = true
		}
	}
	var tableLines []string
	for name, acc := range tables {
		var kinds []string
		for a := range acc {
			kinds = append(kinds, a)
		}
		sort.Strings(kinds)
		tableLines = append(tableLines, fmt.Sprintf("`%s` (%s)", name, strings.Join(kinds, ", ")))
	}
	sort.Strings(tableLines)

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%d file(s); %d relationship(s) inside the group and %d crossing it.\n\n", wikiInline(c.Label), c.Files, c.Internal, c.External)
	wikiSection(&b, "Entry points", entry, "none found in the index")
	wikiSection(&b, "Key symbols", key, "no exported definitions")
	wikiSection(&b, "Routes", routes, "none found in the index")
	wikiSection(&b, "Tables", tableLines, "none touched")
	b.WriteString("## Files\n\n")
	for _, m := range c.Members {
		fmt.Fprintf(&b, "- %s\n", m.Path)
	}
	if c.MembersOmitted > 0 {
		fmt.Fprintf(&b, "- and %d more\n", c.MembersOmitted)
	}
	return b.String(), nil
}

func wikiSection(b *strings.Builder, title string, lines []string, empty string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(lines) == 0 {
		fmt.Fprintf(b, "_%s._\n\n", empty)
		return
	}
	limit := wikiKeySymbols
	if title != "Key symbols" {
		limit = wikiListed
	}
	for i, l := range lines {
		if i == limit {
			fmt.Fprintf(b, "- and %d more\n", len(lines)-limit)
			break
		}
		fmt.Fprintf(b, "- %s\n", l)
	}
	b.WriteString("\n")
}

func isWikiKind(k model.EntityKind) bool {
	switch k {
	case model.KindFunction, model.KindMethod, model.KindClass, model.KindInterface, model.KindTypeAlias:
		return true
	}
	return false
}

func orWord(s, w string) string {
	if s == "" {
		return w
	}
	return s
}

// wikiInline makes text safe inside one Markdown line.
func wikiInline(s string) string {
	s = strings.NewReplacer("\n", " ", "\r", " ", "`", "'", "|", "/").Replace(s)
	return strings.TrimSpace(s)
}

// wikiPageName is a file name for a community label: lower case letters,
// digits and dashes, with a numeric suffix when two labels collapse together.
func wikiPageName(label string, used map[string]bool) string {
	var b strings.Builder
	dash := true
	for _, r := range strings.ToLower(label) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "community"
	}
	name := base
	for n := 2; used[name]; n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	used[name] = true
	return name + ".md"
}
