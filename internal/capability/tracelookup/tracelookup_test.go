package tracelookup_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tracelookup"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/stacktrace"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// shop is a small polyglot repository. Two files share the tail
// handler/handler.go, two files share pay/charge.go with different depths,
// and two Java classes share the file name OrderService.java in different
// packages: the shapes a stack-trace resolver must not guess between.
var shop = map[string]string{
	"go.mod": "module github.com/acme/shop\n\ngo 1.22\n",
	"internal/pay/charge.go": `package pay

import "errors"

// Charger takes payments.
type Charger struct{ limit int }

// Charge takes amount from the card.
func (c *Charger) Charge(amount int) error {
	if amount > c.limit {
		return errors.New("over limit")
	}
	return nil
}

// Checkout charges every amount.
func Checkout(c *Charger, amounts []int) error {
	for _, a := range amounts {
		if err := c.Charge(a); err != nil {
			return err
		}
	}
	return nil
}
`,
	"internal/pay/charge_test.go": `package pay

import "testing"

func TestCharge(t *testing.T) {
	c := &Charger{limit: 10}
	if err := c.Charge(5); err != nil {
		t.Fatal(err)
	}
}
`,
	"pay/charge.go":            "package pay\n\nfunc Charge() {}\n",
	"svc-a/handler/handler.go": "package handler\n\nfunc Handle() {}\n",
	"svc-b/handler/handler.go": "package handler\n\nfunc Handle() {}\n",
	"shop/orders.py": `"""Orders."""


def total(order):
    return sum(line.price for line in order.lines)


def place_order(order):
    amount = total(order)
    return amount
`,
	"src/orders/service.ts": `export class OrderService {
  place(id: string): string {
    if (!id) {
      throw new Error("no id");
    }
    return id;
  }
}
`,
	"svc-orders/src/main/java/com/shop/orders/OrderService.java": `package com.shop.orders;

public class OrderService {
    public void place(String id) {
        if (id == null) {
            throw new IllegalStateException("no id");
        }
    }
}
`,
	"svc-legacy/src/main/java/com/shop/legacy/OrderService.java": `package com.shop.legacy;

public class OrderService {
    public void place(String id) {
    }
}
`,
}

const goTrace = `panic: over limit

goroutine 1 [running]:
github.com/acme/shop/internal/pay.(*Charger).Charge(0x0, 0x64)
	/go/src/github.com/acme/shop/internal/pay/charge.go:11 +0x24
github.com/acme/shop/internal/pay.Checkout(...)
	/app/internal/pay/charge.go:19
main.main()
	/home/runner/work/shop/shop/cmd/shop/main.go:9 +0x2c
runtime.main()
	/usr/local/go/src/runtime/proc.go:283 +0x28
`

const javaTrace = `Exception in thread "main" java.lang.IllegalStateException: no id
	at com.shop.orders.OrderService.place(OrderService.java:6)
	at java.base/java.lang.Thread.run(Thread.java:833)
`

const pythonTrace = `Traceback (most recent call last):
  File "/srv/app/shop/orders.py", line 9, in place_order
    amount = total(order)
  File "/usr/lib/python3.12/site-packages/retry/api.py", line 33, in wrapper
    return f(*args)
  File "/srv/app/shop/orders.py", line 5, in total
    return sum(line.price for line in order.lines)
AttributeError: 'NoneType' object has no attribute 'price'
`

const v8Trace = `Error: no id
    at OrderService.place (/app/src/orders/service.ts:4:13)
    at Layer.handle [as handle_request] (/app/node_modules/express/lib/router/layer.js:95:5)
    at process.processTicksAndRejections (node:internal/process/task_queues:95:5)
`

