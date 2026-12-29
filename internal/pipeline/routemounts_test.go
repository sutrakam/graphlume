package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A FastAPI service whose routers live in their own modules and are mounted by
// the application module, which is how FastAPI's own documentation lays one
// out. Every route was indexed without the prefix it is served under.
func mountTree() map[string]string {
	return map[string]string{
		"backend/app/main.py": `from fastapi import FastAPI
from app.api import users
from app.api.items import router as items_router
from .admin import panel
from app.api import twice

app = FastAPI()
app.include_router(users.router, prefix="/users")
app.include_router(
    items_router,
    prefix='/items',
)
app.include_router(panel.router, prefix="/admin")
app.include_router(twice.router, prefix="/v1")
app.include_router(twice.router, prefix="/v2")
`,
		"backend/app/api/__init__.py": "",
		"backend/app/api/users.py": `from fastapi import APIRouter

router = APIRouter()

@router.get("/{user_id}")
def get_user(user_id: int):
    return {}
`,
		"backend/app/api/items.py": `from fastapi import APIRouter
from . import sub

router = APIRouter(prefix="/catalog")
router.include_router(sub.router, prefix="/sub")

@router.get('/')
def list_items():
    return []
`,
		"backend/app/api/sub.py": `from fastapi import APIRouter

router = APIRouter()

@router.post("/x")
def make_x():
    return {}
`,
		"backend/app/admin/panel.py": `from fastapi import APIRouter

router = APIRouter()

@router.delete("/cache")
def clear_cache():
    return {}
`,
		"backend/app/api/twice.py": `from fastapi import APIRouter

router = APIRouter()

@router.get("/status")
def status():
    return {}
`,
		"web/client.js": `export async function loadUser() {
	const res = await fetch("/users/42");
	return res.json();
}
`,
	}
}

func TestPythonRoutersMountedFromAnotherFileGetTheirPrefix(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, mountTree())
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))

	endpoints, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range endpoints {
		got = append(got, e.Signature)
	}
	sort.Strings(got)
	want := map[string]bool{
		"GET /users/{user_id}":      true, // module.attribute
		"GET /items/catalog":        true, // imported name, the router's own prefix kept below the mount
		"POST /items/catalog/sub/x": true, // a mount of a mounted router
		"DELETE /admin/cache":       true, // relative import
		"GET /status":               true, // served under /v1 and /v2: one symbol cannot say both
	}
	for w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
			}
		}
		if !found {
			t.Errorf("missing endpoint %q; got %v", w, got)
		}
	}

	// A client calling the mounted URL now binds to the route.
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	consumes := 0
	for _, e := range edges {
		if e.Kind == model.EdgeConsumes {
			consumes++
		}
	}
	if consumes != 1 {
		t.Errorf("fetch(\"/users/42\") bound %d times, want 1", consumes)
	}

	// Recomputed from the route's own path, so a second pass changes nothing
	// and a stale name is put right.
	st, err := MountPythonRouters(ctx, reg, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Renamed != 0 {
		t.Errorf("second pass renamed %d endpoints, want 0", st.Renamed)
	}
	if st.Ambiguous != 1 {
		t.Errorf("ambiguous = %d, want 1 (twice.router)", st.Ambiguous)
	}
	var usersID int64
	for _, e := range endpoints {
		if e.Signature == "GET /users/{user_id}" {
			usersID = e.SymbolID
		}
	}
	if err := reg.RenameEndpoints(ctx, map[int64]string{usersID: "GET /stale"}); err != nil {
		t.Fatal(err)
	}
	if st, err = MountPythonRouters(ctx, reg, runID); err != nil || st.Renamed != 1 {
		t.Fatalf("restore pass: renamed %d, err %v; want 1", st.Renamed, err)
	}
}

func TestResolvePyModule(t *testing.T) {
	files := []string{
		"a/svc/api/users.py",
		"b/svc/api/users.py",
		"pkg/__init__.py",
		"svc/api/orders.py",
	}
	sort.Strings(files)
	cases := []struct {
		importer, module, want string
		tie                    bool
	}{
		{"svc/main.py", "api.orders", "svc/api/orders.py", false},
		{"a/svc/main.py", "svc.api.users", "a/svc/api/users.py", false}, // nearest wins
		{"main.py", "svc.api.users", "", true},                          // two equally near
		{"x/main.py", "pkg", "pkg/__init__.py", false},
		{"svc/api/v.py", ".orders", "svc/api/orders.py", false},
		{"svc/api/deep/v.py", "..orders", "svc/api/orders.py", false},
		{"svc/main.py", "fastapi_users", "", false}, // outside the repository
		{"pkg/v.py", ".", "pkg/__init__.py", false},
		{"pkg/deep/v.py", "..", "pkg/__init__.py", false},
	}
	for _, c := range cases {
		got, tie := resolvePyModule(c.importer, c.module, files)
		if got != c.want || tie != c.tie {
			t.Errorf("resolvePyModule(%q, %q) = %q, %v; want %q, %v", c.importer, c.module, got, tie, c.want, c.tie)
		}
		if got, tie := newPyModules(files).resolve(c.importer, c.module); got != c.want || tie != c.tie {
			t.Errorf("pyModules.resolve(%q, %q) = %q, %v; want %q, %v", c.importer, c.module, got, tie, c.want, c.tie)
		}
	}
}

