package api

import "testing"

func hasRoute(rs []Route, method, path string, fw Framework) bool {
	for _, r := range rs {
		if r.Method == method && r.Path == path && r.Framework == fw {
			return true
		}
	}
	return false
}

func TestNodeHTTPDispatchRoutes(t *testing.T) {
	src := `import http from 'node:http';
http.createServer((req, res) => {
  const { pathname } = new URL(req.url, 'http://x');
  if (req.method === 'GET' && pathname === '/health') { res.end('ok'); }
  else if (pathname === '/items' && req.method === 'POST') { res.end(); }
  if (req.method === 'OPTIONS' && pathname === '/x') {}
});`
	rs := Extract("server.js", []byte(src))
	if !hasRoute(rs, "GET", "/health", FrameworkNodeHTTP) || !hasRoute(rs, "POST", "/items", FrameworkNodeHTTP) || len(rs) != 2 {
		t.Fatalf("routes = %+v", rs)
	}
	if got := Extract("other.js", []byte(`if (req.method === 'GET' && pathname === '/a') {}`)); len(got) != 0 {
		t.Fatalf("no http import must yield nothing: %+v", got)
	}
}

func TestExpressMountViaHelper(t *testing.T) {
	src := `const express = require('express');
const users = require('./users');
function mount(app, prefix, router) {
  app.use(prefix, router);
}
const app = express();
mount(app, '/api/users', users);
`
	r := ExpressRouters([]byte(src))
	if len(r.Mounts) != 1 {
		t.Fatalf("mounts = %+v", r.Mounts)
	}
	m := r.Mounts[0]
	if m.Parent != "app" || m.Child != "users" || m.Prefix != "/api/users" {
		t.Fatalf("mount = %+v", m)
	}
	if r.Prefixes["users"] != "/api/users" {
		t.Fatalf("prefixes = %v", r.Prefixes)
	}
}

func TestHonoRoutes(t *testing.T) {
	src := `import { Hono } from 'hono';
const books = new Hono();
books.get('/', (c) => c.json([]));
books.post('/:id', createBook);
const app = new Hono();
app.route('/books', books);
app.get('/ping', (c) => c.text('pong'));
app.on('DELETE', '/gone', (c) => c.text(''));
`
	rs := Extract("app.ts", []byte(src))
	for _, w := range [][2]string{{"GET", "/books"}, {"POST", "/books/:id"}, {"GET", "/ping"}, {"DELETE", "/gone"}} {
		if !hasRoute(rs, w[0], w[1], FrameworkHono) {
			t.Errorf("missing %v in %+v", w, rs)
		}
	}
	for _, r := range rs {
		if r.Framework == FrameworkExpress {
			t.Errorf("hono route labelled express: %+v", r)
		}
	}
	expo := `export async function GET(request: Request) { return Response.json({}); }
export function POST() {}`
	ers := Extract("app/users/[id]+api.ts", []byte(expo))
	if !hasRoute(ers, "GET", "/users/{id}", FrameworkExpo) || len(ers) != 2 {
		t.Fatalf("expo routes = %+v", ers)
	}
}

func TestUnverifiedConsumersCounted(t *testing.T) {
	src := `const api = (path, opts) => fetch(BASE + path, opts);
api('/users');
api(target);
api(` + "`/orders/${id}`" + `, { method: 'POST' });
`
	calls, unverified := FetchWrapperConsumers([]byte(src))
	if unverified != 1 {
		t.Fatalf("unverified = %d", unverified)
	}
	if len(calls) != 2 || calls[0].Path != "/users" || calls[0].Method != "GET" || calls[1].Path != "/orders/" || calls[1].Method != "POST" {
		t.Fatalf("calls = %+v", calls)
	}
}

// TestUnverifiedConsumersKeptAsUnresolvedCalls: a wrapper consumer whose
// target cannot be read is still a request. ExtractCalls keeps it as a call
// with an unresolved target, as it keeps `fetch(url)`, so the coverage of
// the file's calls counts it instead of losing it.
func TestUnverifiedConsumersKeptAsUnresolvedCalls(t *testing.T) {
	src := `const api = (path, opts) => fetch(BASE + path, opts);
api('/users');
api(target);
`
	var dyn []Call
	for _, c := range ExtractCalls("web/client.ts", []byte(src)) {
		if c.Dynamic && c.Path == "" && c.Line == 3 {
			dyn = append(dyn, c)
		}
	}
	if len(dyn) != 1 || dyn[0].Client != ClientFetch {
		t.Fatalf("unresolved wrapper calls = %+v, want the one on line 3", dyn)
	}
}
