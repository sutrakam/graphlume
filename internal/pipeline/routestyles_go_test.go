package pipeline

const goModStyle = "== go.mod\nmodule example.com/s\n\ngo 1.22\n"

var netHTTPStyles = []routeStyle{
	{name: "literal", src: goModStyle + `== main.go
package main

import "net/http"

func main() {
	http.HandleFunc("/a", h)
	http.Handle("/b", handler{})
	mux := http.NewServeMux()
	mux.HandleFunc("/c/", h)
	mux.Handle("/d", http.HandlerFunc(h))
}
`, want: "ANY /a; ANY /b; ANY /c/; ANY /d"},
	{name: "method patterns", src: goModStyle + `== main.go
package main

import "net/http"

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /a/{id}", h)
	mux.HandleFunc("DELETE  /b", h)
	mux.HandleFunc("POST example.com/c", h)
	mux.HandleFunc("GET /{$}", h)
}
`, want: "GET /a/{id}; DELETE /b; POST /c; GET /"},
	{name: "constants", src: goModStyle + `== main.go
package main

import (
	"net/http"

	"example.com/s/paths"
)

const base = "/api"

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc(base+"/a", h)
	mux.HandleFunc("GET "+base+"/b", h)
	mux.HandleFunc(other, h)
	mux.HandleFunc(paths.Users, h)
	mux.HandleFunc(http.MethodPut+" "+paths.Users+"/{id}", h)
}
== consts.go
package main

const other = "/other"
== paths/paths.go
package paths

const (
	Root  = "/v1"
	Users = Root + "/users"
)
`, want: "ANY /api/a; GET /api/b; ANY /other; ANY /v1/users; PUT /v1/users/{id}"},
	{name: "stripped prefix", src: goModStyle + `== main.go
package main

import (
	"net/http"

	"example.com/s/users"
)

func main() {
	mux := http.NewServeMux()
	api := http.NewServeMux()
	api.HandleFunc("GET /a", h)
	mux.Handle("/api/", http.StripPrefix("/api", api))
	mux.Handle("/users/", http.StripPrefix("/users", users.Routes()))
}
== users/users.go
package users

import "net/http"

func Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{id}", show)
	return mux
}
`, want: "ANY /api/; ANY /users/; GET /api/a; GET /users/{id}"},
	{name: "field and parameter", src: goModStyle + `== main.go
package main

import "net/http"

type server struct{ mux *http.ServeMux }

func (s *server) routes() {
	s.mux.HandleFunc("GET /a", s.a)
	s.mux.Handle("/b", s.wrap(s.b))
}

func register(m *http.ServeMux) {
	m.HandleFunc("/c", h)
}
`, want: "GET /a; ANY /b; ANY /c ?"},
	{name: "table", src: goModStyle + `== main.go
package main

import "net/http"

func main() {
	mux := http.NewServeMux()
	for path, h := range map[string]http.HandlerFunc{"/a": a, "GET /b": b} {
		mux.HandleFunc(path, h)
	}
	routes := []struct {
		pattern string
		handler http.HandlerFunc
	}{
		{"/c", c},
		{"POST /d", d},
	}
	for _, r := range routes {
		mux.HandleFunc(r.pattern, r.handler)
	}
}
`, want: "ANY /a; GET /b; ANY /c; POST /d"},
	{name: "generated gateway", src: goModStyle + `== a.pb.gw.go
package pb

import "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"

func RegisterUsersHandlerServer(ctx context.Context, mux *runtime.ServeMux, server UsersServer) error {
	mux.Handle("GET", pattern_Users_Get_0, func(w http.ResponseWriter, req *http.Request, pathParams map[string]string) {})
	mux.Handle(http.MethodPost, pattern_Users_Find_0, func(w http.ResponseWriter, req *http.Request, pathParams map[string]string) {})
	return nil
}

func RegisterUsersHandlerClient(ctx context.Context, mux *runtime.ServeMux, client UsersClient) error {
	mux.Handle("GET", pattern_Users_Get_0, func(w http.ResponseWriter, req *http.Request, pathParams map[string]string) {})
	mux.Handle(http.MethodPost, pattern_Users_Find_0, func(w http.ResponseWriter, req *http.Request, pathParams map[string]string) {})
	return nil
}

var (
	pattern_Users_Get_0  = runtime.MustPattern(runtime.NewPattern(1, []int{2, 0, 2, 1, 1, 0, 4, 1, 5, 2}, []string{"v1", "users", "id"}, ""))
	pattern_Users_Find_0 = runtime.MustPattern(runtime.NewPattern(1, []int{2, 0, 2, 1}, []string{"v1", "users"}, "find"))
)
`, want: "GET /v1/users/{id}; POST /v1/users:find"},
	{name: "path not read", src: goModStyle + `== main.go
package main

import "net/http"

func main() {
	http.HandleFunc(cfg.Base+"/a", h)
}
`, want: "ANY /…/a ?"},
}

