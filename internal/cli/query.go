package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/redirect"
	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/internal/graph"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

// Query commands: the read side of GraphLume from a terminal.
//
// These answer the same questions as the MCP tools, against the same registry,
// with the same honesty rules. That duplication is deliberate and worth its
// cost. MCP is a machine protocol spoken over a pipe by an agent; a person
// debugging why an agent got a wrong answer needs to ask the index directly,
// and telling them to write a JSON-RPC client is not an answer. It is also how
// the index gets used in a shell script, a CI check, or a git hook, none of
// which want to run a server.
//
// The rule these share with the MCP layer, and the one most easily lost when a
// query surface is written twice: AN EMPTY RELATIONSHIP RESULT IS AMBIGUOUS. It
// means either that nothing references the symbol, or that GraphLume could not
// resolve the references that do. Those have opposite consequences — the first
// says a method is safe to delete, the second says nothing at all — so every
// empty result here carries the measured resolution coverage. See emptyCaveat.

// session is an open, read-only view of the committed index.
//
// Read-only at the store level rather than by convention: a query command that
// can write is one bad code path away from mutating an index while `graphlume
// watch` holds it, and SQLite's answer to that is a locked database, not an
// error anyone can act on.
type session struct {
	db    *store.DB
	reg   *registry.Registry
	runID int64

	// stale explains, if it needs explaining, that this index was written by a
	// different build than the one reading it. Empty when there is nothing to
	// say. See staleAgainst.
	stale string
}

func (s *session) close() {
	if s.db != nil {
		_ = s.db.Close()
	}
}

// openQuery opens the committed index for reading.
//
// The two failure modes are separated on purpose. "No index" and "an index with
// nothing committed in it" look identical to a user staring at an empty result,
// and each has a different fix; conflating them costs someone an afternoon.
func openQuery(ctx stdctx.Context, g *Global) (*session, error) {
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil, errNoIndex(dbPath)
	}

	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil, err
	}

	var runID int64
	err = db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID)
	if err != nil {
		_ = db.Close()
		if strings.Contains(err.Error(), "no rows") {
			return nil, errors.New("no committed index — run 'graphlume index' first")
		}
		return nil, err
	}

	s := &session{db: db, reg: registry.New(db), runID: runID}

	// Warned once, here, rather than in each command: this is the only place
	// every read path passes through, and a caveat that depends on remembering
	// to print it is one that will be missing from the command where it mattered.
	// It goes to the logger, so it lands on stderr and never contaminates the
	// --json stdout a script is parsing.
	if s.stale = staleAgainst(ctx, s.reg, runID, Version); s.stale != "" {
		g.Log().Warn(s.stale)
	}
	return s, nil
}

// staleAgainst reports, in one sentence, that this index was written by a
// different build than the one now reading it — or "" when it was not.
//
// An index is data PLUS the resolution rules that produced it, and this project
// has already changed those rules twice: one guard broke every chained Go call
// and another converted 362 ambiguous references into confident wrong answers.
// An index written either side of such a change holds different edges for
// identical source, every query against it succeeds, and the results look
// exactly as trustworthy as current ones. There is no symptom to notice, which
// is why the index has to say so itself.
//
// A run with no stamp predates the column. That is UNKNOWN provenance, not
// known-staleness, and it is reported differently because the advice differs:
// one is "re-index to be sure", the other is "these results came from other
// rules". Neither is an error — a stale index still answers, and refusing to
// answer would be a worse trade than answering with a caveat.
func staleAgainst(ctx stdctx.Context, reg *registry.Registry, runID int64, running string) string {
	run, err := reg.Run(ctx, runID)
	if err != nil || run == nil {
		// Never let a provenance check break a query. The caveat is a courtesy;
		// the answer is the product.
		return ""
	}
	switch {
	case run.ProducerVersion == "":
		return "This index does not record which build wrote it, so whether its " +
			"resolution rules match this binary is unknown. Re-index to be sure."
	case extractver.NewerBuild(run.ProducerVersion, running):
		// `graphlume index` leaves a later build's work alone, so the advice
		// is not to re-index.
		return fmt.Sprintf("This index was written by graphlume %s and you are running %s, "+
			"an earlier build. Resolution rules change between builds, so these results may come from "+
			"different rules than this binary would produce. Upgrade graphlume, or rebuild the index "+
			"with this build: graphlume index --full.",
			run.ProducerVersion, running)
	case run.ProducerVersion != running:
		return fmt.Sprintf("This index was written by graphlume %s and you are running %s. "+
			"Resolution rules change between builds, so these results may come from "+
			"different rules than this binary would produce. Re-index to refresh.",
			run.ProducerVersion, running)
	default:
		return ""
	}
}

