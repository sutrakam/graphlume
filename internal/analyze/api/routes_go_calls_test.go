package api

import "testing"

// An application that builds its echo router in its own package
// (`r := router.New()`, returning *echo.Echo) grouped it in main, and the
// group was not taken for a router: the /api prefix never reached the
// handler package's routes.
func TestGoRoutersWrapperConstructorGroup(t *testing.T) {
	main := `package main

func main() {
	r := router.New()
	v1 := r.Group("/api")
	h := handler.NewHandler(us, as)
	h.Register(v1)
}
`
	f := GoRouters([]byte(main))
	var got []GoRouterVar
	for _, c := range f.Funcs["main"].Calls {
		if c.Qual == "h" && c.Func == "Register" {
			got = append(got, c.Arg)
		}
	}
	if len(got) != 1 || got[0] != (GoRouterVar{Root: "r", Prefix: "/api"}) {
		t.Fatalf("h.Register args = %+v, want one under /api", got)
	}
}

// chi's r.With(mw).Get(...) is a route on r with route-level middleware, and
// a func literal handler has a span rather than the name "func".
func TestChiWithAndInlineHandler(t *testing.T) {
	src := `package main

func main() {
	r := chi.NewRouter()
	r.Get("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("pong"))
	})
	r.Route("/articles", func(r chi.Router) {
		r.With(paginate).Get("/", listArticles)
	})
}
`
	got := Extract("main.go", []byte(src))
	var ping, list *Route
	for k := range got {
		switch got[k].Path {
		case "/ping":
			ping = &got[k]
		case "/articles":
			list = &got[k]
		}
	}
	if ping == nil || ping.Handler != "" || ping.InlineStart != 5 || ping.InlineEnd != 7 {
		t.Errorf("GET /ping = %+v, want an inline handler spanning 5-7", ping)
	}
	// The literal's columns: from `func` on line 5 to one past the `}` that
	// closes it on line 7, so the route call before it is not inside.
	if ping != nil && (ping.InlineStartCol != 16 || ping.InlineEndCol != 2) {
		t.Errorf("GET /ping inline columns %d-%d, want 16-2", ping.InlineStartCol, ping.InlineEndCol)
	}
	if list == nil || list.Handler != "listArticles" || len(list.Middlewares) == 0 || list.Middlewares[len(list.Middlewares)-1] != "paginate" {
		t.Errorf("GET /articles = %+v, want listArticles with middleware paginate; routes %v", list, routeFacts(got))
	}
}
