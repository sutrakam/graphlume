package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// callersPage is one page of the callers of Service, with what it says about
// the next one.
type callersPage struct {
	res   *sdk.CallToolResult
	text  string
	wire  Response
	names []string
}

func callersOfService(t *testing.T, sess *sdk.ClientSession, extra map[string]any) callersPage {
	t.Helper()
	args := map[string]any{"name": "Service", "limit": 10}
	for k, v := range extra {
		args[k] = v
	}
	res := callTool(t, sess, "callers", args)
	p := callersPage{res: res, text: resultText(res)}
	if res.IsError {
		return p
	}
	p.wire = wireResponse(t, res)
	for _, it := range p.wire.Items {
		p.names = append(p.names, it.Name)
	}
	return p
}

// refusedAs asserts a call was refused with the given error code.
func refusedAs(t *testing.T, p callersPage, code, why string) {
	t.Helper()
	if !p.res.IsError || !strings.Contains(p.text, "error_code: "+code+"\n") {
		t.Errorf("%s: want a %s refusal, got:\n%s", why, code, p.text)
	}
}

// commitNewRun re-indexes: a new run, seeded the same way, committed over the
// old one.
func commitNewRun(t *testing.T, reg *registry.Registry, seed func(context.Context, *registry.Registry, int64)) {
	t.Helper()
	ctx := context.Background()
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	seed(ctx, reg, run.ID)
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}

// TestCursorInvalidatesOnReindex follows next_cursor through an unchanged
// index, then refuses it after an in-place update (a mutation_seq bump) and
// after a re-index (a new run), instead of reading shifted rows.
func TestCursorInvalidatesOnReindex(t *testing.T) {
	fs := newFullServer(t, seedWideService)
	ctx := context.Background()

	first := callersOfService(t, fs.sess, nil)
	if first.wire.NextCursor == "" || !strings.Contains(first.text, "next_cursor: "+first.wire.NextCursor) {
		t.Fatalf("a page with more rows after it carries no next_cursor:\n%s", first.text)
	}
	second := callersOfService(t, fs.sess, map[string]any{"cursor": first.wire.NextCursor})
	if second.res.IsError {
		t.Fatalf("a cursor from an unchanged index was refused:\n%s", second.text)
	}
	want := make([]string, 0, 10)
	for i := 10; i < 20; i++ {
		want = append(want, fmt.Sprintf("Caller%02d", i))
	}
	if strings.Join(second.names, ",") != strings.Join(want, ",") {
		t.Errorf("the cursor read rows %v, want %v", second.names, want)
	}
	if second.wire.Page == nil || second.wire.Page.Offset != 10 || second.wire.NextCursor == "" {
		t.Fatalf("the second page does not continue at offset 10 with a cursor of its own:\n%s", second.text)
	}

	fs.reg.MarkMutated(ctx, first.wire.IndexRevision)
	stale := callersOfService(t, fs.sess, map[string]any{"cursor": second.wire.NextCursor})
	refusedAs(t, stale, codeStaleCursor, "after an in-place update")
	if !strings.Contains(stale.text, "Call again without cursor") {
		t.Errorf("the refusal does not say what to do:\n%s", stale.text)
	}

	fresh := callersOfService(t, fs.sess, nil)
	if fresh.wire.NextCursor == "" {
		t.Fatalf("an answer read after the update carries no cursor:\n%s", fresh.text)
	}
	commitNewRun(t, fs.reg, seedWideService)
	refusedAs(t, callersOfService(t, fs.sess, map[string]any{"cursor": fresh.wire.NextCursor}),
		codeStaleCursor, "after a re-index")

	// The new run pages as the old one did.
	again := callersOfService(t, fs.sess, nil)
	if next := callersOfService(t, fs.sess, map[string]any{"cursor": again.wire.NextCursor}); next.res.IsError {
		t.Errorf("a cursor issued by the new run was refused:\n%s", next.text)
	}
}

