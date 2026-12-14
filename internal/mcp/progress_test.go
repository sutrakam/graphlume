package mcp

import (
	"context"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client that sends a progressToken receives notifications/progress while
// impact walks, tagged with that token.
func TestImpactSendsProgress(t *testing.T) {
	parallelTest(t)
	var mu sync.Mutex
	var got []*sdk.ProgressNotificationParams
	sess := newGraphTestServerClient(t, "", seedChargeSites, &sdk.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *sdk.ProgressNotificationClientRequest) {
			mu.Lock()
			got = append(got, r.Params)
			mu.Unlock()
		},
	})
	params := &sdk.CallToolParams{Name: "impact", Arguments: map[string]any{"symbol": "Charge"}}
	params.SetProgressToken("tok-1")
	res, err := sess.CallTool(context.Background(), params)
	if err != nil || res.IsError {
		t.Fatalf("impact failed: %v %s", err, resultText(res))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no notifications/progress received")
	}
	if got[0].ProgressToken != "tok-1" {
		t.Fatalf("token = %v, want tok-1", got[0].ProgressToken)
	}
}

// Without a progressToken the server sends nothing.
func TestImpactNoProgressWithoutToken(t *testing.T) {
	parallelTest(t)
	var mu sync.Mutex
	n := 0
	sess := newGraphTestServerClient(t, "", seedChargeSites, &sdk.ClientOptions{
		ProgressNotificationHandler: func(context.Context, *sdk.ProgressNotificationClientRequest) {
			mu.Lock()
			n++
			mu.Unlock()
		},
	})
	callTool(t, sess, "impact", map[string]any{"symbol": "Charge"})
	mu.Lock()
	defer mu.Unlock()
	if n != 0 {
		t.Fatalf("%d progress notifications without a token", n)
	}
}

// taint walks the call graph level by level and reports each one to a client
// that sent a progressToken; the progress value only ever rises.
func TestTaintSendsProgress(t *testing.T) {
	parallelTest(t)
	var mu sync.Mutex
	var got []*sdk.ProgressNotificationParams
	sess := newFullServerClient(t, seedTaint, &sdk.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *sdk.ProgressNotificationClientRequest) {
			mu.Lock()
			got = append(got, r.Params)
			mu.Unlock()
		},
	}).sess
	params := &sdk.CallToolParams{Name: "taint", Arguments: map[string]any{}}
	params.SetProgressToken("tok-t")
	res, err := sess.CallTool(context.Background(), params)
	if err != nil || res.IsError {
		t.Fatalf("taint failed: %v %s", err, resultText(res))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no notifications/progress received from taint")
	}
	last := -1.0
	for _, p := range got {
		if p.ProgressToken != "tok-t" || p.Progress <= last {
			t.Fatalf("token %v progress %v after %v: want tok-t and rising", p.ProgressToken, p.Progress, last)
		}
		last = p.Progress
	}
}

// hotspots reports each stage of its ranking to a client that sent a
// progressToken.
func TestHotspotsSendsProgress(t *testing.T) {
	parallelTest(t)
	var mu sync.Mutex
	n := 0
	hist := fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go"}},
	}
	sess := newFullServerClient(t, seedScope, &sdk.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *sdk.ProgressNotificationClientRequest) {
			mu.Lock()
			n++
			mu.Unlock()
		},
	}, withHistory(hist)).sess
	params := &sdk.CallToolParams{Name: "hotspots", Arguments: map[string]any{}}
	params.SetProgressToken("tok-h")
	res, err := sess.CallTool(context.Background(), params)
	if err != nil || res.IsError {
		t.Fatalf("hotspots failed: %v %s", err, resultText(res))
	}
	mu.Lock()
	defer mu.Unlock()
	if n == 0 {
		t.Fatal("no notifications/progress received from hotspots")
	}
}
