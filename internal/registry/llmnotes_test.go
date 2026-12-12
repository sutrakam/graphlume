package registry

import (
	"context"
	"testing"
)

func TestAnnotateStoresWithProvenance(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	key := "a.go\x1ffunction:Charge(0)"
	if _, err := r.AddLLMNote(ctx, LLMNote{SymbolKey: key, Text: "old", Model: "m1"}); err != nil {
		t.Fatal(err)
	}
	r.now = func() int64 { return 1_700_000_100 }
	if _, err := r.AddLLMNote(ctx, LLMNote{SymbolKey: key, Text: "charges a card", Model: "m2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddLLMNote(ctx, LLMNote{SymbolKey: key, Kind: LLMNoteRemark, Text: "retries once"}); err != nil {
		t.Fatal(err)
	}
	got, err := r.LLMNotesFor(ctx, 0, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Kind != LLMNoteSummary || got[0].Text != "charges a card" || got[0].Model != "m2" || got[1].Kind != LLMNoteRemark {
		t.Fatalf("notes = %+v, want newest summary then the remark", got)
	}
	if LLMProvenance != "llm" {
		t.Fatalf("provenance = %q", LLMProvenance)
	}
	for _, bad := range []LLMNote{{Text: "x"}, {SymbolKey: key}, {SymbolKey: key, Text: "x", Kind: "edge"}} {
		if _, err := r.AddLLMNote(ctx, bad); err == nil {
			t.Errorf("AddLLMNote(%+v) accepted", bad)
		}
	}
}

func TestLLMNotesNeverInEdges(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	count := func(table string) int {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := map[string]int{}
	tables := []string{"edges", "symbols", "symbol_references", "files"}
	for _, tb := range tables {
		before[tb] = count(tb)
	}
	if _, err := r.AddLLMNote(ctx, LLMNote{SymbolKey: "a.go#f", Text: "calls g and h", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	for _, tb := range tables {
		if n := count(tb); n != before[tb] {
			t.Errorf("%s rows %d -> %d: a note must not touch the graph", tb, before[tb], n)
		}
	}
	if n := count("llm_notes"); n != 1 {
		t.Errorf("llm_notes rows = %d, want 1", n)
	}
}