// TestCursorDetectsMutationAndNewRun holds the check itself to each way the
// index can move under a cursor: a new run, a mutation since the cursor, a
// mutation during the call that reads the page, and a call whose run was
// never identified.
func TestCursorDetectsMutationAndNewRun(t *testing.T) {
	fs := newFullServer(t, seedChain)
	s, reg := fs.srv, fs.reg
	ctx := context.Background()
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seq, err := reg.MutationSeq(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{Name: "callers", Arguments: json.RawMessage(`{"name":"leaf"}`)}}
	q := questionHash(req)
	check := func(pos cursorPos, recorded bool) error {
		c := withRunRead(ctx)
		if recorded {
			s.noteRunRead(c, run.ID)
		}
		return s.checkCursor(c, req, &Page{cursor: &pos}, run.ID)
	}
	code := func(err error) string {
		var ce *cursorError
		if errors.As(err, &ce) {
			return ce.code
		}
		return fmt.Sprint(err)
	}

	if err := check(cursorPos{Offset: 5, RunID: run.ID, MutationSeq: seq, Question: q}, true); err != nil {
		t.Errorf("a cursor for the current run and sequence was refused: %v", err)
	}
	for _, c := range []struct {
		why string
		pos cursorPos
	}{
		{"an older run", cursorPos{Offset: 5, RunID: run.ID - 1, MutationSeq: seq, Question: q}},
		{"a newer run", cursorPos{Offset: 5, RunID: run.ID + 1, MutationSeq: seq, Question: q}},
		{"an earlier mutation", cursorPos{Offset: 5, RunID: run.ID, MutationSeq: seq - 1, Question: q}},
	} {
		if err := check(c.pos, true); code(err) != codeStaleCursor {
			t.Errorf("a cursor from %s: got %v, want %s", c.why, err, codeStaleCursor)
		}
	}
	if err := check(cursorPos{Offset: 5, RunID: run.ID, MutationSeq: seq, Question: q}, false); code(err) != codeStaleCursor {
		t.Errorf("a cursor checked against a run never identified: got %v, want %s", err, codeStaleCursor)
	}

	// The index moves after the call identified its run and before the page
	// is checked: the rows may come from either side of the write.
	c := withRunRead(ctx)
	s.noteRunRead(c, run.ID)
	reg.MarkMutated(ctx, run.ID)
	pos := cursorPos{Offset: 5, RunID: run.ID, MutationSeq: seq, Question: q}
	if err := s.checkCursor(c, req, &Page{cursor: &pos}, run.ID); code(err) != codeStaleCursor {
		t.Errorf("a cursor checked across a write during the call: got %v, want %s", err, codeStaleCursor)
	}

	// The cursor minted for a run carries that run and the sequence the call
	// read, never one read later.
	c = withRunRead(ctx)
	s.noteRunRead(c, run.ID)
	mint := s.cursorMinter(c, req, run.ID)
	reg.MarkMutated(ctx, run.ID)
	got, err := s.cursors.open(mint(7))
	if err != nil {
		t.Fatal(err)
	}
	if got != (cursorPos{Offset: 7, RunID: run.ID, MutationSeq: seq + 1, Question: q}) {
		t.Errorf("minted %+v; want offset 7 bound to run %d at sequence %d", got, run.ID, seq+1)
	}
	if s.cursorMinter(withRunRead(ctx), req, run.ID) != nil {
		t.Error("a call that never identified its run minted a cursor")
	}
}

// TestCursorTamperRejected: a cursor is accepted only as this server minted
// it, for the question it was minted for.
func TestCursorTamperRejected(t *testing.T) {
	k, err := newCursorKey()
	if err != nil {
		t.Fatal(err)
	}
	pos := cursorPos{Offset: 50, RunID: 3, MutationSeq: 9, Question: 0xfeedface}
	c := k.mint(pos)
	if len(c) > cursorTextLen {
		t.Errorf("cursor is %d characters, over the %d its line is charged", len(c), cursorTextLen)
	}
	if got, err := k.open(c); err != nil || got != pos {
		t.Fatalf("open(mint(p)) = %+v, %v; want %+v", got, err, pos)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(c)
	for i := range raw {
		for _, bit := range []byte{0x01, 0x80} {
			altered := append([]byte(nil), raw...)
			altered[i] ^= bit
			if _, err := k.open(base64.RawURLEncoding.EncodeToString(altered)); err == nil {
				t.Errorf("a cursor with byte %d flipped (^%#x) was accepted", i, bit)
			}
		}
	}
	other, _ := newCursorKey()
	for _, bad := range []string{other.mint(pos), c[:len(c)-1], c + "A", "", "not a cursor", strings.Repeat("A", cursorTextLen)} {
		if _, err := k.open(bad); err == nil {
			t.Errorf("open(%q) was accepted", bad)
		}
	}

	// Over the wire.
	fs := newFullServer(t, seedWideService)
	first := callersOfService(t, fs.sess, nil)
	cur := first.wire.NextCursor
	if cur == "" {
		t.Fatalf("no cursor to tamper with:\n%s", first.text)
	}
	flip := []byte(cur)
	flip[len(flip)/2] ^= 0x01
	refusedAs(t, callersOfService(t, fs.sess, map[string]any{"cursor": string(flip)}), codeInvalidCursor, "an altered cursor")

	elsewhere := newFullServer(t, seedWideService)
	refusedAs(t, callersOfService(t, elsewhere.sess, map[string]any{"cursor": cur}), codeInvalidCursor,
		"a cursor from another server")

	refusedAs(t, callersOfService(t, fs.sess, map[string]any{"cursor": cur, "within": "pkg/"}), codeInvalidCursor,
		"a cursor passed with other arguments")
	refusedAs(t, callersOfService(t, fs.sess, map[string]any{"cursor": cur, "offset": 3}), codeInvalidCursor,
		"a cursor passed with an offset")
	res := callTool(t, fs.sess, "references", map[string]any{"name": "Service", "limit": 10, "cursor": cur})
	refusedAs(t, callersPage{res: res, text: resultText(res)}, codeInvalidCursor, "a cursor passed to another tool")

	// Untouched, it still reads on.
	if next := callersOfService(t, fs.sess, map[string]any{"cursor": cur}); next.res.IsError {
		t.Errorf("the untouched cursor was refused:\n%s", next.text)
	}
}
