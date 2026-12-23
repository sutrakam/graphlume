package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

func TestAnnotateActionStoresLabelledNote(t *testing.T) {
	parallelTest(t)
	_, fs := listedToolNames(t, withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true })
	text := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "annotate", "name": "entry", "content": "adds two numbers", "model": "test-model",
	}))
	if !strings.Contains(text, "llm") || strings.Contains(strings.ToLower(text), "error") {
		t.Fatalf("answer does not label the note llm: %s", text)
	}
	ctx := context.Background()
	run, err := fs.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := fs.reg.FindSymbolsByName(ctx, run.ID, "entry", "", 1)
	if err != nil || len(hits) == 0 {
		t.Fatalf("find Add: %v %v", hits, err)
	}
	key, err := fs.reg.SymbolStableKey(ctx, run.ID, hits[0].ID)
	if err != nil || key == "" {
		t.Fatalf("key: %q %v", key, err)
	}
	notes, err := fs.reg.LLMNotesFor(ctx, run.ID, key)
	if err != nil || len(notes) != 1 || notes[0].Text != "adds two numbers" || notes[0].Model != "test-model" {
		t.Fatalf("stored notes = %+v, err %v", notes, err)
	}
	empty := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{"action": "annotate", "name": "entry"}))
	if !strings.Contains(empty, "content") {
		t.Errorf("empty note not refused: %s", empty)
	}
}

// TestSymbolAnswerShowsTheNoteLabelledLLM pins the promise annotate makes:
// the note is read back in the symbol answer, labelled llm.
func TestSymbolAnswerShowsTheNoteLabelledLLM(t *testing.T) {
	parallelTest(t)
	_, fs := listedToolNames(t, withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true })
	callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "annotate", "name": "entry", "content": "adds two numbers", "model": "test-model",
	})
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "symbol", "name": "entry"}))
	if !strings.Contains(text, "adds two numbers") || !strings.Contains(text, "llm") {
		t.Fatalf("symbol answer does not show the llm note:\n%s", text)
	}
}
