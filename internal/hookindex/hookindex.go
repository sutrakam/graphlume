// Package hookindex answers the questions the Claude Code hook asks of an
// index: what a file holds, where a name is defined and called, and which
// definition a line falls in.
//
// Every answer is about the file as it is on disk NOW. The index is a
// snapshot, so a file whose bytes differ from the ones indexed is answered as
// not known: a wrong line number in a hook's answer sends an agent to the
// wrong code, and no answer only costs it the read it was about to make.
package hookindex

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/hashcache"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// MaxFileBytes is the largest file the hook reads.
const MaxFileBytes = 4 << 20

// Symbol is one definition.
type Symbol struct {
	Name, Kind, Signature, Path string
	Start, End                  int
	Confidence                  string
	Callers                     []Caller
	TotalCallers                int
}

// Caller is one site that calls a definition.
type Caller struct {
	Name, Path, Confidence string
	Line                   int
}

// File is an indexed file, unchanged since it was indexed.
type File struct {
	Path    string
	Bytes   int
	Lines   int
	Symbols []Symbol
}

// Index reads one committed run.
type Index struct {
	db     *store.DB
	reg    *registry.Registry
	run    int64
	root   string
	Hashes *hashcache.Cache
	rev    string
}

// New reads db's committed run. root is the repository's real path. It is nil
// when nothing has been indexed.
func New(ctx context.Context, db *store.DB, root string) (*Index, error) {
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			return nil, nil
		}
		return nil, err
	}
	if run == nil {
		return nil, nil
	}
	return &Index{db: db, reg: reg, run: run.ID, root: root, rev: run.GitRevision}, nil
}

// code reports a definition of code, not a heading, a table or a config key.
func code(k model.EntityKind) bool {
	switch string(k) {
	case "function", "method", "class", "interface", "type_alias":
		return true
	}
	return false
}

// Rel is p as the index names it, and false for a path outside the repository.
func (x *Index) Rel(p string) (string, bool) { return Rel(x.root, p) }

