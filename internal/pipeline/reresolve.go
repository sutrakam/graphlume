package pipeline

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Which references an incremental pass resolves again
//
// THE REQUIREMENT. After an incremental pass the graph must be the one a full
// index of the same tree would build, and the pass must cost what changed, not
// what the repository holds. Resolution binds only references marked pending,
// so the whole question is which references to mark.
//
// Selecting only "the references in changed files, and the references bound to
// a definition in one" is not enough. Everything else would keep its old outcome, and three kinds
// of reference would be left wrong: one that had found nothing and now would (a
// file added a definition of its name: 0 edges where a full index has 4), one
// that had found something through a file that now says otherwise (a barrel
// dropped an export, a DESCRIPTION was deleted, a function's return type
// changed), and one whose class lost or gained a supertype. `resolve
// --re-resolve` reset only the 'resolved' ones, so it repaired none of the
// first kind either.
//
// THE UNIT IS A FILE. A reference is reset by resetting its whole file
// (registry.ResetFileResolutions), never alone: the call that typed a variable
// is looked up among the calls bound in the same pass over the same file, and
// two references on one line share one edge row. A file is selected when any
// one of these holds:
//
//  1. It changed or was added. (It is re-parsed.)
//  2. It holds a reference that is pending for any reason, or evidences an
//     edge that touched a definition of a changed or deleted file. Replacing a
//     file resets the references bound into it, and those references' files
//     must then be resolved whole, not one reference at a time.
//  3. It references, by name or by any segment of a receiver or of an import,
//     a name whose DEFINITIONS changed: a definition added, removed, or
//     changed in any field a candidate is judged by (registry.SymbolSignature).
//     This is what binds a new definition's old callers (7a) and unbinds a
//     deleted one's (7e), in any outcome: resolved, ambiguous or unresolved.
//     A file whose definitions changed only in their bodies changes no
//     signature, so an ordinary edit selects nothing here.
//  4. It depends on a changed file in a way names do not show:
//     - it imports the file, or imports through one that re-exports it (a Dart
//       or TypeScript barrel, a sourced script, a C header), when that file
//       was added, deleted, or changed what it imports;
//     - a package the repository declares (an R DESCRIPTION) appeared, went or
//       moved: every reference qualified by that package name;
//     - it holds a call bound to a definition whose declared return type names
//       a changed type (the producer a variable's type is read from);
//     - a dependency a manifest declares appeared or went: every file whose
//       imports name it;
//     - the repository's layout moved: a file stem or a directory appeared or
//       went (every reference or import that names it), a project marker
//       appeared or went (every file under it, and every reference to a name
//       defined under it), or a go.mod or __init__.py did (every Go or Python
//       file: the whole class, because module and package roots decide how
//       every import of the language reads, and that is not scoped by name).
//  5. It is in the incremental group of a file that was added, deleted, or
//     changed what it defines (infer.Specs.IncrementalGroup): the other files
//     of a Go, Java or Kotlin package directory, or of a C# namespace, see
//     its definitions without importing it. The files importing the group
//     are chosen with it. A body-only edit changes nothing the group sees and
//     selects nothing here.
//  6. Its class's ancestry moved. This one cannot be known before resolving,
//     because the EXTENDS edge that says so is what resolution writes. So the
//     selected files are resolved, the supertype relations they evidence are
//     compared with what they were, and the members of every supertype that
//     came or went (with their own ancestors) become changed names for rule 3.
//     That repeats until nothing moves, or a bound on rounds is hit, past which
//     every file is resolved again rather than leave the answer unconverged.
//
// What a file is reset to is what a first resolve sees: every reference
// pending and none of the resolver's edges. A reference a compiler settled is
// left alone, because resolution does not re-create it; the compiler passes
// that do run after resolution.
//
// Being selected is not being rewritten: an unchanged file is resolved
// without a reset first and left alone when its answers have not moved
// (unchanged_answers.go).
//
// COST. Rules 1, 2 and 4 cost what changed. Rule 5 compares paths, and for
// a C# change reads the stored text of the run's C# files. Rule 3 reads the run's distinct
// receivers and imports once (an index scan) when a signature changed, which a
// body-only edit never does, and selects only the files that name one of the
// changed names. Rule 6 costs a second resolve when, and only when, a
// supertype relation actually moved.

// maxAncestryRounds bounds rule 6. Each round can only follow supertype
// relations that the previous one changed, so real code settles in one or two.
const maxAncestryRounds = 4

// reresolvePlan is what an incremental pass knows about its changes before and
// after writing them, for choosing what to resolve again.
type reresolvePlan struct {
	kinds map[string]ChangeKind

	before map[string]registry.FileSnapshot
	after  map[string]registry.FileSnapshot

	// touching is the files evidencing an edge into a changed or deleted
	// file's definitions, read before the cascade removed it.
	touching []string
	// inheritance is the supertype relations touching changed and deleted
	// files, read before they were replaced.
	inheritance []registry.InheritancePair
	// oldPaths is the run's file list before the pass; read only when files
	// are added or deleted, which is when the layout can move.
	oldPaths []string

	// cutoff holds the modified files whose summary hash did not change (v2):
	// rules 3-5 have nothing to learn from them.
	cutoff map[string]bool
	// durable holds the changed files that take the coarse path under v2:
	// vendored and generated files (durable.go).
	durable map[string]bool
	// lazy (v2): the old snapshot and inheritance of a modified file are read
	// just before it is replaced, and only when its summary changed.
	lazy bool

	// namespacesBefore holds the namespace groups a modified or deleted C#
	// file declared before the pass (rule 5).
	namespacesBefore map[string][]string
	// configBefore holds the fields the resolver reads of a modified layout
	// config file (package.json, composer.json, tsconfig), as the index held
	// them before the pass; see rule 7 in reresolve_config.go.
	configBefore map[string]string
}

// planReresolve reads what the committed run holds for the files a pass is
// about to replace or delete.
func planReresolve(ctx context.Context, reg *registry.Registry, runID int64, changes []FileChange) (*reresolvePlan, error) {
	return planReresolveFor(ctx, reg, runID, changes, EngineV1)
}