const echoHead = "package main\n\nimport \"github.com/labstack/echo/v4\"\n"

var echoStyles = []routeStyle{
	{name: "literal", src: goModStyle + "== main.go\n" + echoHead + `
func main() {
	e := echo.New()
	e.GET("/a", h)
	e.POST("/b/:id", h, mw)
	e.Any("/any", h)
}
`, want: "GET /a; POST /b/:id; ANY /any"},
	{name: "method given apart", src: goModStyle + "== main.go\n" + echoHead + `
func main() {
	e := echo.New()
	e.Add("GET", "/a", h)
	e.Add(http.MethodPut, "/b", h)
	e.Match([]string{"GET", http.MethodPost}, "/c", h)
}
`, want: "GET /a; PUT /b; GET /c; POST /c"},
	{name: "groups", src: goModStyle + "== main.go\n" + echoHead + `
func main() {
	e := echo.New()
	g := e.Group("/admin", mw)
	g.GET("/a", h)
	in := g.Group("/in")
	in.DELETE("/b", h)
	e.Group("/one").GET("/c", h)
	n := e.Group("")
	n.GET("/d", h)
}
`, want: "GET /admin/a; DELETE /admin/in/b; GET /one/c; GET /d"},
	{name: "constants", src: goModStyle + "== main.go\n" + echoHead + `
import "example.com/s/paths"

const base = "/api"

func main() {
	e := echo.New()
	e.GET(base+"/a", h)
	e.GET(other, h)
	e.GET(paths.Users, h)
	g := e.Group(paths.Users)
	g.POST("/x", h)
}
== consts.go
package main

const other = "/other"
== paths/paths.go
package paths

const Users = "/users"
`, want: "GET /api/a; GET /other; GET /users; POST /users/x"},
	{name: "group given to another package", src: goModStyle + "== main.go\n" + echoHead + `
import (
	"example.com/s/orders"
	"example.com/s/users"
)

func main() {
	e := echo.New()
	v1 := e.Group("/v1")
	users.Register(v1.Group("/users"))
	oh := orders.NewHandler(db)
	oh.Register(v1)
}
== users/users.go
package users

import "github.com/labstack/echo/v4"

func Register(g *echo.Group) {
	g.GET("/:id", show)
}
== orders/orders.go
package orders

import "github.com/labstack/echo/v4"

type Handler struct{}

func NewHandler(db *DB) *Handler { return &Handler{} }

func (h *Handler) Register(g *echo.Group) {
	orders := g.Group("/orders")
	orders.GET("", h.list)
}
`, want: "GET /v1/users/:id; GET /v1/orders"},
	{name: "prefix not read", src: goModStyle + "== main.go\n" + echoHead + `
func main() {
	e := echo.New()
	g := e.Group(cfg.Base)
	g.GET("/a", h)
}
`, want: "GET /…/a ?"},
}

const ginHead = "package main\n\nimport \"github.com/gin-gonic/gin\"\n"

var ginStyles = []routeStyle{
	{name: "literal", src: goModStyle + "== main.go\n" + ginHead + `
func main() {
	r := gin.Default()
	r.GET("/a", h)
	r.POST("/b/:id", mw, h)
	r.Any("/any", h)
	r.GET("/c", func(c *gin.Context) { c.JSON(200, nil) })
}
`, want: "GET /a; POST /b/:id; ANY /any; GET /c"},
	{name: "method given apart", src: goModStyle + "== main.go\n" + ginHead + `
func main() {
	r := gin.New()
	r.Handle("PATCH", "/a", h)
	r.Handle(http.MethodPut, "/b", h)
	r.Match([]string{"GET", "POST"}, "/c", h)
}
`, want: "PATCH /a; PUT /b; GET /c; POST /c"},
	{name: "groups", src: goModStyle + "== main.go\n" + ginHead + `
func main() {
	r := gin.New()
	v1 := r.Group("/v1")
	{
		v1.GET("/a", h)
		users := v1.Group("/users", mw)
		{
			users.GET("/:id", h)
		}
	}
	r.Group("/one").GET("/c", h)
	r.Use(mw).GET("/d", h)
}
`, want: "GET /v1/a; GET /v1/users/:id; GET /one/c; GET /d"},
	{name: "chained", src: goModStyle + "== main.go\n" + ginHead + `
func main() {
	r := gin.New()
	r.GET("/a", h).POST("/b", h)
	g := r.Group("/g")
	g.GET("/c", h).
		PUT("/d", h)
}
`, want: "GET /a; POST /b; GET /g/c; PUT /g/d"},
	{name: "constants", src: goModStyle + "== main.go\n" + ginHead + `
import p "example.com/s/paths"

const base = "/api"

func main() {
	r := gin.New()
	r.GET(base+"/a", h)
	r.GET(other, h)
	r.GET(p.Users+"/:id", h)
	g := r.Group(p.Users)
	g.POST("/x", h)
}
== consts.go
package main

const other = "/other"
== paths/paths.go
package paths

const Users = "/users"
`, want: "GET /api/a; GET /other; GET /users/:id; POST /users/x"},
	{name: "group given to another package", src: goModStyle + "== main.go\n" + ginHead + `
import (
	"example.com/s/orders"
	"example.com/s/users"
)

func main() {
	r := gin.New()
	api := r.Group("/api")
	users.Register(api)
	orders.New().Register(api.Group("/orders"))
}
== users/users.go
package users

import "github.com/gin-gonic/gin"

func Register(rg *gin.RouterGroup) {
	g := rg.Group("/users")
	g.GET("/:id", show)
}
== orders/orders.go
package orders

import "github.com/gin-gonic/gin"

type Handler struct{}

func New() *Handler { return &Handler{} }

func (h *Handler) Register(rg gin.IRouter) {
	rg.GET("", h.list)
}
`, want: "GET /api/users/:id; GET /api/orders"},
}

