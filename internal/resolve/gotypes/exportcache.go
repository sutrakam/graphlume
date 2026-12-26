package gotypes

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/tools/go/gcexportdata"
)

// The export-data cache.
//
// Type-checking a dependency or a standard-library package from source costs
// the same every run and produces the same declarations unless a file, the
// toolchain or the platform changed. The cache keeps those declarations in the
// compiler's own export format and reads them back instead of checking again.
//
// What makes it safe rather than merely fast:
//
//   - The key is a SHA-256 over everything that can change a package's export
//     data (see key). A dependency's key includes the keys of its direct
//     imports, so a change anywhere below a package changes the package's key.
//     A package with an import that has no key (a stub, a repository package, a
//     package that failed to check) has no key and is never cached.
//   - An entry carries its own length and checksum. A truncated, flipped or
//     foreign file fails the check and is deleted; the package is then checked
//     from source as if the entry had never existed. An entry is never trusted
//     on its name.
//   - Entries are written to a temporary file in the same directory and renamed
//     into place, so a reader sees a whole entry or none, and two processes
//     writing the same key write identical content.
//   - The cache is bounded (maxCacheBytes) and trimmed oldest-first.
//   - Any failure to read or write the cache is a miss. There is no way for the
//     cache to make a check fail or return a different answer, and no switch to
//     turn it off: when the directory cannot be used the run is the uncached run.
//
// Only dependencies and the standard library are cached. Repository packages
// are always checked from source, because their facts are what the run is for.

const (
	exportCacheFormat = "gtx2"
	// maxCacheBytes bounds the whole cache directory across every build of
	// GraphLume that wrote to it. Entries are declarations only (tens of
	// kilobytes each); a large workspace's closure is a few hundred of them.
	maxCacheBytes = 256 << 20
	// touchAfter is how stale an entry's mtime may be before a hit refreshes
	// it. Eviction is by mtime, so a hit must count as a use, but not at the
	// price of a syscall per package per run.
	touchAfter = time.Hour
	// tmpMaxAge is when a temporary file is a crashed writer's leftover.
	tmpMaxAge = time.Hour
)

type exportCache struct {
	l       *loader
	base    string // every build's entries live below it; "" means no cache
	dir     string // base/<executable fingerprint>
	keysMu  sync.Mutex
	keys    map[*types.Package]string // guarded by keysMu
	noWrite atomic.Bool               // a write failed: the directory is unusable for writing
	limit   int64
}

// newExportCache returns the cache for one run. override is Options.CacheDir.
func newExportCache(l *loader, override string) *exportCache {
	c := &exportCache{l: l, keys: map[*types.Package]string{}, limit: maxCacheBytes}
	base := override
	if base == "" {
		if base = ExportCacheDir(); base == "" {
			return c
		}
	}
	c.base = base
	c.dir = filepath.Join(base, exeFingerprint()[:16])
	return c
}

// ExportCacheDir is where the checked dependencies are kept between runs, one
// directory per GraphLume build; "" when this user has no cache directory.
func ExportCacheDir() string {
	uc, err := os.UserCacheDir()
	if err != nil || uc == "" {
		return ""
	}
	return filepath.Join(uc, "graphlume", "gotypes")
}

func (c *exportCache) on() bool { return c != nil && c.dir != "" }

