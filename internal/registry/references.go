package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Reference is an unresolved use of a name, persisted so resolution can run as
// a second pass over the complete symbol table.
type Reference struct {
	ID       int64
	FileID   int64
	Name     string
	Kind     string
	Receiver string

	// ReceiverKind says what Receiver IS: no receiver at all, a name, a path,
	// the enclosing instance, the superclass, a stated type, or an expression
	// with no name. One of the model.Receiver* constants; "" for a row that
	// did not record it. See migration 0001.
	ReceiverKind string

	Line int
	Col  int

	// ArgCount is how many arguments this call site passes, or
	// model.ArityUnknown when the parser could not say. See migration
	// migration 0001 for why unknown and zero must not share a representation.
	ArgCount model.Arity

	// ValueLine and ValueCol are, for a call made on a local variable whose
	// type the source does not state, the Line and Col of the call in the same
	// file whose result initialised that variable. Zero when there is none.
	// See migration 0001.
	ValueLine int
	ValueCol  int

	// Reassigns is true for such a call that is the whole right side of an
	// assignment back to the variable (`x = x.f(a)`). See migration
	// migration 0001.
	Reassigns bool

	// Block is true for a call that passes a block. See migration
	// migration 0001.
	Block bool

	// ReceiverGeneric is true for a call whose receiver was written with type
	// arguments (C# `Policy<int>.Handle()`). See parse.Reference.
	ReceiverGeneric bool

	// Header says the call is written in a definition's header, which runs in
	// the scope the definition is written in. See model.HeaderPart.
	Header model.HeaderPart

	// TypeArgs is the canonical generic argument list written with the type
	// this reference names; "" is unknown. See parse.Reference.TypeArgs and
	// migration 0045. A Swift call's holds its argument labels instead
	// (model.SwiftCallLabels), and a Rust call's its argument types
	// (model.RustCallArguments).
	TypeArgs string

	// Nested, NestedOwner and Outside say how the name relates to the
	// definitions the file nests in functions and blocks; for the first two,
	// ValueLine and ValueCol are where the definition starts. See
	// parse.Reference.
	Nested, NestedOwner, Outside bool
}

func (r Reference) flags() int {
	f := 0
	if r.Block {
		f |= model.ReferenceFlagBlock
	}
	if r.ReceiverGeneric {
		f |= model.ReferenceFlagReceiverGeneric
	}
	if r.Nested {
		f |= model.ReferenceFlagNested
	}
	if r.NestedOwner {
		f |= model.ReferenceFlagNestedOwner
	}
	if r.Outside {
		f |= model.ReferenceFlagOutside
	}
	return f | r.Header.Flags()
}

// Import is a dependency declared by a file.
type Import struct {
	FileID int64
	Path   string
	Alias  string
	Line   int

	// Scopes is the parts of the file the import holds in; empty for the
	// whole file. See parse.Import.Scopes and migration 0054.
	Scopes []model.Range
}

// Resolution records what happened to a reference.
type Resolution string

const (
	ResolutionPending    Resolution = "pending"
	ResolutionResolved   Resolution = "resolved"
	ResolutionAmbiguous  Resolution = "ambiguous"
	ResolutionUnresolved Resolution = "unresolved"
	ResolutionIgnored    Resolution = "ignored"
)

// AddReference stages one reference. Batched like every other writer method;
// a 10,920-file tree produces over half a million of these.
func (w *Writer) AddReference(ctx context.Context, fileID int64, r Reference) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	if _, err := w.exec(ctx, w.st.ref,
		w.runID, fileID, r.Name, r.Kind, r.Receiver, r.ReceiverKind, r.Line, r.Col, int(r.ArgCount),
		r.ValueLine, r.ValueCol, boolToInt(r.Reassigns), r.flags(), r.TypeArgs,
	); err != nil {
		return w.fail(fmt.Errorf("registry: add reference %q: %w", r.Name, err))
	}
	return w.rotate(ctx)
}

// ReplaceFileReferences re-attaches one file's references and imports after
// ReplaceFile has recreated it.
//
// The full indexing path writes these through the batched Writer. The
// incremental path does not use the Writer, and never wrote them at all: it
// extracted references and imports into FileFacts and dropped them on the
// floor. Re-indexing a file therefore left it with zero references, so nothing
// in it could ever resolve again and its call edges were gone until a full
// re-index — a repository's intra-file edges bled away one edited file at a
// time.
//
// It is the same omission ReplaceFileAnalysis exists to fix, on a different
// table, and it is insert-only for the same reason: the caller has just
// replaced the file, so there is nothing left to delete.
func (r *Registry) ReplaceFileReferences(
	ctx context.Context,
	runID, fileID int64,
	refs []Reference,
	imports []Import,
) error {
	if len(refs) == 0 && len(imports) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: replace file references: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceFileReferencesTx(ctx, tx, runID, fileID, refs, imports); err != nil {
		return err
	}
	return tx.Commit()
}

// replaceFileReferencesTx is ReplaceFileReferences on a caller's transaction.
func replaceFileReferencesTx(
	ctx context.Context,
	tx *sql.Tx,
	runID, fileID int64,
	refs []Reference,
	imports []Import,
) error {
	if len(refs) == 0 && len(imports) == 0 {
		return nil
	}
	st := newTxStmts(tx)
	for _, ref := range refs {
		if _, err := st.exec(ctx, `
			INSERT INTO symbol_references
				(index_run_id, file_id, name, kind, receiver, receiver_kind, start_line, start_col, arg_count,
				 value_line, value_col, reassigns, flags, type_args, resolution)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?, 'pending')`,
			runID, fileID, ref.Name, ref.Kind, ref.Receiver, ref.ReceiverKind, ref.Line, ref.Col, int(ref.ArgCount),
			ref.ValueLine, ref.ValueCol, boolToInt(ref.Reassigns), ref.flags(), ref.TypeArgs,
		); err != nil {
			return fmt.Errorf("registry: re-add reference %q: %w", ref.Name, err)
		}
	}
	for _, imp := range imports {
		if _, err := st.exec(ctx, `
			INSERT OR IGNORE INTO file_imports (index_run_id, file_id, path, alias, start_line, scopes)
			VALUES (?,?,?,?,?,?)`,
			runID, fileID, imp.Path, imp.Alias, imp.Line, formatScopes(imp.Scopes),
		); err != nil {
			return fmt.Errorf("registry: re-add import %q: %w", imp.Path, err)
		}
	}
	return addSegmentsTx(ctx, st, runID, refs, imports)
}

// AddImport stages one import.
func (w *Writer) AddImport(ctx context.Context, fileID int64, imp Import) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	// A file may legitimately repeat an import across overlapping tag patterns;
	// the unique constraint makes that harmless rather than fatal.
	if _, err := w.exec(ctx, w.st.imp,
		w.runID, fileID, imp.Path, imp.Alias, imp.Line, formatScopes(imp.Scopes),
	); err != nil {
		return w.fail(fmt.Errorf("registry: add import %q: %w", imp.Path, err))
	}
	return w.rotate(ctx)
}

// FileRefs is one file's references plus the imports needed to resolve them.
//
// Resolution is file-scoped because imports are: the meaning of a bare name
// depends on what its file brought into scope.
type FileRefs struct {
	FileID   int64
	Path     string
	Language string
	Imports  []Import
	Refs     []Reference

	// Symbols defined in this file, ordered by position. Used to attribute a
	// reference to the function or method containing it, which is what makes
	// "who calls this" answerable rather than "which file mentions this".
	Symbols []EnclosingSymbol

	// FileCaller is the synthetic symbol that stands for this file's code outside
	// every definition (see FileCallerKind), or 0 when it has none. A reference
	// no symbol of Symbols encloses is attributed to it.
	FileCaller int64

	// ExternalSites are the {line, col} of call identifiers the compiler proved
	// leave the repository. A reference at one of them is not bound by the
	// heuristic resolver. Nil when the compiler has judged none.
	ExternalSites map[[2]int]struct{}
}

