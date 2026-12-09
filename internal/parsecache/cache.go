package parsecache

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

const (
	indexName = "index.json"
	lockName  = "lock"

	// indexVersion is index.json's own format.
	indexVersion = 1

	// maxIndexBytes bounds the read of index.json: about a million entries.
	maxIndexBytes = 256 << 20

	// lockWait is how long a writer waits for another writer's append.
	lockWait = 30 * time.Second
)

// entry is where one blob's section is: pack number, byte range, and the
// SHA-256 of the section's bytes.
type entry struct {
	Pack   int    `json:"pack"`
	Off    int64  `json:"off"`
	Len    int64  `json:"len"`
	SHA256 string `json:"sha256"`
}

// indexFile is index.json.
type indexFile struct {
	Version  int              `json:"version"`
	Identity string           `json:"identity"`
	Pack     int              `json:"pack"` // the pack new sections go to
	Entries  map[string]entry `json:"entries"`
}

// Cache is one parser identity's cache under a directory. Its methods are
// safe for concurrent use, and any number of Caches, in any number of
// processes, may share a directory: appends and index rewrites are serialised
// by a file lock, packs are only ever appended to, and index.json is replaced
// atomically, so a reader holding an older index keeps answering from it.
type Cache struct {
	dir     string
	id      [32]byte
	packMax int64

	mu    sync.Mutex
	index indexFile
	seen  indexStamp // index.json as it was when index was loaded

	// smu guards the sections Stage holds until they are written.
	smu         sync.Mutex
	staged      []section
	stagedBytes int64
}

type indexStamp struct {
	size int64
	mod  time.Time
}

// Open opens the cache for this build's Identity under root, creating it.
func Open(root string) (*Cache, error) { return OpenIdentity(root, Identity()) }

// OpenIdentity opens the cache for parser identity id under root. Entries
// written under another identity are in another directory and never read.
func OpenIdentity(root string, id [32]byte) (*Cache, error) {
	dir := filepath.Join(root, hex.EncodeToString(id[:]))
	if err := safefile.MkdirPrivate(dir); err != nil {
		return nil, fmt.Errorf("parse cache: %w", err)
	}
	c := &Cache{dir: dir, id: id, packMax: defaultPackMax}
	c.index = c.emptyIndex()
	c.mu.Lock()
	c.reloadLocked()
	c.mu.Unlock()
	return c, nil
}

func (c *Cache) emptyIndex() indexFile {
	return indexFile{Version: indexVersion, Identity: hex.EncodeToString(c.id[:]), Entries: map[string]entry{}}
}

// Get returns the result cached for the file content whose SHA-256 is blob.
// Anything short of an intact section written for this identity is a miss.
func (c *Cache) Get(blob [32]byte) (*parse.Result, bool) {
	key := hex.EncodeToString(blob[:])
	c.mu.Lock()
	e, ok := c.index.Entries[key]
	if !ok && c.reloadLocked() {
		e, ok = c.index.Entries[key]
	}
	c.mu.Unlock()
	if !ok {
		return nil, false
	}
	var sum [32]byte
	if b, err := hex.DecodeString(e.SHA256); err != nil || len(b) != len(sum) {
		return nil, false
	} else {
		copy(sum[:], b)
	}
	z, err := readSection(c.dir, e)
	if err != nil {
		return nil, false
	}
	r, err := decodeSection(z, sum)
	if err != nil {
		return nil, false
	}
	return r, true
}

// Put caches r as what the file content whose SHA-256 is blob yields. A blob
// already cached is left as it is: the same bytes under the same identity
// yield the same result.
func (c *Cache) Put(blob [32]byte, r *parse.Result) error {
	return c.PutAll(map[[32]byte]*parse.Result{blob: r})
}

// PutAll is Put for many blobs, with one lock and one index rewrite.
func (c *Cache) PutAll(results map[[32]byte]*parse.Result) error {
	secs := make([]section, 0, len(results))
	for blob, r := range results {
		s, ok, err := c.encode(blob, r)
		if err != nil {
			return err
		}
		if ok {
			secs = append(secs, s)
		}
	}
	return c.write(secs)
}

// section is one encoded result, ready to append.
type section struct {
	key string
	z   []byte
	sum [32]byte
}

// encode makes r's section; ok is false for a nil r.
func (c *Cache) encode(blob [32]byte, r *parse.Result) (section, bool, error) {
	if r == nil {
		return section{}, false, nil
	}
	z, sum, err := encodeSection(r)
	if err != nil {
		return section{}, false, err
	}
	if int64(len(z)) > c.packMax {
		return section{}, false, fmt.Errorf("parse cache: a %d-byte section does not fit a %d-byte pack", len(z), c.packMax)
	}
	return section{key: hex.EncodeToString(blob[:]), z: z, sum: sum}, true, nil
}

