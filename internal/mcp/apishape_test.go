package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

const apiRoutesSrc = `package api

type User struct {
	ID    int    ` + "`json:\"id\"`" + `
	Name  string ` + "`json:\"name\"`" + `
	Email string ` + "`json:\"email\"`" + `
}

func ListUsers(w http.ResponseWriter, r *http.Request) {
	u := User{ID: 1}
	json.NewEncoder(w).Encode(u)
}
`

const apiClientSrc = `export async function load() {
  const res = await fetch("/users");
  const user = await res.json();
  return user.fullName + user.Email;
}
`

// seedAPIShape: GET /users served by ListUsers (which sends id, name, email)
// and one consumer in web/client.ts that reads fullName and email.
func seedAPIShape(ctx context.Context, reg *registry.Registry, runID int64) {
	seedAPIShapeSrc(ctx, reg, runID, apiRoutesSrc)
}

const apiOpaqueSrc = `package api

//
//
//
//
//
//

func ListUsers(w http.ResponseWriter, r *http.Request) {
	v := load(r)
	json.NewEncoder(w).Encode(v)
}
`

func seedAPIShapeSrc(ctx context.Context, reg *registry.Registry, runID int64, routesSrc string) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	api := model.File{Path: "api/routes.go", Language: "go", ContentHash: "a1", ParseStatus: "ok", SizeBytes: 400}
	apiID, _ := w.AddFile(ctx, &api)
	web := model.File{Path: "web/client.ts", Language: "typescript", ContentHash: "a2", ParseStatus: "ok", SizeBytes: 200}
	webID, _ := w.AddFile(ctx, &web)
	_ = w.IndexFileText(ctx, apiID, api.Path, routesSrc)
	_ = w.IndexFileText(ctx, webID, web.Path, apiClientSrc)
	add := func(fileID int64, kind model.EntityKind, name, fqn string, line, end int) int64 {
		s := model.Symbol{FileID: fileID, Kind: kind, Name: name, FQN: fqn,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	route := add(apiID, model.KindEndpoint, "GET /users", "api/routes.go#GET /users", 9, 9)
	handle := add(apiID, model.KindFunction, "ListUsers", "api/routes.go:ListUsers", 9, 12)
	add(apiID, model.KindClass, "User", "api/routes.go:User", 3, 7)
	src := add(webID, model.KindFunction, "load", "web/client.ts:load", 1, 5)
	_ = w.AddClientCall(ctx, webID, registry.ClientCall{Method: "GET", Path: "/users", Client: "fetch", SrcID: src, Line: 2, Confidence: model.ConfidenceHigh})
	_ = w.Flush(ctx)
	_ = w.Close()
	ev := model.Evidence{FilePath: api.Path, Range: model.Range{Start: model.Position{Line: 9}}, Source: model.SourceSourceCode}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		{SrcID: route, DstID: handle, Kind: model.EdgeExposes, Confidence: model.ConfidenceHigh, Evidence: ev},
	})
	if _, err := reg.BindClientCalls(ctx, runID); err != nil {
		panic(err)
	}
}

func TestShapeCheckMissingField(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedAPIShape, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "shape_check", "name": "GET /users"}))
	for _, want := range []string{`reads "fullName"`, "web/client.ts", `reads "Email"`, `the response has "email"`} {
		if !strings.Contains(text, want) {
			t.Errorf("shape_check lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, `reads "id"`) || strings.Contains(text, `reads "name"`) {
		t.Errorf("a field the handler sends was reported missing:\n%s", text)
	}
}

func TestAPIImpactListsConsumers(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedAPIShape, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "api_impact", "query": "/users"}))
	for _, want := range []string{"GET /users", "ListUsers", "load", "web/client.ts", "1 consumer(s)"} {
		if !strings.Contains(text, want) {
			t.Errorf("api_impact lacks %q:\n%s", want, text)
		}
	}
}

func TestShapeCheckUnknownRoute(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedAPIShape, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "shape_check", "name": "/nope"}))
	if !strings.Contains(text, "No route matching") {
		t.Errorf("want a no-route answer:\n%s", text)
	}
}

func TestShapeCheckUnknownLeadsAnswer(t *testing.T) {
	parallelTest(t)
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedAPIShapeSrc(ctx, reg, runID, apiOpaqueSrc)
	}
	fs := newFullServer(t, seed, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "shape_check", "name": "GET /users"}))
	if !strings.HasPrefix(firstLine(text), "UNKNOWN — ") {
		t.Errorf("an unchecked answer must start with UNKNOWN:\n%s", text)
	}
}