// EachFileWithRefs streams files that have unresolved references.
//
// Streaming, not slice-returning, and deliberately so: half a million
// references with their surrounding context would be hundreds of megabytes held
// at once, which is exactly the kind of unbounded accumulation that makes
// indexing peak at 6.5 GB.
//
// fn must not retain the FileRefs it is given beyond the call.
func (r *Registry) EachFilePageWithRefs(ctx context.Context, runID int64, fn func([]FileRefs) error) error {
	// idx_refs_bound_sites holds exactly the 'resolved' rows, keyed by the symbol
	// they point at, so rows pointing at nothing are its first entries. Left to
	// the planner this statement read every entry of idx_refs_name_binding to
	// find them: 5 s of reading on a 3.8-million-reference index, on every
	// resolve, to find none.
	//
	// A reference marked resolved but pointing at nothing is a broken
	// invariant, not a resolved reference. It is picked up here as well as
	// 'pending' so that an index already carrying the damage repairs itself on
	// the next `graphlume resolve` instead of requiring a full re-index.
	//
	// ReplaceFile now prevents the state arising (see deleteFileRows), but
	// indexes written before that fix still contain it, and they are the ones
	// that most need it — the damage is invisible until someone notices an
	// edge that should exist and does not.
	if _, err := r.db.ExecWrite(ctx, `
		UPDATE symbol_references INDEXED BY idx_refs_bound_sites
		   SET resolution = 'pending'
		 WHERE index_run_id = ?
		   AND resolution <> 'pending'
		   AND resolved_symbol_id IS NULL
		   AND resolution = 'resolved'`, runID); err != nil {
		return fmt.Errorf("registry: repair orphaned references: %w", err)
	}

	// Paged rather than materialised, and paged by KEY rather than by OFFSET.
	//
	// Reading the whole list into a slice before the first file is
	// resolved would be a per-file cost that grows with the repository: the
	// last O(files) term in a pass whose memory is otherwise bounded. It could
	// not simply stream from an open cursor, because fn writes to this same
	// database — resolution flushes edges and outcomes as it goes — and holding
	// a read cursor across those writes is what SQLite has locking rules about.
	//
	// A keyset page reads a bounded slice, closes the cursor, and only then
	// hands the rows to fn. OFFSET would be wrong here as well as slower: fn
	// marks references resolved, so rows leave the result set as it runs and
	// the meaning of "skip the first N" changes underneath the query. Asking
	// for the next path instead is stable under that mutation, and a file
	// cannot be visited twice because the cursor only ever moves forward.
	var after string
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT f.id, f.path, f.language
			  FROM files f
			 WHERE f.index_run_id = ?
			   AND f.path > ?
			   AND EXISTS (SELECT 1 FROM symbol_references sr
			                WHERE sr.file_id = f.id AND sr.resolution = 'pending')
			 ORDER BY f.path
			 LIMIT ?`, runID, after, filePageSize)
		if err != nil {
			return fmt.Errorf("registry: list files with references: %w", err)
		}

		files := make([]fileRow, 0, filePageSize)
		for rows.Next() {
			var fr fileRow
			if err := rows.Scan(&fr.id, &fr.path, &fr.language); err != nil {
				_ = rows.Close()
				return err
			}
			files = append(files, fr)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(files) == 0 {
			return nil
		}
		after = files[len(files)-1].path

		page, err := r.loadFilePage(ctx, files)
		if err != nil {
			return err
		}
		if err := fn(page); err != nil {
			return err
		}
	}
}

// EachFilePageWithRefsAmong is EachFilePageWithRefs over the given files
// only. It is how an incremental step re-resolves the files it took and no
// others: the pending references of a file a step left for later stay
// pending, so the step's cost is bounded by the files it took. It does not
// run EachFilePageWithRefs's repair of orphaned references; the full pass
// does.
func (r *Registry) EachFilePageWithRefsAmong(ctx context.Context, runID int64, ids []int64, fn func([]FileRefs) error) error {
	if len(ids) == 0 {
		return nil
	}
	sorted := append([]int64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	uniq := sorted[:0]
	for i, id := range sorted {
		if i == 0 || id != sorted[i-1] {
			uniq = append(uniq, id)
		}
	}
	for start := 0; start < len(uniq); start += filePageSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := uniq[start:min(start+filePageSize, len(uniq))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT f.id, f.path, f.language
			  FROM files f
			 WHERE f.index_run_id = ?
			   AND f.id IN (`+placeholders(len(chunk))+`)
			   AND EXISTS (SELECT 1 FROM symbol_references sr
			                WHERE sr.file_id = f.id AND sr.resolution = 'pending')
			 ORDER BY f.path`, args...)
		if err != nil {
			return fmt.Errorf("registry: list files with references: %w", err)
		}
		files := make([]fileRow, 0, len(chunk))
		for rows.Next() {
			var fr fileRow
			if err := rows.Scan(&fr.id, &fr.path, &fr.language); err != nil {
				_ = rows.Close()
				return err
			}
			files = append(files, fr)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(files) == 0 {
			continue
		}
		page, err := r.loadFilePage(ctx, files)
		if err != nil {
			return err
		}
		if err := fn(page); err != nil {
			return err
		}
	}
	return nil
}

// fileRow is one row of the paged file list.
type fileRow struct {
	id             int64
	path, language string
}

// filePageSize is how many files one keyset page reads. Bounded so the page is
// a rounding error next to the candidate cache; large enough that paging costs
// one query per few hundred files rather than one per file.
const filePageSize = 512

// loadFilePage reads one page of files' references, imports and symbols.
func (r *Registry) loadFilePage(ctx context.Context, files []fileRow) ([]FileRefs, error) {
	return r.loadFilePageOf(ctx, files, pendingRefs)
}

// refsWhere is which of a file's references a page holds, as SQL.
type refsWhere string

const (
	// pendingRefs are the ones no pass has decided.
	pendingRefs refsWhere = `resolution = 'pending'`
	// resettableRefs are the ones pending after a reset (resetFilesTx).
	resettableRefs refsWhere = `(resolution = 'pending' OR resolution_source <> 'compiler')`
)

func (r *Registry) loadFilePageOf(ctx context.Context, files []fileRow, which refsWhere) ([]FileRefs, error) {
	page := make([]FileRefs, 0, len(files))
	var err error
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fr := FileRefs{FileID: f.id, Path: f.path, Language: f.language}

		if fr.Imports, err = r.importsForFile(ctx, f.id); err != nil {
			return nil, err
		}
		if fr.Refs, err = r.refsForFile(ctx, f.id, which); err != nil {
			return nil, err
		}
		if fr.ExternalSites, err = r.externalSitesForFile(ctx, f.id); err != nil {
			return nil, err
		}
		syms, err := r.FileSymbols(ctx, f.id)
		if err != nil {
			return nil, err
		}
		fr.Symbols = syms[:0]
		for _, s := range syms {
			if s.Kind == FileCallerKind {
				fr.FileCaller = s.ID
				continue
			}
			fr.Symbols = append(fr.Symbols, s)
		}
		page = append(page, fr)
	}
	return page, nil
}