// stageFlushBytes is how many encoded bytes Stage holds before it writes
// them: a parse stage publishes in batches, not one index rewrite a file.
const stageFlushBytes = 8 << 20

// Stage is Put deferred: r is encoded now, so the caller may change it
// afterwards, and written with the others staged at the next Flush, or by
// this call once the staged sections pass stageFlushBytes. A staged result
// is not answered by Get until it is written.
func (c *Cache) Stage(blob [32]byte, r *parse.Result) error {
	s, ok, err := c.encode(blob, r)
	if err != nil || !ok {
		return err
	}
	c.smu.Lock()
	c.staged = append(c.staged, s)
	c.stagedBytes += int64(len(s.z))
	if c.stagedBytes < stageFlushBytes {
		c.smu.Unlock()
		return nil
	}
	secs := c.takeStagedLocked()
	c.smu.Unlock()
	return c.write(secs)
}

// Flush writes every staged result.
func (c *Cache) Flush() error {
	c.smu.Lock()
	secs := c.takeStagedLocked()
	c.smu.Unlock()
	return c.write(secs)
}

func (c *Cache) takeStagedLocked() []section {
	secs := c.staged
	c.staged, c.stagedBytes = nil, 0
	return secs
}

// write appends secs to the packs and publishes them in index.json.
func (c *Cache) write(secs []section) error {
	if len(secs) == 0 {
		return nil
	}

	lock, err := lockfile.Within(context.Background(), filepath.Join(c.dir, lockName), lockWait)
	if err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	c.mu.Lock()
	defer c.mu.Unlock()
	// Under the lock, index.json is the latest any writer published: start
	// from it so no other writer's entries are dropped.
	c.reloadLocked()
	idx := c.index
	entries := make(map[string]entry, len(idx.Entries)+len(secs))
	for k, v := range idx.Entries {
		entries[k] = v
	}
	added := 0
	app := &packAppender{dir: c.dir, n: idx.Pack, max: c.packMax}
	defer func() { _ = app.close() }()
	for _, s := range secs {
		if _, ok := entries[s.key]; ok {
			continue
		}
		pack, off, err := app.add(s.z)
		if err != nil {
			return fmt.Errorf("parse cache: %w", err)
		}
		idx.Pack = pack
		entries[s.key] = entry{Pack: pack, Off: off, Len: int64(len(s.z)), SHA256: hex.EncodeToString(s.sum[:])}
		added++
	}
	// The sections are synced before the index names them.
	if err := app.close(); err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	if added == 0 {
		return nil
	}
	idx.Entries = entries
	data, err := json.Marshal(idx)
	if err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	// The sections are synced before the index names them: a crash leaves
	// bytes no entry points at, never an entry pointing at missing bytes.
	if err := safefile.WriteAtomic(filepath.Join(c.dir, indexName), data, 0o600); err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	c.index = idx
	c.seen = c.statIndex()
	return nil
}

func (c *Cache) statIndex() indexStamp {
	fi, err := os.Lstat(filepath.Join(c.dir, indexName))
	if err != nil {
		return indexStamp{}
	}
	return indexStamp{size: fi.Size(), mod: fi.ModTime()}
}

// reloadLocked re-reads index.json when it changed since it was last read,
// and reports whether it did. An index.json that is missing, unreadable, of
// another version or another identity reads as empty: every Get misses and
// the next Put writes a good one.
func (c *Cache) reloadLocked() bool {
	st := c.statIndex()
	if st == c.seen {
		return false
	}
	c.seen = st
	idx, err := c.readIndex()
	if err != nil {
		idx = c.emptyIndex()
	}
	c.index = idx
	return true
}

func (c *Cache) readIndex() (indexFile, error) {
	f, err := safefile.OpenNoFollow(filepath.Join(c.dir, indexName), os.O_RDONLY, 0)
	if err != nil {
		return indexFile{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return indexFile{}, err
	}
	if !fi.Mode().IsRegular() {
		return indexFile{}, errors.New("parse cache: index.json is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxIndexBytes+1))
	if err != nil {
		return indexFile{}, err
	}
	if len(data) > maxIndexBytes {
		return indexFile{}, errors.New("parse cache: index.json is too large")
	}
	var idx indexFile
	if err := json.Unmarshal(data, &idx); err != nil {
		return indexFile{}, err
	}
	if idx.Version != indexVersion || idx.Identity != hex.EncodeToString(c.id[:]) || idx.Pack < 0 {
		return indexFile{}, errors.New("parse cache: index.json is for another version or identity")
	}
	if idx.Entries == nil {
		idx.Entries = map[string]entry{}
	}
	return idx, nil
}
