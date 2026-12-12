package hookrouter

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

func TestReadRewriteConfig(t *testing.T) {
	c, err := parseConfig(`read_rewrite = "targeted"`)
	if err != nil || c.ReadRewrite != RewriteTargeted {
		t.Fatalf("%+v %v", c, err)
	}
	if DefaultConfig().ReadRewrite != RewriteOff {
		t.Fatal("the rewrite must be off by default")
	}
	if _, err := parseConfig(`read_rewrite = "always"`); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
}

// With a known target the Read is narrowed: same input keys plus offset and
// limit, a factual note, and NO permission decision.
func TestTargetedRewriteNarrowsWithoutDeciding(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{focus: map[string]int{hookledger.PathKey("big.go"): 85}})
	r.Config.ReadRewrite = RewriteTargeted
	in := sessionRead()
	in.ToolInput["extra"] = "kept"
	out, row, _ := r.Dispatch(context.Background(), in)
	if out == nil || out.Hook.Decision != "" {
		t.Fatalf("want a rewrite with no decision: %+v", out)
	}
	if out.Hook.Input["offset"] != 72 || out.Hook.Input["limit"] != 29 || out.Hook.Input["extra"] != "kept" || out.Hook.Input["file_path"] != "big.go" {
		t.Fatalf("updatedInput = %v", out.Hook.Input)
	}
	for _, want := range []string{"lines 72-100 of 900", "not read in full", "Refund"} {
		if !strings.Contains(out.Hook.Context, want) {
			t.Errorf("note lacks %q: %s", want, out.Hook.Context)
		}
	}
	if !row.Rewritten || row.Route != hookledger.RouteRead {
		t.Fatalf("row = %+v", row)
	}
}

// No target: the outline, with the Read narrowed to the file's first lines.
func TestTargetedRewriteWithoutFocusIsTheOutline(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{})
	r.Config.ReadRewrite = RewriteTargeted
	out, _, _ := r.Dispatch(context.Background(), sessionRead())
	if out == nil || out.Hook.Decision != "" || out.Hook.Input["offset"] != 1 || !strings.Contains(out.Hook.Context, "12-80  function") {
		t.Fatalf("%+v", out)
	}
}

func write(path string) Input {
	return Input{SessionID: "s1", ToolName: "Write", ToolInput: map[string]any{"file_path": path, "content": "x"}}
}

func TestWriteInterlock(t *testing.T) {
	h := hookledger.Hash("big.go")
	r := sessionRouter(t, &fakeLedger{narrowed: map[string]bool{h: true}})
	r.Config.ReadRewrite = RewriteTargeted
	out, _, record := r.Dispatch(context.Background(), write("big.go"))
	if out == nil || out.Hook.Decision != "deny" || !strings.Contains(out.Hook.Reason, "offset=1") || record {
		t.Fatalf("want a deny, unrecorded: %+v %v", out, record)
	}
	// The outline narrows a Read too, so the interlock holds with the rewrite
	// off; after a full Read, for another file, or with the Read guard off:
	// through.
	if out, _, _ := sessionRouter(t, &fakeLedger{narrowed: map[string]bool{h: true}}).Dispatch(context.Background(), write("big.go")); out == nil || out.Hook.Decision != "deny" {
		t.Errorf("rewrite off: %+v", out)
	}
	for name, c := range map[string]struct {
		r  *Router
		in Input
	}{
		"other file": {r, write("small.go")},
		"guard off": {func() *Router {
			x := sessionRouter(t, &fakeLedger{narrowed: map[string]bool{h: true}})
			x.Config.ReadGuard = false
			return x
		}(), write("big.go")},
		"cleared": {func() *Router { x := sessionRouter(t, &fakeLedger{}); x.Config.ReadRewrite = RewriteTargeted; return x }(), write("big.go")},
	} {
		if out, _, _ := c.r.Dispatch(context.Background(), c.in); out != nil {
			t.Errorf("%s: %+v", name, out)
		}
	}
}
