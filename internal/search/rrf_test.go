package search

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func ids(fs []Fused) []int64 {
	out := make([]int64, len(fs))
	for i, f := range fs {
		out[i] = f.ID
	}
	return out
}

// TestRRFConsensusBeatsSingleSignalOutlier: A is #1 in semantic only; B is
// #2 in lexical and in graph. B ranks first.
func TestRRFConsensusBeatsSingleSignalOutlier(t *testing.T) {
	for _, shape := range []Shape{ShapeIdent, ShapeNL, ShapeMixed} {
		got := Fuse([]Candidate{
			{ID: 1, Ranks: map[Signal]int{SignalSemantic: 1}},
			{ID: 2, Ranks: map[Signal]int{SignalLexical: 2, SignalGraph: 2}},
		}, WeightsFor(shape, true))
		if got[0].ID != 2 {
			t.Errorf("%s: order %v, want the two-signal candidate first", shape, ids(got))
		}
	}
}

// TestRRFDegradesWithoutSemantic: no semantic list, no NaN or panic, and the
// order equals lexical + graph fusion alone.
func TestRRFDegradesWithoutSemantic(t *testing.T) {
	cands := []Candidate{
		{ID: 3, Ranks: map[Signal]int{SignalLexical: 1}},
		{ID: 1, Ranks: map[Signal]int{SignalLexical: 3, SignalGraph: 1}},
		{ID: 2, Ranks: map[Signal]int{SignalGraph: 2}},
	}
	off := Fuse(cands, WeightsFor(ShapeMixed, false))
	withSem := append(append([]Candidate(nil), cands...), Candidate{ID: 9, Ranks: map[Signal]int{SignalSemantic: 1}})
	offWithSemList := Fuse(withSem, WeightsFor(ShapeMixed, false))
	// The semantic-only candidate scores 0 with the weight at 0, and sorts last.
	if last := offWithSemList[len(offWithSemList)-1]; last.ID != 9 || last.Score != 0 {
		t.Fatalf("with semantic off a semantic-only candidate scored %d at position %v", last.Score, ids(offWithSemList))
	}
	if !reflect.DeepEqual(ids(off), ids(offWithSemList[:3])) {
		t.Fatalf("semantic list changed the order with semantic off: %v vs %v", ids(off), ids(offWithSemList))
	}
	if got := Fuse(nil, WeightsFor(ShapeNL, true)); len(got) != 0 {
		t.Fatalf("fusing nothing gave %v", got)
	}
}

func TestRRFVendoredPenalty(t *testing.T) {
	a := Candidate{ID: 1, Path: "vendor/github.com/x/pay.go", Ranks: map[Signal]int{SignalLexical: 1, SignalSemantic: 1}}
	b := Candidate{ID: 2, Path: "pay/pay.go", Ranks: map[Signal]int{SignalLexical: 1, SignalSemantic: 1}}
	a.Beta = StructuralMultiplier(Structure{Vendored: VendoredPath(a.Path)})
	b.Beta = StructuralMultiplier(Structure{Vendored: VendoredPath(b.Path)})
	got := Fuse([]Candidate{a, b}, WeightsFor(ShapeMixed, true))
	if got[0].ID != 2 || got[1].StructuralMultiplier != 500 {
		t.Fatalf("order %v, multipliers %d/%d; the vendored copy must rank second at 500",
			ids(got), got[0].StructuralMultiplier, got[1].StructuralMultiplier)
	}
	for _, p := range []string{"node_modules/a/b.js", "third_party/x.c", `vendor\y.go`} {
		if !VendoredPath(p) {
			t.Errorf("%s is vendored", p)
		}
	}
	for _, p := range []string{"vendors/a.go", "pkg/vendoring.go", ""} {
		if VendoredPath(p) {
			t.Errorf("%s is not vendored", p)
		}
	}
}

