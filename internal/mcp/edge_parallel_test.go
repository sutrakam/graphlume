package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// edgeCallDeadline bounds every single tool call in these tests. A call that
// is still running past it is a freeze, and the test dumps every goroutine so
// the stuck one can be named.
const edgeCallDeadline = 20 * time.Second

func dumpGoroutines(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	t.Logf("goroutine dump:\n%s", buf[:n])
}

// edgeRepo writes a small repository the path-taking tools can read.
func edgeRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("svc/flow.go", "package svc\n\n// entry is the entry.\nfunc entry() int {\n\treturn middle() + 1\n}\n\nfunc middle() int { return leaf() }\n")
	write("svc/store.go", "package svc\n\nfunc leaf() int { return 1 }\n")
	write(".env", "SECRET=1\n")
	return root
}

// parallelCalls are the calls fired concurrently: every new tool with good
// and bad arguments, and a few older read tools for contention.
func parallelCalls() []struct {
	name string
	args map[string]any
} {
	huge := strings.Repeat("x", 256<<10)
	return []struct {
		name string
		args map[string]any
	}{
		{"prompt", map[string]any{"task": "fix the entry function in svc", "mode": "always"}},
		{"prompt", map[string]any{"task": ""}},
		{"prompt", map[string]any{"task": huge, "mode": "always"}},
		{"prompt", map[string]any{"task": "\x00\x01\u202e`symbol` entry", "max_tokens": -5}},
		{"handoff", map[string]any{}},
		{"handoff", map[string]any{"base": "--output=/tmp/x"}},
		{"handoff", map[string]any{"budget": 1 << 30}},
		{"taint", map[string]any{"max_call_depth": 1 << 30, "max_states_per_source": -1}},
		{"taint", map[string]any{}},
		{"skeleton", map[string]any{"path": "svc/flow.go"}},
		{"skeleton", map[string]any{"path": "../../../../etc/passwd"}},
		{"skeleton", map[string]any{"path": `..\..\Windows\win.ini`}},
		{"skeleton", map[string]any{"path": `C:\Windows\win.ini`}},
		{"skeleton", map[string]any{"path": `\\server\share\x.go`}},
		{"skeleton", map[string]any{"path": "svc/\x00flow.go"}},
		{"skeleton", map[string]any{"path": ".env"}},
		{"skeleton", map[string]any{"path": ".GIT/config"}},
		{"precheck", map[string]any{"file_path": "svc/flow.go", "proposed_content": "package svc\nfunc {"}},
		{"precheck", map[string]any{"file_path": "x.py", "proposed_content": huge}},
		{"precheck", map[string]any{"file_path": "", "proposed_content": ""}},
		{"symbol", map[string]any{"name": "entry"}},
		{"callers", map[string]any{"symbol": "leaf"}},
	}
}

// Many concurrent calls, a third of them on contexts cancelled before or
// during the call, must all return within the deadline, and the server must
// keep answering afterwards. Run under -race -count=20.
func TestEdgeParallelToolCallsWithCancellationNeverHang(t *testing.T) {
	parallelTest(t)
	root := edgeRepo(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root))
	calls := parallelCalls()

	const workers = 48
	done := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			c := calls[w%len(calls)]
			ctx, cancel := context.WithTimeout(context.Background(), edgeCallDeadline)
			defer cancel()
			switch w % 3 {
			case 1: // cancelled before the call starts
				cancel()
			case 2: // cancelled while it runs
				go func() { time.Sleep(time.Duration(w%7) * time.Millisecond); cancel() }()
			}
			_, _ = fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: c.name, Arguments: c.args})
		}(w)
	}
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * edgeCallDeadline):
		dumpGoroutines(t)
		t.Fatal("parallel tool calls did not all return within the deadline")
	}

	// The server still answers every tool after the storm.
	for _, c := range calls {
		ctx, cancel := context.WithTimeout(context.Background(), edgeCallDeadline)
		res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: c.name, Arguments: c.args})
		cancel()
		if err != nil {
			dumpGoroutines(t)
			t.Fatalf("after the storm, %s(%v) failed at the protocol level: %v", c.name, shortArgs(c.args), err)
		}
		if res == nil {
			t.Fatalf("after the storm, %s returned no result", c.name)
		}
	}
}

func shortArgs(a map[string]any) string {
	b, _ := json.Marshal(a)
	if len(b) > 80 {
		return string(b[:80]) + "..."
	}
	return string(b)
}

// Every hostile path the skeleton tool is handed is refused as a tool error,
// never served and never a protocol failure. The state-directory, Windows and
// NUL forms are the ones not covered by the existing containment tests.
func TestEdgeSkeletonRefusesHostilePaths(t *testing.T) {
	parallelTest(t)
	root := edgeRepo(t)
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[remote]\nurl=https://u:p@h/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A symlink loop and a link that leads into .git.
	_ = os.Symlink("loop_b", filepath.Join(root, "loop_a"))
	_ = os.Symlink("loop_a", filepath.Join(root, "loop_b"))
	_ = os.Symlink(".git/config", filepath.Join(root, "innocent.go"))
	fs := newFullServer(t, seedChain, withRepoRoot(root))

	for _, p := range []string{
		"../../../../etc/passwd",
		`..\..\..\etc\passwd`,
		`C:\Windows\win.ini`,
		`C:/Windows/win.ini`,
		`\\server\share\x.go`,
		"svc/\x00flow.go",
		".env",
		".GIT/config",
		`.git\config`,
		"svc/../.git/config",
		"innocent.go",
		"loop_a",
		"/etc/passwd",
		filepath.Join(root, "..", "x"),
		strings.Repeat("a/", 4096) + "x.go",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), edgeCallDeadline)
		res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: "skeleton", Arguments: map[string]any{"path": p}})
		cancel()
		if err != nil {
			t.Fatalf("skeleton(%q): protocol error %v", shortPath(p), err)
		}
		if !res.IsError && !strings.Contains(resultText(res), "[REDACTED:sensitive-file]") {
			t.Errorf("skeleton(%q) was served:\n%s", shortPath(p), resultText(res))
		}
		if txt := resultText(res); strings.Contains(txt, "u:p@h") || strings.Contains(txt, "SECRET=1") || strings.Contains(txt, "root:") {
			t.Errorf("skeleton(%q) leaked file content: %s", shortPath(p), txt)
		}
	}
}

