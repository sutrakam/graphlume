package mcp

import (
	"context"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// TestAuditVocabularyMatchesAdvertisedSchemas: every tool a server lists is in
// the vocabulary, with exactly the argument names its advertised input schema
// has. Without it the vocabulary could drift from the SDK's derivation and the
// log would start dropping real argument names, or keeping invented ones.
func TestAuditVocabularyMatchesAdvertisedSchemas(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	v := declaredVocabulary()
	for _, name := range append([]string{"graph", "graphlume"}, ConditionalTools()...) {
		if _, ok := v[name]; !ok {
			t.Errorf("%s is not in the vocabulary", name)
		}
	}
	for _, p := range []config.MCPProfile{config.MCPFull, config.MCPFrontdoor} {
		fs := newFullServer(t, nil, withProfile(p))
		inv, err := fs.srv.NewInvoker(ctx, "rest")
		if err != nil {
			t.Fatal(err)
		}
		tools, err := inv.Tools(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
			}
			if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
				t.Fatalf("%s: %v", tool.Name, err)
			}
			var advertised, declared []string
			for n := range schema.Properties {
				advertised = append(advertised, n)
			}
			for n := range v[tool.Name] {
				declared = append(declared, n)
			}
			sort.Strings(advertised)
			sort.Strings(declared)
			if _, ok := v[tool.Name]; !ok || strings.Join(advertised, ",") != strings.Join(declared, ",") {
				t.Errorf("%s/%s: advertised %v, vocabulary %v", p, tool.Name, advertised, declared)
			}
		}
		_ = inv.Close()
	}
}

// BenchmarkAuditRecordDeclaredCall is the cost Record adds to every call.
// Budget: under 10 µs/op.
func BenchmarkAuditRecordDeclaredCall(b *testing.B) {
	log := NewAuditLog(io.Discard)
	args := json.RawMessage(`{"name":"updateStatus","limit":3}`)
	b.ReportAllocs()
	for b.Loop() {
		log.Record(AuditEvent{Time: "2026-11-27T09:00:00Z", Transport: "mcp", Tool: "callers", Outcome: "ok", rawArgs: args})
	}
}

// BenchmarkBuildDeclaredVocabulary is paid once per process, when the first
// audit log is opened. Budget: under 500 ms/op.
func BenchmarkBuildDeclaredVocabulary(b *testing.B) {
	for b.Loop() {
		if _, err := buildDeclaredVocabulary(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