// absenceDiagnosis turns "nothing found" into a diagnosis of THIS name.
//
// emptyCaveat above reports the repository's overall resolution coverage, which
// says how much to trust an empty answer in general. This says what actually
// happened to this particular name, which is the question the reader has.
//
// The outcome of every reference is on disk (symbol_references.resolution), and
// a percentage alone would hide it. An empty result could mean the call does
// not exist, or the file never parsed, or the reference was seen and could not
// be bound — three situations with different remedies and one indistinguishable
// rendering. Every tool in this category shares that flaw; none of them can tell
// you which of the three you are looking at.
//
// Reports only the references that did NOT bind. A resolved reference is already
// visible as an edge, so listing it here would pad a diagnostic with rows that
// are not the problem.
func absenceDiagnosis(ctx stdctx.Context, s *session, name string) string {
	rows, err := s.reg.ResolutionsForName(ctx, s.runID, name, 0)
	if err != nil || len(rows) == 0 {
		// No recorded reference to this name anywhere. That is itself the
		// answer — the name was never even seen — but emptyCaveat has already
		// framed it, and guessing further would be worse than stopping.
		return ""
	}

	var unbound []registry.ReferenceResolution
	for _, r := range rows {
		if r.Resolution != registry.ResolutionResolved {
			unbound = append(unbound, r)
		}
	}
	if len(unbound) == 0 {
		return ""
	}

	var b strings.Builder
	fmt.Fprintf(&b, "\nWHY: %d reference(s) to %q were seen and not bound.\n",
		len(unbound), name)
	for _, r := range unbound {
		recv := ""
		if r.Receiver != "" {
			recv = fmt.Sprintf(", receiver %q", r.Receiver)
		}
		fmt.Fprintf(&b, "  %s:%d  %s%s\n", r.Path, r.Line, r.Resolution, recv)
	}
	fmt.Fprintf(&b, "\n  %q means the reference was found and GraphLume could not decide "+
		"which definition it meant; %q means no definition of that name is in this index — "+
		"usually a library, but it can also be code this index did not cover. "+
		"Either way the call may well exist — this is a blind spot, not an absence.\n",
		registry.ResolutionAmbiguous, registry.ResolutionUnresolved)
	return b.String()
}

// emptyCaveat explains an empty relationship result in terms of measured
// coverage rather than leaving the reader to assume completeness.
//
// Returns "" when the graph has coverage worth reporting and the emptiness is
// therefore probably real — silence is correct there, and a caveat printed on
// every query is a caveat nobody reads.
func emptyCaveat(ctx stdctx.Context, s *session) string {
	rs, err := s.reg.ResolutionStats(ctx, s.runID)
	if err != nil {
		return "Resolution coverage is unknown, so an empty result cannot be read as proof of absence."
	}
	switch {
	case rs.Total == 0:
		return "No references were extracted from this index at all, so there is nothing to " +
			"search. Run 'graphlume index' first."

	case rs.Pending == rs.Total:
		// The condition is not `rs.Total == 0`, which is only true when no
		// reference exists. Before `resolve` runs, Total is large and every row
		// is PENDING — so that condition would never fire, and the message below
		// would print instead: "0% of 16973 references are bound (0 point outside,
		// 0 ambiguous)". Arithmetically impossible, and it would offer no remedy
		// for the one situation with an obvious one.
		return fmt.Sprintf(
			"%d reference(s) were extracted but none have been resolved yet — run "+
				"'graphlume resolve' to build the call graph. Until then this query has "+
				"nothing to search.", rs.Total)

	case rs.Pending > 0:
		// Partially resolved: an incremental index added references after the
		// last resolve. Reporting the rate over the whole set would understate
		// coverage of the part that WAS resolved, and hiding the pending rows
		// would overstate it.
		return bindingCaveat(rs) + fmt.Sprintf(" A further %d reference(s) have not been "+
			"resolved since the last index — re-run 'graphlume resolve'.", rs.Pending)
	}

	return bindingCaveat(rs)
}

// bindingCaveat states resolution coverage without two claims that
// cannot be supported.
//
// IT DOES NOT DIVIDE BY EVERY REFERENCE. A reference that matched no
// definition in this index cannot be bound by any improvement to binding — only
// by indexing more code — so counting it as a failure turns a description of
// how much library code a project calls into what reads as a defect rate. The
// rate here is over the references that name something this index actually
// defines: bound, plus too ambiguous to choose between. Both populations are
// printed, so nothing is excluded that the reader cannot see.
//
// IT DOES NOT CALL UNRESOLVED REFERENCES EXTERNAL. To say they
// "point outside this repository" would overstate it. The resolver records 'unresolved' when the
// name matched zero candidates HERE, which usually means a library and
// sometimes means a definition this index failed to cover — and those are
// different problems with different owners. Measured on an 8,500-file
// repository, importing compiler indexes for most of it bound 119 of 324,342
// unresolved references to in-repository symbols: enough to justify "mostly",
// not enough to justify "outside".
//
// The compiler-settled count is named when there is one, because "bound by a
// typechecker" and "bound by the resolver's own rules" are
// different claims to somebody deciding whether to trust an empty result.
func bindingCaveat(rs registry.ResolutionStats) string {
	var by string
	if rs.ByCompiler > 0 {
		by = fmt.Sprintf(", %d of them by an imported compiler index", rs.ByCompiler)
	}
	return fmt.Sprintf(
		"%.0f%% of the %d reference(s) that name something this index defines are bound to a "+
			"definition%s; %d remain too ambiguous to choose between. A further %d reference(s) "+
			"matched no definition here at all — mostly calls into libraries, which an index of "+
			"this repository cannot bind. An empty result is a lower bound, not proof that "+
			"nothing uses this symbol.",
		rs.BindingRate()*100, rs.Bindable(), by, rs.Ambiguous, rs.Unresolved)
}

// targetLookupLimit is how many definitions of one name resolveTarget reads.
// A name with this many or more is reported as "at least" that many.
const targetLookupLimit = 50

// resolveTarget picks the symbol a relationship query is about.
//
// Ambiguity is reported, never silently resolved. Three methods named `handle`
// in three services are the normal case in real code, and answering for
// whichever one sorted first — while looking exactly like a definite answer —
// is how a person ends up deleting the wrong one.
// targetName is the name a capability should be asked about. With --path it
// picks among same-named definitions the way explore does and returns that
// definition's qualified name, so a method (indexed as Type.Method in its
// file) is found by its plain name. Without --path, or for a name that is
// already qualified, the name is returned unchanged.
func targetName(ctx stdctx.Context, s *session, name, path string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.Contains(name, ":") {
		return name, nil
	}
	hit, _, err := resolveTarget(ctx, s, name, path)
	if err != nil {
		return "", err
	}
	return hit.FQN, nil
}

