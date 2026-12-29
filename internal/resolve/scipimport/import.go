// Package scipimport attaches a pre-built SCIP index to a repository GraphLume
// has already indexed.
//
// IT IS A SEPARATE PACKAGE FROM internal/resolve/scip ON PURPOSE. That package
// documents, and depends on, performing no database writes: it returns values
// shaped for the registry and lets the caller decide what a transaction is,
// because ingesting a 200 MB index inside one would hold a write lock for
// minutes. Landing the facts is a different job with a different dependency,
// so it lives one layer up rather than eroding that boundary.
//
// This is also a different problem from Ingest. Ingest converts a .scip into
// facts. Import has to attach those facts to a repository already indexed with
// tree-sitter, where every symbol has a rowid and a heuristic story about what
// it relates to. The compiler's view and the parser's view must be reconciled
// before a single edge can be written.
//
// WHAT MAKES THAT HARD: the two sides do not agree on names. A SCIP symbol
// string is a structured, tool-specific identifier; GraphLume's tree-sitter FQN
// is `path:Name`. They will never match textually, so the join is positional —
// a definition at a file, a name and a line — which is the one thing both sides
// observe directly from the same source text.
//
// WHAT THIS DELIBERATELY DOES NOT DO: insert symbols. registry.NewWriter
// refuses a committed run on purpose, because writing symbols into what readers
// are currently looking at is what the two-phase swap exists to prevent. So a
// compiler definition with no counterpart in the index is REPORTED, never
// invented, and the edges that needed it are counted as unattached rather than
// quietly dropped. An import that matches nothing must look like a failure, not
// like a repository with no relationships.
package scipimport

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/attrib"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ImportResult is the full report of an import.
//
// It is verbose on purpose. The characteristic failure of this path is silence:
// an index built in a container with different paths, or against a different
// commit, produces zero edges and no error, and is indistinguishable from a
// repository that genuinely has no cross-references. Every number here exists to
// make one of those explanations checkable.
type ImportResult struct {
	// Ingest is the parse-side report: documents seen, matched, unmatched.
	Ingest scip.Stats

	// Edges is what reached the registry, and what was not offered to it
	// because the run already held it at exact (counted in Unchanged).
	Edges registry.UpgradeStats
	// AlreadyProven is the edges of in-memory compiler facts not offered to
	// the writer: the run holds each at exact, which nothing can raise.
	AlreadyProven int

	// SymbolsMatched is compiler definitions joined to an existing indexed
	// symbol. SymbolsUnmatched is those with no counterpart.
	SymbolsMatched   int
	SymbolsUnmatched int

	// UnmatchedSymbols is a bounded sample of unmatched definitions, as
	// "path:line name", in encounter order.
	UnmatchedSymbols []string

	// RelationsUnresolved counts references whose target could not be resolved
	// to a symbol in this repository. Most are genuine — a call into a
	// third-party package GraphLume never indexed — so this is reported rather
	// than treated as an error.
	RelationsUnresolved int

	// Reattributed counts relations whose source the compiler named as a
	// definition this index does not hold, or as the file itself, written as
	// edges from the enclosing indexed definition or from the file's synthetic
	// caller (registry.FileCallerKind).
	Reattributed int
	// Mapped counts reattributed relations stored as high rather than exact:
	// their source was found by mapping, not named by the compiler
	// (provenOnlyIfDirect), whatever engine.edge_correctness says.
	Mapped int
	// Narrowed counts edges whose source the compiler placed in a definition
	// and the index places in a definition written inside that one (a nested
	// function, an arrow bound to a name, a method of a local class): the
	// source is the inner one, as the resolver reads the same line.
	Narrowed int
	// HeaderCalls counts calls written in a definition's header (a Python
	// decorator, default value or annotation) whose source became the scope
	// the definition is written in (registry.HeaderScope).
	HeaderCalls int
	// Repositioned counts edges whose source the compiler's symbol joined to
	// a definition whose lines do not hold the use, replaced by the
	// definition that holds it. Twins counts targets replaced by the
	// same-named definition written in the scope of the use.
	Repositioned int
	Twins        int
	// MatchedByName counts edges stored as high rather than exact because a
	// source or target definition matched no indexed symbol on its line and
	// was joined by its name, unique in the file (provenOnlyIfDirect).
	MatchedByName int

	// FileAnchored counts relations SCIP attributed to a file rather than to an
	// enclosing definition. GraphLume's index has no file-scope symbols, so
	// these have no source node to hang off and are skipped.
	FileAnchored int64

	// ParsedCallSites is how many distinct positions the parser recorded a call
	// at, across the whole run. It is the other half of the CALLS join, and it
	// is reported because a zero here explains a zero in Promote completely: no
	// parser facts means nothing to join against, not a compiler index that
	// disagreed.
	ParsedCallSites int

	// Promote is what the CALLS join did. See scip.PromoteCalls.
	Promote scip.PromoteStats

	// Contradicted is heuristic call edges withdrawn because the compiler
	// resolved the same call, on the same line, to something else.
	Contradicted int

	// Retracted is what an earlier pass of the same producer had written and
	// this one no longer proves.
	Retracted registry.RetractStats

	// InstalledCopies names the packages the repository itself provides that the
	// indexer resolved to an installed copy instead of this checkout.
	InstalledCopies []string

	// Resolutions is what the compiler settled in symbol_references — the
	// column that answers "what does this name refer to", which until now only
	// the heuristic resolver ever wrote. See registry.MarkCompilerResolutions.
	Resolutions registry.CompilerResolutionStats
}

// maxUnmatchedSymbolSamples bounds the retained sample. Enough to see a pattern
// — one wrong directory prefix repeats immediately — without holding a slice
// proportional to a wholly-mismatched index.
const maxUnmatchedSymbolSamples = 20

// Summary renders the result as the few lines that decide whether the import
// worked.
//
// Deliberately NOT Stats.Summary: that one inlines a sample of unmatched
// document paths, which on a real index is twenty lines of Go build-cache
// filenames and buries the numbers underneath them. Samples belong in the
// guidance that explains what to do about them, printed once.
func (r ImportResult) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d document(s), %d matched\n",
		r.Ingest.Tool, r.Ingest.Documents, r.Ingest.DocumentsMatched)
	fmt.Fprintf(&b, "symbols: %d matched, %d with no counterpart in the index\n",
		r.SymbolsMatched, r.SymbolsUnmatched)
	fmt.Fprintf(&b, "edges:   %d new, %d upgraded from heuristic, %d already known\n",
		r.Edges.Inserted, r.Edges.Upgraded, r.Edges.Unchanged)
	fmt.Fprintf(&b, "calls:   %d compiler reference(s) sit on a parsed call line and became "+
		"CALLS at 'exact'\n", r.Promote.Promoted)
	if r.Promote.Ambiguous > 0 {
		fmt.Fprintf(&b, "         %d call(s) left as REFERENCES: the compiler's occurrences "+
			"of that name on the line could not be paired one to one with the calls the "+
			"parser recorded (a method value beside a call, or a call resolved outside the repository)\n",
			r.Promote.Ambiguous)
	}
	if r.Promote.Receivers > 0 {
		fmt.Fprintf(&b, "         %d call line(s) left as REFERENCES: the compiler's target "+
			"there is what a call on that line was written against, not what was called\n",
			r.Promote.Receivers)
	}
	if r.Resolutions.Bound > 0 {
		fmt.Fprintf(&b, "refs:    %d reference(s) were settled by the compiler (%d the resolver "+
			"had found no candidate for, %d it could not choose between, %d it had bound to "+
			"another definition)\n",
			r.Resolutions.Bound, r.Resolutions.FromUnresolved, r.Resolutions.FromAmbiguous,
			r.Resolutions.Corrected)
	}
	if r.Reattributed > 0 {
		fmt.Fprintf(&b, "         %d relation(s) the compiler placed outside any definition the "+
			"index holds were attached to the enclosing definition or to the file's top level\n",
			r.Reattributed)
	}
	if r.Narrowed > 0 {
		fmt.Fprintf(&b, "         %d relation(s) start from a definition written inside the one "+
			"the compiler named (a nested function, a method of a local class)\n", r.Narrowed)
	}
	if r.HeaderCalls > 0 {
		fmt.Fprintf(&b, "         %d call(s) in a decorator, a default value or an annotation "+
			"start from the scope the definition is written in\n", r.HeaderCalls)
	}
	if r.MatchedByName > 0 {
		fmt.Fprintf(&b, "         %d edge(s) stored as high, not exact: a definition at one end "+
			"matched no indexed symbol on its line and was joined by its name\n", r.MatchedByName)
	}
	if r.Promote.NameMismatch > 0 {
		fmt.Fprintf(&b, "         %d call line(s) left as REFERENCES: the compiler's target "+
			"there is not named as any call the parser recorded on that line\n",
			r.Promote.NameMismatch)
	}
	if r.RelationsUnresolved > 0 {
		fmt.Fprintf(&b, "         %d reference(s) point outside the indexed repository\n",
			r.RelationsUnresolved)
	}
	if r.FileAnchored > 0 {
		fmt.Fprintf(&b, "         %d reference(s) the indexer attributed to a file rather than "+
			"a definition were skipped\n", r.FileAnchored)
	}
	return b.String()
}

