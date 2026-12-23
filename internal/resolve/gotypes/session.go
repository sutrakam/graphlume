package gotypes

import (
	"go/token"
	"go/types"
	"sync"
)

// Session keeps what one Check learned about dependencies and the standard
// library for the next Check of the same process. `watch` and `serve` check
// again after every Go edit; without a session each check reads and decodes
// every dependency's export data again, which on a large module is most of a
// scoped check's time.
//
// What a session keeps is exactly what the export-data cache keeps, under the
// same keys (see exportcache.go): a dependency package whose key covers its
// files, the toolchain, the platform and the keys of everything it imports.
// A hit is therefore the package the cache would have decoded, already
// decoded. Repository packages are never kept: their facts are what a check
// is for, and they are checked from source every time.
//
// Every check of a session shares one token.FileSet, because a kept package's
// positions belong to the file set it was decoded or checked into. A file set
// only grows, so past maxBase the session starts over with an empty one.
//
// A Session is safe for concurrent use; the zero value is not ready, use
// NewSession. A nil *Session is no session.
type Session struct {
	mu      sync.Mutex
	fset    *token.FileSet
	gen     int
	pkgs    map[string]*types.Package // by export-cache key
	maxBase int
}

// defaultSessionMaxBase bounds a session's file set. Each check adds the
// repository files it parses (their bytes, as position space, and a line
// table); 1 GiB of position space is many full checks of a large module
// before the session starts over.
const defaultSessionMaxBase = 1 << 30

// NewSession returns an empty session.
func NewSession() *Session {
	return &Session{fset: token.NewFileSet(), pkgs: map[string]*types.Package{}, maxBase: defaultSessionMaxBase}
}

// begin returns the file set and generation a check uses, starting the
// session over first when its file set has passed its bound.
func (s *Session) begin() (*token.FileSet, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fset.Base() > s.maxBase {
		s.fset = token.NewFileSet()
		s.pkgs = map[string]*types.Package{}
		s.gen++
	}
	return s.fset, s.gen
}

// get returns the kept package for key, or nil; nil too for a check that
// began before the session started over. A package is handed out only
// when every package it imports is the very package this check holds under
// that path, as the cache's read requires of a decoded entry.
func (s *Session) get(gen int, key, p string, deps map[string]*types.Package) *types.Package {
	s.mu.Lock()
	var pkg *types.Package
	if gen == s.gen {
		pkg = s.pkgs[key]
	}
	s.mu.Unlock()
	if pkg == nil || pkg.Path() != p {
		return nil
	}
	imports, ok := closure(deps)
	if !ok {
		return nil
	}
	for _, q := range pkg.Imports() {
		if q == types.Unsafe {
			continue
		}
		if have, ok := imports[q.Path()]; !ok || have != q {
			return nil
		}
	}
	return pkg
}

// put keeps pkg under key, unless the session started over since the check
// that made it began: its positions are in the file set that was let go.
func (s *Session) put(gen int, key string, pkg *types.Package) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen == s.gen {
		s.pkgs[key] = pkg
	}
}
