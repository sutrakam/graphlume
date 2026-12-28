package mcp

// rename: the edit set for a rename, split by whether GraphLume can defend
// each edit.
//
// Why this is not `rename_symbol`. A correct cross-file rename requires
// COMPLETE reference resolution. GraphLume's confidence tiers are a measured
// admission that it does not have that outside the languages where a SCIP index
// exists. A rename tool that silently missed the medium-confidence references
// would corrupt code in exactly the cases the tiers were built to flag — it
// would be worse than having no rename at all.
//
// So the tool returns a plan and never edits. The agent applies the proven half
// and reviews the rest, which is the honest division of labour: the plan can say
// "I am unsure about this one."

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/edit"
	"github.com/sutrakam/graphlume/internal/security"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// RenameEdit is one SITE that would have to change. It is not an edit.
//
// A file and a line, and a column only where one can be defended. The stored
// edges.evidence_col is not that column: a tree-sitter edge records where the
// whole call expression starts, not the name, and a SCIP edge's column may be
// in the indexer's units (UTF-16 or UTF-32) when the file's text was not
// available to convert it (scip.Stats.ColumnsUnconverted). So Col and EndCol
// are found by locating the old name in the line itself, and are set only
// when it occurs once there as a whole identifier. A line holding it several
// times, or as a substring of a longer name, gets no column and the agent
// locates the identifier on the line, as internal/edit.Locate does.
//
// GraphLume says WHERE to look and how well it can defend the binding.
// Anything calling this an edit set that can be applied unattended is claiming
// a span this struct does not always have.
type RenameEdit struct {
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"`

	// Col and EndCol are the 1-based byte columns of the identifier on Line,
	// the end exclusive. GraphLume finds them by locating the old name in the
	// line itself (internal/edit.Locate), not from the stored edge column, so
	// they are set only when the name occurs once as a whole identifier on the
	// line. Absent (0) when it occurs more than once, not at all, or the file
	// could not be read: the agent then locates it on the line as before.
	Col    int `json:"col,omitempty"`
	EndCol int `json:"end_col,omitempty"`

	// Why explains the binding, so a reviewer can judge a non-exact edit
	// without opening the file first.
	Why string `json:"why,omitempty"`

	// Text is the source line as it stands, redacted and clipped, so a
	// reviewer can see the identifier in place. Absent when the file could
	// not be read or must never be shown (an environment or key file). It
	// is evidence for the reader, not an edit: the line still has to be
	// searched for the identifier.
	Text string `json:"text,omitempty"`
}

// RenamePlan is the partitioned result.
type RenamePlan struct {
	// Apply holds the sites GraphLume can defend: a compiler proved the
	// binding. It is still a list of SITES, not of applicable edits — each
	// entry names a file and a line and the agent must locate the identifier
	// on that line itself, because no column GraphLume can defend as a byte
	// offset is available here. See RenameEdit.
	Apply []RenameEdit `json:"apply"`

	// Review holds everything else, in descending confidence. These are real
	// candidates, not noise — they are simply not proven.
	Review []RenameEdit `json:"review"`

	// Complete is always false. It exists as an explicit field rather than an
	// omission so that a client reading the JSON cannot mistake silence for a
	// completeness guarantee.
	Complete bool `json:"complete"`

	// Warning states the incompleteness in prose the model will actually read.
	Warning string `json:"warning"`

	// Definition is the line that declares the symbol, which changes with
	// the rename, with its Text when it could be read.
	Definition *RenameEdit `json:"definition,omitempty"`

	// Skipped are references spelled like the old name that the index bound
	// to ANOTHER definition of the same name. They are left alone because
	// they are not references to this symbol, and listed so a reviewer can
	// see that, rather than a count. Why names the definition each belongs
	// to. First page only, and at most maxSkippedSites of them.
	Skipped []RenameEdit `json:"skipped,omitempty"`

	// PlanToken, when present, is the single-use token that applies exactly
	// the Apply sites and the Definition (see renameapply.go). Absent when
	// editing is off or a site cannot be edited safely.
	PlanToken string `json:"plan_token,omitempty"`

	// Repos is the per-repository plan of an estate rename: one entry for each
	// other repository that consumes the symbol. Absent for an ordinary rename.
	Repos []RepoRenamePlan `json:"repos,omitempty"`
}

// maxSkippedSites bounds the skipped list; the count in the notes is exact.
const maxSkippedSites = 100

// maxSiteTextBytes clips a site's source line.
const maxSiteTextBytes = 400

const renameWarning = "This plan is NOT complete. GraphLume returns the references it resolved; " +
	"references it could not bind are absent and are not reported as absent. " +
	"Apply the 'apply' list, review the 'review' list by hand, then run search " +
	"for the old name to find bindings GraphLume missed entirely."

// partitionEdits splits edits into the provable and the rest.
//
// Only `exact` reaches Apply. `high` measures between 86.8% and 96.1% precision,
// which is excellent for ranking and unacceptable for an unattended edit: at
// 90%, a rename touching thirty sites corrupts three of them.
func partitionEdits(edits []RenameEdit) RenamePlan {
	plan := RenamePlan{
		Apply:    []RenameEdit{},
		Review:   []RenameEdit{},
		Complete: false,
		Warning:  renameWarning,
	}

	for _, e := range edits {
		if model.Confidence(e.Confidence) == model.ConfidenceExact {
			plan.Apply = append(plan.Apply, e)
			continue
		}
		plan.Review = append(plan.Review, e)
	}

	byPathThenLine := func(s []RenameEdit) {
		sort.SliceStable(s, func(i, j int) bool {
			if s[i].Path != s[j].Path {
				return s[i].Path < s[j].Path
			}
			return s[i].Line < s[j].Line
		})
	}
	byPathThenLine(plan.Apply)

	// Review is ordered by confidence first so a reviewer works down from the
	// most likely, then by path and line for determinism.
	sort.SliceStable(plan.Review, func(i, j int) bool {
		ri := model.Confidence(plan.Review[i].Confidence).Rank()
		rj := model.Confidence(plan.Review[j].Confidence).Rank()
		if ri != rj {
			return ri > rj
		}
		if plan.Review[i].Path != plan.Review[j].Path {
			return plan.Review[i].Path < plan.Review[j].Path
		}
		return plan.Review[i].Line < plan.Review[j].Line
	})

	return plan
}