func resolveTarget(ctx stdctx.Context, s *session, name, path string) (registry.SymbolHit, []registry.SymbolHit, error) {
	syms, err := s.reg.FindSymbolsByName(ctx, s.runID, name, "", targetLookupLimit)
	if err != nil {
		return registry.SymbolHit{}, nil, fmt.Errorf("symbol lookup: %w", err)
	}
	if len(syms) == 0 {
		// An owner and a member: Guard.AgainstNull, Guard::AgainstNull, Mailer#deliver.
		cands, _, qerr := s.reg.SymbolCandidatesQualified(ctx, s.runID, name, targetLookupLimit)
		if qerr != nil {
			return registry.SymbolHit{}, nil, fmt.Errorf("symbol lookup: %w", qerr)
		}
		for _, c := range cands {
			syms = append(syms, c.SymbolHit)
		}
	}
	if len(syms) == 0 {
		hint := "use 'graphlume search' for partial matches"
		held := ""
		if files := textOnlyNaming(ctx, s, name); len(files) > 0 {
			held = "; " + textOnlySentence(files)
		}
		if near, ferr := s.reg.FuzzySymbols(ctx, s.runID, name, "", 3); ferr == nil {
			if names := suggestionNames(near); len(names) > 0 {
				hint = "did you mean " + strings.Join(names, ", ") + "?"
			}
		}
		return registry.SymbolHit{}, nil, classed(errNotFound, fmt.Errorf(
			"no symbol named %q in the index%s; names must match exactly — %s", name, held, hint))
	}

	if path != "" {
		kept := capability.BestPathMatches(syms, func(h registry.SymbolHit) string { return h.FilePath }, path)
		if len(kept) == 0 {
			return registry.SymbolHit{}, nil, classed(errNotFound, fmt.Errorf(
				"found no symbol named %q in a file matching %q in the index; %d definition(s) exist elsewhere", name, path, len(syms)))
		}
		syms = kept
	}
	mostReferencedFirst(ctx, s, syms)
	return syms[0], syms, nil
}

// textOnlyNaming lists up to three files that hold name and that no
// definition is read from: the definition may be in one of them, so a miss
// must name them. Nil when there is none, or the lookup fails: the miss is then
// stated as it was.
func textOnlyNaming(ctx stdctx.Context, s *session, name string) []registry.FileNote {
	files, err := s.reg.UnparsedFilesNaming(ctx, s.runID, name, 3)
	if err != nil {
		return nil
	}
	return files
}

// textOnlySentence says that the name occurs in files, and why they yielded no
// definition.
func textOnlySentence(files []registry.FileNote) string {
	where := make([]string, len(files))
	for i, f := range files {
		where[i] = fmt.Sprintf("%s (%s)", f.Path, f.Detail)
	}
	return "the name occurs in " + strings.Join(where, ", ") +
		", which the index holds as text only and reads no definitions from"
}

// Kinds an agent tool prefers when a name has several definitions, as
// internal/mcp/select.go names them. A command that prints a tool's first line
// above its own table resolves the name the same way, or the line and the
// table would be about different definitions.
var (
	preferCallable = []string{"function", "method"}
	preferType     = []string{"interface", "class", "type_alias"}
)

// preferKinds moves the definitions of the given kinds to the front of all,
// keeping the order within each group, and returns the one now first. As in
// the agent tools, kind only breaks a tie the name and --path left: when no
// definition is of those kinds, or all are, the order is unchanged.
func preferKinds(all []registry.SymbolHit, kinds []string) registry.SymbolHit {
	if len(all) == 0 {
		return registry.SymbolHit{}
	}
	if len(kinds) > 0 {
		sort.SliceStable(all, func(i, j int) bool {
			return slices.Contains(kinds, all[i].Kind) && !slices.Contains(kinds, all[j].Kind)
		})
	}
	return all[0]
}

// candidateJSON is one definition sharing the queried name, in a command's
// --json output.
type candidateJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	FQN  string `json:"fqn"`
	Kind string `json:"kind"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// candidatesJSON lists every definition sharing the queried name, the one
// answered for first, when there is more than one; [] when the name is
// unambiguous.
func candidatesJSON(all []registry.SymbolHit) []candidateJSON {
	out := []candidateJSON{}
	if len(all) < 2 {
		return out
	}
	for _, h := range all {
		out = append(out, candidateJSON{ID: h.ID, Name: h.Name, FQN: h.FQN, Kind: h.Kind, Path: h.FilePath, Line: h.StartLine})
	}
	return out
}

// mostReferencedFirst orders same-named definitions so production code comes
// first and, within it, the one the index records the most relationships into,
// ties kept in store order.
//
// The answer is still announced as one of several, with the others listed.
// What changes is which one leads: in store order it was often a route handler
// or a re-export with no callers, and the answer opened "No callers found"
// while the definition everything calls sat at the end of the list. A failed
// count leaves the order as it was.
func mostReferencedFirst(ctx stdctx.Context, s *session, syms []registry.SymbolHit) {
	if len(syms) < 2 {
		return
	}
	ids := make([]int64, len(syms))
	for i, h := range syms {
		ids[i] = h.ID
	}
	counts, err := s.reg.IncomingEdgeCounts(ctx, s.runID, ids)
	if err != nil {
		return
	}
	orderTargets(syms, counts)
}

// orderTargets puts production definitions before tests, fakes and fixtures
// (registry.IsNonProductionDefinition), then the most referenced first, ties
// kept in store order. A test fake is often the most called definition of an
// interface method's name, and it is never the one meant.
func orderTargets(syms []registry.SymbolHit, counts map[int64]int) {
	nonProd := make(map[int64]bool, len(syms))
	for _, h := range syms {
		nonProd[h.ID] = registry.IsNonProductionDefinition(h.FilePath, h.FQN)
	}
	sort.SliceStable(syms, func(i, j int) bool {
		a, b := syms[i], syms[j]
		if nonProd[a.ID] != nonProd[b.ID] {
			return !nonProd[a.ID]
		}
		return counts[a.ID] > counts[b.ID]
	})
}

// ---------------------------------------------------------------- search

func newSearchCmd(g *Global) *cobra.Command {
	var limit int
	var expand []string

	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Full-text search across indexed files",
		Long: `Searches file contents using the index's FTS5 tables.

