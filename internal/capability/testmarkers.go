package capability

import (
	"context"
	"path"
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// JUnit, TestNG, xUnit, NUnit, MSTest and Swift Testing name a test freely and
// mark it in the source: @Test, [Fact], func test...() of an XCTestCase. The
// index stores no annotation, so the mark is read from the indexed text of the
// test's own file. Without it, IsRunnableTest counted every method of a test
// file, and `tests` printed commands naming setUp and helper methods, which
// select nothing.

// MarkerReader is the read surface ReadTestMarks needs. Not part of Registry,
// for the reason TextReader is not.
type MarkerReader interface {
	SymbolsOfFiles(ctx context.Context, runID int64, paths []string) ([]model.Symbol, map[int64]string, error)
	FileText(ctx context.Context, runID int64, path string) (string, bool, error)
}

// marksTests reports whether tests in a file of this kind carry a mark this
// package can read.
func marksTests(filePath string) bool {
	switch path.Ext(filePath) {
	case ".java", ".kt", ".cs", ".swift":
		return true
	}
	return false
}

// ReadTestMarks says, for each function, method and type of those paths whose
// language marks its tests, whether it is one a runner runs. A symbol that is
// absent was not judged (another language, or no indexed text), and the caller
// keeps what IsRunnableTest says of it.
func (d Deps) ReadTestMarks(ctx context.Context, runID int64, paths []string) (map[int64]bool, error) {
	reader, ok := d.Registry.(MarkerReader)
	if !ok {
		return nil, nil
	}
	var marked []string
	seen := map[string]bool{}
	for _, p := range paths {
		if marksTests(p) && !seen[p] {
			seen[p] = true
			marked = append(marked, p)
		}
	}
	if len(marked) == 0 {
		return nil, nil
	}
	syms, pathOf, err := reader.SymbolsOfFiles(ctx, runID, marked)
	if err != nil {
		return nil, err
	}
	byFile := map[string][]model.Symbol{}
	for _, s := range syms {
		byFile[pathOf[s.ID]] = append(byFile[pathOf[s.ID]], s)
	}
	out := map[int64]bool{}
	for _, p := range marked {
		if len(byFile[p]) == 0 {
			continue
		}
		text, ok, err := reader.FileText(ctx, runID, p)
		if err != nil {
			return nil, err
		}
		if ok {
			markFile(p, text, byFile[p], out)
		}
	}
	return out, nil
}

// markFile judges the symbols of one file into out.
func markFile(filePath, text string, syms []model.Symbol, out map[int64]bool) {
	ext := path.Ext(filePath)
	lines := strings.Split(text, "\n")
	var types []model.Symbol
	heads := map[int64]declHead{}
	for _, s := range syms {
		switch s.Kind {
		case model.KindClass, model.KindFunction, model.KindMethod:
			heads[s.ID] = headOf(lines, s, ext)
		default:
			continue
		}
		if s.Kind == model.KindClass {
			types = append(types, s)
			out[s.ID] = false
		}
	}
	for _, s := range syms {
		if s.Kind != model.KindFunction && s.Kind != model.KindMethod {
			continue
		}
		// The innermost type around the method. A top-level Kotlin function has
		// none, and no JVM runner runs it, whatever its annotation.
		var owner *model.Symbol
		for i := range types {
			t := &types[i]
			if strings.HasPrefix(s.FQN, t.FQN+".") && (owner == nil || len(t.FQN) > len(owner.FQN)) {
				owner = t
			}
		}
		var in declHead
		if owner != nil {
			in = heads[owner.ID]
		}
		run := runsMethod(ext, s.Name, heads[s.ID], in, owner != nil)
		out[s.ID] = run
		if !run {
			continue
		}
		// A type that holds a test, at any depth, is one a runner can be given.
		for _, t := range types {
			if strings.HasPrefix(s.FQN, t.FQN+".") {
				out[t.ID] = true
			}
		}
	}
	for _, t := range types {
		// Tests inherited from a base class, or written as lambdas handed to it
		// (Kotest), are not methods here: a type named as a test that has a base
		// type is kept.
		if h := heads[t.ID]; !out[t.ID] && h.bases != "" && IsTestName(t.Name) {
			out[t.ID] = true
		}
	}
}

// declHead is what the source writes around a declaration's name.
type declHead struct {
	marks map[string]bool // the simple names of its annotations or attributes
	words string          // the modifiers and keywords before the name
	bases string          // for a type, what it extends or implements
	bare  bool            // for a function, that its parameter list is empty
}

var (
	atMark     = regexp.MustCompile(`@(?:[a-z]+:)?([A-Za-z_][\w.]*)`)
	bracketed  = regexp.MustCompile(`\[([^\[\]]*)\]`)
	identStart = regexp.MustCompile(`^[A-Za-z_][\w.]*`)
)

// headOf reads the declaration of s, whose range opens at its annotations.
func headOf(lines []string, s model.Symbol, ext string) declHead {
	from, to := s.Range.Start.Line-1, s.Range.End.Line
	if from < 0 || from >= len(lines) {
		return declHead{}
	}
	to = max(min(to, len(lines), from+maxHeadLines), from+1)
	text := withoutProse(strings.Join(lines[from:to], "\n"))
	at := declaredAt(text, s.Name)
	if at < 0 {
		return declHead{}
	}
	before, after := text[:at], text[at+len(s.Name):]
	// Another declaration can end, or a type can open, on the first line.
	if i := strings.LastIndexAny(before, "{};"); i >= 0 {
		before = before[i+1:]
	}
	h := declHead{marks: map[string]bool{}, words: before}
	if ext == ".cs" {
		for _, m := range bracketed.FindAllStringSubmatch(before, -1) {
			for _, a := range strings.Split(m[1], ",") {
				if n := identStart.FindString(strings.TrimSpace(a)); n != "" {
					h.marks[strings.TrimSuffix(lastSegment(n), "Attribute")] = true
				}
			}
		}
	} else {
		for _, m := range atMark.FindAllStringSubmatch(before, -1) {
			h.marks[lastSegment(m[1])] = true
		}
	}
	after = strings.TrimLeft(after, "` \t")
	h.bare = strings.HasPrefix(after, "()")
	if s.Kind == model.KindClass {
		open, _, _ := strings.Cut(after, "{")
		if ext == ".java" {
			_, h.bases, _ = strings.Cut(open, "extends ")
		} else {
			_, h.bases, _ = strings.Cut(open, ":")
		}
		h.bases = strings.TrimSpace(h.bases)
	}
	return h
}

// maxHeadLines bounds how far a declaration's name is looked for from the
// start of its annotations: a parameterised test can list its cases there.
const maxHeadLines = 200

func lastSegment(s string) string { return s[strings.LastIndexByte(s, '.')+1:] }

// declaredAt is where name is first written as a whole word that is not an
// annotation's. text holds no comment, string or parenthesised argument.
func declaredAt(text, name string) int {
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return -1
		}
		i += from
		end := i + len(name)
		from = end
		if i > 0 && (isWord(text[i-1]) || text[i-1] == '@' || text[i-1] == '.' || text[i-1] == '[') ||
			end < len(text) && isWord(text[end]) {
			continue
		}
		return i
	}
}

func isWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// withoutProse returns text without its comments and strings, and with what
// is inside parentheses removed: an annotation's arguments can hold any of
// them, a brace and a method's name included. An empty list stays "()" and any
// other becomes "(.)".
func withoutProse(text string) string {
	var b strings.Builder
	depth := 0
	emit := func(c byte) {
		if depth == 0 {
			b.WriteByte(c)
		}
	}
	filled := false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case strings.HasPrefix(text[i:], "//"):
			n := strings.IndexByte(text[i:], '\n')
			if n < 0 {
				return b.String()
			}
			i += n
			emit('\n')
		case strings.HasPrefix(text[i:], "/*"):
			n := strings.Index(text[i+2:], "*/")
			if n < 0 {
				return b.String()
			}
			i += n + 3
			emit(' ')
		case strings.HasPrefix(text[i:], `"""`):
			filled = true
			n := strings.Index(text[i+3:], `"""`)
			if n < 0 {
				return b.String()
			}
			i += n + 5
		case c == '"' || c == '\'':
			filled = true
			for i++; i < len(text) && text[i] != c && text[i] != '\n'; i++ {
				if text[i] == '\\' {
					i++
				}
			}
		case c == '(':
			if depth == 0 {
				filled = false
				b.WriteByte('(')
			} else {
				filled = true
			}
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				if filled {
					b.WriteByte('.')
				}
				b.WriteByte(')')
			}
		default:
			if depth > 0 && c != ' ' && c != '\t' && c != '\n' && c != '\r' {
				filled = true
			}
			emit(c)
		}
	}
	return b.String()
}

// runsMethod reports whether a runner runs a method of that head inside a type
// of head in.
func runsMethod(ext, name string, h, in declHead, inType bool) bool {
	switch ext {
	case ".java", ".kt":
		if !inType {
			return false
		}
		for m := range h.marks {
			if jvmTestMark(m) {
				return true
			}
		}
		// TestNG: @Test on a class makes each of its public methods a test,
		// except the ones marked as something else.
		if in.marks["Test"] && len(h.marks) == 0 && strings.Contains(h.words, "public ") {
			return true
		}
		// JUnit 3: testX() of a class with a base class.
		return len(h.marks) == 0 && h.bare && in.bases != "" && testPrefixed(name) &&
			!strings.Contains(h.words, "private ")
	case ".cs":
		for m := range h.marks {
			if csharpTestMark(m) {
				return true
			}
		}
		return false
	default: // .swift
		if h.marks["Test"] {
			return true
		}
		return inType && h.bare && in.bases != "" && strings.HasPrefix(name, "test") &&
			!strings.Contains(h.words, "private ")
	}
}

func testPrefixed(name string) bool {
	rest, ok := strings.CutPrefix(name, "test")
	return ok && goTestRest(rest)
}

// jvmTestMark reports whether an annotation makes a method a test. A project's
// own (@IntegrationTest) is named for it; @UiThreadTest only says where a test
// runs, and is written on helpers too.
func jvmTestMark(m string) bool {
	switch m {
	case "TestFactory", "TestTemplate", "Theory", "Property":
		return true
	case "UiThreadTest":
		return false
	}
	return strings.HasSuffix(m, "Test")
}

func csharpTestMark(m string) bool {
	switch m {
	case "TestCase", "TestCaseSource", "Property":
		return true
	}
	for _, s := range []string{"Fact", "Theory", "Test", "TestMethod"} {
		if strings.HasSuffix(m, s) {
			return true
		}
	}
	return false
}
