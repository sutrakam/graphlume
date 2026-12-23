// Package hashcache remembers content hashes by file identity, for a
// long-running process (serve) that answers hook calls about the same files
// again and again. See Cache.Hash for the rule that makes a hit safe.
package hashcache

import (
	"os"
	"sync"
	"time"
)

// racyWindow is how much older than the hash a file's times must be before
// its key is trusted: the same 2 s the walk's trust rule uses.
const racyWindow = 2 * time.Second

type key struct {
	dev, ino       uint64
	size           int64
	mtimeNS, ctime int64
}

type entry struct {
	k     key
	hash  string
	taken time.Time
}

// Cache maps paths to hashes. Safe for concurrent use.
type Cache struct {
	mu    sync.Mutex
	max   int
	m     map[string]entry
	order []string
	now   func() time.Time
}

// New makes a cache of at most max paths.
func New(max int) *Cache {
	return &Cache{max: max, m: map[string]entry{}, now: time.Now}
}

// Len is the number of cached paths.
func (c *Cache) Len() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.m) }

// Hash returns path's content hash: the cached one when the file's identity
// (device, inode, size, mtime, ctime) is unchanged and both times were at
// least racyWindow older than when that hash was taken; otherwise
// hash(read()), cached. Only regular files are cached (Lstat).
func (c *Cache) Hash(path string, read func() ([]byte, error), hash func([]byte) string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		c.mu.Lock()
		delete(c.m, path)
		c.mu.Unlock()
		b, rerr := read()
		if rerr != nil {
			return "", rerr
		}
		return hash(b), nil
	}
	k := keyOf(fi)
	c.mu.Lock()
	e, ok := c.m[path]
	c.mu.Unlock()
	if ok && e.k == k && trusted(k, e.taken) {
		return e.hash, nil
	}
	b, err := read()
	if err != nil {
		return "", err
	}
	h := hash(b)
	if fiAfter, err := os.Lstat(path); err == nil && fiAfter.Mode().IsRegular() && keyOf(fiAfter) == k {
		c.put(path, entry{k: k, hash: h, taken: c.now()})
	}
	return h, nil
}

func trusted(k key, taken time.Time) bool {
	limit := taken.Add(-racyWindow).UnixNano()
	return k.mtimeNS < limit && (k.ctime == 0 || k.ctime < limit)
}

func (c *Cache) put(path string, e entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.max <= 0 {
		return
	}
	if _, ok := c.m[path]; !ok {
		c.order = append(c.order, path)
		for len(c.order) > c.max {
			delete(c.m, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.m[path] = e
}
