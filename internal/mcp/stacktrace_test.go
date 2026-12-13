package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/tracelookup"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/stacktrace"
)

// seedChain holds svc/flow.go with middle at lines 20-30.
const flowPanic = `panic: boom

goroutine 1 [running]:
example.com/svc.middle(...)
	/app/svc/flow.go:25 +0x1d
example.com/vendor/lib.Do()
	/app/third_party/lib/do.go:7 +0x10
runtime.main()
	/usr/local/go/src/runtime/proc.go:283 +0x28
`

// TestStackTraceToolNamesThePrimarySuspect: over MCP the innermost owned
// frame is the first item, the structured result carries every frame, and
// the frames outside the repository are listed rather than dropped.
func TestStackTraceToolNamesThePrimarySuspect(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "stacktrace", map[string]any{"trace": flowPanic})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("stacktrace failed:\n%s", text)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.StackTrace == nil || r.StackTrace.Primary == nil {
		t.Fatalf("no structured stack trace or primary suspect:\n%s", raw)
	}
	p := r.StackTrace.Primary
	if p.Path != "svc/flow.go" || p.Symbol != "middle" || p.Status != tracelookup.StatusOwned {
		t.Errorf("primary = %+v", p)
	}
	if len(r.Items) == 0 || r.Items[0].Kind != "suspect" || r.Items[0].Name != "middle" {
		t.Fatalf("the first item is the suspect: %+v", r.Items)
	}
	if !strings.Contains(r.Summary, "Primary suspect: middle at svc/flow.go:25") {
		t.Errorf("summary: %s", r.Summary)
	}
	if r.StackTrace.External != 1 || r.StackTrace.Unmatched != 1 {
		t.Errorf("want the runtime frame external and the vendored frame unmatched: %+v", r.StackTrace)
	}
	kinds := map[string]bool{}
	for _, it := range r.Items {
		kinds[it.Kind] = true
		if it.Confidence == "exact" {
			t.Errorf("a frame claims exact: %+v", it)
		}
	}
	if !kinds["external_frame"] || !kinds["unmatched_frame"] {
		t.Errorf("frames outside the repository are listed: %v", kinds)
	}
}

// TestStackTraceToolRefusesOversizeAndEmpty: the 256 KB cap is a refusal with
// a remedy, and an empty trace is an argument error.
func TestStackTraceToolRefusesOversizeAndEmpty(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	big := strings.Repeat("x", stacktrace.MaxInputBytes+1)
	if res := callTool(t, fs.sess, "stacktrace", map[string]any{"trace": big}); !res.IsError ||
		!strings.Contains(resultText(res), "first exception line") {
		t.Errorf("an oversize trace must be refused with a remedy:\n%s", resultText(res))
	}
	if res := callTool(t, fs.sess, "stacktrace", map[string]any{"trace": "  "}); !res.IsError {
		t.Error("an empty trace must be refused")
	}
}

// TestStackTraceToolIsFullProfileOnly: no new tool joins the smaller
// profiles.
func TestStackTraceToolIsFullProfileOnly(t *testing.T) {
	parallelTest(t)
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPStandard, config.MCPCompact} {
		fs := newFullServer(t, seedChain, withProfile(p))
		res, err := fs.sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range res.Tools {
			if tool.Name == "stacktrace" {
				t.Errorf("profile %s exposes stacktrace", p)
			}
		}
	}
}
