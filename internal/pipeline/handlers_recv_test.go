package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Several handler types share the method name Serve. A route that names
// `capture.Serve` is bound to CaptureHandler.Serve, not to whichever Serve the
// file declares first (that bound every route to Health.Serve before).
func recvTree() map[string]string {
	return map[string]string{
		"api/routes.go": `package api

import "net/http"

type Health struct{}

func (Health) Serve(w http.ResponseWriter, r *http.Request) {}

func Routes(mux *http.ServeMux) {
	capture := &CaptureHandler{}
	refund := &RefundHandler{}
	unknown := build()
	mux.HandleFunc("POST /capture", capture.Serve)
	mux.HandleFunc("POST /refund", refund.Serve)
	mux.HandleFunc("GET /healthz", Health{}.Serve)
	mux.HandleFunc("GET /unknown", unknown.Serve)
}
`,
		"api/capture.go": `package api

import "net/http"

type CaptureHandler struct{}

func (h *CaptureHandler) Serve(w http.ResponseWriter, r *http.Request) {}
`,
		"api/refund.go": `package api

import "net/http"

type RefundHandler struct{}

func (h *RefundHandler) Serve(w http.ResponseWriter, r *http.Request) {}
`,
	}
}

func exposesByEndpoint(t *testing.T, reg *registry.Registry, runID int64) map[string]string {
	t.Helper()
	ctx := context.Background()
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	eps, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := reg.LoadSymbolIndex(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn := map[int64]string{}
	for _, entries := range idx {
		for _, e := range entries {
			fqn[e.ID] = e.FQN
		}
	}
	out := map[string]string{}
	for _, e := range edges {
		if e.Kind != model.EdgeExposes {
			continue
		}
		for _, ep := range eps {
			if ep.SymbolID == e.SrcID {
				out[ep.Signature] = fqn[e.DstID]
			}
		}
	}
	return out
}

func TestRouteBindsToTheMethodOfTheTypeItNames(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, recvTree())
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	got := exposesByEndpoint(t, reg, runID)

	for route, want := range map[string]string{
		"POST /capture": "api/capture.go:CaptureHandler.Serve",
		"POST /refund":  "api/refund.go:RefundHandler.Serve",
		"GET /healthz":  "api/routes.go:Health.Serve",
	} {
		if got[route] != want {
			t.Errorf("%s exposes %q, want %q", route, got[route], want)
		}
	}
	// `unknown.Serve`: the file does not show unknown's type, and three types
	// have a Serve. No edge is better than a wrong one.
	if v, ok := got["GET /unknown"]; ok {
		t.Errorf("GET /unknown was bound to %q although its receiver type is not shown", v)
	}
}

// The incremental path must land where a full index does when the route's
// receiver changes.
func TestRouteReceiverEditsMatchAFullIndex(t *testing.T) {
	base := recvTree()
	edited := recvTree()
	edited["api/routes.go"] = `package api

import "net/http"

type Health struct{}

func (Health) Serve(w http.ResponseWriter, r *http.Request) {}

func Routes(mux *http.ServeMux) {
	capture := &RefundHandler{}
	mux.HandleFunc("POST /capture", capture.Serve)
}
`
	inc := oracleFull(t, base, false)
	inc.refreshTo(base, edited, false, nil)
	if !compareOracle(t, "route-receiver", inc, oracleFull(t, edited, false), registry.OracleOptions{}) {
		t.Fatal("editing the receiver a route names differs from the full index")
	}
}

// The endpoint report names a method handler by its owner and says how sure
// the binding is, so a page listing routes can tell the Serves apart.
func TestEndpointReportNamesTheHandlersOwner(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, recvTree())
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	eps, err := reg.EndpointReport(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"POST /capture": "CaptureHandler.Serve",
		"POST /refund":  "RefundHandler.Serve",
		"GET /healthz":  "Health.Serve",
	}
	for _, ep := range eps {
		w, ok := want[ep.Signature]
		if !ok {
			continue
		}
		delete(want, ep.Signature)
		if ep.HandlerOwner != w {
			t.Errorf("%s: handler owner %q, want %q", ep.Signature, ep.HandlerOwner, w)
		}
		if ep.Confidence == "" {
			t.Errorf("%s: no confidence on a bound handler", ep.Signature)
		}
	}
	for sig := range want {
		t.Errorf("%s: no endpoint in the report", sig)
	}
}

// A FastAPI route with a dependency is one route: the dependency is recorded
// as a second EXPOSES edge, but the report lists the route once, answered by
// its handler, with the dependency named as the guard that runs first.
func TestRouteWithADependencyIsListedOnce(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"app/routes.py": `from fastapi import APIRouter, Depends

router = APIRouter()


def require_token():
    pass


@router.get("/api/bank/requests", dependencies=[Depends(require_token)])
def list_requests():
    return []


@router.get("/api/bank/open")
def open_requests():
    return []
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	eps, err := reg.EndpointReport(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range eps {
		seen[e.Signature]++
		if e.Signature == "GET /api/bank/requests" {
			if e.Handler != "list_requests" {
				t.Errorf("handler = %q, want list_requests (the guard is not the handler)", e.Handler)
			}
			if len(e.Middleware) != 1 || e.Middleware[0] != "require_token" {
				t.Errorf("middleware = %v, want [require_token]", e.Middleware)
			}
		}
	}
	for sig, n := range seen {
		if n != 1 {
			t.Errorf("%s listed %d times, want once", sig, n)
		}
	}
	if len(seen) != 2 {
		t.Errorf("routes = %v, want the two declared", seen)
	}
}
