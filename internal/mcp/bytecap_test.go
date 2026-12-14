package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// seedWideService is one type called by sixty functions, each in a file of its
// own whose text is long enough that a context pack about the type fills any
// budget it is given.
func seedWideService(ctx context.Context, reg *registry.Registry, runID int64) {
	seedWideServiceNamed(ctx, reg, runID, nil)
}

// seedWideServiceNamed is seedWideService with some callers under another name:
// rename maps a caller's name to the one the index holds, nil for none.
func seedWideServiceNamed(ctx context.Context, reg *registry.Registry, runID int64, rename map[string]string) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	svcFile := model.File{Path: "pkg/service.go", Language: "go", ContentHash: "hsvc", ParseStatus: "ok"}
	svcFileID, _ := w.AddFile(ctx, &svcFile)
	svc := model.Symbol{
		FileID: svcFileID, Kind: model.KindClass, Name: "Service", FQN: "pkg.Service", Exported: true,
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 2}},
		Confidence: model.ConfidenceExact, Source: model.SourceCompiler,
	}
	svcID, _ := w.AddSymbol(ctx, &svc)
	_ = w.IndexFileText(ctx, svcFileID, svcFile.Path, "package pkg\ntype Service struct{}")

	var edges []model.Edge
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("Caller%02d", i)
		if to, ok := rename[name]; ok {
			name = to
		}
		f := model.File{Path: fmt.Sprintf("pkg/caller%02d.go", i), Language: "go", ContentHash: "h" + name, ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		var body strings.Builder
		body.WriteString("package pkg\nfunc " + name + "() {\n")
		for l := 0; l < 30; l++ {
			fmt.Fprintf(&body, "\tif Service{}.handle(%q, %d) {} // step %02d of %s\n", name, l, l, name)
		}
		body.WriteString("}\n")
		sym := model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: name, FQN: "pkg." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 33}},
			Confidence: model.ConfidenceExact, Source: model.SourceCompiler,
		}
		id, _ := w.AddSymbol(ctx, &sym)
		_ = w.IndexFileText(ctx, fid, f.Path, body.String())
		edges = append(edges, model.Edge{
			SrcID: id, DstID: svcID, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: 3}}, Source: model.SourceCompiler},
		})
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	if _, err := reg.AddResolvedEdges(ctx, runID, edges); err != nil {
		panic(err)
	}
}

// wireResponse decodes the structured half of a tool result.
func wireResponse(t *testing.T, res *sdk.CallToolResult) Response {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("decode structured content: %v\n%s", err, raw)
	}
	return r
}

// excerptItems is n items, each with an excerpt under the per-excerpt limits,
// so Bound leaves every excerpt it keeps exactly as it was.
func excerptItems(n int) []Item {
	items := make([]Item, n)
	for i := range items {
		items[i] = Item{
			Kind: "function", Name: fmt.Sprintf("f%02d", i), Path: fmt.Sprintf("pkg/f%02d.go", i), Line: 1,
			Confidence: "exact", Excerpt: strings.Repeat(fmt.Sprintf("line of f%02d\n", i), 15),
		}
	}
	return items
}

// rowsLen is what an answer's rows cost in its rendered text: the budget a
// caller states with max_tokens is a budget for these.
func rowsLen(items []Item) int {
	n := 0
	for _, it := range items {
		n += inferredLineLen(it) + evidenceBlockLen(it)
	}
	return n
}

// TestByteCapDerivesFromMaxTokens pins the derivation: the rows of an answer
// whose caller stated a budget are held to max_tokens × 4, in both
// directions, and an answer without one keeps the default limit on its whole
// rendered text.
func TestByteCapDerivesFromMaxTokens(t *testing.T) {
	parallelTest(t)
	for _, c := range []struct{ tokens, want int }{
		{1000, 4000},
		{8000, 32000},
		{64000, 256000},
		{100000, 256000},
		{0, 4},
	} {
		if got := MaxBytesForTokens(c.tokens); got != c.want {
			t.Errorf("MaxBytesForTokens(%d) = %d, want %d", c.tokens, got, c.want)
		}
	}

	def := DefaultLimits().MaxTotalBytes
	bound := func(maxBytes int) *Response {
		r := &Response{Summary: "s", IndexRevision: 1, IndexStatus: "ready", Items: excerptItems(400), maxBytes: maxBytes}
		l := DefaultLimits()
		l.MaxItems = 400
		r.Bound(l)
		return r
	}
	one := rowsLen(excerptItems(1))

	small := bound(MaxBytesForTokens(1000))
	if got := rowsLen(small.Items); got > 4000 || got <= 4000-one {
		t.Errorf("a 1,000-token answer carries %d bytes of rows; want the most that fit in 4,000", got)
	}
	if got, want := len(small.RenderText()), small.frameLen()+4000; got > want {
		t.Errorf("a 1,000-token answer rendered %d bytes, over its rows' 4,000 plus its own reporting (%d)", got, want)
	}
	if got := len(bound(0).RenderText()); got > def || got <= 4000 {
		t.Errorf("an answer with no budget rendered %d bytes; want it held to the default %d, not to a budget", got, def)
	}
	big := bound(MaxBytesForTokens(16000))
	if got := rowsLen(big.Items); got > 64000 || got <= 64000-one {
		t.Errorf("a 16,000-token answer carries %d bytes of rows; want the most that fit in 64,000", got)
	}
	if got := len(big.RenderText()); got <= def {
		t.Errorf("a 16,000-token answer rendered %d bytes, held to the default %d", got, def)
	}
}