// refLookup is the success-path result of referencesFor: everything a caller
// needs to finish building its own response (set Summary, reply).
// relationshipQuery consumes Target and RunID; planRename discards them — a
// struct lets it do that by construction instead of a run of blank identifiers
// at the call site.
type refLookup struct {
	Items  []Item
	Resp   *Response
	Target registry.SymbolCandidate
	RunID  int64
	Status string
	// Constructions is how many construction sites (INSTANTIATES edges into
	// the class a constructor builds) were added to a callers answer.
	Constructions int
	// ExcludeFiles are the test files left out (exclude_tests), for the
	// caller's own follow-up counts.
	ExcludeFiles []string
}

// textCheck is which text check a relationship answer makes for its target:
// places that hold its name and are recorded as nothing.
type textCheck int

const (
	// noTextCheck: the answer has a check of its own (rename).
	noTextCheck textCheck = iota
	// checkCalls: for callers, a function passed as a value.
	checkCalls
	// checkUses: for references, any use of any kind of symbol.
	checkUses
	// checkWrites: for writers, any assignment to the target.
	checkWrites
)

// referencesFor selects a definition and fetches one page of what points at
// it, filtered to minConf and, if kinds is non-nil, restricted to those edge
// kinds. It is the ONE reference-lookup implementation shared by
// relationshipQuery (references / callers) and planRename — neither
// duplicates the registry/graph calls the other makes.
//
// The kind predicate is pushed into the registry query (EdgeFilter.Kinds)
// rather than applied to the results afterward: the page is a LIMIT on the SQL
// query, and filtering in Go after that LIMIT would let a flood of
// same-or-higher-confidence edges of an excluded kind crowd a wanted edge out
// of the page before a Go-side filter ever saw it.
//
// When the run or the symbol cannot be resolved, the name is ambiguous, or the
// lookup itself fails, shortCircuit is the fully-formed result the caller
// should return immediately, unchanged — the crafted result IS the answer,
// including for a missing index, where it carries the "Run 'graphlume index'"
// guidance rather than a bare protocol error. That is why referencesFor never
// returns an error itself: the go-sdk's ToolHandlerFor wrapper discards a
// handler's result whenever the handler also returns a non-nil error.
// shortCircuit is nil only on the success path, where the caller still has
// work to do (set Summary and reply) before handing the response back.
func (s *Server) referencesFor(
	ctx context.Context,
	req *sdk.CallToolRequest,
	q symbolQuery,
	minConf model.Confidence,
	kinds []string,
	page *Page,
	check textCheck,
) (refLookup, *sdk.CallToolResult) {
	sel, sc, scResp := s.selectSymbol(ctx, req, q)
	if sc != nil {
		return refLookup{Resp: scResp}, sc
	}
	runID, status, target := sel.RunID, sel.Status, sel.Target

	filter := registry.EdgeFilter{MinConfidence: minConf, Kinds: kinds, Within: q.Within}
	if q.ExcludeTests {
		var terr error
		if filter.ExcludeFiles, terr = s.testFiles(ctx, runID); terr != nil {
			sc, r, _ := failFrom(terr, "listing test files failed: %v", terr)
			return refLookup{Resp: r, Target: target, RunID: runID, Status: status}, sc
		}
	}
	if check != noTextCheck && !q.ExcludeTests {
		// Production code first: the rows before the first page's cut are the
		// ones read, and a list cut there held tests alone. Without the list the
		// order is by confidence, which is no error.
		filter.TestFiles, _ = s.testFiles(ctx, runID)
	}
	limit, offset := page.window()
	incoming, total, ierr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, limit, offset, filter)
	if ierr != nil {
		sc, r, _ := failFrom(ierr, "relationship lookup failed: %v", ierr)
		return refLookup{Resp: r, Target: target, RunID: runID, Status: status}, sc
	}
	page.Total = total

	// How each bound call was MADE, read back so a row can show it: the text in
	// front of the name, and what that text is (a package, a type, a value).
	// A call on a value of unknown type is bound on the member name alone, and
	// a note can say so only if this is read.
	sites := s.boundSites(ctx, runID, target)

	resp := &Response{IndexRevision: runID, IndexStatus: status, Page: page}
	constructions := 0
	for _, e := range incoming {
		resp.Items = append(resp.Items, Item{
			Kind:       strings.ToLower(e.Kind),
			Name:       sourceName(e),
			Path:       e.EvidenceFile,
			Line:       e.EvidenceLine,
			Confidence: e.Confidence,
			Source:     e.Source,
			Why:        joinWhy(sites.writtenAs(e.EvidenceFile, e.EvidenceLine), e.Detail),
		})
	}

	resp.Items = page.takeAnchor(resp.Items)
	if q.ExcludeTests {
		resp.Notes = append(resp.Notes, "Call sites in test files are left out (exclude_tests).")
	}

	// A constructor's callers are the sites that construct its class: `new
	// X()` is recorded as INSTANTIATES to the class, not CALLS to the
	// constructor. Added on the first page of a callers query, and said so.
	// Only for a constructor method: a class keeps its own answer, which
	// counts constructions apart as "not a call" (relationshipQuery).
	if len(kinds) == 1 && kinds[0] == string(model.EdgeCalls) && page.Offset == 0 &&
		target.Kind != "class" && target.Kind != "struct" {
		built, berr := s.deps.Registry.ConstructionSites(ctx, runID, target.ID, page.Limit, filter)
		if berr == nil && len(built) > 0 {
			for _, e := range built {
				resp.Items = append(resp.Items, Item{
					Kind:       strings.ToLower(e.Kind),
					Name:       sourceName(e),
					Path:       e.EvidenceFile,
					Line:       e.EvidenceLine,
					Confidence: e.Confidence,
					Source:     e.Source,
					Why:        joinWhy("constructs "+target.Name, e.Detail),
				})
			}
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"%s is a constructor: the %d row(s) of kind instantiates are the sites that construct its class.",
				target.Name, len(built)))
			page.Total += len(built)
			constructions = len(built)
		}
	}

	// min_confidence is a floor, not a preference: results below it are
	// omitted, and the omission is reported here so an empty or short result
	// is never mistaken for "nothing further exists". The sentence itself is
	// floorNote's, shared with every other tool that takes a floor.
	//
	// dropped is an exact COUNT(*): the same kind filter without the
	// confidence floor, less what passed with it.
	var dropped int
	if minConf != "" && minConf != model.ConfidenceLow {
		unfiltered, terr := s.deps.Registry.IncomingEdgeCount(ctx, runID, target.ID,
			registry.EdgeFilter{Kinds: kinds, Within: q.Within, ExcludeFiles: filter.ExcludeFiles}, nil)
		if terr == nil {
			dropped = unfiltered - total
		}
	}
	if note := floorNote(minConf, dropped); note != "" {
		resp.Notes = append(resp.Notes, note)
	}

	// What the index did with the references spelled like THIS name. The
	// run-wide figure does not stand in for it ("5748 references repository-wide
	// are unresolved or ambiguous, so this list may be incomplete"), which is
	// true of every symbol in the repository and so says nothing about this
	// one.
	binding, berr := s.capDeps.TargetBinding(ctx, runID, capability.TargetFromCandidate(q.Name, target))
	if berr != nil {
		sc, r, _ := failFrom(berr, "relationship lookup failed: %v", berr)
		return refLookup{Resp: r, Target: target, RunID: runID, Status: status}, sc
	}
	cov := s.coverageFor(ctx, runID, target.Language, target.FilePath, binding, aboutCallers)
	cov.Misbound = sites.conflict(target)
	if check != noTextCheck {
		// A caller list is short by every use of the function as a value, and a
		// reference list by every use nothing recorded. The target's own name is
		// checked; there is no path to walk here.
		look := s.capDeps.ValueUse
		switch check {
		case checkUses:
			look = s.capDeps.SymbolUse
		case checkWrites:
			look = s.capDeps.WriteUse
		}
		vu, verr := look(ctx, runID, capability.TargetFromCandidate(q.Name, target), nil, nil)
		if verr != nil {
			sc, r, _ := failFrom(verr, "relationship lookup failed: %v", verr)
			return refLookup{Resp: r, Target: target, RunID: runID, Status: status}, sc
		}
		cov.Elsewhere = vu
	}

	// THE GATE COMES FIRST, AHEAD OF EVERY OTHER NOTE: whether the answer can
	// be trusted at all outranks the detail below it. Reliability is the same
	// judgement in the form the verdict and the first line are derived from.
	resp.Reliability = cov.reliability("relationship lookup")
	resp.Notes = append(cov.caveat("relationship lookup"), resp.Notes...)

	if note := bindingNote(binding, total+constructions); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	if n := cov.Elsewhere.SameLine; n > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d more use(s) are on lines listed here: a row is one line, however often the line uses the name.", n))
	}
	if note := sites.note(target.Name); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	if note := sel.note(q); note != "" {
		resp.Notes = append(resp.Notes, note)
	}

	if check == checkCalls {
		// Specific to this name: the unresolved calls spelled like the target,
		// from the unresolved_names index. Silent when the name is absent from it.
		if n, uerr := s.deps.Registry.UnresolvedCallCount(ctx, runID, target.Name); uerr == nil && n > 0 {
			word := "calls"
			if n == 1 {
				word = "call"
			}
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"callers may be missing: %d unresolved %s named %s.", n, word, target.Name))
		}
		if ifNotes := s.interfaceDispatchNotes(ctx, runID, target); len(ifNotes) > 0 {
			resp.Notes = append(resp.Notes, ifNotes...)
		}
	}

	return refLookup{Items: resp.Items, Resp: resp, Target: target, RunID: runID, Status: status, Constructions: constructions, ExcludeFiles: filter.ExcludeFiles}, nil
}

