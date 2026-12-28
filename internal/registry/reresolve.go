package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Reads and writes for choosing which references an incremental pass must
// resolve again. The choice itself, and why each rule is there, lives in
// internal/pipeline/reresolve.go; this file only answers its questions.
//
// Every question is answered per FILE, never per reference. A file is the
// unit resolution works in: the call that produced a variable's value is
// looked up among the calls bound in the same pass over the same file
// (symbol_references.value_line), and two references on one line share one
// edge row (the edges table's unique key has no column). Re-resolving part of
// a file gets both wrong, so a file is reset whole or not at all.

// resolverEdgeKinds are the edge kinds the reference resolver writes. Nothing
// else writes them with source 'source_code' (analysis writes EXPOSES, READS
// and the rest), which is what lets a reset remove exactly the resolver's
// output for a file and leave everything else the file produced in place.
const resolverEdgeKinds = `'CALLS','INSTANTIATES','EXTENDS','IMPLEMENTS','REFERENCES','DOCUMENTS'`

// resolverWriteKind is the one kind the resolver shares: it writes WRITES for
// an assignment, and the table binder writes WRITES for an SQL statement. A
// reset drops the first and keeps the second (tableAccessEdge): the binder does
// not run again for every file that is resolved again.
const resolverWriteKind = `'WRITES'`

// tableAccessEdge is true of an edge e, evidenced in the file f, that the
// table binder wrote.
const tableAccessEdge = `EXISTS (
		       SELECT 1 FROM table_accesses ta
		        WHERE ta.file_id = f.id AND ta.start_line = e.evidence_line AND ta.bound_symbol_id = e.dst_id)`

// idChunk bounds how many ids or names one statement binds.
const idChunk = 500

// SymbolSignature is what resolution can see of a definition other than its
// row id and position: the fields of SymbolIndexEntry that a candidate is
// judged by. Two versions of a file whose signatures are equal offer every
// reference the same candidates.
//
// Private, Trait, Singleton, Conditional and RefImpl are the symbols.flags bits
// the resolver reads: unreachablePrivate and inherited dispatch (Private), trait
// overrides (Trait), Ruby class-method dispatch (Singleton), and the Rust and C
// conditional tie-breaks (Conditional, RefImpl). A change to any of them can
// change which candidate a reference in another file binds to (as can OptIn,
// between the Go files of two builds), so it is a
// signature change. TestSymbolSignatureCoversEveryJudgedField keeps this list
// whole.
type SymbolSignature struct {
	Name       string
	Kind       string
	FQN        string
	Exported   bool
	ParamCount int
	ReturnType string

	Private, Trait, Singleton, Conditional, RefImpl, Fixture, Callable, Alias, AddsMethod, OptIn bool

	// SigHash is model.Symbol.SigHash: the declaration as written, which
	// moves with a parameter's type, a receiver, a type parameter or a
	// decorator that none of the fields above records. 0 is not computed.
	SigHash int64
}

// Key is the signature as one comparable string.
func (s SymbolSignature) Key() string {
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	return strings.Join([]string{
		s.Name, s.Kind, s.FQN, b(s.Exported), fmt.Sprint(s.ParamCount), s.ReturnType,
		b(s.Private), b(s.Trait), b(s.Singleton), b(s.Conditional), b(s.RefImpl), b(s.Fixture), b(s.Callable), b(s.Alias), b(s.AddsMethod), b(s.OptIn),
		strconv.FormatInt(s.SigHash, 16),
	}, "\x00")
}

// SignatureOf is a parsed symbol as resolution judges it.
func SignatureOf(s model.Symbol) SymbolSignature {
	return SymbolSignature{
		Name: s.Name, Kind: string(s.Kind), FQN: s.FQN, Exported: s.Exported,
		ParamCount: int(s.ParamCount), ReturnType: s.ReturnType,
		Private: s.Private, Trait: s.Trait, Singleton: s.Singleton,
		Conditional: s.Conditional, RefImpl: s.RefImpl, Fixture: s.Fixture, Callable: s.Callable, Alias: s.Alias, AddsMethod: s.AddsMethod, OptIn: s.OptIn, SigHash: s.SigHash,
	}
}

