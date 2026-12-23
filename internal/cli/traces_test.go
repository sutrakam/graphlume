package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pprofBytes builds a gzipped pprof profile whose one stack, leaf first, is
// retryCharge <- ChargeCard <- RefundCard, the call chain writeHookProject has.
func pprofBytes(t *testing.T) []byte {
	t.Helper()
	var p bytes.Buffer
	varint := func(b *bytes.Buffer, v uint64) {
		for v >= 0x80 {
			b.WriteByte(byte(v) | 0x80)
			v >>= 7
		}
		b.WriteByte(byte(v))
	}
	num := func(b *bytes.Buffer, f int, v uint64) { varint(b, uint64(f)<<3); varint(b, v) }
	msg := func(b *bytes.Buffer, f int, m []byte) {
		varint(b, uint64(f)<<3|2)
		varint(b, uint64(len(m)))
		b.Write(m)
	}
	packed := func(vs ...uint64) []byte {
		var b bytes.Buffer
		for _, v := range vs {
			varint(&b, v)
		}
		return b.Bytes()
	}
	strs := []string{"", "cpu", "nanoseconds",
		"example.com/shop/billing.retryCharge", "/ci/work/billing/charge.go",
		"example.com/shop/billing.ChargeCard",
		"example.com/shop/billing.RefundCard", "/ci/work/billing/refund.go"}
	var vt bytes.Buffer
	num(&vt, 1, 1)
	num(&vt, 2, 2)
	msg(&p, 1, vt.Bytes())
	var s bytes.Buffer
	msg(&s, 1, packed(1, 2, 3))
	msg(&s, 2, packed(4200))
	msg(&p, 2, s.Bytes())
	for id := uint64(1); id <= 3; id++ {
		var line, loc bytes.Buffer
		num(&line, 1, id)
		num(&loc, 1, id)
		msg(&loc, 4, line.Bytes())
		msg(&p, 4, loc.Bytes())
	}
	for _, f := range [][3]uint64{{1, 3, 4}, {2, 5, 4}, {3, 6, 7}} {
		var fn bytes.Buffer
		num(&fn, 1, f[0])
		num(&fn, 2, f[1])
		num(&fn, 4, f[2])
		msg(&p, 5, fn.Bytes())
	}
	for _, x := range strs {
		msg(&p, 6, []byte(x))
	}
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = zw.Write(p.Bytes())
	_ = zw.Close()
	return z.Bytes()
}

func indexedHookProject(t *testing.T) (root, profile string) {
	t.Helper()
	root = isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index", "--full"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	profile = filepath.Join(t.TempDir(), "cpu.pprof")
	if err := os.WriteFile(profile, pprofBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, profile
}

// A Go profile's stacks become caller-to-callee edges between the indexed
// functions they name, matched through the repository-relative path of the
// machine-specific file the profiler printed.
func TestImportPprofEdges(t *testing.T) {
	parallelTest(t)
	root, profile := indexedHookProject(t)

	out, err := run(t, root, "--json", "traces", "import", profile)
	if err != nil {
		t.Fatalf("traces import: %v\n%s", err, out)
	}
	var resp struct {
		Format string `json:"format"`
		Edges  []struct {
			CallerID int64 `json:"caller_id"`
			CalleeID int64 `json:"callee_id"`
			Call     struct {
				CallerName string `json:"caller_name"`
				CalleeName string `json:"callee_name"`
				Weight     int64  `json:"weight"`
			} `json:"call"`
		} `json:"edges"`
		Unresolved int `json:"unresolved"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if resp.Format != "pprof" || len(resp.Edges) != 2 || resp.Unresolved != 0 {
		t.Fatalf("want 2 pprof edges, none unresolved:\n%s", out)
	}
	seen := map[string]int64{}
	for _, e := range resp.Edges {
		if e.CallerID == 0 || e.CalleeID == 0 {
			t.Errorf("an edge is not tied to indexed symbols: %+v", e)
		}
		seen[e.Call.CallerName+">"+e.Call.CalleeName] = e.Call.Weight
	}
	if seen["ChargeCard>retryCharge"] != 4200 || seen["RefundCard>ChargeCard"] != 4200 {
		t.Errorf("edges = %v", seen)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Join(root, ".graphlume", "index.db")), "observed.db")); err != nil {
		t.Errorf("observed.db was not written beside the index: %v", err)
	}
}

// Wherever an observed call is shown it carries its own tier, never one of
// the source-proof tiers, and the text says what that does and does not prove.
func TestObservedTierLabelled(t *testing.T) {
	parallelTest(t)
	root, profile := indexedHookProject(t)

	out, err := run(t, root, "traces", "import", profile)
	if err != nil {
		t.Fatalf("traces import: %v\n%s", err, out)
	}
	if !strings.Contains(out, "TIER") || strings.Count(out, "observed") < 2 {
		t.Errorf("each edge row should carry the observed tier:\n%s", out)
	}
	for _, proof := range []string{"exact", "high", "medium"} {
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "ChargeCard") && strings.Contains(line, proof) {
				t.Errorf("an observed edge is labelled %q: %s", proof, line)
			}
		}
	}
	if !strings.Contains(out, "does not prove") {
		t.Errorf("the answer should say what an observed call does not prove:\n%s", out)
	}

	out, err = run(t, root, "--json", "traces", "import", profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"tier": "observed"`) && !strings.Contains(out, `"tier":"observed"`) {
		t.Errorf("JSON edges carry tier=observed:\n%s", out)
	}
}

func TestImportRefusesAProfileWithNoCalls(t *testing.T) {
	parallelTest(t)
	root, _ := indexedHookProject(t)
	empty := filepath.Join(t.TempDir(), "empty.cpuprofile")
	if err := os.WriteFile(empty, []byte(`{"nodes":[{"id":1,"callFrame":{"functionName":"(root)"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "traces", "import", empty); err == nil {
		t.Fatalf("an empty profile imported:\n%s", out)
	}
}