// TestStackTraceResolverAllFourLanguages: a trace from each runtime names its
// innermost owned frame as the primary suspect, with the definition its line
// falls in, that definition's declaration, and the frames outside the
// repository listed as such rather than dropped.
func TestStackTraceResolverAllFourLanguages(t *testing.T) {
	ix := indexShop(t)
	cases := []struct {
		name, trace          string
		path, symbol, sig    string
		conf                 model.Confidence
		owned, external      int
		wantTest             string
		wantExternalFunction string
	}{
		{"go", goTrace, "internal/pay/charge.go", "Charge", "func (c *Charger) Charge(amount int) error",
			model.ConfidenceHigh, 2, 1, "TestCharge", "runtime.main"},
		{"java", javaTrace, "svc-orders/src/main/java/com/shop/orders/OrderService.java", "place", "public void place(String id)",
			model.ConfidenceHigh, 1, 1, "", "java.lang.Thread.run"},
		{"python", pythonTrace, "shop/orders.py", "total", "def total(order):",
			model.ConfidenceHigh, 2, 1, "", "wrapper"},
		{"v8", v8Trace, "src/orders/service.ts", "place", "place(id: string): string",
			model.ConfidenceHigh, 1, 2, "", "Layer.handle [as handle_request]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := ix.resolve(t, c.trace)
			p := rep.Primary
			if p == nil {
				t.Fatalf("no primary suspect: %+v", rep)
			}
			if p.Path != c.path || p.Symbol != c.symbol || p.Confidence != c.conf {
				t.Errorf("primary = %s %s (%s), want %s %s (%s); why: %s", p.Path, p.Symbol, p.Confidence, c.path, c.symbol, c.conf, p.Why)
			}
			if p.Signature != c.sig {
				t.Errorf("signature = %q, want %q", p.Signature, c.sig)
			}
			if p.Section != 0 || p.Position != firstOwned(rep) {
				t.Errorf("the primary is the innermost owned frame, got section %d position %d", p.Section, p.Position)
			}
			if rep.Owned != c.owned || rep.External != c.external {
				t.Errorf("owned %d external %d, want %d and %d", rep.Owned, rep.External, c.owned, c.external)
			}
			if !hasExternal(rep, c.wantExternalFunction) {
				t.Errorf("the external frame %s is not listed", c.wantExternalFunction)
			}
			if c.wantTest != "" && !hasTest(p.Tests, c.wantTest) {
				t.Errorf("tests of %s = %+v (%s), want %s", p.Symbol, p.Tests, p.TestsNote, c.wantTest)
			}
			for _, s := range rep.Sections {
				for _, f := range s.Frames {
					if f.Confidence == model.ConfidenceExact {
						t.Errorf("a frame claims exact: %+v", f)
					}
				}
			}
		})
	}
}

// TestJavaFrameResolvesByPackageClass: Java prints only OrderService.java.
// Two indexed files have that name; the frame's package picks one, where a
// match on the file name would have had to give up.
func TestJavaFrameResolvesByPackageClass(t *testing.T) {
	ix := indexShop(t)
	for _, c := range []struct{ trace, want string }{
		{"\tat com.shop.orders.OrderService.place(OrderService.java:6)\n", "svc-orders/src/main/java/com/shop/orders/OrderService.java"},
		{"\tat com.shop.legacy.OrderService.place(OrderService.java:4)\n", "svc-legacy/src/main/java/com/shop/legacy/OrderService.java"},
		// No file printed: the class names it.
		{"\tat com.shop.legacy.OrderService.place(Native Method)\n", "svc-legacy/src/main/java/com/shop/legacy/OrderService.java"},
	} {
		rep := ix.resolve(t, c.trace)
		f := rep.Sections[0].Frames[0]
		if f.Status != tracelookup.StatusOwned || f.Path != c.want || f.Match != tracelookup.MatchPackageClass {
			t.Errorf("%s resolved to %s (%s, %s), want %s", strings.TrimSpace(c.trace), f.Path, f.Status, f.Match, c.want)
		}
		if f.Symbol != "place" {
			t.Errorf("%s: symbol %q, want place", strings.TrimSpace(c.trace), f.Symbol)
		}
	}
	// A class in a package no indexed file is in is not matched by its file
	// name alone.
	rep := ix.resolve(t, "\tat com.other.OrderService.place(OrderService.java:6)\n")
	if f := rep.Sections[0].Frames[0]; f.Status != tracelookup.StatusUnmatched {
		t.Errorf("a class outside every indexed package is unmatched, got %s %s", f.Status, f.Path)
	}
}

// TestTraceStripsContainerPaths: container and CI prefixes are stripped by the
// longest suffix shared with an indexed file, never by a list of prefixes; the
// deeper internal/pay/charge.go wins over pay/charge.go.
func TestTraceStripsContainerPaths(t *testing.T) {
	ix := indexShop(t)
	for _, p := range []string{
		"/app/internal/pay/charge.go",
		"/go/src/github.com/acme/shop/internal/pay/charge.go",
		"/home/runner/work/shop/shop/internal/pay/charge.go",
		`C:\a\shop\shop\internal\pay\charge.go`,
		"/builds/acme/shop/internal/pay/charge.go",
		"internal/pay/charge.go",
	} {
		rep := ix.resolve(t, "goroutine 1 [running]:\ngithub.com/acme/shop/internal/pay.(*Charger).Charge(0x0)\n\t"+p+":11 +0x24\n")
		f := rep.Sections[0].Frames[0]
		if f.Status != tracelookup.StatusOwned || f.Path != "internal/pay/charge.go" || f.Match != tracelookup.MatchPathSuffix {
			t.Errorf("%s resolved to %q (%s, %s): %s", p, f.Path, f.Status, f.Match, f.Why)
		}
	}
	// Code deployed from a subdirectory: only part of the indexed path is in
	// the trace, so the match is partial and graded down.
	rep := ix.resolve(t, "Error: x\n    at OrderService.place (/app/orders/service.ts:4:13)\n")
	if f := rep.Sections[0].Frames[0]; f.Path != "src/orders/service.ts" || f.Match != tracelookup.MatchPartialSuffix ||
		f.Confidence != model.ConfidenceMedium {
		t.Errorf("a partial suffix is medium: %+v", f)
	}
	// Only the file name in common: low.
	rep = ix.resolve(t, "Traceback (most recent call last):\n  File \"/srv/orders.py\", line 5, in total\nE: x\n")
	if f := rep.Sections[0].Frames[0]; f.Path != "shop/orders.py" || f.Match != tracelookup.MatchFileName ||
		f.Confidence != model.ConfidenceLow {
		t.Errorf("a file-name-only match is low: %+v", f)
	}
}

