package mcp

import (
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// The lexical scan of callers reads every file of a language family. Reading
// them from disk on each call is the whole of its cost: 1,244 Python files
// took the full 500 ms budget on every callers call, and the scan still
// covered only part of them. The server keeps what a scan read, so the next
// one costs a search of memory.
const (
	// lexicalCacheMaxBytes bounds the file bytes kept. Past it the cache is
	// emptied and filled again by the scans that follow.
	lexicalCacheMaxBytes = 64 << 20
	// lexicalReaders is how many files a scan reads at once.
	lexicalReaders = 8
	// lexicalCheckBatch is how many cached files a reader checks against
	// the disk before taking more.
	lexicalCheckBatch = 64
)

type lexicalEntry struct {
	file repoFile
	ok   bool // the file was read; false keeps a refusal from being retried each scan
	// secret is file.isSecretBearing(), which depends on the file's names
	// alone: worked out when the file is read, not on each scan of it (3 ms
	// of a callers answer over 1,244 files).
	secret bool
	size   int64
	mtime  time.Time
}

// lexicalCache holds files the lexical scan read, each through readRepoFile,
// so nothing in it came from outside the repository.
type lexicalCache struct {
	mu      sync.Mutex
	entries map[string]lexicalEntry
	bytes   int64
	reads   int // files read from disk, for tests
}

// get returns the cached file when it is still the one on disk: same size
// and modification time, asked of the file system on every call, so an edit
// is seen by the next scan. A path that is no longer a regular file (a link
// put in its place) is never served from the cache.
func (c *lexicalCache) get(root, rel string) (lexicalEntry, bool) {
	c.mu.Lock()
	e, found := c.entries[rel]
	c.mu.Unlock()
	if !found {
		return lexicalEntry{}, false
	}
	fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != e.size || !fi.ModTime().Equal(e.mtime) {
		return lexicalEntry{}, false
	}
	return e, true
}

func (c *lexicalCache) put(rel string, e lexicalEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]lexicalEntry{}
	}
	if old, found := c.entries[rel]; found {
		c.bytes -= int64(len(old.file.Src))
	}
	if c.bytes+int64(len(e.file.Src)) > lexicalCacheMaxBytes {
		c.entries = map[string]lexicalEntry{}
		c.bytes = 0
	}
	c.entries[rel] = e
	c.bytes += int64(len(e.file.Src))
	c.reads++
}

// lexicalFiles returns the files of paths the scan may read, from the cache
// or, for those it lacks, from disk with lexicalReaders at once until
// deadline. A path absent from the result was not read in time.
func (s *Server) lexicalFiles(paths []string, deadline time.Time) map[string]lexicalEntry {
	root := s.deps.Config.RepoRoot
	out := make(map[string]lexicalEntry, len(paths))
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		next int
	)
	// Each cached file is checked against the disk (lexicalCache.get), one
	// lstat a file. In sequence that was 5 ms of every callers answer on
	// 1,300 files, so the readers share it.
	var missing []string
	if len(paths) < lexicalCheckBatch*2 {
		for _, p := range paths {
			if e, ok := s.lexical.get(root, p); ok {
				out[p] = e
			} else {
				missing = append(missing, p)
			}
		}
	} else {
		var at atomic.Int64
		for w := 0; w < lexicalReaders; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				hit := make(map[string]lexicalEntry)
				var miss []string
				for {
					lo := int(at.Add(lexicalCheckBatch)) - lexicalCheckBatch
					if lo >= len(paths) {
						break
					}
					for _, p := range paths[lo:min(lo+lexicalCheckBatch, len(paths))] {
						if e, ok := s.lexical.get(root, p); ok {
							hit[p] = e
						} else {
							miss = append(miss, p)
						}
					}
				}
				mu.Lock()
				for p, e := range hit {
					out[p] = e
				}
				missing = append(missing, miss...)
				mu.Unlock()
			}()
		}
		wg.Wait()
		// In the order given, so a scan cut short by its budget reads the
		// same files first on every call.
		sort.Strings(missing)
	}
	if len(missing) == 0 {
		return out
	}
	for w := 0; w < min(lexicalReaders, len(missing)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next >= len(missing) || !time.Now().Before(deadline) {
					mu.Unlock()
					return
				}
				p := missing[next]
				next++
				mu.Unlock()

				var e lexicalEntry
				// Stat before the read: a write between the two leaves a
				// stamp older than the content, and the next scan re-reads.
				fi, serr := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
				if f, err := s.readRepoFile(p); err == nil {
					e.file, e.ok, e.secret = f, true, f.isSecretBearing()
				}
				if serr == nil && fi.Mode().IsRegular() {
					e.size, e.mtime = fi.Size(), fi.ModTime()
					s.lexical.put(p, e)
				}
				mu.Lock()
				out[p] = e
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}
