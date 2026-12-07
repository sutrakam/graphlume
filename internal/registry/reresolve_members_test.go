package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// memberPatterns are the strings the matcher stands for, as the SQL it
// replaced searched for them.
func memberPatterns(types []string) []string {
	out := make([]string, 0, len(types)*4)
	for _, t := range types {
		out = append(out, ":"+t+".", "."+t+".", "("+t+")", "*"+t+")")
	}
	return out
}

// The one-pass matcher answers what searching for every pattern in turn
// answers, on names built to catch its edges: a type at the very start or
// end, types that are prefixes of each other, types with the separators in
// them, an empty type, and names with no separator at all.
func TestMemberFQNMatcherEqualsTheSubstringSearch(t *testing.T) {
	typeSets := [][]string{
		{"T"},
		{"Server", "Serve", "S"},
		{"a.b", "pkg.Type"},
		{""},
		{"Ünï", "x"},
		{"Handler", "(Handler)", "*Handler"},
	}
	fqns := []string{
		"", "T", ".T.", ":T.", "(T)", "*T)", "T.", ".T", "pkg.T.Method", "pkg:T.m", "(*T).M", "(T).M",
		"pkg.Server.Run", "pkg.Serve.x", "pkg.(*Server).Run", "pkg.(Serve)", "a.S.", "S.", ".S",
		"x.a.b.c", "x(a.b)", "pkg.Type.m", "y:pkg.Type.", "..", "::.", "()", "*)", "(*).",
		"n.Ünï.f", "(*Ünï)", "x.x.x", "Handler.go", "(*(Handler)).M", "**Handler))",
		"github.com/o/r/pkg.(*Server).Serve", "a:Server.b", "Server", "pkg.Servers.Run",
	}
	for _, types := range typeSets {
		m := newMemberFQNMatcher(types)
		pats := memberPatterns(types)
		for _, fqn := range fqns {
			want := false
			for _, p := range pats {
				if strings.Contains(fqn, p) {
					want = true
					break
				}
			}
			if got := m.matches(fqn); got != want {
				t.Errorf("types %q, fqn %q: matched %v, the substring search %v", types, fqn, got, want)
			}
		}
	}
}

// NamesInFilesDefining returns what it returned when the qualified names were
// matched in SQL: the query it replaced runs here as the oracle.
func TestNamesInFilesDefiningEqualsTheSQLMatch(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	fn, cls := model.KindFunction, model.KindClass
	writeContent(t, r, run.ID, []fileSpec{
		{path: "a/server.go", lang: "go", hash: "h1", syms: []symSpec{
			{fqn: "a.Server", name: "Server", line: 1, kind: cls},
			{fqn: "a.(*Server).Run", name: "Run", line: 5, kind: fn},
		}},
		{path: "a/extra.go", lang: "go", hash: "h2", syms: []symSpec{
			{fqn: "a.(*Server).Stop", name: "Stop", line: 1, kind: fn},
			{fqn: "a.(Server).Value", name: "Value", line: 9, kind: fn},
			{fqn: "a.Servers.Count", name: "Count", line: 20, kind: fn},
			{fqn: "a.helper", name: "helper", line: 30, kind: fn},
		}},
		{path: "b/cat.m", lang: "objc", hash: "h3", syms: []symSpec{
			{fqn: "b:Widget.draw", name: "draw", line: 1, kind: fn},
			{fqn: "b.Widget.size", name: "size", line: 4, kind: fn},
			{fqn: "b.Gadget.size", name: "gsize", line: 8, kind: fn},
		}},
	}, nil)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	for _, types := range [][]string{{"Server"}, {"Widget", "Server"}, {"Gadget", "Nope"}, {"Nope"}} {
		got, err := r.NamesInFilesDefining(ctx, run.ID, types)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]struct{}{}
		args := []any{run.ID, run.ID}
		for _, ty := range types {
			args = append(args, ty)
		}
		same, err := r.strings(ctx, `
			SELECT DISTINCT s.name FROM symbols s
			 WHERE s.index_run_id = ? AND s.kind <> 'file' AND s.file_id IN (
			       SELECT t.file_id FROM symbols t
			        WHERE t.index_run_id = ? AND t.name IN (`+placeholders(len(types))+`))`, args...)
		if err != nil {
			t.Fatal(err)
		}
		pats, _ := json.Marshal(memberPatterns(types))
		members, err := r.strings(ctx, `
			SELECT DISTINCT name FROM symbols
			 WHERE index_run_id = ? AND kind <> 'file'
			   AND EXISTS (SELECT 1 FROM json_each(?) p WHERE instr(fqn, p.value) > 0)`, run.ID, string(pats))
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range append(same, members...) {
			want[n] = struct{}{}
		}
		wantList := make([]string, 0, len(want))
		for n := range want {
			wantList = append(wantList, n)
		}
		sort.Strings(wantList)
		if len(got) == 0 && len(wantList) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, wantList) {
			t.Errorf("types %v: got %v, the SQL match %v", types, got, wantList)
		}
		if fmt.Sprint(types) == "[Server]" && !reflect.DeepEqual(got, []string{"Run", "Server", "Stop", "Value"}) {
			t.Errorf("types [Server]: got %v, want [Run Server Stop Value]", got)
		}
	}
}