func (s *Server) interfaceDispatchNotes(ctx context.Context, runID int64, target registry.SymbolCandidate) []string {
	var notes []string
	if s.deps.Registry == nil {
		return nil
	}

	calls := registry.EdgeFilter{Kinds: []string{string(model.EdgeCalls)}}
	noted := map[int64]bool{target.ID: true}

	// 1. Method-level hierarchy, which the Go type checker and SCIP record:
	// does the target implement or override a supertype's method?
	upEdges, _, err := s.deps.Registry.EdgePage(ctx, runID, target.ID, false, 5, 0, registry.EdgeFilter{Kinds: hierarchyKinds})
	if err == nil {
		for _, e := range upEdges {
			if e.DstID <= 0 || noted[e.DstID] {
				continue
			}
			dstSym, ok, _ := s.deps.Registry.SymbolByID(ctx, runID, e.DstID)
			if !ok {
				continue
			}
			noted[e.DstID] = true
			callers, _ := s.deps.Registry.IncomingEdgeCount(ctx, runID, e.DstID, calls, nil)
			notes = append(notes, fmt.Sprintf(
				"Interface dispatch: %s implements %s (%s:%d), which has %d recorded caller(s). Upstream callers invoke the contract.",
				target.Name, dstSym.Name, dstSym.FilePath, dstSym.StartLine, callers))
		}
	}

	// 2. Type-level hierarchy, which is all a parser-only language has: the
	// target's class implements an interface that declares a method of the
	// same name. The method is looked for in the supertype's own file, so a
	// name shared by hundreds of methods (save, get) does not hide it.
	if target.Owner != "" {
		supertypes, serr := s.deps.Registry.Supertypes(ctx, runID, []string{target.Owner})
		if serr == nil {
			sts := supertypes[target.Owner]
			if len(sts) > 5 {
				sts = sts[:5]
			}
			for _, st := range sts {
				stName, _, _ := strings.Cut(st, "<")
				if c, ok := s.methodOf(ctx, runID, stName, target.Name, noted); ok {
					noted[c.ID] = true
					callers, _ := s.deps.Registry.IncomingEdgeCount(ctx, runID, c.ID, calls, nil)
					notes = append(notes, fmt.Sprintf(
						"Interface dispatch: %s is declared on %s (which implements %s). %s.%s (%s:%d) has %d recorded caller(s) through interface/dependency injection dispatch.",
						target.Name, target.Owner, stName, stName, target.Name, c.FilePath, c.StartLine, callers))
				}
			}
		}
	}

	// 3. Reverse direction: does target define an interface method implemented by concrete types?
	downEdges, downTotal, derr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, 5, 0, registry.EdgeFilter{Kinds: hierarchyKinds})
	if derr == nil && downTotal > 0 {
		var implNames []string
		for _, e := range downEdges {
			if srcSym, ok, _ := s.deps.Registry.SymbolByID(ctx, runID, e.SrcID); ok {
				implNames = append(implNames, fmt.Sprintf("%s (%s:%d)", srcSym.Name, srcSym.FilePath, srcSym.StartLine))
			}
		}
		notes = append(notes, fmt.Sprintf(
			"Interface contract: %s is implemented by %d concrete type(s) or method(s) (including %s). Calls to this method dispatch to implementations at runtime.",
			target.Name, downTotal, strings.Join(implNames, ", ")))
	}

	return notes
}