// MatchRate is the share of the index's documents that reconciled against an
// indexed file. It is the single number that separates "this index describes
// this repository" from "this index describes something else".
//
// Returns 0 when nothing could be verified, which is itself the answer.
func (r ImportResult) MatchRate() float64 {
	if !r.Ingest.PathsVerified || r.Ingest.Documents == 0 {
		return 0
	}
	return float64(r.Ingest.DocumentsMatched) / float64(r.Ingest.Documents)
}

// symbolKey joins the compiler's view to the parser's.
//
// Path, name and start line. Not the FQN, which the two sides construct
// differently by design, and not the range, whose end the two disagree about
// (SCIP records a definition's extent, tree-sitter the declaration node). The
// start line is where both are looking at the same token.
type symbolKey struct {
	path string
	name string
	line int
}

// symbolTable is the repository's indexed symbols, keyed for matching.
type symbolTable struct {
	// byKey is the direct join. A key that several indexed symbols share (one
	// line holding two declarations of a name: a macro expansion, one-line
	// overloads) maps to ambiguousID: picking whichever came last would hand
	// one of them the other's edges at exact, and a SCIP key besides.
	byKey map[symbolKey]int64
	// byPathName resolves a name that matched no exact line, but ONLY when it
	// is unique in its file. Indexers and parsers occasionally disagree by a
	// line on a decorated or annotated declaration; they never disagree about
	// which file a definition is in. Ambiguous names are left out entirely
	// rather than guessed between, because picking one of two overloads is how
	// an "exact" edge ends up pointing at the wrong function. Even unique, it
	// is still a guess (attrib.ByName): the definition on that line may be one
	// the index does not hold, so edges resting on it are not stored as proof.
	byPathName map[string][]int64
}

// ambiguousID marks a byKey entry shared by several symbols. Row ids start at
// 1, so it is never a symbol's.
const ambiguousID int64 = 0

func newSymbolTable(syms []model.Symbol, pathOf map[int64]string) *symbolTable {
	t := &symbolTable{
		byKey:      make(map[symbolKey]int64, len(syms)),
		byPathName: make(map[string][]int64, len(syms)),
	}
	for i := range syms {
		s := &syms[i]
		path, ok := pathOf[s.FileID]
		if !ok || s.Kind == model.KindFile {
			continue
		}
		k := symbolKey{path: path, name: s.Name, line: s.Range.Start.Line}
		if prev, dup := t.byKey[k]; dup && prev != s.ID {
			t.byKey[k] = ambiguousID
		} else {
			t.byKey[k] = s.ID
		}
		pn := path + "\x00" + s.Name
		t.byPathName[pn] = append(t.byPathName[pn], s.ID)
	}
	return t
}

// lookup finds the indexed symbol a compiler definition refers to, and says
// how: attrib.ByLineAndName for the direct join, attrib.ByName for the by-name
// fallback, attrib.NoMatch for none. strict refuses the fallback.
//
// A line shared by several symbols of the name matches nothing, and does not
// fall back either: the same name twice in the file is never unique.
func (t *symbolTable) lookup(path, name string, line int, strict bool) (int64, attrib.Match) {
	if id, ok := t.byKey[symbolKey{path: path, name: name, line: line}]; ok {
		if id == ambiguousID {
			return 0, attrib.NoMatch
		}
		return id, attrib.ByLineAndName
	}
	if strict {
		return 0, attrib.NoMatch
	}
	if ids := t.byPathName[path+"\x00"+name]; len(ids) == 1 {
		return ids[0], attrib.ByName
	}
	return 0, attrib.NoMatch
}

// Importer attaches a pre-built SCIP index to an already-indexed repository.
type Importer struct {
	reg   *registry.Registry
	runID int64
	opts  scip.Options
	proof *Proof

	shared  *SharedTables
	callers map[string]int64
	scope   *MarkScope

	// retractIn limits the retraction of stale edges to these evidence files;
	// nil retracts across the run. See LimitRetraction.
	retractIn map[string]struct{}

	// protect, when set, names the stale edges the pass could not judge; they
	// stand with a note instead of being retracted. See Protect.
	protect registry.Protector

	// unproven, when set, is told every edge the import writes. See Follow.
	unproven *Unproven
}

// Protect makes the import leave standing an edge it did not write again when
// p says the pass could not judge it, marking the edge with the reason, and
// take the mark off an edge it proves again.
func (imp *Importer) Protect(p registry.Protector) { imp.protect = p }

// LimitRetraction makes the import retract stale edges only in files: a
// compiler pass over some files cannot speak for the others. Nil (the
// default) retracts across the run.
func (imp *Importer) LimitRetraction(files []string) {
	if files == nil {
		imp.retractIn = nil
		return
	}
	imp.retractIn = make(map[string]struct{}, len(files))
	for _, f := range files {
		imp.retractIn[f] = struct{}{}
	}
}

// MarkScope is shared by the imports of one pass (ShareMarkScope) so that each
// settles references (registry.MarkCompilerResolutions) only in the files the
// pass has written edges in since the last settlement, rather than over every
// compiler edge of the run each time: on a repository of 144 TypeScript
// projects the whole-run settlement after every import was 36 s of 125.
//
// The answer is the one settling the whole run would give, import for import
// (see registry.MarkCompilerResolutionsIn): the pass's first settlement is of
// the whole run, and after a settlement nothing outside the files written
// since can decide anything new. Files an import wrote before failing stay in
// the scope until a settlement succeeds. The zero value is ready to use; a
// MarkScope must not be shared by imports that run at the same time, or by
// imports with other writes to the run between them.
type MarkScope struct {
	settled bool
	pending map[string]struct{}
}

func (s *MarkScope) touch(file string) {
	if s.pending == nil {
		s.pending = map[string]struct{}{}
	}
	s.pending[file] = struct{}{}
}

// ShareMarkScope makes Import settle references through s. See MarkScope.
func (imp *Importer) ShareMarkScope(s *MarkScope) *Importer {
	imp.scope = s
	return imp
}

// upgradeEdges writes a batch, noting its files in the shared scope first.
func (imp *Importer) upgradeEdges(ctx context.Context, edges []model.Edge) (registry.UpgradeStats, error) {
	if imp.scope != nil {
		for i := range edges {
			imp.scope.touch(edges[i].Evidence.FilePath)
		}
	}
	return imp.reg.UpgradeEdges(ctx, imp.runID, edges)
}

// markResolutions settles the references the compiler's edges decide: over
// the whole run, or, with a shared scope settled before, over the files
// written since.
func (imp *Importer) markResolutions(ctx context.Context) (registry.CompilerResolutionStats, error) {
	s := imp.scope
	if s == nil {
		return imp.reg.MarkCompilerResolutions(ctx, imp.runID)
	}
	var (
		st  registry.CompilerResolutionStats
		err error
	)
	if s.settled {
		files := make([]string, 0, len(s.pending))
		for f := range s.pending {
			files = append(files, f)
		}
		sort.Strings(files)
		st, err = imp.reg.MarkCompilerResolutionsIn(ctx, imp.runID, files)
	} else {
		st, err = imp.reg.MarkCompilerResolutions(ctx, imp.runID)
	}
	if err != nil {
		return st, err
	}
	s.settled, s.pending = true, nil
	return st, nil
}

