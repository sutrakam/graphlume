package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A direct call goes through the usage middleware: it writes an audit line
// naming the tool, and the per-call deadline applies to it.
func TestCallDirectRunsMiddleware(t *testing.T) {
	var buf bytes.Buffer
	fs := newFullServer(t, seedChain, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	resp, raw, err := fs.srv.CallDirect(ctx, "callees", map[string]any{"name": "entry"})
	if err != nil {
		t.Fatal(err)
	}
	if resp == nil || !strings.Contains(resp.Summary, "entry") || len(raw) == 0 {
		t.Fatalf("no answer: %+v %q", resp, raw)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one audit line, got %d:\n%s", len(lines), buf.String())
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &ev); err != nil {
		t.Fatal(err)
	}
	if ev["tool"] != "callees" || ev["outcome"] != "ok" {
		t.Errorf("audit event does not describe the call: %s", lines[0])
	}

	// The deadline the server sets applies: an expired one is a timeout.
	old := defaultToolTimeout
	defaultToolTimeout = time.Nanosecond
	t.Cleanup(func() { defaultToolTimeout = old })
	_, _, err = fs.srv.CallDirect(ctx, "callees", map[string]any{"name": "entry"})
	var te *ToolError
	if !errors.As(err, &te) || !strings.Contains(te.Text, "error_code: timeout") {
		t.Errorf("an expired server deadline must surface as a timeout, got %v", err)
	}

	// An unknown tool is refused and recorded, as over the protocol.
	defaultToolTimeout = old
	if _, _, err := fs.srv.CallDirect(ctx, "no_such_tool", nil); !errors.Is(err, ErrUnknownTool) {
		t.Errorf("unknown tool: %v", err)
	}
}

// The answer a direct call returns is the answer the transport carries.
func TestCallDirectEqualsTransport(t *testing.T) {
	fs := newFullServer(t, seedChain)
	ctx := context.Background()
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"callees", map[string]any{"name": "entry"}},
		{"trace", map[string]any{"from": "entry", "to": "leaf"}},
		{"callees", map[string]any{"name": "noSuchSymbol"}},
	} {
		viaTransport := callTool(t, fs.sess, c.tool, c.args)
		_, raw, err := fs.srv.CallDirect(ctx, c.tool, c.args)
		if err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		var a, b any
		tb, _ := json.Marshal(viaTransport.StructuredContent)
		_ = json.Unmarshal(tb, &a)
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatal(err)
		}
		// Volatile fields (timings) are not part of the comparison.
		for _, m := range []any{a, b} {
			if mm, ok := m.(map[string]any); ok {
				delete(mm, "generated_at")
				// age_seconds counts whole seconds since the index was
				// built, so two calls can straddle a second boundary.
				if pv, ok := mm["provenance"].(map[string]any); ok {
					delete(pv, "age_seconds")
				}
			}
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s differs:\ntransport %s\ndirect    %s", c.tool, tb, raw)
		}
	}
}