// methodOf finds the method called name that the type typeName declares,
// looking only in the files that declare a type of that name.
func (s *Server) methodOf(ctx context.Context, runID int64, typeName, name string, skip map[int64]bool) (registry.SymbolCandidate, bool) {
	types, _, err := s.deps.Registry.SymbolCandidates(ctx, runID, typeName, 5)
	if err != nil {
		return registry.SymbolCandidate{}, false
	}
	seen := map[string]bool{}
	for _, t := range types {
		if seen[t.FilePath] {
			continue
		}
		seen[t.FilePath] = true
		methods, _, err := s.deps.Registry.SymbolCandidatesIn(ctx, runID, name, t.FilePath, 50)
		if err != nil {
			continue
		}
		for _, m := range methods {
			if m.Owner == typeName && !skip[m.ID] {
				return m, true
			}
		}
	}
	return registry.SymbolCandidate{}, false
}

// bindingNote states, in one sentence, what the index did with every reference
// spelled like the symbol. listed is how many relationships the answer found.
//
// An empty answer leads with the general coverage warning, because it is the case an agent
// most needs it for, and then says the one thing that warning never could:
// whether references to this name exist at all.
func bindingNote(b capability.TargetBinding, listed int) string {
	if !b.Known {
		if listed == 0 {
			return "No results found — but this is a LOWER BOUND, not proof there are none. " +
				"Do not treat this as evidence the symbol is unused."
		}
		return ""
	}

	var account string
	switch {
	case b.References == 0 && !b.LanguageExtracts && b.LanguageDefinitions > 0:
		// "No reference by this name" is no comfort in a language none of whose
		// references were recorded: it is what every name there looks like.
		account = fmt.Sprintf("No reference spelled %q is recorded in this index, and none is recorded "+
			"from any %s code, so its absence says nothing about whether the symbol is used.",
			b.Name, capability.DisplayLanguage(b.Language))
	case b.References == 0:
		account = fmt.Sprintf("No reference spelled %q was recorded anywhere in this index. That rules out "+
			"an unbound call by this name; it does not rule out a call the parser did not extract, "+
			"reflection, a call through another name, or a file the index skipped.", b.Name)
	default:
		parts := []string{fmt.Sprintf("%d bound to this definition", b.BoundHere)}
		if b.WithoutEdge > 0 {
			parts[0] += fmt.Sprintf(" (%d of them from outside any indexed function, so bound but not listed)", b.WithoutEdge)
		}
		if b.BoundElsewhere > 0 {
			parts = append(parts, fmt.Sprintf("%d bound to other definitions of the name", b.BoundElsewhere))
		}
		if b.ProvenOther > 0 {
			parts = append(parts, fmt.Sprintf("%d shown by the compiler to be uses of something else", b.ProvenOther))
		}
		if b.Ambiguous > 0 {
			parts = append(parts, fmt.Sprintf("%d ambiguous", b.Ambiguous))
		}
		if b.Unresolved > 0 {
			parts = append(parts, fmt.Sprintf("%d unresolved", b.Unresolved))
		}
		if b.Pending > 0 {
			parts = append(parts, fmt.Sprintf("%d not yet resolved", b.Pending))
		}
		account = fmt.Sprintf("References spelled %q in this index: %d. %s.",
			b.Name, b.References, strings.Join(parts, ", "))
	}
	if listed == 0 {
		return "No results found — but this is a LOWER BOUND, not proof there are none. " + account +
			" Do not treat this as evidence the symbol is unused."
	}
	return account
}

// maxBoundSites bounds how many bound references are read to learn how each
// call was made. A symbol with more than this has its first rows annotated and
// the rest not, which the note says.
const maxBoundSites = 2000

// maxQualifiersNamed bounds the qualifiers a note lists.
const maxQualifiersNamed = 5

// boundSiteSet is how the references bound to one definition were made.
type boundSiteSet struct {
	name string
	// at maps "path:line" to the site read there. A site with two references
	// to the name on one line keeps the first.
	at map[string]registry.BoundSite
	// counts is occurrences per spelling, "" for an unqualified call.
	counts map[string]int
	// onValue counts calls made on a value, or on an expression, whose type
	// the source does not state. The resolver binds those on the member name
	// alone, because nothing it can read says which type the receiver is.
	onValue int
	// total is every site read, proven those a compiler proved, and
	// onValueProven the ones among onValue.
	total, proven, onValueProven int
	// impossible counts, per receiver, the calls made on an instance, a value,
	// a stated type or an expression. See conflict.
	impossible map[string]int
	// capped is true when the read stopped at maxBoundSites.
	capped bool
}

// anExpression is how a call on an expression with no name is spelled in a
// note. The index stores model.OpaqueReceiver for it, which is not a name.
const anExpression = "an expression"

// spelling is what a note prints for the qualifier of a site: "" for a call
// with none.
func spelling(b registry.BoundSite) string {
	if b.ReceiverKind == model.ReceiverExpr {
		return anExpression
	}
	return b.Qualifier
}

