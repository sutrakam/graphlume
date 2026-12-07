package pipeline

import (
	"context"
	"testing"
)

// A file the diff found changed or new and that is deleted before the pass
// reads it is a deleted file, not a failed pass: the full walk drops such a
// file, and the rest of the change must still be applied.
func TestIncrementalTreatsAFileDeletedAfterTheDiffAsDeleted(t *testing.T) {
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			h := newHarness(t, map[string]string{
				"pkg/a.go": "package pkg\n\nfunc Gone() {}\n",
				"pkg/b.go": "package pkg\n\nfunc Caller() { Gone() }\n",
			})
			h.write("pkg/a.go", "package pkg\n\nfunc Gone() {}\n\nfunc Edited() {}\n")
			h.write("pkg/new.go", "package pkg\n\nfunc Fresh() {}\n")
			h.write("pkg/b.go", "package pkg\n\nfunc Caller() { Gone() }\n\nfunc Kept() {}\n")
			ctx := context.Background()
			changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
			if err != nil {
				t.Fatal(err)
			}
			h.remove("pkg/a.go")
			h.remove("pkg/new.go")

			stats, err := Incremental(ctx, h.reg, h.runID, h.walker, changes,
				IncrementalOptions{Resolve: true, Root: h.root, Engine: engine})
			if err != nil {
				t.Fatalf("a file deleted after the diff failed the pass: %v", err)
			}
			if stats.Deleted != 1 || stats.Modified != 1 || stats.Added != 0 {
				t.Errorf("stats: deleted %d modified %d added %d, want 1, 1, 0", stats.Deleted, stats.Modified, stats.Added)
			}
			paths := h.filePaths()
			if paths["pkg/a.go"] || paths["pkg/new.go"] {
				t.Errorf("a vanished file is still indexed: %v", paths)
			}
			names := h.symbolNames()
			if _, ok := names["Kept"]; !ok {
				t.Error("the rest of the change was not applied")
			}
			if _, ok := names["Gone"]; ok {
				t.Error("the vanished file's definitions are still indexed")
			}

			// The next pass finds nothing left to do.
			again := h.sync()
			if again.Added+again.Modified+again.Deleted != 0 {
				t.Errorf("the next pass still had work: %+v", again)
			}
		})
	}
}
