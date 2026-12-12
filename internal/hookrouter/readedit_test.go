package hookrouter

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

// toolRuns reports whether Claude Code runs a call after this PreToolUse
// answer. Only a call that runs records its file as read, and Claude Code's
// Edit and Write refuse a file the session has not read: an outline given as
// a deny would leave the file unread, and the next Edit refused.
func toolRuns(out *Output) bool {
	return out == nil || out.Hook.Decision == "" || out.Hook.Decision == "allow"
}

// Audit 11: a whole-file Read of a long indexed file, answered with the
// outline, must still let a later Edit of that file through.
func TestReadOfALongFileThenEditSucceeds(t *testing.T) {
	l := &fakeLedger{}
	r := sessionRouter(t, l)
	out, row, record := r.Dispatch(context.Background(), sessionRead())
	if out == nil {
		t.Fatal("the Read was not answered with the outline")
	}
	if !toolRuns(out) {
		t.Fatalf("the Read was denied, so Claude Code records big.go as not read and refuses the Edit: %+v", out.Hook)
	}
	if out.Hook.Input == nil || out.Hook.Input["offset"] != 1 || out.Hook.Input["file_path"] != "big.go" {
		t.Fatalf("not a Read of the file's first lines: %+v", out.Hook.Input)
	}
	limit, _ := out.Hook.Input["limit"].(int)
	if limit < 1 || limit > 11 { // Charge, the first definition, starts at line 12
		t.Errorf("limit %d: the Read should stop before the first definition", limit)
	}
	for _, want := range []string{"12-80  function  func Charge(amount int) error", "82-90  method  Refund", "offset=1 limit=900"} {
		if !strings.Contains(out.Hook.Context, want) {
			t.Errorf("the added context lacks %q:\n%s", want, out.Hook.Context)
		}
	}
	if !record || row.Route != hookledger.RouteRead || !row.Rewritten || row.Raw <= 0 || row.Compressed != int64(len(out.Hook.Context)) {
		t.Errorf("row %+v record %v", row, record)
	}
	// The Edit that follows is not the hook's to decide.
	edit := Input{SessionID: "s1", ToolName: "Edit", ToolInput: map[string]any{"file_path": "big.go", "old_string": "a", "new_string": "b"}}
	if out, _, _ := r.Dispatch(context.Background(), edit); !toolRuns(out) || out != nil {
		t.Fatalf("the Edit was answered: %+v", out)
	}
	// A whole-file Write after a Read of the first lines would drop the rest.
	l.narrowed = map[string]bool{hookledger.Hash("big.go"): true}
	write := Input{SessionID: "s1", ToolName: "Write", ToolInput: map[string]any{"file_path": "big.go", "content": "x"}}
	if out, _, _ := r.Dispatch(context.Background(), write); out == nil || out.Hook.Decision != "deny" {
		t.Fatalf("a whole-file Write after the outline was let through: %+v", out)
	}
	// Asked again for the whole file, it gets it.
	l.denied = map[string]bool{hookledger.Hash("big.go"): true}
	if out, _, _ := r.Dispatch(context.Background(), sessionRead()); out != nil {
		t.Fatalf("the second whole-file Read was answered: %+v", out)
	}
}

// Audit 11 and 14b: instruction files, notes, data, pictures and notebooks
// are read whole, whatever the index holds for them.
func TestReadsThatAlwaysPassThrough(t *testing.T) {
	for _, p := range []string{"AGENTS.md", "CLAUDE.md", ".claude/skills/release/SKILL.md", "docs/guide.md", "docs/page.mdx",
		"config/app.json", "config/app.yaml", "config/app.yml", "tsconfig.jsonc", "img/logo.png", "img/photo.JPG",
		"docs/spec.pdf", "notebooks/analysis.ipynb"} {
		base := p[strings.LastIndexByte(p, '/')+1:]
		f := longFile(900)
		f.Path = p
		r := router(t, &fakeIndex{files: map[string]*hookindex.File{base: f}}, Rules{})
		for _, mode := range []string{ModeDeny, ModeEnrich} {
			r.Config.HookMode = mode
			if out, row, _ := r.Dispatch(context.Background(), read("file_path", p)); out != nil || row.Route != hookledger.RoutePassthrough {
				t.Errorf("%s (%s): %+v", p, mode, out)
			}
		}
	}
}

// Audit 14b: an outline says once, on one line, that it stands for the file
// and how to read the rest, even when its own list is cut.
func TestAnOutlineSaysOnceThatItIsShortened(t *testing.T) {
	many := &hookindex.File{Path: "big.go", Bytes: 900000, Lines: 9000}
	for i := range 400 {
		many.Symbols = append(many.Symbols, hookindex.Symbol{Name: fmt.Sprintf("Function%03d", i), Kind: "function", Start: 20 + i*20, End: 30 + i*20})
	}
	for name, f := range map[string]*hookindex.File{"short list": longFile(900), "cut list": many} {
		r := router(t, &fakeIndex{files: map[string]*hookindex.File{"big.go": f}}, Rules{})
		out, _, _ := r.Dispatch(context.Background(), read())
		if out == nil {
			t.Fatalf("%s: not answered", name)
		}
		text := out.Hook.Context + out.Hook.Reason
		notices := 0
		for _, line := range strings.Split(text, "\n") {
			if shortenedNotice(line) {
				notices++
				if !strings.Contains(line, fmt.Sprintf("offset=1 limit=%d", f.Lines)) {
					t.Errorf("%s: the notice does not say how to read the rest: %s", name, line)
				}
			}
		}
		if notices != 1 {
			t.Errorf("%s: %d lines say the answer was shortened, want 1:\n%s", name, notices, text)
		}
		if name == "cut list" && !strings.Contains(text, "first ") {
			t.Errorf("%s: the notice does not say the list was cut:\n%s", name, text)
		}
	}
}

// shortenedNotice reports a line saying an answer stands for more than it
// shows.
func shortenedNotice(line string) bool {
	l := strings.ToLower(line)
	for _, s := range []string{"instead of the whole file", "more definitions", "shortened", "omitted", "not read in full", "read on with offset"} {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}