// TestTraceAmbiguousSuffixListsBothCandidates: two indexed files sharing the
// suffix the trace names leave the frame unresolved with both, and no
// definition is chosen for it.
func TestTraceAmbiguousSuffixListsBothCandidates(t *testing.T) {
	ix := indexShop(t)
	rep := ix.resolve(t, "goroutine 1 [running]:\ngithub.com/acme/shop/handler.Handle()\n\t/app/handler/handler.go:3 +0x24\n")
	f := rep.Sections[0].Frames[0]
	want := []string{"svc-a/handler/handler.go", "svc-b/handler/handler.go"}
	if f.Status != tracelookup.StatusAmbiguous || !reflect.DeepEqual(f.Candidates, want) {
		t.Fatalf("want ambiguous with %v, got %s %v: %s", want, f.Status, f.Candidates, f.Why)
	}
	if f.SymbolID != 0 || f.Path != "" || rep.Primary != nil {
		t.Errorf("an ambiguous frame names no file or definition and is never the primary suspect: %+v", f)
	}
	if rep.Ambiguous != 1 {
		t.Errorf("ambiguous count %d", rep.Ambiguous)
	}
}

// TestResolveIsDeterministic: the same trace against the same index gives
// the same bytes.
func TestResolveIsDeterministic(t *testing.T) {
	ix := indexShop(t)
	all := goTrace + "\n" + javaTrace + "\n" + pythonTrace + "\n" + v8Trace
	a, _ := json.Marshal(ix.resolve(t, all))
	b, _ := json.Marshal(ix.resolve(t, all))
	if string(a) != string(b) {
		t.Error("two resolutions of one trace differ")
	}
}

// TestResolveWithoutGraphSaysTestsWereNotLookedUp: without the call graph the
// frames still resolve, and the missing tests are said to be not looked up,
// never "none".
func TestResolveWithoutGraphSaysTestsWereNotLookedUp(t *testing.T) {
	ix := indexShop(t)
	tr, err := stacktrace.Parse(goTrace)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := tracelookup.Resolve(context.Background(), ix.reg, capability.Deps{}, ix.runID, tr, tracelookup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Primary == nil || len(rep.Primary.Tests) != 0 || !strings.HasPrefix(rep.Primary.TestsNote, "not looked up") {
		t.Errorf("want no tests and a not-looked-up note, got %+v", rep.Primary)
	}
}

// ---------------------------------------------------------------- helpers

type index struct {
	reg   *registry.Registry
	deps  capability.Deps
	runID int64
}

func (ix index) resolve(t *testing.T, trace string) tracelookup.Report {
	t.Helper()
	tr, err := stacktrace.Parse(trace)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := tracelookup.Resolve(context.Background(), ix.reg, ix.deps, ix.runID, tr, tracelookup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func firstOwned(rep tracelookup.Report) int {
	for i, f := range rep.Sections[0].Frames {
		if f.Status == tracelookup.StatusOwned {
			return i
		}
	}
	return -1
}

func hasExternal(rep tracelookup.Report, fn string) bool {
	for _, s := range rep.Sections {
		for _, f := range s.Frames {
			if f.Function == fn && f.Status == tracelookup.StatusExternal {
				return true
			}
		}
	}
	return false
}

func hasTest(ts []tracelookup.Test, name string) bool {
	for _, t := range ts {
		if t.Name == name {
			return true
		}
	}
	return false
}

// indexShop builds a real, committed, resolved index of shop through the
// production pipeline, so frame lines meet the line ranges the parsers record.
func indexShop(t *testing.T) index {
	t.Helper()
	root := t.TempDir()
	for p, content := range shop {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	cfg := config.Defaults()
	cfg.RepoRoot = root
	walker, err := fs.NewWalker(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	sink := pipeline.NewRegistrySink(w)
	if _, err := pipeline.NewRunner(walker, pipeline.Options{Workers: 2}).Run(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.Resolve(ctx, reg, run.ID, pipeline.ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	return index{reg: reg, deps: capability.NewDeps(reg, graph.New(db)), runID: run.ID}
}
