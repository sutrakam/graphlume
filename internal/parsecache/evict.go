package parsecache

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/safefile"
)

// Default eviction, as the shared store's daily prune applies it.
const (
	// DefaultMaxBytes is how large one identity's packs may grow before the
	// oldest are dropped.
	DefaultMaxBytes int64 = 1 << 30
	// DefaultStaleAge is how long the cache of another parser identity (an
	// earlier or later GraphLume) is kept after anything last wrote to it.
	DefaultStaleAge = 7 * 24 * time.Hour
)

// Evict drops the oldest packs, and the entries they hold, until the packs
// take at most maxBytes; the pack new sections go to is never dropped. It
// returns how many packs it removed. The index is rewritten without the
// dropped entries before any pack is removed, so a reader that reads the new
// index never meets a missing pack, and a reader holding the old one misses
// an entry in a removed pack: a miss, never a wrong answer.
//
// Eviction is by age of write, oldest pack first: an entry still in use but
// evicted is parsed again and written to a new pack.
func (c *Cache) Evict(maxBytes int64) (int, error) {
	if err := safefile.MkdirPrivate(c.dir); err != nil {
		return 0, fmt.Errorf("parse cache: %w", err)
	}
	lock, err := lockfile.Within(context.Background(), filepath.Join(c.dir, lockName), lockWait)
	if err != nil {
		return 0, fmt.Errorf("parse cache: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	c.mu.Lock()
	c.reloadLocked()
	current := c.idx.pack
	entries := make(map[string]entry, len(c.idx.entries))
	for k, v := range c.idx.entries {
		entries[k] = v
	}
	c.mu.Unlock()

	type pack struct {
		n    int
		size int64
	}
	des, err := os.ReadDir(c.dir)
	if err != nil {
		return 0, fmt.Errorf("parse cache: %w", err)
	}
	var packs []pack
	var total int64
	for _, de := range des {
		n, ok := packNumber(de.Name())
		if !ok || !de.Type().IsRegular() {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		packs = append(packs, pack{n: n, size: fi.Size()})
		total += fi.Size()
	}
	sort.Slice(packs, func(i, j int) bool { return packs[i].n < packs[j].n })
	keepPack := current
	if len(packs) > 0 && packs[len(packs)-1].n > keepPack {
		keepPack = packs[len(packs)-1].n
	}
	drop := map[int]bool{}
	for _, p := range packs {
		if total <= maxBytes || p.n >= keepPack {
			break
		}
		drop[p.n] = true
		total -= p.size
	}
	if len(drop) == 0 {
		return 0, nil
	}

	var out bytes.Buffer
	head, err := c.headerLine(current)
	if err != nil {
		return 0, err
	}
	out.Write(head)
	enc := json.NewEncoder(&out)
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e := entries[k]
		if drop[e.Pack] {
			continue
		}
		if err := enc.Encode(logLine{Key: k, Pack: e.Pack, Off: e.Off, Len: e.Len, SHA256: hex.EncodeToString(e.SHA256[:])}); err != nil {
			return 0, fmt.Errorf("parse cache: %w", err)
		}
	}
	if err := safefile.WriteAtomic(filepath.Join(c.dir, indexName), out.Bytes(), 0o600); err != nil {
		return 0, fmt.Errorf("parse cache: %w", err)
	}
	removed := 0
	for n := range drop {
		if os.Remove(filepath.Join(c.dir, packName(n))) == nil {
			removed++
		}
	}
	c.mu.Lock()
	c.reloadLocked()
	c.mu.Unlock()
	return removed, nil
}

// packNumber reads a pack file's number from its name.
func packNumber(name string) (int, bool) {
	if !strings.HasPrefix(name, "pack-") || !strings.HasSuffix(name, packExt) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "pack-"), packExt))
	return n, err == nil && n >= 0
}

// Prune keeps the parse caches under root in bounds: the cache of any other
// parser identity nothing has written to for staleAge is removed, and this
// build's is evicted down to maxBytes (see Evict).
func Prune(root string, maxBytes int64, staleAge time.Duration, now time.Time) error {
	return pruneIdentity(root, Identity(), maxBytes, staleAge, now)
}

func pruneIdentity(root string, id [32]byte, maxBytes int64, staleAge time.Duration, now time.Time) error {
	des, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("parse cache: %w", err)
	}
	mine := hex.EncodeToString(id[:])
	cutoff := now.Add(-staleAge)
	for _, de := range des {
		name := de.Name()
		if name == mine || !de.IsDir() || !isIdentityName(name) {
			continue
		}
		dir := filepath.Join(root, name)
		if lastWrite(dir).Before(cutoff) {
			_ = os.RemoveAll(dir)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, mine)); err != nil {
		return nil //nolint:nilerr // no cache for this build yet: nothing to evict
	}
	c, err := OpenIdentity(root, id)
	if err != nil {
		return err
	}
	_, err = c.Evict(maxBytes)
	return err
}

// isIdentityName reports whether name is a parser identity's directory.
func isIdentityName(name string) bool {
	if len(name) != 64 {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil
}

// lastWrite is when an identity's cache was last written: its index's
// modification time, or the directory's when it has none.
func lastWrite(dir string) time.Time {
	t := time.Time{}
	for _, p := range []string{dir, filepath.Join(dir, indexName)} {
		if fi, err := os.Lstat(p); err == nil && fi.ModTime().After(t) {
			t = fi.ModTime()
		}
	}
	return t
}
