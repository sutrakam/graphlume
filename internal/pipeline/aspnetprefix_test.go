package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// An IApplicationModelConvention that roots every controller under a prefix
// (configured, with a literal fallback) puts that prefix on the controller
// routes of its project, and not on a minimal-API route.
func TestASPNetConventionPrefix(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Conduit/Conduit.csproj": "<Project Sdk=\"Microsoft.NET.Sdk.Web\"></Project>\n",
		"src/Conduit/Program.cs": `var builder = WebApplication.CreateBuilder(args);
builder.Services.AddMvc(opt =>
{
    opt.Conventions.Add(
        new ApiRoutePrefixConvention(builder.Configuration["ApiPrefix"] ?? "api")
    );
});
var app = builder.Build();
app.MapGet("/health", () => "ok");
`,
		"src/Conduit/Infrastructure/ApiRoutePrefixConvention.cs": `using Microsoft.AspNetCore.Mvc.ApplicationModels;
public class ApiRoutePrefixConvention(string prefix) : IApplicationModelConvention
{
    private readonly AttributeRouteModel _prefix = new(new RouteAttribute(prefix));
    public void Apply(ApplicationModel application) { }
}
`,
		"src/Conduit/Features/Users/UserController.cs": `using Microsoft.AspNetCore.Mvc;
[Route("user")]
public class UserController : Controller
{
    [HttpGet]
    public Task<UserEnvelope> GetCurrent() => null;
}
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range syms {
		if s.Kind == model.KindEndpoint {
			names = append(names, s.Name)
		}
	}
	sort.Strings(names)
	want := []string{"GET /api/user", "GET /health"}
	if len(names) != 2 || names[0] != want[0] || names[1] != want[1] {
		t.Fatalf("endpoints = %v, want %v", names, want)
	}
}
