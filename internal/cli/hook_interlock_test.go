package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

// interlockRepo is an indexed project with one long file, and the functions
// that play one session against the real hook, ledger and recorder.
type interlockRepo struct {
	t    *testing.T
	g    *Global
	root string
	sess string
}

func newInterlockRepo(t *testing.T) *interlockRepo {
	t.Helper()
	root := isolate(t)
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range 120 {
		fmt.Fprintf(&b, "// F%d does one thing.\nfunc F%d() int {\n\treturn %d\n}\n\n", i, i, i)
	}
	writeFiles(t, root, map[string]string{"big.go": b.String()})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	return &interlockRepo{t: t, g: &Global{Project: root, Quiet: true}, root: root, sess: "s1"}
}

// pre is one PreToolUse call, recorded as the command hook records it.
func (r *interlockRepo) pre(tool string, input map[string]any) *hookrouter.Output {
	r.t.Helper()
	ctx := context.Background()
	in := hookrouter.Input{SessionID: r.sess, CWD: r.root, ToolName: tool, ToolInput: input}
	answer, root, row, record := decidePreToolRecord(ctx, r.g, in, nil, "")
	if record {
		hookledger.Record(ctx, root, row)
	}
	if answer == nil {
		return nil
	}
	var out hookrouter.Output
	if err := json.Unmarshal(answer, &out); err != nil {
		r.t.Fatalf("answer %s: %v", answer, err)
	}
	return &out
}

// post is the PostToolUse event of a Read that ran with this input.
func (r *interlockRepo) post(input map[string]any) {
	r.t.Helper()
	ev, err := json.Marshal(map[string]any{"session_id": r.sess, "cwd": r.root, "hook_event_name": "PostToolUse",
		"tool_name": "Read", "tool_input": input, "tool_response": "some lines"})
	if err != nil {
		r.t.Fatal(err)
	}
	postTool(context.Background(), r.g, strings.NewReader(string(ev)), time.Now())
}

// narrowedRead is a whole-file Read of path that the hook narrows, as Claude
// Code then runs and reports it.
func (r *interlockRepo) narrowedRead(path string) {
	r.t.Helper()
	out := r.pre("Read", map[string]any{"file_path": path})
	if out == nil || out.Hook.Input == nil || out.Hook.Decision != "" {
		r.t.Fatalf("the Read of %s was not narrowed: %+v", path, out)
	}
	r.post(out.Hook.Input)
}

func denied(out *hookrouter.Output) bool { return out != nil && out.Hook.Decision == "deny" }

// TOK F1: the file is one file however the call spells its path. A Read of
// the absolute path that the hook narrowed arms the interlock for a Write of
// the same file by a relative path, a path with a dot in it, and a path
// through a link.
func TestWriteInterlockKnowsAFileByAnyPath(t *testing.T) {
	parallelTest(t)
	r := newInterlockRepo(t)
	abs := filepath.Join(r.root, "big.go")
	link := filepath.Join(t.TempDir(), "link")
	linked := os.Symlink(r.root, link) == nil // not on a Windows machine without the right
	for name, p := range map[string]string{
		"absolute": abs,
		"relative": "big.go",
		"dotted":   "./big.go",
		"unclean":  filepath.Join(r.root, "sub", "..", "big.go"),
		"linked":   filepath.Join(link, "big.go"),
	} {
		if name == "linked" && !linked {
			continue
		}
		// A session per spelling: the interlock denies a file's Write once.
		r.sess = "s-" + name
		r.narrowedRead(abs)
		if out := r.pre("Write", map[string]any{"file_path": p, "content": "x"}); !denied(out) {
			t.Errorf("%s: a whole-file Write of %s after a narrowed Read of %s was let through: %+v", name, p, abs, out)
		}
	}
}

// The other way round: the narrowed Read named the file by a relative path.
func TestWriteInterlockAfterARelativeRead(t *testing.T) {
	parallelTest(t)
	r := newInterlockRepo(t)
	r.narrowedRead("big.go")
	if out := r.pre("Write", map[string]any{"file_path": filepath.Join(r.root, "big.go"), "content": "x"}); !denied(out) {
		t.Fatalf("the Write by absolute path was let through: %+v", out)
	}
}

// TOK F1: the deny tells the agent to read the file with offset=1 and a
// limit, which is a ranged Read and does not disarm the interlock. So the
// second Write of the same file is let through, with a note, rather than
// denied for ever.
func TestWriteInterlockDeniesOnce(t *testing.T) {
	parallelTest(t)
	r := newInterlockRepo(t)
	abs := filepath.Join(r.root, "big.go")
	write := map[string]any{"file_path": abs, "content": "x"}
	r.narrowedRead(abs)
	if out := r.pre("Write", write); !denied(out) {
		t.Fatalf("first Write: %+v", out)
	}
	// What the deny asked for.
	r.post(map[string]any{"file_path": abs, "offset": 1, "limit": 602})
	for i, p := range []string{abs, "big.go", abs} {
		out := r.pre("Write", map[string]any{"file_path": p, "content": "x"})
		if out == nil || out.Hook.Decision != "" || out.Hook.Input != nil {
			t.Fatalf("Write %d after the deny: want it let through with a note, got %+v", i+2, out)
		}
		for _, want := range []string{"big.go", "narrowed", "whole file"} {
			if !strings.Contains(out.Hook.Context, want) {
				t.Errorf("Write %d: the note lacks %q: %s", i+2, want, out.Hook.Context)
			}
		}
	}
	// A file narrowed again is guarded again: once.
	if out := r.pre("Read", map[string]any{"file_path": abs}); out != nil {
		t.Fatalf("the second whole-file Read was answered: %+v", out)
	}
	r.post(map[string]any{"file_path": abs})
	if out := r.pre("Write", write); out != nil {
		t.Fatalf("a Write after a whole-file Read was answered: %+v", out)
	}
}
