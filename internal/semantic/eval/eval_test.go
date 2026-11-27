package eval

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestExpectMatchesTheSymbolItsUnitOrAMember(t *testing.T) {
	method := Expect{Path: "a/svc.go", Symbol: "Service.Charge"}
	fn := Expect{Path: "a/svc.go", Symbol: "Service"}
	cases := []struct {
		name string
		e    Expect
		h    Hit
		want bool
	}{
		{"the method itself", method, Hit{Path: "a/svc.go", Name: "Charge", FQN: "a.Service.Charge"}, true},
		{"the unit holding the method", method, Hit{Path: "a/svc.go", Name: "Service"}, true},
		{"a same-named method elsewhere", method, Hit{Path: "b/svc.go", Name: "Charge"}, false},
		{"another member of the same type", method, Hit{Path: "a/svc.go", Name: "Refund", FQN: "a.Service.Refund"}, false},
		{"a member of the expected type", fn, Hit{Path: "a/svc.go", Name: "Charge", FQN: "a.Service.Charge"}, true},
		{"a Go method FQN", fn, Hit{Path: "a/svc.go", Name: "Charge", FQN: "a.(*Service).Charge"}, true},
		{"a prefix is not a segment", fn, Hit{Path: "a/svc.go", Name: "Charge", FQN: "a.ServiceImpl.Charge"}, false},
		{"a file item is not a symbol", fn, Hit{Path: "a/svc.go", Name: "svc.go", Kind: "file"}, false},
	}
	for _, c := range cases {
		if got := c.e.Matches(c.h); got != c.want {
			t.Errorf("%s: Matches = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestScoreRecallAndReciprocalRank(t *testing.T) {
	q := Query{ID: "q", Kind: KindNL, Query: "x", Expect: []Expect{
		{Path: "a.go", Symbol: "A"}, {Path: "b.go", Symbol: "B"},
	}}
	ranked := []Hit{{Path: "z.go", Name: "Z"}, {Path: "b.go", Name: "B"}, {Path: "c.go", Name: "C"},
		{Path: "d.go", Name: "D"}, {Path: "e.go", Name: "E"}, {Path: "a.go", Name: "A"}}
	s := ScoreSymbols(q, ranked, 5)
	if !near(s.Recall, 0.5) || !near(s.RR, 0.5) || s.FirstRank != 2 {
		t.Fatalf("got %+v, want recall 0.5 (A is 6th), rr 1/2, first rank 2", s)
	}
	if s := ScoreSymbols(q, nil, 5); s.Recall != 0 || s.RR != 0 || s.FirstRank != 0 {
		t.Fatalf("empty ranking: got %+v", s)
	}
	// One unit holding two expected members counts each once, at its rank.
	two := Query{ID: "q2", Kind: KindIdent, Query: "x", Expect: []Expect{
		{Path: "a.go", Symbol: "T.m1"}, {Path: "a.go", Symbol: "T.m2"},
	}}
	if s := ScoreSymbols(two, []Hit{{Path: "a.go", Name: "T"}}, 5); !near(s.Recall, 1) || !near(s.RR, 1) {
		t.Fatalf("unit holding both: got %+v", s)
	}
	// RR counts beyond k; recall does not.
	if s := ScoreSymbols(q, ranked[2:], 3); s.Recall != 0 || !near(s.RR, 1.0/4) {
		t.Fatalf("beyond k: got %+v", s)
	}
}

func TestScoreFilesIsByPath(t *testing.T) {
	q := Query{ID: "q", Kind: KindNL, Query: "x", Expect: []Expect{
		{Path: "a.go", Symbol: "A"}, {Path: "a.go", Symbol: "A2"}, {Path: "b.go", Symbol: "B"},
	}}
	s := ScoreFiles(q, []string{"b.go", "x.go", "a.go"}, 2)
	if !near(s.Recall, 0.5) || !near(s.RR, 1) {
		t.Fatalf("got %+v, want recall 1/2 of the two files, rr 1", s)
	}
}

func TestSummariseMeansInPoints(t *testing.T) {
	got := Summarise([]Score{{Recall: 1, RR: 1}, {Recall: 0, RR: 0.5}, {Recall: 0.5, RR: 0}})
	if got.N != 3 || !near(got.RecallAt, 50) || !near(got.MRR, 50) {
		t.Fatalf("got %+v", got)
	}
	if got := Summarise(nil); got.N != 0 || got.RecallAt != 0 || got.MRR != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

func TestSplitIsStableStratifiedAndDisjoint(t *testing.T) {
	var qs []Query
	for _, id := range []string{"n3", "n1", "n2", "n4", "i2", "i1", "i3"} {
		k := KindNL
		if id[0] == 'i' {
			k = KindIdent
		}
		qs = append(qs, Query{ID: id, Kind: k})
	}
	tune, held := Split(qs)
	ids := func(qs []Query) string {
		var b []string
		for _, q := range qs {
			b = append(b, q.ID)
		}
		return strings.Join(b, ",")
	}
	if ids(tune) != "i1,i3,n1,n3" || ids(held) != "i2,n2,n4" {
		t.Fatalf("tune %s held %s", ids(tune), ids(held))
	}
	if a, b := Split(qs); ids(a) != ids(tune) || ids(b) != ids(held) {
		t.Fatal("Split is not stable")
	}
}

func TestLoadSetRefusesMalformedSets(t *testing.T) {
	dir := t.TempDir()
	bad := map[string]string{
		"kind":   `{"corpus":"c","queries":[{"id":"a","kind":"prose","query":"x","expect":[{"path":"p","symbol":"S"}]}]}`,
		"dup":    `{"corpus":"c","queries":[{"id":"a","kind":"nl","query":"x","expect":[{"path":"p","symbol":"S"}]},{"id":"a","kind":"nl","query":"y","expect":[{"path":"p","symbol":"S"}]}]}`,
		"expect": `{"corpus":"c","queries":[{"id":"a","kind":"nl","query":"x","expect":[]}]}`,
		"query":  `{"corpus":"c","queries":[{"id":"a","kind":"nl","query":" ","expect":[{"path":"p","symbol":"S"}]}]}`,
		"field":  `{"corpus":"c","queries":[{"id":"a","kind":"nl","query":"x","expects":[{"path":"p","symbol":"S"}]}]}`,
	}
	for name, body := range bad {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSet(p); err == nil {
			t.Errorf("%s: LoadSet accepted a malformed set", name)
		}
	}
}

func TestJudgeAppliesTheShipCriterion(t *testing.T) {
	q := func(id, kind string) Query {
		return Query{ID: id, Kind: kind, Query: id, Expect: []Expect{{Path: "p", Symbol: "S"}}}
	}
	qs := []Query{q("n1", KindNL), q("n2", KindNL), q("i1", KindIdent), q("i2", KindIdent)}
	arm := func(name string, recall map[string]float64) Arm {
		a := Arm{Surface: "context", Arm: name, Scores: map[string]Score{}}
		for id, r := range recall {
			a.Scores[id] = Score{Recall: r}
		}
		return a
	}
	run := func(corpus string, lex, hyb map[string]float64) Run {
		return Run{Corpus: corpus, Model: "m", Queries: qs, Arms: []Arm{arm("lexical", lex), arm("hybrid", hyb)}}
	}
	base := map[string]float64{"n1": 0, "n2": 0, "i1": 1, "i2": 1}
	better := map[string]float64{"n1": 1, "n2": 0, "i1": 1, "i2": 1}
	identLoss := map[string]float64{"n1": 1, "n2": 1, "i1": 1, "i2": 0}
	for _, c := range []struct {
		name string
		runs []Run
		pass bool
	}{
		{"two corpora gain, no ident loss", []Run{run("a", base, better), run("b", base, better), run("c", base, base)}, true},
		{"only one corpus gains", []Run{run("a", base, better), run("b", base, base)}, false},
		{"a corpus loses on ident", []Run{run("a", base, better), run("b", base, better), run("c", base, identLoss)}, false},
	} {
		v := Judge(c.runs, "context", "hybrid", func(qs []Query) []Query { return qs })
		if len(v) != 1 || v[0].Pass != c.pass {
			t.Errorf("%s: %+v, want pass=%v", c.name, v, c.pass)
		}
	}
}

func TestFuseListsMergesMembersIntoTheirUnit(t *testing.T) {
	pack := []Hit{{Path: "a.java", Name: "A"}, {Path: "b.java", Name: "B"}}
	sem := []Hit{{Path: "b.java", Name: "m", FQN: "x.B.m"}, {Path: "c.java", Name: "C"}}
	got := fuseLists(pack, sem, search.Weights{search.SignalLexical: 1000, search.SignalSemantic: 1000})
	var names []string
	for _, h := range got {
		names = append(names, h.Name)
	}
	if strings.Join(names, ",") != "B,A,C" {
		t.Fatalf("fused %v, want B (both lists) first, then A, then C", names)
	}
}
