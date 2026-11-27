package partition

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

var realisticRefs = captest.Refs{Resolved: 80, Ambiguous: 5, Unresolved: 12, Pending: 3}

func targets(t *testing.T, deps capability.Deps, runID int64, names ...string) []capability.Target {
	t.Helper()
	out := make([]capability.Target, len(names))
	for i, n := range names {
		tgt, err := capability.ResolveTarget(context.Background(), deps, runID, n)
		if err != nil {
			t.Fatalf("resolve %s: %v", n, err)
		}
		out[i] = tgt
	}
	return out
}

func memberNames(p Partition) []string {
	out := make([]string, len(p.Members))
	for i, m := range p.Members {
		out[i] = m.Name
	}
	return out
}

func couplingStrings(p Partition) []string {
	out := make([]string, len(p.Couplings))
	for i, c := range p.Couplings {
		out[i] = string(c.Reason) + " " + c.A + " " + c.B
		if c.Via != "" {
			out[i] += " via " + c.Via
		}
	}
	return out
}

// coupledFixture has four groups of work that a partition must find, each held
// together by a different coupling, and one target nothing couples:
//
//	placeOrder, cancelOrder  both WRITE the orders table
//	placeOrder, validate     share orders/place.go
//	renderCart -> formatPrice  a direct high call
//	sendEmail, refund        both call fmtMoney, which the change set touches
//	audit                    only READS orders: reading couples nothing
func coupledFixture(tb testing.TB) (capability.Deps, int64) {
	tb.Helper()
	return captest.Build(tb,
		[]captest.Sym{
			captest.S(1, "placeOrder", "orders/place.go"),
			captest.S(2, "cancelOrder", "orders/cancel.go"),
			captest.S(3, "validate", "orders/place.go"),
			captest.S(4, "renderCart", "web/cart.go"),
			captest.S(5, "formatPrice", "web/price.go"),
			captest.S(6, "sendEmail", "notify/email.go"),
			captest.S(7, "refund", "billing/refund.go"),
			captest.S(8, "audit", "audit/audit.go"),
			captest.S(20, "orders", "db/schema.sql").WithKind("table"),
			captest.S(21, "fmtMoney", "util/money.go"),
			captest.S(22, "logLine", "util/log.go"),
		},
		[]captest.Edge{
			captest.E(1, 20).WithKind(model.EdgeWrites),
			captest.E(2, 20).WithKind(model.EdgeWrites).WithConf(model.ConfidenceExact),
			captest.E(8, 20).WithKind(model.EdgeReads),
			captest.E(4, 5),
			captest.E(6, 21),
			captest.E(7, 21),
			// Both call logLine, which the change does not touch: a shared
			// helper nobody changed couples nothing.
			captest.E(6, 22),
			captest.E(8, 22),
		},
		realisticRefs)
}