// Collect makes Import record into p which files the index covers and where it
// resolved a name outside the repository. See Proof for what that is for, and
// why an index the user supplied must not be collected.
func (imp *Importer) Collect(p *Proof) *Importer {
	imp.proof = p
	return imp
}

// NewImporter returns an Importer targeting one committed run.
//
// opts.KnownPaths is filled in from the registry if the caller left it nil,
// because an import that skips path verification cannot report whether it
// matched anything — and that report is the only defence against the silent
// failure this path is prone to.
func NewImporter(reg *registry.Registry, runID int64, opts scip.Options) *Importer {
	return &Importer{reg: reg, runID: runID, opts: opts}
}

// indexedText reads a file's text from the run, so an ingest can turn UTF-16
// columns into the byte columns the parser's references use (scip.Options.Text).
// It is the index's own copy, never the disk's. A read that fails is no text:
// those columns stay in the indexer's units, as every import kept them before.
//
// Only the pass that keeps a column asks for it (see runMode.ingest): the
// read joins the FTS table and decompresses the file, and doing that in a pass
// that throws every column away would read each file's text twice per import.
func (imp *Importer) indexedText(ctx context.Context) func(string) (string, bool) {
	return func(path string) (string, bool) {
		text, ok, err := imp.reg.FileText(ctx, imp.runID, path)
		return text, ok && err == nil
	}
}

// Import reads the .scip file at path and writes its facts into the run.
//
// TWO PASSES OVER THE FILE, and the reason is structural rather than lazy: a
// reference in one document points at a definition in another, so no edge can
// be resolved until every document's definitions have been seen. The
// alternative — holding every document's relations in memory — would undo the
// streaming design that bounds Ingest's memory by the largest single document.
// Reading the file twice is the cheaper resource to spend.
func (imp *Importer) Import(ctx context.Context, path string) (ImportResult, error) {
	return imp.run(ctx, runMode{
		label:   "scip import",
		promote: true,
		proof:   imp.proof,
		ingest: func(ctx context.Context, known []string, columns bool, emit scip.EmitFunc) (scip.Stats, error) {
			opts := imp.opts
			if opts.KnownPaths == nil {
				opts.KnownPaths = known
			}
			if !columns {
				opts.Text = nil
			} else if opts.Text == nil {
				opts.Text = imp.indexedText(ctx)
			}
			opts.KeepSites = imp.proof != nil
			return scip.New(opts).IngestFile(ctx, path, emit)
		},
	})
}

// runMode is what differs between landing a SCIP file and landing facts that
// are already in memory.
type runMode struct {
	label string
	// promote joins compiler references to the parser's call lines. Facts that
	// already say whether a use is a call do not need it.
	promote bool
	// strict refuses the by-name fallback when matching a definition to an
	// indexed symbol: a definition must match on path, name AND line.
	strict bool
	// detail, when set, is the evidence detail this run writes; edges an
	// earlier run wrote under it and this one did not are retracted.
	detail string
	// sites are every call the compiler resolved in the files it checked, so
	// that a heuristic edge the compiler contradicts can be withdrawn. Used
	// with language: the language of the files the sites describe.
	sites    []CallSite
	language string
	// proof, when set, collects coverage and out-of-repository sites.
	proof *Proof
	// restore, when set, limits the run to the edges Restore describes.
	restore *RestoreSpec
	// ingest streams the facts, given the repository's indexed paths. columns
	// says whether the pass keeps any column: when it does not, nothing is read
	// to convert one, and the Stats' column counts mean nothing.
	ingest func(ctx context.Context, known []string, columns bool, emit scip.EmitFunc) (scip.Stats, error)
}

// ImportFacts lands compiler facts that are already in memory, through the
// same reconciliation, validation and writer a SCIP file goes through.
//
// It is the second producer of exact edges and deliberately not a second
// writer: the facts are shaped as scip.FileFacts, so every edge is built by
// scip.Relation.Edge (confidence=exact, source=compiler, validated), matched to
// indexed symbols by path, name and line, and written by Registry.UpgradeEdges.
// Nothing is written to a temporary file because nothing needs to be: the SCIP
// route exists to carry facts between processes, and here there is one.
//
// The facts must already say whether each use is a call (their relation kind
// is final), so the parser's call lines are not consulted. Every edge the run
// wrote under detail by an earlier pass and this one did not is retracted, so
// an incremental index followed by resolve leaves no stale exact edge.
func (imp *Importer) ImportFacts(ctx context.Context, files []scip.FileFacts, sites []CallSite, tool scip.Tool, detail string) (ImportResult, error) {
	return imp.run(ctx, runMode{
		label:    "compiler facts",
		strict:   true,
		detail:   detail,
		sites:    sites,
		language: "go",
		ingest: func(ctx context.Context, _ []string, _ bool, emit scip.EmitFunc) (scip.Stats, error) {
			st := scip.Stats{Tool: tool, PathsVerified: true}
			for i := range files {
				st.Documents++
				st.DocumentsMatched++
				if err := emit(ctx, &files[i]); err != nil {
					return st, err
				}
			}
			return st, nil
		},
	})
}

// RestoreSpec says which documents of a cached index may be trusted again after
// an incremental refresh replaced some files.
type RestoreSpec struct {
	// Fresh reports whether the document for path still describes the file as it
	// is now: the file's content is what the index was built from. A document
	// that is not fresh has moved positions and is never the evidence of an edge.
	Fresh func(path string) bool
	// All writes the proven edges of every fresh document, whatever file they
	// lead to: after a rebuild, which starts from none. With it a Proof is
	// collected too (Importer.Collect), over the fresh documents.
	All bool
}

// Restore re-imports the index at path for the one purpose of putting back the
// proven edges a file replacement deleted, and writes nothing else.
//
// WHY IT IS NOT Import. Replacing a changed file deletes its symbols, and every
// edge into them goes with them, including the compiler-proven edges from files
// that did not change. Running the whole index again would also be correct, but
// it would write every edge of the project to learn that most are there. Here
// an edge is written only when its source sits in a document that is still
// fresh and its target is a definition in a document that is not: the edges the
// replacement could have removed.
//
// The definitions of a stale document are still read, for one reason. They are
// the targets. Each is matched to the file's current symbols as an import
// matches any definition (path, name and line, else the name when it is unique
// in the file), so a function that moved down a few lines is found and one that
// was deleted matches nothing: the edge is left as the heuristic resolver
// bound it. A target found by its name rather than its line is put back at
// high, not exact (ImportResult.MatchedByName). No other fact of a stale document is used: not its references (the
// positions have moved), not its relationships.
//
// Nothing here is collected into a Proof: coverage rows belong to the pass that
// ran the indexer, and a replaced file already lost its row with the file. A
// rebuild lost them all, so spec.All collects.
func (imp *Importer) Restore(ctx context.Context, path string, spec RestoreSpec) (ImportResult, error) {
	var proof *Proof
	if spec.All {
		proof = imp.proof
	}
	return imp.run(ctx, runMode{
		proof:   proof,
		label:   "scip restore",
		promote: true,
		restore: &spec,
		ingest: func(ctx context.Context, known []string, columns bool, emit scip.EmitFunc) (scip.Stats, error) {
			opts := imp.opts
			if opts.KnownPaths == nil {
				opts.KnownPaths = known
			}
			if !columns {
				opts.Text = nil
			} else if opts.Text == nil {
				opts.Text = imp.indexedText(ctx)
			}
			opts.KeepSites = proof != nil
			return scip.New(opts).IngestFile(ctx, path, emit)
		},
	})
}

// tables is what an import reads about the repository's own index before it
// touches the compiler's: every indexed path, the symbols keyed for matching
// and the parser's call sites. None of it changes while indexes are imported
// (an import writes edges and marks references, never symbols or the parser's
// references), so several imports of one run can read it once.
type tables struct {
	// fileIDs and spans are what attributes a compiler relation whose source is
	// not an indexed definition: the file it is in, and where each indexed
	// definition of that file starts and ends.
	fileIDs map[string]int64
	spans   map[string][]registry.EnclosingSymbol
	// headers are the calls the parser recorded in a definition's header, by
	// file and line (headerCall).
	headers map[string]map[int][]headerCall
	known   []string
	table   *symbolTable
	calls   *scip.CallSiteSet
	nameOf  map[int64]string
	kindOf  map[int64]model.EntityKind
	symbols int
}

