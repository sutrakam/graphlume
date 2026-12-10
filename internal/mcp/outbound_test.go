package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedOutbound(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	f := model.File{Path: "svc/client.go", Language: "go", ContentHash: "o1", ParseStatus: "ok"}
	id, _ := w.AddFile(ctx, &f)
	tf := model.File{Path: "svc/client_test.go", Language: "go", ContentHash: "o2", ParseStatus: "ok"}
	tid, _ := w.AddFile(ctx, &tf)
	for _, c := range []registry.ClientCall{
		{Method: "POST", Path: "/billing/charge", Client: "go-net-http", Line: 10, Confidence: model.ConfidenceHigh},
		{Method: "RPC", Path: "/users.UserService/Get", Client: "grpc", Line: 20, Confidence: model.ConfidenceHigh},
		{Method: "QUERY", Path: "/graphql", Client: "graphql", Line: 30, Confidence: model.ConfidenceMedium},
	} {
		if err := w.AddClientCall(ctx, id, c); err != nil {
			panic(err)
		}
	}
	if err := w.AddClientCall(ctx, tid, registry.ClientCall{Method: "GET", Path: "/fixture", Client: "fetch", Line: 5, Confidence: model.ConfidenceHigh}); err != nil {
		panic(err)
	}
	if err := w.Flush(ctx); err != nil {
		panic(err)
	}
}

func TestOutboundCallsListed(t *testing.T) {
	fs := newFullServer(t, seedOutbound, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "outbound"}))
	for _, want := range []string{"/billing/charge", "/users.UserService/Get", "/graphql", "via grpc", "via graphql", "svc/client.go"} {
		if !strings.Contains(text, want) {
			t.Errorf("outbound listing lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "/fixture") {
		t.Errorf("a call from a test file was listed:\n%s", text)
	}
	grpc := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "outbound", "kind": "grpc"}))
	if !strings.Contains(grpc, "UserService") || strings.Contains(grpc, "/billing/charge") {
		t.Errorf("kind=grpc did not filter:\n%s", grpc)
	}
}