// TestRRFNoCallersIsNotPenalised: an empty caller list means unresolved,
// not absent, so it never lowers beta. An exported symbol with no resolved
// inbound edge loses only the boost it would have had; it is not penalised.
func TestRRFNoCallersIsNotPenalised(t *testing.T) {
	if b := StructuralMultiplier(Structure{}); b != 1000 {
		t.Fatalf("a symbol with no resolved callers has beta %d, want 1000", b)
	}
	if b := StructuralMultiplier(Structure{Exported: true}); b != 1000 {
		t.Fatalf("an exported symbol with no resolved callers has beta %d, want 1000", b)
	}
	if b := StructuralMultiplier(Structure{Vendored: true}); b != 500 {
		t.Fatalf("the vendored penalty gives %d, want 500", b)
	}
}

// TestStructuralMultiplierAdjustments: each fact moves beta by its own
// per-mille amount, they add, and the sum is clamped to [250, 1250].
func TestStructuralMultiplierAdjustments(t *testing.T) {
	for _, c := range []struct {
		s    Structure
		want int
	}{
		{Structure{InWorkingDiff: true}, 1150},
		{Structure{Exported: true, ResolvedInbound: true}, 1100},
		{Structure{ResolvedInbound: true}, 1000},
		{Structure{Deprecated: true}, 650},
		{Structure{Vendored: true}, 500},
		{Structure{InWorkingDiff: true, Exported: true, ResolvedInbound: true}, BetaMax},
		{Structure{Deprecated: true, Vendored: true}, BetaMin},
		{Structure{InWorkingDiff: true, Deprecated: true}, 800},
	} {
		if got := StructuralMultiplier(c.s); got != c.want {
			t.Errorf("%+v: beta %d, want %d", c.s, got, c.want)
		}
	}
}