// EachFileWithRefs streams files that have unresolved references, one at a time.
//
// A convenience over EachFilePageWithRefs for callers that have no use for the
// page boundary. Resolution does use it — batching its candidate lookups across
// a page is what keeps the per-file lookup from costing a round trip per file.
func (r *Registry) EachFileWithRefs(ctx context.Context, runID int64, fn func(FileRefs) error) error {
	return r.EachFilePageWithRefs(ctx, runID, func(page []FileRefs) error {
		for _, fr := range page {
			if err := fn(fr); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Registry) importsForFile(ctx context.Context, fileID int64) ([]Import, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT path, alias, start_line, scopes FROM file_imports WHERE file_id = ? ORDER BY path`, fileID)
	if err != nil {
		return nil, fmt.Errorf("registry: imports for file %d: %w", fileID, err)
	}
	defer rows.Close()

	var out []Import
	for rows.Next() {
		imp := Import{FileID: fileID}
		var scopes string
		if err := rows.Scan(&imp.Path, &imp.Alias, &imp.Line, &scopes); err != nil {
			return nil, err
		}
		imp.Scopes = parseScopes(scopes)
		out = append(out, imp)
	}
	return out, rows.Err()
}

// refsForFile returns a file's references, those which says, in the order they are bound.
//
// Two calls that begin at the same position are a chain: `Builder::new().build()`
// has `new` and `build` both at the start of the expression, and a call on the
// result of another (value_line set) must be bound after the call it was made
// on, which is what its type is read from. The tags are stored outermost first,
// so among calls at one position the later-stored is the inner one: those that
// carry no producer first, then each producer's consumer, innermost first.
func (r *Registry) refsForFile(ctx context.Context, fileID int64, which refsWhere) ([]Reference, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, kind, receiver, receiver_kind, start_line, start_col, arg_count,
		       value_line, value_col, reassigns, flags, type_args
		  FROM symbol_references
		 WHERE file_id = ? AND `+string(which)+`
		 ORDER BY start_line, start_col, CASE WHEN value_line <> 0 THEN 1 ELSE 0 END, id DESC`, fileID)
	if err != nil {
		return nil, fmt.Errorf("registry: references for file %d: %w", fileID, err)
	}
	defer rows.Close()

	var out []Reference
	for rows.Next() {
		ref := Reference{FileID: fileID}
		var argCount, reassigns, flags int
		if err := rows.Scan(&ref.ID, &ref.Name, &ref.Kind, &ref.Receiver, &ref.ReceiverKind,
			&ref.Line, &ref.Col, &argCount, &ref.ValueLine, &ref.ValueCol, &reassigns, &flags, &ref.TypeArgs); err != nil {
			return nil, err
		}
		ref.Block = flags&model.ReferenceFlagBlock != 0
		ref.ReceiverGeneric = flags&model.ReferenceFlagReceiverGeneric != 0
		ref.Header = model.HeaderPartOfFlags(flags)
		ref.Nested = flags&model.ReferenceFlagNested != 0
		ref.NestedOwner = flags&model.ReferenceFlagNestedOwner != 0
		ref.Outside = flags&model.ReferenceFlagOutside != 0
		ref.ArgCount = model.Arity(argCount)
		ref.Reassigns = reassigns == 1
		out = append(out, ref)
	}
	return out, rows.Err()
}

// SymbolIndexEntry is the minimum needed to decide whether a symbol is a
// plausible target for a reference. Deliberately narrow: the whole index is
// held in memory during resolution, so every field costs ~100 kB per 1,000
// symbols.
type SymbolIndexEntry struct {
	ID       int64
	Name     string
	FQN      string
	Kind     string
	FileID   int64
	FilePath string
	Exported bool

	// Language is the language of the file that defines the symbol, as the
	// indexer detected it. The resolver refuses a binding between two
	// languages that share no way of calling each other, and it has to ask the
	// index rather than guess from a file extension: a `.h` file may be C or
	// C++, and a manifest or a schema has no extension the guess knows.
	Language string

	// ParamCount is how many parameters this symbol declares, or
	// model.ArityUnknown. Carried here because A4 compares it against a
	// reference's argument count to PREFER a candidate — never to remove one.
	ParamCount model.Arity

	// ReturnType is the plain type name the symbol declares it returns, or "".
	// See model.Symbol.ReturnType.
	ReturnType string

	// Private is true where the parser read the language's own marker that the
	// definition is reachable only from what encloses it: `private` on a Java,
	// C#, Kotlin or PHP member, `defn-`, `static` on a C function. False means
	// not read as private. Trait is true for a PHP trait, indexed as an
	// interface. See migration 0001.
	Private, Trait bool

	// Singleton is true for a Ruby `def self.x` or a method under `class << self`.
	// Conditional is true for a Rust `#[cfg]` definition, a C or C++ one inside
	// a preprocessor conditional or a Go one under a build constraint. See
	// model.Symbol and migration 0001. OptIn is true for a Go one the default
	// build leaves out.
	Singleton, Conditional, OptIn bool

	// RefImpl is true for a Rust method of an impl for a reference type. See
	// model.Symbol.RefImpl.
	RefImpl bool

	// Fixture is true for a Python `@pytest.fixture` function. See
	// model.Symbol.Fixture.
	Fixture bool

	// Callable is true for a Go field a call may be made through. See
	// model.Symbol.Callable.
	Callable bool

	// Alias is true for a JavaScript or TypeScript name destructured from an
	// object the repository does not define. See model.Symbol.Alias.
	Alias bool

	// AddsMethod is true for a Julia method added to another module's
	// function. See model.Symbol.AddsMethod.
	AddsMethod bool

	// Line and Col are where the definition starts. With FilePath they order
	// a name's candidates (CandidateBefore), so that the order does not
	// depend on ids. Filled by the CandidateCache; zero where a caller built
	// the entry without them.
	Line, Col int

	// Generic is true where the declaration carries type parameters of its own
	// (`class Options<TResult>`): the part of its signature before any `:` holds
	// the name followed by `<`, so a base list (`Options : Options<object>`) does not count.
	// It tells a generic type from a non-generic one of the same name.
	Generic bool

	// Extends is the type a Kotlin extension function is declared on, read
	// from its signature (KotlinExtension): ProcessedArgument for `fun
	// ProcessedArgument<T, T>.pair()`. "" for anything that is not one.
	// ReturnsReceiver is true where the extension's receiver is a type
	// parameter it also returns (`fun <T : X> T.withEnv(): T`): a call of it
	// has the type of what it was called on.
	Extends         string
	ReturnsReceiver bool

	// Static is true for a C# method declared static, and Extension for one
	// of those whose first parameter is marked `this`. Read from the
	// signature (CSharpStatic); false for every other language.
	Static, Extension bool

	// ThisType is the plain name of the type a C# extension method extends
	// (Action for `this Action action`), or "". See CSharpStatic.
	ThisType string

	// ThisClosed is true for a C# extension method declared on a generic type
	// for particular type arguments (`this List<Foo> items`). See
	// CSharpThisClosed.
	ThisClosed bool

	// KotlinExpect and KotlinActual are true for a Kotlin Multiplatform
	// declaration marked `expect` or `actual`, read from its signature
	// (KotlinPlatformDecl).
	KotlinExpect, KotlinActual bool

	// SwiftExtension is true for a Swift `extension T` record: it adds members
	// to T, which is declared elsewhere (or by the platform), and is not itself
	// a type a call can construct.
	SwiftExtension bool

	// SwiftExtensionInit is true for a Swift extension that declares an
	// initialiser, which a call written as the type's name may reach.
	SwiftExtensionInit bool

	// SwiftLabels is the argument labels a Swift function declares
	// (`(_:method?:)`, model.SwiftParamLabels), or "" where they are not known
	// or it has no parameters. Reference.TypeArgs holds a call's.
	SwiftLabels string

	// SwiftHolds says of each parameter of a Swift function whether it can
	// hold a function (model.SwiftParamsHold), or "" where that is not known.
	SwiftHolds string

	// SwiftSelector is the selector `@objc(add:count:)` gives a Swift function
	// for Objective-C (model.SwiftSelectorOfSignature), or "" for none.
	SwiftSelector string

	// RustParams is the types of a Rust function's parameters
	// (model.RustParametersOfSignature), or "" where they are not known or it
	// has none. Reference.TypeArgs holds a call's.
	RustParams string
}

// setFlags reads the symbols.flags bit set into the entry.
func (e *SymbolIndexEntry) setFlags(flags int) {
	e.Private, e.Trait = flags&model.SymbolFlagPrivate != 0, flags&model.SymbolFlagTrait != 0
	e.Singleton, e.Conditional = flags&model.SymbolFlagSingleton != 0, flags&model.SymbolFlagConditional != 0
	e.RefImpl = flags&model.SymbolFlagRefImpl != 0
	e.Fixture = flags&model.SymbolFlagFixture != 0
	e.Callable = flags&model.SymbolFlagCallable != 0
	e.Alias = flags&model.SymbolFlagAlias != 0
	e.AddsMethod = flags&model.SymbolFlagAddsMethod != 0
	e.OptIn = flags&model.SymbolFlagOptIn != 0
}

// LoadSymbolIndex returns every symbol in a run, keyed by name.
//
// Resolution is a join between half a million references and ~94,000 symbols.
// Doing that in SQL per reference is half a million queries; doing it as a
// nested loop is 47 billion comparisons. An in-memory index keyed by name makes
// each lookup O(1) against a handful of candidates, and at roughly 10 MB per
// 100,000 symbols it comfortably fits.
//
// The scan interns the two columns that repeat. A file path is shared by every
// symbol the file declares and a kind by thousands of symbols, but database/sql
// hands back a freshly allocated string per row per column, so a 250,000-symbol
// run allocated 250,000 copies of 25,000 distinct paths. Interning them costs
// one map lookup per row and is the difference between the index holding the
// distinct strings and holding one per symbol.
func (r *Registry) LoadSymbolIndex(ctx context.Context, runID int64) (map[string][]SymbolIndexEntry, error) {
	rows, err := r.db.QueryContext(ctx, symbolIndexSelect+`
		 WHERE s.index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: load symbol index: %w", err)
	}
	index := make(map[string][]SymbolIndexEntry, 4096)
	if err := scanSymbolIndex(rows, index); err != nil {
		return nil, err
	}
	return index, nil
}

// LoadSymbolIndexFiles is LoadSymbolIndex for the symbols of some files: the
// same entries, keyed the same way. A reader that holds the run's index and
// knows which files changed (ChangedFilesSince) reads these rows and keeps
// the rest, in place of reading every symbol of the run again.
func (r *Registry) LoadSymbolIndexFiles(ctx context.Context, runID int64, fileIDs []int64) (map[string][]SymbolIndexEntry, error) {
	index := make(map[string][]SymbolIndexEntry, 64)
	for start := 0; start < len(fileIDs); start += idChunk {
		chunk := fileIDs[start:min(start+idChunk, len(fileIDs))]
		rows, err := r.db.QueryContext(ctx, symbolIndexSelect+`
			 WHERE s.index_run_id = ? AND s.file_id IN (`+placeholders(len(chunk))+`)`, runArgs(runID, chunk)...)
		if err != nil {
			return nil, fmt.Errorf("registry: load symbol index of files: %w", err)
		}
		if err := scanSymbolIndex(rows, index); err != nil {
			return nil, err
		}
	}
	return index, nil
}

// symbolIndexSelect reads the columns of a SymbolIndexEntry.
const symbolIndexSelect = `
		SELECT s.id, s.name, s.fqn, s.kind, s.file_id, f.path, s.exported, s.param_count,
		       f.language, s.return_type, s.flags, COALESCE(instr(CASE WHEN instr(s.signature, ':') > 0 THEN substr(s.signature, 1, instr(s.signature, ':') - 1) ELSE s.signature END, s.name || '<') > 0, 0)
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id`

// scanSymbolIndex adds the rows of a symbolIndexSelect query to index and
// closes rows.
func scanSymbolIndex(rows *sql.Rows, index map[string][]SymbolIndexEntry) error {
	defer rows.Close()
	paths := make(map[string]string, 4096)
	kinds := make(map[string]string, 32)
	intern := func(pool map[string]string, s string) string {
		if got, ok := pool[s]; ok {
			return got
		}
		pool[s] = s
		return s
	}
	for rows.Next() {
		var e SymbolIndexEntry
		var exported, paramCount, flags int
		if err := rows.Scan(&e.ID, &e.Name, &e.FQN, &e.Kind, &e.FileID, &e.FilePath,
			&exported, &paramCount, &e.Language, &e.ReturnType, &flags, &e.Generic); err != nil {
			return err
		}
		e.Exported = exported == 1
		e.setFlags(flags)
		e.ParamCount = model.Arity(paramCount)
		e.FilePath = intern(paths, e.FilePath)
		e.Kind = intern(kinds, e.Kind)
		e.Language = intern(kinds, e.Language)
		e.ReturnType = intern(kinds, e.ReturnType)
		// The name is already this bucket's key; reuse that copy rather than
		// keeping one more per candidate.
		if bucket, ok := index[e.Name]; ok {
			e.Name = bucket[0].Name
			index[e.Name] = append(bucket, e)
			continue
		}
		index[e.Name] = []SymbolIndexEntry{e}
	}
	return rows.Err()
}

// markChunk is how many outcomes go into one UPDATE statement.
//
// Three bound parameters per outcome, against SQLite's default limit of 32,766,
// so 512 leaves an order of magnitude of head-room. Larger chunks stop paying:
// the win is amortising statement dispatch and B-tree descent, and both are
// already amortised away by a few hundred rows.
const markChunk = 512

// MarkResolutions records outcomes for a batch of references.
//
// Takes an ordered slice rather than a map, and that is the performance fix,
// not a style preference. The previous signature was map[int64]ResolvedRef and
// this loop was `for refID := range results` — Go randomises map iteration, so
// 2.6 million single-row UPDATEs arrived at the B-tree in shuffled primary-key
// order. Every one of them was a fresh root-to-leaf descent into a table and
// two indexes that had long outgrown the page cache, so the cost per row rose
// with the corpus and resolution went superlinear. Measured on a 25,000-file
// tree: 111s of a 180s pass was spent here.
//
// Sorting by reference id turns those descents sequential, and folding the
// batch into UPDATE ... FROM (VALUES ...) statements of markChunk rows turns
// 2.6 million statement dispatches into about 5,000.
//
// The outcomes themselves are untouched: every reference still gets exactly the
// resolution and resolved_symbol_id the resolver chose for it.
func (r *Registry) MarkResolutions(ctx context.Context, results []RefOutcome) error {
	if len(results) == 0 {
		return nil
	}
	// Sort a copy: the caller owns its slice and reordering it under them would
	// be an invisible side effect.
	ordered := make([]RefOutcome, len(results))
	copy(ordered, results)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].RefID < ordered[j].RefID })

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: mark resolutions: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	args := make([]any, 0, markChunk*4)
	apply := func(stmt *sql.Stmt, batch []RefOutcome) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		args = args[:0]
		for _, o := range batch {
			// NULL, not zero: the column is a foreign key to symbols, and an
			// ambiguous or unresolved reference points at no symbol.
			var target any
			if o.SymbolID != 0 {
				target = o.SymbolID
			}
			external := 0
			if o.External {
				external = 1
			}
			args = append(args, o.RefID, target, string(o.Resolution), external)
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return fmt.Errorf("registry: mark resolutions for refs %d..%d: %w",
				batch[0].RefID, batch[len(batch)-1].RefID, err)
		}
		return nil
	}

	// Full chunks share one prepared statement; only the short trailing chunk
	// needs SQL of its own.
	whole, rest := len(ordered)/markChunk, len(ordered)%markChunk
	if whole > 0 {
		stmt, err := tx.PrepareContext(ctx, markResolutionsSQL(markChunk))
		if err != nil {
			return fmt.Errorf("registry: mark resolutions: prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for i := 0; i < whole; i++ {
			if err := apply(stmt, ordered[i*markChunk:(i+1)*markChunk]); err != nil {
				return err
			}
		}
	}
	if rest > 0 {
		stmt, err := tx.PrepareContext(ctx, markResolutionsSQL(rest))
		if err != nil {
			return fmt.Errorf("registry: mark resolutions: prepare remainder: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		if err := apply(stmt, ordered[len(ordered)-rest:]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// markResolutionsSQL builds an UPDATE ... FROM over an inline VALUES list of n
// (reference id, symbol id, resolution) triples.
func markResolutionsSQL(n int) string {
	var b strings.Builder
	b.Grow(96 + n*10)
	b.WriteString("WITH v(rid, sid, res, ext) AS (VALUES ")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("(?,?,?,?)")
	}
	b.WriteString(`) UPDATE symbol_references
		   SET resolved_symbol_id = v.sid, resolution = v.res, external = v.ext
		  FROM v
		 WHERE symbol_references.id = v.rid`)
	return b.String()
}

// RefOutcome is the outcome for one reference.
//
// Carries its own reference id so batches can travel as ordered slices. See
// MarkResolutions for why the order is load-bearing.
type RefOutcome struct {
	RefID      int64
	SymbolID   int64
	Resolution Resolution

	// External marks an unresolved call whose qualifier was shown to name
	// something outside the repository. Only meaningful with
	// ResolutionUnresolved. See migration 0001.
	External bool
}

// ResolutionStats reports how much of a run could actually be resolved.
//
// This is the number published as resolution precision. It is deliberately
// computed from recorded outcomes rather than estimated, because a tool that
// overstates how much of a codebase it understands is worse than one that
// admits its limits.
type ResolutionStats struct {
	Total      int64 `json:"total"`
	Resolved   int64 `json:"resolved"`
	Ambiguous  int64 `json:"ambiguous"`
	Unresolved int64 `json:"unresolved"`
	Ignored    int64 `json:"ignored"`
	Pending    int64 `json:"pending"`

	// ByCompiler is how many of Resolved were settled by an imported compiler
	// index rather than by the heuristic resolver. Reported separately because
	// the two are different claims to anyone deciding whether to trust an empty
	// `callers` result: one is a typechecker's answer, the other is name
	// matching plus an import heuristic.
	ByCompiler int64 `json:"by_compiler"`
}

// There is deliberately no all-references rate here. Resolved over Total reads
// as a defect rate while mostly measuring how much third-party code a project
// calls, and every surface that once published it has converged on BindingRate
// (see capability.CoverageFloor). Total and Unresolved remain fields, so a
// caller with a reason to want that ratio can still compute it — what is
// withheld is a method inviting it to be quoted as coverage.

// Bindable is the references that name something this index actually defines:
// the ones already bound, plus the ones with candidates it could not choose
// between.
//
// Unresolved rows are excluded on a stated ground, not a convenient one. The
// resolver records 'unresolved' when the name matched ZERO candidates in the
// index (see infer.Resolver), so no improvement to binding could ever bind
// them; only indexing more code could. Counting them as failures makes a
// binding rate read as a defect rate when it is largely a description of the
// project's dependency surface.
//
// THE EXCLUSION IS ONLY HONEST BECAUSE THE EXCLUDED ARE STILL REPORTED. An
// unresolved reference is not proof of anything about a library: it can equally
// be a definition in this repository that the extractor never emitted, and
// MarkCompilerResolutions measures exactly that population by binding the ones
// a compiler can settle. Callers must print Unresolved beside this rate, never
// instead of it.
func (s ResolutionStats) Bindable() int64 { return s.Resolved + s.Ambiguous }

// BindingRate is Resolved over Bindable. Zero when nothing was bindable, which
// is the answer rather than a division to hide.
func (s ResolutionStats) BindingRate() float64 {
	if b := s.Bindable(); b > 0 {
		return float64(s.Resolved) / float64(b)
	}
	return 0
}

// ResolutionStats reads outcome counts for a run.
func (r *Registry) ResolutionStats(ctx context.Context, runID int64) (ResolutionStats, error) {
	// Stored when `resolve` finished, if nothing has changed since; see
	// runstats.go. The live query below is what an older index gets.
	if s, ok, err := r.storedResolutionStats(ctx, runID); err != nil {
		return ResolutionStats{}, err
	} else if ok {
		return s, nil
	}
	// Changed since: the per-file shares, with the files the change touched
	// counted again, rather than every reference of the run.
	if s, ok, err := r.sharesResolutionStats(ctx, runID); err != nil {
		return ResolutionStats{}, err
	} else if ok {
		return s, nil
	}
	return r.computeResolutionStats(ctx, runID)
}

// computeResolutionStats is ResolutionStats read from the reference table.
func (r *Registry) computeResolutionStats(ctx context.Context, runID int64) (ResolutionStats, error) {
	if fullFigureScanHook != nil {
		fullFigureScanHook()
	}
	var s ResolutionStats
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM symbol_references
		  WHERE index_run_id = ? AND resolution_source = 'compiler'`, runID).
		Scan(&s.ByCompiler); err != nil {
		return s, fmt.Errorf("registry: resolution stats: %w", err)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT resolution, count(*) FROM symbol_references WHERE index_run_id = ? GROUP BY resolution ORDER BY resolution`, runID)
	if err != nil {
		return s, fmt.Errorf("registry: resolution stats: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var kind string
		var n int64
		if err := rows.Scan(&kind, &n); err != nil {
			return s, err
		}
		s.Total += n
		switch Resolution(kind) {
		case ResolutionResolved:
			s.Resolved = n
		case ResolutionAmbiguous:
			s.Ambiguous = n
		case ResolutionUnresolved:
			s.Unresolved = n
		case ResolutionIgnored:
			s.Ignored = n
		case ResolutionPending:
			s.Pending = n
		}
	}
	return s, rows.Err()
}

// ExternalReferences counts the unresolved references that were shown to leave
// the repository: a call qualified by an import of the standard library or of
// a third-party package, or made on a type imported from one.
//
// A subset of ResolutionStats.Unresolved, never added to it. It is a method of
// its own rather than a field of ResolutionStats because that struct is part
// of the portal's frozen response contract, and this number is a property of
// the resolver's evidence that only `graphlume resolve` reports.
func (r *Registry) ExternalReferences(ctx context.Context, runID int64) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM symbol_references
		  WHERE index_run_id = ? AND resolution = 'unresolved' AND external = 1`, runID).
		Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: external references: %w", err)
	}
	return n, nil
}