const chiHead = "package main\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/go-chi/chi/v5\"\n)\n"

var chiStyles = []routeStyle{
	{name: "literal", src: goModStyle + "== main.go\n" + chiHead + `
func main() {
	r := chi.NewRouter()
	r.Get("/a", h)
	r.Post("/b/{id}", h)
	r.Handle("/c", handler{})
	r.HandleFunc("/d", h)
	r.With(mw).Get("/e", h)
}
`, want: "GET /a; POST /b/{id}; ANY /c; ANY /d; GET /e"},
	{name: "method given apart", src: goModStyle + "== main.go\n" + chiHead + `
func main() {
	r := chi.NewRouter()
	r.Method("GET", "/a", handler{})
	r.MethodFunc(http.MethodPut, "/b", h)
}
`, want: "GET /a; PUT /b"},
	{name: "nested", src: goModStyle + "== main.go\n" + chiHead + `
func main() {
	r := chi.NewRouter()
	r.Route("/articles", func(r chi.Router) {
		r.With(paginate).Get("/", h)
		r.Route("/{id}", func(r chi.Router) {
			r.Use(mw)
			r.Put("/", h)
		})
	})
	r.Group(func(r chi.Router) {
		r.Get("/a", h)
	})
}
`, want: "GET /articles; PUT /articles/{id}; GET /a"},
	{name: "mounts", src: goModStyle + "== main.go\n" + chiHead + `
import "example.com/s/users"

func main() {
	r := chi.NewRouter()
	r.Mount("/admin", adminRouter())
	r.Mount("/users", users.Routes())
	r.Mount("/res", todos{}.Routes())
	sub := chi.NewRouter()
	sub.Get("/z", h)
	r.Mount("/sub", sub)
}

func adminRouter() http.Handler {
	r := chi.NewRouter()
	r.Get("/x", h)
	return r
}

type todos struct{}

func (rs todos) Routes() chi.Router {
	r := chi.NewRouter()
	r.Get("/y", rs.list)
	return r
}
== users/users.go
package users

import "github.com/go-chi/chi/v5"

func Routes() chi.Router {
	r := chi.NewRouter()
	r.Get("/{id}", show)
	return r
}
`, want: "GET /admin/x; GET /users/{id}; GET /res/y; GET /sub/z"},
	{name: "constants", src: goModStyle + "== main.go\n" + chiHead + `
import "example.com/s/paths"

const base = "/api"

func main() {
	r := chi.NewRouter()
	r.Get(base+"/a", h)
	r.Get(paths.Users, h)
	r.Route(paths.Users, func(r chi.Router) {
		r.Post("/x", h)
	})
}
== paths/paths.go
package paths

const Users = "/users"
`, want: "GET /api/a; GET /users; POST /users/x"},
	{name: "router given to another package", src: goModStyle + "== main.go\n" + chiHead + `
import "example.com/s/users"

func main() {
	r := chi.NewRouter()
	r.Route("/api", func(r chi.Router) {
		users.Register(r)
		r.Route("/v2", users.V2)
	})
}
== users/users.go
package users

import "github.com/go-chi/chi/v5"

func Register(r chi.Router) {
	r.Get("/users", list)
}

func V2(r chi.Router) {
	r.Get("/users2", list)
}
`, want: "GET /api/users; GET /api/v2/users2"},
}
