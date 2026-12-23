// Package stacktrace reads the stack traces runtimes print when something
// fails: Go panics and goroutine dumps, Java and Kotlin exceptions, Python
// tracebacks and V8 (Node.js, Chrome) stacks.
//
// # What this is, and what it deliberately is not
//
// It is a PARSER. It turns text a person pasted into frames, each with the
// function, file and line exactly as the runtime wrote them, grouped into the
// sections the runtime printed (one per goroutine, one per exception in a
// `Caused by` chain, one per Python traceback).
//
// It does not know what a repository is. Which frames belong to the code that
// was indexed, and which symbol a frame's line falls in, is the resolver's
// question (internal/capability/tracelookup): it needs the index, and keeping
// the two apart is what lets this half be fuzzed on bytes alone.
//
// It does not read distributed-tracing exports. That is internal/trace, which
// reads OpenTelemetry and Jaeger documents; a stack trace is a different
// artefact with a different grammar per runtime.
//
// It does not rewrite paths. A container prefix (/app/, /go/src/<module>/,
// /home/runner/work/<repo>/<repo>/), a source-map URL or a Windows drive is
// kept as written, because which part of a path is a prefix can only be
// decided against the indexed files, and that is the resolver's job.
//
// Output is deterministic: no maps are iterated, and every frame carries the
// input line it came from.
package stacktrace

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxInputBytes is the largest trace Parse accepts: 256 KB. A trace longer than
// that is a whole log, and the frames that matter are in the part a person
// would paste.
const MaxInputBytes = 256 << 10

// maxHeaderBytes bounds a section header kept from the input. An exception
// message can carry a whole request body; the first line of it is what says
// which failure this is.
const maxHeaderBytes = 300

// ErrTooLarge is returned for input over MaxInputBytes.
var ErrTooLarge = fmt.Errorf("stack trace is larger than %d bytes", MaxInputBytes)

// Language is the runtime that printed a frame.
type Language string

const (
	Go         Language = "go"
	Java       Language = "java"
	Python     Language = "python"
	JavaScript Language = "javascript"
)

// Frame is one line of a stack, as the runtime wrote it.
type Frame struct {
	Language Language `json:"language"`

	// Function is the function as written: main.(*Server).handle,
	// com.shop.OrderService.place, place_order, OrderService.place. Empty
	// when the runtime printed none (an anonymous V8 frame).
	Function string `json:"function,omitempty"`

	// Class is the fully qualified class of a Java or Kotlin frame as written
	// (com.shop.OrderService$Inner), without any module or class-loader
	// prefix. Empty for every other language.
	Class string `json:"class,omitempty"`

	// File is the path as written, or for Java and Kotlin the bare file name
	// the runtime prints (OrderService.java). Empty when the runtime printed
	// none (Native Method, <anonymous>, native).
	File string `json:"file,omitempty"`

	// Line and Column are 1-based; zero when the runtime printed none.
	Line   int `json:"line,omitempty"`
	Column int `json:"column,omitempty"`

	// InputLine is the 1-based line of the input the frame was read from.
	InputLine int `json:"input_line"`
}

// Section is one stack the runtime printed: a goroutine, one exception of a
// chain, one Python traceback.
type Section struct {
	Language Language `json:"language"`

	// Header names the section: the exception line (Java, V8, the line after a
	// Python traceback), the panic message and goroutine (Go), or a
	// `Caused by:` line. Capped at 300 bytes.
	Header string `json:"header,omitempty"`

	// Frames are innermost first, whatever order the runtime printed them in:
	// Python prints the innermost frame last, and is reversed here so the
	// first frame is always where the failure was raised.
	Frames []Frame `json:"frames"`

	// Omitted is how many frames the runtime said it left out (`... 12 more`,
	// `[Previous line repeated 996 more times]`).
	Omitted int `json:"omitted,omitempty"`

	// CausedBy marks a section the previous one names as its cause (Java
	// `Caused by:`, Node `[cause]:`). Suppressed marks a Java `Suppressed:`
	// exception, which is never the root cause.
	CausedBy   bool `json:"caused_by,omitempty"`
	Suppressed bool `json:"suppressed,omitempty"`
}

// Trace is a parsed stack trace.
type Trace struct {
	Sections []Section `json:"sections"`

	// Root is the index of the section the failure started in, or -1 when no
	// section holds a frame. For a Java or Node chain it is the last cause;
	// for Python, whose later tracebacks were raised while handling the
	// earlier ones, it is the first; for Go it is the first goroutine, which
	// is the one that panicked.
	Root int `json:"root"`
}

// Frames returns how many frames the trace holds.
func (t Trace) Frames() int {
	n := 0
	for _, s := range t.Sections {
		n += len(s.Frames)
	}
	return n
}

// Parse reads frames of every supported runtime.
func Parse(text string) (Trace, error) {
	return parse(text, allLanguages)
}

// ParseGo reads Go panics and goroutine dumps only.
func ParseGo(text string) (Trace, error) { return parse(text, langSet{goLang: true}) }

// ParseJava reads Java and Kotlin exceptions only.
func ParseJava(text string) (Trace, error) { return parse(text, langSet{javaLang: true}) }

