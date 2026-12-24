package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	gctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/prune"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/slice"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// packArgs are the pack action's inputs: a task text and/or files and
// symbols, and a budget in estimated tokens.
type packArgs struct {
	Task    string
	Files   []string
	Symbols []string
	Budget  int
	// MinConfidence is the floor of the relationships listed, default high.
	MinConfidence string
	// View "bodies" adds each symbol's condensed source; by default a symbol
	// gives its line range only.
	View string
}

// packDefaultTokens is the budget pack fills when the caller names none. The
// sweep in contextsweep_test.go kept it at the engine's 4000: the share of
// sections that fit still rose at every step up to it (35% at 1000, 43% at
// 3000, 56% at 4000), so no smaller budget came within two points.
const packDefaultTokens = gctx.DefaultPackBudget

const (
	// packMaxCitedLines bounds one cited range, so "a.go:1-99999" cannot
	// spend the budget on one citation.
	packMaxCitedLines = 400
	// packMaxSymbolsPerName bounds the definitions one name resolves to.
	packMaxSymbolsPerName = 3
	// packMaxTaskNames bounds the identifiers read out of the task text.
	packMaxTaskNames = 8
	// packEdgeLimit bounds the relationships fetched per symbol and direction.
	packEdgeLimit = 30
	// packBodyChars is the size a symbol body is condensed to.
	packBodyChars = 1500
)

var (
	packCitationRe = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.[A-Za-z0-9]+):(\d+)(?:-(\d+))?`)
	packNameRe     = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{3,}`)
)

type packCitation struct {
	Path       string
	Start, End int
}

// parsePackCitations reads file:line and file:start-end references out of
// text, in order of appearance, without repeats.
func parsePackCitations(text string) []packCitation {
	var out []packCitation
	seen := map[packCitation]bool{}
	for _, m := range packCitationRe.FindAllStringSubmatch(text, -1) {
		start, _ := strconv.Atoi(m[2])
		end := start
		if m[3] != "" {
			end, _ = strconv.Atoi(m[3])
		}
		if start < 1 || end < start {
			continue
		}
		c := packCitation{Path: filepath.ToSlash(m[1]), Start: start, End: min(end, start+packMaxCitedLines-1)}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// packTaskNames are identifier-shaped words of the task (camelCase,
// PascalCase or snake_case), in order, without repeats.
func packTaskNames(task string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range packNameRe.FindAllString(task, -1) {
		if seen[w] || (!strings.Contains(w, "_") && strings.ToLower(w) == w) {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) == packMaxTaskNames {
			break
		}
	}
	return out
}

func packLanguage(path string) string {
	switch filepath.Ext(path) {
	case ".go":
		return "go"
	case ".py":
		return "python"
	}
	return ""
}

func (s *Server) packAction(ctx context.Context, req *sdk.CallToolRequest, args packArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Task) == "" && len(args.Files) == 0 && len(args.Symbols) == 0 {
		return failWith("invalid_argument",
			"Pass query (the task), files or symbols, then call pack again.",
			"pack needs a task, files or symbols")
	}
	budget := args.Budget
	switch {
	case budget == 0:
		budget = packDefaultTokens
	case budget < gctx.MinPackBudget || budget > gctx.MaxPackBudget:
		return failWith("invalid_argument",
			fmt.Sprintf("Pass max_tokens between %d and %d, or omit it.", gctx.MinPackBudget, gctx.MaxPackBudget),
			"max_tokens %d is out of range", budget)
	}
	floor, err := parseContextMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	viewMode, err := parseContextView(args.View)
	if err != nil {
		return failEvidence("invalid_argument", "Pass view=signatures or view=bodies, or omit view.", "view is not signatures or bodies", err.Error())
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	var secs []gctx.PackSection
	files := map[string]bool{}
	for _, f := range args.Files {
		if f = strings.TrimSpace(f); f != "" {
			files[filepath.ToSlash(filepath.Clean(f))] = true
		}
	}

	// Part 1: the lines the task cites, as they are on disk today.
	for _, c := range parsePackCitations(args.Task) {
		label := fmt.Sprintf("%s:%d-%d", c.Path, c.Start, c.End)
		f, rerr := s.readRepoFile(c.Path)
		if rerr != nil {
			secs = append(secs, gctx.PackSection{Part: gctx.PackPartCited, Label: label,
				Header: "UNKNOWN: " + c.Path + " could not be read from the repository"})
			continue
		}
		files[f.Rel] = true
		if f.isSecretBearing() {
			secs = append(secs, gctx.PackSection{Part: gctx.PackPartCited, Label: label,
				Header: "UNKNOWN: " + c.Path + " is a credentials file; its contents are never served"})
			continue
		}
		secs = append(secs, gctx.PackSection{Part: gctx.PackPartCited, Label: label,
			Body: numberedLines(f.maskValues(string(f.Src)), c.Start, c.End)})
	}

	// Symbols: the named ones, then the identifiers of the task that are
	// definitions. Order is the order given, so it is canonical.
	names := append(append([]string(nil), args.Symbols...), packTaskNames(args.Task)...)
	seenName := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seenName[name] {
			continue
		}
		seenName[name] = true
		hits, herr := s.deps.Registry.FindSymbolsByName(ctx, runID, name, "", packMaxSymbolsPerName+1)
		if herr != nil || len(hits) == 0 {
			continue
		}
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].FilePath != hits[j].FilePath {
				return hits[i].FilePath < hits[j].FilePath
			}
			return hits[i].StartLine < hits[j].StartLine
		})
		header := ""
		if len(hits) > packMaxSymbolsPerName {
			hits = hits[:packMaxSymbolsPerName]
			header = "AMBIGUOUS: " + name + " has more definitions than are shown"
		} else if len(hits) > 1 {
			header = "AMBIGUOUS: " + name + " is defined in " + strconv.Itoa(len(hits)) + " places; all are shown"
		}
		for _, sym := range hits {
			files[sym.FilePath] = true
			secs = append(secs, s.packRelations(ctx, runID, sym, header, floor)...)
			label := fmt.Sprintf("%s (%s:%d-%d)", sym.Name, sym.FilePath, sym.StartLine, sym.EndLine)
			switch viewMode {
			case contextViewRanges:
				// The line range alone: the agent reads it when it needs it.
				secs = append(secs, gctx.PackSection{Part: gctx.PackPartBodies, Label: label})
			case contextViewSignatures:
				if body := s.packBody(ctx, runID, sym); body != "" {
					if pruned, perr := prune.PruneFile(sym.FilePath, []byte(body)); perr == nil && len(pruned) > 0 {
						body = strings.TrimSpace(string(pruned))
					} else {
						body = firstNonEmptyLine(body)
					}
					secs = append(secs, gctx.PackSection{Part: gctx.PackPartBodies, Label: label, Body: body})
				} else {
					secs = append(secs, gctx.PackSection{Part: gctx.PackPartBodies, Label: label})
				}
			default:
				if body := s.packBody(ctx, runID, sym); body != "" {
					secs = append(secs, gctx.PackSection{Part: gctx.PackPartBodies, Label: label, Body: body})
				}
			}
			if sec, ok := s.packNoteSection(ctx, runID, sym); ok {
				secs = append(secs, sec)
			}
		}
	}

	// Part 2: declarations of every touched file, in path order.
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		f, rerr := s.readRepoFile(p)
		if rerr != nil || f.isSecretBearing() {
			continue
		}
		pruned, perr := prune.PruneFile(p, f.Src)
		if perr != nil {
			continue
		}
		secs = append(secs, gctx.PackSection{Part: gctx.PackPartDeclarations, Label: p, Body: f.maskValues(string(pruned))})
	}

	plan := gctx.PlanPack(secs, budget)
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("Pack of %d section(s), about %d of %d estimated tokens.",
			len(plan.Sections), plan.Tokens(), budget),
		wholeExcerpt: true,
		repeatable:   true,
	}
	for _, sec := range plan.Sections {
		resp.Items = append(resp.Items, Item{Kind: "pack_section", Why: sec.Part, Excerpt: sec.Text})
	}
	for _, row := range plan.Rows {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%s: %d included, %d cut", row.Part, row.Included, row.Cut))
	}
	if viewMode == contextViewRanges {
		resp.Notes = append(resp.Notes, "Symbols give their line range, not their source; pass view=signatures or view=bodies for the source.")
	}
	if floor != model.ConfidenceLow {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Relationships below %s confidence are left out; pass min_confidence=low for all of them.", floor))
	}
	if plan.Cut > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"INCOMPLETE: %d section(s) were cut to fit %d estimated tokens; ask with a larger max_tokens or for the part itself.",
			plan.Cut, budget))
	}
	return s.reply(ctx, req, resp)
}