// boundSites reads how the references bound to target were made. A read that
// fails yields an empty set: the rows are still correct without the
// annotation, and it is not worth failing an answer over.
func (s *Server) boundSites(ctx context.Context, runID int64, target registry.SymbolCandidate) boundSiteSet {
	set := boundSiteSet{
		name: target.Name, at: map[string]registry.BoundSite{},
		counts: map[string]int{}, impossible: map[string]int{},
	}
	sites, err := s.deps.Registry.BoundSites(ctx, runID, target.ID, maxBoundSites)
	if err != nil {
		return set
	}
	set.capped = len(sites) == maxBoundSites
	for _, b := range sites {
		key := fmt.Sprintf("%s:%d", b.Path, b.Line)
		if _, seen := set.at[key]; !seen {
			set.at[key] = b
		}
		set.counts[spelling(b)]++
		set.total++
		if b.Proven {
			set.proven++
		}
		switch b.ReceiverKind {
		case model.ReceiverValue, model.ReceiverExpr:
			set.onValue++
			if b.Proven {
				set.onValueProven++
			}
			set.impossible[spelling(b)]++
		case model.ReceiverSelf, model.ReceiverSuper, model.ReceiverType:
			set.impossible[spelling(b)]++
		}
	}
	return set
}

// writtenAs is "written as errors.New" for a site whose call carries a
// qualifier, and "" for an unqualified call or an unknown site.
func (b boundSiteSet) writtenAs(path string, line int) string {
	site, ok := b.at[fmt.Sprintf("%s:%d", path, line)]
	if !ok {
		return ""
	}
	if site.ReceiverKind == model.ReceiverExpr {
		return "written as a call on " + anExpression
	}
	if site.Qualifier == "" {
		return ""
	}
	return fmt.Sprintf("written as %s.%s", clip(site.Qualifier, 60), b.name)
}

// qualifiers returns the distinct non-empty spellings, most frequent first.
func (b boundSiteSet) qualifiers() []nameCount {
	return sortedCounts(withoutKey(b.counts, ""))
}

func withoutKey(m map[string]int, key string) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		if k != key {
			out[k] = v
		}
	}
	return out
}

// note says how the bound calls were made, when that is worth a sentence: the
// calls are spelled more than one way, or some of them were bound on the
// member name alone. Silent otherwise: one spelling bound through its
// qualifier is nothing to report.
//
// A call bound on the name alone and then proven is not one "most likely to
// be a call to something else": saying so beside a row marked exact
// contradicted it (E2E D12). The proof is counted over every site read, never
// over the rows of the page, or the number moves with the page size. With
// every site proven there is nothing left to explain.
func (b boundSiteSet) note(name string) string {
	quals := b.qualifiers()
	oneSpelling := len(quals) == 0 || len(quals) == 1 && b.counts[""] == 0
	unproven := b.onValue - b.onValueProven
	if unproven == 0 && (oneSpelling || b.total > 0 && b.proven == b.total) {
		return ""
	}
	var parts []string
	if n := b.counts[""]; n > 0 {
		parts = append(parts, fmt.Sprintf("%s ×%d", name, n))
	}
	for i, q := range quals {
		if i == maxQualifiersNamed {
			parts = append(parts, fmt.Sprintf("and %d more spelling(s)", len(quals)-maxQualifiersNamed))
			break
		}
		if q.name == anExpression {
			parts = append(parts, fmt.Sprintf("a call on %s ×%d", anExpression, q.count))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s.%s ×%d", clip(q.name, 60), name, q.count))
	}
	out := "How the calls bound to this definition were made: " + strings.Join(parts, ", ") + "."
	if unproven > 0 {
		out += fmt.Sprintf(" %d of them were made on a value or an expression whose type the source does not "+
			"state. Those were bound on the member NAME alone, because no other type in the repository "+
			"declares a member of it; nothing showed that the receiver is this definition's type, so "+
			"they are the rows most likely to be a call to something else.", unproven)
		if n := b.onValue - unproven; n > 0 {
			out += fmt.Sprintf(" %d more made that way were proven by the compiler.", n)
		}
	} else {
		out += " A qualified call is bound through what its qualifier names (an imported package, a " +
			"module, a type, or a field of a stated type), so one definition is expected to be spelled " +
			"several ways, such as a package under different import aliases; the reason on each row " +
			"says which rule bound it."
	}
	if b.capped {
		out += fmt.Sprintf(" Only the first %d bound references were read for this.", maxBoundSites)
	}
	return out
}

// conflict reports calls that cannot be calls to the target, for the one case
// where that is provable from the shape of the call alone.
//
// A Go package-level function is reached by its bare name inside its package
// and as `pkg.Name` outside it. It is never reached through an instance, a
// value, a value of a stated type or an expression: `x.New()` calls a method
// of x. A call recorded as made on one of those, and bound to a Go function,
// was bound to the wrong thing.
//
// This is NOT a test of how many different qualifiers the calls carry. It was:
// two package qualifiers on calls to one function meant one of them named
// another package, back when a qualified call was bound by its name. A call is
// now bound through its qualifier, and one package is imported under different
// aliases in different files, so `devmcp.New` and `mcp.New` can both be right.
//
// The current resolver binds a call on a value only to a member, so this does
// not fire on an index it wrote. It is a check on the resolver: it fires if a
// regression, or a rule added later, binds such a call to a free function.
//
// It is deliberately not applied to methods, or to other languages. There the
// receiver is a variable or an expression, different at every correct call
// site, and reading that as a conflict would mark every method unverified.
func (b boundSiteSet) conflict(target registry.SymbolCandidate) string {
	if strings.ToLower(target.Language) != "go" || target.Kind != "function" {
		return ""
	}
	var total int
	for _, n := range b.impossible {
		total += n
	}
	if total == 0 {
		return ""
	}
	recv := sortedCounts(b.impossible)
	names := make([]string, 0, maxQualifiersNamed)
	for i, q := range recv {
		if i == maxQualifiersNamed {
			break
		}
		if q.name == anExpression {
			names = append(names, "a call on "+anExpression)
			continue
		}
		names = append(names, clip(q.name, 60)+"."+b.name)
	}
	return fmt.Sprintf("%d call(s) bound to this Go function were made on a value, an instance or an "+
		"expression (%s), and a Go function cannot be called that way.",
		total, strings.Join(names, ", "))
}

// joinWhy joins the non-empty parts of a row's explanation.
func joinWhy(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "; ")
}

