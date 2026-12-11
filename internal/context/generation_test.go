package context

import (
	stdctx "context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// editor makes random in-place edits to a committed run, as watch and the
// git hooks do, through the registry's own writes.
type editor struct {
	t   *testing.T
	reg *registry.Registry
	run int64
	r   *rand.Rand
	n   int
}

func (e *editor) files() []model.File {
	e.t.Helper()
	files, err := e.reg.Files(stdctx.Background(), e.run)
	if err != nil {
		e.t.Fatal(err)
	}
	return files
}

func (e *editor) symbolsOf(fileID int64) []model.Symbol {
	e.t.Helper()
	syms, err := e.reg.SymbolsInFiles(stdctx.Background(), e.run, []int64{fileID})
	if err != nil {
		e.t.Fatal(err)
	}
	return syms
}

// edit makes one random edit and reports what it did.
func (e *editor) edit() string {
	e.t.Helper()
	ctx := stdctx.Background()
	e.n++
	files := e.files()
	f := files[e.r.IntN(len(files))]
	switch op := e.r.IntN(4); {
	case op == 0 && len(files) > 3:
		if err := e.reg.DeleteFile(ctx, e.run, f.Path, registry.AllowCommittedRun()); err != nil {
			e.t.Fatal(err)
		}
		return "delete " + f.Path
	case op == 1:
		path := fmt.Sprintf("svc/added%d.go", e.n)
		nf := model.File{Path: path, Language: "go", ContentHash: fmt.Sprintf("h%d", e.n), ParseStatus: "ok", ModTimeUnix: int64(e.n)}
		syms := []model.Symbol{
			{ID: -1, Kind: model.KindClass, Name: fmt.Sprintf("Added%dService", e.n), FQN: path + ":S",
				Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 20}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
			{ID: -2, Kind: model.KindMethod, Name: fmt.Sprintf("handlePayment%d", e.n), FQN: path + ":S.m",
				Range: model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 6}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
		}
		if err := e.reg.ReplaceFile(ctx, e.run, &nf, syms, nil, registry.AllowCommittedRun()); err != nil {
			e.t.Fatal(err)
		}
		return "add " + path
	default:
		// Rewrite a file in place: rename a symbol, keep the rest, add one.
		old := e.symbolsOf(f.ID)
		syms := make([]model.Symbol, 0, len(old)+1)
		for i, s := range old {
			s.ID = int64(-(i + 1))
			if i == 0 {
				s.Name += "Renamed"
			}
			syms = append(syms, s)
		}
		syms = append(syms, model.Symbol{ID: int64(-(len(old) + 1)), Kind: model.KindFunction,
			Name: fmt.Sprintf("extra%d", e.n), FQN: fmt.Sprintf("%s:extra%d", f.Path, e.n),
			Range: model.Range{Start: model.Position{Line: 900 + e.n}, End: model.Position{Line: 901 + e.n}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		nf := f
		nf.ContentHash = fmt.Sprintf("%s-%d", f.ContentHash, e.n)
		opts := []registry.ReplaceOption{registry.AllowCommittedRun()}
		if op == 2 {
			opts = append(opts, registry.WithStableIdentity())
		}
		if err := e.reg.ReplaceFile(ctx, e.run, &nf, syms, nil, opts...); err != nil {
			e.t.Fatal(err)
		}
		return "rewrite " + f.Path
	}
}

func sameCatalogue(t *testing.T, step string, got, want *catalogue) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	for _, f := range []string{"files", "symbols", "order", "unitOf", "unitsByFile", "byName", "testFiles",
		"topLevel", "nameTokens", "stemTokens", "testsBySubject", "minMod", "maxMod"} {
		g := reflect.ValueOf(got).Elem().FieldByName(f)
		w := reflect.ValueOf(want).Elem().FieldByName(f)
		if !reflect.DeepEqual(g.Interface(), w.Interface()) {
			t.Fatalf("after %s: the patched catalogue's %s differs from a clean rebuild", step, f)
		}
	}
	t.Fatalf("after %s: the patched catalogue differs from a clean rebuild", step)
}

// TestCatalogueGenerationMatchesRebuild: after each of many random in-place
// edits, with and without MarkMutated, the catalogue the cache serves is the
// one a clean rebuild reads, and it was patched from the one before rather
// than read whole.
func TestCatalogueGenerationMatchesRebuild(t *testing.T) {
	ctx := stdctx.Background()
	reg, _, run := paymentFixture(t)
	cache := &catalogueCache{}
	if _, err := cache.get(ctx, reg, run); err != nil {
		t.Fatal(err)
	}
	ed := &editor{t: t, reg: reg, run: run, r: rand.New(rand.NewPCG(7, 11))}
	patched := 0
	for i := 0; i < 30; i++ {
		step := ed.edit()
		if ed.r.IntN(2) == 0 {
			reg.MarkMutated(ctx, run)
		}
		got, err := cache.get(ctx, reg, run)
		if err != nil {
			t.Fatal(err)
		}
		want, err := loadCatalogue(ctx, reg, run)
		if err != nil {
			t.Fatal(err)
		}
		sameCatalogue(t, step, got, want)
		if g := cache.current(); g != nil && g.Patched {
			patched++
		}
	}
	if patched < 20 {
		t.Errorf("%d of 30 generations were patched; the cache reads the run whole after an edit", patched)
	}
}

// TestMissedMarkMutatedStillInvalidates: a writer that renames a symbol in
// place and never moves mutation_seq leaves every count of the run as it
// was; the write count of the fingerprint still moves, and the catalogue the
// cache serves names the symbol by its new name.
func TestMissedMarkMutatedStillInvalidates(t *testing.T) {
	ctx := stdctx.Background()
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
	syms := []model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "ChargeCard", FQN: "pay.go:ChargeCard",
		Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	if err := reg.ReplaceFile(ctx, run.ID, &model.File{Path: "pay.go", Language: "go", ContentHash: "h1"}, syms, nil); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cache := &catalogueCache{}
	before, err := cache.get(ctx, reg, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fp0, _ := reg.CatalogueFingerprint(ctx, run.ID)

	if _, err := db.Writer().ExecContext(ctx, `UPDATE symbols SET name = 'QuietlyRenamed' WHERE id = ?`, syms[0].ID); err != nil {
		t.Fatal(err)
	}
	fp1, _ := reg.CatalogueFingerprint(ctx, run.ID)
	if fp1.MutationSeq != fp0.MutationSeq || fp1.Symbols != fp0.Symbols || fp1.MaxSymbolID != fp0.MaxSymbolID ||
		fp1.Files != fp0.Files || fp1.MaxFileID != fp0.MaxFileID {
		t.Fatalf("the rename moved more than the write count (%+v to %+v)", fp0, fp1)
	}

	after, err := cache.get(ctx, reg, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Fatal("STALE: a rename without MarkMutated was served from the catalogue built before it")
	}
	if len(after.byName["quietlyrenamed"]) != 1 || len(after.byName["chargecard"]) != 0 {
		t.Error("the catalogue served after the rename does not name the symbol by its new name")
	}
}

// blockingReg holds a catalogue patch until released.
type blockingReg struct {
	*registry.Registry
	armed   bool
	entered chan struct{}
	release chan struct{}
}

func (b *blockingReg) SymbolsInFiles(ctx stdctx.Context, run int64, files []int64) ([]model.Symbol, error) {
	if b.armed {
		b.armed = false
		close(b.entered)
		<-b.release
	}
	return b.Registry.SymbolsInFiles(ctx, run, files)
}

// TestReaderKeepsOldGenerationDuringPatch: while the next catalogue is being
// patched, another reader is answered at once from the published one, and
// once the patch is complete every reader gets the new one.
func TestReaderKeepsOldGenerationDuringPatch(t *testing.T) {
	ctx := stdctx.Background()
	base, _, run := paymentFixture(t)
	reg := &blockingReg{Registry: base, entered: make(chan struct{}), release: make(chan struct{})}
	cache := &catalogueCache{}
	old, err := cache.get(ctx, reg, run)
	if err != nil {
		t.Fatal(err)
	}

	(&editor{t: t, reg: base, run: run, r: rand.New(rand.NewPCG(1, 2)), n: 1}).edit()
	base.MarkMutated(ctx, run)
	reg.armed = true

	builder := make(chan *catalogue, 1)
	go func() {
		c, err := cache.get(ctx, reg, run)
		if err != nil {
			t.Error(err)
		}
		builder <- c
	}()
	select {
	case <-reg.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the edit did not start a patch")
	}

	rctx, cancel := stdctx.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	during, err := cache.get(rctx, reg, run)
	if err != nil {
		t.Fatalf("a reader during the patch: %v", err)
	}
	if during != old {
		t.Error("a reader during the patch was not answered from the published generation")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("a reader during the patch waited for it")
	}

	close(reg.release)
	fresh := <-builder
	if fresh == old || fresh == nil {
		t.Fatal("the patch did not publish a new generation")
	}
	after, err := cache.get(ctx, reg, run)
	if err != nil {
		t.Fatal(err)
	}
	if after != fresh {
		t.Error("after the patch a reader was not answered from the new generation")
	}
}

// rebuildingReg makes the semantic index's next generation a whole read
// (as when the change log was pruned), blocked until release.
type rebuildingReg struct {
	*registry.Registry
	armed   bool
	entered chan struct{}
	release chan struct{}
}

func (b *rebuildingReg) ChangedFilesSince(ctx stdctx.Context, run, since int64) ([]int64, bool, error) {
	if b.armed {
		return nil, false, nil
	}
	return b.Registry.ChangedFilesSince(ctx, run, since)
}

func (b *rebuildingReg) EmbeddingSignsInFiles(ctx stdctx.Context, run int64, files []int64) ([]registry.SignRow, error) {
	if b.armed && files == nil {
		select {
		case <-b.entered:
		default:
			close(b.entered)
		}
		<-b.release
	}
	return b.Registry.EmbeddingSignsInFiles(ctx, run, files)
}

// TestSemanticReaderKeepsOldGenerationDuringRebuild: while the next sign-bit
// matrix is read whole, another reader is answered at once from the
// published one, a reader that gives up does not abandon the read, and the
// new generation is published only with its matrix built.
func TestSemanticReaderKeepsOldGenerationDuringRebuild(t *testing.T) {
	ctx := stdctx.Background()
	base, _, run, m := embeddedFixture(t)
	reg := &rebuildingReg{Registry: base, entered: make(chan struct{}), release: make(chan struct{})}
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	old, err := idx.signs(ctx, run, false)
	if err != nil {
		t.Fatal(err)
	}

	writeRandomVectors(t, base, run, rand.New(rand.NewPCG(7, 9)))
	base.MarkMutated(ctx, run)
	reg.armed = true

	gctx, giveUp := stdctx.WithCancel(ctx)
	quitter := make(chan error, 1)
	go func() {
		_, err := idx.signs(gctx, run, false)
		quitter <- err
	}()
	select {
	case <-reg.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the change did not start a rebuild")
	}
	var once sync.Once
	unblock := func() { once.Do(func() { close(reg.release) }) }
	defer unblock()
	giveUp()
	select {
	case err := <-quitter:
		if err == nil {
			t.Error("a reader that gave up was answered")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a reader that gave up kept waiting for the rebuild")
	}
	if g := idx.current(); g == nil || g.Value.code == nil || g.Value.code.m != old {
		t.Fatal("a generation without its matrix was published before the rebuild completed")
	}

	rctx, cancel := stdctx.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	during, err := idx.signs(rctx, run, false)
	if err != nil {
		t.Fatalf("a reader during the rebuild: %v", err)
	}
	if during != old {
		t.Error("a reader during the rebuild was not answered from the published generation")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("a reader during the rebuild waited for it")
	}

	unblock()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if g := idx.current(); g != nil && g.Value.code != nil && g.Value.code.m != old {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the abandoned rebuild was not published")
		}
		time.Sleep(10 * time.Millisecond)
	}
	after, err := idx.signs(ctx, run, false)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewSemanticIndex(base, m, "sha-tiny").signs(ctx, run, false)
	if err != nil {
		t.Fatal(err)
	}
	if after == old || !slices.Equal(matrixRows(after), matrixRows(want)) {
		t.Error("after the rebuild a reader was not answered from the new matrix")
	}
}

// matrixRows lists a sign-bit matrix's rows in id order.
func matrixRows(m *semantic.BitMatrix) []string {
	out := make([]string, 0, m.Len())
	for i := 0; i < m.Len(); i++ {
		out = append(out, fmt.Sprintf("%d:%x", m.ID(i), m.Row(i)))
	}
	slices.Sort(out)
	return out
}

// TestSemanticGenerationMatchesRebuild: after random edits to the symbols
// and to the vectors (written without moving the meta generation, as a
// forgetful writer would), the sign bits the index answers from are those a
// fresh index reads, and they were patched from the ones before.
func TestSemanticGenerationMatchesRebuild(t *testing.T) {
	ctx := stdctx.Background()
	reg, _, run, m := embeddedFixture(t)
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	for _, tests := range []bool{false, true} {
		if _, err := idx.signs(ctx, run, tests); err != nil {
			t.Fatal(err)
		}
	}
	ed := &editor{t: t, reg: reg, run: run, r: rand.New(rand.NewPCG(3, 5))}
	patched := 0
	for i := 0; i < 30; i++ {
		var step string
		if ed.r.IntN(2) == 0 {
			step = ed.edit()
		} else {
			step = writeRandomVectors(t, reg, run, ed.r)
		}
		if ed.r.IntN(2) == 0 {
			reg.MarkMutated(ctx, run)
		}
		for _, tests := range []bool{false, true} {
			got, err := idx.signs(ctx, run, tests)
			if err != nil {
				t.Fatal(err)
			}
			want, err := NewSemanticIndex(reg, m, "sha-tiny").signs(ctx, run, tests)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(matrixRows(got), matrixRows(want)) {
				t.Fatalf("after %s (tests %v): the patched sign bits differ from a fresh read", step, tests)
			}
		}
		if g := idx.current(); g != nil && g.Patched {
			patched++
		}
	}
	if patched < 20 {
		t.Errorf("%d of 30 generations were patched; the index reads every vector after an edit", patched)
	}
}

// writeRandomVectors writes, rewrites or deletes a few vectors.
func writeRandomVectors(t *testing.T, reg *registry.Registry, run int64, r *rand.Rand) string {
	t.Helper()
	ctx := stdctx.Background()
	syms, err := reg.Symbols(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := reg.BeginEmbeddings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var did []string
	for i := 0; i < 3; i++ {
		s := syms[r.IntN(len(syms))]
		if r.IntN(3) == 0 {
			if err := tx.Delete(ctx, s.ID); err != nil {
				t.Fatal(err)
			}
			did = append(did, fmt.Sprintf("drop %d", s.ID))
			continue
		}
		q := make([]byte, 16)
		for j := range q {
			q[j] = byte(r.IntN(256))
		}
		bits := []byte{byte(r.IntN(256)), byte(r.IntN(256))}
		if err := tx.Put(ctx, registry.StoredEmbedding{SymbolID: s.ID, TextHash: make([]byte, 32), Scale: 1, Q: q, Bits: bits}); err != nil {
			t.Fatal(err)
		}
		did = append(did, fmt.Sprintf("put %d", s.ID))
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(did, ", ")
}
