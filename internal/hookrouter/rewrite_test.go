package hookrouter

import (
	"context"
	"os"
	"path/filepath"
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

// narrowedRouter is a router whose session has read big.go only narrowed.
func narrowedRouter(t *testing.T) (*Router, *fakeLedger) {
	l := &fakeLedger{}
	r := sessionRouter(t, l)
	l.narrowed = map[string]bool{key(r, "big.go"): true}
	return r, l
}

func TestWriteInterlock(t *testing.T) {
	r, _ := narrowedRouter(t)
	r.Config.ReadRewrite = RewriteTargeted
	out, row, record := r.Dispatch(context.Background(), write("big.go"))
	if out == nil || out.Hook.Decision != "deny" || !strings.Contains(out.Hook.Reason, "no offset or limit") {
		t.Fatalf("want a deny: %+v", out)
	}
	// Kept, so the next one can be told from the first; not as a saving.
	if !record || !row.WriteDenied || row.Hash != key(r, "big.go") || row.Raw != 0 || row.Compressed != 0 {
		t.Fatalf("row %+v record %v", row, record)
	}
	// The outline narrows a Read too, so the interlock holds with the rewrite
	// off; after a full Read, for another file, or with the Read guard off:
	// through.
	if x, _ := narrowedRouter(t); true {
		if out, _, _ := x.Dispatch(context.Background(), write("big.go")); out == nil || out.Hook.Decision != "deny" {
			t.Errorf("rewrite off: %+v", out)
		}
	}
	for name, c := range map[string]struct {
		r  *Router
		in Input
	}{
		"other file": {r, write("small.go")},
		"guard off": {func() *Router {
			x, _ := narrowedRouter(t)
			x.Config.ReadGuard = false
			return x
		}(), write("big.go")},
		"cleared": {func() *Router { x := sessionRouter(t, &fakeLedger{}); x.Config.ReadRewrite = RewriteTargeted; return x }(), write("big.go")},
	} {
		if out, _, record := c.r.Dispatch(context.Background(), c.in); out != nil || record {
			t.Errorf("%s: %+v %v", name, out, record)
		}
	}
}

// TOK F1: a relative path, a dotted one and the absolute one are one file to
// the ledger, with the call's cwd or without it.
func TestWriteInterlockPathsHitOneLedgerEntry(t *testing.T) {
	r, _ := narrowedRouter(t)
	abs := filepath.Join(r.Root, "big.go")
	sub := filepath.Join(r.Root, "pkg")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ cwd, path string }{
		{"", "big.go"}, {"", "./big.go"}, {"", abs}, {r.Root, "big.go"}, {r.Root, abs},
		{sub, "../big.go"}, {sub, abs}, {"", filepath.Join(r.Root, "pkg", "..", "big.go")},
	} {
		in := write(c.path)
		in.CWD = c.cwd
		out, row, _ := r.Dispatch(context.Background(), in)
		if out == nil || out.Hook.Decision != "deny" || row.Hash != key(r, "big.go") {
			t.Errorf("cwd %q path %q: want a deny under the one key, got %+v (key %s)", c.cwd, c.path, out, row.Hash)
		}
		// A Read is kept under the same key, so the two rules agree.
		rd := Input{SessionID: "s1", CWD: c.cwd, ToolName: "Read", ToolInput: map[string]any{"file_path": c.path}}
		if _, row, _ := r.Dispatch(context.Background(), rd); row.Hash != key(r, "big.go") {
			t.Errorf("cwd %q path %q: the Read's key is not the Write's", c.cwd, c.path)
		}
	}
	// The same name in another directory is another file.
	in := write("big.go")
	in.CWD = sub
	if out, _, _ := r.Dispatch(context.Background(), in); out != nil {
		t.Errorf("pkg/big.go was taken for big.go: %+v", out)
	}
}

// TOK F1: the second Write of the same file is let through with a note, not
// denied again: it decides no permission and changes no input.
func TestSecondWriteAfterADenyIsAllowedWithANote(t *testing.T) {
	r, l := narrowedRouter(t)
	l.wdenied = map[string]bool{key(r, "big.go"): true}
	out, _, record := r.Dispatch(context.Background(), write("./big.go"))
	if out == nil || out.Hook.Decision != "" || out.Hook.Input != nil || record {
		t.Fatalf("want a note and no decision, unrecorded: %+v %v", out, record)
	}
	for _, want := range []string{"big.go", "narrowed", "whole file", "denied once"} {
		if !strings.Contains(out.Hook.Context, want) {
			t.Errorf("the note lacks %q: %s", want, out.Hook.Context)
		}
	}
	// A deny on record for a file since read whole says nothing.
	l.narrowed = nil
	if out, _, _ := r.Dispatch(context.Background(), write("big.go")); out != nil {
		t.Fatalf("%+v", out)
	}
}