type renameArgs struct {
	Name    string `json:"name" jsonschema:"Symbol to rename."`
	NewName string `json:"new_name" jsonschema:"The replacement identifier. Used only to render the plan; nothing is written."`
	Path    string `json:"path,omitempty" jsonschema:"File or directory of the definition, to choose between namesakes."`
	lineArg

	// Apply writes the previewed edits; it needs PlanToken from the preview.
	Apply     bool   `json:"apply,omitempty" jsonschema:"Write the previewed edits. Requires plan_token from a preview of this rename; needs editing enabled."`
	PlanToken string `json:"plan_token,omitempty" jsonschema:"The single-use token a preview returned (valid 15 minutes). With apply, writes exactly the sites that preview listed under apply, after re-checking each file is unchanged."`

	// A floor here narrows the REVIEW half of the plan. The apply half is
	// already 'exact' by construction, so min_confidence=exact returns the
	// proven edits alone — the plan an agent can act on without reading a
	// single line by hand.
	minConfidenceArg
	pageArg

	Estate bool   `json:"estate,omitempty" jsonschema:"Plan the rename across the estate: one plan per other repository that calls the symbol through a Go module link, found through the estate tool. Needs member. With apply=true (and editing enabled) each repository gets a local branch and a patch; nothing is checked out and nothing is pushed. The estate tool's action 'changesets' tracks them."`
	Member string `json:"member,omitempty" jsonschema:"For estate: the estate member that defines the symbol, as named in the estate file."`

	AllowHeuristic bool `json:"allow_heuristic,omitempty" jsonschema:"Also write the review-half sites (bound by a heuristic, not proven). Set it on the preview to include them in the plan_token and again on apply; without it only proven sites are written and a token that includes heuristic sites is refused."`
}

// planRename answers rename. It writes nothing: no file is opened for
// writing anywhere in this function or anything it calls.
func (s *Server) planRename(ctx context.Context, req *sdk.CallToolRequest, args renameArgs) (*sdk.CallToolResult, *Response, error) {
	if args.Estate {
		return s.estateRename(ctx, req, args)
	}
	if args.Apply || strings.TrimSpace(args.PlanToken) != "" {
		return s.applyRename(ctx, req, args)
	}
	if strings.TrimSpace(args.Name) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty name, then call rename again.",
			"name must not be empty")
	}
	if strings.TrimSpace(args.NewName) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty new_name, then call rename again.",
			"new_name must not be empty")
	}
	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}

	// The DEFAULT is still model.ConfidenceLow, decoded from an absent
	// min_confidence: the plan must see EVERY candidate reference unless the
	// caller says otherwise, because filtering by default would hide exactly
	// the edits a human reviewer needs to see. A caller that asks for a floor
	// is asking for the narrower plan on purpose, and referencesFor says so in
	// the notes.
	//
	// kinds is explicitly nil: rename wants every edge kind, not a
	// pushed-down subset, so "no kind filter" is stated rather than left to
	// an empty variadic call.
	page, err := s.page(args.pageArg, "site(s)")
	if err != nil {
		return pageFailure(err)
	}
	q := symbolQuery{Tool: "rename", Param: "name", PathParam: "path", LineParam: "line",
		Name: args.Name, Path: args.Path, Line: args.Line,
		Rest: " new_name=" + quoteArg(args.NewName)}
	lookup, shortCircuit := s.referencesFor(ctx, req, q, minConf, nil, page, noTextCheck)
	if shortCircuit != nil {
		return shortCircuit, lookup.Resp, nil
	}
	resp := lookup.Resp

	// A name the target's language cannot hold is refused before anything is
	// planned: every binding may be proven and the edit still not compile.
	if why := checkNewName(lookup.Target.Language, args.NewName); why != "" {
		return failWith("invalid_argument",
			"Choose a new_name that is a valid identifier in this language and is not a reserved word, then call rename again.",
			"new_name is not a valid name here: %s", why)
	}

	edits := make([]RenameEdit, 0, len(lookup.Items))
	for _, it := range lookup.Items {
		edits = append(edits, RenameEdit{
			Path:       it.Path,
			Line:       it.Line,
			Confidence: it.Confidence,
			Why:        it.Why,
		})
	}

	edits = append(edits, s.hierarchySites(ctx, lookup.RunID, lookup.Target)...)

	plan := partitionEdits(edits)
	plan.Definition = &RenameEdit{Path: lookup.Target.FilePath, Line: lookup.Target.StartLine, Confidence: string(model.ConfidenceExact), Why: "the definition"}
	if page.Offset == 0 {
		plan.Skipped = withoutPlanned(s.skippedSites(ctx, lookup.RunID, lookup.Target), plan)
	}
	s.fillSiteText(&plan, args.Name)
	resp.Summary = fmt.Sprintf(
		"Rename %q (%s:%d) to %q: %d proven site(s) to change, %d to review by hand. Each entry is a file and a line; locate the identifier on it. The plan is not complete.",
		args.Name, lookup.Target.FilePath, lookup.Target.StartLine, args.NewName, len(plan.Apply), len(plan.Review))
	// Verdict is NOT set here. Server.reply grades every response once, after
	// bounding — see Response.Verdict.
	resp.Notes = append(resp.Notes, plan.Warning)
	resp.Notes = append(resp.Notes, s.renameHazards(ctx, lookup, args.NewName)...)
	// Only the proven sites and the definition are edited by an apply; the
	// review half never is.
	grantSites := append([]RenameEdit(nil), plan.Apply...)
	grantSites = append(grantSites, *plan.Definition)
	if args.AllowHeuristic {
		grantSites = append(grantSites, plan.Review...)
	}
	if tok, note := s.grantRename(ctx, lookup.RunID, args.Name, args.NewName, dedupeSites(grantSites), args.AllowHeuristic && len(plan.Review) > 0); tok != "" {
		plan.PlanToken = tok
		if args.AllowHeuristic && len(plan.Review) > 0 {
			resp.Notes = append(resp.Notes, "To write the "+fmt.Sprint(len(plan.Apply))+
				" proven site(s), the definition and the "+fmt.Sprint(len(plan.Review))+
				" non-exact site(s), call rename again with apply=true, allow_heuristic=true and plan_token="+tok+
				" (single use, 15 minutes). The non-exact sites are not proven: review them first.")
		} else {
			resp.Notes = append(resp.Notes, "To write the "+fmt.Sprint(len(plan.Apply))+
				" proven site(s) and the definition, call rename again with apply=true and plan_token="+tok+
				" (single use, 15 minutes). Non-exact sites are written only if the preview sets allow_heuristic.")
		}
	} else if note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	resp.RenamePlan = &plan
	return s.reply(ctx, req, resp)
}

