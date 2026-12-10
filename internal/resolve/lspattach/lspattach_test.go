package lspattach

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// serveFake answers initialize, definition and shutdown like an editor's
// language server would.
func serveFake(t *testing.T, c net.Conn, target string) {
	t.Helper()
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		n := 0
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
				n, _ = strconv.Atoi(v)
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		var req struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if req.ID == nil {
			continue
		}
		var result any = nil
		if req.Method == "initialize" {
			result = map[string]any{"capabilities": map[string]any{"definitionProvider": true}}
		}
		if req.Method == "textDocument/definition" {
			result = []map[string]any{{"uri": "file://" + target,
				"range": map[string]any{"start": map[string]int{"line": 9, "character": 5}, "end": map[string]int{"line": 9, "character": 8}}}}
		}
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *req.ID, "result": result})
		fmt.Fprintf(c, "Content-Length: %d\r\n\r\n%s", len(out), out)
	}
}

func TestLSPAttachResolvesSite(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "ls.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets unavailable:", err)
	}
	defer l.Close()
	target := filepath.Join(dir, "b.go")
	go func() {
		c, err := l.Accept()
		if err == nil {
			serveFake(t, c, target)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl, err := Attach(ctx, sock, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	got, err := cl.Resolve(ctx, []Site{{Path: filepath.Join(dir, "a.go"), Line: 3, Col: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 resolution, got %d", len(got))
	}
	r := got[0]
	if r.Target.Path != target || r.Target.Line != 10 || r.Target.Col != 6 {
		t.Errorf("target = %+v", r.Target)
	}
	if r.Confidence != model.ConfidenceHigh || r.Label != "lsp" {
		t.Errorf("tier/label = %s/%s", r.Confidence, r.Label)
	}
}

func TestLSPAttachNeverSpawns(t *testing.T) {
	// An unreachable address is an error, never a reason to start a server.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Attach(ctx, filepath.Join(t.TempDir(), "none.sock"), "/"); err == nil {
		t.Fatal("expected an error for an unreachable server")
	}
	// The package must not be able to start a process at all.
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range af.Imports {
			if im.Path.Value == `"os/exec"` {
				t.Errorf("%s imports os/exec", f)
			}
		}
	}
}
