package pipeline

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// depEdges indexes testdata/fastapi-deps/<fixture> and returns every edge the
// dependency pass wrote, as "kind src -> dst@file [confidence]", where an
// endpoint is its signature and anything else the name below its file.
func depEdges(t *testing.T, fixture string) (*registry.Registry, int64, []string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join("testdata", "fastapi-deps", fixture)
	files := map[string]string{}
	if err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(p)
		rel, _ := filepath.Rel(src, p)
		files[filepath.ToSlash(rel)] = string(body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, files)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	return reg, runID, depEdgeLines(t, ctx, reg, runID)
}

func depEdgeLines(t *testing.T, ctx context.Context, reg *registry.Registry, runID int64) []string {
	t.Helper()
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	name := func(id int64) string {
		s := symbolByID(t, reg, runID, id)
		if s.Kind == model.KindEndpoint {
			return s.Name
		}
		file, below, _ := strings.Cut(s.FQN, ":")
		return below + "@" + file
	}
	var out []string
	for _, e := range edges {
		if !strings.HasPrefix(e.Evidence.Detail, registry.DependencyDetail) {
			continue
		}
		if e.Confidence == model.ConfidenceExact {
			t.Errorf("a dependency edge is exact: %+v", e)
		}
		out = append(out, string(e.Kind)+" "+name(e.SrcID)+" -> "+name(e.DstID)+" ["+string(e.Confidence)+"]")
	}
	sort.Strings(out)
	return out
}

func wantEdges(t *testing.T, got, want []string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("dependency edges:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Depends(instance): FastAPI calls the instance, so what runs is its class's
// __call__, the class's own or the one it inherits.
func TestFastAPIDependencyOnAnInstanceLinksToItsClassCall(t *testing.T) {
	_, _, got := depEdges(t, "callable-instance")
	wantEdges(t, got, []string{
		// bearer is a BearerScheme, which inherits Scheme.__call__.
		"CALLS current_user@app/main.py -> Scheme.__call__@app/security.py [high]",
		"CALLS read_me@app/main.py -> current_user@app/main.py [high]",
		// header is a HeaderScheme, which overrides it; Security is Depends with scopes.
		"CALLS read_key@app/main.py -> HeaderScheme.__call__@app/security.py [high]",
	})
}

// dependencies=[...] on APIRouter, on include_router and on FastAPI runs for
// every route of that router, and of the routers mounted beneath it.
func TestFastAPIRouterLevelDependenciesLinkToEveryRouteOfTheRouter(t *testing.T) {
	reg, runID, got := depEdges(t, "router-level")
	wantEdges(t, got, []string{
		// APIRouter(dependencies=[Depends(verify_token)]) in items.py
		"EXPOSES GET /items -> verify_token@app/deps.py [high]",
		"EXPOSES GET /items/{item_id} -> verify_token@app/deps.py [high]",
		// include_router(admin.router, dependencies=[verify_key, rate_limit])
		"EXPOSES POST /admin -> verify_key@app/deps.py [high]",
		"EXPOSES POST /admin -> rate_limit@app/deps.py [high]",
		// FastAPI(dependencies=[Depends(audit)]): the app's own route and
		// every router it includes.
		"EXPOSES GET / -> audit@app/deps.py [high]",
		"EXPOSES GET /items -> audit@app/deps.py [high]",
		"EXPOSES GET /items/{item_id} -> audit@app/deps.py [high]",
		"EXPOSES POST /admin -> audit@app/deps.py [high]",
		"EXPOSES GET /ping -> audit@app/deps.py [high]",
	})

	// A dependency is a guard of the route, not a second handler of it.
	report, err := reg.EndpointReport(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range report {
		if seen[e.Signature] {
			t.Errorf("%s is listed twice", e.Signature)
		}
		seen[e.Signature] = true
		if e.Signature == "POST /admin" {
			sort.Strings(e.Middleware)
			if e.Handler != "update_admin" || strings.Join(e.Middleware, ",") != "audit,rate_limit,verify_key" {
				t.Errorf("POST /admin: handler %q, guards %v", e.Handler, e.Middleware)
			}
		}
	}

	// Running the pass again changes nothing.
	if _, err := LinkPythonDependencies(context.Background(), reg, runID); err != nil {
		t.Fatal(err)
	}
	wantEdges(t, depEdgeLines(t, context.Background(), reg, runID), got)
}

// dependencies=[...] on one route's decorator, and a parameter typed with an
// Annotated alias that carries a Depends, in the alias's file and in another.
func TestFastAPIRouteLevelAndAliasDependencies(t *testing.T) {
	_, _, got := depEdges(t, "route-level")
	wantEdges(t, got, []string{
		"EXPOSES GET /guarded -> verify_token@app/deps.py [high]",
		"CALLS open_route@app/main.py -> get_db@app/deps.py [high]",
		"CALLS list_reports@app/reports.py -> get_db@app/deps.py [high]",
	})
}

// runsWith is RunsWith for the definition named name, as "name@file why",
// where why is route:<signature>, instance, call or direct.
func runsWith(t *testing.T, reg *registry.Registry, runID int64, name string) []string {
	t.Helper()
	ctx := context.Background()
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range syms {
		if s.Name != name || s.Kind == model.KindEndpoint {
			continue
		}
		links, err := reg.RunsWith(ctx, runID, s.ID, model.ConfidenceMedium, 8)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range links {
			why := "direct"
			switch {
			case l.Call:
				why = "call"
			case l.Instance:
				why = "instance"
			case l.Route != "":
				why = "route:" + l.Route
			}
			out = append(out, l.Name+"@"+l.FilePath+" "+why)
		}
	}
	sort.Strings(out)
	return out
}

// What the definition tool lists beside a definition: the dependencies that
// run for a handler through its route, and the class and __call__ behind a
// name bound to an instance.
func TestRunsWithListsRouteDependenciesAndInstanceCalls(t *testing.T) {
	reg, runID, _ := depEdges(t, "router-level")
	wantEdges(t, runsWith(t, reg, runID, "read_item"), []string{
		"audit@app/deps.py route:GET /items/{item_id}",
		"verify_token@app/deps.py route:GET /items/{item_id}",
	})
	wantEdges(t, runsWith(t, reg, runID, "ping"), []string{"audit@app/deps.py route:GET /ping"})
	wantEdges(t, runsWith(t, reg, runID, "verify_token"), nil)

	reg, runID, _ = depEdges(t, "callable-instance")
	wantEdges(t, runsWith(t, reg, runID, "header"), []string{
		"HeaderScheme@app/security.py instance",
		"__call__@app/security.py call",
	})
	wantEdges(t, runsWith(t, reg, runID, "read_me"), []string{"current_user@app/main.py direct"})
}