func TestPartitionDisjointAndTableCoupled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	deps, runID := coupledFixture(t)
	names := []string{"placeOrder", "cancelOrder", "validate", "renderCart", "formatPrice", "sendEmail", "refund", "audit"}

	rep, err := Analyze(ctx, deps, runID, targets(t, deps, runID, names...), Options{
		Changed:     []string{"util/money.go"},
		ChangedRead: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	var got [][]string
	for _, p := range rep.Partitions {
		got = append(got, memberNames(p))
	}
	want := [][]string{
		{"audit"},
		{"refund", "sendEmail"},
		{"cancelOrder", "placeOrder", "validate"},
		{"renderCart", "formatPrice"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("partitions = %v, want %v", got, want)
	}

	wantCouplings := [][]string{
		nil,
		{"shared_callee billing/refund.go#refund notify/email.go#sendEmail via util/money.go#fmtMoney"},
		{
			"same_file orders/place.go#placeOrder orders/place.go#validate via orders/place.go",
			"writes_same_table orders/cancel.go#cancelOrder orders/place.go#placeOrder via orders",
		},
		{"calls web/cart.go#renderCart web/price.go#formatPrice"},
	}
	for i, p := range rep.Partitions {
		if got := couplingStrings(p); !reflect.DeepEqual(got, wantCouplings[i]) && (len(got) > 0 || len(wantCouplings[i]) > 0) {
			t.Errorf("partition %d couplings:\n got %q\nwant %q", i+1, got, wantCouplings[i])
		}
		if p.IndependenceUnproven {
			t.Errorf("partition %d marked independence_unproven: %q", i+1, p.Reasons)
		}
		if p.ID != i+1 {
			t.Errorf("partition %d has id %d", i+1, p.ID)
		}
	}

	// The same targets in another order, and twice over, give the same
	// report byte for byte.
	shuffled := append([]string{"audit", "refund", "audit"}, names[:6]...)
	again, err := Analyze(ctx, deps, runID, targets(t, deps, runID, shuffled...), Options{
		Changed:     []string{"util/money.go"},
		ChangedRead: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, rep) {
		t.Errorf("report depends on target order:\n got %+v\nwant %+v", again, rep)
	}

	// Without fmtMoney in the change set, sendEmail and refund are apart.
	rep, err = Analyze(ctx, deps, runID, targets(t, deps, runID, "sendEmail", "refund"), Options{ChangedRead: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Partitions) != 2 {
		t.Errorf("a shared callee outside the change coupled two targets: %+v", rep.Partitions)
	}
}

// unprovenFixture has targets no strong edge couples, each of which a
// partition still cannot call independent of the others:
//
//	mystery   makes a call the index found candidates for and did not bind
//	scripted  is in a Python file, where most bindable references are unbound
//	caller -> callee  only a medium call links them
//	clean     nothing wrong with it
func unprovenFixture(tb testing.TB) (capability.Deps, int64) {
	tb.Helper()
	refs := realisticRefs
	refs.Named = []captest.NamedRef{
		{Name: "dispatch", Path: "svc/mystery.go", Line: 12, Resolution: registry.ResolutionAmbiguous},
		// Outside mystery's lines: not its call.
		{Name: "other", Path: "svc/mystery.go", Line: 40, Resolution: registry.ResolutionAmbiguous},
		{Name: "run", Path: "jobs/scripted.py", Line: 50, Resolution: registry.ResolutionAmbiguous},
		{Name: "run", Path: "jobs/scripted.py", Line: 51, Resolution: registry.ResolutionAmbiguous},
		{Name: "run", Path: "jobs/scripted.py", Line: 52, Resolution: registry.ResolutionResolved, Target: 2},
	}
	return captest.Build(tb,
		[]captest.Sym{
			captest.S(1, "mystery", "svc/mystery.go").Lines(10, 20),
			captest.S(2, "scripted", "jobs/scripted.py").Lines(1, 5),
			captest.S(3, "caller", "a/caller.go").Lines(1, 5),
			captest.S(4, "callee", "b/callee.go").Lines(1, 5),
			captest.S(5, "clean", "c/clean.go").Lines(1, 5),
		},
		[]captest.Edge{
			captest.E(3, 4).WithConf(model.ConfidenceMedium),
		},
		refs)
}

func TestPartitionMarksIndependenceUnproven(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	deps, runID := unprovenFixture(t)
	tgts := targets(t, deps, runID, "mystery", "scripted", "caller", "callee", "clean")

	rep, err := Analyze(ctx, deps, runID, tgts, Options{ChangedRead: true})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Partition{}
	for _, p := range rep.Partitions {
		if len(p.Members) != 1 {
			t.Fatalf("no strong edge couples these, yet partition %d holds %v", p.ID, memberNames(p))
		}
		byName[p.Members[0].Name] = p
	}
	wantReason := map[string]string{
		"mystery":  "1 outgoing call(s) the index found candidates for and did not bind",
		"scripted": "below the coverage floor",
		"caller":   "a medium-confidence call links a/caller.go#caller to b/callee.go#callee",
		"callee":   "a medium-confidence call links a/caller.go#caller to b/callee.go#callee",
	}
	for name, want := range wantReason {
		p := byName[name]
		if !p.IndependenceUnproven {
			t.Errorf("%s: not marked independence_unproven", name)
			continue
		}
		if !strings.Contains(strings.Join(p.Reasons, "\n"), want) {
			t.Errorf("%s: reasons %q do not say %q", name, p.Reasons, want)
		}
	}
	if p := byName["clean"]; p.IndependenceUnproven {
		t.Errorf("clean marked unproven: %q", p.Reasons)
	}

	// A change set that could not be read leaves every partition unproven:
	// a changed helper two targets share is not ruled out.
	rep, err = Analyze(ctx, deps, runID, tgts, Options{ChangedUnreadReason: "not a git repository"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rep.Partitions {
		if !p.IndependenceUnproven || !strings.Contains(strings.Join(p.Reasons, "\n"), "not a git repository") {
			t.Errorf("partition %v: unproven %t, reasons %q", memberNames(p), p.IndependenceUnproven, p.Reasons)
		}
	}

	// One partition claims no independence from anything.
	rep, err = Analyze(ctx, deps, runID, tgts[:1], Options{ChangedRead: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Partitions) != 1 || rep.Partitions[0].IndependenceUnproven {
		t.Errorf("a single partition: %+v", rep.Partitions)
	}
}