// planReresolveFor is planReresolve under an engine. A pass with no changes
// (a backlog step) plans the same under both.
func planReresolveFor(ctx context.Context, reg *registry.Registry, runID int64, changes []FileChange, engine Engine) (*reresolvePlan, error) {
	p := &reresolvePlan{
		kinds:   map[string]ChangeKind{},
		before:  map[string]registry.FileSnapshot{},
		after:   map[string]registry.FileSnapshot{},
		cutoff:  map[string]bool{},
		durable: map[string]bool{},
		lazy:    engine.V2(),

		namespacesBefore: map[string][]string{},
	}
	var specs *infer.Specs
	var old []string
	layoutMoves := false
	for _, ch := range changes {
		switch ch.Kind {
		case ChangeAdded:
			layoutMoves = true
		case ChangeDeleted:
			layoutMoves = true
		case ChangeModified:
		default:
			continue
		}
		p.kinds[ch.Path] = ch.Kind
		if ch.Kind != ChangeAdded {
			if specs == nil {
				specs = infer.NewSpecs()
			}
			if specs.GroupsByNamespace(ch.Path) {
				text, ok, err := reg.FileText(ctx, runID, ch.Path)
				if err != nil {
					return nil, err
				}
				if ok {
					p.namespacesBefore[ch.Path] = infer.DeclaredNamespaces(text)
				}
			}
		}
		if ch.Kind == ChangeModified {
			if err := p.noteLayoutConfigBefore(ctx, reg, runID, ch.Path); err != nil {
				return nil, err
			}
		}
		if ch.Kind == ChangeAdded || (p.lazy && ch.Kind == ChangeModified) {
			continue
		}
		snap, ok, err := reg.SnapshotFile(ctx, runID, ch.Path)
		if err != nil {
			return nil, err
		}
		if ok {
			p.before[ch.Path] = snap
			old = append(old, ch.Path)
		}
	}
	if len(p.kinds) == 0 {
		return p, nil
	}
	var err error
	// v1 reads, before the cascade, every file with an edge into a changed or
	// deleted file. v2 keeps the ids of surviving definitions, so for a changed
	// file ReplaceFile reports exactly the files that lost an edge
	// (ReplaceReport.Touching, added by notePlaced); only deleted files are
	// read here.
	pre := old
	if engine.V2() {
		pre = nil
		for _, path := range old {
			if p.kinds[path] == ChangeDeleted {
				pre = append(pre, path)
			}
		}
	}
	if p.touching, err = reg.EdgeEvidenceTouching(ctx, runID, pre); err != nil {
		return nil, err
	}
	if p.inheritance, err = reg.HeuristicInheritance(ctx, runID, old); err != nil {
		return nil, err
	}
	if layoutMoves {
		files, err := reg.RunFiles(ctx, runID)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			p.oldPaths = append(p.oldPaths, f.Path)
		}
	}
	return p, nil
}

// noteBefore (v2) compares the file's stored summary with the new one. Equal:
// the file is a cutoff and its old state is not read. Different or unknown:
// its old snapshot and inheritance are read now, before the replace
// overwrites them.
func (p *reresolvePlan) noteBefore(ctx context.Context, reg *registry.Registry, runID int64, path, summary string) error {
	if !p.lazy || p.kinds[path] != ChangeModified {
		return nil
	}
	stored, ok, err := reg.StoredFileHashes(ctx, runID, path)
	if err != nil {
		return err
	}
	if ok && stored.Summary != "" && stored.Summary == summary && !p.durable[path] {
		p.cutoff[path] = true
		return nil
	}
	snap, found, err := reg.SnapshotFile(ctx, runID, path)
	if err != nil {
		return err
	}
	if found {
		p.before[path] = snap
	}
	inh, err := reg.HeuristicInheritance(ctx, runID, []string{path})
	if err != nil {
		return err
	}
	p.inheritance = append(p.inheritance, inh...)
	return nil
}

// noteWritten records a replaced or added file's new definitions and imports.
func (p *reresolvePlan) noteWritten(f model.File, symbols []model.Symbol, imports []registry.Import) {
	snap := registry.FileSnapshot{Path: f.Path, Language: f.Language, Imports: imports}
	for _, s := range symbols {
		if string(s.Kind) == registry.FileCallerKind {
			continue
		}
		snap.Symbols = append(snap.Symbols, registry.SignatureOf(s))

	}
	p.after[f.Path] = snap
}

// notePlaced adds the files a v2 in-place replacement reported as having lost
// an edge, to be resolved again with the rest.
func (p *reresolvePlan) notePlaced(rep registry.ReplaceReport) {
	p.touching = append(p.touching, rep.Touching...)
}

// foldedLanguages are the languages whose names resolution compares without
// case (infer.LanguageSpec.FoldNames).
var foldedLanguages = []string{"powershell"}

// implicitNameLanguages are the languages in which a reference also looks up
// a name it does not spell (infer.CallTraits.ObjectsAreCallable: a call on a
// Scala object is a call of its apply). A change to that name selects every
// file of the language.
var implicitNameLanguages = map[string][]string{"apply": {"scala"}}

// passThroughLanguages are the languages in which what a file imports is seen
// by its importers too: export and part in Dart, sourcing in the shells,
// #include in the shaders (infer.LanguageSpec.TransitiveImports). A file of any
// other language is one where it re-exports (registry.FilesReExporting): a
// TypeScript barrel, a D public import.
var passThroughLanguages = map[string]bool{
	"dart": true, "bash": true, "powershell": true, "glsl": true, "hlsl": true,
}

// passThroughExts are files whose importers also see what they import: C and
// C++ headers.
var passThroughExts = map[string]bool{
	".h": true, ".hh": true, ".hpp": true, ".hxx": true, ".h++": true, ".inc": true,
	".ipp": true, ".tpp": true, ".cuh": true,
}

// moduleStems are file stems that stand for their directory when imported.
var moduleStems = map[string]bool{
	"__init__": true, "index": true, "mod": true, "lib": true, "main": true, "init": true, "package": true,
}