// headerCall is one call the parser recorded in a definition's header: where
// its callee expression starts, the name called, and which part of the header.
type headerCall struct {
	col  int
	name string
	part model.HeaderPart
}

// enclosingDef finds the innermost indexed definition of path that holds the
// position, as the resolver does and by the same rule (registry.EnclosingAt
// over the file's symbols in registry.FileSymbols order), so the two agree on
// the caller of a line.
func (t *tables) enclosingDef(path string, line, col int) (int64, bool) {
	return registry.EnclosingAt(t.spans[path], line, col)
}

// anyBetween reports whether one of lines lies below the first line of the
// indexed definition id of path, down to line.
func (t *tables) anyBetween(path string, id int64, line int, lines []int) bool {
	if len(lines) == 0 {
		return false
	}
	for _, s := range t.spans[path] {
		if s.ID == id {
			return slices.ContainsFunc(lines, func(l int) bool { return l > s.StartLine && l <= line })
		}
	}
	return true
}

// holdsUses reports whether an occurrence in a definition of kind k, outside
// every reference the parser recorded, is a use made by that definition. A
// namespace holds imports as well. scip-clang writes a member's declaration in
// a class body as a reference to its definition, so of a C++ class's own lines
// only the parser's references are uses.
func holdsUses(k model.EntityKind, tool string) bool {
	switch k {
	case model.KindFunction, model.KindMethod:
		return true
	case model.KindClass, model.KindInterface, model.KindField, model.KindConstant, model.KindVariable:
		return tool != "scip-clang"
	}
	return false
}

// headerPart says whether the call of name the compiler resolved at the
// position is one the parser recorded in a definition's header. The parser's
// column is where the callee expression starts, at or before the name the
// compiler resolved (`fastapi.Depends` starts at `fastapi`), so of the calls
// of that name on the line the nearest one at or before the position answers;
// calls of the name that are not in a header are among them, and answer none.
func (t *tables) headerPart(path string, line, col int, name string) model.HeaderPart {
	in := t.headers[path][line]
	if len(in) == 0 || t.calls == nil {
		return model.HeaderNone
	}
	at, found := -1, false
	for _, c := range t.calls.CallColumns(path, line, name) {
		if c <= col && c >= at {
			at, found = c, true
		}
	}
	if !found {
		return model.HeaderNone
	}
	for _, h := range in {
		if h.col == at && h.name == name {
			return h.part
		}
	}
	return model.HeaderNone
}

// SharedTables lets the importers of one run read the repository's tables once.
// The zero value is ready; share one between Importers with ShareTables, and do
// not share it across runs or across a write of symbols.
type SharedTables struct{ t *tables }

// ShareTables makes this importer read, and fill, the shared tables.
func (imp *Importer) ShareTables(s *SharedTables) *Importer {
	imp.shared = s
	return imp
}

func (imp *Importer) loadTables(ctx context.Context, mode runMode) (*tables, error) {
	if imp.shared != nil && imp.shared.t != nil && (imp.shared.t.calls != nil || !mode.promote) {
		return imp.shared.t, nil
	}
	files, err := imp.reg.Files(ctx, imp.runID)
	if err != nil {
		return nil, fmt.Errorf(mode.label+": read indexed files: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf(mode.label+": run %d has no indexed files; "+
			"run 'graphlume index' before importing", imp.runID)
	}
	pathOf := make(map[int64]string, len(files))
	known := make([]string, 0, len(files))
	for _, f := range files {
		pathOf[f.ID] = f.Path
		known = append(known, f.Path)
	}

	syms, err := imp.reg.Symbols(ctx, imp.runID)
	if err != nil {
		return nil, fmt.Errorf(mode.label+": read indexed symbols: %w", err)
	}
	tb := &tables{known: known, table: newSymbolTable(syms, pathOf), symbols: len(syms),
		fileIDs: make(map[string]int64, len(files)), spans: make(map[string][]registry.EnclosingSymbol, len(files))}
	for _, f := range files {
		tb.fileIDs[f.Path] = f.ID
	}
	for i := range syms {
		if syms[i].Kind == model.KindFile {
			continue
		}
		path := pathOf[syms[i].FileID]
		tb.spans[path] = append(tb.spans[path], registry.EnclosingSymbol{
			ID: syms[i].ID, Name: syms[i].Name, FQN: syms[i].FQN, Kind: string(syms[i].Kind),
			StartLine: syms[i].Range.Start.Line, StartCol: syms[i].Range.Start.Col,
			EndLine: syms[i].Range.End.Line, EndCol: syms[i].Range.End.Col})
	}
	for _, sp := range tb.spans {
		registry.SortEnclosing(sp)
	}

	// The parser's half of the CALLS join, read once for the whole import.
	// Loaded here rather than queried per occurrence because an import touches
	// hundreds of thousands of them; see scip.CallSiteSet.
	if mode.promote {
		sites, err := imp.reg.ParsedCallSites(ctx, imp.runID)
		if err != nil {
			return nil, fmt.Errorf(mode.label+": read parsed call sites: %w", err)
		}
		tb.calls = scip.NewCallSiteSet(len(sites))
		for _, cs := range sites {
			tb.calls.AddAt(cs.Path, cs.Line, cs.Col, cs.Name, cs.Receiver)
			if cs.Bare {
				tb.calls.AddBare(cs.Path, cs.Line, cs.Col, cs.Name)
			}
			if cs.Header == model.HeaderNone {
				continue
			}
			if tb.headers == nil {
				tb.headers = map[string]map[int][]headerCall{}
			}
			if tb.headers[cs.Path] == nil {
				tb.headers[cs.Path] = map[int][]headerCall{}
			}
			tb.headers[cs.Path][cs.Line] = append(tb.headers[cs.Path][cs.Line],
				headerCall{col: cs.Col, name: cs.Name, part: cs.Header})
		}
	}

	// GraphLume's own name for every indexed symbol, so the promotion can check
	// that the compiler's target on a call line is named as the call the parser
	// recorded. Built from syms, which is already in memory.
	tb.nameOf = make(map[int64]string, len(syms))
	tb.kindOf = make(map[int64]model.EntityKind, len(syms))
	for i := range syms {
		tb.nameOf[syms[i].ID] = syms[i].Name
		tb.kindOf[syms[i].ID] = syms[i].Kind
	}
	if imp.shared != nil {
		imp.shared.t = tb
	}
	return tb, nil
}

