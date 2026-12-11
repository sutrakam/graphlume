package parsecache

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
	indexName = "index.log"
	lockName  = "lock"

	// indexVersion is index.log's own format.
	indexVersion = 2

	// maxIndexBytes bounds the read of index.log: well over a million
	// entries, past what eviction (Prune) lets a cache grow to.
	maxIndexBytes = 256 << 20

	// lockWait is how long a writer waits for another writer's append.
	lockWait = 30 * time.Second
)

// entry is where one blob's section is: pack number, byte range, and the
// SHA-256 of the section's bytes.
type entry struct {
	Pack   int
	Off    int64
	Len    int64
	SHA256 string
}

// header is index.log's first line. Gen changes whenever the log is
// rewritten (by Evict, or over a log that does not read), so a reader that
// read part of the old one starts again rather than reading on from its
// offset into a different file.
type header struct {
	Version  int    `json:"version"`
	Identity string `json:"identity"`
	Pack     int    `json:"pack"` // the lowest pack new sections may go to
	Gen      string `json:"gen"`
}

// logLine is one entry of index.log, one line each, appended by a writer.
type logLine struct {
	Key    string `json:"k"`
	Pack   int    `json:"p"`
	Off    int64  `json:"o"`
	Len    int64  `json:"l"`
	SHA256 string `json:"s"`
}

// indexState is index.log as this Cache has read it.
type indexState struct {
	valid   bool   // the header read, for this version and identity
	gen     string // the header's Gen
	pack    int    // the pack new sections go to
	entries map[string]entry
	fi      os.FileInfo // the file as last read; nil when there was none
	off     int64       // bytes read: through the last complete line
}

// Cache is one parser identity's cache under a directory. Its methods are
// safe for concurrent use, and any number of Caches, in any number of
// processes, may share a directory: appends are serialised by a file lock,
// packs are only ever appended to, and index.log is only appended to (a line
// per entry) except when Evict replaces it atomically. A Cache reads only the
// lines appended since it last read, and a reader holding an older view keeps
// answering from it.
type Cache struct {
	dir     string
	id      [32]byte
	packMax int64

	// mu guards idx. It is never held across a pack append or an fsync, so
	// a Get is not held up by another worker's flush.
	mu  sync.Mutex
	idx indexState

	// smu guards the sections Stage holds until they are written.
	smu         sync.Mutex
	staged      []section
	stagedBytes int64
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
	c.idx = emptyState()
	c.mu.Lock()
	c.reloadLocked()
	c.mu.Unlock()
	return c, nil
}

func emptyState() indexState { return indexState{entries: map[string]entry{}} }

