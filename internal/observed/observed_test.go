package observed

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// pb is a tiny protobuf writer, enough to build a pprof profile.
type pb struct{ bytes.Buffer }

func (p *pb) varint(v uint64) {
	for v >= 0x80 {
		p.WriteByte(byte(v) | 0x80)
		v >>= 7
	}
	p.WriteByte(byte(v))
}

// num writes a varint field: wire type 0, so the key is the bare field shift.
func (p *pb) num(field int, v uint64) { p.varint(uint64(field) << 3); p.varint(v) }
func (p *pb) msg(field int, m *pb) {
	p.varint(uint64(field)<<3 | 2)
	p.varint(uint64(m.Len()))
	p.Write(m.Bytes())
}
func (p *pb) str(field int, s string) {
	p.varint(uint64(field)<<3 | 2)
	p.varint(uint64(len(s)))
	p.WriteString(s)
}
func (p *pb) packed(field int, vs ...uint64) {
	var inner pb
	for _, v := range vs {
		inner.varint(v)
	}
	p.msg(field, &inner)
}

// pprofFixture builds a gzipped profile with one stack, leaf first:
// retryCharge <- ChargeCard <- RefundCard, weighted 7 samples / 7000 ns.
func pprofFixture(t *testing.T) []byte {
	t.Helper()
	strs := []string{"", "samples", "count", "cpu", "nanoseconds",
		"example.com/shop/billing.retryCharge", "/src/shop/billing/charge.go",
		"example.com/shop/billing.ChargeCard",
		"example.com/shop/billing.RefundCard", "/src/shop/billing/refund.go",
		"example.com/shop/billing.ChargeCard.func1"}
	var p pb
	for _, ty := range [][2]uint64{{1, 2}, {3, 4}} {
		var vt pb
		vt.num(1, ty[0])
		vt.num(2, ty[1])
		p.msg(1, &vt)
	}
	var s pb
	s.packed(1, 1, 2, 3)
	s.packed(2, 7, 7000)
	p.msg(2, &s)
	for id, fn := range map[uint64]uint64{1: 1, 2: 2, 3: 3} {
		var line pb
		line.num(1, fn)
		var loc pb
		loc.num(1, id)
		loc.msg(4, &line)
		p.msg(4, &loc)
	}
	for _, f := range [][3]uint64{{1, 5, 6}, {2, 7, 6}, {3, 8, 9}} {
		var fn pb
		fn.num(1, f[0])
		fn.num(2, f[1])
		fn.num(4, f[2])
		p.msg(5, &fn)
	}
	for _, x := range strs {
		p.str(6, x)
	}
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = zw.Write(p.Bytes())
	_ = zw.Close()
	return z.Bytes()
}