Identifiers are indexed by their parts, so "callback" matches
handlePaymentCallback and PaymentCallbackController. Search covers indexed
files only: binary, generated and oversized files are recorded in the index but
carry no searchable text, and secrets are redacted before storage.

This searches TEXT. To find a definition by name, use 'graphlume symbol'.

A phrase in plain words ("validate webhook signatures") that few files hold in
full also lists the definitions whose name, comment or body uses some of the
words, ranked with the calls between them. No model is used.

--expand adds identifier names you believe the code uses, searched as the
search tool's expand parameter is: weighted below the query's own words, and a
file only they find is listed when it matches two of them, tagged
discovery_mode=agent_expansion.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			query := strings.TrimSpace(args[0])
			if query == "" {
				return fmt.Errorf("%w: query must not be empty", errInvalidArgument)
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			// The same query building as the search tool: what was typed
			// is searched as words, never handed to the FTS5 parser raw.
			match, rewritten := devmcp.FTSQuery(query)
			if match == "" {
				return fmt.Errorf("%w: nothing to search for in %q: it holds no letter or digit", errInvalidArgument, query)
			}
			if len(rewritten) > 0 && !g.JSON {
				g.Log().Info("searched as adjacent words", "words", strings.Join(rewritten, ", "))
			}
			if len(expand) > 0 {
				return searchExpanded(cmd, g, s, query, match, expand, limit)
			}
			// Enough to tell a search few files answer from a short page.
			matches, err := s.reg.SearchFiles(ctx, match, max(limit, devmcp.FewFiles))
			if err != nil {
				return fmt.Errorf("search: %w", err)
			}
			if matches == nil {
				matches = []registry.FileMatch{}
			}
			few := len(matches) < devmcp.FewFiles
			matches = matches[:min(len(matches), max(limit, 0))]
			var defs []devctx.BehaviorMatch
			if room := limit - len(matches); few && room > 0 && devctx.WantsBehavior(query) {
				if defs, err = devctx.SearchBehavior(ctx, s.reg, s.runID, query, min(room, devmcp.BehaviorItems), nil); err != nil {
					return fmt.Errorf("search: %w", err)
				}
			}

			if g.JSON {
				doc := map[string]any{"query": query, "index_revision": s.runID, "matches": matches}
				if len(defs) > 0 {
					doc["definitions"] = defs
				}
				return emitJSON(cmd.OutOrStdout(), doc)
			}

			out := termSafeWriter(cmd.OutOrStdout())
			if len(defs) > 0 {
				defer printBehavior(out, defs)
			}
			if len(matches) == 0 && len(defs) > 0 {
				fmt.Fprintf(out, "No file holds every word of %q.\n", query)
				return nil
			}
			if len(matches) == 0 {
				fmt.Fprintf(out, "No files match %q.\n", query)
				fmt.Fprintln(out, "\n"+devmcp.SearchCoverage)
				fmt.Fprintln(out, "Try a shorter term — identifiers are indexed by their parts.")
				return nil
			}

			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			for _, m := range matches {
				fmt.Fprintf(tw, "%s\n", m.Path)
			}
			_ = tw.Flush()
			fmt.Fprintf(out, "\n%d file(s) matching %q.\n", len(matches), query)
			return nil
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "maximum files to report")
	cmd.Flags().StringSliceVar(&expand, "expand", nil, "identifier names the code may use, comma-separated (at most 12)")
	return cmd
}

// printBehavior lists the definitions a search in plain words found.
func printBehavior(out io.Writer, defs []devctx.BehaviorMatch) {
	fmt.Fprintln(out, "\nDefinitions that match some of the words, best first:")
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	for _, m := range defs {
		fmt.Fprintf(tw, "  %s\t%s:%d\t%s\n", m.Name, m.FilePath, m.StartLine, m.Why())
	}
	_ = tw.Flush()
}

// searchExpanded is search with --expand: the query's full-text list fused
// with the files the expand terms find, as the search tool's lexical mode
// fuses them.
func searchExpanded(cmd *cobra.Command, g *Global, s *session, query, match string, raw []string, limit int) error {
	expand, notes := devctx.ValidateExpand(query, raw)
	for _, n := range notes {
		g.Log().Info(n)
	}
	// No working diff: the command answers from the index alone, as its
	// other modes do.
	files, more, err := devmcp.SearchExpanded(cmd.Context(), s.reg, query, match, expand, nil, limit)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if files == nil {
		files = []devmcp.ExpandedFile{}
	}
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), map[string]any{
			"query": query, "expand": expand, "index_revision": s.runID, "matches": files,
			"truncated": more, "notes": notes,
		})
	}
	out := termSafeWriter(cmd.OutOrStdout())
	if len(files) == 0 {
		fmt.Fprintf(out, "No files match %q or its expand terms.\n", query)
		fmt.Fprintln(out, "\nA file only the expand terms find needs two of them.")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	for _, f := range files {
		why := f.Why
		if f.DiscoveryMode != "" {
			why += " [discovery_mode=" + f.DiscoveryMode + "]"
		}
		fmt.Fprintf(tw, "%s\t%s\n", f.Path, why)
	}
	_ = tw.Flush()
	suffix := ""
	if more {
		suffix = "; more match (raise --limit)"
	}
	fmt.Fprintf(out, "\n%d file(s) matching %q or its expand terms%s.\n", len(files), query, suffix)
	return nil
}

