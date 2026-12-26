package pipeline

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/search"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// RegistrySink persists pipeline output into a staging index run.
//
// Serialisation is deliberate. registry.Writer is documented as unsafe for
// concurrent use, and SQLite is a single-writer store regardless, so nothing
// is gained by writing in parallel. The parallelism that matters — parsing —
// happens upstream; this end of the pipeline is intentionally a funnel.
type RegistrySink struct {
	mu               sync.Mutex
	writer           *registry.Writer
	secretsFound     int
	duplicateSymbols int
	fileFailures     int
	lastFailure      string
}

// NewRegistrySink adapts a registry Writer to the pipeline's Sink interface.
func NewRegistrySink(w *registry.Writer) *RegistrySink {
	return &RegistrySink{writer: w}
}

// WriteFile persists one file's facts.
//
// References and imports are stored as UNRESOLVED rows, never as edges. A
// reference names an identifier, not a target; turning it into a graph edge
// requires the resolver to bind it and attach a confidence level. Writing edges
// here would mean inventing relationships, which is exactly the failure the
// confidence model exists to prevent.
//
// They are persisted rather than discarded because resolution needs the
// COMPLETE symbol table, which does not exist until every file is parsed.
// Keeping them means a later pass — or a re-resolution after a SCIP index
// arrives — costs no reparsing.
func (s *RegistrySink) WriteFile(ctx context.Context, facts FileFacts) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeFile(ctx, facts)
}

// WriteFiles persists files in order under one savepoint, which is what makes
// it cheaper than WriteFile for each: a savepoint costs two statements, and
// SQLite copies each page a savepoint's rows change into its journal once
// per savepoint, and the pages every file touches (the tail of each index)
// were copied for every file.
//
// It leaves exactly what WriteFile leaves for each in turn. Rows are numbered
// in the order they are written, the same order either way; and when one
// file's rows cannot be persisted, the whole batch is rolled back, which
// returns the row numbers too, and its files are written again one at a time,
// each under its own savepoint as WriteFile does. See BatchSink.
func (s *RegistrySink) WriteFiles(ctx context.Context, files []FileFacts) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(files) > 1 {
		n, ok, err := s.writeBatch(ctx, files)
		if ok || err != nil {
			return n, err
		}
	}
	for i, facts := range files {
		if err := s.writeFile(ctx, facts); err != nil {
			return i, err
		}
	}
	return len(files), nil
}

// writeBatch writes files under one savepoint. ok is false, with nothing of
// the batch left and no error, when a file's rows could not be persisted.
// On an error, files[n] is the file it belongs to.
func (s *RegistrySink) writeBatch(ctx context.Context, files []FileFacts) (n int, ok bool, err error) {
	if err := s.writer.BeginFile(ctx); err != nil {
		return 0, false, err
	}
	secrets, duplicates := s.secretsFound, s.duplicateSymbols
	for i, facts := range files {
		// Without ctx's cancellation; see writeFile.
		if err := s.writeFileRows(context.WithoutCancel(ctx), facts); err != nil {
			if rbErr := s.writer.RollbackFile(ctx); rbErr != nil {
				return i, false, fmt.Errorf("persist %s: %w", facts.File.Path, err)
			}
			s.secretsFound, s.duplicateSymbols = secrets, duplicates
			return 0, false, nil
		}
	}
	if err := s.writer.CommitFile(ctx); err != nil {
		return len(files) - 1, false, err
	}
	return len(files), true, nil
}