// ReferenceResolution is one recorded reference and what resolution did with
// it, located precisely enough to point a reader at the source line.
//
// This is the per-reference counterpart to ResolutionStats. The aggregate says
// a run resolved 84% of its references; this says which side of that number a
// particular reference fell on, and where it is written.
type ReferenceResolution struct {
	RefID      int64
	Name       string
	Kind       string
	Receiver   string
	Path       string
	Line       int
	Col        int
	Resolution Resolution
	SymbolID   int64 // 0 when the reference bound to no definition
}

// maxNameResolutions bounds ResolutionsForName when the caller asks for no
// limit of its own.
//
// Matched to the other by-symbol readers (IncomingEdges, SearchFiles) rather
// than picked fresh: this answers the same shape of question they do, and a
// caller that hands the result to an agent has the same context budget. A
// common name in a large tree has thousands of references, so an unbounded read
// here is how a diagnostic turns into an out-of-memory.
const maxNameResolutions = 50

// ResolutionsForName reports the recorded outcome of every reference written as
// name, so a missing edge can be diagnosed rather than merely observed.
//
// The absence of an edge is the one answer every tool in this space gives
// badly: an empty result reads identically whether the call does not exist, the
// file was never parsed, or the reference was seen and could not be bound. The
// outcomes are on disk (symbol_references.resolution), and reading them back
// as more than a percentage is what changes that. With them, "no CALLS edge from X to Y" becomes "the
// reference to Get at handler.go:88 is recorded ambiguous" — a blind spot the
// caller can act on instead of a silence it has to trust.
//
// Reads across the whole run rather than one file because the caller asking
// "why is there no edge?" knows the name it wants and not the file it is
// written in. idx_refs_name_binding starts with (index_run_id, name), so the
// scan is over the matching rows only.
//
// Ordered by file then position: stable across repeated calls, which the
// determinism gate requires, and it also groups a name's uses by the file they
// live in, which is how someone reading them wants them grouped.
func (r *Registry) ResolutionsForName(
	ctx context.Context,
	runID int64,
	name string,
	limit int,
) ([]ReferenceResolution, error) {
	if limit <= 0 {
		limit = maxNameResolutions
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.id, sr.name, sr.kind, sr.receiver, f.path,
		       sr.start_line, sr.start_col, sr.resolution,
		       COALESCE(sr.resolved_symbol_id, 0)
		  FROM symbol_references sr
		  JOIN files f ON f.id = sr.file_id
		 WHERE sr.index_run_id = ? AND sr.name = ?
		 ORDER BY f.path, sr.start_line, sr.start_col, sr.id
		 LIMIT ?`, runID, name, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: resolutions for reference %q: %w", name, err)
	}
	defer rows.Close()

	var out []ReferenceResolution
	for rows.Next() {
		var rr ReferenceResolution
		var resolution string
		if err := rows.Scan(&rr.RefID, &rr.Name, &rr.Kind, &rr.Receiver, &rr.Path,
			&rr.Line, &rr.Col, &resolution, &rr.SymbolID); err != nil {
			return nil, fmt.Errorf("registry: resolutions for reference %q: scan: %w", name, err)
		}
		rr.Resolution = Resolution(resolution)
		out = append(out, rr)
	}
	return out, rows.Err()
}

// UnresolvedReferences reports references that could not be bound or were ambiguous.
func (r *Registry) UnresolvedReferences(
	ctx context.Context,
	runID int64,
	limit int,
) ([]ReferenceResolution, error) {
	if limit <= 0 {
		limit = 100
	}
	// Files first, in path order, then each file's references by line. The
	// order asked for starts with the path, so this walk can stop at the limit
	// after reading a few files. Joined the other way round, SQLite read every
	// unbound reference of the run and sorted them all to keep the first few:
	// 1.4 million rows and 1.5 s on a 26,000-file repository, for 50.
	return r.unresolvedReferences(ctx, runID, nil, "", limit)
}

// UnresolvedToDefined is UnresolvedReferences without the references whose name
// this repository defines nowhere they could reach: builtins and library calls,
// which no index of the repository can bind. A call the resolver traced to an
// import from outside is one too, whatever its name. A definition counts when it can be
// called or named as a type and is in the reference's language or one it links
// with. A bare name does not count a method where the language has no bare
// method calls (open() in Python is not the open method of some class), and in
// Go counts only a definition of its own package. An assignment and a name
// passed as a value are left out: each is mostly a local variable, which has no
// definition to bind to.
func (r *Registry) UnresolvedToDefined(ctx context.Context, runID int64, limit int) ([]ReferenceResolution, error) {
	if limit <= 0 {
		limit = 100
	}
	return r.unresolvedReferences(ctx, runID, nil, `
		   AND sr.external = 0 AND sr.kind NOT IN ('reference.write', 'reference.call.indirect')
		   AND EXISTS (SELECT 1 FROM symbols d JOIN files df ON df.id = d.file_id
		                WHERE d.name = sr.name AND d.index_run_id = f.index_run_id
		                  AND d.kind IN ('function', 'method', 'class', 'interface', 'type_alias')
		                  AND (sr.receiver <> '' OR d.kind <> 'method'
		                       OR f.language NOT IN ('go', 'python', 'typescript', 'tsx', 'javascript', 'jsx', 'vue', 'svelte', 'rust', 'c'))
		                  AND (sr.receiver <> '' OR f.language <> 'go' OR `+dirSQL("df.path")+` = `+dirSQL("f.path")+`)
		                  AND `+linkedLanguage("df.language")+` = `+linkedLanguage("f.language")+`)`, limit)
}

// dirSQL is SQL for the directory of the path in col, its slash kept.
func dirSQL(col string) string { return `rtrim(` + col + `, replace(` + col + `, '/', ''))` }

// linkedLanguage is SQL for the language of col, the languages that call into
// each other's source directly given as one.
func linkedLanguage(col string) string {
	return `CASE WHEN ` + col + ` IN ('typescript', 'tsx', 'javascript', 'jsx', 'vue', 'svelte') THEN 'javascript'
		             WHEN ` + col + ` IN ('java', 'kotlin', 'scala', 'groovy') THEN 'java'
		             WHEN ` + col + ` IN ('c', 'cpp', 'objc') THEN 'c' ELSE ` + col + ` END`
}

// UnresolvedReferencesIn is UnresolvedReferences over the files at paths
// only, the limit applying to those files. A caller that serves one language
// at a time asks this: the run-wide list in path order, cut at the limit and
// then filtered, spends the whole limit on whichever language's paths sort
// first and leaves the others nothing.
func (r *Registry) UnresolvedReferencesIn(
	ctx context.Context,
	runID int64,
	paths []string,
	limit int,
) ([]ReferenceResolution, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	return r.unresolvedReferences(ctx, runID, paths, "", limit)
}

// unresolvedReferences is the shared query; nil paths means every file, and
// more is a further condition on sr and f.
func (r *Registry) unresolvedReferences(ctx context.Context, runID int64, paths []string, more string, limit int) ([]ReferenceResolution, error) {
	scope, args := "", []any{runID, runID}
	if paths != nil {
		list, err := json.Marshal(paths)
		if err != nil {
			return nil, fmt.Errorf("registry: unresolved references: encode paths: %w", err)
		}
		scope = `
		   AND f.path IN (SELECT value FROM json_each(?))`
		args = append(args, string(list))
	}
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.id, sr.name, sr.kind, sr.receiver, f.path,
		       sr.start_line, sr.start_col, sr.resolution,
		       COALESCE(sr.resolved_symbol_id, 0)
		  FROM files f
		 CROSS JOIN symbol_references sr ON sr.file_id = f.id
		 WHERE f.index_run_id = ? AND sr.index_run_id = ?`+scope+`
		   AND sr.resolution IN ('unresolved', 'ambiguous')
		   AND sr.kind <> 'documents'`+more+`
		 ORDER BY f.path, sr.start_line, sr.start_col, sr.id
		 LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: unresolved references for run %d: %w", runID, err)
	}
	defer rows.Close()

	var out []ReferenceResolution
	for rows.Next() {
		var rr ReferenceResolution
		var resolution string
		if err := rows.Scan(&rr.RefID, &rr.Name, &rr.Kind, &rr.Receiver, &rr.Path,
			&rr.Line, &rr.Col, &resolution, &rr.SymbolID); err != nil {
			return nil, fmt.Errorf("registry: unresolved references: scan: %w", err)
		}
		rr.Resolution = Resolution(resolution)
		out = append(out, rr)
	}
	return out, rows.Err()
}

// TableAccess is one statement's use of one table, staged for binding.
//
// Staged rather than resolved inline for the reason migration 0001 records: the
// table may be declared by a file that has not been parsed yet, and on an
// incremental update may not be reparsed at all.
type TableAccess struct {
	Table   string
	Access  string
	Verb    string
	SrcID   int64 // 0 when the statement sits outside every definition
	Line    int
	Certain bool
}

// AddTableAccess stages one table access.
func (w *Writer) AddTableAccess(ctx context.Context, fileID int64, a TableAccess) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	var src any
	if a.SrcID > 0 {
		src = a.SrcID
	}
	if _, err := w.tx.ExecContext(ctx, `
		INSERT INTO table_accesses
			(index_run_id, file_id, table_name, access, verb, src_symbol_id, start_line, certain, binding)
		VALUES (?,?,?,?,?,?,?,?, 'pending')`,
		w.runID, fileID, a.Table, a.Access, a.Verb, src, a.Line, boolToInt(a.Certain),
	); err != nil {
		return w.fail(fmt.Errorf("registry: add table access %q: %w", a.Table, err))
	}
	return w.rotate(ctx)
}

// ConfigUsage is one configuration read, staged for binding.
//
// There is no value field, and there must never be one. See migration 0001.
type ConfigUsage struct {
	Key       string
	Mechanism string
	SrcID     int64
	Line      int
}

// AddConfigUsage stages one configuration read.
func (w *Writer) AddConfigUsage(ctx context.Context, fileID int64, u ConfigUsage) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	var src any
	if u.SrcID > 0 {
		src = u.SrcID
	}
	if _, err := w.tx.ExecContext(ctx, `
		INSERT INTO config_usages
			(index_run_id, file_id, key_name, mechanism, src_symbol_id, start_line, binding)
		VALUES (?,?,?,?,?,?, 'pending')`,
		w.runID, fileID, u.Key, u.Mechanism, src, u.Line,
	); err != nil {
		return w.fail(fmt.Errorf("registry: add config usage %q: %w", u.Key, err))
	}
	return w.rotate(ctx)
}

// ParsedCallSite is one call the tree-sitter parser recognised: where it is
// written, and what it is written as.
//
// It carries no target on purpose. Whether the parser could BIND that name to a
// definition is the parser's guess, and the value of joining these against a
// compiler index is that the two sides are independent. The name is not a
// guess — it is the text of the callee expression, which is why it can be held
// against the compiler's answer without circularity.
type ParsedCallSite struct {
	Path string
	Line int
	// Col is the 0-based column where the call expression starts, which is the
	// start of its callee EXPRESSION (`ruleModel` for `ruleModel().Validate()`
	// on both of its calls), not of the called name. Two calls on one line are
	// told apart by it.
	Col  int
	Name string
	// Receiver is what the call was written against — `svc` in
	// `svc.delete_line(...)` — or empty for a bare call. It is recorded
	// because the parser emits BOTH a call named `delete_line` with receiver
	// `svc` AND a bare call named `svc` at the same column, and only the
	// receiver column says which of the two is the callee.
	Receiver string
	// Header says the call is written in a definition's header, which runs
	// in the scope the definition is written in (model.HeaderPart).
	Header model.HeaderPart
	// Bare says the parser read that the call has no receiver, so that Col is
	// where the called name itself starts.
	Bare bool
}

// ParsedCallSites returns every distinct position in a run where the parser
// recorded a call.
//
// THE PREDICATE IS COPIED, NOT REINVENTED. `kind LIKE '%call%'` and
// `start_line > 0` mirror internal/cli/accuracy.go's call-site denominator and
// infer.edgeKindFor, which maps any reference kind containing "call" onto a
// CALLS edge. Three definitions of "the parser saw a call here" that drift
// apart would let the importer create edges the accuracy report then scores
// against a different population, and nobody could locate the discrepancy.
//
// Ordered by path, line, name then receiver: a total order over the DISTINCT
// rows returned.
// The caller loads these into a set where order cannot matter, but an unordered
// read feeding a first-wins rule is how three determinism bugs have already
// shipped here, so the read is ordered at the source rather than trusted to
// stay order-insensitive.
//
// Unbounded by design, and it is the one read in this file that is: the caller
// needs the whole set to answer membership offline, and a limit would silently
// truncate a repository's calls into a partially promoted graph — worse than
// either extreme.
func (r *Registry) ParsedCallSites(ctx context.Context, runID int64) ([]ParsedCallSite, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT f.path, sr.start_line, sr.start_col, sr.name, sr.receiver, sr.flags & ?, sr.receiver_kind = ?
		  FROM symbol_references sr
		  JOIN files f ON f.id = sr.file_id
		 WHERE sr.index_run_id = ? AND sr.kind LIKE '%call%' AND sr.start_line > 0
		 ORDER BY f.path, sr.start_line, sr.start_col, sr.name, sr.receiver, 6, 7`,
		model.ReferenceFlagDecorator|model.ReferenceFlagSignature, model.ReceiverBare, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: parsed call sites for run %d: %w", runID, err)
	}
	defer rows.Close()

	var out []ParsedCallSite
	for rows.Next() {
		var cs ParsedCallSite
		var header int
		if err := rows.Scan(&cs.Path, &cs.Line, &cs.Col, &cs.Name, &cs.Receiver, &header, &cs.Bare); err != nil {
			return nil, fmt.Errorf("registry: parsed call sites for run %d: scan: %w", runID, err)
		}
		cs.Header = model.HeaderPartOfFlags(header)
		out = append(out, cs)
	}
	return out, rows.Err()
}

