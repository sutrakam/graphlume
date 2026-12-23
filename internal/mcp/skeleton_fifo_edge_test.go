//go:build unix

package mcp

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A FIFO in the repository must not block skeleton forever: opening it
// without a writer would hang the call (and the session) on a blocking open.
func TestEdgeSkeletonOnAFIFODoesNotBlock(t *testing.T) {
	parallelTest(t)
	root := edgeRepo(t)
	if err := syscall.Mkfifo(filepath.Join(root, "pipe.go"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	fs := newFullServer(t, seedChain, withRepoRoot(root))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: "skeleton", Arguments: map[string]any{"path": "pipe.go"}})
	if err != nil {
		dumpGoroutines(t)
		t.Fatalf("skeleton on a FIFO: %v", err)
	}
	if !res.IsError {
		t.Fatalf("a FIFO was served as a file: %s", resultText(res))
	}
}
