package context

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestExpandTermsValidatedAndCapped(t *testing.T) {
	terms := []string{
		"capturePayment", "billing", "settle",
		"billing", "Billing", "capture_payment", "card", // repeated, or already in the query
		"x", strings.Repeat("a", 65), "two words", // not identifier-shaped
		"OR", "near", // search operators
		"pay*", `"quoted"`, "a;b", // FTS syntax
		"the", // a stop word only
		"pkg.Func", "path/to/file", "kebab-case", " spaced ",
		"t1", "t2", "t3", "t4", "t5", "t6", "t7", // the last two are over the cap
		"Charge", // the query's own word, in another case
	}
	kept, notes := ValidateExpand("charge the card", terms)

	want := []string{"Billing", "capturePayment", "kebab-case", "path/to/file", "pkg.Func", "settle", "spaced",
		"t1", "t2", "t3", "t4", "t5"}
	if !reflect.DeepEqual(kept, want) {
		t.Errorf("kept %q\nwant %q", kept, want)
	}
	if len(kept) > MaxExpandTerms {
		t.Errorf("kept %d terms, over the cap of %d", len(kept), MaxExpandTerms)
	}
	wantNote := "Ignored 16 of 28 expand terms: 2 over the limit of 12; " +
		"6 not 2 to 64 identifier characters (letters, digits, _ . - /); " +
		"2 search operators (AND, OR, NOT, NEAR); 5 repeated or already in the query; 1 stop words only."
	if !reflect.DeepEqual(notes, []string{wantNote}) {
		t.Errorf("notes %q\nwant %q", notes, wantNote)
	}

	// Validating what was kept keeps all of it and says nothing: the pack
	// and the tools can validate the same terms twice.
	again, notes := ValidateExpand("charge the card", kept)
	if !reflect.DeepEqual(again, kept) || notes != nil {
		t.Errorf("revalidating changed the terms: %q, notes %q", again, notes)
	}
	if kept, notes := ValidateExpand("anything", nil); kept != nil || notes != nil {
		t.Errorf("no terms gave %q and %q", kept, notes)
	}
}

// ftsSafe is the only shape an expansion query may take: quoted runs of
// [a-z0-9_], joined by AND.
var ftsSafe = regexp.MustCompile(`^"[a-z0-9_]+"( AND "[a-z0-9_]+")*$`)

var ftsInjection = []string{
	"OR", "AND", "NOT", "NEAR", "near", `"x" OR "y"`, "a*", "*", "NEAR(a b)", "-foo", "foo:bar", "files_fts:x",
	"^start", "a AND b", `a"b`, `x' OR '1'='1`, "{a b}", "a+b", "(a)", "ünïcödé", "İstanbul", "a\x00b", "ab\ncd",
	".-/_", "__init__", "a.b-c/d_e", "near_by", "OR_NOT", "x.OR.y", "AND-NOT", strings.Repeat("ab.", 21),
	"payment", "capturePayment", "pay.capture/settle-up",
}

func checkExpansionQueries(t *testing.T, terms []expandTerm) {
	t.Helper()
	for _, e := range terms {
		for _, q := range e.queries() {
			if !ftsSafe.MatchString(q) {
				t.Errorf("term %q became the FTS expression %q", e.text, q)
			}
		}
	}
}

func TestExpandCannotInjectFTSSyntax(t *testing.T) {
	reg, _, _ := paymentFixture(t)
	ctx := context.Background()
	terms, _ := parseExpand("", ftsInjection)
	if len(terms) == 0 {
		t.Fatal("no term of the corpus survived validation, so nothing reached the engine")
	}
	checkExpansionQueries(t, terms)
	for _, e := range terms {
		for _, q := range e.queries() {
			if _, err := reg.SearchFiles(ctx, q, 5); err != nil {
				t.Errorf("term %q: the engine rejected %q: %v", e.text, q, err)
			}
		}
	}
	// Unvalidated input to the exported search is validated first.
	if _, err := SearchExpansion(ctx, reg, ftsInjection, 5); err != nil {
		t.Errorf("SearchExpansion over the injection corpus: %v", err)
	}
}