// setFlags reads the symbols.flags bit set into the signature, as
// SymbolIndexEntry.setFlags does for a candidate.
func (s *SymbolSignature) setFlags(flags int) {
	s.Private, s.Trait = flags&model.SymbolFlagPrivate != 0, flags&model.SymbolFlagTrait != 0
	s.Singleton, s.Conditional = flags&model.SymbolFlagSingleton != 0, flags&model.SymbolFlagConditional != 0
	s.RefImpl = flags&model.SymbolFlagRefImpl != 0
	s.Fixture = flags&model.SymbolFlagFixture != 0
	s.Callable = flags&model.SymbolFlagCallable != 0
	s.Alias = flags&model.SymbolFlagAlias != 0
	s.AddsMethod = flags&model.SymbolFlagAddsMethod != 0
	s.OptIn = flags&model.SymbolFlagOptIn != 0
}

// FileSnapshot is a file as the committed run holds it, read before an
// incremental pass replaces or deletes it.
type FileSnapshot struct {
	Path     string
	Language string
	Symbols  []SymbolSignature
	Imports  []Import
}

// SnapshotFile reads one file's definitions and imports. A path the run does
// not hold returns ok=false.
func (r *Registry) SnapshotFile(ctx context.Context, runID int64, path string) (FileSnapshot, bool, error) {
	snap := FileSnapshot{Path: path}
	var fileID int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id, language FROM files WHERE index_run_id = ? AND path = ?`, runID, path).
		Scan(&fileID, &snap.Language)
	if errors.Is(err, sql.ErrNoRows) {
		return snap, false, nil
	}
	if err != nil {
		return snap, false, fmt.Errorf("registry: snapshot %s: %w", path, err)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT name, kind, fqn, exported, param_count, return_type, flags, COALESCE(sig_hash, 0)
		  FROM symbols WHERE file_id = ? AND kind <> ?`, fileID, FileCallerKind)
	if err != nil {
		return snap, false, fmt.Errorf("registry: snapshot %s: symbols: %w", path, err)
	}
	for rows.Next() {
		var s SymbolSignature
		var exported, flags int
		if err := rows.Scan(&s.Name, &s.Kind, &s.FQN, &exported, &s.ParamCount, &s.ReturnType, &flags, &s.SigHash); err != nil {
			_ = rows.Close()
			return snap, false, err
		}
		s.Exported = exported == 1
		s.setFlags(flags)
		snap.Symbols = append(snap.Symbols, s)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return snap, false, err
	}
	if snap.Imports, err = r.importsForFile(ctx, fileID); err != nil {
		return snap, false, err
	}
	return snap, true, nil
}

// InheritancePair is one supertype relation as resolution reads it: by type
// name (see Supertypes), attributed to the file whose reference stated it.
type InheritancePair struct {
	File, Kind, Sub, Super string
}

