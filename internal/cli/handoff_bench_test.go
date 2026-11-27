package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Size of the synthetic repository BenchmarkHandoffAfterEditRefresh edits:
// services of Python route and service modules mounted by a main module, and
// a chain of Go packages each importing the one before.
const (
	benchServices      = 30
	benchModules       = 20 // route and service module pairs per service
	benchGoPackages    = 40
	benchGoFilesPerPkg = 10
)

// syntheticServiceRepo returns the files of a repository shaped like a
// service estate: every route handler calls its service module, every
// service mounts its routers, and the Go packages call across imports, so
// an edit pays the repository-wide passes (route mounting, binding figures,
// Go type checking) that a real one does. It also returns, for each file an
// edit may touch, the line inside a function body to edit.
func syntheticServiceRepo() (map[string]string, []benchEdit) {
	files := map[string]string{"go.mod": "module example.com/bench\n\ngo 1.22\n"}
	var edits []benchEdit
	for s := 0; s < benchServices; s++ {
		root := fmt.Sprintf("services/svc%02d/app", s)
		var main strings.Builder
		main.WriteString("from fastapi import FastAPI\n\n")
		for m := 0; m < benchModules; m++ {
			fmt.Fprintf(&main, "from app.api.routes import r%02d\n", m)
		}
		main.WriteString("\napp = FastAPI()\n")
		for m := 0; m < benchModules; m++ {
			fmt.Fprintf(&main, "app.include_router(r%02d.router, prefix=\"/api/v1\")\n", m)
		}
		files[root+"/main.py"] = main.String()
		files[root+"/__init__.py"] = ""
		files[root+"/api/__init__.py"] = ""
		files[root+"/api/routes/__init__.py"] = ""
		files[root+"/services/__init__.py"] = ""
		for m := 0; m < benchModules; m++ {
			route := fmt.Sprintf("%s/api/routes/r%02d.py", root, m)
			files[route] = fill(`from fastapi import APIRouter

from app.services import s{N} as svc

router = APIRouter(prefix="/r{N}")


@router.get("/items/{item_id}")
def get_item_{N}(item_id: int):
    total = 0
    for i in range(item_id):
        total += i
    value = svc.compute_{N}(total)
    return {"id": item_id, "value": value}


@router.post("/items")
def create_item_{N}(body: dict):
    checked = svc.validate_{N}(body)
    stored = svc.store_{N}(checked)
    return {"stored": stored}
`, m, "")
			edits = append(edits, benchEdit{path: route, line: 12})
			service := fmt.Sprintf("%s/services/s%02d.py", root, m)
			files[service] = fill(`def compute_{N}(x):
    y = x * 2
    z = helper_{N}(y)
    return z + 1


def helper_{N}(v):
    out = []
    for i in range(v % 7):
        out.append(i * v)
    return sum(out)


def validate_{N}(body):
    if not body:
        raise ValueError("empty body")
    return dict(body)


def store_{N}(body):
    key = str(sorted(body))
    return compute_{N}(len(key))
`, m, "")
			edits = append(edits, benchEdit{path: service, line: 9})
		}
	}
	for p := 0; p < benchGoPackages; p++ {
		for f := 0; f < benchGoFilesPerPkg; f++ {
			var body strings.Builder
			fmt.Fprintf(&body, "package p%02d\n\n", p)
			call := fmt.Sprintf("helper%02d(y)", f)
			if p > 0 {
				fmt.Fprintf(&body, "import \"example.com/bench/p%02d\"\n\n", p-1)
				call = fmt.Sprintf("p%02d.F%02d(y)", p-1, f)
			}
			body.WriteString(fill(`// F{N} is one step of the package chain.
func F{N}(x int) int {
	y := x + 1
	z := {CALL}
	for i := 0; i < 3; i++ {
		z += i
	}
	return z
}

func helper{N}(v int) int {
	return v * 2
}
`, f, call))
			path := fmt.Sprintf("go/p%02d/f%02d.go", p, f)
			files[path] = body.String()
			edits = append(edits, benchEdit{path: path, line: 9})
		}
	}
	return files, edits
}