func FuzzExpandCannotInjectFTSSyntax(f *testing.F) {
	for _, s := range ftsInjection {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		terms, _ := parseExpand("", []string{s})
		if len(terms) > 1 {
			t.Fatalf("one input became %d terms", len(terms))
		}
		checkExpansionQueries(t, terms)
	})
}

// The expansion fixture: a task that shares no word with the code it is
// about. Settle's file holds two of the expand terms; the banner's holds one.
var expansionTree = map[string]string{
	"billing/settle.go": `package billing

import "example.com/shop/ledger"

// Settle sends the authorised amount to the processor.
func Settle(amount int) error {
	ledger.Book(amount)
	return nil
}
`,
	"ledger/ledger.go": `package ledger

// Book records an amount.
func Book(amount int) {}
`,
	"marketing/banner.go": `package marketing

// RenderBanner draws the artwork for the spring settle-up sale.
func RenderBanner() {}
`,
	"go.mod": "module example.com/shop\n\ngo 1.22\n",
}

const expansionTask = "where do we charge the customer"

var expansionTerms = []string{"settle", "processor"}

func expansionFixture(t testing.TB) (*registry.Registry, *graph.Graph, int64) {
	t.Helper()
	root := t.TempDir()
	for p, body := range expansionTree {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return indexFixture(t, root)
}

func TestExpansionOnlyHitIsDiscoveryModeAgentExpansion(t *testing.T) {
	reg, g, run := expansionFixture(t)
	ctx := context.Background()

	plain, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: expansionTask})
	if err != nil {
		t.Fatal(err)
	}
	if itemNamed(plain, "Settle") != nil {
		t.Fatal("the fixture is wrong: the task's own words already admit Settle")
	}

	pack, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: expansionTask, Expand: expansionTerms})
	if err != nil {
		t.Fatal(err)
	}
	it := itemNamed(pack, "Settle")
	if it == nil {
		t.Fatalf("a file holding two expand terms was not admitted: %+v", pack.Items)
	}
	if it.DiscoveryMode != DiscoveryModeAgentExpansion {
		t.Errorf("discovery_mode = %q, want %q", it.DiscoveryMode, DiscoveryModeAgentExpansion)
	}
	if !strings.Contains(it.Why, `"processor" and "settle"`) || !strings.Contains(it.Why, "expand") {
		t.Errorf("the item's evidence does not list the expand terms it matched: %q", it.Why)
	}

	// The walk radiates from the expansion seed, and what it reaches is
	// found through an edge, with that edge's own confidence.
	book := itemNamed(pack, "Book")
	if book == nil {
		t.Fatalf("the graph walk did not radiate from the expansion seed: %+v", pack.Items)
	}
	if book.DiscoveryMode != "" || book.Confidence == "" || !strings.Contains(book.Why, "call graph") {
		t.Errorf("the reached item is not a graph item with its edge's confidence: %+v", book)
	}
	if notes := strings.Join(pack.Notes, "\n"); !strings.Contains(notes, `expand terms "processor" and "settle"`) {
		t.Errorf("no note says which expand terms were searched: %q", notes)
	}
}

func TestExpansionNeverSetsConfidence(t *testing.T) {
	ctx := context.Background()
	type tc struct {
		task   string
		expand []string
	}
	check := func(t *testing.T, reg *registry.Registry, g *graph.Graph, run int64, cases []tc) {
		t.Helper()
		for _, c := range cases {
			without, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: c.task})
			if err != nil {
				t.Fatal(err)
			}
			with, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: c.task, Expand: c.expand})
			if err != nil {
				t.Fatal(err)
			}
			before := map[string]string{}
			for _, it := range without.Items {
				before[it.Path+"#"+it.Name] = it.Confidence
			}
			for _, it := range with.Items {
				if it.DiscoveryMode == DiscoveryModeAgentExpansion && it.Confidence != "" {
					t.Errorf("%q %q: %s is an expansion lead with confidence %q", c.task, c.expand, it.Name, it.Confidence)
				}
				if it.Confidence == "exact" {
					t.Errorf("%q %q: %s claims exact with no compiler index", c.task, c.expand, it.Name)
				}
				// A confidence that differs is a graph path's: the walk from
				// an expansion seed reached the item by a shorter path,
				// whose edges set it. Nothing else may move one.
				if conf, ok := before[it.Path+"#"+it.Name]; ok && conf != it.Confidence &&
					!strings.Contains(it.Why, "through the call graph (path confidence "+it.Confidence+")") {
					t.Errorf("%q %q: the expand terms changed %s's confidence from %q to %q: %s",
						c.task, c.expand, it.Name, conf, it.Confidence, it.Why)
				}
			}
		}
	}

	reg, g, run := expansionFixture(t)
	check(t, reg, g, run, []tc{
		{expansionTask, expansionTerms},
		{expansionTask, []string{"Settle", "Book", "amount", "processor", "RenderBanner"}},
	})
	reg, g, run = paymentFixture(t)
	check(t, reg, g, run, []tc{
		{goldenTask, []string{"idempotency_key", "updateStatus", "findTransaction", "dedupe"}},
		{"why does the notification fire twice", []string{"NotificationService", "send", "callback", "duplicate"}},
		{"make the money flow robust", []string{"campaign", "clicks", "TransactionService", "status"}},
	})
}

