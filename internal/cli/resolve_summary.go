package cli

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/lsp"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// resolveSummary is everything the terminal summary of a resolve reports. It
// is rendered only at a colour terminal; piped output keeps the plain report
// in resolve.go, and --json its own payload, so neither changes with this.
type resolveSummary struct {
	Project  string
	RunID    int64
	Duration time.Duration

	Refs     registry.ResolutionStats
	Pass     infer.Stats
	External int64

	EdgeTotal int64
	EdgeTiers map[model.Confidence]int64

	Access registry.AccessBindStats
	Config registry.ConfigBindStats
	Infra  pipeline.InfraBindSummary

	Mode    config.AccuracyMode
	SCIP    scipAutoOutcome
	LSP     lsp.BridgeOutcome
	GoTypes pipeline.GoTypesOutcome
	// Compilers is shown only when the compiler indexers ran in the
	// foreground; in the background they report through `graphlume enrich`.
	Compilers     pipeline.CompilerIndexOutcome
	ShowCompilers bool

	// Unread is the languages no compiler read, and why.
	Unread      []indexer.Unread
	Suggestions []indexer.Suggestion
	Quiet       bool
}

// Column layout of the summary. Every figure in a section ends at the same
// column, so a column of numbers reads as one right-aligned list whatever the
// label or the tree connector in front of it.
const (
	summaryValueEnd    = 36 // binding, provenance and topology figures
	summaryCompilerEnd = 35 // compiler ground-truth figures
	summaryDetailCol   = 29 // where free text starts in a recommended action
	summaryHintLabel   = 19 // width of "Label:" after the ↳ of a command hint
)

// ansiSequence matches one of GraphLume's own colour codes, as written
// before termGuard turns escMark into ESC.
var ansiSequence = regexp.MustCompile(regexp.QuoteMeta(escMark) + `\[[0-9;]*m`)

// visibleWidth is how many terminal columns s takes: its runes, less colour
// codes. Every glyph the summary draws (✔ ▲ ○ ● ├ └ │ ↳ ⚠ █ ░) is one column.
func visibleWidth(s string) int {
	return utf8.RuneCountInString(ansiSequence.ReplaceAllString(s, ""))
}

// alignFigure pads label so that value ends at column end.
func alignFigure(label, value string, end int) string {
	pad := end - visibleWidth(label) - visibleWidth(value)
	if pad < 1 {
		pad = 1
	}
	return label + strings.Repeat(" ", pad) + value
}

// alignText pads label to col columns, so the text after it starts there.
func alignText(label string, col int) string {
	pad := col - visibleWidth(label)
	if pad < 1 {
		pad = 1
	}
	return label + strings.Repeat(" ", pad)
}

func dimText(s string) string { return ansiDim + s + ansiReset }