// ParsePython reads Python tracebacks only.
func ParsePython(text string) (Trace, error) { return parse(text, langSet{pythonLang: true}) }

// ParseV8 reads V8 (Node.js, Chrome) stacks only.
func ParseV8(text string) (Trace, error) { return parse(text, langSet{v8Lang: true}) }

type langSet struct{ goLang, javaLang, pythonLang, v8Lang bool }

var allLanguages = langSet{goLang: true, javaLang: true, pythonLang: true, v8Lang: true}

type parser struct {
	langs langSet
	lines []string
	tr    Trace

	// cur is the index of the open section, or -1.
	cur int
	// gap is the last line since the open section's last frame that was
	// neither a frame nor a continuation of one. A frame after a gap opens a
	// new section with the gap as its header: two traces pasted one after the
	// other are two sections, not one.
	gap string
	// pyAwaitsError is set while the open Python section has frames and has
	// not yet seen the exception line Python prints after them.
	pyAwaitsError bool
	// goPanic is the first `panic:` or `fatal error:` line not yet given to
	// a goroutine; the goroutine that panicked is printed right after it.
	goPanic string
}

func parse(text string, langs langSet) (Trace, error) {
	if len(text) > MaxInputBytes {
		return Trace{Root: -1}, ErrTooLarge
	}
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	p := &parser{langs: langs, lines: strings.Split(text, "\n"), cur: -1}
	for i := range p.lines {
		p.lines[i] = strings.TrimRight(p.lines[i], "\r")
	}
	for i := 0; i < len(p.lines); i++ {
		i += p.line(i)
	}
	return p.finish(), nil
}

// line reads input line i and returns how many FOLLOWING lines it consumed.
func (p *parser) line(i int) int {
	l := p.lines[i]
	if strings.TrimSpace(l) == "" {
		return 0
	}
	if p.langs.goLang {
		if n, ok := p.goLine(i); ok {
			return n
		}
	}
	if p.langs.pythonLang {
		if n, ok := p.pythonLine(i); ok {
			return n
		}
	}
	if p.langs.javaLang && p.javaLine(i) {
		return 0
	}
	if p.langs.v8Lang && p.v8Line(i) {
		return 0
	}
	p.gap = strings.TrimSpace(l)
	if p.pyAwaitsError && !startsIndented(l) {
		// Python names the exception after the frames, not before them.
		p.tr.Sections[p.cur].Header = capHeader(l)
		p.pyAwaitsError = false
	}
	return 0
}

// open starts a new section.
func (p *parser) open(lang Language, header string) *Section {
	p.tr.Sections = append(p.tr.Sections, Section{Language: lang, Header: capHeader(header)})
	p.cur = len(p.tr.Sections) - 1
	p.gap = ""
	p.pyAwaitsError = false
	return &p.tr.Sections[p.cur]
}

// add appends a frame, opening a section when there is none, when the
// language changes, or when a line that belongs to no frame came between this
// frame and the last one.
func (p *parser) add(f Frame) {
	var s *Section
	if p.cur >= 0 {
		s = &p.tr.Sections[p.cur]
	}
	switch {
	case s == nil:
		s = p.open(f.Language, p.gap)
	case s.Language != f.Language && len(s.Frames) > 0:
		s = p.open(f.Language, p.gap)
	case s.Language != f.Language:
		// A header line opened a section for one runtime and the frames are
		// another's; the header still names them.
		s.Language = f.Language
	case p.gap != "" && len(s.Frames) > 0:
		s = p.open(f.Language, p.gap)
	case s.Header == "" && p.gap != "":
		s.Header = capHeader(p.gap)
	}
	s.Frames = append(s.Frames, f)
	p.gap = ""
	p.pyAwaitsError = f.Language == Python && s.Header == ""
}

func (p *parser) finish() Trace {
	out := Trace{Root: -1}
	for _, s := range p.tr.Sections {
		if len(s.Frames) == 0 {
			continue
		}
		if s.Language == Python {
			for a, b := 0, len(s.Frames)-1; a < b; a, b = a+1, b-1 {
				s.Frames[a], s.Frames[b] = s.Frames[b], s.Frames[a]
			}
		}
		out.Sections = append(out.Sections, s)
	}
	for i, s := range out.Sections {
		if !s.Suppressed {
			out.Root = i
			break
		}
	}
	if out.Root < 0 {
		return out
	}
	// Follow the cause chain forward: in Java and Node the exception printed
	// last is the one everything else wraps.
	for i := out.Root + 1; i < len(out.Sections); i++ {
		s := out.Sections[i]
		if s.Suppressed {
			continue
		}
		if !s.CausedBy {
			break
		}
		out.Root = i
	}
	return out
}

func capHeader(h string) string {
	h = strings.TrimSpace(h)
	if len(h) <= maxHeaderBytes {
		return h
	}
	cut := maxHeaderBytes
	for cut > 0 && !utf8.RuneStart(h[cut]) {
		cut--
	}
	return h[:cut] + "…"
}

func startsIndented(l string) bool {
	return l != "" && (l[0] == ' ' || l[0] == '\t')
}

// atoi reads a positive line or column number; anything else is zero.
func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