func shortPath(p string) string {
	if len(p) > 60 {
		return p[:60] + "..."
	}
	return p
}

// Malformed arguments to every new tool are tool errors with a message, not
// protocol failures or panics that take the session down.
func TestEdgeNewToolsRefuseMalformedArguments(t *testing.T) {
	parallelTest(t)
	root := edgeRepo(t)
	gitInit(t, root)
	fs := newFullServer(t, seedChain, withRepoRoot(root))
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"prompt", map[string]any{"task": 42}},
		{"prompt", map[string]any{"task": "x", "mode": "sometimes"}},
		{"prompt", map[string]any{"task": "x", "include_diff": "yes"}},
		{"handoff", map[string]any{"budget": "lots"}},
		{"handoff", map[string]any{"budget": -1}},
		{"handoff", map[string]any{"base": "HEAD~99999"}},
		{"handoff", map[string]any{"base": "$(touch /tmp/pwned)"}},
		{"taint", map[string]any{"max_call_depth": "deep"}},
		{"skeleton", map[string]any{"path": []any{"a", "b"}}},
		{"skeleton", map[string]any{}},
		{"precheck", map[string]any{"file_path": 7}},
		{"precheck", map[string]any{"file_path": "../../etc/passwd", "proposed_content": "x"}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), edgeCallDeadline)
		res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: c.name, Arguments: c.args})
		cancel()
		if err != nil {
			// The SDK refuses schema violations at the protocol level; that is
			// an acceptable refusal, but it must not have killed the session.
			continue
		}
		if !res.IsError {
			t.Errorf("%s(%s) accepted malformed arguments:\n%s", c.name, shortArgs(c.args), firstLines(resultText(res), 6))
		}
	}
	// The session survives all of the above.
	res := callTool(t, fs.sess, "symbol", map[string]any{"name": "entry"})
	if res.IsError {
		t.Fatalf("session broken after malformed calls: %s", resultText(res))
	}
	if _, err := os.Stat("/tmp/pwned"); err == nil {
		t.Fatal("a handoff base was run through a shell")
	}
}

// gitInit makes root a repository with one commit, so the git-reading tools
// reach their argument checks instead of stopping at "not a repository".
func gitInit(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v: %s", args, err, out)
		}
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// Audit writers on one file from several servers (an HTTP server answers
// many sessions; two servers may share $GRAPHLUME_AUDIT_LOG) while the file is
// rotated by copy-and-truncate, the only rotation an O_APPEND writer survives:
// every line in the rotated copy and the live file is one whole JSON event.
func TestEdgeAuditWritersDuringRotationKeepWholeLines(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	open := func() *os.File {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	logs := []*AuditLog{NewAuditLog(open()), NewAuditLog(open()), NewAuditLog(open())}
	const perWriter = 400
	var wg sync.WaitGroup
	for i, l := range logs {
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(i, g int, l *AuditLog) {
				defer wg.Done()
				for n := 0; n < perWriter; n++ {
					l.Record(AuditEvent{Tool: fmt.Sprintf("tool-%d-%d", i, g), rawArgs: json.RawMessage(`{"q":"` + strings.Repeat("y", n%300) + `"}`)})
				}
			}(i, g, l)
		}
	}
	var rotated [][]byte
	stop := make(chan struct{})
	rotDone := make(chan struct{})
	go func() {
		defer close(rotDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(path)
			if err == nil {
				rotated = append(rotated, b)
				_ = os.Truncate(path, 0)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	wg.Wait()
	close(stop)
	<-rotDone
	final, _ := os.ReadFile(path)
	rotated = append(rotated, final)

	// copytruncate can lose the lines written between the copy and the
	// truncate, and on Linux a copy taken during a write can end inside the line
	// being written. No other line may be torn: not one that has its newline,
	// and not the last one of the log once every writer is done.
	whole, torn := 0, 0
	for i, chunk := range rotated {
		if i < len(rotated)-1 {
			chunk = chunk[:bytes.LastIndexByte(chunk, '\n')+1]
		}
		for _, line := range bytes.Split(chunk, []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var ev map[string]any
			if json.Unmarshal(line, &ev) != nil {
				torn++
				continue
			}
			whole++
			if _, ok := ev["arguments"]; ok {
				t.Fatalf("raw arguments persisted: %s", line)
			}
		}
	}
	if torn > 0 {
		t.Fatalf("%d torn audit lines across rotation (%d whole)", torn, whole)
	}
	if whole == 0 {
		t.Fatal("no audit lines written")
	}
}