// writeFile is WriteFile with s.mu held.
func (s *RegistrySink) writeFile(ctx context.Context, facts FileFacts) error {
	// One file, one savepoint. If persisting this file fails for a reason
	// local to its rows, undo just those rows and record the file as failed
	// rather than taking the run down with it — see Writer.BeginFile.
	if err := s.writer.BeginFile(ctx); err != nil {
		return err
	}
	// The rows are written under ctx without its cancellation. The SQLite
	// driver watches a context that can be cancelled with a goroutine of its
	// own for the length of each statement, and that is two thread wake-ups
	// for every row of a run, all in the one writer every file waits for. A
	// row is a single INSERT that takes microseconds, and cancellation still
	// stops the run where it did: the transaction was begun under ctx (and is
	// rolled back when ctx is cancelled), and the savepoint is released or
	// rolled back under ctx.
	if err := s.writeFileRows(context.WithoutCancel(ctx), facts); err != nil {
		if rbErr := s.writer.RollbackFile(ctx); rbErr != nil {
			// The rollback failed, so the batch really is doomed. Report the
			// original cause, not the rollback.
			return fmt.Errorf("persist %s: %w", facts.File.Path, err)
		}
		s.fileFailures++
		s.lastFailure = fmt.Sprintf("%s: %v", facts.File.Path, err)
		return s.recordUnpersistableFile(ctx, facts.File, err)
	}
	return s.writer.CommitFile(ctx)
}

// recordUnpersistableFile writes the file row alone, marked failed, so a file
// whose facts could not be stored is still visible as a gap.
//
// Silence would be the worse outcome: `graphlume status` reports parse failures,
// and a file that vanished entirely would read as one that simply contains
// nothing.
func (s *RegistrySink) recordUnpersistableFile(ctx context.Context, f model.File, cause error) error {
	f.ParseStatus = "failed"
	f.ParseError = truncateReason(cause.Error())
	if err := s.writer.BeginFile(ctx); err != nil {
		return err
	}
	if _, err := s.writer.AddFile(ctx, &f); err != nil {
		_ = s.writer.RollbackFile(ctx)
		return fmt.Errorf("record failed file %s: %w", f.Path, err)
	}
	return s.writer.CommitFile(ctx)
}