// TestResponseCapDerivedFromMaxTokens holds context, the tool that takes
// max_tokens, to the budget the caller gave it over the wire, and never lets
// GraphLume's own notes take the rows' share of a tight budget.
func TestResponseCapDerivedFromMaxTokens(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedWideService)
	ask := func(args map[string]any) (int, Response) {
		res := callTool(t, sess, "context", args)
		if res.IsError {
			t.Fatalf("context failed:\n%s", resultText(res))
		}
		return len(resultText(res)), wireResponse(t, res)
	}
	task := "change what the Service handles"

	_, small := ask(map[string]any{"task": task, "max_tokens": 1000})
	if got := rowsLen(small.Items); got > MaxBytesForTokens(1000) {
		t.Errorf("max_tokens 1000 answered with %d bytes of rows, over %d", got, MaxBytesForTokens(1000))
	}
	if len(small.Items) == 0 {
		t.Error("max_tokens 1000 answered with no rows: the pack's notes took the rows' budget")
	}
	// With source: line ranges alone never come near a 64,000-token cap.
	size, big := ask(map[string]any{"task": task, "max_tokens": 64000, "view": "bodies"})
	if got := rowsLen(big.Items); got > MaxBytesForTokens(64000) {
		t.Errorf("max_tokens 64000 answered with %d bytes of rows, over %d", got, MaxBytesForTokens(64000))
	}
	if size <= DefaultLimits().MaxTotalBytes {
		t.Errorf("max_tokens 64000 answered with %d bytes, held to the %d of tools that take no budget",
			size, DefaultLimits().MaxTotalBytes)
	}
	if _, def := ask(map[string]any{"task": task, "view": "bodies"}); rowsLen(def.Items) > MaxBytesForTokens(contextDefaultTokens) {
		t.Errorf("the default budget answered with %d bytes of rows, over the %d its %d tokens allow",
			rowsLen(def.Items), MaxBytesForTokens(contextDefaultTokens), contextDefaultTokens)
	}
}

// TestTruncationAtItemBoundary: the size limit drops whole items from the
// tail and never cuts into one, and the answer says it is short, where the
// next page starts, and carries the cursor that reads it.
func TestTruncationAtItemBoundary(t *testing.T) {
	parallelTest(t)
	items := excerptItems(30)
	r := &Response{
		Summary: "s", IndexRevision: 1, IndexStatus: "ready",
		Items: append([]Item(nil), items...), maxBytes: 3000,
		Page: &Page{Offset: 0, Limit: 50, Total: len(items)},
	}
	r.Bound(DefaultLimits())

	kept := len(r.Items)
	if kept == 0 || kept == len(items) {
		t.Fatalf("kept %d of %d items; the limit should cut some and keep some", kept, len(items))
	}
	for i, it := range r.Items {
		if it != items[i] {
			t.Errorf("item %d was altered by the size limit:\n got %+v\nwant %+v", i, it, items[i])
		}
	}
	if !r.Truncated {
		t.Error("an answer cut by its size limit is not marked truncated")
	}
	if r.Page.Returned != kept || r.Page.NextOffset != kept {
		t.Errorf("page says returned=%d next_offset=%d; want both %d", r.Page.Returned, r.Page.NextOffset, kept)
	}

	// Over the wire: the rows that arrive are whole, and the page reads on
	// from the first row left out.
	l := DefaultLimits()
	l.MaxTotalBytes = 3000
	fs := newFullServer(t, seedWideService, withLimits(l))
	res := callTool(t, fs.sess, "callers", map[string]any{"name": "Service", "limit": 200})
	wire := wireResponse(t, res)
	if !wire.Truncated || wire.Page == nil || wire.Page.NextOffset == 0 || wire.Page.Total != 60 {
		t.Fatalf("an answer cut by its size limit does not say where to read on:\n%s", resultText(res))
	}
	if got := len(resultText(res)); got > l.MaxTotalBytes {
		t.Errorf("rendered %d bytes, over the %d limit", got, l.MaxTotalBytes)
	}
	if wire.Page.NextOffset != len(wire.Items) {
		t.Errorf("next_offset %d does not follow the %d rows returned", wire.Page.NextOffset, len(wire.Items))
	}
	for i, it := range wire.Items {
		if want := fmt.Sprintf("Caller%02d", i); it.Name != want {
			t.Errorf("row %d is %q, want %q: the rows are not a prefix of the result", i, it.Name, want)
		}
	}

	// The cursor the cut answer carries reads on from the first row it left
	// out.
	if wire.NextCursor == "" || !strings.Contains(resultText(res), "next_cursor: "+wire.NextCursor) {
		t.Fatalf("an answer cut by its size limit carries no next_cursor:\n%s", resultText(res))
	}
	next := wireResponse(t, callTool(t, fs.sess, "callers", map[string]any{"name": "Service", "limit": 200, "cursor": wire.NextCursor}))
	if len(next.Items) == 0 || next.Items[0].Name != fmt.Sprintf("Caller%02d", wire.Page.NextOffset) {
		t.Errorf("the cursor did not read on from row %d: %+v", wire.Page.NextOffset, next.Page)
	}
}