// HeuristicInheritance lists the EXTENDS and IMPLEMENTS edges the reference
// resolver wrote that are evidenced in the given files or touch a definition
// in them. Compiler edges are left out: resolution does not re-create them.
func (r *Registry) HeuristicInheritance(ctx context.Context, runID int64, paths []string) ([]InheritancePair, error) {
	var out []InheritancePair
	for start := 0; start < len(paths); start += idChunk {
		chunk := paths[start:min(start+idChunk, len(paths))]
		// The edges evidenced in the files are found by the file's id, or by
		// its path for an edge written while the run held no such file
		// (store.EdgeAtFile), each through its index. Matching the view's
		// evidence_file, which is computed per row, read every edge of the
		// run: 0.4 s a call on a run of 120,000 edges, three calls an update.
		var args []any
		for range 4 {
			args = append(args, runID)
			for _, p := range chunk {
				args = append(args, p)
			}
		}
		in := placeholders(len(chunk))
		rows, err := r.db.QueryContext(ctx, `
			SELECT e.evidence_file, e.kind, s.name, d.name
			  FROM edges_v e
			  JOIN symbols s ON s.id = e.src_id
			  JOIN symbols d ON d.id = e.dst_id
			 WHERE e.id IN (
			       SELECT e0.id FROM files f JOIN edges e0 ON e0.evidence_file_id = f.id
			        WHERE f.index_run_id = ? AND f.path IN (`+in+`) AND e0.index_run_id = f.index_run_id
			       UNION
			       SELECT e1.id FROM edges e1
			        WHERE e1.index_run_id = ? AND e1.evidence_path IN (`+in+`) AND e1.evidence_file_id IS NULL
			       UNION
			       SELECT e2.id FROM files f JOIN symbols x ON x.file_id = f.id
			         JOIN edges_v e2 ON e2.src_id = x.id
			        WHERE f.index_run_id = ? AND f.path IN (`+in+`)
			       UNION
			       SELECT e3.id FROM files f JOIN symbols x ON x.file_id = f.id
			         JOIN edges_v e3 ON e3.dst_id = x.id
			        WHERE f.index_run_id = ? AND f.path IN (`+in+`))
			   AND e.kind IN ('EXTENDS','IMPLEMENTS') AND e.source <> 'compiler'`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: heuristic inheritance: %w", err)
		}
		for rows.Next() {
			var p InheritancePair
			if err := rows.Scan(&p.File, &p.Kind, &p.Sub, &p.Super); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out = append(out, p)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// EdgeEvidenceTouching lists the files that evidence a resolver edge whose
// source or target is a definition in one of the given files.
//
// Replacing or deleting a file removes those edges by cascade. A reference
// bound to one of the file's definitions is reset to pending by the replace
// itself (deleteFileRows), but an edge can also START in the file while its
// evidence is elsewhere (`impl Trait for Type` in Rust, where Type is defined
// in another file), and nothing resets the reference behind that one.
func (r *Registry) EdgeEvidenceTouching(ctx context.Context, runID int64, paths []string) ([]string, error) {
	seen := map[string]struct{}{}
	for start := 0; start < len(paths); start += idChunk {
		chunk := paths[start:min(start+idChunk, len(paths))]
		args := []any{runID}
		for _, p := range chunk {
			args = append(args, p)
		}
		args = append(args, runID)
		for _, p := range chunk {
			args = append(args, p)
		}
		in := placeholders(len(chunk))
		rows, err := r.db.QueryContext(ctx, `
			SELECT DISTINCT e.evidence_file FROM files f JOIN symbols x ON x.file_id = f.id
			  JOIN edges_v e ON e.src_id = x.id
			 WHERE f.index_run_id = ? AND f.path IN (`+in+`)
			   AND e.source <> 'compiler' AND e.kind IN (`+resolverEdgeKinds+`)
			UNION
			SELECT DISTINCT e.evidence_file FROM files f JOIN symbols x ON x.file_id = f.id
			  JOIN edges_v e ON e.dst_id = x.id
			 WHERE f.index_run_id = ? AND f.path IN (`+in+`)
			   AND e.source <> 'compiler' AND e.kind IN (`+resolverEdgeKinds+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: edge evidence touching files: %w", err)
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				_ = rows.Close()
				return nil, err
			}
			seen[p] = struct{}{}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return sortedKeys(seen), nil
}

// FileRef is a file id with its path and language.
type FileRef struct {
	ID       int64
	Path     string
	Language string
}

// RunFiles lists every file of a run, by path.
func (r *Registry) RunFiles(ctx context.Context, runID int64) ([]FileRef, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, path, language FROM files WHERE index_run_id = ? ORDER BY path`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: run files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []FileRef
	for rows.Next() {
		var f FileRef
		if err := rows.Scan(&f.ID, &f.Path, &f.Language); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FilesWithPendingReferences lists the files holding a reference no pass has
// decided yet.
func (r *Registry) FilesWithPendingReferences(ctx context.Context, runID int64) ([]int64, error) {
	return r.fileIDs(ctx, `
		SELECT DISTINCT file_id FROM symbol_references
		 WHERE index_run_id = ? AND resolution = 'pending'`, runID)
}

// FilesReferencingNames lists the files holding a reference, in any outcome,
// written with one of the given names. Exact spelling: idx_refs_name_binding.
func (r *Registry) FilesReferencingNames(ctx context.Context, runID int64, names []string) ([]int64, error) {
	return r.chunkedFileIDs(ctx, names, func(n int) string {
		return `SELECT DISTINCT file_id FROM symbol_references
		         WHERE index_run_id = ? AND name IN (` + placeholders(n) + `)`
	}, runID)
}

// FilesReferencingNamesFolded is FilesReferencingNames ignoring case, over the
// files of the given languages only: the languages whose names resolution
// folds (infer.LanguageSpec.FoldNames). lowered must be lower-case.
func (r *Registry) FilesReferencingNamesFolded(ctx context.Context, runID int64, languages, lowered []string) ([]int64, error) {
	if len(languages) == 0 {
		return nil, nil
	}
	pre := []any{runID}
	for _, l := range languages {
		pre = append(pre, l)
	}
	return r.chunkedFileIDs(ctx, lowered, func(n int) string {
		return `SELECT DISTINCT sr.file_id FROM files f JOIN symbol_references sr ON sr.file_id = f.id
		         WHERE f.index_run_id = ? AND f.language IN (` + placeholders(len(languages)) + `)
		           AND lower(sr.name) IN (` + placeholders(n) + `)`
	}, pre...)
}

// DistinctReceivers lists every receiver a reference of the run is written
// on. Read from idx_refs_run_receiver (migration 0001), so it costs one pass over that
// index, not over the table.
func (r *Registry) DistinctReceivers(ctx context.Context, runID int64) ([]string, error) {
	runWideNameScans.Add(1)
	return r.strings(ctx, `
		SELECT DISTINCT receiver FROM symbol_references INDEXED BY idx_refs_run_receiver
		 WHERE index_run_id = ? AND receiver <> ''`, runID)
}

// FilesWithReceivers lists the files holding a reference written on one of
// the given receivers, exactly as spelled.
func (r *Registry) FilesWithReceivers(ctx context.Context, runID int64, receivers []string) ([]int64, error) {
	return r.chunkedFileIDs(ctx, receivers, func(n int) string {
		return `SELECT DISTINCT file_id FROM symbol_references INDEXED BY idx_refs_run_receiver
		         WHERE index_run_id = ? AND receiver <> '' AND receiver IN (` + placeholders(n) + `)`
	}, runID)
}

// ImportRow is one distinct import written in a run.
type ImportRow struct {
	Path, Alias string
}

// DistinctImportRows lists every distinct (path, alias) a file of the run
// imports.
func (r *Registry) DistinctImportRows(ctx context.Context, runID int64) ([]ImportRow, error) {
	runWideNameScans.Add(1)
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT path, alias FROM file_imports WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: distinct imports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []ImportRow
	for rows.Next() {
		var i ImportRow
		if err := rows.Scan(&i.Path, &i.Alias); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// FileIDsImporting lists the files that import one of the given paths.
func (r *Registry) FileIDsImporting(ctx context.Context, runID int64, paths []string) ([]int64, error) {
	return r.chunkedFileIDs(ctx, paths, func(n int) string {
		return `SELECT DISTINCT file_id FROM file_imports
		         WHERE index_run_id = ? AND path IN (` + placeholders(n) + `)`
	}, runID)
}

// FilesReExporting lists the files that import one of the given paths and pass
// on some of what they import: an ECMAScript barrel, a Dart library or a D
// module with an export row.
func (r *Registry) FilesReExporting(ctx context.Context, runID int64, paths []string) ([]int64, error) {
	return r.chunkedFileIDs(ctx, paths, func(n int) string {
		return `SELECT DISTINCT i.file_id FROM file_imports i
		         WHERE i.index_run_id = ? AND i.path IN (` + placeholders(n) + `)
		           AND EXISTS (SELECT 1 FROM file_imports e
		                        WHERE e.file_id = i.file_id AND (e.alias = 'export' OR e.alias LIKE 'export;%'))`
	}, runID)
}

// FilesBoundToReturnTypes lists the files holding a reference bound to a
// definition that declares it returns one of the given type names: the calls
// a variable's type is read from (see migration 0001).
func (r *Registry) FilesBoundToReturnTypes(ctx context.Context, runID int64, types []string) ([]int64, error) {
	return r.chunkedFileIDs(ctx, types, func(n int) string {
		return `SELECT DISTINCT sr.file_id FROM symbols s
		          JOIN symbol_references sr ON sr.resolved_symbol_id = s.id
		         WHERE s.index_run_id = ? AND s.return_type IN (` + placeholders(n) + `)`
	}, runID)
}

// NamesInFilesDefining lists every definition name in a file that defines a
// type of one of the given names, together with every definition whose
// qualified name places it inside such a type. It is the over-approximation
// of "the members of these types" that a change of ancestry needs.
func (r *Registry) NamesInFilesDefining(ctx context.Context, runID int64, types []string) ([]string, error) {
	seen := map[string]struct{}{}
	for start := 0; start < len(types); start += idChunk {
		chunk := types[start:min(start+idChunk, len(types))]
		args := []any{runID, runID}
		for _, t := range chunk {
			args = append(args, t)
		}
		got, err := r.strings(ctx, `
			SELECT DISTINCT s.name FROM symbols s
			 WHERE s.index_run_id = ? AND s.kind <> 'file' AND s.file_id IN (
			       SELECT t.file_id FROM symbols t
			        WHERE t.index_run_id = ? AND t.name IN (`+placeholders(len(chunk))+`))`, args...)
		if err != nil {
			return nil, err
		}
		for _, n := range got {
			seen[n] = struct{}{}
		}
	}
	// Members declared outside the type's own file (a Go method in another
	// file of the package, an Objective-C category, a C# partial class) are
	// found by their qualified name. A substring of a qualified name has no
	// index, so this scans the run's symbols; it runs only when an ancestry
	// changed. The match is made in Go, in one pass over each name
	// (memberFQNMatcher): testing every pattern with instr in SQL cost one
	// scan of the name per pattern, 1.2 s for 50 types (200 patterns) on a
	// 31,000-symbol run, where reading the names is 20 ms.
	if len(types) > 0 {
		match := newMemberFQNMatcher(types)
		rows, err := r.db.QueryContext(ctx,
			`SELECT name, fqn FROM symbols WHERE index_run_id = ? AND kind <> 'file'`, runID)
		if err != nil {
			return nil, fmt.Errorf("registry: member names: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name, fqn string
			if err := rows.Scan(&name, &fqn); err != nil {
				return nil, fmt.Errorf("registry: member names: %w", err)
			}
			if match.matches(fqn) {
				seen[name] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("registry: member names: %w", err)
		}
	}
	return sortedKeys(seen), nil
}

// memberFQNMatcher reports whether a qualified name places a definition inside
// one of a set of types: whether it contains, for some type T of the set, one
// of ":T.", ".T.", "(T)" or "*T)". It is the same test as looking for each of
// those 4*len(types) strings in turn, made in one pass: an occurrence of
// opener+T+closer starts at an opener byte, so it looks at every opener byte
// of the name, and for every length a type of the set has, whether the bytes
// after it are a type of the set followed by that opener's closer.
type memberFQNMatcher struct {
	types   map[string]struct{}
	lengths []int // the distinct lengths of the types, ascending
}

func newMemberFQNMatcher(types []string) memberFQNMatcher {
	m := memberFQNMatcher{types: make(map[string]struct{}, len(types))}
	byLen := map[int]bool{}
	for _, t := range types {
		m.types[t] = struct{}{}
		if !byLen[len(t)] {
			byLen[len(t)] = true
			m.lengths = append(m.lengths, len(t))
		}
	}
	sort.Ints(m.lengths)
	return m
}

// memberCloser is the byte that must follow the type after each opener.
func memberCloser(opener byte) (byte, bool) {
	switch opener {
	case ':', '.':
		return '.', true
	case '(', '*':
		return ')', true
	}
	return 0, false
}

func (m memberFQNMatcher) matches(fqn string) bool {
	for i := 0; i < len(fqn); i++ {
		closer, ok := memberCloser(fqn[i])
		if !ok {
			continue
		}
		for _, l := range m.lengths {
			end := i + 1 + l // index of the closer
			if end >= len(fqn) {
				break
			}
			if fqn[end] != closer {
				continue
			}
			if _, ok := m.types[fqn[i+1:end]]; ok {
				return true
			}
		}
	}
	return false
}

// SymbolNamesUnder lists every definition name in the files under dir ("" is
// the whole run).
func (r *Registry) SymbolNamesUnder(ctx context.Context, runID int64, dir string) ([]string, error) {
	if dir == "" {
		return r.strings(ctx, `SELECT DISTINCT name FROM symbols WHERE index_run_id = ? AND kind <> 'file'`, runID)
	}
	return r.strings(ctx, `
		SELECT DISTINCT s.name FROM files f JOIN symbols s ON s.file_id = f.id
		 WHERE f.index_run_id = ? AND f.path >= ? AND f.path < ? AND s.kind <> 'file'`,
		runID, dir+"/", dir+"0")
}

// ResetFileResolutions returns every reference of the given files to pending
// and removes the edges the resolver wrote for them, so the next Resolve binds
// those files again exactly as a first resolve would.
//
// A reference a compiler settled (resolution_source 'compiler') keeps its
// outcome and its edge: resolution does not re-create either, and the passes
// that do (the Go type check, RestoreCompilerProof) run after it.
//
// The edges removed are exactly those of the references being reset, matched
// on file, line and target, which is how the resolver writes them. A resolver
// edge no reset reference accounts for stays: the Go type check leaves the
// heuristic edge of a call into a file excluded by build constraints beside
// the reference it settled, and a reset must not remove what resolution will
// not write again.
func (r *Registry) ResetFileResolutions(ctx context.Context, runID int64, fileIDs []int64) (refs, edges int, err error) {
	if len(fileIDs) == 0 {
		return 0, 0, nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: reset file resolutions: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	refs, edges, err = resetFilesTx(ctx, tx, runID, fileIDs)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("registry: reset file resolutions: commit: %w", err)
	}
	return refs, edges, nil
}

// resetFilesTx is ResetFileResolutions inside the caller's transaction.
func resetFilesTx(ctx context.Context, tx *sql.Tx, runID int64, fileIDs []int64) (refs, edges int, err error) {
	if len(fileIDs) == 0 {
		return 0, 0, nil
	}
	ids := append([]int64(nil), fileIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for start := 0; start < len(ids); start += idChunk {
		n, err := resetResolutions(ctx, tx, runID, ids[start:min(start+idChunk, len(ids))])
		if err != nil {
			return 0, 0, err
		}
		edges += n
	}
	// A chunk of files in one statement and not a file each: inside a write
	// pass SQLite keeps what the savepoint overwrote in memory and walks all of
	// it at the end of every statement, which for the callers of a file
	// thousands depend on was a sixth of the edit's CPU.
	for start := 0; start < len(ids); start += idChunk {
		chunk := ids[start:min(start+idChunk, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		//nolint:gosec // G202: only the placeholders are built
		res, err := tx.ExecContext(ctx, `
			UPDATE symbol_references
			   SET resolution = 'pending', resolved_symbol_id = NULL,
			       resolution_source = '', prior_resolution = '', external = 0
			 WHERE file_id IN (`+placeholders(len(chunk))+`) AND resolution <> 'pending' AND resolution_source <> 'compiler'`, args...)
		if err != nil {
			return 0, 0, fmt.Errorf("registry: reset file resolutions: references: %w", err)
		}
		m, _ := res.RowsAffected()
		refs += int(m)
	}
	return refs, edges, nil
}

// resetResolutions deletes the resolver edges of the heuristically decided
// references of the given files (nil: every file of the run), and returns how
// many went. The references themselves are left to the caller.
func resetResolutions(ctx context.Context, tx *sql.Tx, runID int64, fileIDs []int64) (int, error) {
	n := -1
	if fileIDs != nil {
		n = len(fileIDs)
	}
	var args []any
	for range 2 {
		args = append(args, runID)
		for _, id := range fileIDs {
			args = append(args, id)
		}
	}
	res, err := tx.ExecContext(ctx, resetResolutionsSQL(n), args...)
	if err != nil {
		return 0, fmt.Errorf("registry: reset resolutions: edges: %w", err)
	}
	deleted, _ := res.RowsAffected()
	return int(deleted), nil
}

// resetResolutionsSQL is the statement resetResolutions runs for n files
// (n < 0: every file of the run). Its parameters are the run and the file
// ids, twice over.
//
// An edge is found from its file: by the file's id, or by its path for an
// edge written while the run held no file of that path (store.EdgeAtFile),
// each through its own index, with the join order fixed. Matching the view's
// evidence_file, which is computed per row, read every edge of the run for
// each chunk of files: 54 to 250 ms a chunk on a run of 121,000 edges, where
// this reads the chunk's own edges in about 1 ms.
//
// A reference may write a second edge, to a symbol other than the one it
// resolved to: a Swift construction's initialiser, the @implementation of an
// Objective-C method. That one is found by its position, which is the
// reference's own, unless a compiler decided a reference at the same place:
// its reference is not resolved again, so nothing would write the edge back.
//
// The compiler's edges are left by source_id, which the schema ties to
// confidence 'exact' (store.SourceCompilerID).
func resetResolutionsSQL(n int) string {
	return `
		DELETE FROM edges WHERE id IN (` + resolverEdgeIDsSQL(n) + `)`
}

// resolverEdgeIDsSQL selects the ids of the edges resetResolutionsSQL deletes.
func resolverEdgeIDsSQL(n int) string {
	files := `f.index_run_id = ?`
	if n >= 0 {
		files += ` AND f.id IN (` + placeholders(n) + `)`
	}
	const decided = `
		     AND e.source_id <> ` + compilerSourceID + `
		     AND e.kind_id IN (SELECT id FROM edge_kinds WHERE name IN (` + resolverEdgeKinds + `,` + resolverWriteKind + `))
		     AND NOT (e.kind_id = (SELECT id FROM edge_kinds WHERE name = ` + resolverWriteKind + `) AND ` + tableAccessEdge + `)
		     AND (EXISTS (
		         SELECT 1 FROM symbol_references sr
		          WHERE sr.file_id = f.id AND sr.start_line = e.evidence_line
		            AND sr.resolved_symbol_id = e.dst_id
		            AND sr.resolution = 'resolved' AND sr.resolution_source <> 'compiler')
		       OR (e.source_id = (SELECT id FROM edge_sources WHERE name = 'source_code')
		         AND EXISTS (
		           SELECT 1 FROM symbol_references sr
		            WHERE sr.file_id = f.id AND sr.start_line = e.evidence_line AND sr.start_col = e.evidence_col
		              AND sr.resolution_source <> 'compiler')
		         AND NOT EXISTS (
		           SELECT 1 FROM symbol_references sr
		            WHERE sr.file_id = f.id AND sr.start_line = e.evidence_line AND sr.start_col = e.evidence_col
		              AND sr.resolution_source = 'compiler')))`
	return `
		  SELECT e.id FROM files f
		   CROSS JOIN edges e INDEXED BY idx_edges_evidence ON e.evidence_file_id = f.id
		   WHERE ` + files + ` AND e.index_run_id = f.index_run_id` + decided + `
		  UNION ALL
		  SELECT e.id FROM files f
		   CROSS JOIN edges e INDEXED BY idx_edges_evidence_path
		      ON e.evidence_path = f.path AND e.index_run_id = f.index_run_id
		   WHERE ` + files + decided
}

func (r *Registry) fileIDs(ctx context.Context, q string, args ...any) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: file ids: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *Registry) strings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: strings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// chunkedFileIDs runs a file-id query once per chunk of values, the values
// bound after the fixed leading arguments.
func (r *Registry) chunkedFileIDs(ctx context.Context, values []string, query func(n int) string, lead ...any) ([]int64, error) {
	seen := map[int64]struct{}{}
	for start := 0; start < len(values); start += idChunk {
		chunk := values[start:min(start+idChunk, len(values))]
		args := append(append([]any(nil), lead...), toAny(chunk)...)
		ids, err := r.fileIDs(ctx, query(len(chunk)), args...)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			seen[id] = struct{}{}
		}
	}
	out := make([]int64, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
