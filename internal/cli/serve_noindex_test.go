package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

// testGlobal is the state a command gets for a project, without running one.
func testGlobal(t *testing.T, root string) *Global {
	t.Helper()
	return &Global{cfg: mustConfig(t, root), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// A client that launches `graphlume serve` on a project nobody has indexed
// must not see the process die. It gets a server that lists its tools and
// answers every call with what to run and where, and that starts answering
// from the index once one exists, with no restart and without ever indexing
// on its own.
func TestServeWithoutAnIndexAnswersWithWhatToRun(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"main.go": "package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n",
	})
	g := testGlobal(t, root)
	ctx := context.Background()

	srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatalf("a project with no index must still get a server: %v", err)
	}
	defer stop()
	if len(srv.Tools()) == 0 {
		t.Fatal("the server lists no tools")
	}
	inv, err := srv.NewInvoker(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()

	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range srv.Tools() {
		// Whatever the arguments, including none where some are required:
		// the answer a client needs is the same.
		res, err := inv.Call(ctx, tool, json.RawMessage(`{}`))
		if err != nil {
			t.Errorf("%s: %v", tool, err)
			continue
		}
		if res.IsError {
			t.Errorf("%s: a missing index is not a tool failure:\n%s", tool, res.Text)
		}
		// Not a bare answer either: an agent acts on a first line without a
		// lead word.
		if !strings.HasPrefix(res.Text, "UNKNOWN — ") {
			t.Errorf("%s: the answer does not open UNKNOWN:\n%s", tool, res.Text)
		}
		for _, want := range []string{
			"no index yet", abs, "graphlume init", "graphlume index", "graphlume resolve",
			"does not need restarting", "does not start indexing on its own",
		} {
			if !strings.Contains(res.Text, want) {
				t.Errorf("%s: the answer does not say %q:\n%s", tool, want, res.Text)
			}
		}
		var env struct {
			IndexStatus string   `json:"index_status"`
			Notes       []string `json:"notes"`
		}
		if err := json.Unmarshal(res.Structured, &env); err != nil || env.IndexStatus != "absent" || len(env.Notes) == 0 {
			t.Errorf("%s: structured answer = %s (%v), want index_status absent with notes", tool, res.Structured, err)
		}
	}

	// Nothing was indexed and nothing was written to the project.
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Errorf("serving a project with no index created %s in it (stat: %v)", IndexDir, err)
	}

	// The user runs what the answer said to run. The SAME server now answers
	// from the index.
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	res, err := inv.Call(ctx, "overview", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		IndexStatus string `json:"index_status"`
	}
	if err := json.Unmarshal(res.Structured, &env); err != nil || env.IndexStatus == "absent" || env.IndexStatus == "" {
		t.Errorf("after the index was built the running server still answers %q:\n%s", env.IndexStatus, res.Text)
	}
	if strings.Contains(res.Text, "no index yet") {
		t.Errorf("after the index was built the running server still says there is none:\n%s", res.Text)
	}
}

// Who gets the running server and who gets the exit message.
func TestServeWithoutAnIndexOnlyForALaunchedStdioServer(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		name           string
		http, terminal bool
		want           bool
	}{
		{"launched by a client over a pipe", false, false, true},
		{"typed in a terminal", false, true, false},
		{"--http from a terminal", true, true, false},
		{"--http from a supervisor", true, false, false},
	} {
		if got := serveWithoutIndex(tc.http, tc.terminal); got != tc.want {
			t.Errorf("%s: serve anyway = %v, want %v", tc.name, got, tc.want)
		}
	}

	// And the command itself: --http on a project with no index still exits
	// with the message a person at a terminal can act on.
	root := isolate(t)
	out, err := run(t, root, "serve", "--http", "127.0.0.1:0")
	if err == nil || !strings.Contains(err.Error(), "no index at") || !strings.Contains(err.Error(), "graphlume init") {
		t.Errorf("serve --http without an index: err = %v\n%s", err, out)
	}
	// --list-tools needs no index to say which tools exist.
	out, err = run(t, root, "serve", "--list-tools")
	if err != nil || !strings.Contains(out, "overview") {
		t.Errorf("serve --list-tools without an index: %v\n%s", err, out)
	}
}

