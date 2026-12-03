package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/attrib"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// scriptedServer answers the way real servers do: it asks the client for
// configuration before answering references, refuses hover, never answers
// "textDocument/slow", and reports what the client sent back.
type scriptedServer struct {
	configReply chan map[string]json.RawMessage
	cancelled   chan json.RawMessage
}

func (s scriptedServer) run(r io.Reader, w io.Writer) {
	br := bufio.NewReader(r)
	send := func(v any) {
		b, _ := json.Marshal(v)
		_ = WriteMessage(w, b)
	}
	for {
		msg, err := ReadMessage(br)
		if err != nil {
			return
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		var method string
		_ = json.Unmarshal(m["method"], &method)
		switch method {
		case "textDocument/references":
			send(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "workspace/configuration",
				"params": map[string]any{"items": []any{map[string]any{"section": "a"}, map[string]any{"section": "b"}, map[string]any{"section": "c"}}}})
			raw, err := ReadMessage(br)
			if err != nil {
				return
			}
			var reply map[string]json.RawMessage
			_ = json.Unmarshal(raw, &reply)
			s.configReply <- reply
			loc := func(uri string, line int) map[string]any {
				return map[string]any{"uri": uri, "range": map[string]any{
					"start": map[string]any{"line": line, "character": 1}, "end": map[string]any{"line": line, "character": 5}}}
			}
			send(map[string]any{"jsonrpc": "2.0", "id": m["id"],
				"result": []any{loc("file:///w/a.go", 3), loc("file:///w/b.go", 9)}})
		case "textDocument/hover":
			send(map[string]any{"jsonrpc": "2.0", "id": m["id"],
				"error": map[string]any{"code": -32601, "message": "method not found"}})
		case "$/cancelRequest":
			s.cancelled <- m["params"]
		}
	}
}

func scriptedClient(t *testing.T) (*Client, scriptedServer) {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	srv := scriptedServer{configReply: make(chan map[string]json.RawMessage, 1), cancelled: make(chan json.RawMessage, 1)}
	go srv.run(c2sR, s2cW)
	c := &Client{stdin: c2sW, serverName: "scripted", pending: make(map[int64]chan *Response), done: make(chan struct{})}
	go c.readLoop(bufio.NewReader(s2cR))
	t.Cleanup(func() { _ = c2sW.Close(); _ = s2cW.Close() })
	return c, srv
}

func TestReferencesAnswersTheServersConfigurationRequestFirst(t *testing.T) {
	c, srv := scriptedClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	locs, err := c.References(ctx, "/w/a.go", 3, 1, true)
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if len(locs) != 2 || locs[1].URI != "file:///w/b.go" || locs[1].Range.Start.Line != 9 {
		t.Errorf("locations = %+v", locs)
	}
	reply := <-srv.configReply
	var items []map[string]any
	if err := json.Unmarshal(reply["result"], &items); err != nil || len(items) != 3 {
		t.Errorf("configuration reply = %s; want three empty objects, one per item asked for", reply["result"])
	}
	if string(reply["id"]) != "900" {
		t.Errorf("the reply answers id %s, not the server's 900", reply["id"])
	}
	if c.ServerName() != "scripted" {
		t.Errorf("ServerName = %q", c.ServerName())
	}
}

func TestAServerErrorReachesTheCallerAsOne(t *testing.T) {
	c, _ := scriptedClient(t)
	_, err := c.Call(context.Background(), "textDocument/hover", nil)
	var rpc *ResponseError
	if !errors.As(err, &rpc) || rpc.Code != -32601 || err.Error() != "lsp: rpc error -32601: method not found" {
		t.Errorf("err = %v; want the server's -32601 as a *ResponseError", err)
	}
}

func TestACallerThatGivesUpCancelsTheRequestOnTheServer(t *testing.T) {
	c, srv := scriptedClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.Call(ctx, "textDocument/slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v; want the deadline", err)
	}
	select {
	case params := <-srv.cancelled:
		var p struct {
			ID int64 `json:"id"`
		}
		if json.Unmarshal(params, &p) != nil || p.ID != 1 {
			t.Errorf("$/cancelRequest params = %s; want the request's id 1", params)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server was never told to stop working on the request")
	}
}

