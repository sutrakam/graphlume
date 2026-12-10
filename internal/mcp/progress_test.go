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
