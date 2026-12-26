package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/janitor"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// storageDirs are the machine-wide directories GraphLume keeps data in,
// outside any one project. A test points them into a temporary directory.
type storageDirs struct {
	Temp          func() string
	CompilerCache func() (string, error)
	GoExports     func() string
	Toolchains    func() string
	Stores        func() string
}

var storageBases = storageDirs{
	Temp:          os.TempDir,
	CompilerCache: pipeline.CompilerCacheBase,
	GoExports:     gotypes.ExportCacheDir,
	Toolchains:    indexer.ToolchainsDir,
	Stores:        func() string { return sharedstore.BaseDir() },
}

// The storage categories, in the order du lists them.
const (
	catTemp          = "temp"
	catSetAside      = "set-aside"
	catParseCache    = "parse-cache"
	catCompilerCache = "compiler-cache"
	catGoExports     = "go-export-cache"
	catToolchains    = "toolchains"
	catSharedStore   = "shared-store"
	catDeadRegistry  = "dead-registry"
)

var storageCategories = []string{catTemp, catSetAside, catParseCache, catCompilerCache, catGoExports, catToolchains, catSharedStore, catDeadRegistry}

// storageItem is one thing du counts and gc may remove.
type storageItem struct {
	Category string
	Path     string
	Bytes    int64
	// ModTime is when the item last changed; zero when that is not known,
	// which --older-than treats as old.
	ModTime time.Time
	// Reclaim says gc may remove it: nothing registered uses it.
	Reclaim bool
	// LeaseDir, when set, is the metadata directory of the index the item
	// belongs to: gc leaves the item while that index's writer lease is held.
	LeaseDir string
	// RegistryID is the registry entry a dead-registry item removes.
	RegistryID string
}

// storageInventory lists everything GraphLume keeps outside the projects'
// own indexes, with what gc may remove marked.
func storageInventory(home string, now time.Time) []storageItem {
	var projects []multirepo.ProjectEntry
	if home != "" {
		if reg, err := multirepo.LoadGlobalRegistry(home); err == nil {
			projects = reg.Projects
		}
	}
	var items []storageItem
	items = append(items, tempItems(now)...)
	items = append(items, setAsideItems(projects)...)
	items = append(items, storeItems()...)
	items = append(items, compilerCacheItems(projects)...)
	items = append(items, subdirItems(catGoExports, storageBases.GoExports())...)
	items = append(items, subdirItems(catToolchains, storageBases.Toolchains())...)
	items = append(items, deadRegistryItems(projects)...)
	return items
}

func tempItems(now time.Time) []storageItem {
	root := storageBases.Temp()
	abandoned := map[string]bool{}
	for _, d := range janitor.AbandonedIn(root, janitor.Prefixes, now) {
		abandoned[d] = true
	}
	var out []storageItem
	for _, it := range subdirItems(catTemp, root) {
		name := filepath.Base(it.Path)
		for _, p := range janitor.Prefixes {
			if strings.HasPrefix(name, p) {
				it.Reclaim = abandoned[it.Path]
				out = append(out, it)
				break
			}
		}
	}
	return out
}

func setAsideItems(projects []multirepo.ProjectEntry) []storageItem {
	var out []storageItem
	seen := map[string]bool{}
	for _, p := range projects {
		if p.DBPath == "" || seen[p.DBPath] {
			continue
		}
		seen[p.DBPath] = true
		for _, c := range listSetAside(p.DBPath) {
			out = append(out, storageItem{
				Category: catSetAside, Path: c.Path, Bytes: c.Size, ModTime: c.At,
				Reclaim: true, LeaseDir: filepath.Dir(p.DBPath),
			})
		}
	}
	return out
}

// storeItems splits each shared store into its parse cache and the rest.
func storeItems() []storageItem {
	var out []storageItem
	for _, s := range subdirItems(catSharedStore, storageBases.Stores()) {
		parse := filepath.Join(s.Path, "parse")
		if info, err := os.Stat(parse); err == nil && info.IsDir() {
			n := dirSize(parse)
			out = append(out, storageItem{Category: catParseCache, Path: parse, Bytes: n, ModTime: info.ModTime()})
			s.Bytes -= n
		}
		out = append(out, s)
	}
	return out
}