// CompilerResolutionStats reports one MarkCompilerResolutions call.
type CompilerResolutionStats struct {
	// Bound is references the compiler settled: the ones the resolver had not
	// bound plus the ones it had bound to another definition (Corrected).
	Bound int64
	// FromUnresolved and FromAmbiguous split Bound by what the resolver had
	// concluded. The split is the finding, not bookkeeping: a row the resolver
	// called 'unresolved' had NO candidate in this index, and the standard
	// reading of that outcome is "a call into a library". Every one the
	// compiler then binds to an indexed symbol is a reference that was in this
	// repository all along and the extractor or the resolver could not see —
	// so this number is the direct measure of how wrong that reading is.
	FromUnresolved int64
	FromAmbiguous  int64
	FromPending    int64
	// Corrected is the references the resolver had bound to one definition and
	// the compiler, at that very position, bound to another: they were moved.
	Corrected int64
	// Confirmed is the references the resolver had bound to this definition and
	// the compiler confirmed at this position, giving them compiler provenance.
	Confirmed int64
	// Overturned is the heuristic edges written from a reference the
	// compiler moved, still pointing at the definition the resolver had
	// chosen: removed with the move (see overturnedEdgesSQL).
	Overturned int64
}

// compilerSite is one reference as the settlement pass sees it.
type compilerSite struct {
	id         int64
	col        int
	resolution string
	source     string
	bound      int64
}