func TestParsePprofCallPairs(t *testing.T) {
	b := pprofFixture(t)
	if got := Detect(b); got != SourcePprof {
		t.Fatalf("Detect = %s", got)
	}
	calls, err := Parse(SourcePprof, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d calls, want 2: %+v", len(calls), calls)
	}
	want := map[string]int64{"ChargeCard>retryCharge": 7000, "RefundCard>ChargeCard": 7000}
	for _, c := range calls {
		k := c.CallerName + ">" + c.CalleeName
		if want[k] != c.Weight || c.Calls != 7 {
			t.Errorf("%s: weight %d calls %d", k, c.Weight, c.Calls)
		}
		delete(want, k)
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
}

func TestParsePprofRejectsGarbage(t *testing.T) {
	if _, err := Parse(SourcePprof, []byte{0xff, 0xff, 0xff}); err == nil {
		t.Fatal("garbage parsed")
	}
}

func TestShortGoName(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/x/y.(*T).Run": "Run",
		"main.main":               "main",
		"pkg.Run.func1":           "Run",
		"pkg.Run.func1.2":         "Run",
		"pkg.Map[go.shape.int]":   "Map",
		"":                        "",
	} {
		if got := shortGoName(in); got != want {
			t.Errorf("shortGoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseCProfile(t *testing.T) {
	b, err := os.ReadFile("testdata/cprofile.prof")
	if err != nil {
		t.Fatal(err)
	}
	if got := Detect(b); got != SourceCProfile {
		t.Fatalf("Detect = %s", got)
	}
	calls, err := Parse(SourceCProfile, b)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, c := range calls {
		got[c.CallerName+">"+c.CalleeName] = c.Calls
	}
	if got["top>mid"] != 1 || got["mid>leaf"] != 3 {
		t.Errorf("calls = %v", got)
	}
	for k := range got {
		if strings.Contains(k, "<") {
			t.Errorf("a built-in leaked into the calls: %s", k)
		}
	}
	if _, err := Parse(SourceCProfile, b[:len(b)/2]); err == nil {
		t.Error("a truncated dump parsed")
	}
}

const cpuFixture = `{"nodes":[
 {"id":1,"callFrame":{"functionName":"(root)","url":""},"children":[2]},
 {"id":2,"callFrame":{"functionName":"handle","url":"file:///app/src/server.js"},"children":[3]},
 {"id":3,"callFrame":{"functionName":"render","url":"file:///app/src/view.js"},"children":[]}],
 "samples":[3,3,2],"timeDeltas":[10,10,10]}`

func TestParseCPUProfile(t *testing.T) {
	if got := Detect([]byte(cpuFixture)); got != SourceCPUProfile {
		t.Fatalf("Detect = %s", got)
	}
	calls, err := Parse(SourceCPUProfile, []byte(cpuFixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %+v", calls)
	}
	c := calls[0]
	if c.CallerName != "handle" || c.CalleeName != "render" || c.Calls != 2 || c.CalleeFile != "/app/src/view.js" {
		t.Errorf("call = %+v", c)
	}
}

func TestResolveNeedsOneMatchPerEnd(t *testing.T) {
	syms := []model.Symbol{
		{ID: 1, Kind: model.KindFunction, Name: "ChargeCard", FileID: 1},
		{ID: 2, Kind: model.KindFunction, Name: "retryCharge", FileID: 1},
		{ID: 3, Kind: model.KindFunction, Name: "dup", FileID: 1},
		{ID: 4, Kind: model.KindFunction, Name: "dup", FileID: 2},
	}
	paths := map[int64]string{1: "billing/charge.go", 2: "billing/other.go"}
	res := Resolve(syms, paths, []Call{
		{CallerName: "ChargeCard", CallerFile: "/src/shop/billing/charge.go", CalleeName: "retryCharge", Calls: 3, Weight: 30},
		{CallerName: "ChargeCard", CalleeName: "dup", Weight: 5},                                     // two symbols named dup
		{CallerName: "ChargeCard", CalleeName: "dup", CalleeFile: "/x/billing/other.go", Weight: 10}, // file picks one
		{CallerName: "ChargeCard", CalleeName: "gone", Weight: 1},
	})
	if len(res.Edges) != 2 || res.Unresolved != 2 {
		t.Fatalf("edges %d unresolved %d: %+v", len(res.Edges), res.Unresolved, res)
	}
	hot := Hotness(res.Edges)
	if hot[2] != 1 || hot[4] <= 0 || hot[4] >= 1 {
		t.Errorf("hotness = %v", hot)
	}
}

func TestSaveLoadReplacesSource(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "observed.db")
	if got, err := Load(ctx, path); err != nil || got != nil {
		t.Fatalf("missing db: %v %v", got, err)
	}
	a := []Call{{CallerName: "a", CalleeName: "b", Calls: 1, Weight: 5}}
	if err := Save(ctx, path, SourcePprof, a); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, path, SourceCPUProfile, []Call{{CallerName: "x", CalleeName: "y", Weight: 9}}); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, path, SourcePprof, []Call{{CallerName: "c", CalleeName: "d", Weight: 1}}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].CallerName != "x" || got[1].CallerName != "c" {
		t.Errorf("rows = %+v", got)
	}
}