// TestExpansionSingleTermDecoyNotAdmitted: the payment fixture's marketing
// decoy matches one task word; one expand term on top of it is half a term
// more, short of the two the text test needs.
func TestExpansionSingleTermDecoyNotAdmitted(t *testing.T) {
	reg, g, run := paymentFixture(t)
	ctx := context.Background()
	pack, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: goldenTask, Expand: []string{"campaign"}})
	if err != nil {
		t.Fatal(err)
	}
	if it := itemNamed(pack, "MarketingReport"); it != nil {
		t.Fatalf("the decoy was admitted on one expand term: %+v", it)
	}
	if itemNamed(pack, "CallbackController") == nil {
		t.Fatalf("CallbackController left the golden pack: %+v", pack.Items)
	}
	var reason string
	for _, ex := range pack.Excluded {
		if ex.Name == "MarketingReport" {
			reason = ex.Reason
		}
	}
	if !strings.Contains(reason, `expand term "campaign"`) || !strings.Contains(reason, "half a task term") {
		t.Errorf("the decoy's exclusion does not say why one expand term was not enough: %q", reason)
	}

	// And a file only one expand term finds is not admitted either.
	reg, g, run = expansionFixture(t)
	pack, err = NewAssembler().Assemble(ctx, reg, g, run, Request{Task: expansionTask, Expand: expansionTerms})
	if err != nil {
		t.Fatal(err)
	}
	if it := itemNamed(pack, "RenderBanner"); it != nil {
		t.Fatalf("a file holding one expand term was admitted: %+v", it)
	}
}

// failingTransport fails every request and counts them.
type failingTransport struct{ calls *int }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	*f.calls++
	return nil, errors.New("network use in an offline test")
}

func TestExpansionWorksWithSemanticDisabledAndOffline(t *testing.T) {
	calls := 0
	saved := http.DefaultTransport
	http.DefaultTransport = failingTransport{calls: &calls}
	t.Cleanup(func() { http.DefaultTransport = saved })

	reg, g, run := expansionFixture(t)
	ctx := context.Background()
	var first []byte
	for i := 0; i < 3; i++ {
		pack, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: expansionTask, Expand: expansionTerms})
		if err != nil {
			t.Fatal(err)
		}
		if itemNamed(pack, "Settle") == nil {
			t.Fatalf("with semantic search off the expand terms admitted nothing: %+v", pack.Items)
		}
		raw, err := json.Marshal(pack)
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = raw
		} else if string(raw) != string(first) {
			t.Fatalf("run %d differs:\n%s\n%s", i, first, raw)
		}
	}
	if calls != 0 {
		t.Errorf("assembling with expand terms made %d network requests", calls)
	}
}

