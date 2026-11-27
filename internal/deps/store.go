package deps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	acqfs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Ecosystem names. They are the values dep_packages.ecosystem admits.
const (
	EcosystemGo   = "go"
	EcosystemNPM  = "npm"
	EcosystemPyPI = "pypi"
)

var (
	// ErrReadOnly is returned by a write through a store opened with
	// OpenReadOnly: the query path never writes.
	ErrReadOnly = errors.New("deps.db is open read-only; lookups never write")
	// ErrBusy is returned by Open while another writer holds the deps lock.
	ErrBusy = errors.New("another process is filling deps.db")
)

// Path is where a repository's deps.db lives.
func Path(repoRoot string) string {
	return filepath.Join(repoRoot, ".graphlume", "deps.db")
}

// Candidate is one package selected for indexing: imported by the
// repository, pinned directly, and present on disk.
type Candidate struct {
	Ecosystem  string
	ImportPath string
	// Module is the pinned unit the package belongs to; ImportPath is
	// Module or a path below it.
	Module string
	// Version is the version the repository pins, and what the stored rows
	// are invalidated against.
	Version string
	// Dir is the package's directory. It is only ever read.
	Dir string
	// Files, when set, are the only files of Dir the package is made of,
	// relative to it: a Python distribution that is one module.
	Files []string
}

// Missing is a package that is imported and pinned directly but whose
// source is not on disk. It is reported, never fetched.
type Missing struct {
	Ecosystem  string
	ImportPath string
	Module     string
	Version    string
	Reason     string
}

// Excluded is an import that is not indexed because it is not a direct pin.
type Excluded struct {
	Ecosystem  string
	ImportPath string
	Reason     string
}

// Selection is what a selection (SelectGo, SelectNPM, SelectPython, Select)
// found for one repository.
type Selection struct {
	Candidates []Candidate
	Missing    []Missing
	Excluded   []Excluded
}

// Package is one stored package.
type Package struct {
	Ecosystem  string
	ImportPath string
	Module     string
	Version    string
	// Bytes is what the package's rows count against the cap.
	Bytes int64
	// LastAccess is the deps_clock tick of its fill or latest Touch.
	LastAccess int64
	// FilesSkipped counts the package's source files left unread by the
	// secret and generated-file rules, by size, or because they failed to
	// parse. When it is not zero, a symbol absent from the package is not
	// proof that the package lacks it.
	FilesSkipped int
	Symbols      int
}

// Symbol is one exported declaration of a stored package.
type Symbol struct {
	Name string
	// Container is the type a method or member belongs to; empty for a
	// package-level declaration.
	Container string
	Kind      string
	// Signature is the declaration line, without a body or an initialiser.
	Signature string
	// Doc is the first line of the declaration's doc comment.
	Doc  string
	File string
	Line int
	// Confidence is high: the signature was read from the pinned source.
	// Only a compiler proving that a call site binds to it could make it
	// exact, and nothing here is a compiler.
	Confidence model.Confidence
}

// Store is an open deps.db.
type Store struct {
	db       *store.DB
	path     string
	readOnly bool
	// unlock releases the deps lock a writable store holds.
	unlock func()
}

// Open opens or creates deps.db at path for filling, migrating an older
// schema. It takes the deps lock first and holds it until Close, so one
// writer at a time touches the file, its own schema write included; while
// another holds it, Open fails with ErrBusy and changes nothing.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	l, err := acqfs.TryLock(LockPath(path))
	if errors.Is(err, acqfs.ErrLocked) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, err
	}
	db, err := store.InitDepsDB(ctx, path)
	if err != nil {
		_ = l.Unlock()
		return nil, err
	}
	return &Store{db: db, path: path, unlock: func() { _ = l.Unlock() }}, nil
}

// LockPath is the deps lock beside the deps.db at path.
func LockPath(path string) string {
	return strings.TrimSuffix(path, ".db") + ".lock"
}