// Rel is p relative to root with forward slashes, following links on both
// sides, and false when it is outside.
func Rel(root, p string) (string, bool) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	for _, pair := range [][2]string{{root, p}, {real(root), real(p)}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// current is the indexed file at rel with its bytes, or nil when it is not
// indexed, holds credentials, or has changed since.
func (x *Index) current(ctx context.Context, rel string) (*model.File, []byte, error) {
	f, err := x.reg.FileByPath(ctx, x.run, rel)
	if errors.Is(err, registry.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	src, resolved, err := security.ReadFileContained(x.root, rel, security.WithMaxBytes(MaxFileBytes))
	if err != nil {
		return nil, nil, nil //nolint:nilerr // unreadable is answered as not known
	}
	if r, ok := Rel(x.root, resolved); !ok || security.IsSecretBearingPath(rel) || security.IsSecretBearingPath(r) {
		return nil, nil, nil
	}
	if f.SizeBytes != int64(len(src)) || f.ContentHash == "" || x.hashOf(rel, src) != f.ContentHash {
		return nil, nil, nil
	}
	return f, src, nil
}

func (x *Index) hashOf(rel string, src []byte) string {
	if x.Hashes == nil {
		return fs.HashBytes(src)
	}
	h, err := x.Hashes.Hash(filepath.Join(x.root, filepath.FromSlash(rel)),
		func() ([]byte, error) { return src, nil }, fs.HashBytes)
	if err != nil {
		return fs.HashBytes(src)
	}
	return h
}

// File is the file at p with its code definitions, or nil when it is not
// known: see the package comment.
func (x *Index) File(ctx context.Context, p string) (*File, error) {
	rel, ok := x.Rel(p)
	if !ok {
		return nil, nil
	}
	f, src, err := x.current(ctx, rel)
	if err != nil || f == nil {
		return nil, err
	}
	return x.fileFromContent(ctx, rel, f, src)
}

// FileWithContent answers the same outline as File using bytes already read
// and security-checked by the caller, avoiding a second read on disk.
func (x *Index) FileWithContent(ctx context.Context, p string, src []byte) (*File, error) {
	rel, ok := x.Rel(p)
	if !ok || security.IsSecretBearingPath(rel) || len(src) > MaxFileBytes {
		return nil, nil
	}
	f, err := x.reg.FileByPath(ctx, x.run, rel)
	if errors.Is(err, registry.ErrNotFound) {
		return nil, nil
	}
	if err != nil || f == nil {
		return nil, err
	}
	if f.SizeBytes != int64(len(src)) || f.ContentHash == "" || x.hashOf(rel, src) != f.ContentHash {
		return nil, nil
	}
	return x.fileFromContent(ctx, rel, f, src)
}

func (x *Index) fileFromContent(ctx context.Context, rel string, f *model.File, src []byte) (*File, error) {
	defs, err := x.reg.FileDefinitions(ctx, x.run, f.ID)
	if err != nil {
		return nil, err
	}
	out := &File{Path: rel, Bytes: len(src), Lines: CountLines(src)}
	for _, d := range defs {
		if code(d.Kind) && d.Range.Start.Line > 0 {
			sig, _ := security.MaskValues(rel, d.Signature)
			sig, _ = security.Redact(sig)
			out.Symbols = append(out.Symbols, Symbol{Name: d.Name, Kind: string(d.Kind), Signature: sig,
				Path: rel, Start: d.Range.Start.Line, End: d.Range.End.Line, Confidence: string(d.Confidence)})
		}
	}
	return out, nil
}

// Outline is the file at p as it was indexed, changed since or not: for
// saying what an earlier Read of it could have been answered with, never for
// answering one. Bytes is the size when indexed.
func (x *Index) Outline(ctx context.Context, p string) (*File, error) {
	rel, ok := x.Rel(p)
	if !ok || security.IsSecretBearingPath(rel) {
		return nil, nil
	}
	f, err := x.reg.FileByPath(ctx, x.run, rel)
	if errors.Is(err, registry.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defs, err := x.reg.FileDefinitions(ctx, x.run, f.ID)
	if err != nil {
		return nil, err
	}
	out := &File{Path: rel, Bytes: int(f.SizeBytes)}
	for _, d := range defs {
		if code(d.Kind) && d.Range.Start.Line > 0 {
			out.Symbols = append(out.Symbols, Symbol{Name: d.Name, Kind: string(d.Kind), Signature: d.Signature,
				Path: rel, Start: d.Range.Start.Line, End: d.Range.End.Line})
			out.Lines = max(out.Lines, d.Range.End.Line)
		}
	}
	return out, nil
}

// Known reports whether name is a code definition of the index.
func (x *Index) Known(ctx context.Context, name string) (bool, error) {
	hits, _, err := x.reg.SymbolCandidates(ctx, x.run, name, 20)
	for _, h := range hits {
		if code(model.EntityKind(h.Kind)) {
			return true, err
		}
	}
	return false, err
}

// CountLines is how many lines src has, counting a last one with no newline.
func CountLines(src []byte) int {
	n := strings.Count(string(src), "\n")
	if len(src) > 0 && src[len(src)-1] != '\n' {
		n++
	}
	return n
}

// Lookup is the code definitions named exactly name, at most limit, with up
// to callers callers each, and how many there are in all. It is empty when a
// file it would name, defining or calling, has changed since it was indexed:
// every line it gives is right, or it gives none.
func (x *Index) Lookup(ctx context.Context, name string, limit, callers int) ([]Symbol, int, error) {
	hits, total, err := x.reg.SymbolCandidates(ctx, x.run, name, limit)
	if err != nil {
		return nil, 0, err
	}
	var out []Symbol
	checked := map[string]bool{}
	for _, h := range hits {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if !code(model.EntityKind(h.Kind)) {
			total--
			continue
		}
		if _, seen := checked[h.FilePath]; !seen {
			f, _, err := x.current(ctx, h.FilePath)
			if err != nil {
				return nil, 0, err
			}
			checked[h.FilePath] = f != nil
		}
		if !checked[h.FilePath] {
			return nil, 0, nil
		}
		s := Symbol{Name: h.Name, Kind: h.Kind, Path: h.FilePath, Start: h.StartLine, End: h.EndLine, Confidence: h.Confidence}
		edges, n, err := x.reg.EdgePage(ctx, x.run, h.ID, true, callers, 0, registry.EdgeFilter{Kinds: []string{"CALLS"}})
		if err != nil {
			return nil, 0, err
		}
		s.TotalCallers = n
		for _, e := range edges {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			if _, seen := checked[e.EvidenceFile]; !seen {
				f, _, err := x.current(ctx, e.EvidenceFile)
				if err != nil {
					return nil, 0, err
				}
				checked[e.EvidenceFile] = f != nil
			}
			if !checked[e.EvidenceFile] {
				return nil, 0, nil // its line is not where it was
			}
			s.Callers = append(s.Callers, Caller{Name: e.SrcQualified, Path: e.EvidenceFile, Line: e.EvidenceLine, Confidence: e.Confidence})
		}
		out = append(out, s)
	}
	return out, total, nil
}

// Resolve is the indexed path that p, as a tool printed it, names. A tool may
// print a path relative to a package directory, or only its base name; hint
// is the package or directory it was talking about. It is "" when no indexed
// file matches, or several do and the hint does not settle it: a guess here
// would show an agent the wrong function.
func (x *Index) Resolve(ctx context.Context, p, hint string) (string, error) {
	if filepath.IsAbs(p) {
		rel, ok := x.Rel(p)
		if !ok {
			return "", nil
		}
		p = rel
	}
	p = strings.TrimPrefix(path.Clean(filepath.ToSlash(p)), "./")
	if p == "" || p == "." || strings.HasPrefix(p, "../") {
		return "", nil
	}
	if _, err := x.reg.FileByPath(ctx, x.run, p); err == nil {
		return p, nil
	}
	// substr, not LIKE: a path holds '_' and '%' as ordinary characters.
	rows, err := x.db.QueryContext(ctx, `SELECT path FROM files
		WHERE index_run_id = ? AND substr(path, -length(?)) = ? ORDER BY path LIMIT 64`, x.run, "/"+p, "/"+p)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var all, hinted []string
	hint = strings.Trim(filepath.ToSlash(hint), "/")
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return "", err
		}
		all = append(all, f)
		dir := strings.TrimSuffix(strings.TrimSuffix(f, p), "/")
		if hint != "" && (hint == dir || strings.HasSuffix(hint, "/"+dir)) {
			hinted = append(hinted, f)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch {
	case len(hinted) == 1:
		return hinted[0], nil
	case len(all) == 1:
		return all[0], nil
	}
	return "", nil
}

// Enclosing is the innermost code definition holding line of the indexed file
// at rel, with the file's bytes, or nil when there is none or the file has
// changed since it was indexed.
func (x *Index) Enclosing(ctx context.Context, rel string, line int) (*Symbol, []byte, error) {
	f, src, err := x.current(ctx, rel)
	if err != nil || f == nil {
		return nil, nil, err
	}
	defs, err := x.reg.FileDefinitions(ctx, x.run, f.ID)
	if err != nil {
		return nil, nil, err
	}
	var best *Symbol
	for _, d := range defs {
		a, b := d.Range.Start.Line, d.Range.End.Line
		if !code(d.Kind) || line < a || line > b || (best != nil && b-a > best.End-best.Start) {
			continue
		}
		best = &Symbol{Name: d.Name, Kind: string(d.Kind), Signature: d.Signature, Path: rel, Start: a, End: b, Confidence: string(d.Confidence)}
	}
	return best, src, nil
}

// ParseStatus is how the parser did with the file at p when it was indexed
// (ok, partial, failed or skipped), "" when the file is not in the index.
func (x *Index) ParseStatus(ctx context.Context, p string) (string, error) {
	rel, ok := x.Rel(p)
	if !ok || security.IsSecretBearingPath(rel) {
		return "", nil
	}
	f, err := x.reg.FileByPath(ctx, x.run, rel)
	if errors.Is(err, registry.ErrNotFound) {
		return "", nil
	}
	if err != nil || f == nil {
		return "", err
	}
	return f.ParseStatus, nil
}

// Revision is the Git commit the committed run was built at, "" when unknown.
func (x *Index) Revision() string { return x.rev }

// Stored is the file at p as it was indexed, whatever it holds on disk now:
// its path as the index names it and its definitions, each with the
// signature, parameter count and signature hash the index recorded. It is
// nil when the file is not indexed, holds credentials, or was not parsed
// cleanly, since a definition a partial parse missed would read as removed.
func (x *Index) Stored(ctx context.Context, p string) (rel string, defs []model.Symbol, err error) {
	rel, ok := x.Rel(p)
	if !ok || security.IsSecretBearingPath(rel) {
		return "", nil, nil
	}
	f, err := x.reg.FileByPath(ctx, x.run, rel)
	if errors.Is(err, registry.ErrNotFound) {
		return "", nil, nil
	}
	if err != nil || f == nil || f.ParseStatus != "ok" {
		return "", nil, err
	}
	defs, err = x.reg.FileDefinitions(ctx, x.run, f.ID)
	if err != nil {
		return "", nil, err
	}
	return rel, defs, nil
}

// Invariants returns the approved invariants about the file at rel or about
// one of names in it, the strictest first. Those about its folder or the whole
// repository are left out: they hold for every edit, so naming them at each
// one would say nothing about it.
func (x *Index) Invariants(ctx context.Context, rel string, names []string) ([]registry.Invariant, error) {
	var out []registry.Invariant
	seen := map[string]bool{}
	for _, name := range append([]string{""}, names...) {
		key := ""
		if name != "" {
			key = rel + "::" + name
		}
		invs, err := x.reg.ApprovedInvariantsForTargets(ctx, rel, key, nil, 0, 0)
		if err != nil {
			return nil, err
		}
		for _, inv := range invs {
			if !seen[inv.ID] && inv.TargetKind != "repo" {
				seen[inv.ID] = true
				out = append(out, inv)
			}
		}
	}
	return out, nil
}

// CallersOf is up to limit calls into the definition id at or above floor,
// from files unchanged since they were indexed: a call in a file that has
// changed may have been updated, and its line is no longer where it was.
// total is how many calls the index holds at or above floor.
func (x *Index) CallersOf(ctx context.Context, id int64, floor model.Confidence, limit int) (callers []Caller, total int, err error) {
	edges, total, err := x.reg.EdgePage(ctx, x.run, id, true, limit, 0,
		registry.EdgeFilter{Kinds: []string{"CALLS"}, MinConfidence: floor})
	if err != nil {
		return nil, 0, err
	}
	current := map[string]bool{}
	for _, e := range edges {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		ok, seen := current[e.EvidenceFile]
		if !seen {
			f, _, err := x.current(ctx, e.EvidenceFile)
			if err != nil {
				return nil, 0, err
			}
			ok = f != nil
			current[e.EvidenceFile] = ok
		}
		if ok {
			callers = append(callers, Caller{Name: e.SrcQualified, Path: e.EvidenceFile, Line: e.EvidenceLine, Confidence: e.Confidence})
		}
	}
	return callers, total, nil
}