// fill puts n, zero-padded to two digits, in place of {N} in template,
// and call in place of {CALL}.
func fill(template string, n int, call string) string {
	return strings.NewReplacer("{N}", fmt.Sprintf("%02d", n), "{CALL}", call).Replace(template)
}

// benchEdit is a line inside a function body that an edit appends a comment
// to.
type benchEdit struct {
	path string
	line int
}

// apply appends a comment to the edit's line, as an agent's small change
// does, without changing what the file defines.
func (e benchEdit) apply(tb testing.TB, root string) {
	tb.Helper()
	full := filepath.Join(root, filepath.FromSlash(e.path))
	data, err := os.ReadFile(full)
	if err != nil {
		tb.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	mark := "  # edited"
	if strings.HasSuffix(e.path, ".go") {
		mark = " // edited"
	}
	lines[e.line-1] += mark
	if err := os.WriteFile(full, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		tb.Fatal(err)
	}
}

// BenchmarkHandoffAfterEditRefresh is one step of an agent's session on a
// default server (check-edits on): a file is edited, another tool's call
// re-indexes it, and handoff is asked. handoff does not run the check, so
// only handoff is timed, over an index that holds every edit, and each
// answer must map the edits on the working tree's lines. Each iteration edits a file not edited before,
// Python and Go in turn, so the diff grows as a session's does. PLAN §6.4
// sets handoff's p95 at 2 s.
func BenchmarkHandoffAfterEditRefresh(b *testing.B) {
	root := isolate(b)
	files, edits := syntheticServiceRepo()
	gitRepo(b, root, files)
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(b, root, args...); err != nil {
			b.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if b.N > len(edits) {
		b.Fatalf("%d iterations, but the repository has %d files to edit: pass -benchtime %dx or less", b.N, len(edits), len(edits))
	}
	// Python and Go alternate: the edit list is Python first, Go after.
	order := make([]benchEdit, 0, len(edits))
	py, gofiles := edits[:benchServices*benchModules*2], edits[benchServices*benchModules*2:]
	for i := 0; len(order) < len(edits); i++ {
		if i < len(py) {
			order = append(order, py[i])
		}
		if i < len(gofiles) {
			order = append(order, gofiles[i])
		}
	}

	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	// The server reads; the refresher writes, as `serve` wires them. It is
	// called directly so every iteration checks: a server throttles checks
	// to one every two seconds, and a step here can be quicker than that.
	// The server has no refresher of its own: handoff never runs one, and
	// this way nothing else writes while it is timed.
	srv, closeSrv, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull})
	if err != nil {
		b.Fatal(err)
	}
	defer closeSrv()
	refresher := newEditRefresher(g, g.DBPath())
	defer refresher.Close()
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "bench", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = sess.Close() }()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		order[i].apply(b, root)
		refresher.Invalidate()
		if out := refresher.Refresh(ctx); out.Err != nil || len(out.Refreshed) != 1 {
			b.Fatalf("edit %d (%s): refreshed %v, err %v; want the one edited file", i+1, order[i].path, out.Refreshed, out.Err)
		}
		b.StartTimer()

		res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "handoff", Arguments: map[string]any{"goal": "scripted edits"}})
		if err != nil {
			b.Fatalf("handoff: %v", err)
		}
		if res.IsError {
			b.Fatalf("handoff after edit %d failed: %v", i+1, res.Content)
		}
		b.StopTimer()
		var h handoffReply
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, &h); err != nil {
			b.Fatal(err)
		}
		if h.Handoff.LineMapping != "aligned_to_working_tree" || len(h.Handoff.ChangedSymbols) == 0 {
			b.Fatalf("handoff after edit %d mapped nothing: %+v", i+1, h.Handoff)
		}
		b.StartTimer()
	}
}
