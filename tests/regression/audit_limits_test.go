package regression

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// child is graphlume as its own process, on root.
func child(ctx context.Context, root string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"--project", root}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), childEnv+"=1")
	return cmd
}

// hubProject is one function called from n others and from n tests: the shape
// whose answers grew without bound.
func hubProject(t *testing.T, n int) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "go.mod", goMod)
	writeFile(t, root, "hub.go", "package shop\n\n// Hub is what every file calls.\nfunc Hub(id string) string { return id }\n")
	for i := range n {
		writeFile(t, root, fmt.Sprintf("use%03d.go", i), fmt.Sprintf("package shop\n\nfunc Use%03d() string { return Hub(\"a\") }\n", i))
		writeFile(t, root, fmt.Sprintf("use%03d_test.go", i),
			fmt.Sprintf("package shop\n\nimport \"testing\"\n\nfunc TestUse%03d(t *testing.T) { Hub(\"a\") }\n", i))
	}
	indexProject(t, root)
	return root
}

// connect starts `graphlume serve` on root and speaks MCP to it as an agent
// does.
func connect(t *testing.T, root string) *sdk.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	client := sdk.NewClient(&sdk.Implementation{Name: "gate", Version: "1"}, nil)
	sess, err := client.Connect(ctx, &sdk.CommandTransport{Command: child(ctx, root, "serve", "--profile", "full")}, nil)
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func call(t *testing.T, sess *sdk.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: %v", tool, args, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if txt, ok := c.(*sdk.TextContent); ok {
			b.WriteString(txt.Text)
		}
	}
	return b.String(), res.IsError
}

// TestAuditAgentAnswers holds the answers an agent reads: what they must not
// claim, and how many bytes they may take. A limit is about a quarter above the
// size when it was set; raise it only for an answer that says more.
func TestAuditAgentAnswers(t *testing.T) {
	sess := connect(t, hubProject(t, 60))
	for _, tc := range []struct {
		name    string
		tool    string
		args    map[string]any
		refused bool
		want    []string
		never   []string
		limit   int
	}{
		{name: "F1 an unknown folder is not an empty answer", tool: "callers", args: map[string]any{"name": "Hub", "within": "no/such/folder"},
			want: []string{"UNKNOWN — no indexed file is at or under"}, never: []string{"scan agrees", "0 caller"}},
		{name: "F2 a mistyped argument is the caller's", tool: "callers", args: map[string]any{"name": "Hub", "min_confidence": "hihg"},
			refused: true, never: []string{"failed internally"}},
		{name: "F3 B10 a page of proven calls is a page", tool: "callers", args: map[string]any{"name": "Hub", "limit": 5},
			want: []string{"Rows 1-5 of 120"}, never: []string{"INCOMPLETE", "a call to something else"}, limit: 1500},
		{name: "callers, default page", tool: "callers", args: map[string]any{"name": "Hub"}, limit: 2450},
		{name: "tests", tool: "tests", args: map[string]any{"symbol": "Hub"}, limit: 4000},
		{name: "impact", tool: "impact", args: map[string]any{"symbol": "Hub"}, limit: 7000},
		{name: "context", tool: "context", args: map[string]any{"task": "change what Hub returns"}, limit: 3000},
		{name: "plan", tool: "plan", args: map[string]any{"symbol": "Hub"}, limit: 9400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, refused := call(t, sess, tc.tool, tc.args)
			if refused != tc.refused {
				t.Errorf("refused %v, want %v", refused, tc.refused)
			}
			for _, w := range tc.want {
				if !strings.Contains(text, w) {
					t.Errorf("does not say %q", w)
				}
			}
			for _, n := range tc.never {
				if strings.Contains(text, n) {
					t.Errorf("says %q", n)
				}
			}
			t.Logf("%s: %d bytes", tc.tool, len(text))
			if tc.limit > 0 && len(text) > tc.limit {
				t.Errorf("%d bytes, over the limit of %d", len(text), tc.limit)
			}
			if t.Failed() {
				t.Logf("%.3000s", text)
			}
		})
	}
}

// TestAuditProcessorTime limits what a command costs in processor time, which,
// unlike the clock, a busy machine changes little. The limits are several times
// what an Apple M4 Pro took, for slower runners; they catch a command that starts doing
// far more work, not a slow drift.
func TestAuditProcessorTime(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector takes several times the processor time")
	}
	root := t.TempDir()
	syntheticTree(t, root, growthBase*growthFactor)
	indexProject(t, root)
	for _, tc := range []struct {
		name  string
		args  []string
		edit  bool
		limit time.Duration
	}{
		{"callers", []string{"callers", "Log"}, false, 3 * time.Second},
		{"index with nothing changed", []string{"index"}, false, 2 * time.Second},
		{"index after one comment", []string{"index"}, true, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var took time.Duration
			for i := range 3 {
				if tc.edit {
					writeFile(t, root, "util/log.go", fmt.Sprintf("package util\n\n// Log is edit %d.\nfunc Log(msg string) {}\n", i))
				}
				cmd := child(context.Background(), root, tc.args...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %v\n%s", tc.args, err, out)
				}
				took = cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
				t.Logf("%v", took.Round(time.Millisecond))
				if took <= tc.limit {
					return
				}
			}
			t.Errorf("took %v of processor time, over the limit of %v", took, tc.limit)
		})
	}
}

// TestAuditIndexOfTheLastRelease is B3: an index the released build made, after this
// build had run on the machine, was left unusable by the `migrate` this build
// told the user to run. GRAPHLUME_OLD_BIN is that release's binary;
// scripts/regression/gate.sh builds it from its tag.
func TestAuditIndexOfTheLastRelease(t *testing.T) {
	old := os.Getenv("GRAPHLUME_OLD_BIN")
	if old == "" {
		t.Skip("GRAPHLUME_OLD_BIN is not set; scripts/regression/gate.sh sets it")
	}
	for _, upgrade := range []string{"migrate", "index"} {
		t.Run(upgrade, func(t *testing.T) {
			// This build has run here first.
			other := t.TempDir()
			writeFile(t, other, "go.mod", goMod)
			indexProject(t, other)

			root := t.TempDir()
			writeFile(t, root, "go.mod", goMod)
			writeFile(t, root, "a.go", "package shop\n\nfunc Leaf() {}\n\nfunc top() { Leaf() }\n")
			for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
				cmd := exec.Command(old, args...)
				cmd.Dir = root
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("the released build: %v: %v\n%s", args, err, out)
				}
			}
			if out, err := ask(root, "callers", "Leaf"); err == nil || !strings.Contains(out, "graphlume migrate") {
				t.Errorf("an older index is not answered with what to run: %v\n%s", err, out)
			}
			graphlume(t, root, upgrade)
			graphlume(t, root, "resolve")
			if out, err := ask(root, "callers", "Leaf"); err != nil || !strings.Contains(out, "a.go:5") {
				t.Errorf("after %s: %v\n%s", upgrade, err, out)
			}
			if aside, _ := filepath.Glob(filepath.Join(root, ".graphlume", "index.db.untrusted-*")); len(aside) > 0 {
				t.Errorf("the index was set aside: %v", aside)
			}
		})
	}
}