// ---------------------------------------------------------------- symbol

func newSymbolCmd(g *Global) *cobra.Command {
	var kind string
	var limit int
	var fuzzy bool

	cmd := &cobra.Command{
		Use:   "symbol <name>",
		Short: "Find definitions by exact name",
		Long: `Looks up symbol definitions by exact name.

Exact by default: asking for "TransactionService" returns that type, not the
forty symbols whose names contain it. When nothing matches exactly, the nearest
names are suggested ("did you mean"). --fuzzy ranks names that resemble the
query — a prefix, a substring, a typo or two — instead of requiring an exact one.
Use 'graphlume search' for text matches.

Every result carries the confidence of the EXTRACTION and its source, so a
compiler-proven definition is distinguishable from a parsed one.

Exit status: 0 when a definition is found, 1 when none has the name (the
same rule as callers and callees). With --fuzzy an empty answer is exit 0.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("name must not be empty")
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			var syms []registry.SymbolHit
			var suggestions []registry.FuzzyHit
			if fuzzy {
				suggestions, err = s.reg.FuzzySymbols(ctx, s.runID, name, kind, limit)
				for _, h := range suggestions {
					syms = append(syms, h.SymbolHit)
				}
			} else {
				syms, err = s.reg.FindSymbolsByName(ctx, s.runID, name, kind, limit)
				if err == nil && len(syms) == 0 {
					suggestions, err = s.reg.FuzzySymbols(ctx, s.runID, name, kind, 5)
				}
			}
			if err != nil {
				return fmt.Errorf("symbol lookup: %w", err)
			}

			if syms == nil {
				syms = []registry.SymbolHit{}
			}
			paths := make([]string, len(syms))
			for i, sym := range syms {
				paths[i] = sym.FilePath
			}
			redirects, err := redirect.For(ctx, s.reg, s.runID, paths)
			if err != nil {
				return fmt.Errorf("symbol lookup: generated files: %w", err)
			}
			if redirects == nil {
				redirects = []redirect.Redirect{}
			}
			// A name that matches nothing is exit 1, as callers and callees
			// are: a script must not read "not found" as success. The answer
			// itself is already printed, so the error is silent.
			var miss error
			if len(syms) == 0 && !fuzzy {
				miss = &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("found no definition named %q in the index", name)}
			}
			var held []registry.FileNote
			if len(syms) == 0 {
				held = textOnlyNaming(ctx, s, name)
			}
			if g.JSON {
				doc := map[string]any{
					"name": name, "kind": kind, "index_revision": s.runID, "fuzzy": fuzzy,
					"symbols": syms, "suggestions": suggestionNames(suggestions),
					"redirects": redirects,
				}
				if len(held) > 0 {
					paths := make([]string, len(held))
					for i, f := range held {
						paths[i] = f.Path
					}
					doc["text_only_files"] = paths
				}
				if err := emitJSON(cmd.OutOrStdout(), doc); err != nil {
					return err
				}
				return miss
			}

			out := termSafeWriter(cmd.OutOrStdout())
			if len(syms) == 0 {
				fmt.Fprintf(out, "Found no definition named %q in the index.\n", name)
				if kind != "" {
					fmt.Fprintf(out, "\nThe --kind filter was %q; try without it.\n", kind)
				}
				if len(held) > 0 {
					fmt.Fprintf(out, "\nThis is not an absence: %s.\n", textOnlySentence(held))
				}
				if names := suggestionNames(suggestions); len(names) > 0 {
					fmt.Fprintf(out, "\nDid you mean: %s\n", strings.Join(names, ", "))
				}
				fmt.Fprintln(out, "\nNames must match exactly (add --fuzzy for near matches). Use 'graphlume search' for text matches.")
				return miss
			}

			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "KIND\tNAME\tLOCATION\tCONFIDENCE")
			for _, sym := range syms {
				fmt.Fprintf(tw, "%s\t%s\t%s:%d\t%s (%s)\n",
					sym.Kind, sym.Name, sym.FilePath, sym.StartLine, sym.Confidence, sym.Source)
			}
			_ = tw.Flush()
			fmt.Fprintf(out, "\n%d definition(s) named %q.\n", len(syms), name)
			printRedirects(out, redirects)
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "restrict to one kind (class, interface, method, function, ...)")
	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "maximum definitions to report")
	cmd.Flags().BoolVar(&fuzzy, "fuzzy", false, "rank names that resemble the query (prefix, substring, typo) instead of requiring an exact name")
	return cmd
}

// printRedirects says, for each generated file among the answer's, which
// file to edit instead, or why none was chosen.
func printRedirects(out io.Writer, rds []redirect.Redirect) {
	if len(rds) == 0 {
		return
	}
	fmt.Fprintln(out, "\nGenerated files (edit the source, then regenerate):")
	for _, rd := range rds {
		by := ""
		if rd.Generator != "" {
			by = " by " + rd.Generator
		}
		switch rd.Status {
		case redirect.StatusResolved:
			fmt.Fprintf(out, "  %s (generated%s): source %s [%s, %s]\n", rd.From, by, rd.To, rd.Confidence, rd.Match)
		case redirect.StatusAmbiguous:
			fmt.Fprintf(out, "  %s (generated%s): source %q matches %d indexed files (%s); none chosen\n",
				rd.From, by, rd.Source, rd.CandidateCount, strings.Join(rd.Candidates, ", "))
		case redirect.StatusUnresolved:
			fmt.Fprintf(out, "  %s (generated%s): source %q is not in the index\n", rd.From, by, rd.Source)
		case redirect.StatusUnnamed:
			fmt.Fprintf(out, "  %s (generated%s): the header names no source\n", rd.From, by)
		}
	}
}

// suggestionNames lists the distinct names in fuzzy hits that are close enough
// to offer as "did you mean", best first.
func suggestionNames(hits []registry.FuzzyHit) []string {
	seen := map[string]struct{}{}
	names := []string{}
	for _, h := range hits {
		if h.Score < registry.SuggestionMinScore {
			continue
		}
		if _, dup := seen[h.Name]; !dup {
			seen[h.Name] = struct{}{}
			names = append(names, h.Name)
		}
	}
	return names
}

// ---------------------------------------------------- references / callers / callees

// relationshipSpec describes one of the three edge queries, which differ only
// in direction and in which edge kinds count.
//
// One implementation rather than three because the part that matters — the
// empty-result caveat, ambiguity reporting, confidence display — must be
// identical in all of them, and three copies is how one of them quietly stops
// being honest.
type relationshipSpec struct {
	use      string
	short    string
	long     string
	incoming bool
	// kinds restricts the edge kinds counted. Empty means every kind.
	kinds []model.EdgeKind
	// noun names the thing being listed, for output.
	noun string
	// tool is the agent tool that answers the same question, whose first line
	// the command prints above its table.
	tool string
	// prefer is the kinds that tool prefers among same-named definitions.
	prefer []string
}

func newReferencesCmd(g *Global) *cobra.Command {
	return newRelationshipCmd(g, relationshipSpec{
		use:   "references <name>",
		short: "Find everything that references a symbol",
		long: `Lists every relationship pointing AT a symbol: calls, imports,
implementations, extensions and plain references.

Broader than 'callers', which counts only call edges.`,
		incoming: true,
		noun:     "reference",
		tool:     "references",
	})
}

func newCallersCmd(g *Global) *cobra.Command {
	return newRelationshipCmd(g, relationshipSpec{
		use:   "callers <name>",
		short: "Find what calls a symbol",
		long: `Lists call relationships pointing AT a symbol.

Narrower than 'references': an import or an implementation is a reference but
not a call.`,
		incoming: true,
		kinds:    []model.EdgeKind{model.EdgeCalls},
		noun:     "caller",
		tool:     "callers",
		prefer:   preferCallable,
	})
}

func newCalleesCmd(g *Global) *cobra.Command {
	return newRelationshipCmd(g, relationshipSpec{
		use:   "callees <name>",
		short: "Find what a symbol calls",
		long: `Lists call relationships pointing AWAY FROM a symbol — what it
depends on, rather than what depends on it.`,
		incoming: false,
		kinds:    []model.EdgeKind{model.EdgeCalls},
		noun:     "callee",
		tool:     "callees",
		prefer:   preferCallable,
	})
}

func newRelationshipCmd(g *Global, spec relationshipSpec) *cobra.Command {
	var path string
	var limit int
	var minConfidence string

	cmd := &cobra.Command{
		Use:   spec.use,
		Short: spec.short,
		Long: spec.long + `

Every edge carries the confidence that justified it and the file and line that
evidences it. An empty result reports the index's measured resolution coverage,
because "nothing found" and "nothing resolvable" are different facts.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("name must not be empty")
			}

			var minConf model.Confidence
			if minConfidence != "" {
				minConf = model.Confidence(minConfidence)
				if !minConf.Valid() {
					return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", minConfidence)
				}
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			_, all, err := resolveTarget(ctx, s, name, path)
			if err != nil {
				return err
			}
			target := preferKinds(all, spec.prefer)

			// The kind and confidence filters are pushed into the registry
			// query (EdgeFilter) rather than applied to the result afterward,
			// so --limit's cap is spent on rows that pass the filters instead
			// of on an unfiltered set the filters then shrink — which could
			// otherwise leave a real, higher-confidence edge unreported simply
			// because lower-value rows crowded it out of the capped fetch.
			filter := registry.EdgeFilter{MinConfidence: minConf}
			if len(spec.kinds) > 0 {
				filter.Kinds = make([]string, len(spec.kinds))
				for i, k := range spec.kinds {
					filter.Kinds[i] = string(k)
				}
			}

			var edges []registry.EdgeHit
			if spec.incoming {
				// Production code first, as the tools answer: a list cut at
				// --limit otherwise holds tests alone. Without the list of
				// files the order is by confidence.
				if files, ferr := s.reg.Files(ctx, s.runID); ferr == nil {
					for _, f := range files {
						if capability.IsTestPath(f.Path) {
							filter.TestFiles = append(filter.TestFiles, f.Path)
						}
					}
				}
				edges, err = s.reg.IncomingEdges(ctx, s.runID, target.ID, limit, filter)
			} else {
				edges, err = s.reg.OutgoingEdges(ctx, s.runID, target.ID, limit, filter)
			}
			if err != nil {
				return fmt.Errorf("relationship lookup: %w", err)
			}
			// A constructor's callers are the sites that construct its class:
			// `new X()` is recorded as INSTANTIATES to the class, not CALLS
			// to the constructor (registry.ConstructorClass).
			if spec.incoming && spec.noun == "caller" {
				sites, err := s.reg.ConstructionSites(ctx, s.runID, target.ID, limit, filter)
				if err != nil {
					return fmt.Errorf("relationship lookup: %w", err)
				}
				for _, e := range sites {
					if len(edges) >= limit {
						break
					}
					edges = append(edges, e)
				}
			}

			// What an agent asking the same question is told first. The table
			// below lists edges; this line says what the edges cannot (a
			// function passed as a value, callers the floor left out).
			line := askAboutTarget(ctx, g, spec.tool, relationshipArgs(name, path, minConfidence, limit), target.FilePath, target.StartLine)

			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"name": name, "index_revision": s.runID,
					"summary": jsonSummary(line, all, name, target),
					"target": map[string]any{
						"id": target.ID, "kind": target.Kind,
						"path": target.FilePath, "line": target.StartLine,
					},
					"ambiguous":     len(all) > 1,
					"candidates":    candidatesJSON(all),
					spec.noun + "s": edges,
				})
			}

			out := termSafeWriter(cmd.OutOrStdout())
			announceAmbiguity(out, all, name, target)
			line.print(out)
			fmt.Fprintf(out, "%s (%s) at %s:%d\n\n",
				target.Name, target.Kind, target.FilePath, target.StartLine)

			if len(edges) == 0 {
				fmt.Fprintf(out, "No %ss found.\n\n%s\n", spec.noun, emptyCaveat(ctx, s))
				if spec.noun == "caller" {
					if twins, err := s.reg.GoBuildTwins(ctx, s.runID, target.ID); err == nil && len(twins) > 0 {
						fmt.Fprintf(out, "\n%s\n", registry.BuildTwinNote(twins))
					}
				}
				fmt.Fprint(out, absenceDiagnosis(ctx, s, name))
				reportAmbiguity(out, all, name)
				return nil
			}

			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "KIND\tSYMBOL\tEVIDENCE\tCONFIDENCE")
			for _, e := range edges {
				other, otherPath := e.SrcName, e.SrcPath
				if e.SrcQualified != "" {
					other = e.SrcQualified
				}
				if !spec.incoming {
					other, otherPath = e.DstName, ""
				}
				if other == "" {
					other = "(unnamed)"
				}
				evidence := fmt.Sprintf("%s:%d", e.EvidenceFile, e.EvidenceLine)
				if e.EvidenceFile == "" {
					evidence = otherPath
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s (%s)\n", e.Kind, other, evidence, e.Confidence, e.Source)
			}
			_ = tw.Flush()
			fmt.Fprintf(out, "\n%d %s(s).\n", len(edges), spec.noun)
			reportProofPending(out, edges)
			reportAmbiguity(out, all, name)
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "path", "", "disambiguate by file path substring")
	cmd.Flags().IntVarP(&limit, "limit", "n", 100, "maximum relationships to report")
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "",
		"drop edges below this confidence (exact, high, medium, low)")
	return cmd
}