// A test that mounts a router under its own app does not decide where the
// service serves it.
func TestMountsInTestsAreIgnored(t *testing.T) {
	files := []string{"app/api/users.py", "app/main.py", "tests/test_users.py"}
	mountFiles := []registry.FileText{
		{Path: "app/main.py", Content: "from app.api import users\napp.include_router(users.router, prefix=\"/users\")\n"},
		{Path: "tests/test_users.py", Content: "from app.api import users\napp.include_router(users.router, prefix=\"/t\")\n"},
	}
	got, st := pythonMountPrefixes(mountFiles, files)
	if p := got[mountNode{"app/api/users.py", "router"}]; p != "/users" || st.Ambiguous != 0 {
		t.Fatalf("prefix = %q, ambiguous = %d; want /users, 0", p, st.Ambiguous)
	}
}

func TestMountExpressRouters(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	tree := map[string]string{
		"app.js": `const express = require('express');
const usersRouter = require('./routes/users');
const app = express();
app.use('/api/v1/users', usersRouter);
`,
		"routes/users.js": `const express = require('express');
const router = express.Router();
router.get('/:id', getUser);
module.exports = router;
`,
	}
	writeTree(t, root, tree)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))

	endpoints, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range endpoints {
		if e.Signature == "GET /api/v1/users/:id" {
			found = true
			break
		}
	}
	if !found {
		var sigs []string
		for _, e := range endpoints {
			sigs = append(sigs, e.Signature)
		}
		t.Fatalf("did not find GET /api/v1/users/:id in %v", sigs)
	}
}

func expressSignatures(t *testing.T, tree map[string]string) []string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, tree)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	endpoints, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range endpoints {
		got = append(got, e.Signature)
	}
	sort.Strings(got)
	return got
}

const expressUsersJS = `const express = require('express');
const router = express.Router();
router.get('/:id', getUser);
module.exports = router;
`

// Each case is one way an Express service is laid out, and the URL its route
// is served at.
func TestExpressMountShapes(t *testing.T) {
	cases := []struct {
		name string
		tree map[string]string
		want string
	}{
		{"middleware between the path and the router", map[string]string{
			"app.js":          "const users = require('./routes/users');\nconst app = express();\napp.use('/api/users', requireAuth, users);\n",
			"routes/users.js": expressUsersJS,
		}, "GET /api/users/:id"},
		{"a router mounted on a mounted router", map[string]string{
			"app.js":          "const api = require('./routes/index');\nconst app = express();\napp.use('/api', api);\n",
			"routes/index.js": "const express = require('express');\nconst router = express.Router();\nconst users = require('./users');\nrouter.use('/users', users);\nmodule.exports = router;\n",
			"routes/users.js": expressUsersJS,
		}, "GET /api/users/:id"},
		{"a TypeScript source imported as .js", map[string]string{
			"src/app.ts":          "import express from 'express';\nimport users from './routes/users.js';\nconst app = express();\napp.use('/users', users);\n",
			"src/routes/users.ts": "import { Router } from 'express';\nconst router = Router();\nrouter.get('/:id', getUser);\nexport default router;\n",
		}, "GET /users/:id"},
		{"a router required inline", map[string]string{
			"app.js":          "const app = express();\napp.use('/users', require('./routes/users'));\n",
			"routes/users.js": expressUsersJS,
		}, "GET /users/:id"},
		{"a named export", map[string]string{
			"app.js":          "const { usersRouter } = require('./routes/users');\nconst app = express();\napp.use('/users', usersRouter);\n",
			"routes/users.js": "const express = require('express');\nconst usersRouter = express.Router();\nusersRouter.get('/:id', getUser);\nmodule.exports = { usersRouter };\n",
		}, "GET /users/:id"},
		{"routers chained on a router made in place, exported as the default", map[string]string{
			"src/main.ts":                            "import express from 'express';\nimport routes from './app/routes/routes';\nconst app = express();\napp.use(cors());\napp.use(routes);\n",
			"src/app/routes/routes.ts":               "import { Router } from 'express';\nimport tagsController from './tag/tag.controller';\nimport authController from './auth/auth.controller';\nconst api = Router()\n  .use(tagsController)\n  .use(authController);\n\nexport default Router().use('/api', api);\n",
			"src/app/routes/tag/tag.controller.ts":   "import { Router } from 'express';\nconst router = Router();\nrouter.get('/tags', getTags);\nexport default router;\n",
			"src/app/routes/auth/auth.controller.ts": "import { Router } from 'express';\nconst router = Router();\nrouter.get('/user', me);\nexport default router;\n",
		}, "GET /api/tags"},
		{"koa-router: use(router) and routes() mounts", map[string]string{
			"src/lib/app.js":            "const Koa = require('koa');\nconst app = new Koa();\nconst routes = require('../routes');\napp.use(routes.routes());\napp.use(routes.allowedMethods());\nmodule.exports = app;\n",
			"src/routes/index.js":       "const Router = require('koa-router');\nconst router = new Router();\nconst api = new Router();\nconst tags = require('./tags-router');\napi.use(tags);\nrouter.use('/api', api.routes());\nmodule.exports = router;\n",
			"src/routes/tags-router.js": "const Router = require('koa-router');\nconst ctrl = require('../controllers').tags;\nconst router = new Router();\nrouter.get('/tags', ctrl.get);\nmodule.exports = router.routes();\n",
		}, "GET /api/tags"},
		{"served under two prefixes: left as declared", map[string]string{
			"app.js":          "const users = require('./routes/users');\nconst app = express();\napp.use('/v1', users);\napp.use('/v2', users);\n",
			"routes/users.js": expressUsersJS,
		}, "GET /:id"},
		{"a test's own mount does not count", map[string]string{
			"app.js":             "const users = require('./routes/users');\nconst app = express();\napp.use('/users', users);\n",
			"test/users.test.js": "const users = require('../routes/users');\nconst app = express();\napp.use('/', users);\n",
			"routes/users.js":    expressUsersJS,
			"__tests__/users.js": "const users = require('../routes/users');\nconst app = express();\napp.use('/t', users);\n",
		}, "GET /users/:id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := expressSignatures(t, c.tree)
			found := false
			for _, g := range got {
				if g == c.want {
					found = true
				}
			}
			if !found {
				t.Errorf("want %q; got %v", c.want, got)
			}
		})
	}
}