// exeFingerprint identifies the running binary, so entries written by one
// build of GraphLume are not read by another: go/types, the export format and
// this package's own handling of dependencies can change between builds.
var exeFingerprint = sync.OnceValue(func() string {
	h := sha256.New()
	if exe, err := os.Executable(); err == nil {
		if fi, err := os.Stat(exe); err == nil {
			fmt.Fprintf(h, "%s\x00%d\x00%d\x00", exe, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	fmt.Fprint(h, exportCacheFormat, runtime.Version())
	return hex.EncodeToString(h.Sum(nil))
})

// directImports reads the import paths of files without parsing bodies.
func directImports(files []string, data map[string][]byte) []string {
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, f := range files {
		src, ok := data[f]
		if !ok {
			continue
		}
		af, err := parser.ParseFile(fset, f, src, parser.ImportsOnly)
		if err != nil {
			continue
		}
		for _, is := range af.Imports {
			if p, err := strconv.Unquote(is.Path.Value); err == nil && p != "C" && p != "unsafe" {
				seen[p] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// key returns the cache key for package p made of files, given its direct
// imports already loaded, or "" when one of them has no key, which makes p
// uncacheable.
//
// It covers: the format and the toolchain that built GraphLume; GOOS, GOARCH,
// cgo, every build tag (custom, release and tool tags, so GOAMD64 and
// GOEXPERIMENT are in) and the type sizes; the import path and whether it is
// standard library; each source file's name and content hash; and the key of
// each direct import. A module version is covered through the content of the
// files it supplies and, for anything above it, through the import keys: a
// different version is different bytes, and identical bytes give identical
// export data.
func (c *exportCache) key(p string, std bool, files []string, data map[string][]byte, deps map[string]*types.Package) string {
	l := c.l
	h := sha256.New()
	put := func(s string) { _, _ = io.WriteString(h, s); _, _ = h.Write([]byte{0}) }
	put(exportCacheFormat)
	put(runtime.Version())
	put(l.pure.GOOS)
	put(l.pure.GOARCH)
	put(l.pure.Compiler)
	put(strconv.FormatBool(l.pure.CgoEnabled))
	put(strings.Join(l.pure.BuildTags, ","))
	put(strings.Join(l.pure.ReleaseTags, ","))
	put(strings.Join(l.pure.ToolTags, ","))
	put(fmt.Sprintf("%T%v", l.sizes, l.sizes))
	put(p)
	put(strconv.FormatBool(std))
	for _, f := range files {
		sum := sha256.Sum256(data[f])
		put(filepath.Base(f))
		put(hex.EncodeToString(sum[:]))
	}
	paths := make([]string, 0, len(deps))
	for q := range deps {
		paths = append(paths, q)
	}
	sort.Strings(paths)
	for _, q := range paths {
		k, ok := c.keyOf(deps[q])
		if !ok {
			return ""
		}
		put(q)
		put(k)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *exportCache) path(key string) string {
	return filepath.Join(c.dir, key[:2], key+".gtx")
}

// header is the first line of an entry. Payload is verified against Size and
// Sum before any of it is handed to the export-data reader.
type header struct {
	Format string `json:"format"`
	Key    string `json:"key"`
	Path   string `json:"path"`
	Size   int    `json:"size"`
	Sum    string `json:"sum"`
}

// closure is every package reachable from deps, by path, or false when two
// distinct packages share a path (a vendored copy beside the module's).
func closure(deps map[string]*types.Package) (map[string]*types.Package, bool) {
	out := map[string]*types.Package{}
	var walk func(*types.Package) bool
	walk = func(p *types.Package) bool {
		if have, ok := out[p.Path()]; ok {
			return have == p
		}
		out[p.Path()] = p
		for _, q := range p.Imports() {
			if !walk(q) {
				return false
			}
		}
		return true
	}
	for _, d := range deps {
		if !walk(d) {
			return nil, false
		}
	}
	return out, true
}

// read returns the cached package for key, or nil. An entry that exists but
// cannot be trusted is removed and counted in Stats.CacheRejected.
func (c *exportCache) read(key, p string, deps map[string]*types.Package) (pkg *types.Package) {
	file := c.path(key)
	raw, err := os.ReadFile(file) //nolint:gosec // G304: the cache GraphLume owns
	if err != nil {
		return nil
	}
	reject := func() *types.Package {
		c.l.count(func(s *Stats) { s.CacheRejected++ })
		_ = os.Remove(file)
		return nil
	}
	nl := bytes.IndexByte(raw, '\n')
	if nl < 0 {
		return reject()
	}
	var hdr header
	if json.Unmarshal(raw[:nl], &hdr) != nil || hdr.Format != exportCacheFormat || hdr.Key != key || hdr.Path != p {
		return reject()
	}
	payload := raw[nl+1:]
	sum := sha256.Sum256(payload)
	if len(payload) != hdr.Size || hdr.Sum != hex.EncodeToString(sum[:]) {
		return reject()
	}
	imports, ok := closure(deps)
	if !ok {
		return nil // not the entry's fault: this tree has two packages on one path
	}
	if _, clash := imports[p]; clash {
		return nil
	}
	// The reader is handed bytes that passed the checksum, but it is still a
	// decoder of a binary format: a bug in it must cost a miss, not the run.
	defer func() {
		if r := recover(); r != nil {
			pkg = reject()
		}
	}()
	pkg, err = gcexportdata.Read(bytes.NewReader(payload), c.l.fset, imports, p)
	if err != nil || pkg == nil || !pkg.Complete() {
		return reject()
	}
	// Every package the entry refers to must be one this run already holds. A
	// reference the reader had to invent would be a second, unrelated copy of
	// a type and break identity with the checked packages.
	for _, q := range pkg.Imports() {
		if have, ok := imports[q.Path()]; !ok || have != q {
			return reject()
		}
	}
	c.touch(file)
	return pkg
}

// touch records a use, so oldest-first eviction keeps what is read.
func (c *exportCache) touch(file string) {
	fi, err := os.Stat(file)
	if err != nil || time.Since(fi.ModTime()) < touchAfter {
		return
	}
	now := time.Now()
	_ = os.Chtimes(file, now, now)
}

// write stores pkg under key, atomically. Errors are not reported: a cache
// that cannot be written is a miss next time, nothing worse. After the first
// failure the run stops trying.
func (c *exportCache) write(key string, pkg *types.Package) {
	if c.noWrite.Load() {
		return
	}
	var payload bytes.Buffer
	if err := gcexportdata.Write(&payload, c.l.fset, pkg); err != nil {
		return
	}
	sum := sha256.Sum256(payload.Bytes())
	line, err := json.Marshal(header{
		Format: exportCacheFormat, Key: key, Path: pkg.Path(),
		Size: payload.Len(), Sum: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return
	}
	dst := c.path(key)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		c.noWrite.Store(true)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".gtx-*")
	if err != nil {
		c.noWrite.Store(true)
		return
	}
	_, w1 := tmp.Write(line)
	_, w2 := tmp.Write([]byte{'\n'})
	_, w3 := tmp.Write(payload.Bytes())
	cerr := tmp.Close()
	if w1 != nil || w2 != nil || w3 != nil || cerr != nil || os.Rename(tmp.Name(), dst) != nil {
		_ = os.Remove(tmp.Name())
		c.noWrite.Store(true)
		return
	}
	c.l.count(func(s *Stats) { s.CacheWrites++ })
}

// keyOf is the cache key a package was read or written under.
func (c *exportCache) keyOf(pkg *types.Package) (string, bool) {
	c.keysMu.Lock()
	defer c.keysMu.Unlock()
	k, ok := c.keys[pkg]
	return k, ok
}

func (c *exportCache) setKey(pkg *types.Package, key string) {
	c.keysMu.Lock()
	c.keys[pkg] = key
	c.keysMu.Unlock()
}

// cleanImports reports whether every import pkg ended up with is a real, keyed
// package: none is a stub, and the checker imported nothing the imports-only
// scan did not see.
func cleanImports(l *loader, pkg *types.Package, deps map[string]*types.Package) bool {
	for _, q := range pkg.Imports() {
		if q == types.Unsafe {
			continue
		}
		if l.isStub(q) {
			return false
		}
		if d, ok := deps[q.Path()]; !ok || d != q {
			return false
		}
		if _, ok := l.cache.keyOf(q); !ok {
			return false
		}
	}
	return true
}

// trim keeps the cache within maxCacheBytes by removing the least recently
// used entries, and removes the leftovers of writers that died. It runs once
// at the end of a run that wrote, so a read-only run never walks the tree. It
// is safe beside other processes: a file another process removed or is reading
// is skipped, and a reader of a removed entry sees a miss.
func (c *exportCache) trim() {
	if !c.on() || c.l.stats.CacheWrites == 0 {
		return
	}
	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	var all []entry
	var total int64
	// The walk and the removals go through a root on the cache directory, so
	// a symbolic link swapped in mid-walk cannot lead a removal outside it.
	root, err := os.OpenRoot(c.base)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // an unreadable part of the cache is skipped, not fatal
		}
		fi, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // raced with a remover
		}
		name := d.Name()
		switch {
		case strings.HasPrefix(name, ".gtx-"):
			if time.Since(fi.ModTime()) > tmpMaxAge {
				_ = root.Remove(p)
			}
		case strings.HasSuffix(name, ".gtx"):
			all = append(all, entry{p, fi.Size(), fi.ModTime()})
			total += fi.Size()
		}
		return nil
	})
	if total <= c.limit {
		return
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].mod.Equal(all[j].mod) {
			return all[i].mod.Before(all[j].mod)
		}
		return all[i].path < all[j].path
	})
	// Trim to 80% so the next run is not at the limit again.
	for _, e := range all {
		if total <= c.limit*8/10 {
			break
		}
		if root.Remove(e.path) == nil {
			total -= e.size
			c.l.stats.CacheEvicted++
		}
	}
}
