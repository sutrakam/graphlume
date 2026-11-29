package infer

import (
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestTypeInAPackageIsChosenByPathNotByID: a Go package declares FileLock
// twice, once per build-tagged file, each with its Unlock. A call on a value
// stated to be `fs.FileLock` binds to the first declaration by file path,
// whichever of them the index happened to number first. The ids follow the
// order files are written in, and the choice used to follow the ids: the
// same call was bound to flock_unix.go in one run and flock_windows.go in the
// next.
func TestTypeInAPackageIsChosenByPathNotByID(t *testing.T) {
	for _, windowsFirst := range []bool{false, true} {
		unix, windows := int64(1), int64(3)
		if windowsFirst {
			unix, windows = 3, 1
		}
		entries := []registry.SymbolIndexEntry{
			def(unix, "class", "fs/flock_unix.go", "FileLock", 10+unix),
			def(unix+1, "method", "fs/flock_unix.go", "FileLock.Unlock", 10+unix),
			def(windows, "class", "fs/flock_windows.go", "FileLock", 10+windows),
			def(windows+1, "method", "fs/flock_windows.go", "FileLock.Unlock", 10+windows),
		}
		// In id order, as the registry hands candidates over.
		sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
		idx := index(entries...)
		layout := NewLayout([]string{"go.mod", "fs/flock_unix.go", "fs/flock_windows.go", "cli/edit.go"}, nil)
		r := New(idx, Options{Layout: layout})
		edges, _, _ := resolveOne(t, r, registry.FileRefs{
			FileID: 20, Path: "cli/edit.go", Language: "go",
			Imports: []registry.Import{{Path: "github.com/acme/app/fs"}},
			Symbols: within(99, "cli/edit.go", "drain"),
			Refs:    []registry.Reference{callRef(1, "Unlock", model.ReceiverType, "fs.FileLock", 5)},
		})
		got := edgesByLine(edges)
		if got[5].dst != unix+1 {
			t.Errorf("numbered windows first = %v: fs.FileLock.Unlock() bound to %d, want flock_unix.go's Unlock (%d): %+v",
				windowsFirst, got[5].dst, unix+1, edges)
		}
	}
}