func TestExpansionFusesWithSemanticDeterministically(t *testing.T) {
	reg, g, run := expansionFixture(t)
	ctx := context.Background()
	settle := symbolID(t, reg, run, "Settle")
	banner := symbolID(t, reg, run, "RenderBanner")
	sem := fakeSemantic{ids: []int64{banner, settle}}
	expand := []string{"settle", "processor", "amount", "artwork", "Settle", "spring"}

	want, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: expansionTask, Semantic: sem, Expand: expand})
	if err != nil {
		t.Fatal(err)
	}
	it := itemNamed(want, "Settle")
	if it == nil || it.DiscoveryMode != DiscoveryModeAgentExpansion || it.Confidence != "" {
		t.Fatalf("Settle is not an expansion lead with semantic search on: %+v", it)
	}
	if !strings.Contains(it.Why, "by meaning") || !strings.Contains(it.Why, "expand terms") {
		t.Errorf("the fused item's evidence does not name both signals: %q", it.Why)
	}
	wantJSON, _ := json.Marshal(want)

	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 50; i++ {
		shuffled := append([]string(nil), expand...)
		rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		got, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: expansionTask, Semantic: sem, Expand: shuffled})
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(got); string(raw) != string(wantJSON) {
			t.Fatalf("expand order %q changed the pack:\nwant %s\n got %s", shuffled, wantJSON, raw)
		}
	}
}

func TestNoExpandTermsIsByteIdentical(t *testing.T) {
	reg, g, run := paymentFixture(t)
	ctx := context.Background()
	for _, task := range []string{goldenTask, "refactor TransactionRepository.save to use a batch update"} {
		off, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: task})
		if err != nil {
			t.Fatal(err)
		}
		empty, err := NewAssembler().Assemble(ctx, reg, g, run, Request{Task: task, Expand: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(off)
		b, _ := json.Marshal(empty)
		if string(a) != string(b) {
			t.Fatalf("%q: an empty expand list changed the pack\n off: %s\nwith: %s", task, a, b)
		}
	}
}

func TestTextAdmitsCountsAnExpandTermAsHalf(t *testing.T) {
	for _, c := range []struct {
		user, expand int
		semantic     bool
		want         bool
	}{
		{2, 0, false, true},
		{1, 0, false, false},
		{1, 1, false, false}, // a task word and one guess: the decoy case
		{1, 2, false, true},
		{0, 1, false, false},
		{0, 2, false, true}, // two guesses on their own
		{0, 1, true, false}, // similarity and one guess
		{0, 2, true, true},
		{1, 0, true, true}, // the semantic rule as it was
	} {
		if got := TextAdmits(c.user, c.expand, c.semantic, 2); got != c.want {
			t.Errorf("TextAdmits(%d task, %d expand, semantic=%t) = %t, want %t", c.user, c.expand, c.semantic, got, c.want)
		}
	}
}

func TestPromptGroundingUsesExpandTerms(t *testing.T) {
	reg, g, run := expansionFixture(t)
	ctx := context.Background()
	find := func(spec PromptSpec, file string) *GroundedSymbol {
		for i := range spec.Symbols {
			if spec.Symbols[i].File == file {
				return &spec.Symbols[i]
			}
		}
		return nil
	}
	for _, fast := range []bool{true, false} {
		opts := PromptOptions{RawPrompt: expansionTask, Enabled: true, Mode: PromptModeAlways, FastColdStart: fast,
			Timeout: 5 * time.Second}
		plain, err := GroundPrompt(ctx, NewAssembler(), reg, g, run, opts)
		if err != nil {
			t.Fatal(err)
		}
		if find(plain, "billing/settle.go") != nil {
			t.Fatalf("fast=%t: the fixture is wrong: the prompt's own words ground settle.go: %+v", fast, plain.Symbols)
		}
		opts.Expand = expansionTerms
		spec, err := GroundPrompt(ctx, NewAssembler(), reg, g, run, opts)
		if err != nil {
			t.Fatal(err)
		}
		got := find(spec, "billing/settle.go")
		if got == nil {
			t.Fatalf("fast=%t: the expand terms grounded nothing: %+v (%s)", fast, spec.Symbols, spec.Reason)
		}
		if got.DiscoveryMode != DiscoveryModeAgentExpansion || got.Confidence != "" {
			t.Errorf("fast=%t: grounded expansion lead = %+v, want discovery_mode only", fast, *got)
		}
		if line := groundedCandidateLine(*got); !strings.Contains(line, "discovery_mode=agent_expansion") ||
			strings.Contains(line, "confidence") {
			t.Errorf("fast=%t: grounded line %q", fast, line)
		}
		if find(spec, "marketing/banner.go") != nil {
			t.Errorf("fast=%t: a file holding one expand term was grounded: %+v", fast, spec.Symbols)
		}
	}
}
