package indexer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultJVMCacheMax is accuracy.indexers.jvm_cache_max when unset: the most
// the JVM home's Maven, Gradle and coursier caches may hold after a prune.
const DefaultJVMCacheMax = "5g"

// JVMCacheMaxAge is how long a cached artifact may go unused before a prune
// removes it whatever the size.
const JVMCacheMaxAge = 60 * 24 * time.Hour

// ParseCacheSize reads a size such as 5g, 512m, 10k or 100 (bytes), the form
// container_memory takes, as a number of bytes.
func ParseCacheSize(in string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(in))
	shift := 0
	if s != "" {
		switch s[len(s)-1] {
		case 'k':
			shift = 10
		case 'm':
			shift = 20
		case 'g':
			shift = 30
		}
		if shift != 0 || s[len(s)-1] == 'b' {
			s = s[:len(s)-1]
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > (1<<62)>>shift {
		return 0, fmt.Errorf("size %q: want a number with an optional k, m or g, such as 5g", in)
	}
	return n << shift, nil
}

// cacheUnit is one cached artifact: the files directly in one directory (a
// Maven version directory, a Gradle hash directory, a coursier version
// directory), removed together so no artifact is left half there.
type cacheUnit struct {
	files []string
	size  int64
	used  time.Time
}

// PruneJVMCache bounds the JVM home at home: it removes every cached
// artifact not used for JVMCacheMaxAge, then the least recently used until
// what is left holds at most maxBytes, and the directories that leaves empty.
// Use is read from modification times, the one every file system keeps.
// When anything was removed the warmed marker goes too, so the next Java
// build runs online and fetches what it misses. It returns how many
// artifacts it removed.
func PruneJVMCache(home string, maxBytes int64, now time.Time) (int, error) {
	if home == "" {
		return 0, nil
	}
	if _, err := os.Lstat(home); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	units := map[string]*cacheUnit{}
	var dirs []string
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil //nolint:nilerr // an unreadable entry is left alone
		}
		if d.IsDir() {
			if p != home {
				dirs = append(dirs, p)
			}
			return nil
		}
		if p == filepath.Join(home, jvmWarmedMarker) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil //nolint:nilerr // vanished
		}
		dir := filepath.Dir(p)
		u := units[dir]
		if u == nil {
			u = &cacheUnit{}
			units[dir] = u
		}
		u.files = append(u.files, p)
		if d.Type().IsRegular() {
			u.size += info.Size()
		}
		if info.ModTime().After(u.used) {
			u.used = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	list := make([]*cacheUnit, 0, len(units))
	var total int64
	for _, u := range units {
		list = append(list, u)
		total += u.size
	}
	sort.Slice(list, func(i, j int) bool { return list[i].used.Before(list[j].used) })

	removed := 0
	var failures []error
	for _, u := range list {
		if now.Sub(u.used) < JVMCacheMaxAge && total <= maxBytes {
			break
		}
		for _, f := range u.files {
			if rmErr := os.Remove(f); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				failures = append(failures, rmErr)
			}
		}
		total -= u.size
		removed++
	}
	// Deepest first, so a parent emptied by its children goes too. Remove
	// fails on a directory that still holds anything, which is the check.
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		_ = os.Remove(d)
	}
	if removed > 0 {
		if rmErr := os.Remove(filepath.Join(home, jvmWarmedMarker)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			failures = append(failures, rmErr)
		}
	}
	return removed, errors.Join(failures...)
}
