package pipeline

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// The incremental-equals-clean fuzzer. A fuzzer-chosen sequence of edits is
// applied to a small Go fixture, each edit followed by an incremental update;
// the database that leaves must hold exactly what a clean build of the final
// tree holds, compared by store.ContentDigest (rows keyed by content, so row
// ids, run ids and times do not count).
//
// Run it for longer with
//
//	go test ./internal/pipeline/ -run '^$' -fuzz FuzzIncrementalEqualsClean -fuzztime 10m
//
// and commit any crasher it writes under testdata/fuzz.

// fzFunc is one function of the fixture: its name, how many parameters it
// declares and the functions its body calls, by name.
type fzFunc struct {
	name   string
	params int
	calls  []string
}

type fzFile struct {
	path  string
	funcs []fzFunc
}

// fzRepo is the fixture repository as a model: every edit is made here and
// rendered, so a call always matches its callee's current name and arity.
type fzRepo struct {
	files []fzFile
	next  int
}

// fzEditNames lists the edit kinds; an op byte picks one by op % len.
var fzEditNames = []string{"add-func", "remove-func", "rename-func", "change-signature", "move-file"}

// fzMaxEdits bounds one input, so one fuzz iteration stays short.
const fzMaxEdits = 8

func newFzRepo() *fzRepo {
	return &fzRepo{
		next: 100,
		files: []fzFile{
			{path: "app/a.go", funcs: []fzFunc{
				{name: "Alpha", params: 1, calls: []string{"Beta", "Gamma"}},
				{name: "Delta", params: 0, calls: []string{"Alpha"}},
			}},
			{path: "app/b.go", funcs: []fzFunc{
				{name: "Beta", params: 2, calls: []string{"Gamma"}},
				{name: "Epsilon", params: 0},
			}},
			{path: "app/c.go", funcs: []fzFunc{
				{name: "Gamma", params: 0, calls: []string{"Epsilon"}},
			}},
		},
	}
}

func (r *fzRepo) clone() *fzRepo {
	c := &fzRepo{next: r.next}
	for _, f := range r.files {
		nf := fzFile{path: f.path}
		for _, fn := range f.funcs {
			nf.funcs = append(nf.funcs, fzFunc{name: fn.name, params: fn.params, calls: append([]string(nil), fn.calls...)})
		}
		c.files = append(c.files, nf)
	}
	return c
}

// funcs lists every function as (file index, func index), in file order.
func (r *fzRepo) funcs() [][2]int {
	var out [][2]int
	for i, f := range r.files {
		for j := range f.funcs {
			out = append(out, [2]int{i, j})
		}
	}
	return out
}

func (r *fzRepo) arity(name string) (int, bool) {
	for _, f := range r.files {
		for _, fn := range f.funcs {
			if fn.name == name {
				return fn.params, true
			}
		}
	}
	return 0, false
}

func (r *fzRepo) fresh(prefix string) string {
	r.next++
	return fmt.Sprintf("%s%d", prefix, r.next)
}

// edit applies one edit, chosen by op, to the function or file chosen by
// pick, and names it.
func (r *fzRepo) edit(op, pick byte) string {
	all := r.funcs()
	kind := fzEditNames[int(op)%len(fzEditNames)]
	if len(all) == 0 && kind != "add-func" {
		kind = "add-func"
	}
	switch kind {
	case "add-func":
		fi := int(pick) % len(r.files)
		fn := fzFunc{name: r.fresh("Fn"), params: int(pick) % 3}
		if len(all) > 0 {
			at := all[int(pick)%len(all)]
			fn.calls = []string{r.files[at[0]].funcs[at[1]].name}
		}
		r.files[fi].funcs = append(r.files[fi].funcs, fn)
		return fmt.Sprintf("add %s to %s", fn.name, r.files[fi].path)
	case "remove-func":
		at := all[int(pick)%len(all)]
		name := r.files[at[0]].funcs[at[1]].name
		fs := r.files[at[0]].funcs
		r.files[at[0]].funcs = append(fs[:at[1]:at[1]], fs[at[1]+1:]...)
		r.renameCalls(name, "")
		return "remove " + name
	case "rename-func":
		at := all[int(pick)%len(all)]
		old := r.files[at[0]].funcs[at[1]].name
		name := r.fresh("Renamed")
		r.files[at[0]].funcs[at[1]].name = name
		r.renameCalls(old, name)
		return fmt.Sprintf("rename %s to %s", old, name)
	case "change-signature":
		at := all[int(pick)%len(all)]
		fn := &r.files[at[0]].funcs[at[1]]
		fn.params = (fn.params + 1) % 4
		return fmt.Sprintf("give %s %d parameters", fn.name, fn.params)
	default: // move-file
		fi := int(pick) % len(r.files)
		old := r.files[fi].path
		r.files[fi].path = "app/" + strings.ToLower(r.fresh("moved")) + ".go"
		return fmt.Sprintf("move %s to %s", old, r.files[fi].path)
	}
}

// renameCalls points every call to old at name, or drops it when name is "".
func (r *fzRepo) renameCalls(old, name string) {
	for i := range r.files {
		for j := range r.files[i].funcs {
			fn := &r.files[i].funcs[j]
			var calls []string
			for _, c := range fn.calls {
				switch {
				case c != old:
					calls = append(calls, c)
				case name != "":
					calls = append(calls, name)
				}
			}
			fn.calls = calls
		}
	}
}

