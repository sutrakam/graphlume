package parsecache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/extractver"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func blobOf(s string) [32]byte { return sha256.Sum256([]byte(s)) }

func sampleResult(name string) *parse.Result {
	return &parse.Result{
		Language: "go",
		Status:   parse.StatusPartial,
		Symbols: []model.Symbol{{
			Kind: model.KindFunction, Name: name, FQN: "pkg." + name,
			Range:     model.Range{Start: model.Position{Line: 3, Col: 1}, End: model.Position{Line: 9, Col: 2}},
			Signature: "func " + name + "(a int) error", Exported: true, ParamCount: 1,
			SigHash: 42, BodyHash: 43, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}},
		References: []parse.Reference{{
			Name: "Println", Kind: "reference.call", Receiver: "fmt", ReceiverKind: model.ReceiverName,
			ArgCount: 2, Value: model.Position{Line: 4, Col: 5}, Reassigns: true,
			Range: model.Range{Start: model.Position{Line: 5, Col: 2}, End: model.Position{Line: 5, Col: 20}},
		}},
		Imports:        []parse.Import{{Path: "fmt", Alias: "f", Range: model.Range{Start: model.Position{Line: 1, Col: 1}}}},
		Reason:         model.ParseReasonSyntaxErrors,
		ErrorNodes:     2,
		MissingTokens:  1,
		FirstErrorLine: 7,
		Qualifiers:     3,
		Err:            errors.New(string(model.ParseReasonSyntaxErrors) + ": 2 error nodes"),
	}
}

// sameResult compares two results field by field; Err is compared by text,
// which is all a cached result can keep of it.
func sameResult(t *testing.T, got, want *parse.Result) {
	t.Helper()
	if got == nil {
		t.Fatal("got nil result")
	}
	g, w := *got, *want
	ge, we := "", ""
	if g.Err != nil {
		ge = g.Err.Error()
	}
	if w.Err != nil {
		we = w.Err.Error()
	}
	if ge != we {
		t.Errorf("Err = %q, want %q", ge, we)
	}
	g.Err, w.Err = nil, nil
	if !reflect.DeepEqual(g, w) {
		t.Errorf("result differs:\n got %+v\nwant %+v", g, w)
	}
}

var testID = sha256.Sum256([]byte("test identity"))

func TestParseCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	want := sampleResult("Run")
	b := blobOf("package x\nfunc Run() {}\n")
	if _, ok := c.Get(b); ok {
		t.Fatal("empty cache answered")
	}
	if err := c.Put(b, want); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Get(b)
	if !ok {
		t.Fatal("Put then Get missed")
	}
	sameResult(t, got, want)

	// A second process (a fresh Cache) reads it from disk.
	c2, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	got, ok = c2.Get(b)
	if !ok {
		t.Fatal("reopened cache missed")
	}
	sameResult(t, got, want)

	// Another parser identity never sees it.
	c3, err := OpenIdentity(dir, sha256.Sum256([]byte("other identity")))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c3.Get(b); ok {
		t.Error("a cache with another parser identity answered")
	}

	// The files are where the layout says: packs and index.log.
	sub := filepath.Join(dir, hex.EncodeToString(testID[:]))
	if _, err := os.Stat(filepath.Join(sub, "index.log")); err != nil {
		t.Errorf("index.log: %v", err)
	}
	packs, _ := filepath.Glob(filepath.Join(sub, "pack-*"+packExt))
	if len(packs) != 1 {
		t.Errorf("packs = %v, want one", packs)
	}
}