// projectMarkers mirrors internal/resolve/infer/layout.go, which decides from
// them where one project of a monorepo ends.
var projectMarkers = map[string]bool{
	"package.json": true, "tsconfig.json": true, "deno.json": true, "deno.jsonc": true,
	"go.mod": true, "go.work": true, "pyproject.toml": true, "requirements.txt": true,
	"setup.py": true, "setup.cfg": true, "Pipfile": true, "pom.xml": true,
	"build.gradle": true, "build.gradle.kts": true, "Cargo.toml": true,
	"composer.json": true, "Gemfile": true, "Package.swift": true, "pubspec.yaml": true,
	"mix.exs": true, "rebar.config": true, "compile_commands.json": true,
	"CMakeLists.txt": true, "meson.build": true,
}

// selection is the files chosen for one round, by id.
type selection map[int64]struct{}

func (s selection) add(ids ...int64) {
	for _, id := range ids {
		s[id] = struct{}{}
	}
}

// from adds ids to the selection and, when ctx carries a SelectionTrace,
// records that rule chose them.
func (s selection) from(ctx context.Context, rule string, byID map[int64]registry.FileRef, ids ...int64) {
	s.add(ids...)
	t := selectionTraceFrom(ctx)
	if t == nil || len(ids) == 0 {
		return
	}
	paths := make([]string, 0, len(ids))
	for _, id := range ids {
		if f, ok := byID[id]; ok {
			paths = append(paths, f.Path)
		}
	}
	t.note(rule, paths...)
}