// OpenReadOnly opens an existing deps.db for lookups. It never creates the
// file or its directory, never migrates, takes no lock, and every write
// through it fails with ErrReadOnly.
func OpenReadOnly(ctx context.Context, path string) (*Store, error) {
	db, err := store.OpenDepsDBReadOnly(ctx, path)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, path: path, readOnly: true}, nil
}

// Close closes the database and releases the deps lock.
func (s *Store) Close() error {
	err := s.db.Close()
	if s.unlock != nil {
		s.unlock()
		s.unlock = nil
	}
	return err
}

// FillOptions bounds a fill.
type FillOptions struct {
	// MaxBytes is the cap the stored packages may not exceed: deps.max_mb
	// in bytes (config.Config.DepsMaxBytes). Required.
	MaxBytes int64
	// Registry parses the dependency's files; nil uses parse.NewRegistry.
	Registry parse.Registry
}

// Skipped is a candidate that was not stored, and why.
type Skipped struct {
	Package Package
	Reason  string
}

// FillReport says what a fill did. Every list is in (ecosystem, import
// path) order.
type FillReport struct {
	// Indexed were read and stored.
	Indexed []Package
	// Current were already stored at the pinned version and not read again.
	Current []Package
	// Invalidated were stored at a version the repository no longer pins
	// and were removed.
	Invalidated []Package
	// Evicted were removed, least recently used first, to keep the cap.
	Evicted []Package
	// Skipped could not be stored.
	Skipped []Skipped
	// Missing are the selection's packages that are not on disk.
	Missing []Missing
}

// Fill stores the selection's candidates that are not already stored at
// their pinned version, and drops what a moved pin made stale. Each package
// is stored in its own transaction together with the evictions that make
// room for it, so the cap holds after every commit. The store's deps lock
// keeps any other writer out while it runs.
//
// On a cancelled ctx it stops between packages and returns what it did with
// the context's error.
func (s *Store) Fill(ctx context.Context, sel Selection, opts FillOptions) (FillReport, error) {
	var rep FillReport
	if s.readOnly {
		return rep, ErrReadOnly
	}
	if opts.MaxBytes <= 0 {
		return rep, fmt.Errorf("deps fill needs a positive cap, got %d bytes", opts.MaxBytes)
	}
	reg := opts.Registry
	if reg == nil {
		reg = parse.NewRegistry()
	}

	rep.Missing = append([]Missing(nil), sel.Missing...)
	sort.Slice(rep.Missing, func(i, j int) bool {
		return lessKey(rep.Missing[i].Ecosystem, rep.Missing[i].ImportPath, rep.Missing[j].Ecosystem, rep.Missing[j].ImportPath)
	})
	for _, m := range rep.Missing {
		gone, err := s.invalidate(ctx, m.Ecosystem, m.ImportPath, m.Version)
		if err != nil {
			return rep, err
		}
		rep.Invalidated = append(rep.Invalidated, gone...)
	}

	for _, c := range uniqueCandidates(sel.Candidates) {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		stored, ok, err := s.get(ctx, c.Ecosystem, c.ImportPath)
		if err != nil {
			return rep, err
		}
		if ok && stored.Version == c.Version {
			rep.Current = append(rep.Current, stored)
			continue
		}
		pkg := Package{Ecosystem: c.Ecosystem, ImportPath: c.ImportPath, Module: c.Module, Version: c.Version}
		syms, skipped, err := readPackage(ctx, reg, c)
		if err == nil {
			pkg.FilesSkipped, pkg.Symbols = skipped, len(syms)
			pkg.Bytes = cost(pkg, syms)
			if pkg.Bytes > opts.MaxBytes {
				err = fmt.Errorf("its signatures take %d bytes, more than the whole deps.max_mb cap (%d bytes)", pkg.Bytes, opts.MaxBytes)
			}
		}
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return rep, cerr
			}
			gone, ierr := s.invalidate(ctx, c.Ecosystem, c.ImportPath, c.Version)
			if ierr != nil {
				return rep, ierr
			}
			rep.Invalidated = append(rep.Invalidated, gone...)
			rep.Skipped = append(rep.Skipped, Skipped{Package: pkg, Reason: err.Error()})
			continue
		}
		done, gone, evicted, err := s.put(ctx, pkg, syms, opts.MaxBytes)
		if err != nil {
			return rep, err
		}
		rep.Invalidated = append(rep.Invalidated, gone...)
		rep.Evicted = append(rep.Evicted, evicted...)
		rep.Indexed = append(rep.Indexed, done)
	}
	return rep, nil
}