// noun picks the singular or plural form for a count, so a small repository
// does not read "1 files".
func noun(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// treeConnector is the branch drawn in front of item i of n.
func treeConnector(i, n int) string {
	if i == n-1 {
		return "└── "
	}
	return "├── "
}

// figureLine prints a figure row with an optional dimmed note after it.
func figureLine(out io.Writer, label, value, note string, end int) {
	line := alignFigure(label, value, end)
	if note != "" {
		line += "  " + dimText(note)
	}
	fmt.Fprintln(out, line)
}

// summarySection prints a section title, with an optional dimmed note.
func summarySection(out io.Writer, title, note string) {
	fmt.Fprintf(out, "\n%s%s◆%s %s%s%s", ansiBold, ansiCyan, ansiReset, ansiBold, title, ansiReset)
	if note != "" {
		fmt.Fprintf(out, " %s", dimText("("+note+")"))
	}
	fmt.Fprintln(out)
}

// summaryHint prints a command the reader can run next on a line of its own,
// under prefix, so it is never buried at the end of a sentence.
func summaryHint(out io.Writer, ui *UI, prefix, label, cmd string) {
	fmt.Fprintf(out, "%s%s↳%s %s%s\n", prefix, ansiCyan, ansiReset,
		alignText(dimText(label+":"), summaryHintLabel), ui.CommandChip(cmd))
}

func (s resolveSummary) render(out io.Writer, ui *UI) {
	fmt.Fprintf(out, "\n%s%s✔%s %sResolved %s%s · revision %d  %s\n",
		ansiBold, ansiGreen, ansiReset, ansiBold, s.Project, ansiReset, s.RunID,
		dimText("(completed in "+roundForPeople(s.Duration).String()+")"))
	s.renderBinding(out)
	s.renderProvenance(out, ui)
	s.renderTopology(out, ui)
	s.renderGroundTruth(out, ui)
	s.renderActions(out, ui)
}

// Section 1: how many references were bound, with the binding rate as a bar.
func (s resolveSummary) renderBinding(out io.Writer) {
	rs := s.Refs
	summarySection(out, "Reference Binding", "")
	figureLine(out, "  Total references:", FormatInt(rs.Total), "", summaryValueEnd)

	rate := rs.BindingRate() * 100
	// Green for the resolved share and yellow for the ambiguous rest, the
	// colours of the ✔ and ▲ lines: the bar is a split of defined-symbol
	// references, not progress, so the progress ramp's cyan would misread.
	bar := renderShareBar(rs.Resolved, rs.Bindable(), 20, ansiGreen, ansiYellow)
	fmt.Fprintf(out, "%s  [%s] %.1f%% %s\n",
		alignFigure("  "+ansiGreen+"✔"+ansiReset+" "+ansiBold+"Resolved:"+ansiReset, FormatInt(rs.Resolved), summaryValueEnd),
		bar, rate, dimText("of defined symbols"))

	type branch struct{ label, value, note string }
	var kids []branch
	var boundNow int64
	for _, n := range s.Pass.ByConfidence {
		boundNow += n
	}
	if boundNow > 0 {
		kids = append(kids, branch{"Bound this pass:", FormatInt(boundNow), fmt.Sprintf("(%s high · %s medium · %s low)",
			FormatInt(s.Pass.ByConfidence[model.ConfidenceHigh]),
			FormatInt(s.Pass.ByConfidence[model.ConfidenceMedium]),
			FormatInt(s.Pass.ByConfidence[model.ConfidenceLow]))})
	}
	if s.Pass.Instantiations > 0 {
		kids = append(kids, branch{"Type instantiations:", FormatInt(s.Pass.Instantiations), "(constructors bound to target types)"})
	}
	for i, k := range kids {
		figureLine(out, "    "+treeConnector(i, len(kids))+k.label, k.value, k.note, summaryValueEnd)
	}

	if rs.Ambiguous > 0 {
		var parts []string
		if s.Pass.CapDropped > 0 {
			parts = append(parts, FormatInt(s.Pass.CapDropped)+" hit candidate cap")
		}
		if rescued := s.Pass.CapExceeded - s.Pass.CapDropped; s.Pass.CapDropped > 0 && rescued > 0 {
			parts = append(parts, FormatInt(rescued)+" narrowed by receiver")
		}
		note := ""
		if len(parts) > 0 {
			note = "(" + strings.Join(parts, "; ") + ")"
		}
		figureLine(out, "  "+ansiYellow+"▲"+ansiReset+" Ambiguous:", FormatInt(rs.Ambiguous), note, summaryValueEnd)
	}
	if note := truncationNote(s.Pass); note != "" {
		fmt.Fprintf(out, "    %s%s\n", treeConnector(0, 1), dimText(note))
	}
	if rs.Unresolved > 0 {
		note := ""
		if s.External > 0 {
			note = "(" + FormatInt(s.External) + " confirmed external stdlib/dependency calls)"
		}
		figureLine(out, "  "+ansiDim+"○"+ansiReset+" Unresolved:", FormatInt(rs.Unresolved), note, summaryValueEnd)
		// What unresolved means, as the plain summary says it: a reader (or an
		// agent at a terminal) must not take it for "no such call exists".
		fmt.Fprintf(out, "    %s%s\n", treeConnector(0, 1),
			dimText("no definition of that name is indexed: code outside this repository, or not extracted"))
	}
}

// Section 2: the graph's edges by confidence, proven apart from heuristic.
func (s resolveSummary) renderProvenance(out io.Writer, ui *UI) {
	summarySection(out, "Graph Relationships & Provenance", FormatInt(s.EdgeTotal)+" edges total")
	for _, t := range []struct {
		conf model.Confidence
		desc string
	}{
		{model.ConfidenceExact, s.exactSource()},
		{model.ConfidenceHigh, "unique identifier & receiver match"},
		{model.ConfidenceMedium, "heuristic disambiguation"},
		{model.ConfidenceLow, "broad identifier match"},
	} {
		n := s.EdgeTiers[t.conf]
		var ratio float64
		if s.EdgeTotal > 0 {
			ratio = float64(n) / float64(s.EdgeTotal) * 100
		}
		name := string(t.conf) + ":"
		if t.conf == model.ConfidenceExact {
			// The only tier a compiler proved: set apart from the heuristic ones.
			name = ansiBold + ansiBrightGreen + name + ansiReset
		}
		fmt.Fprintf(out, "%s   (%4.1f%%)  %s\n",
			alignFigure("  "+ui.ConfidenceDot(string(t.conf))+" "+name, FormatInt(n), summaryValueEnd),
			ratio, dimText(t.desc))
	}
}

// exactSource names the compilers that proved edges in this pass. Exact edges
// a previous pass proved stay in the graph, so with none named here the
// description makes no claim about which compiler it was.
func (s resolveSummary) exactSource() string {
	var src []string
	add := func(name string) {
		for _, have := range src {
			if have == name {
				return
			}
		}
		src = append(src, name)
	}
	if s.Mode != config.AccuracyFast && s.GoTypes.Ran && s.GoTypes.Err == nil {
		add("go/types")
	}
	if s.ShowCompilers {
		for _, st := range s.Compilers.Steps {
			if st.Skipped == "" && st.Err == nil {
				add("SCIP")
			}
		}
	}
	for _, st := range s.LSP.Steps {
		if st.Ran && st.Err == nil {
			add("LSP")
		}
	}
	if len(src) == 0 {
		return "compiler type-checked"
	}
	return "compiler type-checked (" + strings.Join(src, ", ") + ")"
}

// topologyGroup is one branch of section 3: a figure line, the lines under it,
// and the command that explains them.
type topologyGroup struct {
	label, value, rest string
	kids               []string
	hintLabel, hint    string
}

// Section 3: what the code reaches beyond itself — tables, configuration
// keys and deployment units.
func (s resolveSummary) renderTopology(out io.Writer, ui *UI) {
	var groups []topologyGroup
	if a := s.Access; a.Total > 0 {
		g := topologyGroup{label: "Data Access:", value: FormatInt(a.Total),
			rest: fmt.Sprintf("%s · %s bound to tables · %s %s",
				noun(a.Total, "statement", "statements"), FormatInt(a.Bound), FormatInt(a.Edges), noun(a.Edges, "edge", "edges"))}
		if a.Models > 0 {
			g.kids = append(g.kids, "ORM models:\x00"+FormatInt(a.Models)+"\x00"+
				fmt.Sprintf("cross-file %s (%s resolved to schema)", noun(a.Models, "model", "models"), FormatInt(a.ModelsBound)))
		}
		if a.Unbound > 0 {
			rest := noun(a.Unbound, "query targets an unmigrated table", "queries target unmigrated tables")
			if names := a.UnboundTables; len(names) > 0 {
				shown := names
				if len(shown) > 2 {
					shown = shown[:2]
				}
				more := ""
				if int64(len(shown)) < a.Unbound {
					more = ", ..."
				}
				rest += " (" + strings.Join(shown, ", ") + more + ")"
			}
			g.kids = append(g.kids, "Undeclared:\x00"+FormatInt(a.Unbound)+"\x00"+rest)
		}
		groups = append(groups, g)
	}
	if c := s.Config; c.Total > 0 {
		g := topologyGroup{label: "Config Usage:", value: FormatInt(c.Total),
			rest: fmt.Sprintf("%s · %s bound to keys · %s %s",
				noun(c.Total, "read", "reads"), FormatInt(c.Bound), FormatInt(c.Edges), noun(c.Edges, "edge", "edges"))}
		if c.Unbound > 0 {
			g.kids = append(g.kids, FormatInt(c.Unbound)+noun(c.Unbound,
				" read targets a key not found in declared config files",
				" reads target keys not found in declared config files"))
			g.hintLabel, g.hint = "Inspect keys", "graphlume config"
		}
		groups = append(groups, g)
	}
	if in := s.Infra; in.Units > 0 {
		g := topologyGroup{label: "Deployment & Infra:", value: FormatInt(in.Units),
			rest: fmt.Sprintf("%s · %s build %s · %s %s",
				noun(in.Units, "unit", "units"), FormatInt(in.WithContext), noun(in.WithContext, "context", "contexts"),
				FormatInt(in.Edges), noun(in.Edges, "edge", "edges"))}
		if unplaced := in.WithContext - in.Bound; unplaced > 0 {
			g.kids = append(g.kids, FormatInt(unplaced)+" units name a build context that matched no endpoint")
		}
		if in.Ambiguous > 0 {
			g.kids = append(g.kids, FormatInt(in.Ambiguous)+" endpoints matched multiple services")
			g.hintLabel, g.hint = "Disambiguate", "graphlume infra"
		}
		groups = append(groups, g)
	}
	if len(groups) == 0 {
		return
	}

	summarySection(out, "System Topology & Context", "")
	for i, g := range groups {
		last := i == len(groups)-1
		cont := "  │   "
		if last {
			cont = "      "
		}
		fmt.Fprintf(out, "%s %s\n", alignFigure("  "+treeConnector(i, len(groups))+g.label, g.value, summaryValueEnd), g.rest)
		for j, k := range g.kids {
			conn := cont + treeConnector(j, len(g.kids))
			// A child is either "label\x00figure\x00text", aligned with the
			// figures above it, or a sentence of its own.
			if parts := strings.SplitN(k, "\x00", 3); len(parts) == 3 {
				fmt.Fprintf(out, "%s %s\n", alignFigure(conn+parts[0], parts[1], summaryValueEnd), parts[2])
			} else {
				fmt.Fprintln(out, conn+k)
			}
		}
		if g.hint != "" {
			summaryHint(out, ui, cont+"    ", g.hintLabel, g.hint)
		}
		if !last {
			fmt.Fprintln(out, "  │")
		}
	}
}

// Section 4: what compilers proved — SCIP, language servers, go/types and,
// when they ran in the foreground, the compiler indexers.
func (s resolveSummary) renderGroundTruth(out io.Writer, ui *UI) {
	var b bytes.Buffer
	s.renderSCIP(&b, ui)
	s.renderLSP(&b)
	s.renderGo(&b)
	if s.ShowCompilers {
		renderCompilerIndexers(&b, s.Mode, s.Compilers)
	}
	renderWithoutCompilerPass(&b, s.Quiet, s.Unread)
	if b.Len() == 0 {
		return
	}
	summarySection(out, "Compiler Ground Truth", "")
	_, _ = out.Write(b.Bytes())
}

func (s resolveSummary) renderSCIP(out io.Writer, ui *UI) {
	o := s.SCIP
	if !o.found() {
		return
	}
	fmt.Fprintf(out, "  %s✘%s SCIP index:  %s found but NOT imported: %s\n", ansiRed, ansiReset, o.Path, o.Reason)
	fmt.Fprintf(out, "      it came with the repository, so nothing shows a compiler produced it from this source; no edge was changed\n")
	summaryHint(out, ui, "      ", "Import it on your say-so", "graphlume scip import "+shellQuote(o.Path))
}

func (s resolveSummary) renderLSP(out io.Writer) {
	for _, st := range s.LSP.Steps {
		if !st.Ran {
			continue
		}
		name := fmt.Sprintf("LSP %s (%s):", st.Server, st.Language)
		if st.Err != nil {
			fmt.Fprintf(out, "  %s✘%s %s  failed: %v\n", ansiRed, ansiReset, name, st.Err)
			continue
		}
		fmt.Fprintf(out, "  %s✔%s %s  %s queried · %s resolved\n", ansiGreen, ansiReset, name,
			FormatInt(int64(st.Queried)), FormatInt(int64(st.Resolved)))
		fmt.Fprintf(out, "%s edges upgraded to exact · %s new proven edges\n",
			alignFigure("    └── Upgrades:", FormatInt(int64(st.EdgesUpgraded)), summaryCompilerEnd), FormatInt(int64(st.EdgesInserted)))
	}
}

func (s resolveSummary) renderGo(out io.Writer) {
	const name = "Go (built-in go/types):"
	o := s.GoTypes
	if s.Mode == config.AccuracyFast {
		return
	}
	if !o.Ran {
		switch {
		case o.Err != nil:
			fmt.Fprintf(out, "  %s✘%s %s  not run: %v\n", ansiRed, ansiReset, name, o.Err)
		case o.Reason != "" && o.Reason != "no Go files indexed":
			fmt.Fprintf(out, "  %s %s\n", dimText("○ "+name), dimText("not run: "+o.Reason))
		}
		return
	}
	c := o.Check
	took := ""
	if c.Elapsed > 0 {
		took = " " + dimText("("+roundForPeople(c.Elapsed).String()+")")
	}
	fmt.Fprintf(out, "  %s✔%s %s  %s %s in %s %s · %s/%s%s\n", ansiGreen, ansiReset, name,
		FormatInt(int64(c.FilesChecked)), noun(int64(c.FilesChecked), "file", "files"),
		FormatInt(int64(c.Packages)), noun(int64(c.Packages), "package", "packages"), c.GOOS, c.GOARCH, took)

	var rows []string
	if c.Goroot == "" {
		rows = append(rows, ansiYellow+"⚠"+ansiReset+" No GOROOT: standard-library imports were stubbed; set GOROOT or put `go` on PATH")
	}
	if o.Err != nil {
		rows = append(rows, ansiRed+"✘"+ansiReset+fmt.Sprintf(" Not imported: %v", o.Err))
	} else {
		rows = append(rows,
			alignFigure("Proven edges:", FormatInt(int64(c.Calls)), summaryCompilerEnd-8)+
				fmt.Sprintf(" calls · %s constructs · %s interface implementations",
					FormatInt(int64(c.Constructs)), FormatInt(int64(c.Implementations))),
			alignFigure("Compiler upgrades:", FormatInt(int64(o.Import.Edges.Upgraded)), summaryCompilerEnd-8)+
				fmt.Sprintf(" edges upgraded to exact · %s new proven edges", FormatInt(int64(o.Import.Edges.Inserted))))
		if n := o.Import.Contradicted; n > 0 {
			rows = append(rows, alignFigure("Disproved:", FormatInt(int64(n)), summaryCompilerEnd-8)+
				" heuristic edges disproved and withdrawn by compiler")
		}
	}
	if partial := c.WithErrors + c.WithStubs; partial > 0 {
		rows = append(rows, alignFigure("Partial packages:", FormatInt(int64(c.WithErrors)), summaryCompilerEnd-8)+
			fmt.Sprintf(" with type errors · %s with stubbed imports", FormatInt(int64(c.WithStubs))))
	}
	for i, r := range rows {
		fmt.Fprintln(out, "    "+treeConnector(i, len(rows))+r)
	}
}

// Section 5: what to do next. The setup before it explained each missing
// indexer, so this names the languages once per install command.
func (s resolveSummary) renderActions(out io.Writer, ui *UI) {
	if s.Quiet || len(s.Suggestions) == 0 {
		return
	}
	summarySection(out, "Recommended Action", "")
	type group struct {
		langs []string
		files int64
	}
	var order []string
	groups := map[string]*group{}
	for _, sg := range s.Suggestions {
		g, ok := groups[sg.Command]
		if !ok {
			g = &group{}
			groups[sg.Command] = g
			order = append(order, sg.Command)
		}
		g.langs = append(g.langs, verdictLanguage(string(sg.Language)))
		g.files += sg.Files
	}
	for _, cmd := range order {
		g := groups[cmd]
		fmt.Fprintf(out, "  %s⚠%s %s%s: graded, not proven%s %s\n", ansiYellow, ansiReset,
			ansiBold, andList(g.langs), ansiReset,
			dimText(fmt.Sprintf("(%s files parsed only with heuristic edges)", FormatInt(g.files))))
		fmt.Fprintln(out, alignText("    └── Install command:", summaryDetailCol)+ui.CommandChip(cmd))
	}
}

// andList joins names as people write them: "A", "A and B", "A, B and C".
func andList(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// truncationNote says that some names have more definitions than resolution
// reads for one name, and what that cost: the references whose first answer
// was made from the cut list and taken back, and how many of those the files
// the source points at still bound. Empty when no name was cut.
func truncationNote(st infer.Stats) string {
	if st.TruncatedNames == 0 && st.CapTruncated == 0 {
		return ""
	}
	note := fmt.Sprintf("%s %s more than %s definitions, so only the first %s were read",
		FormatInt(st.TruncatedNames), noun(st.TruncatedNames, "name has", "names have"),
		FormatInt(registry.DefaultPerNameLimit), FormatInt(registry.DefaultPerNameLimit))
	if st.CapTruncated > 0 {
		note += fmt.Sprintf("; %s %s decided from a cut list and not kept",
			FormatInt(st.CapTruncated), noun(st.CapTruncated, "reference was", "references were"))
	}
	return note
}