// maxHierarchySites bounds how many related declarations one rename adds.
const maxHierarchySites = 100

// hierarchySites lists the declarations a rename of a method must change with
// it: the interface or base-class method it implements or overrides, and the
// sibling implementations of that method. Renaming only one of them leaves the
// others no longer implementing the contract.
//
// A method-level IMPLEMENTS or EXTENDS edge (a compiler recorded it) keeps its
// own confidence. A relationship known only between the owning types (all a
// parser-only language has) is capped at high, so those declarations are
// listed for review and never applied unattended. Best effort: a failed read
// lists nothing.
func (s *Server) hierarchySites(ctx context.Context, runID int64, target registry.SymbolCandidate) []RenameEdit {
	if s.deps.Registry == nil || (target.Kind != "method" && target.Kind != "function") {
		return nil
	}
	reg := s.deps.Registry
	hier := registry.EdgeFilter{Kinds: hierarchyKinds}
	seen := map[int64]bool{target.ID: true}
	var out []RenameEdit
	add := func(path string, line int, conf, why string) {
		if len(out) < maxHierarchySites {
			out = append(out, RenameEdit{Path: path, Line: line, Confidence: conf, Why: why})
		}
	}
	capped := func(c string) string {
		if model.Confidence(c).Rank() > model.ConfidenceHigh.Rank() {
			return string(model.ConfidenceHigh)
		}
		return c
	}

	// Contract methods: what the target implements or overrides.
	type declared struct {
		sym  registry.SymbolCandidate
		conf string
	}
	var contracts []declared
	if up, _, err := reg.EdgePage(ctx, runID, target.ID, false, maxHierarchySites, 0, hier); err == nil {
		for _, e := range up {
			if e.DstID <= 0 || seen[e.DstID] {
				continue
			}
			if sym, ok, _ := reg.SymbolByID(ctx, runID, e.DstID); ok {
				seen[e.DstID] = true
				c := registry.SymbolCandidate{SymbolHit: sym}
				c.Owner = ownerOf(ctx, reg, runID, sym)
				contracts = append(contracts, declared{c, e.Confidence})
			}
		}
	}
	if target.Owner != "" {
		if supertypes, err := reg.Supertypes(ctx, runID, []string{target.Owner}); err == nil {
			for _, st := range supertypes[target.Owner] {
				stName, _, _ := strings.Cut(st, "<")
				if c, ok := s.methodOf(ctx, runID, stName, target.Name, seen); ok {
					seen[c.ID] = true
					contracts = append(contracts, declared{c, capped(string(model.ConfidenceHigh))})
				}
			}
		}
	}
	for _, c := range contracts {
		add(c.sym.FilePath, c.sym.StartLine, c.conf,
			fmt.Sprintf("declares %s, which %s implements or overrides", c.sym.Name, target.Name))
	}

	// Siblings: the other implementations of each contract method, and, when
	// the target is itself the contract, its implementations.
	roots := append([]declared{{target, string(model.ConfidenceHigh)}}, contracts...)
	for _, r := range roots {
		if down, _, err := reg.EdgePage(ctx, runID, r.sym.ID, true, maxHierarchySites, 0, hier); err == nil {
			for _, e := range down {
				if seen[e.SrcID] {
					continue
				}
				if sym, ok, _ := reg.SymbolByID(ctx, runID, e.SrcID); ok {
					seen[e.SrcID] = true
					add(sym.FilePath, sym.StartLine, e.Confidence,
						fmt.Sprintf("implements %s, like %s", r.sym.Name, target.Name))
				}
			}
		}
		if r.sym.Owner == "" {
			continue
		}
		owners, _, err := reg.SymbolCandidatesIn(ctx, runID, r.sym.Owner, r.sym.FilePath, 5)
		if err != nil {
			continue
		}
		for _, o := range owners {
			if o.Name != r.sym.Owner || o.FilePath != r.sym.FilePath {
				continue
			}
			subs, err := reg.SubtypeClosure(ctx, runID, o.ID, registry.EdgeFilter{}, false, maxHierarchySites, 0)
			if err != nil {
				continue
			}
			for _, h := range subs.Hits {
				if m, ok := s.methodOf(ctx, runID, h.SrcName, target.Name, seen); ok {
					seen[m.ID] = true
					add(m.FilePath, m.StartLine, capped(string(h.PathConfidence)),
						fmt.Sprintf("implements %s through %s", r.sym.Name, h.SrcName))
				}
			}
			break
		}
	}
	return out
}

// ownerOf names the type whose body encloses sym, from the candidates the
// registry holds for its name.
func ownerOf(ctx context.Context, reg *registry.Registry, runID int64, sym registry.SymbolHit) string {
	cands, _, err := reg.SymbolCandidatesIn(ctx, runID, sym.Name, sym.FilePath, 50)
	if err != nil {
		return ""
	}
	for _, c := range cands {
		if c.ID == sym.ID {
			return c.Owner
		}
	}
	return ""
}

// withoutPlanned drops from skipped the sites the plan itself changes or
// lists, so one line is never both edited and said to be left alone.
func withoutPlanned(skipped []RenameEdit, p RenamePlan) []RenameEdit {
	type key struct {
		p string
		l int
	}
	planned := map[key]bool{}
	for _, e := range append(append([]RenameEdit{}, p.Apply...), p.Review...) {
		planned[key{e.Path, e.Line}] = true
	}
	if p.Definition != nil {
		planned[key{p.Definition.Path, p.Definition.Line}] = true
	}
	out := skipped[:0:0]
	for _, e := range skipped {
		if !planned[key{e.Path, e.Line}] {
			out = append(out, e)
		}
	}
	return out
}