func TestCdTargetQuotesOnlyWhenNeeded(t *testing.T) {
	parallelTest(t)
	for in, want := range map[string]string{
		"/home/dev/app":         "/home/dev/app",
		"/Users/dev/my project": `"/Users/dev/my project"`,
		`C:\Users\dev\app`:      `C:\Users\dev\app`,
		`C:\Program Files\app`:  `"C:\Program Files\app"`,
	} {
		if got := cdTarget(in); got != want {
			t.Errorf("cdTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

// A folder's name is not the user's to vouch for (a clone brings it), and the
// command it is put in is pasted or run by an agent: nothing in the name may
// reach the shell as anything but the name.
func TestCdTargetNeverLetsAFolderNameRunACommand(t *testing.T) {
	parallelTest(t)
	base := t.TempDir()
	for _, name := range []string{
		"$(touch pwned)", "`touch pwned`", "a|touch pwned", `a"; touch pwned; "`, "a;touch pwned", "a&touch pwned",
		"it's $(touch pwned)", "a>pwned", "a\ntouch pwned", `trailing\`, "${HOME}", "plain", "with space", "it's",
	} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Skipf("this file system refuses the name %q: %v", name, err)
		}
		sh := exec.Command("/bin/sh", "-c", "cd "+cdTarget(dir)+" && pwd -P")
		sh.Dir = base
		out, err := sh.CombinedOutput()
		want, werr := filepath.EvalSymlinks(dir)
		if werr != nil {
			t.Fatal(werr)
		}
		if err != nil || string(out) != want+"\n" {
			t.Errorf("cd %s went to %q (%v), want %q", cdTarget(dir), out, err, want)
		}
	}
	for _, where := range []string{base, filepath.Join(base, "plain")} {
		if _, err := os.Stat(filepath.Join(where, "pwned")); err == nil {
			t.Error("a folder name ran a command")
		}
	}
	// No one quoting is safe in both PowerShell and cmd.exe, so such a path is
	// left out of the command; the answer names it on a line of its own.
	for _, in := range []string{`C:\$(calc)`, "C:\\`calc", `C:\%PATH%`,
		"C:\\a\u201d;calc;\u201c", "C:\\a\u201e;calc;\u201e"} {
		if got := cdTarget(in); strings.ContainsAny(got, "$`%\u201c\u201d\u201e") {
			t.Errorf("cdTarget(%q) = %s", in, got)
		}
	}
}

func TestPickWorkspaceRootPrefersIndexedRoot(t *testing.T) {
	parallelTest(t)
	unindexed := t.TempDir()
	indexed := t.TempDir()
	if err := os.MkdirAll(filepath.Join(indexed, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectIndexPath(indexed), []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := pickWorkspaceRoot([]string{
		"file:///",
		"file://" + unindexed,
		"file://" + indexed,
	})
	if got != indexed {
		t.Errorf("pickWorkspaceRoot = %q, want %q", got, indexed)
	}
	gotUnindexed := pickWorkspaceRoot([]string{
		"https://example.com/ignored",
		"file://" + unindexed,
	})
	if gotUnindexed != unindexed {
		t.Errorf("pickWorkspaceRoot unindexed = %q, want %q", gotUnindexed, unindexed)
	}
}

// initializeInstructions is what a client is sent when it connects to srv.
func initializeInstructions(t *testing.T, srv *devmcp.Server) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	clientT, serverT := sdk.NewInMemoryTransports()
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Run(ctx, serverT) }()
	defer func() { cancel(); <-done }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	return sess.InitializeResult().Instructions
}

// TestServeStartedInHomeSaysSoAndNeverSuggestsIndexingIt: a desktop client
// started the server in the home directory and named no workspace; the
// answer told the agent to build an index there, and the agent rebuilt a
// project's index for twenty minutes.
func TestServeStartedInHomeSaysSoAndNeverSuggestsIndexingIt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	g := testGlobal(t, home)
	ctx := context.Background()
	srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	inv, err := srv.NewInvoker(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()
	res, err := inv.Call(ctx, srv.Tools()[0], json.RawMessage(`{}`))
	if err != nil || res.IsError {
		t.Fatalf("call: %v %+v", err, res)
	}
	if !strings.Contains(res.Text, "started outside any project") || !strings.Contains(res.Text, "--project") {
		t.Errorf("the answer does not say the server started outside a project:\n%s", res.Text)
	}
	// A command run there does not send anybody to index it either.
	if err := errNoIndex(filepath.Join(home, IndexDir, IndexFile)); !errors.Is(err, errNotIndexed) ||
		strings.Contains(err.Error(), "init --index") || !strings.Contains(err.Error(), "--project") {
		t.Errorf("errNoIndex in the home directory = %v", err)
	}
	if err := errNoIndex(filepath.Join(t.TempDir(), IndexDir, IndexFile)); !strings.Contains(err.Error(), "init --index") {
		t.Errorf("errNoIndex in a project = %v; want the command that makes one", err)
	}
	if in := initializeInstructions(t, srv); !strings.Contains(in, "started outside any project") || strings.Contains(in, "graphlume init") {
		t.Errorf("the start-up instructions do not say where the server is:\n%s", in)
	}
	for _, bad := range []string{"graphlume init", "graphlume index", "cd "} {
		if strings.Contains(res.Text, bad) {
			t.Errorf("the answer suggests %q in the home directory:\n%s", bad, res.Text)
		}
	}
}

// TestWorkspaceRootsNeverPickHome: a client naming the home folder as a
// workspace must not make it the project.
func TestWorkspaceRootsNeverPickHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := filepath.Join(home, "src", "app")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := pickWorkspaceRoot([]string{"file://" + home}); got != "" {
		t.Errorf("picked %q for a home-folder root", got)
	}
	if got := pickWorkspaceRoot([]string{"file://" + home, "file://" + project}); got != project {
		t.Errorf("picked %q, want the project %q", got, project)
	}
}

// A client that never answers the roots request used to hold the first tool
// call for the whole retry schedule (0.5+1+2+4 s plus every request's own
// timeout) before it got the answer the server already had. The call now
// answers with what is known while discovery goes on behind it.
func TestPendingServerFirstCallDoesNotWaitOutRootsRetries(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	g := testGlobal(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	// A client that declares roots and never answers the request for them.
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, serverT) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "silent-roots", Version: "1"}, nil)
	var asked atomic.Int32
	client.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if method == "roots/list" {
				asked.Add(1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return next(ctx, method, req)
		}
	})
	cs, err := client.Connect(ctx, clientT, &sdk.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	start := time.Now()
	text := toolText(t, cs, srv.Tools()[0], map[string]any{})
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("the first call took %v waiting for roots; want about a second at most", took)
	}
	if !strings.Contains(text, "graphlume init") {
		t.Errorf("the first call does not say what to run:\n%s", text)
	}
	if asked.Load() == 0 {
		t.Error("the client's roots were never asked for")
	}
	// A second call does not wait again while discovery is still going.
	start = time.Now()
	_ = toolText(t, cs, srv.Tools()[0], map[string]any{})
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("the second call took %v", took)
	}
}
