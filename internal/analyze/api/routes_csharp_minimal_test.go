package api

import "testing"

// The minimal-API handler is normally a typed, multi-line lambda: the old
// reader named it `async`. `app.Map(pattern, handler)`, the any-method form,
// and MapMethods were not read at all.
func TestCSharpMinimalLambdasAndMap(t *testing.T) {
	src := `var app = builder.Build();
app.Map("/", () => Results.Redirect("/scalar/v1"));
app.MapMethods("/ping", new[] { "GET", "HEAD", "POST" }, Ping.Handle);

internal static class TodoApi
{
    public static RouteGroupBuilder MapTodos(this IEndpointRouteBuilder routes)
    {
        var group = routes.MapGroup("/todos");
        group.MapGet("/{id}", async Task<Results<Ok<TodoItem>, NotFound>> (TodoDbContext db, int id) =>
        {
            return await db.Todos.FindAsync(id) is TodoItem todo
                ? TypedResults.Ok(todo)
                : TypedResults.NotFound();
        });
        group.MapPost("login", Login);
        routes.MapGroup("/admin").MapDelete("/{id}", Remove);
        return group;
    }
}
`
	got := Extract("Todo.Api/Todos/TodoApi.cs", []byte(src))
	wantFacts(t, got,
		"2 ANY / csharp-minimal high",
		"3 GET /ping csharp-minimal high Handle",
		"3 POST /ping csharp-minimal high Handle",
		"10 GET /todos/{id} csharp-minimal high",
		"16 POST /todos/login csharp-minimal high Login",
		"17 DELETE /admin/{id} csharp-minimal high Remove",
	)
	for _, r := range got {
		if r.Line == 10 && (r.InlineStart != 10 || r.InlineEnd != 15) {
			t.Errorf("lambda span = %d-%d, want 10-15", r.InlineStart, r.InlineEnd)
		}
		if r.Line == 2 && (r.InlineStart != 2 || r.InlineEnd != 2) {
			t.Errorf("Map lambda span = %d-%d, want 2-2", r.InlineStart, r.InlineEnd)
		}
	}
}
