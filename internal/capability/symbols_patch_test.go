package capability

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// countingRegistry is the real registry, counting how the symbol table is
// read: whole, or the changed files only.
type countingRegistry struct {
	*registry.Registry
	whole, files atomic.Int64
}

func (c *countingRegistry) LoadSymbolIndex(ctx context.Context, runID int64) (map[string][]registry.SymbolIndexEntry, error) {
	c.whole.Add(1)
	return c.Registry.LoadSymbolIndex(ctx, runID)
}

func (c *countingRegistry) LoadSymbolIndexFiles(ctx context.Context, runID int64, ids []int64) (map[string][]registry.SymbolIndexEntry, error) {
	c.files.Add(1)
	return c.Registry.LoadSymbolIndexFiles(ctx, runID, ids)
}

func sym(id int64, kind model.EntityKind, name, fqn string, line int) model.Symbol {
	return model.Symbol{ID: id, Kind: kind, Name: name, FQN: fqn,
		Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 2}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
}

// patchFixture is a committed run of forty files in four directories, three
// symbols each, with one name and one qualified name that several files
// share.
func patchFixture(t *testing.T) (*countingRegistry, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		path := fmt.Sprintf("pkg%d/file%d.go", i%4, i)
		syms := []model.Symbol{
			sym(-1, model.KindFunction, fmt.Sprintf("Do%d", i), fmt.Sprintf("%s:Do%d", path, i), 1),
			sym(-2, model.KindFunction, "Close", path+":Close", 10),
			// The same qualified name in every tenth file: a duplicate the
			// schema allows.
			sym(-3, model.KindClass, "Shared", fmt.Sprintf("dup%d.Shared", i%10), 20),
		}
		if err := reg.ReplaceFile(ctx, run.ID, &model.File{Path: path, Language: "go", ContentHash: fmt.Sprintf("h%d", i), ParseStatus: "ok"}, syms, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return &countingRegistry{Registry: reg}, run.ID
}

// editRun makes one random in-place edit, as watch and the git hooks do.
func editRun(t *testing.T, reg *registry.Registry, run int64, r *rand.Rand, n int) string {
	t.Helper()
	ctx := context.Background()
	files, err := reg.Files(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	f := files[r.IntN(len(files))]
	switch op := r.IntN(4); {
	case op == 0 && len(files) > 5:
		if err := reg.DeleteFile(ctx, run, f.Path, registry.AllowCommittedRun()); err != nil {
			t.Fatal(err)
		}
		return "delete " + f.Path
	case op == 1:
		path := fmt.Sprintf("new%d/added%d.go", n%2, n)
		nf := model.File{Path: path, Language: "go", ContentHash: fmt.Sprintf("n%d", n), ParseStatus: "ok"}
		syms := []model.Symbol{
			sym(-1, model.KindFunction, fmt.Sprintf("Added%d", n), fmt.Sprintf("%s:Added%d", path, n), 1),
			sym(-2, model.KindFunction, "Close", path+":Close", 5),
			sym(-3, model.KindClass, "Shared", fmt.Sprintf("dup%d.Shared", n%10), 9),
		}
		if err := reg.ReplaceFile(ctx, run, &nf, syms, nil, registry.AllowCommittedRun()); err != nil {
			t.Fatal(err)
		}
		return "add " + path
	default:
		old, err := reg.SymbolsInFiles(ctx, run, []int64{f.ID})
		if err != nil {
			t.Fatal(err)
		}
		syms := make([]model.Symbol, 0, len(old)+1)
		for i, s := range old {
			s.ID = int64(-(i + 1))
			if i == 0 {
				s.Name += "Renamed"
			}
			// Sometimes the file's last symbol is dropped.
			if i == len(old)-1 && len(old) > 1 && r.IntN(3) == 0 {
				continue
			}
			syms = append(syms, s)
		}
		syms = append(syms, sym(int64(-(len(old)+1)), model.KindFunction, fmt.Sprintf("extra%d", n), fmt.Sprintf("%s:extra%d", f.Path, n), 900+n))
		nf := f
		nf.ContentHash = fmt.Sprintf("%s-%d", f.ContentHash, n)
		opts := []registry.ReplaceOption{registry.AllowCommittedRun()}
		if op == 2 {
			opts = append(opts, registry.WithStableIdentity())
		}
		if err := reg.ReplaceFile(ctx, run, &nf, syms, nil, opts...); err != nil {
			t.Fatal(err)
		}
		return "rewrite " + f.Path
	}
}

func sameSymbolIndex(t *testing.T, step string, got, want *SymbolIndex) {
	t.Helper()
	for _, f := range []string{"byID", "byFQN", "byName", "byDir", "byFile", "names", "definitions"} {
		g := reflect.ValueOf(got).Elem().FieldByName(f)
		w := reflect.ValueOf(want).Elem().FieldByName(f)
		if !reflect.DeepEqual(fmt.Sprint(g), fmt.Sprint(w)) {
			t.Fatalf("after %s: the patched symbol index's %s differs from a fresh load\n got %v\nwant %v", step, f, g, w)
		}
	}
}

// After an in-place write to one file, the symbol table the next call
// answers from is the one a fresh load builds, and it was made by reading
// that file's symbols, not every symbol of the run again.
func TestSymbolIndexFollowsAWriteWithoutReadingTheRunAgain(t *testing.T) {
	ctx := context.Background()
	reg, run := patchFixture(t)
	deps := NewDeps(reg, fakeGraph{})
	deps.Freshen("0")
	if _, err := deps.SymbolIndex(ctx, run); err != nil {
		t.Fatal(err)
	}
	if got := reg.whole.Load(); got != 1 {
		t.Fatalf("%d whole loads for the first call, want 1", got)
	}
	r := rand.New(rand.NewPCG(3, 5))
	const edits = 40
	for i := 1; i <= edits; i++ {
		step := editRun(t, reg.Registry, run, r, i)
		if r.IntN(2) == 0 {
			reg.MarkMutated(ctx, run)
		}
		deps.Freshen(fmt.Sprint(i))
		got, err := deps.SymbolIndex(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		byName, err := reg.Registry.LoadSymbolIndex(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		sameSymbolIndex(t, fmt.Sprintf("edit %d (%s)", i, step), got, buildSymbolIndex(run, byName))
		// Twice under one stamp is one table.
		if again, _ := deps.SymbolIndex(ctx, run); again != got {
			t.Fatalf("after edit %d: a second call under the same stamp built another table", i)
		}
	}
	if got := reg.whole.Load(); got != 1 {
		t.Errorf("the run's symbols were read whole %d times across %d single-file writes, want once (the first call)", got, edits)
	}
	if got := reg.files.Load(); got != edits {
		t.Errorf("%d reads of the changed files' symbols across %d writes", got, edits)
	}
}

// A stamp that moves with no symbol or file written (references resolved,
// a vector stored) keeps the table: nothing is read.
func TestSymbolIndexIsKeptWhenNoSymbolChanged(t *testing.T) {
	ctx := context.Background()
	reg, run := patchFixture(t)
	deps := NewDeps(reg, fakeGraph{})
	deps.Freshen("0")
	if _, err := deps.SymbolIndex(ctx, run); err != nil {
		t.Fatal(err)
	}
	reg.MarkMutated(ctx, run)
	deps.Freshen("1")
	idx, err := deps.SymbolIndex(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if reg.whole.Load() != 1 || reg.files.Load() != 0 {
		t.Fatalf("%d whole loads and %d file reads after a change that wrote no symbol, want 1 and 0", reg.whole.Load(), reg.files.Load())
	}
	if s, ok := idx.ByFQN("pkg1/file1.go:Do1"); !ok || s.Name != "Do1" {
		t.Fatalf("the kept table lost a symbol: %+v %v", s, ok)
	}
}

// A write the change log cannot name (made behind the registry's back, with
// the triggers off the picture: a row count that no longer matches) is never
// answered from a patched table: the run is read whole.
func TestSymbolIndexIsReadWholeWhenThePatchDoesNotAddUp(t *testing.T) {
	ctx := context.Background()
	reg, run := patchFixture(t)
	deps := NewDeps(reg, fakeGraph{})
	deps.Freshen("0")
	base, err := deps.SymbolIndex(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	// The held table is made to disagree with the run, as it would after a
	// write nothing recorded.
	short := *base
	short.byID = map[int64]Symbol{}
	deps.cache.mu.Lock()
	deps.cache.idx = &short
	deps.cache.mu.Unlock()
	reg.MarkMutated(ctx, run)
	deps.Freshen("1")
	idx, err := deps.SymbolIndex(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if reg.whole.Load() != 2 {
		t.Fatalf("%d whole loads, want 2: a table that does not hold the run's symbols was served", reg.whole.Load())
	}
	if idx.Len() != base.Len() {
		t.Fatalf("%d symbols after the reload, want %d", idx.Len(), base.Len())
	}
}

// A registry that keeps no change log is read whole after every change, as
// before.
func TestSymbolIndexWithoutAChangeLogReloads(t *testing.T) {
	deps, reg := fakeDeps()
	ctx := context.Background()
	deps.Freshen("a")
	if _, err := deps.SymbolIndex(ctx, 3); err != nil {
		t.Fatal(err)
	}
	deps.Freshen("b")
	if _, err := deps.SymbolIndex(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if got := reg.loadCount(); got != 2 {
		t.Fatalf("%d loads, want 2", got)
	}
}