// sourceName is the name a row gives the symbol a relationship comes from:
// with its owner when the index knows one (Writer.AddEdge), so that the reader
// is not left to work out which AddEdge.
func sourceName(e registry.EdgeHit) string {
	if e.SrcQualified != "" {
		return e.SrcQualified
	}
	return e.SrcName
}

// skippedSites lists the references bound to the OTHER definitions that share
// target's name: the ones a rename of target leaves alone. Best effort: a
// failed read lists nothing, and the exact count stays in the binding note.
func (s *Server) skippedSites(ctx context.Context, runID int64, target registry.SymbolCandidate) []RenameEdit {
	others, _, err := s.deps.Registry.SymbolCandidates(ctx, runID, target.Name, maxSelectRows)
	if err != nil {
		return nil
	}
	var out []RenameEdit
	for _, o := range others {
		if o.ID == target.ID || len(out) >= maxSkippedSites {
			continue
		}
		hits, _, err := s.deps.Registry.EdgePage(ctx, runID, o.ID, true, maxSkippedSites-len(out), 0, registry.EdgeFilter{})
		if err != nil {
			continue
		}
		for _, e := range hits {
			out = append(out, RenameEdit{
				Path: e.EvidenceFile, Line: e.EvidenceLine, Confidence: e.Confidence,
				Why: fmt.Sprintf("bound to the other %s %s at %s:%d", o.Kind, o.Name, o.FilePath, o.StartLine),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// fillSiteText sets the source line of every site in the plan, reading each
// file once. Lines are redacted and clipped; an environment, key or
// credential file is never read. When name occurs once as a whole identifier
// on a site's line, the site also gets its columns.
func (s *Server) fillSiteText(p *RenamePlan, name string) {
	root := s.deps.Config.RepoRoot
	if root == "" {
		return
	}
	files := map[string][]string{}
	served := map[string][]string{} // the same lines, redacted as one text
	sources := map[string][]byte{}
	read := func(path string) []string {
		if lines, ok := files[path]; ok {
			return lines
		}
		var lines []string
		if path != "" && !security.IsSecretBearingPath(path) {
			if src, resolved, err := security.ReadFileContained(root, path, security.WithMaxBytes(s.maxServedFileBytes())); err == nil && !security.IsSecretBearingPath(resolved) {
				lines = strings.Split(string(src), "\n")
				red, _ := security.RedactExcerpt(path, string(src))
				served[path] = strings.Split(red, "\n")
				sources[path] = src
			}
		}
		files[path] = lines
		return lines
	}
	fill := func(e *RenameEdit) {
		lines := read(e.Path)
		if e.Line < 1 || e.Line > len(lines) {
			return
		}
		e.Text = clip(strings.TrimRight(served[e.Path][e.Line-1], "\r"), maxSiteTextBytes)
		if name == "" {
			return
		}
		// Locate with no column hint: one occurrence is the site, several are
		// ErrAmbiguous and yield none.
		offs, err := edit.Locate(sources[e.Path], e.Line, name, nil)
		if err != nil || len(offs) != 1 {
			return
		}
		lineStart := 0
		for _, l := range lines[:e.Line-1] {
			lineStart += len(l) + 1
		}
		e.Col = offs[0] - lineStart + 1
		e.EndCol = e.Col + len(name)
	}
	for _, list := range [][]RenameEdit{p.Apply, p.Review, p.Skipped} {
		for i := range list {
			fill(&list[i])
		}
	}
	if p.Definition != nil {
		fill(p.Definition)
	}
}

// dedupeSites drops repeated path:line sites, keeping the first.
func dedupeSites(in []RenameEdit) []RenameEdit {
	type key struct {
		p string
		l int
	}
	seen := map[key]bool{}
	out := in[:0:0]
	for _, e := range in {
		k := key{e.Path, e.Line}
		if !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

// applyRename writes the edits a preview's plan_token names.
func (s *Server) applyRename(ctx context.Context, req *sdk.CallToolRequest, args renameArgs) (*sdk.CallToolResult, *Response, error) {
	if !s.deps.Config.AllowEdits {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	if strings.TrimSpace(args.PlanToken) == "" {
		return failWith("invalid_argument",
			"Call rename without apply first and pass the plan_token it returns, then call rename again with apply=true.",
			"apply needs a plan_token from a preview")
	}
	files, err := s.applyRenameToken(ctx, args.PlanToken, args.AllowHeuristic)
	switch {
	case errors.Is(err, errRenameTokenUnknown), errors.Is(err, errRenameTokenExpired):
		return failEcho("invalid_argument",
			"Preview the rename again to get a fresh plan_token; each token works once and for 15 minutes.",
			"the plan_token was refused"+errEvidenceTail, err.Error())
	case errors.Is(err, errRenameHeuristic):
		return failEcho("invalid_argument",
			"Review the non-exact sites, then preview again with allow_heuristic=true and apply with allow_heuristic=true; nothing was written.",
			"the plan has non-exact sites"+errEvidenceTail, err.Error())
	case errors.Is(err, errRenameDelta):
		return failEcho("conflict",
			"The written files did not match the plan, so every file was restored and nothing changed. Preview the rename again and apply it by hand if it repeats.",
			"the applied rename failed its check"+errEvidenceTail, err.Error())
	case errors.Is(err, edit.ErrStale):
		return failEcho("stale_index",
			"A file changed after the preview, so nothing was written. Preview the rename again.",
			"a previewed file changed"+errEvidenceTail, err.Error())
	case err != nil:
		return failFrom(err, "apply rename: %v", err)
	}
	resp := &Response{Summary: fmt.Sprintf("Applied the previewed rename to %d file(s): %s. Only the previewed sites were edited; build and test, then re-index.",
		len(files), strings.Join(files, ", "))}
	resp.Notes = append(resp.Notes, renameWarning)
	return s.reply(ctx, req, resp)
}