// reportProofPending says which rows are high only because their compiler
// proof predates an edit (registry.LowerEdited), and why: the table shows
// "high (compiler)", which alone reads like a weaker proof rather than one
// waiting to be re-proved.
func reportProofPending(w io.Writer, edges []registry.EdgeHit) {
	var order []string
	count := map[string]int{}
	for _, e := range edges {
		reason, ok := registry.StaleReason(e.Detail)
		if !ok {
			continue
		}
		if count[reason] == 0 {
			order = append(order, reason)
		}
		count[reason]++
	}
	for _, r := range order {
		fmt.Fprintf(w, "%d of these are high, not exact, until re-proved: %s.\n", count[r], r)
	}
}

// relationshipArgs are the arguments the agent tool takes for the same question.
//
// limit is passed so that the first line counts the rows the table under it
// shows: without it the tool answered for its own default page and the line
// read "rows 1-50 of 5692 are shown" above a table of 100. The tool caps a
// page, so a larger --limit is still described as the tool's largest page.
func relationshipArgs(name, path, minConfidence string, limit int) map[string]any {
	args := map[string]any{"name": name}
	if limit > 0 {
		args["limit"] = limit
	}
	if path != "" {
		args["path"] = path
	}
	if minConfidence != "" {
		args["min_confidence"] = minConfidence
	}
	return args
}