// TestDeprecationMarkers: only an explicit marker in the declaration's own
// header counts: its leading comments, annotations and decorators.
func TestDeprecationMarkers(t *testing.T) {
	for name, c := range map[string]struct {
		src  string
		decl int
		want bool
	}{
		"go doc":           {"// Old does x.\n//\n// Deprecated: use New.\nfunc Old() {}", 3, true},
		"go doc mid-text":  {"// Old is not Deprecated: really.\nfunc Old() {}", 1, false},
		"go unattached":    {"// Deprecated: use New.\n\nfunc Old() {}", 2, false},
		"java annotation":  {"/** Old. */\n@Override\n@Deprecated(since = \"2\")\npublic void old() {}", 1, true},
		"java same line":   {"@Deprecated public void old() {}", 0, true},
		"java javadoc tag": {"/**\n * Old.\n * @deprecated use neu\n */\npublic void old() {}", 4, true},
		"jsdoc":            {"/** @deprecated since 3 */\nexport function old() {}", 1, true},
		"python warnings":  {"@warnings.deprecated(\"use new\")\ndef old():\n    pass", 0, true},
		"python other":     {"@functools.cache\ndef old():\n    pass", 0, false},
		"string literal":   {"var s = \"@Deprecated\"\nfunc Old() {}", 1, false},
		"body mention":     {"func Old() {\n\t// Deprecated: not this one\n}", 0, false},
		"marker in prose":  {"// the deprecated path\nfunc Old() {}", 1, false},
		"out of range":     {"func Old() {}", 5, false},
	} {
		if got := DeprecationMarker(strings.Split(c.src, "\n"), c.decl); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestRRFNeverSetsConfidence(t *testing.T) {
	ty := reflect.TypeOf(Fused{})
	for i := 0; i < ty.NumField(); i++ {
		f := ty.Field(i)
		if strings.Contains(strings.ToLower(f.Name), "confidence") || strings.Contains(f.Tag.Get("json"), "confidence") {
			t.Fatalf("Fused has a confidence field %q; fusion decides order, never confidence", f.Name)
		}
	}
	raw, err := json.Marshal(Fuse([]Candidate{{ID: 1, Ranks: map[Signal]int{SignalName: 1}}}, WeightsFor(ShapeIdent, true)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "confidence") || strings.Contains(string(raw), "exact") {
		t.Fatalf("fused JSON mentions confidence: %s", raw)
	}
}

// TestRRFDeterministicUnderShuffle: 50 shuffled inputs give byte-identical
// JSON, all-equal scores included.
func TestRRFDeterministicUnderShuffle(t *testing.T) {
	var cands []Candidate
	for i := int64(1); i <= 60; i++ {
		c := Candidate{ID: i, Path: "p.go", Ranks: map[Signal]int{}}
		if i%2 == 0 {
			c.Ranks[SignalLexical] = int(i%7) + 1
		}
		if i%3 == 0 {
			c.Ranks[SignalSemantic] = int(i%5) + 1
		}
		if i%5 == 0 {
			c.Ranks[SignalGraph] = 1
		}
		if len(c.Ranks) == 0 {
			c.Ranks[SignalName] = 4 // all-equal scores among these
		}
		cands = append(cands, c)
	}
	want, _ := json.Marshal(Fuse(cands, WeightsFor(ShapeNL, true)))
	rng := rand.New(rand.NewSource(7))
	for run := 0; run < 50; run++ {
		shuffled := append([]Candidate(nil), cands...)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		got, _ := json.Marshal(Fuse(shuffled, WeightsFor(ShapeNL, true)))
		if string(got) != string(want) {
			t.Fatalf("run %d: fused output depends on input order", run)
		}
	}
}

func TestRRFIgnoresRanksBeyondTheListCap(t *testing.T) {
	got := Fuse([]Candidate{
		{ID: 1, Ranks: map[Signal]int{SignalLexical: MaxPerSignal + 1}},
		{ID: 2, Ranks: map[Signal]int{SignalLexical: MaxPerSignal, SignalSemantic: 0}},
	}, WeightsFor(ShapeMixed, true))
	if len(got) != 1 || got[0].ID != 2 || len(got[0].DiscoveryMode) != 1 {
		t.Fatalf("got %+v; a rank past the cap or of 0 does not count", got)
	}
}

func TestQueryShapeDetector(t *testing.T) {
	for _, c := range []struct {
		q    string
		want Shape
	}{
		{"where do we charge the card", ShapeNL},
		{"Where do we charge the card?", ShapeNL},
		{"how is a user's session renewed", ShapeNL},
		{"capturePayment", ShapeIdent},
		{"fix capture_payment retries", ShapeIdent},
		{"errors.New wrapping", ShapeIdent},
		{"Utils::chooseHandler", ShapeIdent},
		{"$this->handler", ShapeIdent},
		{"call refund() twice", ShapeIdent},
		{"internal/context/retrieve.go", ShapeIdent},
		{"überPrüfung der Zahlung", ShapeIdent},
		{"zahlung prüfen", ShapeNL},
		{"支付 退款", ShapeNL},
		{"payment", ShapeMixed},
		{"HTTP 404 handler", ShapeMixed},
		{"", ShapeMixed},
		{"... ???", ShapeMixed},
		{"end of sentence. next one", ShapeNL},
	} {
		if got := QueryShape(c.q); got != c.want {
			t.Errorf("QueryShape(%q) = %s, want %s", c.q, got, c.want)
		}
	}
}

// BenchmarkFuse4x100 is the §11 budget: 4 × 100 candidates in ≤ 0.2 ms.
func BenchmarkFuse4x100(b *testing.B) {
	var cands []Candidate
	for i := int64(1); i <= 400; i++ {
		c := Candidate{ID: i, Path: "p.go", Ranks: map[Signal]int{}}
		for k, s := range []Signal{SignalName, SignalLexical, SignalSemantic, SignalGraph} {
			if (i+int64(k))%4 == 0 {
				c.Ranks[s] = int(i%100) + 1
			}
		}
		cands = append(cands, c)
	}
	w := WeightsFor(ShapeNL, true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Fuse(cands, w)
	}
}

// TestPathStructurePenalisesVendoredAndGenerated: one rule for every fusion
// site, so the search tool and the context pack penalise the same paths.
func TestPathStructurePenalisesVendoredAndGenerated(t *testing.T) {
	for _, p := range []string{"vendor/x/a.go", "third_party/b.c", "web/node_modules/c.js", "api/v1/svc.pb.go",
		"gen/client.go", "ui/app.min.js", "Forms/Main.Designer.cs"} {
		if !PathStructure(p).Vendored || StructuralMultiplier(PathStructure(p)) != 500 {
			t.Errorf("%s is not penalised", p)
		}
	}
	for _, p := range []string{"pay/gateway.go", "regenerated/a.go", "general/b.go", "genome.go"} {
		if PathStructure(p).Vendored {
			t.Errorf("%s is penalised", p)
		}
	}
}

// TestExactNameBreaksTies: of two candidates with equal scores, the one the
// query names outright ranks first, before the exported and path
// tie-breaks.
func TestExactNameBreaksTies(t *testing.T) {
	for q, name := range map[string]string{"fix CapturePayment now": "CapturePayment", "pay.capturepayment": "CapturePayment",
		"get_user": "get_user"} {
		if !ExactName(q, name) {
			t.Errorf("ExactName(%q, %q) = false", q, name)
		}
	}
	for q, name := range map[string]string{"capture payment": "CapturePayment", "": "X", "x": ""} {
		if ExactName(q, name) {
			t.Errorf("ExactName(%q, %q) = true", q, name)
		}
	}
	cands := []Candidate{
		{ID: 1, Ranks: map[Signal]int{SignalSemantic: 1}, Exported: true, Path: "a.go"},
		{ID: 2, Ranks: map[Signal]int{SignalSemantic: 1}, ExactName: true, Path: "z.go"},
	}
	if got := Fuse(cands, WeightsFor(ShapeNL, true)); got[0].ID != 2 {
		t.Errorf("the exact name did not break the tie: %+v", got)
	}
}

// TestAgentExpansionWeighsBelowLexical: the caller's expand terms are their
// own signal, weighted at ExpansionShare of the lexical weight for every
// query shape, so a file the query's own words rank first beats a file only
// the expand terms rank first.
func TestAgentExpansionWeighsBelowLexical(t *testing.T) {
	for _, on := range []bool{false, true} {
		for _, shape := range []Shape{ShapeIdent, ShapeNL, ShapeMixed} {
			w := WeightsFor(shape, on)
			if want := w[SignalLexical] * ExpansionShare / PerMille; w[SignalAgentExpansion] != want || want <= 0 {
				t.Errorf("%s semantic=%t: agent_expansion weight %d, want %d (%d/1000 of lexical %d)",
					shape, on, w[SignalAgentExpansion], want, ExpansionShare, w[SignalLexical])
			}
			got := Fuse([]Candidate{
				{ID: 1, Path: "a.go", Ranks: map[Signal]int{SignalAgentExpansion: 1}},
				{ID: 2, Path: "b.go", Ranks: map[Signal]int{SignalLexical: 1}},
			}, w)
			if got[0].ID != 2 {
				t.Errorf("%s semantic=%t: order %v, want the query's own match first", shape, on, ids(got))
			}
			if !reflect.DeepEqual(got[1].DiscoveryMode, []Signal{SignalAgentExpansion}) {
				t.Errorf("%s semantic=%t: discovery_mode %v, want [agent_expansion]", shape, on, got[1].DiscoveryMode)
			}
		}
	}
	both := Fuse([]Candidate{
		{ID: 1, Path: "a.go", Ranks: map[Signal]int{SignalLexical: 2, SignalAgentExpansion: 1}},
		{ID: 2, Path: "b.go", Ranks: map[Signal]int{SignalLexical: 1}},
	}, WeightsFor(ShapeNL, false))
	if both[0].ID != 1 || !reflect.DeepEqual(both[0].DiscoveryMode, []Signal{SignalAgentExpansion, SignalLexical}) {
		t.Errorf("expansion did not fuse with lexical: %+v", both)
	}
}
