package pipeline

import (
	"context"
	"crypto/sha256"
	"sync/atomic"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ParseCache keeps parse results by content, so a file whose bytes were
// parsed before is not parsed again: after a branch switch back, in a second
// worktree, in a full rebuild. internal/parsecache.Cache is the one in use;
// the cache is keyed by its parser identity, and the key given here by the
// file's content.
type ParseCache interface {
	// Get returns the result cached under key.
	Get(key [32]byte) (*parse.Result, bool)
	// Stage encodes r for key now and writes it at the next Flush.
	Stage(key [32]byte, r *parse.Result) error
	// Flush writes what was staged.
	Flush() error
}

// parseCacheKeyDomain separates the parse stage's key from any other hash
// of the same parts.
const parseCacheKeyDomain = "graphlume parse stage v1\x00"

// parseCacheKey is the key a file's result is cached under: the SHA-256 of
// its content (not a git blob id, so an untracked or edited file is keyed the
// same way as a committed one), with the file's path and language. A result
// names its file (a definition's qualified name is built from the path, an
// import is resolved against it), so identical bytes at another path are a
// different entry; a branch switch back, the case the cache is for, restores
// the same bytes at the same path.
func parseCacheKey(language, path string, src []byte) [32]byte {
	return parseCacheKeyOf(language, path, sha256.Sum256(src))
}

// parseCacheKeyOf is parseCacheKey for content whose SHA-256 is known. The
// bytes hashed are exactly parseCacheKey's, so a key does not change.
func parseCacheKeyOf(language, path string, content [32]byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(parseCacheKeyDomain))
	h.Write([]byte(language))
	h.Write([]byte{0})
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(content[:])
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key
}

// contentSumKey carries the SHA-256 the read took (adoptReadHash) to the
// parse cache, so the cache's key does not hash the same bytes again.
type contentSumKey struct{}

// knownSum is a sum and the slice it was taken of, named by its first byte
// and length: a sum is reused for exactly those bytes.
type knownSum struct {
	sum   [32]byte
	first *byte
	n     int
}

// withContentSum returns ctx carrying sum as the SHA-256 of src. An empty
// src carries nothing: there is no first byte to name it by.
func withContentSum(ctx context.Context, src []byte, sum [32]byte) context.Context {
	if len(src) == 0 {
		return ctx
	}
	return context.WithValue(ctx, contentSumKey{}, knownSum{sum: sum, first: &src[0], n: len(src)})
}

// contentSumFor is the SHA-256 of src: the one ctx carries when it was taken
// of this very slice, otherwise computed. A UTF-16 file's transcoded text is
// a new slice, so it is hashed on its own, as the key has always hashed the
// text the parser is given.
func contentSumFor(ctx context.Context, src []byte) [32]byte {
	if k, ok := ctx.Value(contentSumKey{}).(knownSum); ok && len(src) > 0 && len(src) == k.n && &src[0] == k.first {
		return k.sum
	}
	return sha256.Sum256(src)
}

// cacheableResult reports whether r is what the same bytes always yield.
// A result a time or size budget shaped (stopped early, out of budget, too
// large for this run's limit, read by the fallback runtime after the first
// ran out) depends on the run, not the file, and is never cached; nor is a
// failure, so a recovered panic is tried again next time.
func cacheableResult(r *parse.Result) bool {
	if r == nil || r.RecoveredByBackend > 0 {
		return false
	}
	switch r.Reason {
	case model.ParseReasonNone, model.ParseReasonSyntaxErrors, model.ParseReasonTextOnly, model.ParseReasonEmpty:
	default:
		return false
	}
	return r.Status != parse.StatusFailed
}

// cachedParsers is a parse.Registry whose parsers ask the cache first and
// parse only on a miss. A cache that cannot be written loses the entry, not
// the file: the result is still returned.
type cachedParsers struct {
	inner parse.Registry
	cache ParseCache
	hits  atomic.Int64
}

// withParseCache wraps parsers with cache; a nil cache returns parsers and a
// nil wrapper.
func withParseCache(parsers parse.Registry, cache ParseCache) (parse.Registry, *cachedParsers) {
	if cache == nil {
		return parsers, nil
	}
	c := &cachedParsers{inner: parsers, cache: cache}
	return c, c
}

func (c *cachedParsers) ForFile(path string) parse.Parser { return c.wrap(c.inner.ForFile(path)) }

func (c *cachedParsers) ForLanguage(language string) parse.Parser {
	return c.wrap(c.inner.ForLanguage(language))
}

func (c *cachedParsers) Languages() []string { return c.inner.Languages() }

// DrainPools passes the pipeline's drain on to the parsers it wraps.
func (c *cachedParsers) DrainPools() {
	if d, ok := c.inner.(parse.Drainable); ok {
		d.DrainPools()
	}
}

func (c *cachedParsers) wrap(p parse.Parser) parse.Parser {
	if p == nil {
		return nil
	}
	return cachedParser{Parser: p, owner: c}
}

// fromCache is how many files the cache answered; zero on a nil wrapper.
func (c *cachedParsers) fromCache() int64 {
	if c == nil {
		return 0
	}
	return c.hits.Load()
}

// flush writes what was staged. A write that fails costs only the entries.
func (c *cachedParsers) flush() {
	if c == nil {
		return
	}
	_ = c.cache.Flush()
}

type cachedParser struct {
	parse.Parser
	owner *cachedParsers
}

func (p cachedParser) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	key := parseCacheKeyOf(p.Language(), path, contentSumFor(ctx, src))
	if r, ok := p.owner.cache.Get(key); ok {
		p.owner.hits.Add(1)
		return r, nil
	}
	res, err := p.Parser.Parse(ctx, path, src)
	if err != nil || ctx.Err() != nil || !cacheableResult(res) {
		return res, err
	}
	_ = p.owner.cache.Stage(key, res)
	return res, nil
}

// cacheSample is how many of a switch's files sampleCached reads.
const cacheSample = 32

// sampleCached reports whether cache holds the parse results of a sample of
// the added and modified files among changes: up to cacheSample of them,
// spread evenly, each read inside the root up to the size limit. One miss is
// a no. A sample, not every file: the answer only decides whether a switch is
// applied in place or rebuilt, both correct, and reading every file here and
// again in the pass doubled the reads of the pass. A change with nothing to
// parse is a yes; no cache is a no.
func sampleCached(walker *fs.Walker, parsers parse.Registry, cache ParseCache, changes []FileChange) bool {
	if cache == nil {
		return false
	}
	if parsers == nil {
		parsers = parse.NewRegistry(parse.WithMaxSourceBytes(int(walker.MaxFileSize())))
	}
	var todo []string
	for _, ch := range changes {
		if (ch.Kind == ChangeAdded || ch.Kind == ChangeModified) && ch.SkipReason == "" && parsers.ForFile(ch.Path) != nil {
			todo = append(todo, ch.Path)
		}
	}
	step := max(1, (len(todo)+cacheSample-1)/cacheSample)
	for i := 0; i < len(todo); i += step {
		p := parsers.ForFile(todo[i])
		src, _, err := security.ReadFileContained(walker.Root(), todo[i], security.WithMaxBytes(walker.MaxFileSize()))
		if err != nil {
			return false
		}
		if _, ok := cache.Get(parseCacheKey(p.Language(), todo[i], src)); !ok {
			return false
		}
	}
	return true
}