func lessKey(ea, pa, eb, pb string) bool {
	if ea != eb {
		return ea < eb
	}
	return pa < pb
}

// uniqueCandidates sorts the candidates by key and keeps the first of each.
func uniqueCandidates(in []Candidate) []Candidate {
	out := append([]Candidate(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		return lessKey(out[i].Ecosystem, out[i].ImportPath, out[j].Ecosystem, out[j].ImportPath)
	})
	n := 0
	for i, c := range out {
		if i > 0 && c.Ecosystem == out[n-1].Ecosystem && c.ImportPath == out[n-1].ImportPath {
			continue
		}
		out[n] = c
		n++
	}
	return out[:n]
}

// Row costs. A package's bytes are the text it stores plus a fixed
// allowance per row for the row's keys, integers and index entries, so the
// sum tracks what deps.db holds without depending on SQLite's page layout,
// which would make eviction differ from run to run.
const (
	packageRowBytes = 64
	symbolRowBytes  = 32
)

func cost(p Package, syms []Symbol) int64 {
	n := int64(packageRowBytes + len(p.Ecosystem) + len(p.ImportPath) + len(p.Module) + len(p.Version))
	for _, s := range syms {
		n += int64(symbolRowBytes + len(s.Name) + len(s.Container) + len(s.Kind) + len(s.Signature) + len(s.Doc) + len(s.File))
	}
	return n
}

const packageColumns = `ecosystem, import_path, module, version, bytes, last_access, files_skipped,
	(SELECT count(*) FROM dep_symbols WHERE package_id = dep_packages.id)`

type rowScanner interface{ Scan(dest ...any) error }

func scanPackage(r rowScanner, id *int64) (Package, error) {
	var p Package
	err := r.Scan(id, &p.Ecosystem, &p.ImportPath, &p.Module, &p.Version, &p.Bytes, &p.LastAccess, &p.FilesSkipped, &p.Symbols)
	return p, err
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getPackage(ctx context.Context, q queryRower, ecosystem, importPath string) (int64, Package, bool, error) {
	var id int64
	p, err := scanPackage(q.QueryRowContext(ctx,
		`SELECT id, `+packageColumns+` FROM dep_packages WHERE ecosystem = ? AND import_path = ?`,
		ecosystem, importPath), &id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, Package{}, false, nil
	}
	if err != nil {
		return 0, Package{}, false, err
	}
	return id, p, true, nil
}

func (s *Store) get(ctx context.Context, ecosystem, importPath string) (Package, bool, error) {
	_, p, ok, err := getPackage(ctx, s.db, ecosystem, importPath)
	return p, ok, err
}

// invalidate removes the stored package at (ecosystem, importPath) when its
// version is not version.
func (s *Store) invalidate(ctx context.Context, ecosystem, importPath, version string) ([]Package, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	id, p, ok, err := getPackage(ctx, tx, ecosystem, importPath)
	if err != nil || !ok || p.Version == version {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dep_packages WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return []Package{p}, tx.Commit()
}

// put stores one package in a single transaction: it removes the package's
// row at another version, evicts least recently used packages until the new
// one fits under maxBytes, and inserts it at the next tick of the clock.
func (s *Store) put(ctx context.Context, pkg Package, syms []Symbol, maxBytes int64) (stored Package, invalidated, evicted []Package, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Package{}, nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	id, old, ok, err := getPackage(ctx, tx, pkg.Ecosystem, pkg.ImportPath)
	if err != nil {
		return Package{}, nil, nil, err
	}
	if ok {
		if _, err := tx.ExecContext(ctx, `DELETE FROM dep_packages WHERE id = ?`, id); err != nil {
			return Package{}, nil, nil, err
		}
		invalidated = append(invalidated, old)
	}

	var total int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(bytes), 0) FROM dep_packages`).Scan(&total); err != nil {
		return Package{}, nil, nil, err
	}
	for total+pkg.Bytes > maxBytes {
		var victimID int64
		victim, err := scanPackage(tx.QueryRowContext(ctx,
			`SELECT id, `+packageColumns+` FROM dep_packages ORDER BY last_access, id LIMIT 1`), &victimID)
		if err != nil {
			// The loop runs only while stored bytes plus a package no
			// larger than the cap exceed the cap, so a row exists.
			return Package{}, nil, nil, fmt.Errorf("evict for %s: %w", pkg.ImportPath, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM dep_packages WHERE id = ?`, victimID); err != nil {
			return Package{}, nil, nil, err
		}
		total -= victim.Bytes
		evicted = append(evicted, victim)
	}

	tick, err := nextTick(ctx, tx)
	if err != nil {
		return Package{}, nil, nil, err
	}
	pkg.LastAccess = tick
	res, err := tx.ExecContext(ctx,
		`INSERT INTO dep_packages (ecosystem, import_path, module, version, bytes, last_access, files_skipped)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		pkg.Ecosystem, pkg.ImportPath, pkg.Module, pkg.Version, pkg.Bytes, pkg.LastAccess, pkg.FilesSkipped)
	if err != nil {
		return Package{}, nil, nil, err
	}
	pkgID, err := res.LastInsertId()
	if err != nil {
		return Package{}, nil, nil, err
	}
	ins, err := tx.PrepareContext(ctx,
		`INSERT INTO dep_symbols (package_id, name, container, kind, signature, doc, file, line)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return Package{}, nil, nil, err
	}
	defer ins.Close()
	for _, sym := range syms {
		if _, err := ins.ExecContext(ctx, pkgID, sym.Name, sym.Container, sym.Kind, sym.Signature, sym.Doc, sym.File, sym.Line); err != nil {
			return Package{}, nil, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Package{}, nil, nil, err
	}
	return pkg, invalidated, evicted, nil
}

