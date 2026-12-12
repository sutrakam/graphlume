package mcp

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// TestNoteFramedAsUnverified: a note an agent stored comes back in pack and
// context framed as an unverified agent note, after the code it describes,
// never as an instruction or a fact the index proved.
func TestNoteFramedAsUnverified(t *testing.T) {
	_, fs := listedToolNames(t, withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true })
	stored := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "note", "name": "entry", "content": "entry retries the call once on timeout",
	}))
	if !strings.Contains(stored, "agent note, unverified") {
		t.Fatalf("note answer does not frame the note: %s", stored)
	}
	for _, args := range []map[string]any{
		{"action": "pack", "symbols": []string{"entry"}},
		{"action": "context", "query": "entry"},
	} {
		text := resultText(callTool(t, fs.sess, "graphlume", args))
		at := strings.Index(text, "entry retries the call once on timeout")
		if at < 0 {
			t.Fatalf("%s answer does not show the note:\n%s", args["action"], text)
		}
		frame := strings.LastIndex(text[:at], "agent note, unverified")
		if frame < 0 {
			t.Errorf("%s answer shows the note without the unverified frame:\n%s", args["action"], text)
		}
		if ev := strings.Index(text, "SOURCE EVIDENCE"); ev < 0 || ev > at {
			t.Errorf("%s answer does not carry the note under SOURCE EVIDENCE:\n%s", args["action"], text)
		}
	}
	long := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "note", "name": "entry", "content": strings.Repeat("x", 501),
	}))
	if !strings.Contains(long, "500") {
		t.Errorf("an oversized note was not refused with its limit: %s", long)
	}
}

// TestNoteWriteFailureShowsCause: a note refused for a reason other than a
// missing stable identity says that reason, not "re-index".
func TestNoteWriteFailureShowsCause(t *testing.T) {
	_, fs := listedToolNames(t, withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true })
	registry.SetSymbolTextRedactor(nil)
	t.Cleanup(func() { registry.SetSymbolTextRedactor(security.RedactSymbolText) })
	text := resultText(callTool(t, fs.sess, "graphlume_edit", map[string]any{
		"action": "note", "name": "entry", "content": "entry retries the call once on timeout",
	}))
	if strings.Contains(text, "Re-index") {
		t.Errorf("a write failure is reported as a missing identity: %s", text)
	}
	if !strings.Contains(text, "redactor") {
		t.Errorf("a write failure does not show its cause: %s", text)
	}
}
