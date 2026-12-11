package pipeline

import (
	"context"
	"crypto/sha256"
	"sync"
	"sync/atomic"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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
	content := sha256.Sum256(src)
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
	key := parseCacheKey(p.Language(), path, src)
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

// parseCacheHas is a ParseCache that can tell whether it holds a key without
// decoding the result. internal/parsecache.Cache is one; another cache is
// asked with Get.
type parseCacheHas interface {
	Has(key [32]byte) bool
}

// cachedChanges counts the added and modified files among changes whose
// content cache already holds, so the bulk check counts only the files an
// update would parse. It reads each such file (bounded by the walker's size
// limit, inside the root; a few workers at once, since a read is mostly
// waiting on the file system) and stops once limit files are misses, since
// the change is then a bulk change whatever the rest hold. A file it cannot
// read, or that no parser takes, is a miss. Zero with no cache.
func cachedChanges(ctx context.Context, walker *fs.Walker, parsers parse.Registry, cache ParseCache, changes []FileChange, limit int) int {
	if cache == nil {
		return 0
	}
	if parsers == nil {
		parsers = parse.NewRegistry(parse.WithMaxSourceBytes(int(walker.MaxFileSize())))
	}
	has := func(key [32]byte) bool {
		if c, ok := cache.(parseCacheHas); ok {
			return c.Has(key)
		}
		_, ok := cache.Get(key)
		return ok
	}
	var hits, misses atomic.Int64
	var todo []FileChange
	for _, ch := range changes {
		switch {
		case ch.Kind == ChangeSame:
		case ch.Kind != ChangeAdded && ch.Kind != ChangeModified, ch.SkipReason != "":
			misses.Add(1) // a deletion or an unread file: never a cached parse
		default:
			todo = append(todo, ch)
		}
	}
	probe := func(ch FileChange) {
		p := parsers.ForFile(ch.Path)
		if p == nil {
			misses.Add(1)
			return
		}
		src, _, err := security.ReadFileContained(walker.Root(), ch.Path, security.WithMaxBytes(walker.MaxFileSize()))
		if err != nil || !has(parseCacheKey(p.Language(), ch.Path, src)) {
			misses.Add(1)
			return
		}
		hits.Add(1)
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(cacheCheckWorkers, len(todo)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(todo) || misses.Load() >= int64(limit) || ctx.Err() != nil {
					return
				}
				probe(todo[i])
			}
		}()
	}
	wg.Wait()
	return int(hits.Load())
}

// cacheCheckWorkers is how many files cachedChanges reads at once.
const cacheCheckWorkers = 8
