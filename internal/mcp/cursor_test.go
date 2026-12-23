package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"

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

// TestCursorSurvivesUnrelatedEdit follows next_cursor through an unchanged
// index, then again after an in-place update (a mutation_seq bump) and after a
// re-index that left the rows as they were: a cursor is keyed on the row it
// continues after, not on the index's state, so neither refuses it.
func TestCursorSurvivesUnrelatedEdit(t *testing.T) {
	parallelTest(t)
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
	third := callersOfService(t, fs.sess, map[string]any{"cursor": second.wire.NextCursor})
	if third.res.IsError || len(third.names) != 10 || third.names[0] != "Caller20" {
		t.Errorf("a cursor was refused or misplaced after an unrelated update:\n%s", third.text)
	}

	fresh := callersOfService(t, fs.sess, nil)
	commitNewRun(t, fs.reg, seedWideService)
	after := callersOfService(t, fs.sess, map[string]any{"cursor": fresh.wire.NextCursor})
	if after.res.IsError || len(after.names) != 10 || after.names[0] != "Caller10" {
		t.Errorf("a cursor was refused or misplaced after a re-index that kept its rows:\n%s", after.text)
	}
}

// TestCursorAnchorRenamed: the row a cursor continues after is renamed by a
// re-index, so there is nowhere to read on from and the cursor is refused as
// anchor_gone, with the way out. A different row renamed leaves it alone.
func TestCursorAnchorRenamed(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedWideService)
	first := callersOfService(t, fs.sess, nil)
	cursor := first.wire.NextCursor
	if cursor == "" {
		t.Fatalf("no cursor:\n%s", first.text)
	}

	// Caller30 is on a page not yet read: the anchor, Caller09, is untouched.
	commitNewRun(t, fs.reg, func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedWideServiceNamed(ctx, reg, runID, map[string]string{"Caller30": "Caller30Renamed"})
	})
	if next := callersOfService(t, fs.sess, map[string]any{"cursor": cursor}); next.res.IsError || next.names[0] != "Caller10" {
		t.Errorf("renaming a row elsewhere refused the cursor:\n%s", next.text)
	}

	commitNewRun(t, fs.reg, func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedWideServiceNamed(ctx, reg, runID, map[string]string{"Caller09": "Caller09Renamed"})
	})
	gone := callersOfService(t, fs.sess, map[string]any{"cursor": cursor})
	// Recoverable, so guidance rather than isError (TestRecoverableConditionsNotIsError).
	if gone.res.IsError || !strings.Contains(gone.text, codeAnchorGone) || len(gone.wire.Items) != 0 {
		t.Errorf("after the anchor row was renamed: want anchor_gone guidance, got:\n%s", gone.text)
	}
	if !strings.Contains(gone.text, "Call again without cursor") {
		t.Errorf("the refusal does not say what to do:\n%s", gone.text)
	}
}

// TestCursorRelocatesItsAnchor: where the whole answer is held in memory, rows
// added ahead of the anchor move it, and the next page still starts after it.
func TestCursorRelocatesItsAnchor(t *testing.T) {
	parallelTest(t)
	mk := func(names ...string) []Item {
		items := make([]Item, len(names))
		for i, n := range names {
			items[i] = Item{Kind: "reached", Name: n, Path: n + ".go", Line: i}
		}
		return items
	}
	before := mk("a", "b", "c", "d", "e")
	anchor := itemKey(before[1])
	// Two rows now sit ahead of b, which a cursor at offset 2 expected at 1.
	after := []Item{{Kind: "reached", Name: "x", Path: "x.go"}, {Kind: "reached", Name: "y", Path: "y.go"}}
	after = append(after, before...)
	for i := range after {
		if after[i].Name == "b" {
			after[i].Line = 1
		}
	}
	page := &Page{Offset: 2, Limit: 10, cursor: &cursorPos{Offset: 2, Anchor: anchor}}
	resp := &Response{}
	paginate(resp, page, after)
	if !page.anchorOK || page.Offset != 4 || len(resp.Items) != 3 || resp.Items[0].Name != "c" {
		t.Errorf("the page resumed at offset %d with %d row(s) starting %v, want offset 4 and c, d, e", page.Offset, len(resp.Items), resp.Items)
	}

	gone := &Page{Offset: 2, Limit: 10, cursor: &cursorPos{Offset: 2, Anchor: anchor, Question: questionHash(nil)}}
	paginate(&Response{}, gone, mk("a", "c", "d"))
	if gone.anchorOK {
		t.Error("an anchor that is not in the answer was found")
	}
	s := &Server{}
	var ce *cursorError
	if err := s.checkCursor(nil, gone); !errors.As(err, &ce) || ce.code != codeAnchorGone {
		t.Errorf("a cursor whose anchor is gone: got %v, want %s", err, codeAnchorGone)
	}
}

// TestCursorTamperRejected: a cursor is accepted only as this server minted
// it, for the question it was minted for.
func TestCursorTamperRejected(t *testing.T) {
	parallelTest(t)
	k, err := newCursorKey()
	if err != nil {
		t.Fatal(err)
	}
	pos := cursorPos{Offset: 50, Anchor: 0xabcdef, Question: 0xfeedface}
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

// TestCursorAnchorSurvivesLineShift: an edit above the anchor row moves its
// line; the row is still there, so the cursor continues from it.
func TestCursorAnchorSurvivesLineShift(t *testing.T) {
	parallelTest(t)
	items := []Item{
		{Kind: "caller", Name: "a", Path: "svc/a.go", Line: 10},
		{Kind: "caller", Name: "b", Path: "svc/b.go", Line: 20},
		{Kind: "caller", Name: "c", Path: "svc/c.go", Line: 30},
	}
	anchor := itemKey(items[0])
	shifted := append([]Item(nil), items...)
	shifted[0].Line += 3
	page := &Page{Offset: 1, Limit: 10, cursor: &cursorPos{Offset: 1, Anchor: anchor}}
	resp := &Response{}
	paginate(resp, page, shifted)
	if !page.anchorOK || len(resp.Items) != 2 || resp.Items[0].Name != "b" {
		t.Fatalf("a line shift above the anchor broke the cursor: anchorOK=%v items=%v", page.anchorOK, resp.Items)
	}
}
