package api

import (
	"sort"
	"strings"
	"testing"
)

func routeKeys(rs []Route) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Method+" "+r.Path+" "+r.Handler)
	}
	sort.Strings(out)
	return out
}

// Outbound HTTP calls are not routes. A fake route makes a real client call
// match two candidates, so the join gives up and the call stays unbound.
func TestClientCallsAreNotRoutes(t *testing.T) {
	for _, c := range []struct{ path, src string }{
		{"a.js", "const axios=require('axios');\nasync function f(b){return axios.post('http://server/api/j1', b)}\nasync function g(b){return axios.put('/api/j2', b)}\n"},
		{"b.js", "const api = axios.create({baseURL: '/x'});\nexport const load = (id) => api.get('/api/users', id);\n"},
		{"c.ts", "class S { constructor(private http: HttpClient) {}\n  load(b) { return this.http.post('/api/orders', b); } }\n"},
		{"g.go", "package g\n\nfunc f(b []byte) { http.Post(\"http://server/api/g1\", \"application/json\", bytes.NewReader(b)) }\n"},
		{"F.java", "@FeignClient(name=\"server\", url=\"http://server\")\ninterface ServerApi {\n  @GetMapping(\"/api/users/{id}\")\n  Object user(String id);\n}\n"},
	} {
		if got := Extract(c.path, []byte(c.src)); len(got) != 0 {
			t.Errorf("%s: client calls reported as routes: %v", c.path, routeKeys(got))
		}
	}
	// A real Express route is still one.
	if got := routeKeys(Extract("s.js", []byte("app.post('/api/orders', createOrder)\n"))); len(got) != 1 {
		t.Errorf("express route lost: %v", got)
	}
}

// Several registrations on one line are several routes, and a gorilla route
// restricted to two verbs is a route per verb.
func TestOneLineRegistrations(t *testing.T) {
	cases := []struct {
		path, src string
		want      []string
	}{
		{"echo.go", "package e\n\nfunc echoApp(){ e := echo.New(); e.GET(\"/echo/x\", echoH); e.DELETE(\"/echo/x/:id\", echoH) }\n",
			[]string{"DELETE /echo/x/:id echoH", "GET /echo/x echoH"}},
		{"gorilla.go", "package g\n\nfunc r(){ r.HandleFunc(\"/gor/{id}\", gh).Methods(\"GET\", \"PUT\") }\n",
			[]string{"GET /gor/{id} gh", "PUT /gor/{id} gh"}},
		{"main.rs", "fn app() -> Router { Router::new().route(\"/axm/health\", get(health)).route(\"/axm/submit\", post(submit)) }\n",
			[]string{"GET /axm/health health", "POST /axm/submit submit"}},
	}
	for _, c := range cases {
		got := routeKeys(Extract(c.path, []byte(c.src)))
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: routes %v, want %v", c.path, got, c.want)
		}
	}
}