// Get returns the result cached for the file content whose SHA-256 is blob.
// Anything short of an intact section written for this identity is a miss.
func (c *Cache) Get(blob [32]byte) (*parse.Result, bool) {
	key := hex.EncodeToString(blob[:])
	c.mu.Lock()
	e, ok := c.idx.entries[key]
	if !ok && c.reloadLocked() {
		e, ok = c.idx.entries[key]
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

// Has reports whether an entry for blob is listed, without reading it. A
// listed entry can still turn out torn when read; Get is the one that judges
// that, so Has is for estimates (how much of a change the cache answers).
func (c *Cache) Has(blob [32]byte) bool {
	key := hex.EncodeToString(blob[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.idx.entries[key]; ok {
		return true
	}
	if !c.reloadLocked() {
		return false
	}
	_, ok := c.idx.entries[key]
	return ok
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

// write appends secs to the packs and their entries to index.log. Only the
// new lines are written: a flush costs what it adds, not the size of the
// index. c.mu is held only to read and refresh the in-memory index, never
// across the appends and syncs.
func (c *Cache) write(secs []section) error {
	if len(secs) == 0 {
		return nil
	}
	// The directory may have been removed (clean --everything) under a
	// long-lived process; a write puts it back.
	if err := safefile.MkdirPrivate(c.dir); err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	lock, err := lockfile.Within(context.Background(), filepath.Join(c.dir, lockName), lockWait)
	if err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	// Under the lock, index.log is the latest any writer published: read
	// what was appended since, so no entry is written twice.
	c.mu.Lock()
	c.reloadLocked()
	valid, pack, off := c.idx.valid, c.idx.pack, c.idx.off
	fresh := make([]section, 0, len(secs))
	seen := make(map[string]bool, len(secs))
	for _, s := range secs {
		if _, ok := c.idx.entries[s.key]; ok || seen[s.key] {
			continue
		}
		seen[s.key] = true
		fresh = append(fresh, s)
	}
	c.mu.Unlock()
	if len(fresh) == 0 {
		return nil
	}

	path := filepath.Join(c.dir, indexName)
	if !valid {
		// No log, or one that does not read: start a new one.
		data, err := c.headerLine(pack)
		if err != nil {
			return err
		}
		if err := safefile.WriteAtomic(path, data, 0o600); err != nil {
			return fmt.Errorf("parse cache: %w", err)
		}
		off = int64(len(data))
	}

	var lines bytes.Buffer
	app := &packAppender{dir: c.dir, n: pack, max: c.packMax}
	defer func() { _ = app.close() }()
	enc := json.NewEncoder(&lines)
	for _, s := range fresh {
		p, o, err := app.add(s.z)
		if err != nil {
			return fmt.Errorf("parse cache: %w", err)
		}
		if err := enc.Encode(logLine{Key: s.key, Pack: p, Off: o, Len: int64(len(s.z)), SHA256: hex.EncodeToString(s.sum[:])}); err != nil {
			return fmt.Errorf("parse cache: %w", err)
		}
	}
	// The sections are synced before the index names them: a crash leaves
	// bytes no entry points at, never an entry pointing at missing bytes.
	if err := app.close(); err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	if err := appendLines(path, off, lines.Bytes()); err != nil {
		return fmt.Errorf("parse cache: %w", err)
	}
	c.mu.Lock()
	c.reloadLocked()
	c.mu.Unlock()
	return nil
}

// appendLines writes data at off in the log, cutting off first any torn
// line a writer that died mid-append left past it, and syncs it.
func appendLines(path string, off int64, data []byte) error {
	f, err := safefile.OpenNoFollow(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if err := f.Truncate(off); err != nil {
		f.Close()
		return err
	}
	if _, err := f.WriteAt(data, off); err != nil {
		f.Close()
		return err
	}
	if err := safefile.Sync(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// headerLine is a new log's first line, with a new generation.
func (c *Cache) headerLine(pack int) ([]byte, error) {
	var g [8]byte
	if _, err := rand.Read(g[:]); err != nil {
		return nil, fmt.Errorf("parse cache: %w", err)
	}
	data, err := json.Marshal(header{Version: indexVersion, Identity: hex.EncodeToString(c.id[:]), Pack: pack, Gen: hex.EncodeToString(g[:])})
	if err != nil {
		return nil, fmt.Errorf("parse cache: %w", err)
	}
	return append(data, '\n'), nil
}

// reloadLocked reads what changed in index.log since it was last read, and
// reports whether anything did. Lines appended to the same log are read from
// where the last read stopped; a log replaced since (another generation) is
// read again from the start. A log that is missing, unreadable, of another
// version or another identity reads as empty: every Get misses and the next
// write starts a good one. A line that does not read (a torn last line) is
// skipped.
func (c *Cache) reloadLocked() bool {
	path := filepath.Join(c.dir, indexName)
	st, err := os.Lstat(path)
	if err != nil {
		if c.idx.fi == nil {
			return false
		}
		c.idx = emptyState()
		return true
	}
	if prev := c.idx.fi; prev != nil && os.SameFile(prev, st) && prev.Size() == st.Size() && prev.ModTime().Equal(st.ModTime()) {
		return false
	}
	f, err := safefile.OpenNoFollow(path, os.O_RDONLY, 0)
	if err != nil {
		c.idx = emptyState()
		return true
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxIndexBytes {
		c.idx = emptyState()
		c.idx.fi = fi
		return true
	}
	if !(c.idx.valid && c.idx.fi != nil && os.SameFile(c.idx.fi, fi) && fi.Size() >= c.idx.off && c.sameGen(f)) {
		c.idx = emptyState()
	}
	c.idx.fi = fi
	data, err := io.ReadAll(io.NewSectionReader(f, c.idx.off, fi.Size()-c.idx.off))
	if err != nil {
		c.idx = emptyState()
		c.idx.fi = fi
		return true
	}
	if c.idx.off == 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 || !c.readHeader(data[:nl]) {
			c.idx = emptyState()
			c.idx.fi = fi
			return true
		}
		data = data[nl+1:]
		c.idx.off = int64(nl + 1)
	}
	last := bytes.LastIndexByte(data, '\n')
	if last < 0 {
		return true
	}
	for _, line := range bytes.Split(data[:last], []byte{'\n'}) {
		var l logLine
		if json.Unmarshal(line, &l) != nil || len(l.Key) != 64 || l.Pack < 0 || l.Len <= 0 || l.Off < 0 {
			continue
		}
		if _, ok := c.idx.entries[l.Key]; ok {
			continue
		}
		c.idx.entries[l.Key] = entry{Pack: l.Pack, Off: l.Off, Len: l.Len, SHA256: l.SHA256}
		if l.Pack > c.idx.pack {
			c.idx.pack = l.Pack
		}
	}
	c.idx.off += int64(last + 1)
	return true
}

// readHeader checks a log's first line and starts c.idx from it.
func (c *Cache) readHeader(line []byte) bool {
	var h header
	if json.Unmarshal(line, &h) != nil || h.Version != indexVersion || h.Identity != hex.EncodeToString(c.id[:]) || h.Pack < 0 || h.Gen == "" {
		return false
	}
	c.idx.valid, c.idx.gen, c.idx.pack = true, h.Gen, h.Pack
	return true
}

// sameGen reports whether the log open as f is the generation c.idx read.
func (c *Cache) sameGen(f *os.File) bool {
	buf := make([]byte, 512)
	n, _ := f.ReadAt(buf, 0)
	nl := bytes.IndexByte(buf[:n], '\n')
	if nl < 0 {
		return false
	}
	var h header
	return json.Unmarshal(buf[:nl], &h) == nil && h.Gen == c.idx.gen
}
