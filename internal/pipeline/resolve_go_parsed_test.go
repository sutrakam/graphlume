package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// goParsedFixture is Go read by the parser alone (no type checker). Resp and
// Other both declare Size, so the name alone chooses neither; only what the
// source states about the receiver does.
func goParsedFixture() map[string]string {
	return map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"types.go": `package app

type Resp struct{}

func (r *Resp) Size() int { return 0 }

type Other struct{}

func (o *Other) Size() int { return 0 }

type Req struct{}

func newReq() *Req                  { return &Req{} }
func (q *Req) set(n int) *Req       { return q }
func (q *Req) Get() (*Resp, error)  { return &Resp{}, nil }
func (q *Req) Pair() (*Other, *Resp) { return nil, nil }

type Holder interface{ Value() any }

type RetryFunc func() bool

type Cfg struct{ Strategy func() int }

type Client struct{}

func (c *Client) Strategy() int { return 0 }
`,
		"use.go": `package app

func chained() {
	res, err := newReq().set(1).Get()
	_ = err
	res.Size()
}

func plain() {
	res, err := newReq().Get()
	_ = err
	res.Size()
}

func second() {
	_, x := newReq().Get()
	x.Size()
}

func paired() {
	a, b := newReq().Pair()
	a.Size()
	_ = b
}

func listed() {
	a, b := Resp{}, Other{}
	a.Size()
	b.Size()
}

func asserted(h Holder) {
	h.Value().(*Resp).Size()
}

func assertedVar(h Holder) {
	r, ok := h.Value().(*Other)
	_ = ok
	r.Size()
}

func converted() {
	f := RetryFunc(func() bool { return true })
	_ = f
}

func fieldCall() {
	cfg := lookup()
	cfg.Strategy()
}
`,
	}
}

// TestGoParsedMultiValueAndAssertions checks, without the Go type checker:
//   - `res, err := f()` types res by f's first result, from a plain call
//     and from a chain, and types no other name by it;
//   - `a, b := X{}, Y{}` types each name by its own value;
//   - `v.(*T).m()` and `r, ok := v.(*T)` are calls on T;
//   - a conversion to a named func type is not a call or a construction;
//   - a call whose name is also a field of the repository is not bound to the
//     one method of that name as "the only member".
func TestGoParsedMultiValueAndAssertions(t *testing.T) {
	got := langEdges(t, goParsedFixture())
	find := func(src, dst string, kind model.EdgeKind) []langEdge {
		var out []langEdge
		for _, e := range got {
			if e.Kind == kind && strings.HasSuffix(e.Src, src) && strings.HasSuffix(e.Dst, dst) {
				out = append(out, e)
			}
		}
		return out
	}
	strong := func(es []langEdge) bool {
		for _, e := range es {
			if e.Confidence.AtLeast(model.ConfidenceHigh) {
				return true
			}
		}
		return false
	}
	wants := [][2]string{
		{"use.go:chained", "types.go:Resp.Size"},
		{"use.go:plain", "types.go:Resp.Size"},
		{"use.go:paired", "types.go:Other.Size"},
		{"use.go:listed", "types.go:Resp.Size"},
		{"use.go:listed", "types.go:Other.Size"},
		{"use.go:asserted", "types.go:Resp.Size"},
		{"use.go:assertedVar", "types.go:Other.Size"},
	}
	for _, w := range wants {
		if es := find(w[0], w[1], model.EdgeCalls); !strong(es) {
			t.Errorf("%s -> %s not bound at high; got %v", w[0], w[1], es)
		}
	}
	forbid := [][2]string{
		{"use.go:chained", "types.go:Other.Size"},
		{"use.go:plain", "types.go:Other.Size"},
		{"use.go:second", "types.go:Resp.Size"},
		{"use.go:paired", "types.go:Resp.Size"},
		{"use.go:asserted", "types.go:Other.Size"},
		{"use.go:assertedVar", "types.go:Resp.Size"},
	}
	for _, f := range forbid {
		if es := find(f[0], f[1], model.EdgeCalls); strong(es) {
			t.Errorf("%s -> %s bound at high: %v", f[0], f[1], es)
		}
	}
	for _, kind := range []model.EdgeKind{model.EdgeCalls, model.EdgeInstantiates} {
		if es := find("use.go:converted", "types.go:RetryFunc", kind); len(es) > 0 {
			t.Errorf("a conversion recorded as %s: %v", kind, es)
		}
	}
	if es := find("use.go:fieldCall", "types.go:Client.Strategy", model.EdgeCalls); len(es) > 0 {
		t.Errorf("a call that may be of the field Strategy bound to the one method: %v", es)
	}
}
