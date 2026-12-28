package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// styleTree splits one text into files: a line "== path" starts a file.
func styleTree(src string) map[string]string {
	tree := map[string]string{}
	name := ""
	for _, line := range strings.SplitAfter(strings.TrimPrefix(src, "\n"), "\n") {
		if p, ok := strings.CutPrefix(line, "== "); ok {
			name = strings.TrimSpace(p)
			tree[name] = ""
			continue
		}
		if name != "" {
			tree[name] += line
		}
	}
	return tree
}

// routeStyle is one documented way of registering routes. want lists every
// endpoint it registers, "; " apart, with " ?" after one GraphLume must mark
// as not fully read. open names what is still missed; got is then what
// GraphLume says today, so that a change in either direction shows.
type routeStyle struct {
	name, src, want string
	open, got       string
}

// TestRouteStyles holds, per framework, the registration styles its own
// documentation shows, and what GraphLume finds of each. Every style is a
// tree of its own, so that none is found with another's help.
func TestRouteStyles(t *testing.T) {
	empty := migratedIndex(t)
	for _, fw := range routeStyles {
		t.Run(fw.framework, func(t *testing.T) {
			var mu sync.Mutex
			found, expected := 0, 0
			t.Cleanup(func() { t.Logf("%s: %d of %d routes found", fw.framework, found, expected) })
			for _, s := range fw.styles {
				t.Run(s.name, func(t *testing.T) {
					t.Parallel()
					db := filepath.Join(t.TempDir(), "index.db")
					if err := os.WriteFile(db, empty, 0o600); err != nil {
						t.Fatal(err)
					}
					got := indexedRoutesIn(t, styleTree(s.src), db)
					want := splitRoutes(s.want)
					f, extra := countRoutes(got, want)
					mu.Lock()
					found += f
					expected += len(want)
					mu.Unlock()
					expect := want
					if s.open != "" {
						expect = splitRoutes(s.got)
					}
					if g, w := strings.Join(got, "; "), strings.Join(expect, "; "); g != w {
						t.Errorf("found %d of %d, %d not registered\ngot  %s\nwant %s", f, len(want), extra, g, w)
					}
				})
			}
		})
	}
}

// migratedIndex is an index file with its tables and nothing in them: made
// once, since making the tables takes longer than indexing one of the trees.
func migratedIndex(t *testing.T) []byte {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "empty.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func splitRoutes(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.Split(s, "; ")
	sort.Strings(out)
	return out
}

// countRoutes counts the wanted routes that were found, and those found that
// are not wanted.
func countRoutes(got, want []string) (found, extra int) {
	left := map[string]int{}
	for _, w := range want {
		left[w]++
	}
	for _, g := range got {
		if left[g] > 0 {
			left[g]--
			found++
		} else {
			extra++
		}
	}
	return found, extra
}
