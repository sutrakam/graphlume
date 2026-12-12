package parsecache

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
)

func logSize(t *testing.T, c *Cache) int64 {
	t.Helper()
	fi, err := os.Stat(filepath.Join(c.dir, indexName))
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// A flush appends the entries it adds to the index; it never rewrites the
// entries already there, so a cold build of a large repository writes the
// index once, not once a flush.
func TestFlushAppendsToIndexWithoutRewritingIt(t *testing.T) {
	c, err := OpenIdentity(t.TempDir(), testID)
	if err != nil {
		t.Fatal(err)
	}
	many := map[[32]byte]*parse.Result{}
	for i := 0; i < 400; i++ {
		many[blobOf(fmt.Sprint("bulk", i))] = sampleResult(fmt.Sprintf("B%d", i))
	}
	if err := c.PutAll(many); err != nil {
		t.Fatal(err)
	}
	before := logSize(t, c)
	if err := c.Put(blobOf("one more"), sampleResult("OneMore")); err != nil {
		t.Fatal(err)
	}
	if grew := logSize(t, c) - before; grew <= 0 || grew > 300 {
		t.Fatalf("one more entry grew the index by %d bytes (of %d): it was rewritten, not appended to", grew, before)
	}
	fresh, err := OpenIdentity(filepath.Dir(c.dir), testID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fresh.Get(blobOf("one more")); !ok {
		t.Error("the appended entry missed in a fresh cache")
	}
	if _, ok := fresh.Get(blobOf("bulk7")); !ok {
		t.Error("an earlier entry missed in a fresh cache")
	}
}

// A torn line at the end of the index (a writer that died mid-append) is
// ignored, and the next writer's entries still read back.
func TestTornIndexTailIsIgnored(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put(blobOf("a"), sampleResult("A")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(c.dir, indexName), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"k":"00`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	w, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Get(blobOf("a")); !ok {
		t.Fatal("the entry before the torn line missed")
	}
	if err := w.Put(blobOf("b"), sampleResult("B")); err != nil {
		t.Fatal(err)
	}
	fresh, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a", "b"} {
		if _, ok := fresh.Get(blobOf(k)); !ok {
			t.Errorf("%s missed after a write over a torn index tail", k)
		}
	}
	// The open cache sees the other writer's entry too.
	if _, ok := c.Get(blobOf("b")); !ok {
		t.Error("an open cache missed an entry another writer appended")
	}
}

// Evict drops the oldest packs, and the entries in them, until the cache
// fits; the pack being written to stays. A cache another process holds open
// misses an evicted entry rather than answering wrongly.
func TestEvictDropsOldestPacksToFit(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	c.packMax = 2000
	for i := 0; i < 20; i++ {
		if err := c.Put(blobOf(fmt.Sprint(i)), sampleResult(fmt.Sprintf("F%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	other, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	packs, _ := filepath.Glob(filepath.Join(c.dir, "pack-*"+packExt))
	if len(packs) < 4 {
		t.Fatalf("packs = %d, want several", len(packs))
	}
	removed, err := c.Evict(4500)
	if err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(filepath.Join(c.dir, "pack-*"+packExt))
	if removed == 0 || len(left) != len(packs)-removed {
		t.Fatalf("evicted %d of %d packs, %d left", removed, len(packs), len(left))
	}
	var total int64
	for _, p := range left {
		fi, _ := os.Stat(p)
		total += fi.Size()
	}
	if total > 4500 {
		t.Fatalf("%d bytes of packs left, over the 4500 cap", total)
	}
	if _, ok := c.Get(blobOf("0")); ok {
		t.Error("an entry in an evicted pack answered")
	}
	if _, ok := other.Get(blobOf("0")); ok {
		t.Error("another open cache answered an evicted entry")
	}
	if got, ok := c.Get(blobOf("19")); !ok {
		t.Error("the newest entry was evicted")
	} else {
		sameResult(t, got, sampleResult("F19"))
	}
	// New entries still land after the kept ones.
	if err := c.Put(blobOf("new"), sampleResult("New")); err != nil {
		t.Fatal(err)
	}
	fresh, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"19", "new"} {
		if _, ok := fresh.Get(blobOf(k)); !ok {
			t.Errorf("%s missed after eviction", k)
		}
	}
	if _, ok := fresh.Get(blobOf("0")); ok {
		t.Error("a fresh cache answered an evicted entry")
	}
}

// Prune removes the caches of parser identities no build has written to for
// staleAge, and evicts the current one down to maxBytes.
func TestPruneRemovesStaleIdentities(t *testing.T) {
	dir := t.TempDir()
	old := [32]byte{1}
	stale, err := OpenIdentity(dir, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := stale.Put(blobOf("x"), sampleResult("X")); err != nil {
		t.Fatal(err)
	}
	recent, err := OpenIdentity(dir, [32]byte{2})
	if err != nil {
		t.Fatal(err)
	}
	if err := recent.Put(blobOf("y"), sampleResult("Y")); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	past := now.Add(-10 * 24 * time.Hour)
	for _, p := range []string{stale.dir, filepath.Join(stale.dir, indexName)} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	cur, err := OpenIdentity(dir, testID)
	if err != nil {
		t.Fatal(err)
	}
	cur.packMax = 2000
	for i := 0; i < 10; i++ {
		if err := cur.Put(blobOf(fmt.Sprint(i)), sampleResult(fmt.Sprintf("F%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := pruneIdentity(dir, testID, 4500, 7*24*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale.dir); !os.IsNotExist(err) {
		t.Errorf("the stale identity's cache is still there: %v", err)
	}
	if _, err := os.Stat(recent.dir); err != nil {
		t.Errorf("a recently written identity's cache was removed: %v", err)
	}
	if _, ok := cur.Get(blobOf("0")); ok {
		t.Error("the current cache was not evicted to its cap")
	}
}

// wireResult carries every field of parse.Result: a field added to Result
// changes the parser identity, but a cached result without it would differ
// from a fresh parse.
func TestWireResultCarriesEveryResultField(t *testing.T) {
	wire := map[string]bool{}
	wt := reflect.TypeOf(wireResult{})
	for i := 0; i < wt.NumField(); i++ {
		wire[wt.Field(i).Name] = true
	}
	rt := reflect.TypeOf(parse.Result{})
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if f.Name == "Err" {
			if !wire["HasErr"] || !wire["ErrText"] {
				t.Error("wireResult lost HasErr/ErrText, which carry Result.Err")
			}
			continue
		}
		if !wire[f.Name] {
			t.Errorf("parse.Result.%s is not in wireResult: a cached result would drop it", f.Name)
			continue
		}
		if wf, _ := wt.FieldByName(f.Name); wf.Type != f.Type {
			t.Errorf("wireResult.%s is %s, parse.Result's is %s", f.Name, wf.Type, f.Type)
		}
	}
	// Every field survives a round trip: fill each with a non-zero value.
	var r parse.Result
	rv := reflect.ValueOf(&r).Elem()
	for i := 0; i < rv.NumField(); i++ {
		fv := rv.Field(i)
		switch fv.Kind() {
		case reflect.Int:
			fv.SetInt(int64(i + 1))
		case reflect.String:
			fv.SetString(fmt.Sprint("v", i))
		case reflect.Bool:
			fv.SetBool(true)
		}
	}
	z, sum, err := encodeSection(&r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeSection(z, sum)
	if err != nil {
		t.Fatal(err)
	}
	gv := reflect.ValueOf(got).Elem()
	for i := 0; i < rv.NumField(); i++ {
		switch rv.Field(i).Kind() {
		case reflect.Int, reflect.String, reflect.Bool:
			if !reflect.DeepEqual(gv.Field(i).Interface(), rv.Field(i).Interface()) {
				t.Errorf("%s: cached %v, parsed %v", rv.Type().Field(i).Name, gv.Field(i).Interface(), rv.Field(i).Interface())
			}
		}
	}
}