// reportAmbiguity names the other definitions sharing the queried name.
//
// Printed after the result, not instead of it: the answer for the chosen symbol
// is still useful, and the reader needs to know it may not be the symbol they
// meant.
func reportAmbiguity(w io.Writer, all []registry.SymbolHit, name string) {
	if len(all) <= 1 {
		return
	}
	fmt.Fprintf(w, "\n%s definitions share the name %q; this answered for the one with the most recorded references.\n", definitionCount(len(all)), name)
	fmt.Fprintln(w, "Pass --path to choose another:")
	for _, sym := range all {
		fmt.Fprintf(w, "  %s:%d (%s)\n", sym.FilePath, sym.StartLine, sym.Kind)
	}
}

// announceAmbiguity says, before the answer, that it is about one of several
// definitions. The list of the others is printed after the result by
// reportAmbiguity, and on its own that came too late: "callers dispose" on a
// repository with thousands of dispose methods opened with one of them, in a
// file of another language, and "No callers found." on the third line.
func announceAmbiguity(w io.Writer, all []registry.SymbolHit, name string, target registry.SymbolHit) {
	if len(all) <= 1 {
		return
	}
	fmt.Fprintf(w, "%s\n\n", ambiguityNotice(all, name, target))
}

// ambiguityNotice is announceAmbiguity's sentence.
func ambiguityNotice(all []registry.SymbolHit, name string, target registry.SymbolHit) string {
	return fmt.Sprintf("AMBIGUOUS — %s definitions share the name %q. What follows is about the one with the most recorded references, %s:%d, "+
		"and says nothing about the others. Pass --path to choose one; they are listed at the end.",
		definitionCount(len(all)), name, target.FilePath, target.StartLine)
}