// compilerGroup is the references and the compiler occurrences of one
// (file, line, name).
type compilerGroup struct {
	file  int64
	line  int
	name  string
	have  bool
	refs  map[int64]*compilerSite
	order []int64
	occ   map[int]map[int64]struct{}
}

// compilerDecision is one reference the compiler settled.
type compilerDecision struct {
	rid, dst int64
	// old is what the resolver had bound the reference to, for a moved one.
	old       int64
	from      string
	moved     bool
	confirmed bool
}

// decide pairs the group's references with its occurrences and returns what the
// compiler settled. See MarkCompilerResolutions for the rule.
func (g *compilerGroup) decide() []compilerDecision {
	sites := make([]*compilerSite, 0, len(g.order))
	for _, id := range g.order {
		sites = append(sites, g.refs[id])
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].col < sites[j].col })
	occCols := make([]int, 0, len(g.occ))
	for c := range g.occ {
		occCols = append(occCols, c)
	}
	sort.Ints(occCols)
	refCols := make([]int, 0, len(sites))
	for _, s := range sites {
		if len(refCols) == 0 || refCols[len(refCols)-1] != s.col {
			refCols = append(refCols, s.col)
		}
	}
	dstAt := func(c int) (int64, bool) {
		ds := g.occ[c]
		if len(ds) != 1 {
			return 0, false
		}
		for d := range ds {
			return d, true
		}
		return 0, false
	}

	var out []compilerDecision
	paired := len(occCols) == len(refCols)
	if paired {
		for k, oc := range occCols {
			if _, one := dstAt(oc); !one || oc < refCols[k] || (k+1 < len(refCols) && oc >= refCols[k+1]) {
				paired = false
				break
			}
		}
	}
	if paired {
		byCol := make(map[int]int64, len(refCols))
		for k, rc := range refCols {
			byCol[rc], _ = dstAt(occCols[k])
		}
		for _, s := range sites {
			d := byCol[s.col]
			switch {
			case s.source == "compiler":
			case s.resolution != "resolved":
				out = append(out, compilerDecision{rid: s.id, dst: d, from: s.resolution})
			case s.bound != d:
				out = append(out, compilerDecision{rid: s.id, dst: d, old: s.bound, from: s.resolution, moved: true})
			default:
				out = append(out, compilerDecision{rid: s.id, dst: d, from: s.resolution, confirmed: true})
			}
		}
		return out
	}

	all := map[int64]struct{}{}
	for _, ds := range g.occ {
		for d := range ds {
			all[d] = struct{}{}
		}
	}
	if len(all) != 1 {
		return nil
	}
	var d int64
	for d = range all {
	}
	for _, s := range sites {
		if s.source == "compiler" || s.col > occCols[len(occCols)-1] { // a use starts at or before its name, so not after every one
			continue
		}
		if s.resolution != "resolved" {
			out = append(out, compilerDecision{rid: s.id, dst: d, from: s.resolution})
		} else if s.bound == d {
			out = append(out, compilerDecision{rid: s.id, dst: d, from: s.resolution, confirmed: true})
		}
	}
	return out
}