func (s selection) sorted() []int64 {
	out := make([]int64, 0, len(s))
	for id := range s {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// reresolveIncremental selects, resets and resolves; see the comment at the
// top of this file. It returns the paths of the files resolved again.
//
// Resolve runs at least once even when nothing is selected: its run-wide
// passes (route mounts, endpoint handlers, client calls, deployment units)
// must see a file that was added or deleted whether or not it holds a
// reference.
func reresolveIncremental(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	p *reresolvePlan,
	routesTouched registry.RouteLangs,
	lim resolveLimit,
) ([]string, error) {
	files, err := reg.RunFiles(ctx, runID)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]registry.FileRef, len(files))
	byID := make(map[int64]registry.FileRef, len(files))
	for _, f := range files {
		byPath[f.Path] = f
		byID[f.ID] = f
	}

	sel := selection{}

	// Rules 1 and 2.
	pending, err := reg.FilesWithPendingReferences(ctx, runID)
	if err != nil {
		return nil, err
	}
	sel.from(ctx, "pending", byID, pending...)
	// Files an earlier step selected and did not reach. Taken first (see
	// orderFirst below) when this step takes the queue at all.
	var queued []string
	var queuedIDs []int64
	if lim.backlog != nil {
		var err error
		if queued, _, err = lim.backlog.load(ctx); err != nil {
			return nil, fmt.Errorf("read the resolve queue: %w", err)
		}
	}
	if lim.take {
		for _, path := range queued {
			if f, ok := byPath[path]; ok {
				sel.from(ctx, "backlog", byID, f.ID)
				queuedIDs = append(queuedIDs, f.ID)
			}
		}
	}
	var changedIDs []int64
	for path := range p.after {
		if f, ok := byPath[path]; ok {
			changedIDs = append(changedIDs, f.ID)
		}
	}
	sort.Slice(changedIDs, func(i, j int) bool { return changedIDs[i] < changedIDs[j] })
	for path := range p.after {
		if f, ok := byPath[path]; ok {
			sel.from(ctx, "changed", byID, f.ID)
		}
	}
	for _, path := range p.touching {
		if f, ok := byPath[path]; ok {
			sel.from(ctx, "touching", byID, f.ID)
		}
	}

	// Rules 3 and 4, from what changed.
	names := map[string]struct{}{}
	deps := map[string]struct{}{}
	tokens := map[string]struct{}{}     // layout segments, lower-case
	importKeys := map[string]struct{}{} // what an import of a changed file ends with, lower-case
	classes := map[string]struct{}{}    // languages re-resolved whole
	var subtrees []string

	changed := make([]string, 0, len(p.kinds))
	for path := range p.kinds {
		changed = append(changed, path)
	}
	sort.Strings(changed)

	// Changes replaced by a pass that never re-resolved them (it died, or ran
	// without resolving): their rows are still queued. Their callers are
	// chosen as rule 3 chooses them, from the names the file defined before
	// (kept with the row) and the names it defines now; the import rule is
	// applied as for an added file, since what changed is not known.
	leftovers, err := reg.QueuedChanges(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read queued changes: %w", err)
	}
	var recovered []string
	for _, c := range leftovers {
		if _, inPlan := p.kinds[c.Path]; inPlan {
			continue
		}
		recovered = append(recovered, c.Path)
		for _, n := range c.NamesBefore {
			names[n] = struct{}{}
		}
		for _, k := range importKeysOf(c.Path) {
			importKeys[k] = struct{}{}
		}
		if f, ok := byPath[c.Path]; ok {
			sel.from(ctx, "recovered", byID, f.ID)
			syms, err := reg.FileSymbols(ctx, f.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range syms {
				if s.Kind != registry.FileCallerKind && s.Kind != string(model.KindConfiguration) &&
					s.Kind != string(model.KindLocale) && s.Kind != string(model.KindHeading) {
					names[s.Name] = struct{}{}
				}
			}
		}
	}
	var grouped []string // rule 5: changes whose group sees what changed
	for _, rel := range changed {
		if p.cutoff[rel] {
			continue
		}
		kind := p.kinds[rel]
		before, after := p.before[rel], p.after[rel]
		refNames := referenceableNames(before, after)
		if kind != ChangeModified || len(refNames) > 0 {
			grouped = append(grouped, rel)
		}
		for _, n := range refNames {
			names[n.Name] = struct{}{}
			if n.Kind == string(model.KindTypeAlias) && (before.Language == "swift" || after.Language == "swift") {
				// A Swift typealias decides which overloads take a trailing
				// closure (registry settleSwiftTypes), and no call spells it.
				classes["swift"] = struct{}{}
			}
			if n.Name == "init" && (before.Language == "swift" || after.Language == "swift") {
				// A Swift initialiser is called by its type's name.
				if owner := ownerOfFQN(n.FQN); owner != "" {
					names[owner] = struct{}{}
				}
			}
			if n.Kind == "dependency" {
				deps[strings.ToLower(n.Name)] = struct{}{}
			}
		}
		if kind != ChangeModified || !sameImports(before.Imports, after.Imports) {
			// Nothing imports a note or a data file; a manifest stands for its
			// directory.
			if !infer.HoldsNoModule(rel) || projectMarkers[path.Base(rel)] {
				for _, k := range importKeysOf(rel) {
					importKeys[k] = struct{}{}
				}
			}
			if before.Language == "cmake" || after.Language == "cmake" {
				// What a CMakeLists.txt includes is run before every directory
				// below it, and nothing in those files names it.
				classes["cmake"] = struct{}{}
			}
		}
		if kind == ChangeModified {
			continue
		}
		dir, base := path.Dir(rel), path.Base(rel)
		if dir == "." {
			dir = ""
		}
		switch base {
		case "go.mod", "go.work":
			classes["go"] = struct{}{}
		case "__init__.py", "__init__.pyi":
			classes["python"] = struct{}{}
		}
		if (projectMarkers[base] || strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".sln")) && dir != "" {
			subtrees = append(subtrees, dir)
		}
	}
	if len(grouped) > 0 {
		ids, keysOfGroups, err := groupSelection(ctx, reg, runID, p, files, grouped)
		if err != nil {
			return nil, err
		}
		sel.from(ctx, "group", byID, ids...)
		for _, k := range keysOfGroups {
			importKeys[k] = struct{}{}
		}
	}
	for t := range layoutTokens(p.oldPaths, files, len(p.oldPaths) > 0) {
		tokens[t] = struct{}{}
	}
	for _, dir := range subtrees {
		under, err := reg.SymbolNamesUnder(ctx, runID, dir)
		if err != nil {
			return nil, err
		}
		for _, n := range under {
			names[n] = struct{}{}
		}
		for _, f := range files {
			if strings.HasPrefix(f.Path, dir+"/") {
				sel.from(ctx, "marker-subtree", byID, f.ID)
			}
		}
	}
	for n := range names {
		for _, lang := range implicitNameLanguages[n] {
			classes[lang] = struct{}{}
		}
	}
	// Rule 7: a file the resolver reads for its layout. Without the root
	// Resolve reads none of them, so none can rebind anything.
	if lim.root != "" {
		if err := layoutConfigClasses(ctx, reg, runID, p, changed, classes); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		if _, ok := classes[f.Language]; ok {
			sel.from(ctx, "language-class", byID, f.ID)
		}
	}

	// v2: a name with more definitions than the candidate cap, before and
	// after the pass, binds only inside the scopes pickCapped narrows to, so
	// only the files in those scopes need it (crossing.go). Files that came
	// or went do not widen it: the scopes are read under the layout before
	// the pass and the one after. Not when a marker moved a subtree or a
	// queued change contributed names: the origins of those names are not
	// all known here.
	wideNames := names
	if p.lazy && len(recovered) == 0 && len(subtrees) == 0 && len(names) > 0 {
		wide, scoped, err := splitCrossing(ctx, reg, runID, p, changed, names)
		if err != nil {
			return nil, err
		}
		if len(scoped) > 0 {
			paths, depNames, err := reg.RunLayout(ctx, runID)
			if err != nil {
				return nil, err
			}
			// The binding before the pass read the old layout, the one after
			// reads the new: a file whose binding can change is in scope under
			// one of them.
			layouts := []*infer.Layout{infer.NewLayout(paths, depNames)}
			if len(p.oldPaths) > 0 {
				layouts = append(layouts, infer.NewLayout(p.oldPaths, depNames))
			}
			ids, err := scopedSelection(ctx, reg, runID, layouts, byID, scoped)
			if err != nil {
				return nil, err
			}
			sel.from(ctx, "crossing", byID, ids...)
		}
		wideNames = wide
	}
	byName, err := filesNaming(ctx, reg, runID, files, keys(wideNames), keys(tokens))
	if err != nil {
		return nil, err
	}
	sel.from(ctx, "names", byID, byName...)

	if len(names) > 0 {
		ids, err := reg.FilesBoundToReturnTypes(ctx, runID, keys(names))
		if err != nil {
			return nil, err
		}
		sel.from(ctx, "return-types", byID, ids...)
	}

	importers, err := filesImporting(ctx, reg, runID, byID, wideNames, tokens, deps, importKeys)
	if err != nil {
		return nil, err
	}
	sel.from(ctx, "importers", byID, importers...)

	// The Go router mounts read only Go files and go.mod; with none of them
	// changed they would rewrite what is there. See ResolveOptions.
	goChanged := false
	for _, rel := range append(append([]string(nil), changed...), recovered...) {
		if strings.HasSuffix(rel, ".go") || path.Base(rel) == "go.mod" || path.Base(rel) == "go.work" {
			goChanged = true
			break
		}
	}

	// Resolve, then follow any ancestry that moved (rule 6).
	var deferred []string
	deferredIDs := map[int64]struct{}{}
	done := selection{}
	inheritanceBefore := p.inheritance
	extraPaths := make([]string, 0, len(changed))
	for _, rel := range changed {
		if !p.cutoff[rel] {
			extraPaths = append(extraPaths, rel)
		}
	}
	consumedPaths := append(append([]string(nil), changed...), recovered...)
	// The run-wide binders read the whole run, so a pass runs them once,
	// when its queue is empty (settleOwed): a step only records them.
	stepOwed := registry.ResolveOwed{Binders: true, GoMounts: goChanged, RouteMounts: routesTouched}
	// Each round, the unchanged files whose answers are compared once the
	// others are resolved (unchanged_answers.go). The round that takes the ones
	// that moved is not one that followed an ancestry, so each comparison
	// allows one more, up to as many again.
	moving := append(append([]int64(nil), changedIDs...), pending...)
	lastRound := maxAncestryRounds
	for round := 0; round == 0 || len(sel) > 0; round++ {
		if round == lastRound {
			// Still moving after the bound: resolve everything not yet
			// resolved, so the result is converged even if the pass is not
			// cheap. Real hierarchies do not get here.
			for _, f := range files {
				if _, ok := done[f.ID]; !ok {
					sel.from(ctx, "converge-all", byID, f.ID)
				}
			}
		}
		ids := sel.sorted()
		if round == 0 {
			ids = orderFirst(ids, queuedIDs, changedIDs, pending)
		}
		if round == 0 && lim.cap > 0 && len(ids) > lim.cap {
			for _, id := range ids[lim.cap:] {
				deferred = append(deferred, byID[id].Path)
				deferredIDs[id] = struct{}{}
			}
			ids = ids[:lim.cap]
		}
		var compare []int64
		if round < lastRound {
			first := make(map[int64]bool, len(moving))
			for _, id := range moving {
				first[id] = true
			}
			if ids, compare = splitUnchanged(ids, byID, first); len(compare) > 0 && lastRound < 2*maxAncestryRounds {
				lastRound++
			}
		}
		paths := make([]string, 0, len(ids)+len(extraPaths))
		for _, id := range ids {
			paths = append(paths, byID[id].Path)
		}
		paths = append(paths, extraPaths...)

		old, err := reg.HeuristicInheritance(ctx, runID, paths)
		if err != nil {
			return nil, err
		}
		old = append(old, inheritanceBefore...)
		if lim.backlog != nil {
			// What this step leaves (and everything still owed from before)
			// is committed with the resets that start it: stopping anywhere
			// from here loses no file. The changed rows whose names chose this
			// selection are consumed by the same commit.
			//
			// The files reset here are queued too, with the run-wide passes
			// the step owes: their references are pending and their edges gone
			// until Resolve below commits, and a process that dies before
			// then leaves nothing else naming them, so the next pass would
			// find no change and leave them unbound. The save after the last
			// round takes them off again.
			owe := append([]string(nil), deferred...)
			if !lim.take {
				owe = append(append([]string(nil), queued...), deferred...)
			}
			owe = append(owe, paths[:len(ids)]...)
			for _, id := range compare {
				owe = append(owe, byID[id].Path)
			}
			owed := lim.owed.Or(owedFor(deferred)).Or(stepOwed).Or(owedFor(paths[:len(ids)]))
			consumed := consumedPaths
			if round > 0 {
				consumed = nil
			}
			if _, _, err := reg.ResetAndQueue(ctx, runID, ids, owe, owed, consumed); err != nil {
				return nil, fmt.Errorf("reset and queue: %w", err)
			}
		} else if _, _, err := reg.ResetFileResolutions(ctx, runID, ids); err != nil {
			return nil, err
		}
		ropts := ResolveOptions{SkipGoMounts: !goChanged, SkipRouteMounts: routesTouched == 0, RouteLangs: routesTouched, SkipRunWide: true, RepoRoot: lim.root}
		if lim.cap > 0 {
			// Only what this step took. Without it Resolve would bind every
			// pending reference in the run, including those of the files just
			// left for the next step, and the cap would bound the resets only.
			ropts.Files = append([]int64(nil), ids...)
		}
		// A later round may only compare. Resolve given no files would take
		// every pending reference of the run.
		if round == 0 || len(ids) > 0 {
			if _, err := Resolve(ctx, reg, runID, ropts); err != nil {
				return nil, err
			}
		}
		for _, id := range ids {
			done[id] = struct{}{}
		}
		if round == lastRound {
			break
		}
		sel = selection{}
		// The files compared this round, which saw what it moved.
		judged := make(map[int64]bool, len(compare))
		moving = nil
		if len(compare) > 0 {
			moving, err = movedAnswers(ctx, reg, runID, compare, ResolveOptions{RepoRoot: lim.root})
			if err != nil {
				return nil, err
			}
			sel.add(moving...)
			for _, id := range compare {
				judged[id] = true
			}
		}
		now, err := reg.HeuristicInheritance(ctx, runID, paths)
		if err != nil {
			return nil, err
		}
		moved := movedSupertypes(old, now)
		inheritanceBefore, extraPaths = nil, nil
		if len(moved) == 0 {
			continue // with the files whose answers moved, if any
		}
		members, err := ancestryMembers(ctx, reg, runID, moved, old)
		if err != nil {
			return nil, err
		}
		next, err := filesNaming(ctx, reg, runID, files, members, nil)
		if err != nil {
			return nil, err
		}
		for _, id := range next {
			if _, ok := done[id]; !ok && !judged[id] {
				if _, def := deferredIDs[id]; !def {
					sel.from(ctx, "ancestry", byID, id)
				}
			}
		}
	}

	// What this step left is all that is owed now; with nothing left the
	// backlog is gone. A deferred Go file is a type check still to run.
	if lim.backlog != nil {
		left := deferred
		if !lim.take {
			// Not this step's queue to settle: keep it as it was.
			left = append(append([]string(nil), queued...), deferred...)
		}
		if err := lim.backlog.save(ctx, left, lim.owed.Or(owedFor(deferred)).Or(stepOwed)); err != nil {
			return nil, fmt.Errorf("record the files left for the next step: %w", err)
		}
	} else if err := RunWideBinders(ctx, reg, runID, ResolveOptions{SkipGoMounts: !goChanged, SkipRouteMounts: routesTouched == 0, RouteLangs: routesTouched}); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(done))
	for id := range done {
		if f, ok := byID[id]; ok {
			out = append(out, f.Path)
		}
	}
	sort.Strings(out)
	return out, nil
}

