package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// explore and overview read the endpoint report the server keeps, and the
// report is kept for one state of the index: the same list while the index
// stands, a fresh read once an update rewrites the run in place.
func TestEndpointReportIsReadOncePerIndexState(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedAPIShape)
	ctx := context.Background()
	run, err := fs.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}

	explore := func() string {
		return resultText(callTool(t, fs.sess, "explore", map[string]any{"name": "ListUsers"}))
	}
	if text := explore(); !strings.Contains(text, "GET /users") {
		t.Fatalf("explore does not list the route ListUsers serves:\n%s", text)
	}
	first, err := fs.srv.endpointReport(ctx, run.ID)
	if err != nil || len(first) != 1 {
		t.Fatalf("endpoint report: %v, %v", first, err)
	}
	if text := explore(); !strings.Contains(text, "GET /users") {
		t.Fatalf("the second explore lost the route:\n%s", text)
	}
	if text := resultText(callTool(t, fs.sess, "overview", map[string]any{})); !strings.Contains(text, "GET /users") {
		t.Errorf("overview does not name the route:\n%s", text)
	}
	again, _ := fs.srv.endpointReport(ctx, run.ID)
	if len(again) != 1 || &again[0] != &first[0] {
		t.Error("the report was read from the index again though the index did not change")
	}

	// An incremental update: the same run, its routes file gone.
	if err := fs.reg.DeleteFile(ctx, run.ID, "api/routes.go", registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	after, err := fs.srv.endpointReport(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Errorf("the report still lists the routes of a file the index dropped: %+v", after)
	}
	if text := resultText(callTool(t, fs.sess, "overview", map[string]any{})); strings.Contains(text, "GET /users") {
		t.Errorf("overview names a route the index no longer holds:\n%s", text)
	}
}
