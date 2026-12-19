package cli

import (
	"bufio"
	stdctx "context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/analyze/metrics"
	"github.com/sutrakam/graphlume/internal/export"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// `graphlume export`: the index, in somebody else's format.
//
// Everything else GraphLume prints is an ANSWER — a blast radius, a caller list,
// a review routing. This command prints the GRAPH, and it does so because the
// useful thing to do with a code graph is frequently not something GraphLume
// can do: lay it out in Graphviz, open it in Gephi, join it against a coverage
// report in a notebook, diff two revisions of it in git. A tool that can only
// be queried through its own surfaces is a tool whose ceiling is whatever its
// authors thought of.
//
// The whole command is an adapter, in the docs/development.md §1 sense: it reads through
// internal/registry, builds the domain-shaped metrics.Graph, and hands it to
// internal/export. internal/export never learns that SQLite exists, which is
// what keeps it testable against a graph literal.

// exportOptions is one `graphlume export` invocation.
//
// The cobra command and the global config are carried as fields rather than as
// parameters so the flag-shaped inputs above stay separable from the plumbing
// below: a test can construct an exportOptions with nothing but a Format and
// assert on the refusal, which is exactly what the format-validation test does.
type exportOptions struct {
	Format             string
	Out                string
	MinConfidence      string
	IncludeSecretPaths bool

	g   *Global
	cmd *cobra.Command
}

func newExportCmd(g *Global) *cobra.Command {
	var opts exportOptions

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write the code graph in an interchange format",
		Long: `Writes the committed index's symbol graph in a format other tools read.

  graphlume export --format dot | dot -Tsvg -o graph.svg
  graphlume export --format graphml --out graph.graphml     # Gephi, yEd, Cytoscape
  graphlume export --format json --out graph.json           # notebooks, jq, diffing
  graphlume export --format csv --out edges.csv             # spreadsheets, pandas
  graphlume export --format svg --out graph.svg             # no graphviz required
  graphlume export --format scip --out index.scip           # SCIP readers, 'scip import'

Every format carries edge DIRECTION from the edge itself, and every format that
can hold a confidence level does. A format that cannot hold something says so
on stderr before it writes — stderr, not stdout, so a pipeline reading the
export is unaffected by the warning meant for the person who typed the command.

--min-confidence drops facts below a floor. The default is 'low', which keeps
everything the index holds; raising it to 'high' or 'exact' exports only what
GraphLume is confident about, at the cost of a sparser graph.

Writes to stdout unless --out is given. With --out the file is written beside
its destination and renamed into place, so an interrupted export never replaces
a good artifact with a truncated one.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.g = g
			opts.cmd = cmd
			return runExport(opts)
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.Format, "format", "", fmt.Sprintf("output format (%s)", formatList()))
	f.StringVarP(&opts.Out, "out", "o", "", "write to this file instead of stdout")
	f.StringVar(&opts.MinConfidence, "min-confidence", string(model.ConfidenceLow),
		"confidence floor for exported facts (exact|high|medium|low)")
	f.BoolVar(&opts.IncludeSecretPaths, "include-secret-paths", false,
		"also export definitions in secret-bearing files (.env, credentials, keys, secrets/); names only, never values")
	if err := cmd.MarkFlagRequired("format"); err != nil {
		// MarkFlagRequired only fails on a flag that was never registered, two
		// lines above. Panicking here would be a naked panic in production
		// logic; the command is still usable without the annotation.
		g.Log().Warn("export: could not mark --format required", "error", err)
	}
	return cmd
}

func formatList() string {
	fs := export.Formats()
	names := make([]string, 0, len(fs))
	for _, f := range fs {
		names = append(names, string(f))
	}
	return strings.Join(names, "|")
}

// runExport resolves the format, loads the graph, and emits it.
//
// The format is resolved FIRST, before the index is opened. A typo in --format
// should cost nothing and should be answered by naming the formats that exist —
// export.ForFormat's error already does that, so it is returned unchanged
// rather than reworded into a second, divergent list.
func runExport(opts exportOptions) error {
	ex, err := export.ForFormat(export.Format(strings.TrimSpace(opts.Format)))
	if err != nil {
		return err
	}
	isSCIP := ex.Format() == export.FormatSCIP

	floor := model.Confidence(strings.TrimSpace(opts.MinConfidence))
	if opts.MinConfidence == "" {
		floor = model.ConfidenceLow
	}
	if !floor.Valid() {
		return fmt.Errorf("--min-confidence %q is not one of exact, high, medium, low", opts.MinConfidence)
	}

	// --out IS NOT VALIDATED WITH internal/security, AND THAT IS DELIBERATE.
	// ContainedPath and ValidatePath refuse absolute paths and confine writes
	// to the repository root, which is the right rule for a path an AGENT
	// supplied. Here the path was typed by the operator into their own shell,
	// where `graphlume export --out /tmp/graph.dot` is the ordinary case and
	// `> /tmp/graph.dot` would have worked anyway: containment would block a
	// legitimate use and protect nobody. RE-APPLY security.ValidatePath (or
	// ContainedPath, preferred in new code) the moment this reaches MCP, a
	// server handler, or any other caller where the path is not the operator's
	// own keystrokes.
	//
	// Nil-guarded because runExport is reachable from a test with a bare
	// exportOptions, and a panic on a nil *cobra.Command would be a crash in
	// production code caused by nothing but call order.
	ctx := stdctx.Background()
	out, errOut := io.Writer(os.Stdout), io.Writer(os.Stderr)
	if opts.cmd != nil {
		if c := opts.cmd.Context(); c != nil {
			ctx = c
		}
		out, errOut = opts.cmd.OutOrStdout(), opts.cmd.ErrOrStderr()
	}

	s, err := openQuery(ctx, opts.g)
	if err != nil {
		return err
	}
	defer s.close()

	if isSCIP {
		return runExportSCIP(ctx, opts, s, floor, out, errOut)
	}

	stopLoad := busyOn(errOut, "Loading the graph")
	g, st, err := loadExportGraph(ctx, s, floor, opts.IncludeSecretPaths)
	stopLoad()
	if err != nil {
		return err
	}

	// Before the document, not after: a reader who pipes stdout onward should
	// see the caveats whether or not the write succeeds.
	reportExportProvenance(errOut, exportProvenanceOf(ctx, s))
	reportExportDeltas(errOut, st, floor)

	return emitExport(ctx, ex, g, out, errOut, opts.Out)
}

// runExportSCIP writes the committed run as a SCIP index. It does not go
// through metrics.Graph: an occurrence is a position, and the graph has none.
// The confidence floor is applied here to symbols and then to edges, the same
// rule buildExportGraph states: an edge below the floor is not exported, and a
// symbol below it is kept only when an edge at the floor names it.
func runExportSCIP(ctx stdctx.Context, opts exportOptions, s *session, floor model.Confidence, out, errOut io.Writer) error {
	stopLoad := busyOn(errOut, "Loading the index")
	paths, symbols, edges, _, err := loadExportRows(ctx, s, opts.IncludeSecretPaths)
	stopLoad()
	if err != nil {
		return err
	}
	kept := symbols[:0:0]
	endpoints := floorEndpoints(edges, floor)
	for _, sym := range symbols {
		if sym.Confidence.AtLeast(floor) || endpoints[sym.ID] {
			kept = append(kept, sym)
		}
	}
	keptEdges := edges[:0:0]
	for _, e := range edges {
		if e.Confidence.AtLeast(floor) {
			keptEdges = append(keptEdges, e)
		}
	}
	reportExportProvenance(errOut, exportProvenanceOf(ctx, s))
	in := export.SCIPInput{ToolVersion: Version, Paths: paths, Symbols: kept, Edges: keptEdges}
	var st export.SCIPStats
	write := func(w io.Writer) error {
		var werr error
		st, werr = export.WriteSCIP(ctx, w, in)
		return werr
	}
	if ex, err := export.ForFormat(export.FormatSCIP); err == nil {
		noteLine(errOut, "note: ", fmt.Sprintf("%s export is lossy — %s", ex.Format(), ex.Lossy()))
	}
	if strings.TrimSpace(opts.Out) == "" {
		if err := write(out); err != nil {
			return fmt.Errorf("export scip: %w", err)
		}
		return nil
	}
	if err := writeAtomicStream(opts.Out, write); err != nil {
		return fmt.Errorf("export scip to %s: %w", opts.Out, err)
	}
	fmt.Fprintf(errOut, "wrote %d documents, %d definitions, %d references and %d relationships to %s (%d edges had an end outside the export)\n",
		st.Documents, st.Definitions, st.References, st.Relationships, opts.Out, st.Dropped)
	return nil
}

// exportStats is the accounting for one export: everything read, and every
// reason something read did not reach the output.
//
// It exists because printing "wrote 8494 nodes and 8431
// edges" over an index holding 8916 symbols and 8469 edges and saying nothing
// about the difference. A number with no denominator is not a report, and an
// artifact sold as joinable against a diff report has to be able to say what
// is not in it.
type exportStats struct {
	symbolsRead       int
	symbolsBelowFloor int
	symbolsUnkeyable  int // no FQN and no name: nothing to call the node
	symbolsSecretPath int
	symbolsAsEndpoint int // below the floor, kept because an edge at the floor names it
	nodesKept         int // metrics.Graph.Order()
	disambiguated     int // keys that collided and were made distinct

	edgesRead       int
	edgesBelowFloor int
	edgesDangling   int // an endpoint was dropped above, so the edge has none
	edgesSelfLoop   int // from == to: metrics.NewGraph will not keep it
	edgesSecretPath int
	edgesKept       int // len(metrics.Graph.Edges())
}

// edgesDropped is the sum of the named reasons, so a test can assert that
// read minus kept is fully explained rather than approximately explained.
func (st exportStats) edgesDropped() int {
	return st.edgesBelowFloor + st.edgesDangling + st.edgesSelfLoop + st.edgesSecretPath
}

// secretCut counts what withoutSecretPaths removed, so the export can say so.
type secretCut struct{ symbols, edges int }

// withoutSecretPaths removes every symbol defined in a secret-bearing file
// (security.IsSecretBearingPath) and every edge touching one. This is the
// bulk-surface half of the secret-path policy: an export enumerates
// definitions nobody asked about, and a credential file's definitions are
// its content. Config keys stay, unless the file defining them is
// secret-bearing.
func withoutSecretPaths(paths map[int64]string, symbols []model.Symbol, edges []model.Edge) ([]model.Symbol, []model.Edge, secretCut) {
	var cut secretCut
	dropped := make(map[int64]bool)
	kept := make([]model.Symbol, 0, len(symbols))
	for _, s := range symbols {
		if security.IsSecretBearingPath(paths[s.FileID]) {
			dropped[s.ID] = true
			cut.symbols++
			continue
		}
		kept = append(kept, s)
	}
	keptEdges := make([]model.Edge, 0, len(edges))
	for _, e := range edges {
		if dropped[e.SrcID] || dropped[e.DstID] {
			cut.edges++
			continue
		}
		keptEdges = append(keptEdges, e)
	}
	return kept, keptEdges, cut
}

// apply folds the cut into the stats as read-and-dropped, so every count
// still adds up.
func (c secretCut) apply(st exportStats) exportStats {
	st.symbolsRead += c.symbols
	st.symbolsSecretPath = c.symbols
	st.edgesRead += c.edges
	st.edgesSecretPath = c.edges
	return st
}

// loadExportRows returns the committed run's raw rows (file paths, symbols,
// edges) plus the count of what the secret-path cut removed.
func loadExportRows(ctx stdctx.Context, s *session, includeSecret bool) (map[int64]string, []model.Symbol, []model.Edge, secretCut, error) {
	files, err := s.reg.Files(ctx, s.runID)
	if err != nil {
		return nil, nil, nil, secretCut{}, fmt.Errorf("export: read files of run %d: %w", s.runID, err)
	}
	paths := make(map[int64]string, len(files))
	for _, f := range files {
		paths[f.ID] = f.Path
	}

	symbols, err := s.reg.Symbols(ctx, s.runID)
	if err != nil {
		return nil, nil, nil, secretCut{}, fmt.Errorf("export: read symbols of run %d: %w", s.runID, err)
	}
	edges, err := s.reg.Edges(ctx, s.runID)
	if err != nil {
		return nil, nil, nil, secretCut{}, fmt.Errorf("export: read edges of run %d: %w", s.runID, err)
	}
	// The top-level callers are kept out of Symbols and Edges for the consumers
	// that list definitions; the graph needs them, or a call made outside every
	// function is missing from it although `callers` lists it.
	top, err := s.reg.TopLevelCalls(ctx, s.runID)
	if err != nil {
		return nil, nil, nil, secretCut{}, fmt.Errorf("export: read top-level calls of run %d: %w", s.runID, err)
	}
	symbols = append(symbols, top.Callers...)
	edges = append(edges, top.Edges...)
	cut := secretCut{}
	if !includeSecret {
		symbols, edges, cut = withoutSecretPaths(paths, symbols, edges)
	}
	return paths, symbols, edges, cut, nil
}

// loadExportGraph reads the committed run into the shape internal/export takes.
func loadExportGraph(ctx stdctx.Context, s *session, floor model.Confidence, includeSecret bool) (metrics.Graph, exportStats, error) {
	paths, symbols, edges, cut, err := loadExportRows(ctx, s, includeSecret)
	if err != nil {
		return metrics.Graph{}, exportStats{}, err
	}
	g, st, err := buildExportGraph(ctx, paths, symbols, edges, floor)
	return g, cut.apply(st), err
}

// buildExportGraph turns rows into the domain graph, and counts what it loses.
//
// Split from the I/O above so the keying rule — the part most prone to error — can
// be tested against a four-symbol fixture instead of a SQLite file.
//
// NODE KEY. The key is the symbol's FQN, falling back to
// model.DefaultFQN(path, name) — "path/to/file.go:Name" — for a symbol whose
// extractor left the FQN empty. That is not a choice made here; it is the
// identity every other surface in GraphLume already uses. internal/analyze
// builds enclosure spans against it, internal/diffgraph keys symbols by it,
// and internal/export/csv.go's own doc comment states that its From/To derive
// from it. An exported id therefore means the same entity as an id in a diff
// report or a blast radius, which is the only property that makes an export
// worth joining against anything.
//
// AN FQN IS NOT AN IDENTITY, THOUGH, and this is where the rule earns its
// exception. Over this repository's own index 8,916 symbols produce 8,494
// distinct FQNs: 422 symbols share a name with another symbol, and
// metrics.NewGraph keeps the first and silently discards the rest. The loss is
// not even the worst of it — collapsing three String() methods onto one node
// RE-PARENTS all their edges, so the artifact does not merely omit a
// relationship, it asserts one that does not exist. GraphLume's own schema
// already knows FQN is insufficient: symbols is UNIQUE(index_run_id, fqn,
// file_id, start_line).
//
// So a key is disambiguated ONLY when it collides, and the discriminator
// applied is chosen in the order PATH, then LINE, then ORDINAL:
//
//   - PATH first, as "<key>@<path>", because the commonest collision in this
//     repository's own index is the same FQN in unrelated files — "config:name"
//     at line 1 of five different .github/workflows/*.yml files, "table:edges"
//     at line 1 of three migration files. A "#L1" suffix on those names no
//     file at all; "@path" does, and it is the one property a reader actually
//     wants from a collided id. Path is tried before line for exactly this
//     reason: most collisions this index produces are cross-file, and line
//     alone cannot say which file.
//   - LINE next, as "#L<line>", only for the symbols that STILL collide after
//     "@path" — i.e. two or more symbols sharing both an FQN and a file, such
//     as the three String() methods on different types in one file. Path
//     cannot discriminate those; line can, because GraphLume's schema is
//     UNIQUE(index_run_id, fqn, file_id, start_line).
//   - ORDINAL last, as "#<n>", only for the residual tie the index does hold a
//     handful of: identical FQN, file, AND line (duplicate parses of the same
//     config key or SQL DDL). Assigned in Registry.Symbols' own row order
//     (path, start_line, fqn — confirmed total for this index), so it is
//     deterministic without depending on any other symbol's key.
//
// "@path" is appended whenever a collision is being disambiguated at all, even
// when the FQN already happens to embed the path (as file-scoped fallback FQNs
// do) — the alternative is parsing the FQN to detect whether it already names
// the file, which is a heuristic this function does not need when uniformly
// appending the path is simpler and never wrong.
//
// Both properties that matter about the scheme hold by construction, not by
// the order symbols happen to load in: each symbol's key depends only on ITS
// OWN base key and ITS OWN path (plus line/ordinal, when its own file-group
// still ties) — never on how many distinct paths the run happens to contain.
// So adding an unrelated file never renames a node that lives elsewhere, which
// is the stability an ordinal-only scheme breaks: ordinals are assigned
// in path order, so a new workflow file sorting ahead of the existing ones
// renumbers every one of them.
//
// Collision-free keys are byte-identical to what they were, so the
// diffability that made FQN the right key in the first place survives; a
// colliding key changes only when the symbol's own file or line changes,
// which is a change a diff should show anyway.
//
// The floor is applied to symbols AND edges. A symbol below the floor is
// dropped, with its edges, unless an edge that clears the floor names it: an
// edge the compiler proved is proof that both of its ends exist, whatever
// confidence the extractor gave the definition. Without that exception
// `--min-confidence exact` exported nothing at all, because the parsers record
// every definition as high and only edges are ever exact. Every drop is
// counted into exportStats and reported by reportExportDeltas, so nothing
// leaves this function unaccounted for.
func buildExportGraph(
	ctx stdctx.Context,
	paths map[int64]string,
	symbols []model.Symbol,
	edges []model.Edge,
	floor model.Confidence,
) (metrics.Graph, exportStats, error) {
	st := exportStats{symbolsRead: len(symbols), edgesRead: len(edges)}
	endpoints := floorEndpoints(edges, floor)

	// First pass counts base keys, because whether a key needs disambiguating
	// is a property of the whole run, not of the symbol in hand.
	base := make(map[int64]string, len(symbols))
	shared := make(map[string]int, len(symbols))
	keyed := make([]model.Symbol, 0, len(symbols))
	for _, sym := range symbols {
		if !sym.Confidence.AtLeast(floor) {
			if !endpoints[sym.ID] {
				st.symbolsBelowFloor++
				continue
			}
			st.symbolsAsEndpoint++
		}
		k := exportKey(sym, paths[sym.FileID])
		if k == "" {
			st.symbolsUnkeyable++
			continue
		}
		base[sym.ID] = k
		shared[k]++
		keyed = append(keyed, sym)
	}

	// A disambiguated key must not land on a base key some other symbol will
	// claim later, so the unshared ones are reserved before any is minted.
	taken := make(map[string]bool, len(keyed))
	for k, n := range shared {
		if n == 1 {
			taken[k] = true
		}
	}

	// Second pass, within each colliding base key, counts how many symbols
	// share both that key AND a file. That count decides whether "@path" alone
	// resolves a symbol's collision or whether line is also needed — and it is
	// computed per (base key, path), so it depends on nothing about the run
	// except the symbols that actually share this base key and this file.
	pathTies := make(map[string]map[string]int, len(shared))
	for _, sym := range keyed {
		k := base[sym.ID]
		if shared[k] <= 1 {
			continue
		}
		byPath := pathTies[k]
		if byPath == nil {
			byPath = make(map[string]int)
			pathTies[k] = byPath
		}
		byPath[paths[sym.FileID]]++
	}

	nodes := make([]metrics.Node, 0, len(keyed))
	keyByID := make(map[int64]string, len(keyed))
	for _, sym := range keyed {
		k := base[sym.ID]
		if shared[k] > 1 {
			p := paths[sym.FileID]
			var want string
			if pathTies[k][p] == 1 {
				want = fmt.Sprintf("%s@%s", k, p)
			} else {
				want = fmt.Sprintf("%s@%s#L%d", k, p, sym.Range.Start.Line)
			}
			k = uniqueKey(taken, want)
			st.disambiguated++
		}
		taken[k] = true
		keyByID[sym.ID] = k
		nodes = append(nodes, metrics.Node{Key: k, Kind: sym.Kind})
	}

	me := make([]metrics.Edge, 0, len(edges))
	for _, e := range edges {
		if !e.Confidence.AtLeast(floor) {
			st.edgesBelowFloor++
			continue
		}
		from, okFrom := keyByID[e.SrcID]
		to, okTo := keyByID[e.DstID]
		if !okFrom || !okTo {
			st.edgesDangling++
			continue
		}
		if from == to {
			// metrics.NewGraph drops these and this package may not change
			// that, so they are counted here where the reason is still known:
			// direct recursion, which is a real fact the artifact will lack.
			st.edgesSelfLoop++
			continue
		}
		me = append(me, metrics.Edge{
			From: from, To: to,
			Kind: e.Kind, Confidence: e.Confidence, Weight: 1,
		})
	}

	if err := ctx.Err(); err != nil {
		return metrics.Graph{}, st, fmt.Errorf("export: %w", err)
	}
	g := metrics.NewGraph(nodes, me)
	st.nodesKept = g.Order()
	st.edgesKept = len(g.Edges())
	return g, st, nil
}

// floorEndpoints is the set of symbol ids that an edge at or above floor
// names, at either end. buildExportGraph and runExportSCIP keep those symbols
// whatever their own confidence.
func floorEndpoints(edges []model.Edge, floor model.Confidence) map[int64]bool {
	ids := make(map[int64]bool)
	for _, e := range edges {
		if e.Confidence.AtLeast(floor) {
			ids[e.SrcID] = true
			ids[e.DstID] = true
		}
	}
	return ids
}

// exportKey is the one place the base node-key rule is spelled, so the two
// branches cannot drift apart the way a duplicated fallback would. The
// collision suffix is NOT applied here: whether a key collides is a property
// of the whole run, which only buildExportGraph can see.
func exportKey(s model.Symbol, path string) string {
	if s.FQN != "" {
		return s.FQN
	}
	if s.Name == "" {
		return ""
	}
	return model.DefaultFQN(path, s.Name)
}

// uniqueKey returns want, or want with the lowest "#n" that nobody holds.
//
// The suffix is a last resort for rows the index cannot tell apart at all —
// the same name at the same line of the same file, which happens for config
// keys and SQL DDL parsed by more than one extractor. Dropping them would be
// the defect this whole function exists to remove, so they get a number.
func uniqueKey(taken map[string]bool, want string) string {
	if !taken[want] {
		return want
	}
	for n := 2; ; n++ {
		c := fmt.Sprintf("%s#%d", want, n)
		if !taken[c] {
			return c
		}
	}
}

// reportExportDeltas states, on stderr, everything that did not reach the
// output — and explains an empty output, which is the most ambiguous result of
// all.
//
// This is the rule internal/cli/query.go states in its header and
// internal/mcp/capabilities.go repeats: an empty relationship result means
// either "nothing is there" or "GraphLume could not see it", and those have
// opposite consequences. A bare `digraph graphlume {}` with exit 0 lets the
// reader pick the wrong one.
//
// errOut, never stdout: `graphlume export --format json > graph.json` is the
// ordinary invocation and a caveat written there is a parse error, not a caveat.
func reportExportDeltas(errOut io.Writer, st exportStats, floor model.Confidence) {
	if lost := st.symbolsRead - st.nodesKept; lost > 0 {
		fmt.Fprintf(errOut, "%s%d of %d symbol(s) are not in this export", notePrefix(errOut, "note: "), lost, st.symbolsRead)
		reasons := make([]string, 0, 3)
		if st.symbolsBelowFloor > 0 {
			reasons = append(reasons, fmt.Sprintf("%d below --min-confidence %s", st.symbolsBelowFloor, floor))
		}
		if st.symbolsUnkeyable > 0 {
			reasons = append(reasons, fmt.Sprintf("%d have neither an FQN nor a name", st.symbolsUnkeyable))
		}
		if st.symbolsSecretPath > 0 {
			reasons = append(reasons, fmt.Sprintf("%d in secret-bearing files (pass --include-secret-paths to export their names; values are never exported)", st.symbolsSecretPath))
		}
		if unexplained := lost - st.symbolsBelowFloor - st.symbolsUnkeyable - st.symbolsSecretPath; unexplained > 0 {
			// Should be unreachable now that keys are disambiguated. Printed
			// rather than assumed away: an unexplained loss the reader can see
			// is a bug report, an invisible one is the defect being fixed here.
			reasons = append(reasons, fmt.Sprintf("%d for no reason this command can name — please report", unexplained))
		}
		fmt.Fprintf(errOut, " (%s)\n", strings.Join(reasons, ", "))
	}
	if st.symbolsAsEndpoint > 0 {
		fmt.Fprintf(errOut,
			notePrefix(errOut, "note: ")+"%d symbol(s) below --min-confidence %s are in this export because an edge "+
				"at that floor names them\n",
			st.symbolsAsEndpoint, floor)
	}
	if st.disambiguated > 0 {
		fmt.Fprintf(errOut,
			notePrefix(errOut, "note: ")+"%d symbol(s) share a fully-qualified name with another; their node ids carry "+
				"a '@<path>' (and, if that still ties, '#L<line>') suffix so no symbol is dropped "+
				"and no edge is re-parented\n",
			st.disambiguated)
	}
	if lost := st.edgesRead - st.edgesKept; lost > 0 {
		reasons := make([]string, 0, 3)
		if st.edgesBelowFloor > 0 {
			reasons = append(reasons, fmt.Sprintf("%d below --min-confidence %s", st.edgesBelowFloor, floor))
		}
		if st.edgesDangling > 0 {
			reasons = append(reasons, fmt.Sprintf("%d have an endpoint that is not in this export", st.edgesDangling))
		}
		if st.edgesSelfLoop > 0 {
			reasons = append(reasons, fmt.Sprintf("%d are self-loops (direct recursion), which the graph model does not hold", st.edgesSelfLoop))
		}
		if st.edgesSecretPath > 0 {
			reasons = append(reasons, fmt.Sprintf("%d touch a secret-bearing file", st.edgesSecretPath))
		}
		if unexplained := lost - st.edgesDropped(); unexplained > 0 {
			reasons = append(reasons, fmt.Sprintf("%d for no reason this command can name — please report", unexplained))
		}
		fmt.Fprintf(errOut, "%s%d of %d edge(s) are not in this export (%s)\n", notePrefix(errOut, "note: "),
			lost, st.edgesRead, strings.Join(reasons, ", "))
	}
	if st.nodesKept == 0 {
		noteLine(errOut, "note: ", "the exported graph is empty — "+emptyExportReason(st, floor))
	}
}

// emptyExportReason names the cause of an empty export, in the terms the
// reader can act on.
//
// A symbol below the floor survives when an edge at the floor names it, so an
// empty export under a floor means that no edge in the index clears it either.
// For 'exact' that is a statement about the index (no compiler proved
// anything: Go type checking did not run and no SCIP index was ingested), and
// the remedy is a lower floor or a resolve that can type-check.
func emptyExportReason(st exportStats, floor model.Confidence) string {
	switch {
	case st.symbolsRead == 0:
		return "the committed index holds no symbols at all; run 'graphlume index' first"
	case floor == model.ConfidenceExact && st.symbolsBelowFloor > 0:
		return fmt.Sprintf(
			"all %d symbol(s) were dropped by --min-confidence exact, and no edge in this index is exact "+
				"either. 'exact' means a compiler proved it (Go type checking during resolve, or an "+
				"ingested SCIP index), and this index holds no compiler-proven edge. Re-run with "+
				"--min-confidence high (or low) to export what it does hold",
			st.symbolsRead)
	case st.symbolsBelowFloor > 0:
		return fmt.Sprintf("all %d symbol(s) were dropped by --min-confidence %s and no edge clears it; lower the floor",
			st.symbolsRead, floor)
	default:
		return "no symbol in the committed index could be given a node id"
	}
}

// emitExport writes the graph, announcing what the format cannot carry first.
//
// The success line reports Exporter.Counts, not the graph's own totals. For an
// edge-list format those differ, and printing the graph's numbers put "wrote
// 9059 nodes" three lines below a note saying nodes with no edges are omitted
// — two claims about one file, on one stream, one of them false.
//
// The lossy note goes to errOut, never to out. `graphlume export --format csv >
// edges.csv` is the ordinary invocation, and a caveat written into that stream
// is not a caveat — it is a corrupt header row that the reader will discover
// as a parse error a week later.
//
// An --out write streams into a temp file beside the destination through a
// bounded buffer (exportBufferSize), then syncs and renames it into place. The
// artifact is never held whole in memory, and the destination is never written
// directly: an exporter that fails a third of the way through leaves
// yesterday's good artifact where it was, not a syntactically valid, silently
// truncated one.
func emitExport(ctx stdctx.Context, ex export.Exporter, g metrics.Graph, out, errOut io.Writer, path string) error {
	if note := ex.Lossy(); note != "" {
		noteLine(errOut, "note: ", fmt.Sprintf("%s export is lossy — %s", ex.Format(), note))
	}

	if strings.TrimSpace(path) == "" {
		if err := ex.Write(ctx, out, g); err != nil {
			return fmt.Errorf("export %s: %w", ex.Format(), err)
		}
		return nil
	}

	var produceErr error
	err := writeAtomicStream(path, func(w io.Writer) error {
		produceErr = ex.Write(ctx, w, g)
		return produceErr
	})
	if produceErr != nil {
		return fmt.Errorf("export %s: %w", ex.Format(), produceErr)
	}
	if err != nil {
		return fmt.Errorf("export %s to %s: %w", ex.Format(), path, err)
	}
	nodes, edges := ex.Counts(g)
	fmt.Fprintf(errOut, "wrote %d nodes and %d edges to %s\n", nodes, edges, path)
	return nil
}

// writeAtomic replaces path with data, or leaves path exactly as it was.
//
// The temp file is created in the DESTINATION DIRECTORY rather than in
// os.TempDir, because os.Rename is only atomic within a filesystem: a temp file
// on a different mount turns the rename into a copy, and a copy is the
// non-atomic write this function exists to avoid.
//
// Sync before rename is the other half. Rename orders the directory entry, not
// the file's data blocks; without the fsync a crash between the two can leave
// the new name pointing at a zero-length file, which is a worse outcome than
// either the old content or no file at all.
func writeAtomic(path string, data []byte) error {
	return writeAtomicStream(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// exportBufferSize bounds what an --out export holds in memory before it
// reaches the temp file.
const exportBufferSize = 64 << 10

// writeAtomicStream is writeAtomic for content produced incrementally: produce
// writes into a buffered writer over the temp file, so memory stays at
// exportBufferSize whatever the artifact's size. If produce fails, the temp
// file is removed and path is left exactly as it was.
func writeAtomicStream(path string, produce func(io.Writer) error) (err error) {
	dir := filepath.Dir(path)
	f, err := createUmaskTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmp := f.Name()

	// Any failure past this point must take the temp file with it: a leaked
	// dotfile beside the artifact is litter the user has no way to attribute.
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()

	bw := bufio.NewWriterSize(f, exportBufferSize)
	if err = produce(bw); err != nil {
		return err
	}
	if err = bw.Flush(); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err = safefile.Sync(f); err != nil {
		return fmt.Errorf("sync %s: %w", tmp, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	if err = os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmp, path, err)
	}
	// The rename itself survives a power loss only once the directory is
	// synced.
	if err = safefile.SyncDir(dir); err != nil {
		return fmt.Errorf("sync %s: %w", dir, err)
	}
	return nil
}

// createUmaskTemp creates a new, uniquely named file in dir with mode 0666
// less the user's umask: the mode a shell redirection gives a new file, so an
// export is as private as the user's other files, never forced to 0644.
func createUmaskTemp(dir, prefix string) (*os.File, error) {
	for range 100 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, prefix+hex.EncodeToString(b[:]))
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666) //nolint:gosec // G302,G304: a document for another tool under the user's umask, at a name built here
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, fmt.Errorf("no free temporary name in %s", dir)
}

// exportProvenance is what an export artifact describes: which index run, and
// which commit that run was built at.
type exportProvenance struct {
	runID    int64
	revision string

	// stale is session.stale: the sentence saying this index was written by a
	// different build than the one reading it, or "" when there is nothing to
	// say. See staleAgainst.
	stale string
}

// exportProvenanceOf reads the run row for the provenance line.
//
// A failure to read it is not a failure to export. The artifact is the
// product; the revision is a caveat on it, and refusing to write a graph
// because the run table would not say which commit it came from would be a
// worse trade than writing it with the commit left unstated.
func exportProvenanceOf(ctx stdctx.Context, s *session) exportProvenance {
	p := exportProvenance{runID: s.runID, stale: s.stale}
	if run, err := s.reg.Run(ctx, s.runID); err == nil && run != nil {
		p.revision = run.GitRevision
	}
	return p
}

// reportExportProvenance states what the artifact describes, on stderr.
//
// stderr, not stdout, for the reason emitExport gives about the lossy note:
// `graphlume export --format csv > edges.csv` is the ordinary invocation and a
// provenance header written into that stream is a corrupt first row.
//
// This was the only new surface with no provenance at all. Every MCP response
// carries index_revision and a Provenance caveat; `graphlume impact` refuses to
// answer quietly when the index was built outside the range it was asked
// about. An export outlives its session — it gets committed, attached to a
// ticket, joined against something in a notebook — so it is the artifact that
// can least afford to be silent about which index produced it. The wording
// deliberately reuses those surfaces' vocabulary rather than inventing a third.
func reportExportProvenance(errOut io.Writer, p exportProvenance) {
	at := "no commit recorded"
	if p.revision != "" {
		at = "built at commit " + shortRevision(p.revision)
	}
	fmt.Fprintf(errOut, "index_revision: %d  %s\n", p.runID, at)
	if p.stale != "" {
		noteLine(errOut, "note: ", p.stale)
	}
}

// shortRevision abbreviates a SHA to the seven characters git itself shows.
// Anything shorter than that is passed through: a caller-supplied revision
// name is not always a SHA, and truncating "HEAD~1" would be a fabrication.
func shortRevision(rev string) string {
	if len(rev) <= 7 {
		return rev
	}
	return rev[:7]
}
