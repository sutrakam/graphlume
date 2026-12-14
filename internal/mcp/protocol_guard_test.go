package mcp

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestNoLoggingOrSamplingCapabilityUsed guards what MCP 2026-07-28 deprecated
// (SEP-2577): the server advertises neither logging nor sampling, on either
// protocol generation, and no production code sends a log message, asks the
// client to sample, or elicits. The one roots request left is the no-index
// server's, for clients before 2026-07-28 (serve_noindex.go).
func TestNoLoggingOrSamplingCapabilityUsed(t *testing.T) {
	parallelTest(t)
	full := newFullServer(t, seedPaymentGraph, withSessionMode(SessionModeStateless))
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return full.srv.SDK() },
		&sdk.StreamableHTTPOptions{Stateless: true})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	for _, version := range []string{"2026-07-28", "2025-11-25"} {
		c := sdk.NewClient(&sdk.Implementation{Name: "guard", Version: "1"}, nil)
		cs, err := c.Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: ts.URL, MaxRetries: -1},
			&sdk.ClientSessionOptions{ProtocolVersion: version})
		if err != nil {
			t.Fatalf("connect at %s: %v", version, err)
		}
		raw, err := json.Marshal(cs.InitializeResult().Capabilities)
		_ = cs.Close()
		if err != nil {
			t.Fatal(err)
		}
		var caps map[string]json.RawMessage
		if err := json.Unmarshal(raw, &caps); err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"logging", "sampling", "elicitation"} {
			if _, ok := caps[banned]; ok {
				t.Errorf("%s: the server advertises %q: %s", version, banned, raw)
			}
		}
		if _, ok := caps["tools"]; !ok {
			t.Errorf("%s: the server no longer advertises tools: %s", version, raw)
		}
	}

	// Calls that would send a log message, a sampling or an elicitation
	// request to the client, or ask it for roots.
	// A log message is ServerSession.Log with LoggingMessageParams; matching
	// the parameter type keeps slog's Log out of it.
	banned := regexp.MustCompile(`\.(CreateMessage|CreateMessageWithTools|Elicit|ListRoots)\(|(NewLoggingHandler|LoggingMessageParams)\b`)
	allowed := map[string]string{filepath.Join("internal", "cli", "serve_noindex.go"): "ListRoots"}
	repo := os.DirFS(filepath.Join("..", ".."))
	for _, dir := range []string{"internal", "cmd"} {
		err := fs.WalkDir(repo, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := fs.ReadFile(repo, path)
			if err != nil {
				return err
			}
			rel := filepath.FromSlash(path)
			for _, m := range banned.FindAllStringSubmatch(string(src), -1) {
				name := m[1] + m[2]
				if allowed[rel] == name {
					continue
				}
				t.Errorf("%s calls %s, which MCP 2026-07-28 deprecates (SEP-2577)", rel, name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