// truncateReason keeps a stored parse_error readable. A driver error can carry
// the whole offending statement, and the files table is not a log.
func truncateReason(s string) string {
	const max = 300
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func (s *RegistrySink) writeFileRows(ctx context.Context, facts FileFacts) error {
	f := facts.File
	fileID, err := s.writer.AddFile(ctx, &f)
	if err != nil {
		return fmt.Errorf("add file %s: %w", f.Path, err)
	}
	// Whether the clock stopped this parse, counted per content. A full
	// index reads every file whatever the count says; a refresh reads the
	// count (see skipTooSlow).
	if err := s.writer.NoteParseClock(ctx, f.Path, f.ContentHash, facts.ClockLimit); err != nil {
		return fmt.Errorf("clock stop of %s: %w", f.Path, err)
	}

	// Analysis symbols (endpoints, tables, columns) are written alongside the
	// parser's, not in a separate pass: they belong to the same file and the
	// same run, and splitting them would mean a second write path with its own
	// chance to get provenance wrong.
	symbols := facts.Symbols
	if len(facts.Analysis.Symbols) > 0 {
		symbols = append(append([]model.Symbol(nil), symbols...), facts.Analysis.Symbols...)
	}
	// Deployment nodes join the same list for the same reason: a unit and a
	// configuration key belong to this file and this run, and a second write
	// path for them would be a second chance to get provenance wrong. They are
	// appended LAST so their ids are assigned after the parser's, which keeps
	// the assignment order a pure function of the file's content.
	infraNodes := infraSymbols(facts.Infra)
	if len(infraNodes) > 0 {
		symbols = append(append([]model.Symbol(nil), symbols...), infraNodes...)
	}

	// fqnToID lets the exposure and access wiring below refer to symbols by
	// name without a second query. Real row ids, filled in as each is written.
	fqnToID := make(map[string]int64, len(symbols))
	var defSpans []registry.DefinitionSpan

	// Qualified names first, then collapse: identity is (fqn, line), so the
	// duplicates cannot be seen until the names are assigned.
	resolveFQNs(f.Path, symbols)
	symbols, droppedDupes := collapseDuplicateDeclarations(symbols)
	s.duplicateSymbols += droppedDupes
	// Each symbol's stable key, from the whole file's list: the owner chain
	// and the ordinal depend on its neighbours (registry.StableKeys).
	keys := registry.StableKeys(f.Path, symbols)

	for i := range symbols {
		sym := symbols[i]
		sym.FileID = fileID
		id, err := s.writer.AddSymbolKeyed(ctx, &sym, keys[i])
		if err != nil {
			return fmt.Errorf("add symbol %s in %s: %w", sym.Name, f.Path, err)
		}
		fqnToID[sym.FQN] = id
		withID := sym
		withID.ID = id
		if sp, ok := registry.DefinitionSpanOf(withID); ok {
			defSpans = append(defSpans, sp)
		}
		if sym.Name != "" {
			// Also keyed by bare name, so a route naming its handler
			// ("handleCallback") can find the method without knowing how the
			// FQN was spelled. Ambiguity is resolved by first-wins, which is
			// safe here because both ends are in ONE file.
			if _, dup := fqnToID[nameKey(sym.Name)]; !dup {
				fqnToID[nameKey(sym.Name)] = id
			}
		}
	}

	if err := s.writer.SetFileHashes(ctx, fileID, withFamilies(registry.FileHashes{
		Summary: SummaryHash(f.Language, symbols, registryImports(facts), facts.References),
	}, facts, symbols)); err != nil {
		return fmt.Errorf("hashes of %s: %w", f.Path, err)
	}

	if err := s.writeAnalysis(ctx, f.Path, fileID, facts.Analysis, fqnToID); err != nil {
		return err
	}

	if err := s.writer.AddGeneratedFrom(ctx, fileID, generatedRows(facts.Analysis.Generated)); err != nil {
		return fmt.Errorf("add generated header of %s: %w", f.Path, err)
	}
	if err := s.writer.AddSchemaColumns(ctx, fileID, schemaColumnRows(facts.Analysis.Columns)); err != nil {
		return fmt.Errorf("add schema columns of %s: %w", f.Path, err)
	}

	if err := s.writeCalls(ctx, f.Path, fileID, facts.Calls, fqnToID); err != nil {
		return err
	}

	if err := s.writeInfra(ctx, fileID, facts, fqnToID); err != nil {
		return err
	}

	for _, imp := range facts.Imports {
		if err := s.writer.AddImport(ctx, fileID, registry.Import{
			Path:   imp.Path,
			Alias:  imp.Alias,
			Line:   imp.Range.Start.Line,
			Scopes: imp.Scopes,
		}); err != nil {
			return fmt.Errorf("add import %s in %s: %w", imp.Path, f.Path, err)
		}
	}

	for _, ref := range facts.References {
		if err := s.writer.AddReference(ctx, fileID, registry.Reference{
			Name:            ref.Name,
			Kind:            ref.Kind,
			Receiver:        ref.Receiver,
			ReceiverKind:    ref.ReceiverKind,
			ArgCount:        ref.ArgCount,
			Line:            ref.Range.Start.Line,
			Col:             ref.Range.Start.Col,
			ValueLine:       ref.Value.Line,
			ValueCol:        ref.Value.Col,
			Reassigns:       ref.Reassigns,
			Block:           ref.Block,
			ReceiverGeneric: ref.ReceiverGeneric,
			Header:          ref.Header,
			TypeArgs:        ref.TypeArgs,
			Nested:          ref.Nested,
			NestedOwner:     ref.NestedOwner,
			Outside:         ref.Outside,
		}); err != nil {
			return fmt.Errorf("add reference %s in %s: %w", ref.Name, f.Path, err)
		}
	}

	for _, doc := range facts.Analysis.DocMentions {
		if err := s.writer.AddReference(ctx, fileID, registry.Reference{
			Name: doc.SymbolName,
			Kind: "documents",
			Line: doc.Line,
		}); err != nil {
			return fmt.Errorf("add doc reference %s in %s: %w", doc.SymbolName, f.Path, err)
		}
	}

	// Search rows for the files that carry text (see hasSearchText), made
	// ready by PrepareFile in the parse worker, or here when it was not.
	st := facts.searchText
	if st == nil && hasSearchText(facts) {
		st = newSearchText(facts)
	}
	if st != nil {
		// s.mu is already held for the whole of WriteFile; taking it again here
		// would deadlock on Go's non-reentrant Mutex.
		s.secretsFound += st.secrets
		if err := s.writer.IndexExpandedFileText(ctx, fileID, f.Path, st.text, st.expanded); err != nil {
			return fmt.Errorf("index text for %s: %w", f.Path, err)
		}
		// Each function's and method's own text, so a definition deep in a
		// long file can be found by what it does (migration 0001).
		if err := s.writer.IndexDefinitionText(ctx, st.text, defSpans); err != nil {
			return fmt.Errorf("index definition text for %s: %w", f.Path, err)
		}
	}
	return nil
}

// searchText is a file's text as the search index stores it.
type searchText struct {
	text     string // the content, redacted
	expanded string // its identifiers split into words (search.ExpandIdentifiers)
	secrets  int    // the credentials redaction removed
}

// hasSearchText reports whether the file gets search rows. Only files that
// actually carry text do. Skipped files (binary, oversized) are recorded in
// `files` so the gap stays visible, but they must not pollute the search
// index.
//
// A file whose grammar yields no definitions is the exception among the
// skipped: it has text and nothing else, and a function name that appears
// only in a Perl or Haskell file must still be findable.
func hasSearchText(facts FileFacts) bool {
	return len(facts.Content) > 0 && model.TextIndexed(facts.File.ParseStatus, facts.File.ParseError)
}

// newSearchText redacts the file's content and expands its identifiers.
//
// REDACT BEFORE STORING. This is the first of two barriers, and the more
// important one: a credential that never enters the index cannot leak from it
// later, through search results, an excerpt, a backup of .graphlume/, or a
// future tool nobody has written yet.
//
// RedactFile classifies by path first, so an entire .env or private key is
// suppressed wholesale rather than pattern-matched line by line.
func newSearchText(facts FileFacts) *searchText {
	text, findings := security.RedactFile(facts.File.Path, string(facts.Content))
	// A text the index stores as several rows has each piece expanded on its
	// own when it is written; expanding the whole here would only be dropped.
	expanded := ""
	if len(text) <= registry.FTSChunkBytes {
		expanded = search.ExpandIdentifiers(text)
	}
	return &searchText{text: text, expanded: expanded, secrets: len(findings)}
}

// PrepareFile redacts the file's text and expands its identifiers for the
// search index, so the parse worker does it and not the writer: on cal.com it
// was 1.5 s of the writer's 17 s. See FilePreparer.
func (s *RegistrySink) PrepareFile(facts *FileFacts) {
	if facts.searchText == nil && hasSearchText(*facts) {
		facts.searchText = newSearchText(*facts)
	}
}

// SecretsRedacted reports how many credentials were removed during indexing.
//
// Surfaced rather than silent: a developer whose repository contains committed
// secrets should learn that from their tools, and a count that quietly rises is
// worth seeing.
func (s *RegistrySink) SecretsRedacted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.secretsFound
}