// A mount that is gone takes its prefix with it, and a second pass changes
// nothing.
func TestExpressMountNamesAreRecomputed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"app.js":          "const users = require('./routes/users');\nconst app = express();\napp.use('/users', users);\n",
		"routes/users.js": expressUsersJS,
		"routes/other.js": "const express = require('express');\nconst router = express.Router();\nrouter.get('/other', other);\nmodule.exports = router;\n",
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	st, err := MountExpressRouters(ctx, reg, runID)
	if err != nil || st.Renamed != 0 {
		t.Fatalf("second pass renamed %d, err %v; want 0", st.Renamed, err)
	}
	endpoints, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var otherID int64
	for _, e := range endpoints {
		if e.Signature == "GET /other" {
			otherID = e.SymbolID
		}
	}
	if otherID == 0 {
		t.Fatal("no GET /other endpoint")
	}
	// As an earlier run that mounted other.js under /old would have left it.
	if err := reg.RenameEndpoints(ctx, map[int64]string{otherID: "GET /old/other"}); err != nil {
		t.Fatal(err)
	}
	if st, err = MountExpressRouters(ctx, reg, runID); err != nil || st.Renamed != 1 {
		t.Fatalf("restore pass renamed %d, err %v; want 1", st.Renamed, err)
	}
}

// A Django project: the root urlconf includes an app's urlconf by dotted
// module, which itself includes another; the router of a DRF viewset lives in
// the innermost one.
func TestDjangoIncludeComposed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"shop/urls.py": `from django.urls import path, include

urlpatterns = [
    path("api/", include("catalog.urls")),
]
`,
		"catalog/views.py": `from rest_framework import viewsets


class BookViewSet(viewsets.ReadOnlyModelViewSet):
    pass
`,
		"catalog/urls.py": `from django.urls import path, include
from rest_framework.routers import DefaultRouter
from catalog.views import BookViewSet

router = DefaultRouter()
router.register("books", BookViewSet)

urlpatterns = [
    path("featured/", views.featured),
    path("v2/", include("catalog.v2.urls")),
    path("", include(router.urls)),
]
`,
		"catalog/v2/urls.py": `from django.urls import path
urlpatterns = [
    path("search/", views.search),
]
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	endpoints, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range endpoints {
		got[e.Signature] = true
	}
	for _, w := range []string{
		"ANY /api/featured/",
		"ANY /api/v2/search/",
		"GET /api/books/",
		"GET /api/books/{pk}/",
	} {
		if !got[w] {
			t.Errorf("missing %q; got %v", w, got)
		}
	}
}