// groupSelection is rule 5: the files sharing an incremental group with one
// of the changed paths, and the import keys that name those groups (the last
// segment of a package directory or of a namespace), for the import rule to
// choose the group's importers. A group of one file has no other member and
// adds no key: the file's own importers are the import rule's already.
func groupSelection(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	p *reresolvePlan,
	files []registry.FileRef,
	changed []string,
) ([]int64, []string, error) {
	specs := infer.NewSpecs()
	packages := map[string]struct{}{}
	namespaces := map[string]struct{}{}
	for _, rel := range changed {
		if specs.GroupsByNamespace(rel) {
			for _, g := range p.namespacesBefore[rel] {
				namespaces[g] = struct{}{}
			}
			if p.kinds[rel] == ChangeDeleted {
				continue
			}
			text, ok, err := reg.FileText(ctx, runID, rel)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				for _, g := range infer.DeclaredNamespaces(text) {
					namespaces[g] = struct{}{}
				}
			}
			continue
		}
		if g := specs.IncrementalGroup(rel); strings.HasPrefix(g, "package:") {
			packages[g] = struct{}{}
		}
	}
	importKeys := map[string]struct{}{}
	for g := range packages {
		if d := path.Base(strings.TrimPrefix(g, "package:")); d != "." && d != "/" {
			importKeys[strings.ToLower(d)] = struct{}{}
		}
	}
	for g := range namespaces {
		name := strings.TrimPrefix(g, "namespace:")
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		if name != "" {
			importKeys[strings.ToLower(name)] = struct{}{}
		}
	}
	// Only a file whose index holds every segment of a namespace can declare
	// it, so the stored text (a decode per file) is read for those alone and
	// not for every C# file of the run.
	var holding map[int64]struct{}
	if len(namespaces) > 0 {
		sets := make([][]string, 0, len(namespaces))
		for g := range namespaces {
			sets = append(sets, strings.Split(strings.TrimPrefix(g, "namespace:"), "."))
		}
		ids, ok, err := reg.FilesHoldingWords(ctx, runID, sets)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			holding = ids
		}
	}
	var ids []int64
	for _, f := range files {
		if specs.GroupsByNamespace(f.Path) {
			if len(namespaces) == 0 {
				continue
			}
			if holding != nil {
				if _, may := holding[f.ID]; !may {
					continue
				}
			}
			text, ok, err := reg.FileText(ctx, runID, f.Path)
			if err != nil {
				return nil, nil, err
			}
			if !ok {
				continue
			}
			for _, g := range infer.DeclaredNamespaces(text) {
				if _, hit := namespaces[g]; hit {
					ids = append(ids, f.ID)
					break
				}
			}
			continue
		}
		if len(packages) == 0 {
			continue
		}
		if _, hit := packages[specs.IncrementalGroup(f.Path)]; hit {
			ids = append(ids, f.ID)
		}
	}
	return ids, keys(importKeys), nil
}

