package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestFreshServesFullExcerpts: fresh: true is the way back to an excerpt the
// agent no longer holds. It serves the lines in full, and afterwards the
// session holds them again, so the next plain call points back once more.
func TestFreshServesFullExcerpts(t *testing.T) {
	parallelTest(t)
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"definition", map[string]any{"name": dedupSymbol}},
		{"explore", map[string]any{"name": dedupSymbol}},
		// Source is served only when asked for (line ranges have nothing to
		// withhold), and whole only at a budget that has room for it.
		{"context", map[string]any{"task": "change how the Ledger settle method works", "view": "bodies", "max_tokens": 8000}},
	} {
		tool, args := c.tool, c.args
		t.Run(tool, func(t *testing.T) {
			f := newDedupFixture(t)
			f.index(t, dedupPath, ledgerBody("v1", 40), 1, 40, dedupSymbol)
			sess := f.connect(t)
			withFresh := map[string]any{"fresh": true}
			for k, v := range args {
				withFresh[k] = v
			}

			_ = callTool(t, sess, tool, args)
			second := resultText(callTool(t, sess, tool, args))
			if !strings.Contains(second, pointerMark) {
				t.Fatalf("second %s call was not deduped:\n%s", tool, second)
			}
			if !strings.Contains(second, "fresh: true") {
				t.Fatalf("the pointer does not say how to get the lines back:\n%s", second)
			}

			fresh := resultText(callTool(t, sess, tool, withFresh))
			if strings.Contains(fresh, pointerMark) || !strings.Contains(fresh, "v1 line 05") {
				t.Fatalf("fresh: true withheld source:\n%s", fresh)
			}

			again := resultText(callTool(t, sess, tool, args))
			if !strings.Contains(again, pointerMark) {
				t.Fatalf("after a fresh answer the session holds the lines; the next call should point back:\n%s", again)
			}
		})
	}
}

// TestOnlyToolsTakingFreshWithhold: the pointer tells the agent to call again
// with fresh: true, so every tool whose answer can withhold an excerpt must
// take fresh, and no tool that never withholds advertises it.
func TestOnlyToolsTakingFreshWithhold(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedPaymentGraph)
	res, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"context": true, "explore": true, "definition": true}
	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		_, has := schema.Properties["fresh"]
		if has != want[tool.Name] {
			t.Errorf("%s takes fresh = %v, want %v", tool.Name, has, want[tool.Name])
		}
	}

	compact := newFullServer(t, seedPaymentGraph, func(d *Deps) { d.Config.MCPProfile = config.MCPCompact })
	got := resultText(callTool(t, compact.sess, "graphlume", map[string]any{"action": "explore", "name": "updateStatus", "fresh": true}))
	if strings.Contains(got, "error_code") {
		t.Fatalf("the front door refused fresh: %s", got)
	}
}

// TestDedupOffInStateless: a stateless HTTP server has no conversation to
// remember, so it never withholds an excerpt and keeps no ledger. The same
// calls over stateful HTTP are deduped, which shows the fixture would catch it.
func TestDedupOffInStateless(t *testing.T) {
	parallelTest(t)
	for _, c := range []struct {
		mode    SessionMode
		deduped bool
	}{
		{SessionModeStateless, false},
		{SessionModeHTTP, true},
	} {
		t.Run(string(c.mode), func(t *testing.T) {
			f := newDedupFixture(t, c.mode)
			f.index(t, dedupPath, ledgerBody("v1", 40), 1, 40, dedupSymbol)
			h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return f.srv.SDK() },
				&sdk.StreamableHTTPOptions{Stateless: c.mode == SessionModeStateless})
			ts := httptest.NewServer(h)
			t.Cleanup(ts.Close)
			cs := httpClient(t, ts.URL, "agent", "1", nil)

			args := map[string]any{"name": dedupSymbol}
			_ = callTool(t, cs, "definition", args)
			second := resultText(callTool(t, cs, "definition", args))
			if got := strings.Contains(second, pointerMark); got != c.deduped {
				t.Fatalf("second call withheld source = %v, want %v:\n%s", got, c.deduped, second)
			}
			f.srv.ledgers.mu.Lock()
			ledgers := len(f.srv.ledgers.byID)
			f.srv.ledgers.mu.Unlock()
			if !c.deduped && ledgers != 0 {
				t.Fatalf("a stateless server kept %d ledger(s)", ledgers)
			}
		})
	}
}