// DuplicateSymbolsDropped counts declarations collapsed because they shared a
// file, qualified name and line with one already written.
//
// Reported rather than swallowed: it would otherwise be fatal — a single TypeScript
// line declaring a function and a same-named method signature aborts an
// 8,094-file index at 80% — and a defect that can take the whole run down
// should stay visible as a number even when it is not fatal.
func (s *RegistrySink) DuplicateSymbolsDropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.duplicateSymbols
}

// UnpersistableFiles counts files whose facts could not be stored, and names
// the last one.
//
// A count of zero is the normal case and the interesting one is any other
// number: these are files the parser handled but the registry rejected, which
// means extraction produced something the schema does not model. That is a bug
// report waiting to be written, so it must not be silent.
func (s *RegistrySink) UnpersistableFiles() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fileFailures, s.lastFailure
}

// writeCalls stages this file's outbound HTTP calls.
//
// The third case in the taxonomy writeAnalysis sets out, and the reason it is a
// function of its own. An exposure is intra-file and is written as an edge here.
// An access names a table declared anywhere and is staged. A CALL is the second
// kind: `fetch("/api/orders/42")` in a component names a route a controller
// declares, possibly in a file this run has not reached yet, so the edge cannot
// exist until every file has been seen. Staged now, bound by
// registry.BindClientCalls — which is also what makes the binding survive an
// incremental update that reparses only the component.
//
// The caller is resolved to a symbol id the same way an exposure's handler is,
// through the bare-name key, and for the same reason: both ends of THAT lookup
// are in one file, so first-wins is safe. A call outside every declaration is
// staged with no source symbol rather than dropped — it still counts toward how
// many of this file's calls were resolved.
func (s *RegistrySink) writeCalls(
	ctx context.Context,
	path string,
	fileID int64,
	calls []api.Call,
	fqnToID map[string]int64,
) error {
	for _, c := range calls {
		var srcID int64
		if c.CallerFQN != "" {
			srcID = fqnToID[c.CallerFQN]
		}
		if srcID == 0 && c.Caller != "" {
			srcID = fqnToID[nameKey(c.Caller)]
		}
		client := clientLabel(c)
		if err := s.writer.AddClientCall(ctx, fileID, registry.ClientCall{
			Method:     c.Method,
			Path:       c.Path,
			Client:     client,
			SrcID:      srcID,
			Line:       c.Line,
			Dynamic:    c.Dynamic,
			Confidence: c.Confidence,
		}); err != nil {
			return fmt.Errorf("add client call %q in %s: %w", c.Path, path, err)
		}
	}
	return nil
}