// changedNames is the definitions present in one version of a file and not
// the other, compared by signature. A file whose language changed counts
// every definition of both versions.
func changedNames(before, after registry.FileSnapshot) []registry.SymbolSignature {
	if before.Language != after.Language {
		return append(append([]registry.SymbolSignature(nil), before.Symbols...), after.Symbols...)
	}
	count := map[string]int{}
	for _, s := range before.Symbols {
		count[s.Key()]++
	}
	for _, s := range after.Symbols {
		count[s.Key()]--
	}
	var out []registry.SymbolSignature
	for _, s := range before.Symbols {
		if count[s.Key()] > 0 {
			out = append(out, s)
		}
	}
	for _, s := range after.Symbols {
		if count[s.Key()] < 0 {
			out = append(out, s)
		}
	}
	return out
}

// referenceableNames is changedNames without the configuration keys, locale
// files and section titles. No reference in code binds to one, so a changed key or
// translation file cannot rebind any file;
// the code that reads it is linked by the configuration pass, which an edit
// to a configuration file already triggers. Selecting by such a name matched
// every source file that merely contained the word: adding .mcp.json with an
// "mcpServers" key re-resolved sixty Go files and then type-checked the whole
// module, fourteen seconds after `graphlume init` had finished.
//
// The section titles of a document are left out for the same reason, and are no
// candidates either (registry.CandidateCache): 157 notes titled "Load the
// items" and the like resolved most of a repository again.
func referenceableNames(before, after registry.FileSnapshot) []registry.SymbolSignature {
	var out []registry.SymbolSignature
	for _, n := range changedNames(before, after) {
		if n.Kind != string(model.KindConfiguration) && n.Kind != string(model.KindLocale) && n.Kind != string(model.KindHeading) {
			out = append(out, n)
		}
	}
	return out
}

func sameImports(a, b []registry.Import) bool {
	key := func(imps []registry.Import) []string {
		out := make([]string, 0, len(imps))
		for _, i := range imps {
			// Where an import holds is part of it: one moved from a function to
			// the top of the file binds the calls of every other function.
			out = append(out, i.Path+"\x00"+i.Alias+"\x00"+strconv.Itoa(len(i.Scopes)))
		}
		sort.Strings(out)
		return out
	}
	ka, kb := key(a), key(b)
	if len(ka) != len(kb) {
		return false
	}
	for i := range ka {
		if ka[i] != kb[i] {
			return false
		}
	}
	return true
}

// importKeysOf is what an import naming this file ends with: its stem, and
// for a file that stands for its directory, the directory's name.
func importKeysOf(p string) []string {
	base := path.Base(p)
	stem := strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
	out := []string{stem}
	if moduleStems[stem] {
		if d := path.Base(path.Dir(p)); d != "." && d != "/" {
			out = append(out, strings.ToLower(d))
		}
	}
	return out
}

// segments splits an import path, a receiver or a qualified name into the
// names it is written with, lower-cased.
func segments(s string) []string {
	return registry.NameSegments(s)
}

// lastSegments is the names the final element of an import path is written
// with ("foo.js" gives foo and js; "com.x.Later" gives com, x and later).
func lastSegments(s string) []string {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	return segments(s)
}

