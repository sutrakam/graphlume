package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// handoffTestGitBudget is far over what git needs on these small repositories,
// however busy the machine is.
const handoffTestGitBudget = 2 * time.Minute

// handoffOverServer starts the tool server as a default `serve` wires it
// (check-edits on, full profile) and returns a connected client session.
func handoffOverServer(t *testing.T, root string) *sdk.ClientSession {
	t.Helper()
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv, closeSrv, err := openAgentServer(ctx, g, agentServerOptions{
		Profile: config.MCPFull, CheckEdits: true,
		// What the capsule says is tested here, not the tool's own limit on
		// git: on a busy machine git passes it and nothing is diffed.
		HandoffGitBudget: handoffTestGitBudget,
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Run(ctx, serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sess.Close()
		cancel()
		<-done
		closeSrv()
	})
	return sess
}

type refreshedReply struct {
	Provenance struct {
		RefreshedFiles []string `json:"refreshed_files"`
	} `json:"provenance"`
}

type handoffReply struct {
	Handoff struct {
		LineMapping    string   `json:"line_mapping"`
		ChangedFiles   []string `json:"changed_files"`
		ChangedSymbols []struct {
			Name      string `json:"name"`
			File      string `json:"file"`
			StartLine int    `json:"start_line"`
			Change    string `json:"change"`
		} `json:"changed_symbols"`
		ExactCallers []struct {
			Name string `json:"name"`
			Of   string `json:"of"`
		} `json:"exact_callers"`
		Unresolved []string `json:"unresolved"`
		Caveats    []string `json:"caveats"`
	} `json:"handoff"`
}

// callTool calls name and decodes its structured result into out.
func callTool(t *testing.T, sess *sdk.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s failed: %v", name, res.Content[0].(*sdk.TextContent).Text)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
}

func callHandoff(t *testing.T, sess *sdk.ClientSession) handoffReply {
	t.Helper()
	var h handoffReply
	callTool(t, sess, "handoff", map[string]any{"goal": "edit"}, &h)
	return h
}

// TestHandoffCapsuleAfterEditRefreshMapsDefinitions: under a default serve,
// a tool call after an edit re-indexes the edited file, so the index holds
// the working tree's lines when handoff is asked. The capsule must map the
// diff's new-side lines onto those definitions, not report
// line_mapping_unaligned with no changed definitions. Lines are inserted
// above Later so the old and new sides disagree about where it is.
func TestHandoffCapsuleAfterEditRefreshMapsDefinitions(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"a.go": "package m\n\nfunc First(x int) int {\n\ty := x + 1\n\treturn y\n}\n\n" +
			"func Untouched() int {\n\treturn 7\n}\n\nfunc Later(v int) int {\n\treturn v * 2\n}\n",
		"use.go": "package m\n\nfunc UseLater() int { return Later(3) }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	sess := handoffOverServer(t, root)

	edited := "package m\n\nfunc First(x int) int {\n\ty := x + 1\n\ty++\n\ty++\n\ty++\n\treturn y\n}\n\n" +
		"func Untouched() int {\n\treturn 7\n}\n\nfunc Later(v int) int {\n\treturn v * 3\n}\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}

	var sym refreshedReply
	callTool(t, sess, "symbol", map[string]any{"name": "Later"}, &sym)
	if strings.Join(sym.Provenance.RefreshedFiles, ",") != "a.go" {
		t.Fatalf("the call after the edit did not re-index it first: refreshed %v", sym.Provenance.RefreshedFiles)
	}

	h := callHandoff(t, sess)
	if h.Handoff.LineMapping == "line_mapping_unaligned" || h.Handoff.LineMapping == "unavailable" {
		t.Fatalf("line mapping %s after an edit refresh: %+v", h.Handoff.LineMapping, h.Handoff)
	}
	got := map[string]int{}
	for _, s := range h.Handoff.ChangedSymbols {
		if s.Change != "modified" || s.File != "a.go" {
			t.Fatalf("changed symbol %+v, want modified definitions of a.go", s)
		}
		got[s.Name] = s.StartLine
	}
	if len(got) != 2 || got["First"] != 3 || got["Later"] != 15 {
		t.Fatalf("changed symbols %v, want First at 3 and Later at its working-tree line 15", got)
	}
	callerOfLater := false
	for _, c := range h.Handoff.ExactCallers {
		callerOfLater = callerOfLater || (c.Name == "UseLater" && c.Of == "Later")
	}
	if !callerOfLater {
		t.Fatalf("UseLater calls Later but is not an exact caller: %+v", h.Handoff.ExactCallers)
	}

	// Asked again with nothing edited in between, the capsule is the same:
	// the refresh found nothing, and the index still holds the edit.
	again := callHandoff(t, sess)
	if again.Handoff.LineMapping != h.Handoff.LineMapping || len(again.Handoff.ChangedSymbols) != 2 {
		t.Fatalf("second handoff differs: %+v", again.Handoff)
	}
}
