package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TOK F3: an in-process session opened for a conversation is one. What it was
// sent is not sent again, where a front end's session, a series of unrelated
// questions, is sent everything every time.
func TestConversationInvokerDedupsAndAFrontEndDoesNot(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	args := json.RawMessage(`{"name":"` + dedupSymbol + `"}`)
	ask := func(inv *Invoker) string {
		t.Helper()
		res, err := inv.Call(ctx, "definition", args)
		if err != nil {
			t.Fatal(err)
		}
		return res.Text
	}
	f := newDedupFixture(t, SessionModeStdio)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)

	conv, err := f.srv.NewConversationInvoker(ctx, &sdk.Implementation{Name: "agent", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conv.Close() }()
	if first := ask(conv); !strings.Contains(first, "body padding") || strings.Contains(first, pointerMark) {
		t.Fatalf("the first answer does not carry the source:\n%s", first)
	}
	if second := ask(conv); strings.Contains(second, "body padding") || !strings.Contains(second, pointerMark) {
		t.Errorf("a conversation was sent the same source twice:\n%s", second)
	}

	// Another conversation was sent nothing yet, and neither was a front end.
	other, err := f.srv.NewConversationInvoker(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if got := ask(other); !strings.Contains(got, "body padding") {
		t.Errorf("a second conversation was pointed at source only the first was sent:\n%s", got)
	}
	front, err := f.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = front.Close() }()
	for i := range 2 {
		if got := ask(front); !strings.Contains(got, "body padding") {
			t.Errorf("front-end call %d was not sent the source:\n%s", i+1, got)
		}
	}
}

// A server told which stdio session it continues keeps that id; one that is
// not on stdio has none.
func TestStdioSessionIsCarriedIntoANewServer(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t, SessionModeStdio)
	id := f.srv.StdioSession()
	if !strings.HasPrefix(id, "stdio-") {
		t.Fatalf("session %q", id)
	}
	deps := f.srv.deps
	deps.StdioSession = "stdio-1-2"
	next, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	if got := next.StdioSession(); got != "stdio-1-2" {
		t.Errorf("session %q, want the one handed over", got)
	}
	if got := next.callIdentity(&sdk.CallToolRequest{}).session; got != "stdio-1-2" {
		t.Errorf("a call is recorded under %q", got)
	}
	if got := newDedupFixture(t).srv.StdioSession(); got != "" {
		t.Errorf("a server not on stdio has session %q", got)
	}
}
