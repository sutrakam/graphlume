package parse

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// TestReleasedTreesLeaveResultsUnchanged: every syntax tree is released once
// its last reader is done (generic.go, cmacro.go, sfc.go), which hands its
// arena back to the library's pool for the next parse to reuse. A fact still
// pointing into a released tree would read whatever the next parse wrote
// there, so the language fixtures (masked C and C#, Vue components, every
// grammar with one) are parsed once alone and then again, many times over,
// from concurrent goroutines that keep recycling each other's arenas. Each
// reading must be the first one, field for field.
func TestReleasedTreesLeaveResultsUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("parses every language fixture several times")
	}
	root := filepath.Join("..", "..", "fixtures", "langs")
	reg := NewRegistry()
	type file struct {
		path string
		src  []byte
		p    Parser
	}
	var files []file
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := filepath.Ext(path); ext == ".tsv" || ext == ".md" {
			return nil
		}
		p := reg.ForFile(path)
		if p == nil {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, file{path, src, p})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 50 {
		t.Fatalf("only %d fixtures found under %s", len(files), root)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })

	digest := func(f file) string {
		res, err := f.p.Parse(context.Background(), f.path, f.src)
		if err != nil {
			return "error: " + err.Error()
		}
		msg := ""
		if res.Err != nil {
			msg = res.Err.Error()
		}
		r := *res
		r.Err = nil
		b, err := json.Marshal(r)
		if err != nil {
			t.Errorf("%s: %v", f.path, err)
		}
		return string(b) + "\nerr: " + msg
	}

	want := make([]string, len(files))
	for i, f := range files {
		want[i] = digest(f)
	}

	const rounds = 3
	workers := max(2, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var diffs []string
	for w := range workers {
		wg.Go(func() {
			for r := range rounds {
				// Each worker walks the files from a different place, so
				// different languages are parsed side by side every round.
				for k := range files {
					i := (k + w*7 + r*13) % len(files)
					if got := digest(files[i]); got != want[i] {
						mu.Lock()
						diffs = append(diffs, files[i].path)
						mu.Unlock()
					}
				}
			}
		})
	}
	wg.Wait()
	if len(diffs) > 0 {
		sort.Strings(diffs)
		t.Errorf("%d readings differ from the file's first reading after trees were released and reused: %s",
			len(diffs), strings.Join(diffs[:min(len(diffs), 20)], ", "))
	}
}
