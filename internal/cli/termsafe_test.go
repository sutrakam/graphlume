package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// evilPath is a file name that, printed raw, sets the terminal's title and
// turns its text red.
const evilPath = "esc\x1b]0;PWNED-TITLE\x07\x1b[31mred.go"

// terminalControl reports the first control byte in s that a terminal would
// act on: anything below a space but a newline or tab, DEL, or a C1 control.
func terminalControl(s string) (rune, bool) {
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\t') || (r >= 0x7f && r <= 0x9f) {
			return r, true
		}
	}
	return 0, false
}

// An indexed path or name reaches the terminal without its control bytes:
// an index written before the walk refused such names, or a name a parser
// took from a string, still holds them.
func TestHumanOutputDropsControlCharactersFromIndexedText(t *testing.T) {
	root := isolate(t)
	if err := os.MkdirAll(filepath.Join(root, "pay"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package pay\n\nfunc Charge() int { return 1 }\n\nfunc Checkout() int { return Charge() }\n"
	if err := os.WriteFile(filepath.Join(root, "pay", "charge.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"init", "index"} {
		if out, err := run(t, root, cmd); err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE files SET path = ? WHERE path = 'pay/charge.go'`, evilPath); err != nil {
		t.Fatalf("rename the indexed file: %v", err)
	}
	db.Close()

	for _, args := range [][]string{{"symbol", "Charge"}, {"callers", "Charge"}, {"search", "Charge"}, {"context", "change Charge"}} {
		out, err := run(t, root, args...)
		if err != nil || !strings.Contains(out, "red.go") {
			t.Errorf("%s: the answer does not name the file (%v):\n%s", strings.Join(args, " "), err, out)
		}
		if r, bad := terminalControl(out); bad {
			t.Errorf("%s: control character %U reached the terminal:\n%q", strings.Join(args, " "), r, out)
		}
	}
}

func TestTermSafe(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.go":        "a/b.go",
		"tab\there":     "tab�here",
		"x\ny":          "x�y",
		evilPath:        "esc�]0;PWNED-TITLE��[31mred.go",
		"c1\u009bz":     "c1�z",
		"del\x7f":       "del�",
		"ünïcode/日本.go": "ünïcode/日本.go",
	} {
		if got := termSafe(in); got != want {
			t.Errorf("termSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTermSafeWriterKeepsLinesAndTabs(t *testing.T) {
	var b bytes.Buffer
	w := termSafeWriter(&b)
	in := "KIND\tNAME\r\nfunc\t" + evilPath + "\n\u009b2J\rover\n"
	n, err := w.Write([]byte(in))
	if err != nil || n != len(in) {
		t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	want := "KIND\tNAME\nfunc\tesc�]0;PWNED-TITLE��[31mred.go\n�2J�over\n"
	if b.String() != want {
		t.Errorf("wrote %q, want %q", b.String(), want)
	}
}

func TestNoteLinesNameFilesWithoutControlCharacters(t *testing.T) {
	lines := noteLines([]registry.FileNote{{Path: evilPath, SizeBytes: 10, Detail: "x\x1b[2Jy"}}, 1, true)
	for _, l := range lines {
		if r, bad := terminalControl(l); bad {
			t.Errorf("control character %U in %q", r, l)
		}
	}
}