// unusedStores are the shared stores that no registered project on disk uses,
// each whole. They are kept apart from what gc removes by itself: a project
// whose disk is not mounted now looks the same as one that was deleted, and a
// store can hold the project's index (index.location: user). None are named
// when the registry cannot be read, or holds nothing to compare with.
func unusedStores(home string) []storageItem {
	if home == "" {
		return nil
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil || len(reg.Projects) == 0 {
		return nil
	}
	used := map[string]bool{}
	for _, p := range reg.Projects {
		if fi, err := os.Stat(p.RootPath); err != nil || !fi.IsDir() {
			continue
		}
		if p.DBPath != "" {
			used[filepath.Base(filepath.Dir(p.DBPath))] = true
		}
		if ptr, ok := sharedstore.ReadPointer(p.RootPath); ok {
			used[ptr.Key] = true
			used[filepath.Base(ptr.Dir)] = true
		} else if key, err := sharedstore.Key(p.RootPath); err == nil {
			used[key] = true
		}
	}
	var out []storageItem
	for _, s := range subdirItems(catSharedStore, storageBases.Stores()) {
		if used[filepath.Base(s.Path)] {
			continue
		}
		s.ModTime, s.Bytes = pipeline.CompilerCacheUsage(s.Path)
		s.Reclaim, s.LeaseDir = true, s.Path
		out = append(out, s)
	}
	return out
}

// compilerCacheItems marks reclaimable the caches whose repository is not a
// registered project that is still on disk.
func compilerCacheItems(projects []multirepo.ProjectEntry) []storageItem {
	base, err := storageBases.CompilerCache()
	if err != nil {
		return nil
	}
	live := map[string]bool{}
	for _, p := range projects {
		if fi, err := os.Stat(p.RootPath); err == nil && fi.IsDir() {
			live[pipeline.CompilerCacheKey(p.RootPath)] = true
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var items []storageItem
	for _, e := range entries {
		if !e.IsDir() || !pipeline.IsCompilerCacheKey(e.Name()) {
			continue
		}
		p := filepath.Join(base, e.Name())
		newest, size := pipeline.CompilerCacheUsage(p)
		items = append(items, storageItem{Category: catCompilerCache, Path: p, Bytes: size, ModTime: newest, Reclaim: !live[e.Name()]})
	}
	return items
}

func deadRegistryItems(projects []multirepo.ProjectEntry) []storageItem {
	var out []storageItem
	for _, p := range projects {
		if p.RootPath == "" {
			continue
		}
		if fi, err := os.Stat(p.RootPath); err == nil && fi.IsDir() {
			continue
		}
		it := storageItem{Category: catDeadRegistry, Path: p.RootPath, Reclaim: true, RegistryID: p.ID}
		if p.DBPath != "" {
			it.LeaseDir = filepath.Dir(p.DBPath)
			if fi, err := os.Stat(p.DBPath); err == nil {
				it.Bytes = fi.Size()
			}
		}
		for _, at := range []string{p.LastQueriedAt, p.LastIndexedAt} {
			if t, err := time.Parse(time.RFC3339, at); err == nil && t.After(it.ModTime) {
				it.ModTime = t
			}
		}
		out = append(out, it)
	}
	return out
}

// subdirItems is one item per directory directly under base.
func subdirItems(category, base string) []storageItem {
	if base == "" {
		return nil
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []storageItem
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(base, e.Name())
		out = append(out, storageItem{Category: category, Path: p, Bytes: dirSize(p), ModTime: info.ModTime()})
	}
	return out
}

// duCategory is one line of du.
type duCategory struct {
	Name        string `json:"name"`
	Entries     int    `json:"entries"`
	Bytes       int64  `json:"bytes"`
	Reclaimable int64  `json:"reclaimable_bytes"`
}

type duReport struct {
	Categories       []duCategory `json:"categories"`
	TotalBytes       int64        `json:"total_bytes"`
	ReclaimableBytes int64        `json:"reclaimable_bytes"`
	// UnusedStores are the shared stores no registered project on disk uses.
	// Their bytes are in the categories above and not in ReclaimableBytes:
	// gc removes them only with --stores.
	UnusedStores     int   `json:"unused_stores"`
	UnusedStoreBytes int64 `json:"unused_store_bytes"`
}

func summarizeStorage(items []storageItem) duReport {
	byName := map[string]*duCategory{}
	var rep duReport
	for _, name := range storageCategories {
		rep.Categories = append(rep.Categories, duCategory{Name: name})
	}
	for i := range rep.Categories {
		byName[rep.Categories[i].Name] = &rep.Categories[i]
	}
	for _, it := range items {
		c := byName[it.Category]
		c.Entries++
		c.Bytes += it.Bytes
		rep.TotalBytes += it.Bytes
		if it.Reclaim {
			c.Reclaimable += it.Bytes
			rep.ReclaimableBytes += it.Bytes
		}
	}
	return rep
}

func newDuCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "du",
		Short: "Show the disk space GraphLume uses outside the project indexes",
		Long: `Sizes, by category, of what GraphLume keeps on this machine besides each
project's .graphlume/ index: temporary directories, set-aside index copies,
the parse cache, compiler caches, the Go export cache (checked dependencies),
provisioned toolchains, the shared store, and registry entries whose project
directory is gone.

The "reclaimable" column is what gc would remove; run gc to see the items.
Shared stores that no registered project on disk uses are counted on a line
of their own: gc --stores lists them.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := os.UserHomeDir()
			rep := summarizeStorage(storageInventory(home, time.Now()))
			for _, s := range unusedStores(home) {
				rep.UnusedStores++
				rep.UnusedStoreBytes += s.Bytes
			}
			w := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(w, rep)
			}
			_, _ = fmt.Fprintf(w, "%-16s %8s %12s %12s\n", "CATEGORY", "ENTRIES", "SIZE", "RECLAIMABLE")
			for _, c := range rep.Categories {
				_, _ = fmt.Fprintf(w, "%-16s %8d %12s %12s\n", c.Name, c.Entries, humanBytes(c.Bytes), humanBytes(c.Reclaimable))
			}
			_, _ = fmt.Fprintf(w, "%-16s %8s %12s %12s\n", "total", "", humanBytes(rep.TotalBytes), humanBytes(rep.ReclaimableBytes))
			if rep.UnusedStores > 0 {
				_, _ = fmt.Fprintf(w, "\n%d %s (%s) used by no registered project on disk; gc --stores lists them.\n",
					rep.UnusedStores, plural(rep.UnusedStores, "shared store", "shared stores"), humanBytes(rep.UnusedStoreBytes))
			}
			return nil
		},
	}
}