func nextTick(ctx context.Context, tx *sql.Tx) (int64, error) {
	var tick int64
	err := tx.QueryRowContext(ctx, `UPDATE deps_clock SET tick = tick + 1 WHERE id = 1 RETURNING tick`).Scan(&tick)
	return tick, err
}

// Touch records an access to stored packages, making them the most recently
// used in the order given after sorting. It is the write half of a lookup and
// runs outside the query path; unknown packages are ignored.
func (s *Store) Touch(ctx context.Context, ecosystem string, importPaths ...string) error {
	if s.readOnly {
		return ErrReadOnly
	}
	paths := append([]string(nil), importPaths...)
	sort.Strings(paths)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, p := range paths {
		if i > 0 && p == paths[i-1] {
			continue
		}
		id, _, ok, err := getPackage(ctx, tx, ecosystem, p)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		tick, err := nextTick(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE dep_packages SET last_access = ? WHERE id = ?`, tick, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Prune removes, in one transaction, every stored package keep rejects
// (every package when keep is nil), then evicts the least recently used
// until what is left fits maxBytes: a cap lowered since the packages were
// stored is enforced here, not only on the next fill.
func (s *Store) Prune(ctx context.Context, keep func(Package) bool, maxBytes int64) (removed, evicted []Package, err error) {
	if s.readOnly {
		return nil, nil, ErrReadOnly
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT id, `+packageColumns+` FROM dep_packages ORDER BY last_access, id`)
	if err != nil {
		return nil, nil, err
	}
	type row struct {
		id int64
		p  Package
	}
	var all []row
	for rows.Next() {
		var r row
		if r.p, err = scanPackage(rows, &r.id); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		all = append(all, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var total int64
	var kept []row
	for _, r := range all {
		if keep != nil && keep(r.p) {
			kept = append(kept, r)
			total += r.p.Bytes
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM dep_packages WHERE id = ?`, r.id); err != nil {
			return nil, nil, err
		}
		removed = append(removed, r.p)
	}
	for _, r := range kept {
		if total <= maxBytes {
			break
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM dep_packages WHERE id = ?`, r.id); err != nil {
			return nil, nil, err
		}
		total -= r.p.Bytes
		evicted = append(evicted, r.p)
	}
	return removed, evicted, tx.Commit()
}

// Status summarises deps.db.
type Status struct {
	Packages int
	Bytes    int64
	// Clock is the access clock's latest tick.
	Clock int64
	// List is every stored package, in (ecosystem, import path) order.
	List []Package
}

// Status reads the store's size and contents. It only reads.
func (s *Store) Status(ctx context.Context) (Status, error) {
	var st Status
	if err := s.db.QueryRowContext(ctx, `SELECT tick FROM deps_clock WHERE id = 1`).Scan(&st.Clock); err != nil {
		return st, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, `+packageColumns+` FROM dep_packages ORDER BY ecosystem, import_path`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		p, err := scanPackage(rows, &id)
		if err != nil {
			return st, err
		}
		st.List = append(st.List, p)
		st.Packages++
		st.Bytes += p.Bytes
	}
	return st, rows.Err()
}

// LookupStatus says what a lookup found.
type LookupStatus string

const (
	// StatusFound: the package is stored at the version asked for (or no
	// version was asked for). Symbols may still be empty: see
	// Package.FilesSkipped before reading that as absence.
	StatusFound LookupStatus = "found"
	// StatusStale: the package is stored at another version than the one
	// asked for. No symbols are returned; the next fill replaces it.
	StatusStale LookupStatus = "stale"
	// StatusNotIndexed: nothing is stored for the package. That is not
	// absence: it may be unimported, not a direct pin, not on disk, evicted
	// or not filled yet.
	StatusNotIndexed LookupStatus = "not_indexed"
)

// DefaultLookupLimit bounds a lookup's symbols when the query sets none.
const DefaultLookupLimit = 200

// Query is one lookup.
type Query struct {
	Ecosystem  string
	ImportPath string
	// Version, when set, is the pinned version; a package stored at another
	// version is reported stale and not served.
	Version string
	// Symbol is a name, or Container.Name for a method; empty lists the
	// package's symbols.
	Symbol string
	// Limit bounds the symbols returned; 0 is DefaultLookupLimit.
	Limit int
}

// Result is a lookup's answer.
type Result struct {
	Status  LookupStatus
	Package Package
	Symbols []Symbol
	// Truncated is true when more symbols matched than Limit.
	Truncated bool
}

// Lookup answers a query. It only reads, on a read-only store as on a
// writable one, and records no access.
func (s *Store) Lookup(ctx context.Context, q Query) (Result, error) {
	id, p, ok, err := getPackage(ctx, s.db, q.Ecosystem, q.ImportPath)
	if err != nil || !ok {
		return Result{Status: StatusNotIndexed}, err
	}
	r := Result{Status: StatusFound, Package: p}
	if q.Version != "" && q.Version != p.Version {
		r.Status = StatusStale
		return r, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLookupLimit
	}
	where, args := "package_id = ?", []any{id}
	if q.Symbol != "" {
		name, container := q.Symbol, ""
		if i := strings.LastIndex(q.Symbol, "."); i > 0 && i < len(q.Symbol)-1 {
			container, name = q.Symbol[:i], q.Symbol[i+1:]
		}
		where += " AND name = ?"
		args = append(args, name)
		if container != "" {
			where += " AND container = ?"
			args = append(args, container)
		}
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx,
		`SELECT name, container, kind, signature, doc, file, line FROM dep_symbols WHERE `+where+
			` ORDER BY container, name, file, line, id LIMIT ?`, args...)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		sym := Symbol{Confidence: model.ConfidenceHigh}
		if err := rows.Scan(&sym.Name, &sym.Container, &sym.Kind, &sym.Signature, &sym.Doc, &sym.File, &sym.Line); err != nil {
			return r, err
		}
		r.Symbols = append(r.Symbols, sym)
	}
	if len(r.Symbols) > limit {
		r.Symbols, r.Truncated = r.Symbols[:limit], true
	}
	return r, rows.Err()
}