// jsonSummary is the summary a command's --json answer carries: the agent
// tool's first line, unless the tool answered for none of several
// same-named definitions while the command answered for target. The text
// form leaves that line out for the same reason and says which definition
// it answered for; so does this.
func jsonSummary(line agentLine, all []registry.SymbolHit, name string, target registry.SymbolHit) string {
	if line.Outcome == "ambiguous_name" && len(all) > 1 {
		return ambiguityNotice(all, name, target)
	}
	if line.Shared && len(all) > 1 {
		return ambiguityNotice(all, name, target) + " " + line.Summary
	}
	return line.Summary
}

// definitionCount words a number of definitions read under targetLookupLimit.
func definitionCount(n int) string {
	if n >= targetLookupLimit {
		return fmt.Sprintf("At least %d", n)
	}
	return strconv.Itoa(n)
}

// ---------------------------------------------------------------- context

func newContextCmd(g *Global) *cobra.Command {
	var (
		maxFiles   int
		maxSymbols int
		maxLines   int
		// experimentalSemantic seeds this pack from semantic hits too.
		experimentalSemantic bool
		showAll              bool
		expand               []string
	)

	cmd := &cobra.Command{
		Use:   "context <task>",
		Short: "Assemble the context an agent needs for a task",
		Long: `Assembles a bounded, ranked context pack for a plain-English task.

This is what 'context' serves over MCP, printed for a human. It is
the fastest way to see WHY an agent received what it received: every item
carries the reason it earned its tokens, and everything considered and left
out is reported with the reason it was cut.

Example:

  graphlume context "Add idempotency to payment callback processing"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			task := strings.TrimSpace(strings.Join(args, " "))
			if task == "" {
				return errors.New("task must not be empty")
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			cfg := g.Config()
			budget := devctx.BudgetFrom(cfg)
			if maxFiles > 0 {
				budget.MaxFiles = maxFiles
			}
			if maxSymbols > 0 {
				budget.MaxSymbols = maxSymbols
			}
			if maxLines > 0 {
				budget.MaxLines = maxLines
			}

			gr := graph.NewForRun(s.db, s.runID)
			pack, err := devctx.NewAssembler().Assemble(ctx, s.reg, gr, s.runID, devctx.Request{
				Task:     task,
				Budget:   budget,
				Semantic: g.packSemantic(s.reg, experimentalSemantic),
				Expand:   expand,
				Observed: observedHotness(ctx, g, s),
			})
			if err != nil {
				return err
			}

			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), pack)
			}
			renderPack(termSafeWriter(cmd.OutOrStdout()), pack, showAll)
			return nil
		},
	}
	cmd.Flags().IntVar(&maxFiles, "max-files", 0, "override the file budget")
	cmd.Flags().IntVar(&maxSymbols, "max-symbols", 0, "override the symbol budget")
	cmd.Flags().IntVar(&maxLines, "max-lines", 0, "override the excerpt line budget")
	cmd.Flags().BoolVar(&experimentalSemantic, "experimental-semantic", false,
		"also seed the pack from semantic search (experimental: it did not pass the recall gate for context packs)")
	cmd.Flags().BoolVar(&showAll, "show-excluded", false,
		"list everything considered and left out, with the reason")
	cmd.Flags().StringSliceVar(&expand, "expand", nil,
		"identifier names the code may use, comma-separated (at most 12); each counts as half a task word")
	return cmd
}

// renderPack prints a context pack for a human.
//
// Interpretation leads, because almost every bad pack comes from a misread task
// rather than from bad ranking, and seeing it first turns a confusing result
// into an obvious one.
func renderPack(w io.Writer, pack devctx.Pack, showExcluded bool) {
	fmt.Fprintf(w, "Task: %s\n", pack.Task)
	fmt.Fprintf(w, "Understood as: %s\n\n", pack.Interpretation)

	if len(pack.Items) == 0 {
		if n := len(pack.TextMatches); n > 0 {
			fmt.Fprintf(w, "No definition matched this task; %d file(s) hold its words.\n", n)
		} else {
			fmt.Fprintln(w, "Nothing matched this task.")
		}
	} else {
		tw := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "KIND\tNAME\tLOCATION\tWHY")
		for _, it := range pack.Items {
			loc := it.Path
			if it.Line > 0 {
				loc = fmt.Sprintf("%s:%d", it.Path, it.Line)
			}
			why := it.Why
			if it.DiscoveryMode != "" {
				why += " [discovery_mode=" + it.DiscoveryMode + "]"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", it.Kind, it.Name, loc, why)
		}
		_ = tw.Flush()
	}

	fmt.Fprintf(w, "\n%d item(s), roughly %d tokens.\n", len(pack.Items), pack.TokenEstimate)

	for _, n := range pack.Notes {
		fmt.Fprintf(w, "\n%s\n", n)
	}

	if !showExcluded || len(pack.Excluded) == 0 {
		if len(pack.Excluded) > 0 {
			fmt.Fprintf(w, "\n%d candidate(s) were considered and excluded; pass --show-excluded to see why.\n",
				len(pack.Excluded))
		}
		return
	}

	// Sorted so that repeated runs are diffable. The engine's order is by
	// score, which is not stable across index revisions.
	ex := append([]devctx.Exclusion(nil), pack.Excluded...)
	sort.Slice(ex, func(i, j int) bool { return ex[i].Name < ex[j].Name })

	fmt.Fprintf(w, "\nExcluded (%d):\n", len(ex))
	tw := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	for _, e := range ex {
		fmt.Fprintf(tw, "  %s\t%s\n", e.Name, e.Reason)
	}
	_ = tw.Flush()
}
