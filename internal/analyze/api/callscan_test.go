package api

import (
	"strings"
	"testing"
)

func callNamed(t *testing.T, v *codeView, name string, nth int) (scanCall, int) {
	t.Helper()
	seen := 0
	for i, c := range v.allCalls() {
		if c.Name == name {
			if seen == nth {
				return c, i
			}
			seen++
		}
	}
	t.Fatalf("no call %q #%d", name, nth)
	return scanCall{}, -1
}

func argTexts(v *codeView, c scanCall) []string {
	var out []string
	for _, a := range c.Args {
		out = append(out, v.arg(a))
	}
	return out
}

func TestCallScanJSMultiLineAndInlineHandler(t *testing.T) {
	src := `// router.get('/commented', h)
const s = "router.get('/in-string', h)";
router.get(
  '/articles/:slug/comments',
  auth.optional,
  async (req, res, next) => {
    const c = await getComments(req.params.slug, req.auth?.user?.id);
    res.json({ comments: c });
  },
);
Router().use('/api', api).use(other);
`
	v := newCodeView(src, scanJS)
	get, _ := callNamed(t, v, "get", 0)
	if got := v.recv(get); got != "router" {
		t.Errorf("recv = %q", got)
	}
	if v.line(get.NameStart) != 3 {
		t.Errorf("the commented and quoted calls must not be read; first get at line %d", v.line(get.NameStart))
	}
	if len(get.Args) != 3 {
		t.Fatalf("args = %q", argTexts(v, get))
	}
	if p, ok := v.literal(get.Args[0]); !ok || p != "/articles/:slug/comments" {
		t.Errorf("path = %q %v", p, ok)
	}
	if v.funcLiteral(get.Args[1]) || !v.funcLiteral(get.Args[2]) {
		t.Errorf("only the arrow is a function literal")
	}
	if s, e := v.inlineSpan(get.Args[2]); s != 6 || e != 9 {
		t.Errorf("inline span = %d-%d", s, e)
	}
	use2, i2 := callNamed(t, v, "use", 1)
	if use2.Prev < 0 || v.allCalls()[use2.Prev].Name != "use" {
		t.Fatalf("second use is chained on the first")
	}
	ch := v.chain(i2)
	if len(ch) != 3 || v.allCalls()[ch[0]].Name != "Router" {
		t.Errorf("chain = %v", ch)
	}
}

func TestCallScanRustChainAndGenerics(t *testing.T) {
	src := `pub fn router() -> Router {
    Router::new()
        .route(
            "/api/articles/:slug/comments/:comment_id",
            delete(comments::delete_comment),
        )
        .route("/api/user", get(get_current_user).put(update_user))
        .nest("/x", other::router())
}
fn f<'a>(x: &'a str) -> char { 'c' }
`
	v := newCodeView(src, scanRust)
	r0, _ := callNamed(t, v, "route", 0)
	if p, ok := v.literal(r0.Args[0]); !ok || p != "/api/articles/:slug/comments/:comment_id" {
		t.Errorf("path = %q %v", p, ok)
	}
	del, _ := callNamed(t, v, "delete", 0)
	if lastPathIdent(v.arg(del.Args[0])) != "delete_comment" {
		t.Errorf("handler = %q", v.arg(del.Args[0]))
	}
	put, _ := callNamed(t, v, "put", 0)
	if put.Prev < 0 || v.allCalls()[put.Prev].Name != "get" {
		t.Errorf("put is chained on get")
	}
	nest, in := callNamed(t, v, "nest", 0)
	if got := len(v.chain(in)); got != 4 {
		t.Errorf("chain length = %d", got)
	}
	if nest.Parent != -1 {
		t.Errorf("nest has no enclosing call")
	}
}

func TestCallScanCSharpTypedLambda(t *testing.T) {
	src := `group.MapGet("/{id}", async Task<Results<Ok<TodoItem>, NotFound>> (TodoDbContext db, int id) =>
{
    return await db.Todos.FindAsync(id);
});
app.MapPost<Todo>("/x", Handlers.Create);
var s = @"app.MapGet(""/no"", h)";
`
	v := newCodeView(src, scanCSharp)
	get, _ := callNamed(t, v, "MapGet", 0)
	if len(get.Args) != 2 || !v.funcLiteral(get.Args[1]) {
		t.Fatalf("args = %q", argTexts(v, get))
	}
	post, _ := callNamed(t, v, "MapPost", 0)
	if post.Generic != "Todo" || v.funcLiteral(post.Args[1]) {
		t.Errorf("generic = %q", post.Generic)
	}
	for _, c := range v.allCalls() {
		if c.Name == "MapGet" && strings.Contains(v.arg(c.Args[0]), "no") {
			t.Errorf("a call inside a verbatim string was read")
		}
	}
}

func TestCallScanKotlinBlocks(t *testing.T) {
	src := `fun Application.configureRouting() {
    routing {
        route("/wish") {
            get("list") {
                call.respond(ctl.getWishList())
            }
            post {
                ctl.make()
            }
        }
    }
}
`
	v := newCodeView(src, scanKotlin)
	get, _ := callNamed(t, v, "get", 0)
	if get.BlockOpen < 0 || get.Parent < 0 || v.allCalls()[get.Parent].Name != "route" {
		t.Fatalf("get has a block and sits in route: %+v", get)
	}
	post, _ := callNamed(t, v, "post", 0)
	if post.BlockOpen < 0 || len(post.Args) != 0 || v.allCalls()[post.Parent].Name != "route" {
		t.Errorf("post { } is a call with a block inside route: %+v", post)
	}
	route, _ := callNamed(t, v, "route", 0)
	if v.allCalls()[route.Parent].Name != "routing" {
		t.Errorf("route sits in routing")
	}
}

func TestCallScanGoFuncLiteral(t *testing.T) {
	src := "r.With(paginate).Get(\"/\", func(w http.ResponseWriter, r *http.Request) {\n\tlist(w)\n})\nx := `r.Get(\"/raw\", h)`\n"
	v := newCodeView(src, scanGo)
	get, _ := callNamed(t, v, "Get", 0)
	if !v.funcLiteral(get.Args[1]) || v.allCalls()[get.Prev].Name != "With" {
		t.Errorf("Get(func literal) chained on With: %+v", get)
	}
	if n := len(v.allCalls()); n != 3 {
		t.Errorf("calls = %d, want With, Get, list", n)
	}
}
