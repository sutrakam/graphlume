package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// setAsideStamp is the stamp store.SetAside names a set-aside copy with.
const setAsideStamp = store.SetAsideStamp

// setAsideKeep is how long the newest set-aside copy is kept. Each can be as
// large as the index, so older ones are deleted rather than left to pile up.
const setAsideKeep = 7 * 24 * time.Hour

// setAsideKinds are the suffixes a set-aside copy carries, before its stamp.
var setAsideKinds = []string{".damaged-", ".untrusted-", ".replaced-"}

// setAsideCopy is one index moved aside beside primary.
type setAsideCopy struct {
	Path string    `json:"path"`
	Kind string    `json:"kind"` // damaged | untrusted | replaced
	At   time.Time `json:"set_aside_at"`
	Size int64     `json:"size_bytes"`
}

// listSetAside returns the copies of primary that were moved aside, newest
// first. Their -wal and -shm files go with them and are not listed.
func listSetAside(primary string) []setAsideCopy {
	entries, err := os.ReadDir(filepath.Dir(primary))
	if err != nil {
		return nil
	}
	base := filepath.Base(primary)
	var out []setAsideCopy
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm") {
			continue
		}
		for _, kind := range setAsideKinds {
			stamp, ok := strings.CutPrefix(name, base+kind)
			if !ok {
				continue
			}
			c := setAsideCopy{Path: filepath.Join(filepath.Dir(primary), name), Kind: strings.Trim(kind, ".-")}
			info, err := e.Info()
			if err != nil {
				break
			}
			c.Size = info.Size()
			if at, err := time.Parse(setAsideStamp, stamp); err == nil {
				c.At = at
			} else {
				// A name not written by GraphLume's stamp: the file's own
				// time is the best measure of its age.
				c.At = info.ModTime().UTC()
			}
			out = append(out, c)
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// pruneSetAside deletes the set-aside copies of primary, with their -wal and
// -shm, except the newest while it is younger than setAsideKeep. It returns
// the paths it deleted. Nothing but those copies is touched.
//
// It is one of the only two deletions of an index's files GraphLume makes
// (audit 10); the other is the -wal and -shm of index.db.pre-force, removed by
// init --force once checkpointForBackup has folded the log into the file. A
// damaged, foreign or replaced index is always set aside (store.SetAside),
// never deleted, and stays at least until a newer copy is set aside.
func pruneSetAside(primary string, now time.Time) []string {
	var removed []string
	for i, c := range listSetAside(primary) {
		if i == 0 && now.Sub(c.At) < setAsideKeep {
			continue
		}
		if err := os.Remove(c.Path); err != nil && !os.IsNotExist(err) {
			continue
		}
		for _, ext := range []string{"-wal", "-shm"} {
			_ = os.Remove(c.Path + ext)
		}
		removed = append(removed, c.Path)
	}
	return removed
}

// setAsideCheck is doctor's line for the set-aside copies that remain, or
// false when there are none.
func setAsideCheck(primary string) (check, bool) {
	left := listSetAside(primary)
	if len(left) == 0 {
		return check{}, false
	}
	return check{Name: "set-aside index", Status: "ok", Detail: setAsideLine(left),
		Remedy: fmt.Sprintf("kept for %d days in case it is needed, then deleted; delete it sooner if not", int(setAsideKeep.Hours()/24))}, true
}

// setAsideLine describes the remaining set-aside copies in one line.
func setAsideLine(left []setAsideCopy) string {
	parts := make([]string, 0, len(left))
	for _, c := range left {
		parts = append(parts, fmt.Sprintf("%s (%s, %s, %s)", filepath.Base(c.Path), c.Kind,
			humanBytes(c.Size), c.At.Format("2006-01-02")))
	}
	return strings.Join(parts, "; ")
}
