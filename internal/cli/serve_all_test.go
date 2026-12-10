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

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// serveAllFixture serves two indexed repositories, alpha and beta, the way
// `serve --http --all` does, and returns the test server's base URL.
func serveAllFixture(t *testing.T) string {
	t.Helper()
	a, b := twoProjects(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	g := globalFor(t, a, "")
	repos := []servedRepo{
		{ID: "beta", Root: b, DBPath: projectIndexPath(b)},
		{ID: "alpha", Root: a, DBPath: projectIndexPath(a)},
	}
	rs, err := newRepoServer(ctx, g, agentServerOptions{Profile: config.MCPFull}, repos, multirepo.RuntimePoolConfig{}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.Close)
	h := newHTTPHandler(nil, nil, httpServeOptions{Token: testToken, Repos: rs}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts.URL
}

var allBearer = map[string]string{"Authorization": "Bearer " + testToken}

func allGet(t *testing.T, url string, headers map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// Every registry repository has its own MCP endpoint and REST API under
// /r/<id>/, /repos lists the ids, and an id that is not served is a 404.
func TestServeAllRoutesPerRepo(t *testing.T) {
	base := serveAllFixture(t)

	code, body := allGet(t, base+reposPath, allBearer)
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
	if !slices.Equal(ids, []string{"alpha", "beta"}) {
		t.Errorf("/repos ids = %v, want [alpha beta]", ids)
	}
	if strings.Contains(body, string(os.PathSeparator)+"src"+string(os.PathSeparator)) {
		t.Errorf("/repos shows a path on the server's disk:\n%s", body)
	}
	if code, _ := allGet(t, base+reposPath, nil); code != http.StatusUnauthorized {
		t.Errorf("/repos without a token: %d, want 401", code)
	}

	for id, want := range map[string]string{"alpha": "alpha —", "beta": "beta —"} {
		cs, err := connect(t, base+"/r/"+id+"/mcp", allBearer)
		if err != nil {
			t.Fatalf("connect %s: %v", id, err)
		}
		text := overviewText(t, cs)
		_ = cs.Close()
		if !strings.Contains(text, want) {
			t.Errorf("/r/%s/mcp overview does not name %s:\n%s", id, want, text)
		}
	}

	code, body = restDo(t, http.MethodPost, base+"/r/beta/api/v1/tools/overview", `{}`, allBearer)
	if code != http.StatusOK || !strings.Contains(body, "beta —") || strings.Contains(body, "alpha —") {
		t.Errorf("/r/beta/api/v1 overview: %d\n%s", code, body)
	}
	if code, _ := restDo(t, http.MethodPost, base+"/r/beta/api/v1/tools/overview", `{}`, nil); code != http.StatusUnauthorized {
		t.Errorf("REST without a token: %d, want 401", code)
	}

	for _, p := range []string{"/r/gamma/mcp", "/r/gamma/api/v1/tools/overview", "/r/alpha/elsewhere", "/r/alpha", "/r/", "/mcp"} {
		if code, _ := restDo(t, http.MethodPost, base+p, `{}`, allBearer); code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}
}

// Every tool takes `project`: a call on alpha's endpoint naming beta is
// answered by beta's tools; a name that is no served repository gets the
// served ids, not an error.
func TestToolProjectArg(t *testing.T) {
	base := serveAllFixture(t)
	cs, err := connect(t, base+"/r/alpha/mcp", allBearer)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "overview" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		if !strings.Contains(string(raw), `"project"`) {
			t.Errorf("overview's schema has no project argument: %s", raw)
		}
	}

	if text := toolText(t, cs, "overview", map[string]any{"project": "beta"}); !strings.Contains(text, "beta —") || strings.Contains(text, "alpha —") {
		t.Errorf("overview with project=beta on alpha's endpoint:\n%s", text)
	}
	if text := toolText(t, cs, "overview", map[string]any{"project": "alpha"}); !strings.Contains(text, "alpha —") {
		t.Errorf("overview with project=alpha:\n%s", text)
	}
	if text := toolText(t, cs, "overview", map[string]any{}); !strings.Contains(text, "alpha —") {
		t.Errorf("overview with no project:\n%s", text)
	}
	text := toolText(t, cs, "overview", map[string]any{"project": "gamma"})
	if !strings.Contains(text, "gamma") || !strings.Contains(text, "alpha") || !strings.Contains(text, "beta") {
		t.Errorf("project=gamma should name the served repositories:\n%s", text)
	}

	// The REST API of a repository routes `project` the same way.
	code, body := restDo(t, http.MethodPost, base+"/r/alpha/api/v1/tools/overview", `{"project":"beta"}`, allBearer)
	if code != http.StatusOK || !strings.Contains(body, "beta —") {
		t.Errorf("REST overview with project=beta on alpha: %d\n%s", code, body)
	}
}

// The estate tool of any served repository answers across all of them, each
// named by its id.
func TestEstateAcrossServedRepos(t *testing.T) {
	base := serveAllFixture(t)
	cs, err := connect(t, base+"/r/alpha/mcp", allBearer)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	if !slices.Contains(listedTools(t, cs), "estate") {
		t.Fatalf("estate is not offered by a server of --all: %v", listedTools(t, cs))
	}
	text := toolText(t, cs, "estate", map[string]any{"action": "callers", "symbol": "beta:betaFn"})
	if !strings.Contains(text, "beta:main") {
		t.Errorf("estate callers of beta:betaFn from alpha's endpoint:\n%s", text)
	}
	roots := toolText(t, cs, "estate", map[string]any{"action": "roots"})
	if !strings.Contains(roots, "alpha") || !strings.Contains(roots, "beta") {
		t.Errorf("estate roots should list the served repositories:\n%s", roots)
	}
	if strings.Contains(roots, filepath.Join("src", "alphaproj")) {
		t.Errorf("estate roots shows a path on the server's disk:\n%s", roots)
	}
}
