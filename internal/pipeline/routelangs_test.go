package pipeline

import (
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func (h *harness) endpoints() []string {
	h.t.Helper()
	syms, err := h.reg.Symbols(h.t.Context(), h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	var names []string
	for _, s := range syms {
		if s.Kind == model.KindEndpoint {
			names = append(names, s.Name)
		}
	}
	slices.Sort(names)
	return names
}

// TestAnEditedControllerKeepsItsConventionPrefix: a C# edit writes the route
// as its file declares it, so the pass that adds the convention's prefix has
// to run again.
func TestAnEditedControllerKeepsItsConventionPrefix(t *testing.T) {
	controller := `using Microsoft.AspNetCore.Mvc;
[Route("user")]
public class UserController : Controller
{
    [HttpGet]
    public string GetCurrent() => null;
}
`
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			h := newHarness(t, map[string]string{
				"src/App/App.csproj": "<Project Sdk=\"Microsoft.NET.Sdk.Web\"></Project>\n",
				"src/App/Program.cs": `var builder = WebApplication.CreateBuilder(args);
builder.Services.AddMvc(opt =>
{
    opt.Conventions.Add(new ApiPrefix("api"));
});
`,
				"src/App/ApiPrefix.cs": `using Microsoft.AspNetCore.Mvc.ApplicationModels;
public class ApiPrefix(string prefix) : IApplicationModelConvention
{
    private readonly AttributeRouteModel _prefix = new(new RouteAttribute(prefix));
    public void Apply(ApplicationModel application) { }
}
`,
				"src/App/UserController.cs": controller,
			})
			h.resolveAll()
			if got := h.endpoints(); !slices.Equal(got, []string{"GET /api/user"}) {
				t.Fatalf("before the edit: %v", got)
			}
			h.write("src/App/UserController.cs", "// edited\n"+controller)
			h.syncWith(engine)
			if got := h.endpoints(); !slices.Equal(got, []string{"GET /api/user"}) {
				t.Errorf("after the edit: %v, want the convention's prefix kept", got)
			}
			h.write("src/App/Program.cs", "var builder = WebApplication.CreateBuilder(args);\n")
			h.syncWith(engine)
			if got := h.endpoints(); !slices.Equal(got, []string{"GET /user"}) {
				t.Errorf("after the convention is removed: %v", got)
			}
		})
	}
}

// TestAnEditMountsOnlyItsOwnLanguagesRoutes: a Python edit that touches
// routes leaves the other languages' mount passes alone, and a queue recorded
// before languages were still owes them all.
func TestAnEditMountsOnlyItsOwnLanguagesRoutes(t *testing.T) {
	h := newHarness(t, map[string]string{
		"app.py":           "from fastapi import FastAPI\nfrom users import router\napp = FastAPI()\napp.include_router(router, prefix='/api')\n",
		"users.py":         "from fastapi import APIRouter\nrouter = APIRouter()\n\n@router.get('/users')\ndef users():\n    pass\n",
		"web/app.js":       "const express = require('express')\nconst items = require('./items')\nconst app = express()\napp.use('/shop', items)\n",
		"web/items.js":     "const router = require('express').Router()\nrouter.get('/items', (req, res) => {})\nmodule.exports = router\n",
		"appsettings.json": "{}\n",
	})
	h.resolveAll()
	want := []string{"GET /api/users", "GET /shop/items"}
	if got := h.endpoints(); !slices.Equal(got, want) {
		t.Fatalf("endpoints = %v, want %v", got, want)
	}
	for path, lang := range map[string]registry.RouteLangs{
		"app.py": registry.RoutePython, "web/items.js": registry.RouteJS, "appsettings.json": registry.RouteCSharp,
	} {
		got := routeMountTouched(t.Context(), h.reg, h.runID, h.root, []FileChange{{Path: path, Kind: ChangeModified}})
		if got != lang {
			t.Errorf("an edit of %s touches the routes of %b, want %b", path, got, lang)
		}
	}
	for _, edit := range [][2]string{
		{"app.py", "from fastapi import FastAPI\nfrom users import router\napp = FastAPI()\napp.include_router(router, prefix='/v2')\n"},
		{"web/items.js", "const router = require('express').Router()\nrouter.get('/things', (req, res) => {})\nmodule.exports = router\n"},
	} {
		h.write(edit[0], edit[1])
		h.syncResolving()
	}
	want = []string{"GET /shop/things", "GET /v2/users"}
	if got := h.endpoints(); !slices.Equal(got, want) {
		t.Errorf("after an edit in each language: %v, want %v", got, want)
	}
	if !registry.RouteLangsAll.Has(registry.RouteJS) || registry.RoutePython.Has(registry.RouteJS) {
		t.Error("a queue recorded as owing every mount does not owe the Express ones, or a Python one does")
	}
}
