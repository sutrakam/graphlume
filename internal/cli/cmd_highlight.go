package cli

import (
	"io"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

// Commands named inside a message ("run graphlume index to update it",
// "'graphlume indexers list' shows what each language needs") are drawn as
// the same bold cyan chip as a ↳ hint's command, so a reader can pick out
// what to type. Only colour output is touched: piped and plain text keep the
// exact wording scripts and agents match on.
//
// A command is "graphlume" followed by the words that walk the real command
// tree, then any flags and <placeholders>. Prose after it ("shows this
// again") is not a command word, so it is never swallowed into the chip; a
// "graphlume" not followed by a known command or a flag is left alone.

var (
	cmdTreeOnce sync.Once
	cmdTree     *cobra.Command
)

func commandTree() *cobra.Command {
	cmdTreeOnce.Do(func() { cmdTree = newRoot(&Global{}) })
	return cmdTree
}

func childNamed(c *cobra.Command, name string) *cobra.Command {
	for _, k := range c.Commands() {
		if k.Name() == name || k.HasAlias(name) {
			return k
		}
	}
	return nil
}

var (
	cmdFlagToken  = regexp.MustCompile(`^--?[A-Za-z0-9][A-Za-z0-9-]*(=[^\s'` + "`" + `]+)?$`)
	cmdPlaceToken = regexp.MustCompile(`^<[^<>\s]+>$`)
	endsInANSI    = regexp.MustCompile(regexp.QuoteMeta(escMark) + `\[[0-9;]*m$`)
)

// commandSpan returns how many bytes of s, which starts with "graphlume",
// are the command, or 0 when what follows is not one.
func commandSpan(s string) int {
	node := commandTree()
	end := len("graphlume")
	if end < len(s) && !isSpace(s[end]) {
		return 0 // "graphlume's", "graphlume.yml"
	}
	matched := false
	sawFlag := false
	pos := end
	for pos < len(s) {
		if s[pos] != ' ' {
			break
		}
		start := pos + 1
		stop := start
		for stop < len(s) && !isSpace(s[stop]) && s[stop] != '\'' && s[stop] != '`' && s[stop] != '"' {
			stop++
		}
		word := strings.TrimRight(s[start:stop], ".,;:)")
		if word == "" {
			break
		}
		switch {
		case !sawFlag && childNamed(node, word) != nil:
			node = childNamed(node, word)
		case cmdFlagToken.MatchString(word):
			sawFlag = true
		case cmdPlaceToken.MatchString(word):
		default:
			pos = len(s) + 1 // stop
			continue
		}
		matched = true
		end = start + len(word)
		pos = start + len(word)
		if pos < stop {
			break // the word ended in punctuation
		}
	}
	if !matched {
		return 0
	}
	return end
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' }

// highlightCommands draws every command in s as a chip. resume is the style
// to restore after each chip (the dim of a hint), "" for none. Surrounding
// quotes or backticks are dropped: the chip already marks the command.
func highlightCommands(s, resume string) string {
	if !strings.Contains(s, "graphlume ") {
		return s
	}
	var b strings.Builder
	i := 0
	for {
		j := strings.Index(s[i:], "graphlume")
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		j += i
		prevOK := j == 0 || !isWordByte(s[j-1])
		if !prevOK || endsInANSI.MatchString(s[:j]) {
			b.WriteString(s[i : j+len("graphlume")])
			i = j + len("graphlume")
			continue
		}
		n := commandSpan(s[j:])
		if n == 0 {
			b.WriteString(s[i : j+len("graphlume")])
			i = j + len("graphlume")
			continue
		}
		pre := s[i:j]
		after := j + n
		if q := len(pre); q > 0 && (pre[q-1] == '\'' || pre[q-1] == '`') && after < len(s) && s[after] == pre[q-1] {
			pre = pre[:q-1]
			after++
		}
		b.WriteString(pre)
		back := resume
		if back == "" {
			back = activeStyle(s[:j])
		}
		b.WriteString(ansiBold + ansiBrightCyan + s[j:j+n] + ansiReset + back)
		i = after
	}
	return b.String()
}

func isWordByte(c byte) bool {
	return c == '_' || c == '-' || c == '/' || c == '.' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// activeStyle is the colour codes still in force at the end of s's last line
// (those after its last reset), so text after a chip keeps the dim or colour
// it was in.
func activeStyle(s string) string {
	if k := strings.LastIndexByte(s, '\n'); k >= 0 {
		s = s[k+1:]
	}
	var style strings.Builder
	for _, m := range ansiSequence.FindAllString(s, -1) {
		if m == ansiReset || m == escMark+"[m" {
			style.Reset()
			continue
		}
		style.WriteString(m)
	}
	return style.String()
}

// ttyWriter is stdout or stderr when it is a terminal: what is written is
// shown with its commands highlighted. It reports the file's descriptor, so
// colorSupported and terminalWidth still see a terminal. JSON is passed
// through untouched: a document is data even when it is read on a screen.
//
// What it writes goes to w, the file under a termGuard.
type ttyWriter struct {
	f *os.File
	w io.Writer
}

func (t ttyWriter) Fd() uintptr { return t.f.Fd() }

func (t ttyWriter) Write(p []byte) (int, error) {
	s := string(p)
	if looksLikeJSON(p) || (!strings.Contains(s, "graphlume ") && !hasPlainMark(s)) {
		return t.w.Write(p)
	}
	if _, err := io.WriteString(t.w, highlightCommands(markLines(s), "")); err != nil {
		return 0, err
	}
	return len(p), nil
}

// plainMarks are the line prefixes text shared with agents uses ("note: "
// from the tool renderer); at a terminal they carry the marks every command
// uses instead.
var plainMarks = []struct{ prefix, mark string }{
	{"note: ", ansiCyan + "ℹ" + ansiReset + " "},
	{"warning: ", ansiYellow + "⚠" + ansiReset + " "},
}

func hasPlainMark(s string) bool {
	for _, m := range plainMarks {
		if strings.Contains(s, m.prefix) {
			return true
		}
	}
	return false
}

// markLines swaps a plain prefix at the start of a line (after indentation)
// for its mark.
func markLines(s string) string {
	if !hasPlainMark(s) {
		return s
	}
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		body := strings.TrimLeft(l, " ")
		for _, m := range plainMarks {
			if strings.HasPrefix(body, m.prefix) {
				lines[i] = l[:len(l)-len(body)] + m.mark + body[len(m.prefix):]
				break
			}
		}
	}
	return strings.Join(lines, "")
}

func looksLikeJSON(p []byte) bool {
	for _, c := range p {
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case '{', '[':
			return true
		}
		return false
	}
	return false
}

// terminalOut is f under a termGuard, and under a ttyWriter too when f is a
// colour terminal.
func terminalOut(f *os.File) io.Writer {
	if colorSupported(f) {
		return ttyWriter{f: f, w: &termGuard{w: f}}
	}
	return &termGuard{w: f}
}