// RecordCompleteness persists the run's coverage verdict onto the staging run.
//
// This is the whole of A28's wiring: reconcile.go computes the proof, the
// registry owns the columns, and this is the one place that translates between
// them. The translation is explicit — a registry.Completeness built field by
// field — because the registry must not import this package (the dependency
// runs pipeline -> registry) and so cannot be handed a Reconciliation.
//
// Recorded even when the run is complete. "Complete" is a measurement, and a
// column that is only ever written when something went wrong cannot be
// distinguished from a column nobody wrote.
func (s *RegistrySink) RecordCompleteness(ctx context.Context, r Reconciliation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := model.IndexStateComplete
	if !r.Complete() {
		state = model.IndexStatePartial
	}
	return s.writer.RecordCompleteness(ctx, registry.Completeness{
		FilesDiscovered:  r.Discovered,
		FilesUnaccounted: r.Unaccounted,
		State:            state,
	})
}

// Flush commits any partially-filled batch.
func (s *RegistrySink) Flush(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writer.Flush(ctx)
}

// ExpandForSearch is exposed so callers can pre-compute identifier expansion
// when they already hold the text. The registry does this internally; this
// exists for tests and for callers assembling search rows directly.
func ExpandForSearch(content string) string { return search.ExpandIdentifiers(content) }

// nameKey namespaces a bare symbol name so it cannot collide with an FQN in the
// same lookup table.
func nameKey(name string) string { return "\x00name\x00" + name }

