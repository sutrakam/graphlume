package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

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
	parallelTest(t)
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
	parallelTest(t)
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
	parallelTest(t)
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
	parallelTest(t)
	lines := noteLines([]registry.FileNote{{Path: evilPath, SizeBytes: 10, Detail: "x\x1b[2Jy"}}, 1, true)
	for _, l := range lines {
		if r, bad := terminalControl(l); bad {
			t.Errorf("control character %U in %q", r, l)
		}
	}
}

// controlPayload is what a hostile index holds in names, paths and doc
// comments: a window title (OSC ... BEL), a colour, a screen clear, a
// carriage return, a C1 CSI and a lone 0x9b byte.
const controlPayload = "\x1b]0;PWNED-TITLE\x07\x1b[31mRED\x1b[2J\rCR\u009b2JC1\x9bRAW"

// graphLumeSequences are the control sequences GraphLume's own output may
// carry: its colour codes, and the return-and-erase of a redrawn line.
func graphLumeSequences() []string {
	var out []string
	for _, s := range []string{ansiReset, ansiBold, ansiDim, ansiCyan, ansiBrightCyan, ansiGreen,
		ansiBrightGreen, ansiYellow, ansiRed, ansiGray, ansiWhite, brandTeal, ansiClear,
		escMark + "[39m", crMark + escMark + "[K"} {
		out = append(out, guardText([]byte(s)))
	}
	return out
}

// foreignControl reports the first control byte in s that does not start
// one of GraphLume's own sequences.
func foreignControl(s string, own []string) (int, bool) {
next:
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			return i, true
		case r == '\n' || r == '\t' || !isTermControl(r):
			i += size
			continue
		}
		for _, seq := range own {
			if strings.HasPrefix(s[i:], seq) {
				i += len(seq)
				continue next
			}
		}
		return i, true
	}
	return 0, false
}

// TestNoIndexedTextReachesTheTerminalAsControl writes control sequences into
// the index directly (a file path, and the names, qualified names and doc
// comments of the symbols the queries do not look up by name), then runs
// every command that answers from the index, in text, with colour off and
// on. Neither stdout nor stderr may carry a control character other than
// GraphLume's own colour codes and line redraws, and the payload's own
// sequences must not appear.
func TestNoIndexedTextReachesTheTerminalAsControl(t *testing.T) {
	root := fixtureCopyHeuristic(t, "payment-platform")
	gitRepo(t, root, nil)
	in := jsonKeyFixture(t, root)

	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE files SET path = ? WHERE path = ?`, []any{"src/main/java/com/pay/service/" + controlPayload + "Notify.java", "src/main/java/com/pay/service/NotificationService.java"}},
		{`UPDATE symbols SET name = name || ?, fqn = fqn || ?, doc = COALESCE(doc, '') || ?
		  WHERE name NOT IN ('updateStatus', 'TransactionService', 'save', 'transactions', 'status')`,
			[]any{controlPayload, controlPayload, controlPayload}},
	} {
		if _, err := db.ExecContext(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	db.Close()

	own := graphLumeSequences()
	for _, colour := range []bool{false, true} {
		forceColor = colour
		for _, r := range jsonKeyRuns(in) {
			t.Run(fmt.Sprintf("colour=%t/%s", colour, strings.ReplaceAll(r.cmd, " ", "_")), func(t *testing.T) {
				var out, errOut bytes.Buffer
				cmd := NewRoot()
				cmd.SetOut(&out)
				cmd.SetErr(&errOut)
				cmd.SetArgs(append([]string{"--project", root}, r.args...))
				_ = executeRoot(ctx, cmd, &out, &errOut)
				for name, text := range map[string]string{"stdout": out.String(), "stderr": errOut.String()} {
					if i, bad := foreignControl(text, own); bad {
						lo, hi := max(0, i-40), min(len(text), i+40)
						t.Errorf("%s: control byte %#x at %d reached the terminal: %q", name, text[i], i, text[lo:hi])
					}
					if strings.Contains(text, escMark) {
						t.Errorf("%s: a colour mark was printed instead of its escape", name)
					}
					for _, seq := range []string{"\x1b]0;", "\x1b[31mRED", "\x1b[2J", "\u009b"} {
						if strings.Contains(text, seq) {
							t.Errorf("%s: %q from the index reached the terminal", name, seq)
						}
					}
				}
			})
		}
	}
	forceColor = false
}

// TestTermGuardExpandsOnlyItsOwnMarks: text's control characters are
// replaced, GraphLume's marks become ESC and CR, and a mark or a rune cut
// across two writes still arrives whole.
func TestTermGuardExpandsOnlyItsOwnMarks(t *testing.T) {
	parallelTest(t)
	var b bytes.Buffer
	g := newTermGuard(&b)
	in := ansiGreen + "ok" + ansiReset + " " + evilPath + "\r\n日本" + ansiClear + "x\n"
	for i := 0; i < len(in); i += 3 {
		if _, err := g.Write([]byte(in[i:min(i+3, len(in))])); err != nil {
			t.Fatal(err)
		}
	}
	flushTermGuard(g)
	want := "\x1b[32mok\x1b[0m esc�]0;PWNED-TITLE��[31mred.go\n日本\r\x1b[2Kx\n"
	if b.String() != want {
		t.Errorf("wrote %q, want %q", b.String(), want)
	}
	if newTermGuard(g) != g {
		t.Error("a guarded writer is wrapped again")
	}
}