// MarkCompilerResolutions binds the references a compiler index settled.
//
// THE UNIT IS ONE (file, line, name). The references the parser recorded there
// and the occurrences the compiler resolved there to a definition spelled like
// the name are paired off by position, and each reference takes the definition
// of its occurrence:
//
//   - A reference starts at the beginning of its call expression, at or before
//     the identifier the compiler resolved, so the k-th reference by column and
//     the k-th occurrence by column are one use when the counts agree and each
//     occurrence lies between its reference and the next one (the join
//     scip.PromoteCalls makes for CALLS edges). The pairing is all or nothing
//     per group: one reference the compiler did not resolve, or one occurrence
//     the parser did not record, and none is paired.
//   - A paired reference the resolver left unbound is bound. A paired reference
//     the resolver BOUND to another definition is moved to the compiler's: the
//     compiler read the source and the resolver chose by name, and `c.header`
//     inside a test callback stays HonoRequest.header only until a compiler
//     says it is Context.header. The resolver's own verdict stays in
//     prior_resolution, which is what the accuracy report scores it by.
//   - A group that does not pair is settled as it always was, and only for
//     references the resolver left unbound: when the compiler put exactly one
//     definition on the whole (line, name), every unbound reference there is a
//     use of it. A bound reference in such a group is never touched.
//   - Two definitions at one column (an overload set) settle nothing there.
//   - A call written under an import's alias is not spelled like what it
//     reaches. It is paired with the compiler's call at its own column.
//
// WHY KEYED BY NAME AND NOT BY LINE. scip.PromoteCalls has to ask "what does
// the call ON this line reach", so it is restricted to lines the compiler
// resolved to a single target — on `total = compute(order.subtotal)` there is
// no single answer. This is a different question. A reference row already says
// which identifier it is, so `compute` and `subtotal` can each be settled on
// that same line without either being a guess.
//
// WHY THE RECEIVER FILTER DOES NOT APPLY HERE EITHER. `svc` in
// `svc.delete_line(...)` is genuinely a reference to `svc`; what was false was
// only the claim that it is CALLED. Binding it is correct, and refusing to
// would discard a fact the compiler actually proved.
//
// A reference the compiler resolved to something this repository does not
// define is the other half, and Proof.Apply makes it (see MarkRuledOut): this
// pass needs an occurrence that resolves INTO the index, that one needs every
// occurrence on the line to resolve outside it, so the two never disagree about
// a position.
//
// DETERMINISM. Groups are read in (file, line, name, reference, column) order
// and each is decided from its own rows alone.
func (r *Registry) MarkCompilerResolutions(ctx context.Context, runID int64) (CompilerResolutionStats, error) {
	return r.markCompilerResolutions(ctx, runID, nil, false)
}

// MarkCompilerResolutionsIn is MarkCompilerResolutions for the groups of the
// given files only: the references in them and the compiler edges evidenced
// in them.
//
// It decides exactly what MarkCompilerResolutions would, given that the run
// has not changed outside these files since a settlement of the whole run. A
// group is decided from its own rows alone, and deciding a group again when
// none of its rows changed decides nothing new: every reference a decision
// names is then a compiler resolution, which the rule passes over, and the
// rest are references the rule declined and still declines. So the groups
// outside the files would add nothing, and the counts are the same. An import
// that shares a scipimport.MarkScope names the files it wrote edges in.
func (r *Registry) MarkCompilerResolutionsIn(ctx context.Context, runID int64, files []string) (CompilerResolutionStats, error) {
	return r.markCompilerResolutions(ctx, runID, files, true)
}

// sameUse joins a reference to a compiler edge of its line: the reference is
// spelled like the definition, or it is a call written under an import's alias
// (`m()` after `from b import main as m`), which the edge's own column shows.
const sameUse = `(r.name = s.name
		             OR (r.receiver_kind = 'bare' AND r.start_col = e.evidence_col
		                 AND e.kind_id IN (SELECT id FROM edge_kinds WHERE name IN ('CALLS','INSTANTIATES'))))`

// compilerSitesSQL and compilerSitesInSQL read the settlement's groups, of the
// whole run or of the files in temp.compiler_scope. Driven from edges, the
// small side: ~94k compiler edges against ~514k references on a real
// repository (accuracy.go's 160 s query is the lesson).
const (
	compilerSitesSQL = `
		SELECT r.file_id, r.start_line, r.name, r.id, r.start_col, r.resolution,
		       r.resolution_source, COALESCE(r.resolved_symbol_id, 0), e.evidence_col, e.dst_id
		  FROM edges e
		  JOIN files  ef ON ef.id = e.evidence_file_id
		  JOIN symbols s ON s.id = e.dst_id
		  JOIN symbol_references r
		         ON r.file_id = ef.id
		        AND r.start_line = e.evidence_line
		        AND ` + sameUse + `
		        AND r.index_run_id = e.index_run_id
		 WHERE e.index_run_id = ? AND e.source_id = 1 AND e.evidence_line > 0
		 ORDER BY r.file_id, r.start_line, r.name, r.id, e.evidence_col`
	compilerSitesInSQL = `
		SELECT r.file_id, r.start_line, r.name, r.id, r.start_col, r.resolution,
		       r.resolution_source, COALESCE(r.resolved_symbol_id, 0), e.evidence_col, e.dst_id
		  FROM temp.compiler_scope cs
		  JOIN files  ef ON ef.index_run_id = ?1 AND ef.path = cs.path
		  JOIN edges e
		         ON e.index_run_id = ?1 AND e.evidence_file_id = ef.id
		        AND e.source_id = 1 AND e.evidence_line > 0
		  JOIN symbols s ON s.id = e.dst_id
		  JOIN symbol_references r
		         ON r.file_id = ef.id
		        AND r.start_line = e.evidence_line
		        AND ` + sameUse + `
		        AND r.index_run_id = e.index_run_id
		 ORDER BY r.file_id, r.start_line, r.name, r.id, e.evidence_col`
)