// writeAnalysis persists the API and database facts for one file.
//
// Two different jobs, and the difference is which pass can finish them.
//
// An EXPOSURE is intra-file: the route and the handler it dispatches to are
// both in the file being written, so the edge is complete here and is written
// here. Deferring it would add a pass for no benefit.
//
// An ACCESS is not. The table a query names is declared by a migration that may
// be parsed later, or on an incremental update not parsed at all. So accesses
// are staged and bound afterwards — the same shape, and the same reasoning, as
// symbol_references. See migration 0001.
func (s *RegistrySink) writeAnalysis(
	ctx context.Context,
	path string,
	fileID int64,
	res analyze.Result,
	fqnToID map[string]int64,
) error {
	for _, exp := range res.Exposures {
		endpointID, ok := fqnToID[exp.EndpointFQN]
		if !ok {
			continue
		}
		// Middleware named on the route runs before its handler whether or
		// not the handler is a definition of this file: a handler written in
		// place, one in another file, or one the framework did not reveal.
		for _, mw := range exp.Middlewares {
			mwID, ok := fqnToID[nameKey(mw)]
			if !ok {
				continue
			}
			mwEdge := model.Edge{
				SrcID: endpointID, DstID: mwID, Kind: model.EdgeExposes,
				Confidence: exp.Confidence,
				Evidence: model.Evidence{
					FilePath: path,
					Range:    model.Range{Start: model.Position{Line: exp.Line}},
					Source:   model.SourceSourceCode,
					Detail:   "middleware",
				},
			}
			if _, err := s.writer.AddEdge(ctx, &mwEdge); err != nil {
				return fmt.Errorf("add middleware exposes edge in %s: %w", path, err)
			}
		}
		if exp.HandlerName == "" {
			// A route whose handler the framework did not reveal. The endpoint
			// node still exists and is still reported; inventing an edge to the
			// nearest function would be a guess wearing an edge's clothes.
			continue
		}
		handlerID, ok := inFileHandler(fqnToID, path, exp)
		if !ok {
			continue
		}
		edge := model.Edge{
			SrcID: endpointID, DstID: handlerID, Kind: model.EdgeExposes,
			Confidence: exp.Confidence,
			Evidence: model.Evidence{
				FilePath: path,
				Range:    model.Range{Start: model.Position{Line: exp.Line}},
				Source:   model.SourceSourceCode,
				Detail:   exp.Detail,
			},
		}
		if _, err := s.writer.AddEdge(ctx, &edge); err != nil {
			return fmt.Errorf("add exposes edge in %s: %w", path, err)
		}
	}

	for _, read := range res.ConfigReads {
		var srcID int64
		if read.SrcSymbolFQN != "" {
			srcID = fqnToID[read.SrcSymbolFQN]
		}
		if err := s.writer.AddConfigUsage(ctx, fileID, registry.ConfigUsage{
			Key:       read.Key,
			Mechanism: read.Mechanism,
			SrcID:     srcID,
			Line:      read.Line,
		}); err != nil {
			return fmt.Errorf("add config usage %s in %s: %w", read.Key, path, err)
		}
	}

	for _, acc := range res.Accesses {
		var srcID int64
		if acc.SrcSymbolFQN != "" {
			srcID = fqnToID[acc.SrcSymbolFQN]
		}
		if err := s.writer.AddTableAccess(ctx, fileID, registry.TableAccess{
			Table:   acc.Table,
			Access:  string(acc.Mode),
			Verb:    acc.Verb,
			SrcID:   srcID,
			Line:    acc.Line,
			Certain: acc.Certain,
		}); err != nil {
			return fmt.Errorf("add table access %s in %s: %w", acc.Table, path, err)
		}
	}

	for _, b := range res.EventBindings {
		eventFQN := analyze.EventFQN(b.Broker, b.Topic)
		eventID, ok := fqnToID[eventFQN]
		if !ok {
			continue
		}
		var srcID int64
		if b.Function != "" {
			srcID = fqnToID[nameKey(b.Function)]
		}
		if srcID == 0 && b.SrcSymbolFQN != "" {
			srcID = fqnToID[b.SrcSymbolFQN]
		}
		if srcID == 0 {
			continue
		}
		edge := model.Edge{
			SrcID:      srcID,
			DstID:      eventID,
			Kind:       b.EdgeKind,
			Confidence: b.Confidence,
			Evidence: model.Evidence{
				FilePath: path,
				Range:    model.Range{Start: model.Position{Line: b.Line}},
				Source:   model.SourceSourceCode,
				Detail:   string(b.Broker) + " " + string(b.Direction),
			},
		}
		if _, err := s.writer.AddEdge(ctx, &edge); err != nil {
			return fmt.Errorf("add event %s edge in %s: %w", b.EdgeKind, path, err)
		}
	}
	return nil
}