func TestPackRollsOverAtLimit(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if c.packMax != 32<<20 {
		t.Errorf("default pack size = %d, want 32 MiB", c.packMax)
	}
	c.packMax = 2000
	for i := 0; i < 10; i++ {
		if err := c.Put(blobOf(fmt.Sprint(i)), sampleResult(fmt.Sprintf("F%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	packs, _ := filepath.Glob(filepath.Join(c.dir, "pack-*"+packExt))
	if len(packs) < 2 {
		t.Errorf("packs = %d, want a rollover past the limit", len(packs))
	}
	for i := 0; i < 10; i++ {
		got, ok := c.Get(blobOf(fmt.Sprint(i)))
		if !ok {
			t.Fatalf("blob %d missed", i)
		}
		sameResult(t, got, sampleResult(fmt.Sprintf("F%d", i)))
	}
}

func TestCorruptSectionIsMiss(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	a, b := blobOf("a"), blobOf("b")
	if err := c.Put(a, sampleResult("A")); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(b, sampleResult("B")); err != nil {
		t.Fatal(err)
	}
	packs, _ := filepath.Glob(filepath.Join(c.dir, "pack-*"+packExt))
	if len(packs) != 1 {
		t.Fatalf("packs = %v", packs)
	}
	data, err := os.ReadFile(packs[0])
	if err != nil {
		t.Fatal(err)
	}
	// Flip one byte inside a's section (the first one written).
	data[3] ^= 0xff
	if err := os.WriteFile(packs[0], data, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := fresh.Get(a); ok {
		t.Errorf("corrupt section answered: %+v", r)
	}
	if got, ok := fresh.Get(b); !ok {
		t.Error("the intact section next to a corrupt one missed")
	} else {
		sameResult(t, got, sampleResult("B"))
	}

	// A pack cut short (a torn write) is a miss too, never an error or a
	// short result.
	if err := os.Truncate(packs[0], int64(len(data)-5)); err != nil {
		t.Fatal(err)
	}
	if _, ok := fresh.Get(b); ok {
		t.Error("a section past the end of a truncated pack answered")
	}

	// An unreadable index.log is an empty cache, not a failure.
	if err := os.WriteFile(filepath.Join(c.dir, "index.log"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatalf("open with a broken index: %v", err)
	}
	if _, ok := broken.Get(a); ok {
		t.Error("broken index answered")
	}
	if err := broken.Put(a, sampleResult("A")); err != nil {
		t.Fatalf("put over a broken index: %v", err)
	}
	if got, ok := broken.Get(a); !ok {
		t.Error("put over a broken index then get missed")
	} else {
		sameResult(t, got, sampleResult("A"))
	}
}

func TestConcurrentCacheWritersNeverCorrupt(t *testing.T) {
	dir := t.TempDir()
	const writers, each = 6, 25
	// A writer that crashed mid-append left bytes no index names.
	first, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Put(blobOf("seed"), sampleResult("Seed")); err != nil {
		t.Fatal(err)
	}
	packs, _ := filepath.Glob(filepath.Join(first.dir, "pack-*"+packExt))
	f, err := os.OpenFile(packs[0], os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("torn half-written section")); err != nil {
		t.Fatal(err)
	}
	f.Close()

	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			// Each writer is its own Cache, as two worktrees' processes are.
			c, err := OpenIdentity(dir, testID)
			if err != nil {
				errs <- err
				return
			}
			c.packMax = 4096
			for i := 0; i < each; i++ {
				// Half the blobs are shared by every writer, half are its own.
				key := fmt.Sprintf("w%d-%d", w, i)
				if i%2 == 0 {
					key = fmt.Sprintf("shared-%d", i)
				}
				if err := c.Put(blobOf(key), sampleResult("F"+strings.ReplaceAll(key, "-", "_"))); err != nil {
					errs <- err
					return
				}
				if got, ok := c.Get(blobOf(key)); !ok || got.Symbols[0].Name != "F"+strings.ReplaceAll(key, "-", "_") {
					errs <- fmt.Errorf("writer %d: own put of %s not read back", w, key)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	check := func(key string) {
		got, ok := c.Get(blobOf(key))
		if !ok {
			t.Errorf("%s missed after concurrent writes", key)
			return
		}
		sameResult(t, got, sampleResult("F"+strings.ReplaceAll(key, "-", "_")))
	}
	for w := 0; w < writers; w++ {
		for i := 0; i < each; i++ {
			if i%2 == 0 {
				check(fmt.Sprintf("shared-%d", i))
			} else {
				check(fmt.Sprintf("w%d-%d", w, i))
			}
		}
	}
	if got, ok := c.Get(blobOf("seed")); !ok {
		t.Error("the entry before the torn bytes missed")
	} else {
		sameResult(t, got, sampleResult("Seed"))
	}
}

func TestOldIndexStillAnswers(t *testing.T) {
	dir := t.TempDir()
	writer, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	writer.packMax = 2000
	old := blobOf("old")
	if err := writer.Put(old, sampleResult("Old")); err != nil {
		t.Fatal(err)
	}
	// The reader loads the index as it is now.
	reader, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	// The writer appends more, past a pack rollover, and to index.log.
	for i := 0; i < 8; i++ {
		if err := writer.Put(blobOf(fmt.Sprint("new", i)), sampleResult(fmt.Sprintf("New%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	// The reader's older index still answers: packs are append-only, so a
	// range it holds never moves.
	got, ok := reader.Get(old)
	if !ok {
		t.Fatal("old index stopped answering after another writer appended")
	}
	sameResult(t, got, sampleResult("Old"))
	// And an entry its index has not seen yet is found by re-reading
	// index.log, not reported missing for good.
	got, ok = reader.Get(blobOf("new7"))
	if !ok {
		t.Fatal("entry written after the reader opened missed")
	}
	sameResult(t, got, sampleResult("New7"))
}

func TestIdentityChangesWhenExtractorChanges(t *testing.T) {
	base := identityOf("extractor sources A", "purego")
	if identityOf("extractor sources A", "purego") != base {
		t.Fatal("identity is not a pure function of its inputs")
	}
	if identityOf("extractor sources B", "purego") == base {
		t.Error("identity did not change with the extractor")
	}
	if identityOf("extractor sources A", "cgo") == base {
		t.Error("identity did not change with the parser runtime")
	}
	if Identity() != Identity() {
		t.Error("Identity is not stable within a build")
	}

	if testing.Short() {
		t.Skip("builds the identity command twice")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	run := func(tags ...string) string {
		t.Helper()
		args := []string{"run"}
		if len(tags) > 0 {
			args = append(args, "-tags", strings.Join(tags, ","))
		}
		args = append(args, "./testdata/identity")
		cmd := exec.Command(goBin, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	now := Identity()
	plain := run()
	if plain != hex.EncodeToString(now[:]) {
		t.Errorf("a separate build of the same sources computed %s, this one %x: the identity must not depend on the binary", plain, now)
	}
	// The probe tag stands for an extractor change: it alters what
	// internal/extractver reports as the build's extractor identity.
	probed := run(extractver.ProbeTag)
	if probed == plain {
		t.Error("a build whose extractor changed kept the same identity")
	}
}

// TestStagedResultsAreWrittenOnFlush: a staged result is encoded when staged
// (a later change to it is not what is cached) and answers after Flush, from
// this Cache and from another one over the same directory.
func TestStagedResultsAreWrittenOnFlush(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	r := sampleResult("Staged")
	want := sampleResult("Staged")
	if err := c.Stage(blobOf("staged"), r); err != nil {
		t.Fatal(err)
	}
	r.Symbols[0].Name = "ChangedAfterStage"
	if _, ok := c.Get(blobOf("staged")); ok {
		t.Fatal("a staged result answered before Flush")
	}
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Get(blobOf("staged"))
	if !ok {
		t.Fatal("miss after Flush")
	}
	sameResult(t, got, want)

	other, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := other.Get(blobOf("staged")); !ok {
		t.Error("another cache over the directory misses after Flush")
	}
}

// TestHasSeesOtherWriters: Has answers for an entry this Cache wrote and for
// one another Cache on the same directory wrote since, and not for a blob
// never written.
func TestHasSeesOtherWriters(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := blobOf("package x\n"), blobOf("package y\n")
	if c.Has(mine) {
		t.Fatal("empty cache has an entry")
	}
	if err := c.Put(mine, sampleResult("Mine")); err != nil {
		t.Fatal(err)
	}
	other, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Put(theirs, sampleResult("Theirs")); err != nil {
		t.Fatal(err)
	}
	if !c.Has(mine) || !c.Has(theirs) {
		t.Errorf("Has(mine) = %v, Has(theirs) = %v, want both", c.Has(mine), c.Has(theirs))
	}
	if c.Has(blobOf("package z\n")) {
		t.Error("Has answered for a blob never written")
	}
}
