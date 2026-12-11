package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// rootsIndexedProject builds a one-function project with a real index under dir.
func rootsIndexedProject(t *testing.T, dir, fn string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"main.go": "package main\n\nfunc main() { " + fn + "() }\n\nfunc " + fn + "() {}\n"})
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, dir, step); err != nil {
			t.Fatalf("%s %s: %v\n%s", dir, step, err, out)
		}
	}
	return dir
}

// rootsSession serves an index found from the working directory (the guess)
// with root routing attached, and connects a client on a protocol that still
// has roots. failFirst is how many roots requests it leaves unanswered.
func rootsSession(t *testing.T, guess string, roots []string, failFirst int32) (*sdk.ClientSession, *sdk.Client, *atomic.Int32) {
	t.Helper()
	old, oldTimeout := rootsRetryDelays, rootsAskTimeout
	rootsRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
	rootsAskTimeout = 2 * time.Second
	t.Cleanup(func() { rootsRetryDelays, rootsAskTimeout = old, oldTimeout })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	g := globalFor(t, guess, "")
	g.cfg.ProjectName = filepath.Base(guess)
	opts := agentServerOptions{RootsView: &rootsView{}, Profile: config.MCPFull}
	srv, stop, err := openAgentServer(ctx, g, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(attachRootRouting(ctx, g, srv, opts, stop))
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, serverT) }()

	client := sdk.NewClient(&sdk.Implementation{Name: "roots-test", Version: "1"}, nil)
	var asked atomic.Int32
	client.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if method == "roots/list" && asked.Add(1) <= failFirst {
				return nil, context.DeadlineExceeded
			}
			return next(ctx, method, req)
		}
	})
	for _, r := range roots {
		client.AddRoots(&sdk.Root{URI: "file://" + r, Name: filepath.Base(r)}) //nolint:staticcheck // SA1019: the deprecated roots path is what this test exercises
	}
	cs, err := client.Connect(ctx, clientT, &sdk.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, client, &asked
}

func overviewText(t *testing.T, cs *sdk.ClientSession) string {
	t.Helper()
	return toolText(t, cs, "overview", map[string]any{})
}

func toolText(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return text.String()
}

// twoProjects builds two indexed projects whose overviews differ by name.
func twoProjects(t *testing.T) (a, b string) {
	t.Helper()
	home := isolateHome(t)
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	a = rootsIndexedProject(t, filepath.Join(home, "src", "alphaproj"), "alphaFn")
	b = rootsIndexedProject(t, filepath.Join(home, "src", "betaproj"), "betaFn")
	return a, b
}

// A client that has just started is often not ready for the roots request,
// and the server used to ask once, give up and answer for the folder it
// happened to be started in.
func TestRootsRetriedUntilAnswered(t *testing.T) {
	a, b := twoProjects(t)
	cs, _, asked := rootsSession(t, a, []string{b}, 2)
	text := overviewText(t, cs)
	if !strings.Contains(text, "betaproj") || strings.Contains(text, "alphaproj") {
		t.Fatalf("the answer is not for the client's root after two unanswered requests:\n%s", text)
	}
	if n := asked.Load(); n != 3 {
		t.Errorf("roots asked %d times, want 3 (two unanswered, one answered)", n)
	}
}

// The client's roots change while the session is open: the next call follows.
func TestRootsChangeMidCall(t *testing.T) {
	a, b := twoProjects(t)
	cs, client, _ := rootsSession(t, a, []string{a}, 0)
	if text := overviewText(t, cs); !strings.Contains(text, "alphaproj") {
		t.Fatalf("first answer:\n%s", text)
	}
	client.RemoveRoots("file://" + a)                                //nolint:staticcheck // SA1019: the deprecated roots path is what this test exercises
	client.AddRoots(&sdk.Root{URI: "file://" + b, Name: "betaproj"}) //nolint:staticcheck // SA1019: the deprecated roots path is what this test exercises
	deadline := time.Now().Add(10 * time.Second)
	for {
		text := overviewText(t, cs)
		if strings.Contains(text, "betaproj") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the roots changed the answer is still:\n%s", text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An index found above the working directory is a guess; a root the client
// names is not.
func TestRootBeatsStrayIndexAboveCwd(t *testing.T) {
	a, b := twoProjects(t)
	cs, _, _ := rootsSession(t, a, []string{b}, 0)
	if text := overviewText(t, cs); !strings.Contains(text, "betaproj") {
		t.Fatalf("a stray index beat the client's root:\n%s", text)
	}
}

// A client that opened three folders gets all of them: the estate tool lists
// them, a folder with no index is named with the command that builds one, and
// a call that names no project is answered by the first indexed root.
func TestMultiRootServesAll(t *testing.T) {
	a, b := twoProjects(t)
	bare := filepath.Join(filepath.Dir(a), "bareproj")
	if err := os.MkdirAll(bare, 0o750); err != nil {
		t.Fatal(err)
	}
	cs, _, _ := rootsSession(t, a, []string{bare, a, b}, 0)
	text := toolText(t, cs, "estate", map[string]any{"action": "roots"})
	for _, want := range []string{"alphaproj", "betaproj", "bareproj", "(no index)", "graphlume init --all"} {
		if !strings.Contains(text, want) {
			t.Errorf("the roots listing does not say %q:\n%s", want, text)
		}
	}
	if got := overviewText(t, cs); !strings.Contains(got, "alphaproj") {
		t.Errorf("a call naming no project is not answered by the first indexed root:\n%s", got)
	}
}

// project routes one call to another root, by folder name or path, and names
// what it cannot answer.
func TestProjectArgRoutes(t *testing.T) {
	a, b := twoProjects(t)
	bare := filepath.Join(filepath.Dir(a), "bareproj")
	if err := os.MkdirAll(bare, 0o750); err != nil {
		t.Fatal(err)
	}
	cs, _, _ := rootsSession(t, a, []string{a, b, bare}, 0)
	for _, by := range []string{"betaproj", b} {
		if text := toolText(t, cs, "overview", map[string]any{"project": by}); !strings.Contains(text, "betaproj") || strings.Contains(text, "alphaproj") {
			t.Errorf("project %q was not answered by betaproj:\n%s", by, text)
		}
	}
	if text := toolText(t, cs, "overview", map[string]any{"project": "alphaproj"}); !strings.Contains(text, "alphaproj") {
		t.Errorf("project naming the current root:\n%s", text)
	}
	if text := toolText(t, cs, "overview", map[string]any{"project": "bareproj"}); !strings.Contains(text, "no index") || !strings.Contains(text, "graphlume init --all") {
		t.Errorf("an unindexed root is not named with how to index it:\n%s", text)
	}
	text := toolText(t, cs, "overview", map[string]any{"project": "nosuch"})
	if !strings.Contains(text, "No open project is named nosuch") || !strings.Contains(text, "betaproj") {
		t.Errorf("an unknown project does not list the open ones:\n%s", text)
	}
}