// numberedLines is lines start..end of text with their line numbers.
func numberedLines(text string, start, end int) string {
	lines := strings.Split(text, "\n")
	var b strings.Builder
	for n := start; n <= end && n <= len(lines); n++ {
		fmt.Fprintf(&b, "%d: %s\n", n, lines[n-1])
	}
	return strings.TrimRight(b.String(), "\n")
}

// packRelations are the callers and callees of sym, one section per direction
// and confidence tier so exact and high edges are paid for before medium ones.
// Low confidence edges are never fetched.
func (s *Server) packRelations(ctx context.Context, runID int64, sym registry.SymbolHit, header string, floor model.Confidence) []gctx.PackSection {
	var out []gctx.PackSection
	for _, dir := range []struct {
		incoming bool
		label    string
	}{{true, "callers of "}, {false, "callees of "}} {
		hits, _, err := s.deps.Registry.EdgePage(ctx, runID, sym.ID, dir.incoming, packEdgeLimit, 0,
			registry.EdgeFilter{Kinds: []string{"CALLS"}, MinConfidence: floor})
		if err != nil {
			out = append(out, gctx.PackSection{Part: gctx.PackPartRelations, Label: dir.label + sym.Name,
				Header: "UNKNOWN: the relationships could not be read"})
			continue
		}
		tiers := map[string][]string{}
		for _, h := range hits {
			name, path := h.DstQualified, h.DstPath
			if dir.incoming {
				name, path = h.SrcQualified, h.SrcPath
			}
			tiers[h.Confidence] = append(tiers[h.Confidence], fmt.Sprintf("%s (%s)", name, path))
		}
		confs := make([]string, 0, len(tiers))
		for c := range tiers {
			confs = append(confs, c)
		}
		sort.Strings(confs)
		for _, c := range confs {
			rows := tiers[c]
			sort.Strings(rows)
			out = append(out, gctx.PackSection{Part: gctx.PackPartRelations,
				Label: fmt.Sprintf("%s%s [%s]", dir.label, sym.Name, c), Header: header,
				Body: strings.Join(rows, "\n"), Rank: model.Confidence(c).Rank()})
		}
	}
	return out
}

// packBody is the symbol's source, condensed when it is long.
func (s *Server) packBody(ctx context.Context, runID int64, sym registry.SymbolHit) string {
	text := s.symbolExcerpt(ctx, runID, sym)
	if text == "" {
		return ""
	}
	return slice.Condense(text, sym.StartLine, packLanguage(sym.FilePath), packBodyChars)
}