func TestLookupEnclosingPicksTheInnermostDefinition(t *testing.T) {
	rng := func(sl, sc, el, ec int) model.Range {
		return model.Range{Start: model.Position{Line: sl, Col: sc}, End: model.Position{Line: el, Col: ec}}
	}
	idx := &symbolIndex{byFile: map[string][]fileSymbol{"a.go": {
		{id: 1, name: "Outer", rng: rng(1, 0, 40, 1)},
		{id: 2, name: "inner", rng: rng(10, 4, 20, 5)},
		{id: 3, name: "sibling", rng: rng(25, 0, 30, 1)},
	}}}
	for _, tc := range []struct {
		line, col int
		want      int64
		ok        bool
	}{
		{12, 8, 2, true},  // inside inner, inside Outer: the innermost
		{10, 3, 1, true},  // inner's first line, before its first column
		{20, 6, 1, true},  // inner's last line, after its last column
		{27, 0, 3, true},  // the sibling
		{50, 0, 0, false}, // past every definition
	} {
		got, ok := idx.lookupEnclosing("a.go", tc.line, tc.col)
		if got != tc.want || ok != tc.ok {
			t.Errorf("lookupEnclosing(%d:%d) = %d %v; want %d %v", tc.line, tc.col, got, ok, tc.want, tc.ok)
		}
	}
	if _, ok := idx.lookupEnclosing("missing.go", 1, 1); ok {
		t.Error("a file with no definitions encloses something")
	}
}

func TestAvailableServersFindsAServerOnThePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake server is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "clangd"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil { //nolint:gosec // an executable test fixture
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir()) // no ~/.graphlume/bin
	got := AvailableServers()
	spec, ok := got[indexer.LangCPP]
	if !ok || spec.Name != "clangd" || spec.Binary != filepath.Join(bin, "clangd") {
		t.Errorf("AvailableServers()[cpp] = %+v, %v; want clangd at %s", spec, ok, bin)
	}
	if len(got) != 1 {
		t.Errorf("found %d languages' servers on a PATH holding only clangd: %v", len(got), got)
	}
}

// A definition answer names a line; the target is the definition starting
// there, then (two on that line, or none) the one with the name asked for,
// then a definition whose span covers the line. A wrong pick would upgrade
// an edge to exact pointing at the wrong symbol.
func TestLookupTargetPrefersTheDefinitionOnTheLineThenTheName(t *testing.T) {
	rng := func(sl, el int) model.Range {
		return model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}}
	}
	idx := &symbolIndex{byFile: map[string][]fileSymbol{"a.go": {
		{id: 1, name: "Outer", rng: rng(1, 40)},
		{id: 7, name: "y", rng: rng(8, 12)}, // another y, covering line 10
		{id: 2, name: "x", rng: rng(10, 10)},
		{id: 3, name: "y", rng: rng(10, 10)},
		{id: 4, name: "Solo", rng: rng(50, 60)},
		{id: 5, name: "dup", rng: rng(70, 71)},
		{id: 6, name: "dup", rng: rng(80, 81)},
	}}}
	for _, tc := range []struct {
		line int
		name string
		want int64
		ok   bool
	}{
		{1, "", 1, true},        // the one definition starting on the line
		{10, "y", 3, true},      // two start there: the name decides
		{55, "Solo", 4, true},   // none starts there: the one definition so named
		{20, "", 1, true},       // no name: the definition covering the line
		{80, "dup", 6, true},    // two named dup, one on the line
		{75, "dup", 0, false},   // two named dup, neither covers line 75
		{90, "", 0, false},      // past every definition
		{20, "inner", 0, false}, // covered only by a definition of another name
	} {
		got, ok := idx.lookupTarget("a.go", tc.line, tc.name)
		if got != tc.want || ok != tc.ok {
			t.Errorf("lookupTarget(%d, %q) = %d %v; want %d %v", tc.line, tc.name, got, ok, tc.want, tc.ok)
		}
	}
	if _, ok := idx.lookupTarget("missing.go", 1, "Outer"); ok {
		t.Error("a file with no definitions has a target")
	}
}

func TestLookupTargetSaysHowItMatched(t *testing.T) {
	rng := func(sl, el int) model.Range {
		return model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}}
	}
	idx := &symbolIndex{byFile: map[string][]fileSymbol{"a.go": {
		{id: 1, name: "Outer", rng: rng(1, 40)},
		{id: 2, name: "x", rng: rng(10, 10)},
		{id: 4, name: "Solo", rng: rng(50, 60)},
	}}}
	cases := []struct {
		line int
		name string
		id   int64
		m    attrib.Match
	}{
		{10, "x", 2, attrib.ByLineAndName},
		{10, "", 2, attrib.ByLine},
		{10, "other", 2, attrib.ByLine},
		{99, "Solo", 4, attrib.ByName},
		{20, "", 1, attrib.ByEnclosing},
	}
	for _, c := range cases {
		id, m := idx.lookupTargetMatch("a.go", c.line, c.name)
		if id != c.id || m != c.m {
			t.Errorf("line %d name %q: id %d by %s, want %d by %s", c.line, c.name, id, m, c.id, c.m)
		}
	}
}