// layoutTokens is the file stems and directory names present in one file list
// and not the other: what infer.Layout answers HasStem, HasDirNamed and
// HasDirEnding from. Lower-case, as the layout compares them.
func layoutTokens(oldPaths []string, now []registry.FileRef, moved bool) map[string]struct{} {
	out := map[string]struct{}{}
	if !moved {
		return out
	}
	facts := func(paths []string) map[string]struct{} {
		m := map[string]struct{}{}
		for _, p := range paths {
			base := path.Base(p)
			if !infer.HoldsNoModule(base) {
				m["stem\x00"+strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))] = struct{}{}
			}
			d := path.Dir(p)
			for d != "." && d != "/" && d != "" {
				m["dir\x00"+d] = struct{}{}
				d = path.Dir(d)
			}
		}
		return m
	}
	newPaths := make([]string, 0, len(now))
	for _, f := range now {
		newPaths = append(newPaths, f.Path)
	}
	a, b := facts(oldPaths), facts(newPaths)
	diff := func(x, y map[string]struct{}) {
		for k := range x {
			if _, ok := y[k]; ok {
				continue
			}
			kind, v, _ := strings.Cut(k, "\x00")
			// A directory path key names the full path so unchanged ancestors
			// match both sides, but only the directory's own base name is new
			// or gone; splitting ancestor segments would re-resolve every file
			// whose imports or receivers share a parent folder name.
			if kind == "dir" {
				v = path.Base(v)
			}
			for _, s := range segments(v) {
				out[s] = struct{}{}
			}
		}
	}
	diff(a, b)
	diff(b, a)
	return out
}

// filesNaming is rule 3: the files with a reference written with one of names,
// or on a receiver one of whose segments is one of names or tokens.
func filesNaming(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	files []registry.FileRef,
	names, tokens []string,
) ([]int64, error) {
	if len(names) == 0 && len(tokens) == 0 {
		return nil, nil
	}
	var out []int64
	ids, err := reg.FilesReferencingNames(ctx, runID, names)
	if err != nil {
		return nil, err
	}
	out = append(out, ids...)

	want := map[string]struct{}{}
	lowered := make([]string, 0, len(names))
	for _, n := range names {
		l := strings.ToLower(n)
		lowered = append(lowered, l)
		for _, s := range segments(l) {
			want[s] = struct{}{}
		}
	}
	for _, t := range tokens {
		want[t] = struct{}{}
	}

	var folded []string
	for _, lang := range foldedLanguages {
		for _, f := range files {
			if f.Language == lang {
				folded = append(folded, lang)
				break
			}
		}
	}
	if ids, err = reg.FilesReferencingNamesFolded(ctx, runID, folded, lowered); err != nil {
		return nil, err
	}
	out = append(out, ids...)

	hit, err := reg.ReceiversWithSegments(ctx, runID, keys(want))
	if err != nil {
		return nil, err
	}
	if ids, err = reg.FilesWithReceivers(ctx, runID, hit); err != nil {
		return nil, err
	}
	return append(out, ids...), nil
}

// filesImporting is the import half of rules 3 and 4: files whose imports name
// a changed name, a layout token or a dependency that moved, and files that
// import a changed file, followed through the files that pass what they
// import on to their own importers.
func filesImporting(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	byID map[int64]registry.FileRef,
	names, tokens, deps, importKeys map[string]struct{},
) ([]int64, error) {
	if len(names) == 0 && len(tokens) == 0 && len(deps) == 0 && len(importKeys) == 0 {
		return nil, nil
	}
	wanted := map[string]struct{}{}
	for n := range names {
		for _, s := range segments(n) {
			wanted[s] = struct{}{}
		}
	}
	for t := range tokens {
		wanted[t] = struct{}{}
	}

	// Only the import rows with a segment some filter below can match are
	// read: every name or token segment, every import key, and the last
	// segment of each moved dependency (a path declares names holds all of
	// its dependency's segments, '/' being a separator).
	lookup := map[string]struct{}{}
	for k := range wanted {
		lookup[k] = struct{}{}
	}
	for k := range importKeys {
		lookup[k] = struct{}{}
	}
	wholeRun := false
	for d := range deps {
		ds := segments(d)
		if len(ds) == 0 {
			wholeRun = true
			break
		}
		lookup[ds[len(ds)-1]] = struct{}{}
	}
	var imports []registry.ImportRow
	var err error
	if wholeRun {
		imports, err = reg.DistinctImportRows(ctx, runID)
	} else {
		imports, err = reg.ImportRowsWithSegments(ctx, runID, keys(lookup))
	}
	if err != nil {
		return nil, err
	}
	have := map[string]struct{}{}
	for _, imp := range imports {
		have[imp.Path+"\x00"+imp.Alias] = struct{}{}
	}

	matched := map[string]struct{}{}
	for _, imp := range imports {
		if hasAny(segments(imp.Path), wanted) || hasAny(segments(imp.Alias), wanted) || declares(deps, imp.Path) {
			matched[imp.Path] = struct{}{}
		}
	}

	// The importers of each changed file, then the importers of each of those
	// that passes its imports on, until no new file is reached.
	seen := selection{}
	keysSeen := map[string]struct{}{}
	frontier := importKeys
	for first := true; first || len(frontier) > 0; first = false {
		carried := map[string]struct{}{} // the paths naming a file of the frontier
		for k := range frontier {
			keysSeen[k] = struct{}{}
		}
		if !first && !wholeRun {
			more, err := reg.ImportRowsWithSegments(ctx, runID, keys(frontier))
			if err != nil {
				return nil, err
			}
			for _, imp := range more {
				k := imp.Path + "\x00" + imp.Alias
				if _, ok := have[k]; !ok {
					have[k] = struct{}{}
					imports = append(imports, imp)
				}
			}
		}
		for _, imp := range imports {
			if hasAny(lastSegments(imp.Path), frontier) {
				matched[imp.Path] = struct{}{}
				carried[imp.Path] = struct{}{}
			}
		}
		ids, err := reg.FileIDsImporting(ctx, runID, keys(matched))
		if err != nil {
			return nil, err
		}
		// A re-export passes on what the changed file imports. A name that
		// changed is found by the references spelling it, through any barrel.
		reExporting, err := reg.FilesReExporting(ctx, runID, keys(carried))
		if err != nil {
			return nil, err
		}
		barrels := selection{}
		barrels.add(reExporting...)
		next := map[string]struct{}{}
		for _, id := range ids {
			_, barrel := barrels[id]
			if _, ok := seen[id]; ok && !barrel {
				continue
			}
			seen.add(id)
			f := byID[id]
			if barrel || passThroughLanguages[f.Language] || passThroughExts[strings.ToLower(path.Ext(f.Path))] {
				for _, k := range importKeysOf(f.Path) {
					if _, ok := keysSeen[k]; !ok {
						next[k] = struct{}{}
					}
				}
			}
		}
		frontier = next
	}
	return seen.sorted(), nil
}

