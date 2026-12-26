package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/portal"
	"github.com/sutrakam/graphlume/internal/restapi"
)

// secretRouteFiles hold a credential in the forms that need the file's format
// or the whole of it to be recognised. The links have names that give neither
// away.
var (
	secretRouteFiles = map[string]string{
		"deploy/secret.yaml": "kind: Secret\nmetadata:\n  name: main\nstringData:\n  ordinary: 'fakewombat1a''fakewombat1b'\n",
		"deploy/app.yaml":    "kind: Deployment\nenv:\n- name: DB_PASSWORD\n  value: fakewombat2\n",
		"settings.xml":       "<config>\n<password>fakewombat3</password>\n<add key=\"ApiToken\" value=\"fakewombat4\"/>\n</config>\n",
		"Dockerfile":         "FROM alpine\nENV DB_PASSWORD fakewombat5\nRUN curl -H 'Authorization: Bearer fakewombat6' https://${HOST}\n",
		"app.properties":     "db.password fakewombat7\nname=main\n",
		"api.http":           "GET https://example.com/main\nAuthorization: Basic fakewombat8\n",
		"run.sh":             "main() {\n  app --password fakewombat9 --url https://${HOST}\n  x=${A:-${DB_PASSWORD:-fakewombat10}}\n}\n",
		"main.go": "package main\n\n// Main runs with --password=fakewombat11.\nfunc Main() string {\n" +
			"\treturn \"{\\\"password\\\":\\\"fakewombat12\\\"}\"\n}\n\nconst DBPassword = \"fakewombat13\"\n",
	}
	secretRouteLinks = map[string]string{
		"notes.txt": "deploy/secret.yaml", "view.txt": "settings.xml", "image.txt": "Dockerfile", "conf.txt": "app.properties",
	}
)

// secretRouteServers are the web servers in front of the API. A build with
// more of them adds each in its own test file.
var secretRouteServers = map[string]func(api http.Handler) http.Handler{"portal": func(api http.Handler) http.Handler { return portal.Handler(api) }}

const secretRouteMark = "fakewombat"

func secretRouteRepo(t *testing.T) (root string, paths []string) {
	t.Helper()
	root = isolate(t)
	for name, body := range secretRouteFiles {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, name)
	}
	for name, to := range secretRouteLinks {
		if err := os.Symlink(filepath.FromSlash(to), filepath.Join(root, name)); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
		paths = append(paths, name)
	}
	for _, step := range []string{"init", "index"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	return root, paths
}

var secretRouteQueries = []string{"password", "DB_PASSWORD", "ordinary", "Main", "DBPassword", "ApiToken", "Authorization", "main"}

// TestEveryRouteRedacts asks every tool the server has, through each web
// server, and every command that prints repository text about the same
// files: none may print a credential of theirs. A tool added later is asked
// too, by the names of its arguments.
func TestEveryRouteRedacts(t *testing.T) {
	root, paths := secretRouteRepo(t)
	redacted := 0
	check := func(what, out string) {
		t.Helper()
		redacted += strings.Count(out, "[REDACTED")
		if i := strings.Index(out, secretRouteMark); i >= 0 {
			t.Errorf("%s printed a credential: ...%s", what, out[max(0, i-160):min(len(out), i+40)])
		}
	}

	t.Run("commands", func(t *testing.T) {
		var calls [][]string
		for _, p := range paths {
			calls = append(calls, []string{"outline", p}, []string{"outline", p, "--json"}, []string{"scope", "change " + p})
		}
		for _, q := range secretRouteQueries {
			calls = append(calls, []string{"search", q}, []string{"search", q, "--json"}, []string{"symbol", q}, []string{"symbol", q, "--json"},
				[]string{"explore", q}, []string{"context", q}, []string{"context", "change " + q, "--json"}, []string{"mentions", q})
		}
		calls = append(calls, []string{"pack"}, []string{"export"}, []string{"config"}, []string{"config", "--json"}, []string{"infra"},
			[]string{"infra", "--json"}, []string{"handoff"}, []string{"tour"}, []string{"brief", "--print"}, []string{"api"}, []string{"guard"},
			[]string{"pattern", "return $X"}, []string{"query", "SELECT * FROM symbols"}, []string{"query", "SELECT path, content FROM files_fts"},
			[]string{"wiki", "--out", filepath.Join(t.TempDir(), "wiki")})
		for _, c := range calls {
			out, err := run(t, root, c...)
			if err != nil {
				t.Logf("%v: %v", c, err)
			}
			check(strings.Join(c, " "), out)
		}
	})

	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatalf("configure: %v", err)
	}
	ctx := context.Background()
	srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull})
	if err != nil {
		t.Fatalf("open agent server: %v", err)
	}
	t.Cleanup(closeServer)
	inv, err := srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inv.Close() })
	tools, err := inv.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := restapi.Handler(inv, restapi.Info{Project: "fixture", Version: "test", Profile: "full"})
	for name, serve := range secretRouteServers {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(serve(api))
			defer ts.Close()
			answered := 0
			for _, tool := range tools {
				for _, args := range secretRouteArgs(t, tool.InputSchema, paths) {
					status, body := restDo(t, http.MethodPost, ts.URL+restapi.BasePath+"/tools/"+tool.Name, args,
						map[string]string{"Content-Type": "application/json"})
					if status == http.StatusOK {
						answered++
					}
					check(tool.Name+" "+args, strings.ReplaceAll(body, args, ""))
				}
			}
			if answered < len(tools) {
				t.Errorf("only %d calls were answered, for %d tools", answered, len(tools))
			}
		})
	}
	if redacted == 0 {
		t.Error("nothing was redacted, so nothing was shown")
	}
}

// secretRouteArgs are calls of a tool about each path and each query, made
// from the names of the arguments its schema has.
func secretRouteArgs(t *testing.T, schema json.RawMessage, paths []string) []string {
	t.Helper()
	var s struct {
		Properties map[string]struct {
			Type any `json:"type"`
			Enum []any
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(schema, &s); err != nil {
		t.Fatal(err)
	}
	array := func(typ any) bool { b, _ := json.Marshal(typ); return strings.Contains(string(b), "array") }
	seen := map[string]bool{}
	var out []string
	for i := range max(len(paths), len(secretRouteQueries)) {
		p, q := paths[i%len(paths)], secretRouteQueries[i%len(secretRouteQueries)]
		args := map[string]any{}
		for name, prop := range s.Properties {
			var v any
			switch name {
			case "path", "file", "file_path", "paths", "files":
				v = p
			case "query", "name", "symbol", "symbols", "names", "queries", "from", "to", "key", "target", "tables":
				v = q
			case "task", "request", "goal", "prompt", "text":
				v = "change " + q + " in " + p
			case "pattern":
				v = "return $X"
			case "start_line", "line":
				v = 1
			case "end_line":
				v = 9
			case "diff", "patch":
				v = "--- a/run.sh\n+++ b/run.sh\n@@ -1,2 +1,2 @@\n main() {\n-  x\n+  app --password " + secretRouteMark + "9 --url https://${HOST}\n"
			default:
				continue
			}
			if array(prop.Type) {
				v = []any{v}
			}
			args[name] = v
		}
		if b, err := json.Marshal(args); err != nil {
			t.Fatal(err)
		} else if !seen[string(b)] {
			seen[string(b)] = true
			out = append(out, string(b))
		}
	}
	return out
}