// writeInfra persists what one deployment manifest declared.
//
// The fourth case in the taxonomy writeAnalysis sets out, and the one that is
// both at once. A unit's configuration keys are intra-file — the compose file
// names its own services and its own keys — so those edges are complete here
// and are written here. The unit's BUILD CONTEXT is not: it names a directory
// whose endpoints are declared by files this run may not have reached, so the
// unit rows are staged and joined by registry.BindInfraUnits afterwards.
//
// A manifest that declared nothing but PROBLEMS still writes rows. That is the
// whole point of the problems table: "this repository has no Kubernetes
// manifests" and "this repository's Kubernetes manifests could not be parsed"
// have opposite consequences, and an index that stored only successes makes
// them indistinguishable to every consumer downstream.
//
// NO VALUE IS WRITTEN. infra.EnvKey and infra.KeySet hold key names, and there
// is no field on either that a value fits in — so there is no expression in
// this function that could name one.
func (s *RegistrySink) writeInfra(
	ctx context.Context,
	fileID int64,
	facts FileFacts,
	fqnToID map[string]int64,
) error {
	if !facts.HasInfra {
		return nil
	}
	f := facts.Infra
	symbolID := func(fqn string) int64 { return fqnToID[fqn] }

	units, keySets, problems := infraRows(f, symbolID)

	for _, u := range units {
		unitID, err := s.writer.AddInfraUnit(ctx, fileID, u.InfraUnit)
		if err != nil {
			return fmt.Errorf("add deployment unit %s in %s: %w", u.Name, f.Path, err)
		}
		for _, p := range u.Ports {
			if err := s.writer.AddInfraPort(ctx, unitID, p); err != nil {
				return fmt.Errorf("add port for %s in %s: %w", u.Name, f.Path, err)
			}
		}
		for _, l := range u.Limits {
			if err := s.writer.AddInfraLimit(ctx, unitID, l); err != nil {
				return fmt.Errorf("add limit for %s in %s: %w", u.Name, f.Path, err)
			}
		}
		for _, e := range u.EnvFrom {
			if err := s.writer.AddInfraEnvFrom(ctx, unitID, e); err != nil {
				return fmt.Errorf("add envFrom for %s in %s: %w", u.Name, f.Path, err)
			}
		}
		for _, k := range u.Keys {
			k.UnitID = unitID
			if err := s.writer.AddInfraKey(ctx, fileID, k); err != nil {
				return fmt.Errorf("add config key %s for %s in %s: %w", k.Name, u.Name, f.Path, err)
			}
		}
	}

	for _, ks := range keySets {
		for _, k := range ks.Keys {
			if err := s.writer.AddInfraKey(ctx, fileID, k); err != nil {
				return fmt.Errorf("add config key %s in %s: %w", k.Name, f.Path, err)
			}
		}
	}

	for _, p := range problems {
		if err := s.writer.AddInfraProblem(ctx, fileID, p); err != nil {
			return fmt.Errorf("add manifest problem in %s: %w", f.Path, err)
		}
	}

	// The keys a manifest refers to by name, staged exactly as a source file's
	// configuration reads are, so the one binder joins both to the declaration.
	for _, read := range infraConfigReads(f) {
		if err := s.writer.AddConfigUsage(ctx, fileID, registry.ConfigUsage{
			Key:       read.Key,
			Mechanism: read.Mechanism,
			SrcID:     fqnToID[read.SrcSymbolFQN],
			Line:      read.Line,
		}); err != nil {
			return fmt.Errorf("add config usage %s in %s: %w", read.Key, f.Path, err)
		}
	}

	for _, e := range infraEdges(f, symbolID) {
		edge := e
		if _, err := s.writer.AddEdge(ctx, &edge); err != nil {
			return fmt.Errorf("add %s edge in %s: %w", edge.Kind, f.Path, err)
		}
	}
	return nil
}

// inFileHandler finds the symbol in this file that a route's handler names.
//
// Several types in one file commonly share a method name (every HTTP handler
// has a Serve), so the bare name alone is trusted only where it cannot be
// wrong: a plain function name binds first-wins, a handler whose receiver type
// the route shows binds to exactly that type's method, and a `value.Method`
// whose type the file does not show binds to nothing here. The cross-file pass
// (registry.BindEndpointHandlers) takes the last two: it matches on the type,
// or on the bare name when the whole run has exactly one candidate.
func inFileHandler(fqnToID map[string]int64, path string, exp analyze.Exposure) (int64, bool) {
	// A .proto file declares an rpc and implements nothing: the rpc's own
	// declaration in the same file is the contract, never its handler. The
	// cross-file pass binds the implementation.
	if strings.HasSuffix(path, ".proto") {
		return 0, false
	}
	switch {
	case exp.HandlerRecv != "":
		id, ok := fqnToID[path+":"+exp.HandlerRecv+"."+exp.HandlerName]
		return id, ok
	case exp.HandlerSelector:
		return 0, false
	}
	id, ok := fqnToID[nameKey(exp.HandlerName)]
	return id, ok
}