func (imp *Importer) run(ctx context.Context, mode runMode) (res ImportResult, err error) {
	checked := map[string]bool{}
	defer func() { imp.unproven.ended(checked, err) }()

	tb, err := imp.loadTables(ctx, mode)
	if err != nil {
		return res, err
	}
	known, table, calls, nameOf, kindOf := tb.known, tb.table, tb.calls, tb.nameOf, tb.kindOf
	if calls != nil {
		res.ParsedCallSites = calls.Len()
	}

	// Pass 1: join compiler definitions to indexed symbols. It reads lines, not
	// columns, so it asks for no text to convert them (runMode.ingest).
	fqnToID := make(map[string]int64, tb.symbols)
	// A compiler symbol string that two files of the repository both define
	// (see sharedSymbols). The importer used to keep whichever came last, so a
	// reference to the type in one project became an exact edge to the
	// same-named type in a sibling project.
	shared := sharedSymbols{}
	// The definitions joined by name alone (symbolTable.lookup): an edge with
	// one of them as an endpoint is the index's guess at what the compiler
	// meant, and is stored as such (provenOnlyIfDirect).
	byName := map[string]struct{}{}
	// Of those, the members joined to a member of another type (ownerDiffers):
	// no inheritance relation is about them.
	strangers := map[string]struct{}{}
	// The symbols joined directly, and by file the lines of the functions and
	// types the compiler defines and the index holds no symbol for: what says
	// whether the definition around a use is the compiler's too (enclosedBy).
	direct := map[int64]struct{}{}
	unheld := map[string][]int{}
	// Restore only: the definitions of documents that are no longer fresh, which
	// are the targets whose incoming edges may have been deleted.
	var restoreDst map[int64]struct{}
	if mode.restore != nil && !mode.restore.All {
		restoreDst = map[int64]struct{}{}
	}
	// Every definition the index makes, matched to the repository's symbols or
	// not: an occurrence resolved to one is a use of repository code.
	// Mapped to where it is defined and what it is.
	definedAll := map[string]definition{}
	// The packages the index's occurrences name, and those its documents define.
	seenPkgs, definedPkgs := map[string]struct{}{}, map[string]struct{}{}
	// A stale document's lines have moved: join its definitions through the
	// stable keys recorded when a document for the file was last fresh.
	var keyed map[string]int64
	if mode.restore != nil {
		if keyed, err = imp.reg.SCIPKeyLookup(ctx, imp.runID); err != nil {
			return res, err
		}
	}
	var record []registry.SCIPKey
	headers := headerJoin{text: imp.indexedText(ctx)}
	st, err := mode.ingest(ctx, known, false, func(_ context.Context, f *scip.FileFacts) error {
		checked[f.Path] = true
		if mode.proof != nil {
			if mode.restore == nil || mode.restore.Fresh(f.Path) {
				mode.proof.cover(f.Path, f.Tool.Name, f.Packages)
			} else {
				mode.proof.owns(f.Packages)
			}
			for _, pk := range f.Packages {
				definedPkgs[normalizePackage(pk)] = struct{}{}
			}
			for i := range f.Sites {
				if pk := f.Sites[i].Package; pk != "" {
					seenPkgs[normalizePackage(pk)] = struct{}{}
				}
			}
		}
		for i := range f.Symbols {
			s := &f.Symbols[i]
			if s.Kind != model.KindFile && mode.proof != nil {
				definedAll[s.FQN] = definition{path: f.Path, kind: s.Kind}
			}
			if s.Kind == model.KindFile {
				// The file-scope anchor. It has no counterpart in an index
				// whose symbols all come from declarations, and NewWriter
				// refuses to add one to a committed run, so relations rooted
				// here cannot be attached. Counted below via Stats.FileAnchored
				// rather than silently discarded.
				continue
			}
			// A document-scoped symbol (a variable, a parameter, a function written
			// inside another) joins on its exact line only: it shares its name with
			// whatever the file declares at its top level, and the by-name fallback
			// would give `const match = ...` inside a function the identity of the
			// function `match` beside it, so that a call of the local became an exact
			// edge to the function.
			stale := mode.restore != nil && !mode.restore.Fresh(f.Path)
			var id int64
			how := attrib.NoMatch
			if stale {
				if kid, ok := keyed[s.FQN]; ok {
					id, how = kid, attrib.BySymbol
				}
			}
			if how == attrib.NoMatch {
				// A field of the built-in Go check joins on its line only too: a
				// file's test tables name fields after its functions and types.
				strict := mode.strict || isLocalFQN(s.FQN) || mode.detail != "" && s.Kind == model.KindField
				id, how = table.lookup(f.Path, s.Name, s.Range.Start.Line, strict)
				if !how.Direct() && !strict && !stale {
					if hid, ok := headers.named(tb, f.Path, s.Name, s.Range.Start.Line); ok {
						id, how = hid, attrib.ByHeader
					}
				}
			}
			if how == attrib.NoMatch {
				if s.Kind == model.KindFunction || s.Kind == model.KindMethod || s.Kind == model.KindClass {
					unheld[f.Path] = append(unheld[f.Path], s.Range.Start.Line)
				}
				res.SymbolsUnmatched++
				if len(res.UnmatchedSymbols) < maxUnmatchedSymbolSamples {
					res.UnmatchedSymbols = append(res.UnmatchedSymbols,
						fmt.Sprintf("%s:%d %s", f.Path, s.Range.Start.Line, s.Name))
				}
				continue
			}
			res.SymbolsMatched++
			shared.note(s.FQN, id, f.Path, fqnToID)
			fqnToID[s.FQN] = id
			if how.Direct() {
				direct[id] = struct{}{}
			} else {
				byName[s.FQN] = struct{}{}
				for _, sp := range tb.spans[f.Path] {
					if sp.ID == id && ownerDiffers(s.FQN, sp.FQN) {
						strangers[s.FQN] = struct{}{}
						break
					}
				}
			}
			// Only an exact line join of a fresh document is a fact worth
			// keeping; the by-name fallback is a guess.
			if !stale && !isLocalFQN(s.FQN) && (how == attrib.ByLineAndName || how == attrib.ByHeader) {
				record = append(record, registry.SCIPKey{Symbol: s.FQN, SymbolID: id})
			}
			if restoreDst != nil && !mode.restore.Fresh(f.Path) {
				restoreDst[id] = struct{}{}
			}
			if mode.proof != nil {
				mode.proof.matchedSymbol(id)
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	res.Ingest = st
	res.FileAnchored = st.FileAnchored
	if err := imp.reg.RecordSCIPKeys(ctx, imp.runID, record); err != nil {
		return res, err
	}

	// A package the repository provides, which an occurrence names although no
	// document of the index defines it, is an installed copy of the repository's
	// own library: the indexer resolved `import click` to site-packages, and that
	// copy may be another version than this checkout (the installed click 8.1.8
	// has no Option.process_value, which the checkout overrides). What the
	// compiler says about such a position describes that copy, so it is neither
	// a proof that the call is outside the repository nor one that it is inside.
	if mode.proof != nil {
		for pk := range seenPkgs {
			if _, defined := definedPkgs[pk]; !defined && mode.proof.provided(pk) {
				res.InstalledCopies = append(res.InstalledCopies, pk)
			}
		}
		sort.Strings(res.InstalledCopies)
		mode.proof.setInstalled(res.InstalledCopies)
	}

	if res.SymbolsMatched == 0 && st.DocumentsMatched > 0 {
		// The files are this repository's, so the index is not from another
		// commit: they define only what GraphLume keeps no symbol for (locals,
		// unexported constants, re-exports), and there is nothing to join.
		return res, fmt.Errorf(mode.label+": nothing to import: its %d definition(s) are all in the %d "+
			"file(s) of this repository it covers, and none of them is a symbol GraphLume indexes "+
			"(they are locals, constants or re-exports)", res.SymbolsUnmatched, st.DocumentsMatched)
	}
	if res.SymbolsMatched == 0 && st.Documents == 0 {
		// An empty index is the indexer failing to load the project, most
		// often because its dependencies are not installed; blaming another
		// commit sent people looking in the wrong place.
		return res, fmt.Errorf("%s: the index is empty (no documents): the indexer did not load the "+
			"project. Install the project's dependencies with its own tool (npm install, pip install, go mod "+
			"download, ...) in that directory, then resolve again", mode.label)
	}
	if res.SymbolsMatched == 0 {
		return res, fmt.Errorf(mode.label+": none of the index's %d definition(s) matched a symbol "+
			"in this repository — the index was probably built from a different commit or with "+
			"different paths (%s)", res.SymbolsUnmatched, st.Summary())
	}

	// Pass 2: resolve relations against the completed table and write edges.
	twins := shared.twins()
	shared.settle(fqnToID)
	var pending []model.Edge

	var written map[registry.EdgeKey]struct{}
	// In-memory compiler facts are landed after every edit, and say of nearly
	// every edge what the run already holds at exact. Such an edge is not
	// offered to the writer, which would leave it as it is (see
	// registry.ExactEdgeKeys): offering them all was 111,000 rows staged for
	// a one-file edit on a repository of 800 Go files.
	var proven map[registry.EdgeKey]struct{}
	if mode.detail != "" {
		written = make(map[registry.EdgeKey]struct{}, 1<<16)
		if proven, err = imp.reg.ExactEdgeKeys(ctx, imp.runID); err != nil {
			return res, err
		}
	}
	st2, err := mode.ingest(ctx, known, true, func(ctx context.Context, f *scip.FileFacts) error {
		if mode.restore != nil && !mode.restore.Fresh(f.Path) {
			// Its positions describe an earlier version of the file.
			return nil
		}
		// Drop symbols that found no counterpart BEFORE resolving. FileFacts
		// resolves intra-file relations through LocalIDs, which reads the ids
		// on these very structs — and an unmatched symbol still carries its
		// negative placeholder. Leaving it in would produce an edge pointing at
		// a row id that does not exist. Removing it instead routes its
		// relations to the unresolved list, which is where they belong and
		// where they are already counted.
		kept := f.Symbols[:0]
		for i := range f.Symbols {
			s := f.Symbols[i]
			if s.Kind == model.KindFile {
				continue
			}
			id, ok := fqnToID[s.FQN]
			if own, dup := shared.own(s.FQN, f.Path); dup {
				id, ok = own, true
			}
			if !ok {
				continue
			}
			s.ID = id
			kept = append(kept, s)
		}
		f.Symbols = kept
		lookup := func(fqn string) (int64, bool) {
			if id, ok := shared.nearest(fqn, f.Path); ok {
				return id, true
			}
			if shared.has(fqn) {
				return 0, false
			}
			id, ok := fqnToID[fqn]
			return id, ok
		}

		if mode.proof != nil {
			for _, site := range f.Sites {
				_, matched := fqnToID[site.DstFQN]
				matched = matched || shared.has(site.DstFQN)
				d, defined := definedAll[site.DstFQN]
				mode.proof.site(f.Path, site, siteTarget{matched: matched, defined: defined, defPath: d.path, kind: d.kind})
			}
		}
		if len(strangers) > 0 {
			stands := f.Relations[:0]
			for _, r := range f.Relations {
				_, src := strangers[r.SrcFQN]
				_, dst := strangers[r.DstFQN]
				if r.Kind != model.EdgeImplements || !src && !dst {
					stands = append(stands, r)
				}
			}
			f.Relations = stands
		}
		edges, from, unresolved, err := f.RelationEdges(lookup)
		if err != nil {
			return fmt.Errorf("resolve edges for %s: %w", f.Path, err)
		}
		// Relation.Edge stamps every edge exact; one whose source or target was
		// matched by name alone is not proven to connect these two symbols.
		for i := range edges {
			_, srcGuess := byName[from[i].SrcFQN]
			_, dstGuess := byName[from[i].DstFQN]
			if !srcGuess && !dstGuess {
				continue
			}
			if c := provenOnlyIfDirect(edges[i].Confidence, attrib.ByName); c != edges[i].Confidence {
				edges[i].Confidence = c
				res.MatchedByName++
			}
		}
		if !mode.strict && len(unresolved) > 0 {
			// A relation the compiler placed in a definition this index does not
			// hold (an arrow function in a describe() callback, a function nested
			// where the parser records no symbol) or in no definition at all (the
			// file anchor) is attributed the way the resolver attributes a
			// reference: to the innermost indexed definition whose lines hold it,
			// else to the file's own code. What counts as outside is the index's
			// view, not the compiler's, so the two producers agree on a line.
			local := f.LocalIDs()
			known := func(fqn string) (int64, bool) {
				if id, ok := local[fqn]; ok {
					return id, true
				}
				return lookup(fqn)
			}
			var refLines map[int]struct{}
			rest := unresolved[:0]
			for _, r := range unresolved {
				_, srcOK := known(r.SrcFQN)
				dst, dstOK := known(r.DstFQN)
				if srcOK || !dstOK || r.Kind == model.EdgeImports {
					rest = append(rest, r)
					continue
				}
				src, encl := tb.enclosingDef(f.Path, r.Evidence.Range.Start.Line, r.Evidence.Range.Start.Col)
				// Only a position the parser also recorded a reference at. An
				// import, an `export { x } from` and a declaration's own name are
				// occurrences to the compiler and are not uses written in code,
				// and a top level that "references" everything it imports would
				// make every unused import look used. An indexer that records no
				// extents places every use outside any definition, those the
				// others place in one as well; a use inside a definition is then
				// taken without the parser's word for it.
				if refLines == nil {
					lines, err := imp.reg.ReferenceLines(ctx, tb.fileIDs[f.Path])
					if err != nil {
						return err
					}
					refLines = lines
				}
				if _, ok := refLines[r.Evidence.Range.Start.Line]; !ok && (!f.NoExtents || !encl || !holdsUses(kindOf[src], f.Tool.Name)) {
					rest = append(rest, r)
					continue
				}
				ok := encl
				if !ok {
					id, err := imp.fileCaller(ctx, tb, f.Path)
					if err != nil {
						return err
					}
					src, ok = id, id != 0
				}
				if !ok {
					rest = append(rest, r)
					continue
				}
				e, err := r.Edge(src, dst)
				if err != nil {
					return err
				}
				// The compiler named a source this index does not hold; the
				// edge is attached to the enclosing definition or the file. The
				// target is the compiler's, the source is a mapping.
				how := attrib.ByEnclosing
				if !encl {
					how = attrib.ByFileAnchor
				} else if _, ok := direct[src]; ok && f.NoExtents && !tb.anyBetween(f.Path, src, r.Evidence.Range.Start.Line, unheld[f.Path]) {
					// The compiler placed it nowhere because its indexer records
					// no extents, not because the place is one the index lacks:
					// the definition around it is the compiler's own.
					how = attrib.ByExtent
				}
				if _, guess := byName[r.DstFQN]; guess {
					how = attrib.ByName
				}
				if c := provenOnlyIfDirect(e.Confidence, how); c != e.Confidence {
					e.Confidence = c
					res.Mapped++
				}
				edges = append(edges, e)
				res.Reattributed++
			}
			unresolved = rest
		}
		res.RelationsUnresolved += len(unresolved)

		// Promote per file, before the batch, and that is not an optimisation:
		// the unambiguity test is "how many distinct targets did the compiler
		// put on THIS line of THIS file", so it must see one file's edges
		// whole and nothing else. Running it over the flush batch would let a
		// second file's line N make the first file's line N look ambiguous.
		if mode.promote {
			ps, err := scip.PromoteCalls(f.Path, edges, nameOf, calls)
			if err != nil {
				return err
			}
			res.Promote.Add(ps)
			scip.InstantiateTypes(edges, func(id int64) model.EntityKind { return kindOf[id] })
			// After promotion, which decides what is a call, and before anything
			// reads an edge's source.
			if err := imp.placeSources(ctx, tb, f.Path, edges, twins, &res); err != nil {
				return err
			}
			if edges, err = imp.settleSupertypes(ctx, tb, f.Path, edges); err != nil {
				return err
			}
		} else {
			// Facts whose relation kinds are final (go/types) skip promotion,
			// but a call the compiler places in the function around a literal
			// the index holds as a definition of its own (a route's inline
			// handler, which an analyser gives columns) is that definition's,
			// as the resolver says: one call, one caller.
			narrowSources(tb, f.Path, edges, &res)
		}
		if restoreDst != nil {
			// After promotion, which has to see the line's edges whole: keep the
			// ones into a definition of a stale document, and no others.
			kept := edges[:0]
			for _, e := range edges {
				if _, ok := restoreDst[e.DstID]; ok {
					kept = append(kept, e)
				}
			}
			edges = kept
		}
		if written != nil {
			offered := edges[:0]
			for i := range edges {
				e := &edges[i]
				k := registry.EdgeKey{Src: e.SrcID, Dst: e.DstID, Kind: string(e.Kind),
					File: e.Evidence.FilePath, Line: e.Evidence.Range.Start.Line}
				written[k] = struct{}{}
				if _, ok := proven[k]; ok {
					res.Edges.Unchanged++
					res.AlreadyProven++
					continue
				}
				offered = append(offered, *e)
			}
			edges = offered
		}

		imp.unproven.wrote(edges)
		pending = append(pending, edges...)

		if len(pending) >= edgeFlushBatch {
			st, err := imp.upgradeEdges(ctx, pending)
			if err != nil {
				return err
			}
			addUpgrade(&res.Edges, st)
			pending = pending[:0]
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	// The columns were converted, or not, in this pass.
	res.Ingest.ColumnsConverted, res.Ingest.ColumnsUnconverted = st2.ColumnsConverted, st2.ColumnsUnconverted

	if len(pending) > 0 {
		st, err := imp.upgradeEdges(ctx, pending)
		if err != nil {
			return res, err
		}
		addUpgrade(&res.Edges, st)
	}

	if written != nil {
		var touched func(string)
		if imp.scope != nil {
			touched = imp.scope.touch
		}
		rs, err := imp.reg.RetractStaleProtected(ctx, imp.runID, mode.detail, written, imp.retractIn, touched, imp.protect)
		if err != nil {
			return res, err
		}
		res.Retracted = rs
	}

	if len(mode.sites) > 0 {
		n, err := imp.withdrawContradicted(ctx, mode, fqnToID, checked)
		if err != nil {
			return res, err
		}
		res.Contradicted = n
		if err := imp.recordExternalSites(ctx, mode, tb, checked); err != nil {
			return res, err
		}
	}

	// Last, and only once every edge is on disk: the reference-level join reads
	// the edges table, so running it per document would settle a reference
	// against a partial view and then never revisit it.
	marked, err := imp.markResolutions(ctx)
	if err != nil {
		return res, err
	}
	res.Resolutions = marked

	sort.Strings(res.UnmatchedSymbols)
	return res, nil
}

// placeSources settles which symbol each edge of one file starts from, where
// the compiler's extents and the index's definitions divide the file
// differently. It changes the source only; the target, the kind and the
// confidence are what the import made them.
//
// NARROWING. A compiler index records an extent for the definitions it can
// name from outside the file. scip-typescript gives none to a function
// declared inside another, an arrow bound to a local `const`, or a method of a
// class declared in a function, so a call written in one of those arrives
// placed in the outer function. The index holds the inner definition, the
// resolver attributes the same line to it, and the two edges for one call
// (outer at exact, inner at high) used to sit side by side. The source becomes
// the innermost indexed definition written inside the one the compiler named
// (registry.NestedIn). The compiler's own placement is not contradicted: the
// inner definition is inside it. An anonymous callback has no symbol and stays
// with the definition around it.
//
// HEADERS. scip-python's extent of a function starts at its first decorator,
// so `@app.get("/items")` and `= Depends(get_db)` arrive placed in the
// function they are written on. Python runs both where the `def` statement
// is. A call the parser recorded in a header starts from the scope the
// definition is written in (registry.HeaderScope), or from the file's own
// code. Only calls move: a type named in a signature is still the function's.
//
// Neither is a guess about what the compiler meant, which is what lowers a
// mapped edge to high (provenOnlyIfDirect): the compiler proved which
// definition is called at this position, placed the position in a definition
// this index matched, and the parser read where in that definition it is
// written. An edge that was exact stays exact; one already stored lower
// stays lower.
//
// POSITION, NOT NAME. A compiler names two definitions of one file alike when
// their qualified names are alike: two test functions `index`, each with a
// nested `generate`; two `#[cfg]` twins `imp`. The import joins a symbol
// string to one indexed definition, so every use placed in, or bound to,
// either twin arrived at the last. A source whose lines do not hold the use
// is replaced by the definition that does hold it, and a target that has
// twins by the twin written in the scope the use is in (registry.TwinInScope).
// narrowSources moves the source of a call to the innermost written
// definition inside the compiler's source that holds it (registry.NestedIn),
// the NESTED rule of placeSources alone.
func narrowSources(tb *tables, path string, edges []model.Edge, res *ImportResult) {
	syms := tb.spans[path]
	if len(syms) == 0 {
		return
	}
	for i := range edges {
		e := &edges[i]
		if (e.Kind != model.EdgeCalls && e.Kind != model.EdgeInstantiates) || e.Evidence.FilePath != path {
			continue
		}
		if inner, ok := registry.NestedIn(syms, e.SrcID, e.Evidence.Range.Start.Line, e.Evidence.Range.Start.Col); ok {
			e.SrcID = inner
			res.Narrowed++
		}
	}
}

func (imp *Importer) placeSources(ctx context.Context, tb *tables, path string, edges []model.Edge, twins map[int64][]int64, res *ImportResult) error {
	syms := tb.spans[path]
	if len(syms) == 0 {
		return nil
	}
	for i := range edges {
		e := &edges[i]
		if e.Kind == model.EdgeImports || e.Evidence.FilePath != path {
			continue
		}
		line, col := e.Evidence.Range.Start.Line, e.Evidence.Range.Start.Col
		if group := twins[e.DstID]; len(group) > 1 {
			if dst, ok := registry.TwinInScope(syms, group, line, col); ok && dst != e.DstID {
				e.DstID = dst
				res.Twins++
			}
		}
		if e.Kind == model.EdgeCalls || e.Kind == model.EdgeInstantiates {
			if part := tb.headerPart(path, line, col, tb.nameOf[e.DstID]); part != model.HeaderNone {
				src, ok := registry.HeaderScope(syms, line, col, part)
				if !ok {
					id, err := imp.fileCaller(ctx, tb, path)
					if err != nil {
						return err
					}
					src, ok = id, id != 0
				}
				if ok && src != e.SrcID {
					e.SrcID = src
					res.HeaderCalls++
				}
				continue
			}
		}
		if inside, known := registry.HoldsLine(syms, e.SrcID, line); known && !inside {
			// The compiler's symbol named a definition whose lines do not hold
			// the use: one of two same-named definitions the compiler names
			// alike, or an extent wider than the index's (a decorator above
			// the definition). The position says who the source is.
			src, ok := registry.CallerAt(syms, line, col)
			if !ok {
				id, err := imp.fileCaller(ctx, tb, path)
				if err != nil {
					return err
				}
				src, ok = id, id != 0
			}
			if ok && src != e.SrcID {
				e.SrcID = src
				res.Repositioned++
			}
			continue
		}
		if inner, ok := registry.NestedIn(syms, e.SrcID, line, col); ok {
			e.SrcID = inner
			res.Narrowed++
			continue
		}
		if (e.Kind == model.EdgeCalls || e.Kind == model.EdgeInstantiates) && registry.IsStandIn(syms, e.SrcID) {
			// The endpoint an analyser put on the line is not code that runs.
			src, ok := registry.CallerAt(syms, line, col)
			if !ok {
				id, err := imp.fileCaller(ctx, tb, path)
				if err != nil {
					return err
				}
				src, ok = id, id != 0
			}
			if ok {
				e.SrcID = src
			}
		}
	}
	return nil
}

// fileCaller returns the synthetic caller of a file, creating it on first use.
func (imp *Importer) fileCaller(ctx context.Context, tb *tables, path string) (int64, error) {
	if id, ok := imp.callers[path]; ok {
		return id, nil
	}
	fileID, ok := tb.fileIDs[path]
	if !ok {
		return 0, nil
	}
	id, err := imp.reg.FileCaller(ctx, imp.runID, fileID, path)
	if err != nil {
		return 0, err
	}
	if imp.callers == nil {
		imp.callers = map[string]int64{}
	}
	imp.callers[path] = id
	return id, nil
}

// edgeFlushBatch bounds how many edges are held before a write. Keeps peak
// memory proportional to the batch rather than to the index, matching the
// streaming posture of the ingester it sits on top of.
const edgeFlushBatch = 2000

func addUpgrade(dst *registry.UpgradeStats, src registry.UpgradeStats) {
	dst.Inserted += src.Inserted
	dst.Upgraded += src.Upgraded
	dst.Unchanged += src.Unchanged
}

// CallSite is what a compiler resolved one call's callee to, in a file it
// checked. Known is false when it could not say; DstFQN is the declaration it
// resolved to when that is one the facts define, else "".
type CallSite struct {
	Path string
	Line int
	Col  int
	// CallLine and CallCol are where the call expression starts, the position
	// a parser's call reference has. 0, 0 when the producer did not say.
	CallLine, CallCol int
	Name              string
	Known             bool
	DstFQN            string
	// External: the compiler resolved the callee to code outside the
	// repository. The site is recorded so the heuristic resolver leaves it
	// alone (registry.RecordExternalSites).
	External bool
}

type siteKey struct {
	path string
	line int
	name string
}

type siteVerdict struct {
	known bool
	// external: every call of the name on the line leaves the repository.
	external bool
	dsts     map[int64]struct{}
}

// withdrawContradicted deletes the heuristic call edges the compiler proves
// false.
//
// A heuristic edge says "this function calls D at path:line". The compiler has
// resolved every call named D's name on that line, and when it knows what each
// one is and none is D, the edge is not a weaker claim, it is a false one, and
// leaving it beside the proven edges is how `callers` came to list
// callers that do not exist. The rule is deliberately conservative:
//
//   - the call site must be in a file the compiler checked, and every call of
//     that name on the line must have been RESOLVED by it (an unresolved one
//     could be D);
//   - D must itself be declared in a file the compiler checked, so that a
//     declaration this platform's build constraints excluded (which the same
//     call resolves to on another platform) is never judged. Where every call
//     of the name on the line leaves the repository D is wrong wherever it is
//     declared (an _examples/ program, which no build of the module holds), and
//     the resolver binds nothing there from then on (recordExternalSites): an
//     edge left behind is one that re-resolving the file would drop.
func (imp *Importer) withdrawContradicted(ctx context.Context, mode runMode, fqnToID map[string]int64, checked map[string]bool) (int, error) {
	verdicts := make(map[siteKey]*siteVerdict, len(mode.sites))
	for _, s := range mode.sites {
		k := siteKey{s.Path, s.Line, s.Name}
		v := verdicts[k]
		if v == nil {
			v = &siteVerdict{known: true, external: true, dsts: map[int64]struct{}{}}
			verdicts[k] = v
		}
		if !s.Known {
			v.known = false
		}
		if !s.External {
			v.external = false
		}
		if s.DstFQN != "" {
			if id, ok := fqnToID[s.DstFQN]; ok {
				v.dsts[id] = struct{}{}
			} else {
				// A target the facts define but the index does not hold: the
				// heuristic's target might be it under another symbol.
				v.known = false
			}
		}
	}
	calls, err := imp.reg.HeuristicCalls(ctx, imp.runID, mode.language)
	if err != nil {
		return 0, err
	}
	var drop []int64
	for _, h := range calls {
		if !checked[h.File] {
			continue
		}
		v := verdicts[siteKey{h.File, h.Line, h.DstName}]
		if v == nil || !v.known || !checked[h.DstPath] && !v.external {
			continue
		}
		if _, ok := v.dsts[h.DstID]; ok {
			continue
		}
		drop = append(drop, h.ID)
	}
	return imp.reg.DeleteEdges(ctx, drop)
}

// definition is where the index defines a symbol and what kind of symbol it is.
type definition struct {
	path string
	kind model.EntityKind
}

// isLocalFQN reports whether fqn is a document-scoped symbol as the ingester
// names one (see scip.qualifyFQN).
func isLocalFQN(fqn string) bool { return strings.Contains(fqn, "#local ") }

// provenOnlyIfDirect is c for an edge whose least direct endpoint was found
// by m. An endpoint found by mapping (enclosing span, file anchor, line or
// name) is the index's guess at what the compiler meant, so an exact c becomes
// high. Unlike attrib.Confidence it holds with engine.edge_correctness off:
// the switch governs how mapped compiler facts are ranked, not whether a guess
// may be stored as proof. A direct match keeps the compiler's exact. It is the
// rule the LSP bridge applies (internal/lsp/bridge.go).
func provenOnlyIfDirect(c model.Confidence, m attrib.Match) model.Confidence {
	if c == model.ConfidenceExact && !m.Direct() {
		return model.ConfidenceHigh
	}
	return attrib.Confidence(c, m)
}

// recordExternalSites replaces, for every file the compiler checked, the
// positions of the calls it proved leave the repository. The heuristic resolver
// reads them (registry.ExternalSites) and binds nothing there.
//
// A parser's call reference sits where the call expression starts, and every
// call of a chain (a.F().G()) starts at the same place, so a position is
// recorded only when every call the compiler saw starting there is external and
// resolved: one repository call in the chain keeps the whole position open.
// A call the parser linked to the call it is made on is recorded at its own
// name instead (internal/parse/chain.go), so each external call is recorded at
// its name too: that position is that call's alone.
func (imp *Importer) recordExternalSites(ctx context.Context, mode runMode, tb *tables, checked map[string]bool) error {
	type at struct {
		path      string
		line, col int
	}
	external := map[at]bool{}
	for _, s := range mode.sites {
		if !checked[s.Path] || s.CallLine == 0 {
			continue
		}
		k := at{s.Path, s.CallLine, s.CallCol}
		ext, seen := external[k]
		if !seen {
			ext = true
		}
		external[k] = ext && s.External && s.Known
		if s.Line != 0 && (s.Line != s.CallLine || s.Col != s.CallCol) {
			n := at{s.Path, s.Line, s.Col}
			ext, seen := external[n]
			if !seen {
				ext = true
			}
			external[n] = ext && s.External && s.Known
		}
	}
	byFile := map[int64][][2]int{}
	for k, ext := range external {
		if !ext {
			continue
		}
		if id, ok := tb.fileIDs[k.path]; ok {
			byFile[id] = append(byFile[id], [2]int{k.line, k.col})
		}
	}
	cleared := make([]int64, 0, len(checked))
	for p := range checked {
		if id, ok := tb.fileIDs[p]; ok {
			cleared = append(cleared, id)
		}
	}
	return imp.reg.ReplaceExternalSites(ctx, cleared, byFile)
}

// sharedSymbols tracks a compiler symbol string defined by more than one file.
//
// Some indexers do not make a symbol string unique across a repository:
// scip-dotnet drops the namespace, so `Output/LevelTokenRenderer#` names the
// class in Serilog.Sinks.Console and the unrelated class of the same name in
// Serilog.Sinks.BrowserConsole. One fqn -> id map cannot hold both. For such a
// string a reference is attributed to the definition nearest the referencing
// file (the longest shared directory prefix), and to none when two are equally
// near, since an exact edge to a guess is worse than no edge.
type sharedSymbols struct {
	byFQN map[string][]sharedDef
}

type sharedDef struct {
	id   int64
	path string
}

// note records a definition of fqn about to be written to fqnToID. It
// remembers both definitions when fqnToID already holds another symbol of the
// same fqn from a different file.
func (s *sharedSymbols) note(fqn string, id int64, path string, fqnToID map[string]int64) {
	if s.byFQN == nil {
		s.byFQN = map[string][]sharedDef{}
	}
	defs, seen := s.byFQN[fqn]
	if !seen {
		if _, had := fqnToID[fqn]; !had {
			s.byFQN[fqn] = []sharedDef{{id, path}}
			return
		}
	}
	s.byFQN[fqn] = append(defs, sharedDef{id, path})
}

// twins are the definitions of ONE file the compiler names with one symbol
// string, keyed by each of their ids. Read before settle, which drops them.
func (s *sharedSymbols) twins() map[int64][]int64 {
	var out map[int64][]int64
	for _, defs := range s.byFQN {
		byPath := map[string][]int64{}
		for _, d := range defs {
			if !slices.Contains(byPath[d.path], d.id) {
				byPath[d.path] = append(byPath[d.path], d.id)
			}
		}
		for _, ids := range byPath {
			if len(ids) < 2 {
				continue
			}
			if out == nil {
				out = map[int64][]int64{}
			}
			for _, id := range ids {
				out[id] = ids
			}
		}
	}
	return out
}

// settle drops the single-definition entries and, for a string with several
// definitions in different files, takes it out of fqnToID so that nothing
// resolves it by accident.
func (s *sharedSymbols) settle(fqnToID map[string]int64) {
	for fqn, defs := range s.byFQN {
		if !distinctFiles(defs) {
			delete(s.byFQN, fqn)
			continue
		}
		delete(fqnToID, fqn)
	}
}

func distinctFiles(defs []sharedDef) bool {
	for _, d := range defs[1:] {
		if d.path != defs[0].path {
			return true
		}
	}
	return false
}

func (s *sharedSymbols) has(fqn string) bool { _, ok := s.byFQN[fqn]; return ok }

// own is the definition of fqn that lives in path, for a shared fqn.
func (s *sharedSymbols) own(fqn, path string) (int64, bool) {
	var id int64
	for _, d := range s.byFQN[fqn] {
		if d.path == path {
			id = d.id
		}
	}
	return id, id != 0
}

// nearest picks the definition of a shared fqn closest to the referencing
// file, or reports false when none is strictly closest.
func (s *sharedSymbols) nearest(fqn, from string) (int64, bool) {
	defs := s.byFQN[fqn]
	if len(defs) == 0 {
		return 0, false
	}
	best, bestScore, tie := int64(0), -1, false
	for _, d := range defs {
		sc := sharedDirDepth(d.path, from)
		switch {
		case sc > bestScore:
			best, bestScore, tie = d.id, sc, false
		case sc == bestScore && d.id != best:
			tie = true
		}
	}
	if tie || bestScore < 0 {
		return 0, false
	}
	return best, true
}

// sharedDirDepth counts the leading directories two paths have in common.
func sharedDirDepth(a, b string) int {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(as)-1 && n < len(bs)-1 && as[n] == bs[n] {
		n++
	}
	return n
}