func (r *fzRepo) tree() map[string]string {
	out := map[string]string{"go.mod": "module example.com/fz\n\ngo 1.22\n"}
	for _, f := range r.files {
		var b strings.Builder
		b.WriteString("package app\n")
		for _, fn := range f.funcs {
			params := make([]string, fn.params)
			for k := range params {
				params[k] = fmt.Sprintf("p%d int", k)
			}
			fmt.Fprintf(&b, "\n// %s is fixture code.\nfunc %s(%s) int {\n", fn.name, fn.name, strings.Join(params, ", "))
			for _, c := range fn.calls {
				n, ok := r.arity(c)
				if !ok {
					continue
				}
				args := make([]string, n)
				for k := range args {
					args[k] = "0"
				}
				fmt.Fprintf(&b, "\t_ = %s(%s)\n", c, strings.Join(args, ", "))
			}
			b.WriteString("\treturn 0\n}\n")
		}
		out[f.path] = b.String()
	}
	return out
}

// contentDiff names the tables whose content differs and shows their rows.
func contentDiff(t testing.TB, got, want *harness, tables []string) string {
	t.Helper()
	ctx := context.Background()
	var b strings.Builder
	for _, tb := range tables {
		g, err := store.ContentRows(ctx, got.db, tb)
		if err != nil {
			t.Fatal(err)
		}
		w, err := store.ContentRows(ctx, want.db, tb)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(rowDiff(tb, g, w))
	}
	return b.String()
}

// checkIncrementalEqualsClean applies ops, as (edit, pick) byte pairs, one
// incremental update per edit, then compares with a clean build.
func checkIncrementalEqualsClean(t *testing.T, ops []byte) {
	t.Helper()
	repo := newFzRepo()
	prev := repo.tree()
	inc := oracleFull(t, prev, false)
	var log []string
	for i := 0; i+1 < len(ops) && len(log) < fzMaxEdits; i += 2 {
		log = append(log, repo.edit(ops[i], ops[i+1]))
		next := repo.tree()
		inc.refreshTo(prev, next, false, nil)
		prev = next
	}
	clean := oracleFull(t, prev, false)
	ctx := context.Background()
	got, err := store.ContentDigest(ctx, inc.db)
	if err != nil {
		t.Fatal(err)
	}
	want, err := store.ContentDigest(ctx, clean.db)
	if err != nil {
		t.Fatal(err)
	}
	if got.Digest == want.Digest {
		return
	}
	paths := make([]string, 0, len(prev))
	for p := range prev {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var tree strings.Builder
	for _, p := range paths {
		fmt.Fprintf(&tree, "--- %s\n%s", p, prev[p])
	}
	diff := got.Diff(want)
	t.Fatalf("incremental update differs from a clean build in %v\nedits:\n  %s\n%s\nfinal tree:\n%s",
		diff, strings.Join(log, "\n  "), contentDiff(t, inc, clean, diff), tree.String())
}

func FuzzIncrementalEqualsClean(f *testing.F) {
	// Each edit kind alone, on the first and on a later function or file.
	for op := range fzEditNames {
		f.Add([]byte{byte(op), 0})
		f.Add([]byte{byte(op), 3})
	}
	// Sequences that touch one function more than once.
	f.Add([]byte{2, 0, 3, 0, 4, 0})             // rename, re-sign, move its file
	f.Add([]byte{0, 1, 2, 5, 1, 5})             // add, rename it, remove it
	f.Add([]byte{4, 2, 4, 2, 3, 4, 1, 0})       // move a file twice, then edit and remove
	f.Add([]byte{3, 1, 3, 1, 3, 1, 3, 1})       // cycle one signature back to where it was
	f.Add([]byte{1, 0, 1, 0, 1, 0, 1, 0, 0, 0}) // remove until little is left, then add
	f.Fuzz(checkIncrementalEqualsClean)
}

func TestFzRepoEditsChangeTheTree(t *testing.T) {
	for op := range fzEditNames {
		r := newFzRepo()
		before := r.tree()
		what := r.edit(byte(op), 1)
		after := r.tree()
		if dumpTree(before) == dumpTree(after) {
			t.Fatalf("edit %q left the tree as it was", what)
		}
	}
}

// TestContentDigestSeesAStaleUpdate checks the fuzzer's comparison can fail:
// an index updated to one tree must not digest like a clean build of the
// tree before the edit.
func TestContentDigestSeesAStaleUpdate(t *testing.T) {
	repo := newFzRepo()
	before := repo.tree()
	repo.edit(2, 0) // rename Alpha: its callers' edges change too
	after := repo.tree()
	inc := oracleFull(t, before, false)
	inc.refreshTo(before, after, false, nil)
	stale := oracleFull(t, before, false)
	ctx := context.Background()
	got, err := store.ContentDigest(ctx, inc.db)
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.ContentDigest(ctx, stale.db)
	if err != nil {
		t.Fatal(err)
	}
	if got.Digest == old.Digest {
		t.Fatal("an updated index digests like a clean build of the tree before the edit")
	}
	diff := got.Diff(old)
	if !slices.Contains(diff, "symbols") || !slices.Contains(diff, "edges") {
		t.Fatalf("differing tables %v, want symbols and edges among them", diff)
	}
}
