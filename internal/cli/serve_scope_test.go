package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/restapi"
)

// These tests hold a token whose scope names repositories or paths and try
// to learn anything about what lies outside it.

// scopedAllFixture serves alpha and beta as `serve --http --all
// --tokens-file` does, with one token per line. It returns the base URL and
// the tokens by name.
func scopedAllFixture(t *testing.T, lines ...tokenLine) (string, map[string]string) {
	t.Helper()
	return scopedAllFixtureAudit(t, "", lines...)
}

// scopedAllFixtureAudit is scopedAllFixture with the server's one audit log
// at auditPath, opened as serveAll opens it; empty, no log.
func scopedAllFixtureAudit(t *testing.T, auditPath string, lines ...tokenLine) (string, map[string]string) {
	t.Helper()
	a, b := twoProjects(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	g := globalFor(t, a, "")
	repos := []servedRepo{
		{ID: "beta", Root: b, DBPath: projectIndexPath(b)},
		{ID: "alpha", Root: a, DBPath: projectIndexPath(a)},
	}
	opts := agentServerOptions{Profile: config.MCPFull, AuditPath: auditPath}
	var httpOpts httpServeOptions
	closeAudit, err := openServeAllAudit(g, &opts, &httpOpts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeAudit)
	rs, err := newRepoServer(ctx, g, opts, repos, multirepo.RuntimePoolConfig{}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.Close)

	tokens := map[string]string{}
	var raw []string
	for _, l := range lines {
		tokens[l.Name] = mustToken(t)
		l.SHA256 = hashToken(tokens[l.Name])
		bs, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, string(bs))
	}
	set, _, err := loadTokensFile(writeTokensFile(t, 0o600, raw...))
	if err != nil {
		t.Fatalf("load tokens: %v", err)
	}
	team, closeTeam, err := buildTeamAccess(ctx, nil, set, restapi.Info{Version: "test"})
	if err != nil {
		t.Fatalf("build team access: %v", err)
	}
	t.Cleanup(closeTeam)
	httpOpts.Team, httpOpts.Repos = team, rs
	h := newHTTPHandler(nil, nil, httpOpts, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts.URL, tokens
}

func bearerOf(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func listedRepoIDs(t *testing.T, base string, headers map[string]string) []string {
	t.Helper()
	code, body := allGet(t, base+reposPath, headers)
	if code != http.StatusOK {
		t.Fatalf("/repos: %d %s", code, body)
	}
	var listed struct {
		Repos []struct {
			ID string `json:"id"`
		} `json:"repos"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatalf("/repos is not JSON: %v\n%s", err, body)
	}
	var ids []string
	for _, r := range listed.Repos {
		ids = append(ids, r.ID)
	}
	return ids
}

// A repository outside a token's repos is answered exactly as one that is
// not served: 404, on both protocols, by id and by glob.
func TestTokenRepoScope404(t *testing.T) {
	base, tok := scopedAllFixture(t,
		tokenLine{Name: "alphaonly", Profile: "full", Repos: []string{"alpha"}},
		tokenLine{Name: "bglob", Profile: "full", Repos: []string{"b*"}},
		tokenLine{Name: "every", Profile: "full"},
	)
	cases := []struct {
		token     string
		see, hide []string
	}{
		{"alphaonly", []string{"alpha"}, []string{"beta"}},
		{"bglob", []string{"beta"}, []string{"alpha"}},
		{"every", []string{"alpha", "beta"}, nil},
	}
	for _, c := range cases {
		h := bearerOf(tok[c.token])
		if ids := listedRepoIDs(t, base, h); !slices.Equal(ids, c.see) {
			t.Errorf("%s: /repos = %v, want %v", c.token, ids, c.see)
		}
		_, absent := restDo(t, http.MethodPost, base+"/r/gamma/api/v1/tools/overview", `{}`, h)
		for _, id := range c.see {
			code, body := restDo(t, http.MethodPost, base+"/r/"+id+"/api/v1/tools/overview", `{}`, h)
			if code != http.StatusOK || !strings.Contains(body, id+" —") {
				t.Errorf("%s: /r/%s REST overview: %d\n%s", c.token, id, code, body)
			}
		}
		for _, id := range c.hide {
			for _, p := range []string{"/mcp", "/api/v1/tools/overview", "/api/v1"} {
				code, body := restDo(t, http.MethodPost, base+"/r/"+id+p, `{}`, h)
				if code != http.StatusNotFound {
					t.Errorf("%s: /r/%s%s = %d, want 404", c.token, id, p, code)
				}
				if p == "/api/v1/tools/overview" && body != absent {
					t.Errorf("%s: /r/%s answers differently from a repository that is not served:\n%q\n%q", c.token, id, body, absent)
				}
			}
		}
	}
	if code, _ := restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/overview", `{}`, nil); code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", code)
	}
	if code, _ := restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/overview", `{}`, allBearer); code != http.StatusUnauthorized {
		t.Errorf("a token not in the file: %d, want 401", code)
	}
}

// A token scoped to alpha learns nothing about beta from any tool: not from
// `project`, not from the estate, not from a hint, not from the projects
// list an admin role would otherwise see.
func TestScopeHidesOtherReposEverywhere(t *testing.T) {
	base, tok := scopedAllFixture(t,
		tokenLine{Name: "alphaonly", Profile: "full", Repos: []string{"alpha"}},
		tokenLine{Name: "alphaadmin", Profile: "compact", Role: "admin", Repos: []string{"alpha"}},
	)
	leaks := func(where, body string) {
		t.Helper()
		for _, s := range []string{"beta", "betaFn", "betaproj"} {
			if strings.Contains(body, s) {
				t.Errorf("%s names %q:\n%s", where, s, body)
				return
			}
		}
	}
	h := bearerOf(tok["alphaonly"])

	cs, err := connect(t, base+"/r/alpha/mcp", h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	tools := listedTools(t, cs)
	if !slices.Contains(tools, "estate") {
		t.Fatalf("estate is not offered: %v", tools)
	}
	// Every tool, asked about beta by `project`, answers as for a repository
	// that does not exist. The ask itself names beta, so only what an answer
	// adds to it counts: compare with a name that is not served at all.
	for _, tool := range tools {
		// A session is sent the freshness caveat once; ask first so that
		// neither answer compared is the one that carries it.
		toolText(t, cs, tool, map[string]any{"project": "gamma"})
		got := toolText(t, cs, tool, map[string]any{"project": "beta"})
		want := toolText(t, cs, tool, map[string]any{"project": "gamma"})
		if strings.ReplaceAll(got, "beta", "gamma") != want {
			t.Errorf("%s with project=beta differs from project=gamma:\n%s\n---\n%s", tool, got, want)
		}
		leaks(tool+" project=gamma", want)
	}
	// The estate answers over alpha alone. A symbol naming beta is echoed
	// back in the refusal, so again only the difference from a name that is
	// not served counts.
	for _, action := range []string{"roots", "links"} {
		leaks("estate "+action, toolText(t, cs, "estate", map[string]any{"action": action}))
	}
	for _, args := range [][2]string{{"callers", "beta:betaFn"}, {"impact", "beta:betaFn"}, {"callers", "betaFn"}} {
		got := toolText(t, cs, "estate", map[string]any{"action": args[0], "symbol": args[1]})
		want := toolText(t, cs, "estate", map[string]any{"action": args[0], "symbol": strings.ReplaceAll(args[1], "beta", "gamma")})
		if strings.ReplaceAll(got, "beta", "gamma") != want {
			t.Errorf("estate %s %s differs from a member that does not exist:\n%s\n---\n%s", args[0], args[1], got, want)
		}
		leaks("estate "+args[0]+" gamma", want)
	}
	if ids := listedRepoIDs(t, base, h); !slices.Equal(ids, []string{"alpha"}) {
		t.Errorf("/repos = %v", ids)
	}
	code, body := restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/estate", `{"action":"roots"}`, h)
	if code != http.StatusOK {
		t.Errorf("REST estate roots: %d %s", code, body)
	}
	leaks("REST estate roots", body)

	// An admin token lists every registered project, except where its
	// repositories are narrowed: then only what it may see.
	code, body = restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/graphlume", `{"action":"projects"}`, bearerOf(tok["alphaadmin"]))
	if code != http.StatusOK {
		t.Errorf("REST projects: %d %s", code, body)
	}
	leaks("projects for an admin scoped to alpha", body)
}

// oneProjectFixture serves the query fixture as `serve --http
// --tokens-file` does for one project, named "fixture", with one token per
// line. It returns the base URL and the tokens by name.
func oneProjectFixture(t *testing.T, lines ...tokenLine) (string, map[string]string) {
	t.Helper()
	root := queryFixture(t)
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatalf("configure: %v", err)
	}
	ctx := context.Background()
	base, closeServer, err := openAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatalf("open agent server: %v", err)
	}
	t.Cleanup(closeServer)

	tokens := map[string]string{}
	var raw []string
	for _, l := range lines {
		tokens[l.Name] = mustToken(t)
		l.SHA256 = hashToken(tokens[l.Name])
		bs, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, string(bs))
	}
	set, _, err := loadTokensFile(writeTokensFile(t, 0o600, raw...))
	if err != nil {
		t.Fatalf("load tokens: %v", err)
	}
	team, closeTeam, err := buildTeamAccess(ctx, base, set, restapi.Info{Project: "fixture", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeTeam)
	ts := httptest.NewServer(newHTTPHandler(base.SDK(), nil, httpServeOptions{Team: team}, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(ts.Close)
	return ts.URL, tokens
}

// On a server of one project, a token whose repos do not name it is
// answered 404 on every route, as a repository that is not served; one
// whose repos match it, by name or glob, is answered.
func TestTokenRepoScopeOneProject404(t *testing.T) {
	base, tok := oneProjectFixture(t,
		tokenLine{Name: "other", Profile: "full", Repos: []string{"other"}},
		tokenLine{Name: "glob", Profile: "full", Repos: []string{"fix*"}},
		tokenLine{Name: "every", Profile: "full"},
	)
	for _, p := range []string{"/mcp", "/api/v1/tools/search", "/api/v1"} {
		if code, _ := restDo(t, http.MethodPost, base+p, `{"query":"Save"}`, bearerOf(tok["other"])); code != http.StatusNotFound {
			t.Errorf("a token for another repository: %s = %d, want 404", p, code)
		}
	}
	for _, name := range []string{"glob", "every"} {
		if code, body := restDo(t, http.MethodPost, base+"/api/v1/tools/search", `{"query":"Save"}`, bearerOf(tok[name])); code != http.StatusOK {
			t.Errorf("%s: search = %d, want 200\n%s", name, code, body)
		}
	}
}

// A token's paths narrow every answer to the files they match, after the
// query: what is outside is dropped and the counts are of what is left.
func TestTokenPathScopeFilters(t *testing.T) {
	url, tok := oneProjectFixture(t,
		tokenLine{Name: "whole", Profile: "full"},
		tokenLine{Name: "narrow", Profile: "full", Paths: []string{"svc/re*.go"}},
	)
	whole, narrow := tok["whole"], tok["narrow"]

	type answer struct {
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
		Page *struct {
			Total    int `json:"total"`
			Returned int `json:"returned"`
		} `json:"page"`
	}
	ask := func(token string) answer {
		t.Helper()
		code, body := restDo(t, http.MethodPost, url+"/api/v1/tools/search", `{"query":"Save"}`, bearerOf(token))
		if code != http.StatusOK {
			t.Fatalf("search: %d %s", code, body)
		}
		var env struct {
			Result answer `json:"result"`
		}
		if err := json.Unmarshal([]byte(body), &env); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, body)
		}
		if env.Result.Items == nil {
			if err := json.Unmarshal([]byte(body), &env.Result); err != nil {
				t.Fatal(err)
			}
		}
		return env.Result
	}
	all, got := ask(whole), ask(narrow)
	paths := func(a answer) []string {
		var out []string
		for _, it := range a.Items {
			out = append(out, it.Path)
		}
		return out
	}
	if !slices.Contains(paths(all), "svc/payment.go") || !slices.Contains(paths(all), "svc/repo.go") {
		t.Fatalf("the unscoped token should see both files: %v", paths(all))
	}
	for _, p := range paths(got) {
		if p != "" && p != "svc/repo.go" {
			t.Errorf("the scoped token sees %s, outside svc/re*.go", p)
		}
	}
	if !slices.Contains(paths(got), "svc/repo.go") {
		t.Errorf("the scoped token lost what it may see: %v", paths(got))
	}
	if got.Page != nil && (got.Page.Total != len(got.Items) || got.Page.Returned != len(got.Items)) {
		t.Errorf("counts not recomputed: total %d, returned %d, items %d", got.Page.Total, got.Page.Returned, len(got.Items))
	}
}

// Nothing in an answer to a paths-scoped token names a file outside its
// paths: not the rows, not the summary or notes a tool wrote, not the
// stable_context, boundary or other blocks that list files. A tool that
// pages in the store gives no total, since it counted rows the token may
// not read.
func TestTokenPathScopeLeaksNoOtherFile(t *testing.T) {
	url, tok := oneProjectFixture(t,
		tokenLine{Name: "whole", Profile: "full"},
		tokenLine{Name: "narrow", Profile: "full", Paths: []string{"svc/re*.go"}},
	)
	calls := []struct{ tool, body string }{
		{"trace", `{"from":"Settle","to":"Refund"}`},
		{"context", `{"task":"settle a payment and save it"}`},
		{"callers", `{"name":"Save","limit":1}`},
		{"search", `{"query":"Save"}`},
	}
	for _, c := range calls {
		code, all := restDo(t, http.MethodPost, url+"/api/v1/tools/"+c.tool, c.body, bearerOf(tok["whole"]))
		if code != http.StatusOK || !strings.Contains(all, "payment.go") {
			t.Fatalf("%s: the unscoped token should be told about svc/payment.go: %d\n%s", c.tool, code, all)
		}
		code, got := restDo(t, http.MethodPost, url+"/api/v1/tools/"+c.tool, c.body, bearerOf(tok["narrow"]))
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", c.tool, code, got)
		}
		for _, f := range []string{"payment.go", "unrelated.go"} {
			if strings.Contains(got, f) {
				t.Errorf("%s: the scoped token is told about %s:\n%s", c.tool, f, got)
			}
		}
	}

	// callers pages in the store: one row of two, counted over the whole
	// repository.
	_, got := restDo(t, http.MethodPost, url+"/api/v1/tools/callers", `{"name":"Save","limit":1}`, bearerOf(tok["narrow"]))
	var env struct {
		Result struct {
			Page *struct {
				Total         int  `json:"total"`
				TotalWithheld bool `json:"total_withheld"`
			} `json:"page"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(got), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, got)
	}
	if p := env.Result.Page; p == nil || !p.TotalWithheld || p.Total != 0 {
		t.Errorf("callers under a path scope: page %+v, want the total withheld\n%s", p, got)
	}
}

// /metrics names every token and every repository: a token narrowed by role,
// repos or paths may not read it, and an unscoped admin token may.
func TestServeAllMetricsNeedAnUnscopedAdmin(t *testing.T) {
	base, tok := scopedAllFixture(t,
		tokenLine{Name: "every", Profile: "full"},
		tokenLine{Name: "boss", Profile: "full", Role: roleAdmin},
		tokenLine{Name: "alphaboss", Profile: "full", Role: roleAdmin, Repos: []string{"alpha"}},
		tokenLine{Name: "svcboss", Profile: "full", Role: roleAdmin, Paths: []string{"svc/**"}},
	)
	for name, want := range map[string]int{"every": http.StatusForbidden, "alphaboss": http.StatusForbidden, "svcboss": http.StatusForbidden, "boss": http.StatusOK} {
		if code, body := restDo(t, http.MethodGet, base+metricsPath, "", bearerOf(tok[name])); code != want {
			t.Errorf("%s: /metrics = %d, want %d\n%s", name, code, want, body)
		}
	}
	if code, _ := restDo(t, http.MethodGet, base+metricsPath, "", nil); code != http.StatusUnauthorized {
		t.Errorf("no token: /metrics = %d, want 401", code)
	}
}

// Under serve --all with a tokens file, a protocol call is recorded as on the
// one-project shared server: the token's name and the caller's address, and
// the repository by its served id; every repository's servers write the one
// log.
func TestServeAllAuditNamesTheTokenAndRepo(t *testing.T) {
	audit := filepath.Join(t.TempDir(), "audit.jsonl")
	base, tok := scopedAllFixtureAudit(t, audit, tokenLine{Name: "every", Profile: "full"})
	for _, id := range []string{"alpha", "beta"} {
		cs, err := connect(t, base+"/r/"+id+"/mcp", bearerOf(tok["every"]))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "overview", Arguments: map[string]any{}}); err != nil {
			t.Fatal(err)
		}
		_ = cs.Close()
	}
	var raw []byte
	for deadline := time.Now().Add(5 * time.Second); ; {
		raw, _ = os.ReadFile(audit)
		if strings.Count(string(raw), "\n") >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var ev struct {
			Transport  string `json:"transport"`
			TokenName  string `json:"token_name"`
			Repo       string `json:"repo"`
			RemoteAddr string `json:"remote_addr"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line is not JSON: %q", line)
		}
		got = append(got, ev.Transport+" "+ev.TokenName+" "+ev.Repo+" "+ev.RemoteAddr)
	}
	slices.Sort(got)
	want := []string{"mcp every alpha 127.0.0.1", "mcp every beta 127.0.0.1"}
	if !slices.Equal(got, want) {
		t.Errorf("audit lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