func (r *Registry) markCompilerResolutions(ctx context.Context, runID int64, files []string, scoped bool) (CompilerResolutionStats, error) {
	var st CompilerResolutionStats
	if scoped && len(files) == 0 {
		return st, nil
	}

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS temp.compiler_bound`); err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TEMP TABLE compiler_bound (rid INTEGER PRIMARY KEY, dst INTEGER NOT NULL, old INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID`); err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: %w", err)
	}

	query := compilerSitesSQL
	if scoped {
		query = compilerSitesInSQL
		for _, q := range []string{`DROP TABLE IF EXISTS temp.compiler_scope`,
			`CREATE TEMP TABLE compiler_scope (path TEXT PRIMARY KEY) WITHOUT ROWID`} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return st, fmt.Errorf("registry: mark compiler resolutions: scope: %w", err)
			}
		}
		ins, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO temp.compiler_scope (path) VALUES (?)`)
		if err != nil {
			return st, fmt.Errorf("registry: mark compiler resolutions: scope: %w", err)
		}
		for _, f := range files {
			if _, err := ins.ExecContext(ctx, f); err != nil {
				_ = ins.Close()
				return st, fmt.Errorf("registry: mark compiler resolutions: scope: %w", err)
			}
		}
		_ = ins.Close()
	}

	rows, err := tx.QueryContext(ctx, query, runID)
	if err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: read: %w", err)
	}

	var (
		g       compilerGroup
		decided []compilerDecision
	)
	flush := func() {
		if g.have {
			decided = append(decided, g.decide()...)
		}
		g = compilerGroup{}
	}
	for rows.Next() {
		var file, rid, bound, dst int64
		var line, col, ecol int
		var name, resolution, source string
		if err := rows.Scan(&file, &line, &name, &rid, &col, &resolution, &source, &bound, &ecol, &dst); err != nil {
			_ = rows.Close()
			return st, fmt.Errorf("registry: mark compiler resolutions: scan: %w", err)
		}
		if g.have && (g.file != file || g.line != line || g.name != name) {
			flush()
		}
		if !g.have {
			g = compilerGroup{file: file, line: line, name: name, have: true,
				refs: map[int64]*compilerSite{}, occ: map[int]map[int64]struct{}{}}
		}
		if _, ok := g.refs[rid]; !ok {
			g.refs[rid] = &compilerSite{id: rid, col: col, resolution: resolution, source: source, bound: bound}
			g.order = append(g.order, rid)
		}
		if g.occ[ecol] == nil {
			g.occ[ecol] = map[int64]struct{}{}
		}
		g.occ[ecol][dst] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return st, fmt.Errorf("registry: mark compiler resolutions: read: %w", err)
	}
	_ = rows.Close()
	flush()

	if len(decided) == 0 {
		if err := dropCompilerTemps(ctx, tx); err != nil {
			return st, err
		}
		return st, tx.Commit()
	}

	ins, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO temp.compiler_bound (rid, dst, old) VALUES (?, ?, ?)`)
	if err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: %w", err)
	}
	for _, d := range decided {
		old := int64(0)
		if d.moved {
			old = d.old
		}
		if _, err := ins.ExecContext(ctx, d.rid, d.dst, old); err != nil {
			_ = ins.Close()
			return st, fmt.Errorf("registry: mark compiler resolutions: bind: %w", err)
		}
		if d.confirmed {
			st.Confirmed++
		} else {
			st.Bound++
			switch {
			case d.moved:
				st.Corrected++
			case Resolution(d.from) == ResolutionUnresolved:
				st.FromUnresolved++
			case Resolution(d.from) == ResolutionAmbiguous:
				st.FromAmbiguous++
			case Resolution(d.from) == ResolutionPending:
				st.FromPending++
			}
		}
	}
	_ = ins.Close()

	// The edge the resolver wrote from a reference the compiler moves is a
	// claim the compiler has just proven false: removed in the same step, so a
	// full build, which binds heuristically and then settles, keeps what an
	// incremental one does, where the settled reference is never bound
	// heuristically again. Before the UPDATE, while each moved reference
	// still names the definition the edge points at.
	n, err := withdrawOverturned(ctx, tx, r.now())
	if err != nil {
		return st, err
	}
	st.Overturned = n

	if _, err := tx.ExecContext(ctx, `
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution
		                                 ELSE prior_resolution END,
		       resolution_source  = 'compiler',
		       resolution         = 'resolved',
		       external           = 0,
		       resolved_symbol_id = (SELECT dst FROM temp.compiler_bound WHERE rid = symbol_references.id)
		 WHERE id IN (SELECT rid FROM temp.compiler_bound)`); err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: update: %w", err)
	}

	if err := dropCompilerTemps(ctx, tx); err != nil {
		return st, err
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: mark compiler resolutions: commit: %w", err)
	}
	return st, nil
}

// overturnedEdgesSQL selects the heuristic edges written from a reference the
// compiler moves: evidenced at the reference's own file, line and column, of
// any kind (a write of a field is a WRITES edge, the compiler's proof of the
// same site a REFERENCES one), pointing at the definition the resolver had
// bound it to. An edge another reference of that line and name also stands
// for is kept: only the moved one is disproved. Measured on gitleaks:
// `tool.Driver.Rules = ...` at report/sarif.go:50 kept a medium WRITES edge
// to config.Config.Rules beside the compiler's edge to report's Rules, after
// a full build only.
const overturnedEdgesSQL = `
	SELECT e.id
	  FROM temp.compiler_bound b
	 CROSS JOIN symbol_references r ON r.id = b.rid
	 CROSS JOIN edges e INDEXED BY idx_edges_evidence
	         ON e.evidence_file_id = r.file_id AND e.evidence_line = r.start_line
	 WHERE b.old <> 0 AND b.old <> b.dst
	   AND e.index_run_id = r.index_run_id AND e.source_id <> 1
	   AND e.evidence_col = r.start_col AND e.dst_id = b.old
	   AND NOT EXISTS (
	       SELECT 1 FROM symbol_references o
	        WHERE o.index_run_id = r.index_run_id AND o.file_id = r.file_id
	          AND o.start_line = r.start_line AND o.start_col = r.start_col
	          AND o.id <> r.id AND +o.resolved_symbol_id = b.old
	          AND o.id NOT IN (SELECT rid FROM temp.compiler_bound))`

// withdrawOverturned records and deletes the edges overturnedEdgesSQL selects.
func withdrawOverturned(ctx context.Context, tx *sql.Tx, now int64) (int64, error) {
	for _, q := range []string{`DROP TABLE IF EXISTS temp.compiler_overturned`,
		`CREATE TEMP TABLE compiler_overturned (id INTEGER PRIMARY KEY)`,
		`INSERT OR IGNORE INTO temp.compiler_overturned (id) ` + overturnedEdgesSQL} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return 0, fmt.Errorf("registry: mark compiler resolutions: overturned edges: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, recordWithdrawal+`e.id IN (SELECT id FROM temp.compiler_overturned)`,
		withdrawnCompilerContradicted, now); err != nil {
		return 0, fmt.Errorf("registry: mark compiler resolutions: record overturned edges: %w", err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE id IN (SELECT id FROM temp.compiler_overturned)`)
	if err != nil {
		return 0, fmt.Errorf("registry: mark compiler resolutions: delete overturned edges: %w", err)
	}
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS temp.compiler_overturned`); err != nil {
		return 0, fmt.Errorf("registry: mark compiler resolutions: %w", err)
	}
	return n, nil
}

// dropCompilerTemps removes the settlement's temp tables before it commits.
func dropCompilerTemps(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{`DROP TABLE IF EXISTS temp.compiler_bound`, `DROP TABLE IF EXISTS temp.compiler_scope`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("registry: mark compiler resolutions: %w", err)
		}
	}
	return nil
}