// declares is infer.Layout.DeclaresDependency for a set of dependency names
// that moved: the import path or one of its parent paths is one.
func declares(deps map[string]struct{}, importPath string) bool {
	if len(deps) == 0 {
		return false
	}
	p := strings.ToLower(importPath)
	for {
		if _, ok := deps[p]; ok {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i <= 0 {
			return false
		}
		p = p[:i]
	}
}

func hasAny(ss []string, set map[string]struct{}) bool {
	for _, s := range ss {
		if _, ok := set[s]; ok {
			return true
		}
	}
	return false
}

func keys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// movedSupertypes is the supertype relations in one set and not the other.
func movedSupertypes(before, after []registry.InheritancePair) []registry.InheritancePair {
	key := func(p registry.InheritancePair) string { return p.Kind + "\x00" + p.Sub + "\x00" + p.Super }
	a, b := map[string]registry.InheritancePair{}, map[string]registry.InheritancePair{}
	for _, p := range before {
		a[key(p)] = p
	}
	for _, p := range after {
		b[key(p)] = p
	}
	var out []registry.InheritancePair
	for k, p := range a {
		if _, ok := b[k]; !ok {
			out = append(out, p)
		}
	}
	for k, p := range b {
		if _, ok := a[k]; !ok {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

// ancestryMembers is the names a moved supertype relation can change the
// binding of: every member of the supertypes that came or went, and of all
// their own ancestors, as the run holds them now or held them before.
func ancestryMembers(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	moved, before []registry.InheritancePair,
) ([]string, error) {
	was := map[string][]string{}
	for _, p := range before {
		was[p.Sub] = append(was[p.Sub], p.Super)
	}
	types := map[string]struct{}{}
	var frontier []string
	for _, m := range moved {
		if _, ok := types[m.Super]; !ok {
			types[m.Super] = struct{}{}
			frontier = append(frontier, m.Super)
		}
	}
	for depth := 0; len(frontier) > 0 && depth < 32; depth++ {
		sup, err := reg.Supertypes(ctx, runID, frontier)
		if err != nil {
			return nil, fmt.Errorf("ancestry of moved supertypes: %w", err)
		}
		var next []string
		for _, t := range frontier {
			for _, s := range append(append([]string(nil), sup[t]...), was[t]...) {
				if _, ok := types[s]; !ok {
					types[s] = struct{}{}
					next = append(next, s)
				}
			}
		}
		frontier = next
	}
	return reg.NamesInFilesDefining(ctx, runID, keys(types))
}

// resolveLimit bounds one re-resolution step. The zero value is no bound and
// no queue.
type resolveLimit struct {
	// cap is the most files one step re-resolves; the rest are queued.
	cap int
	// take is whether the step takes the queue into its selection. A pass
	// with a cap takes it; an uncapped pass (the edit refresher's check)
	// leaves it to the writer that drains it.
	take    bool
	backlog *resolveBacklog
	// owed is what the run already owed before this step.
	owed registry.ResolveOwed
	// root is the repository root (IncrementalOptions.Root), handed to
	// Resolve as RepoRoot: the import aliases of tsconfig and workspace files
	// and the Composer PSR-4 maps are read from it. A full resolve reads them,
	// so a re-resolved file must bind under them too, or it loses every edge
	// an alias or a namespace map gave it.
	root string
}

// orderFirst returns ids (a sorted selection) with the members of each group,
// in group order, first, and the rest after them in ascending order. A step
// with a cap takes the head, so this is the order debt is paid in.
func orderFirst(ids []int64, groups ...[]int64) []int64 {
	in := make(map[int64]bool, len(ids))
	for _, id := range ids {
		in[id] = true
	}
	out := make([]int64, 0, len(ids))
	placed := make(map[int64]bool, len(ids))
	for _, g := range groups {
		for _, id := range g {
			if in[id] && !placed[id] {
				placed[id] = true
				out = append(out, id)
			}
		}
	}
	for _, id := range ids {
		if !placed[id] {
			out = append(out, id)
		}
	}
	return out
}

// owedFor is what deferring these paths owes.
func owedFor(paths []string) registry.ResolveOwed {
	return registry.ResolveOwed{GoTypes: goPath(paths)}
}

func goPath(paths []string) bool {
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") {
			return true
		}
	}
	return false
}

// declMoved reports, per family, whether the declaration side differs from
// what the index recorded. A missing row or an empty hash means "not
// computed", which counts as moved.
func declMoved(stored registry.FileHashes, ok bool, now registry.FileHashes) (tables, config, calls bool) {
	if !ok {
		return true, true, true
	}
	moved := func(was, is string) bool { return was == "" || was != is }
	return moved(stored.Tables, now.Tables), moved(stored.Config, now.Config), moved(stored.ClientCalls, now.ClientCalls)
}

// changedFileIDs is the ids of the files this pass wrote.
func (p *reresolvePlan) changedFileIDs(ctx context.Context, reg *registry.Registry, runID int64) []int64 {
	files, err := reg.RunFiles(ctx, runID)
	if err != nil {
		return nil
	}
	var ids []int64
	for _, f := range files {
		if _, ok := p.after[f.Path]; ok {
			ids = append(ids, f.ID)
		}
	}
	return ids
}
