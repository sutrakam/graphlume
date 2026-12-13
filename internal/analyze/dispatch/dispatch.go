// Package dispatch finds dispatch edges inside one application: calls that
// reach their target through a framework or an event channel rather than a
// direct call. Five channels are recognised:
//
//   - react-state: a state setter called in a function re-renders the
//     component that declared the state.
//   - react-jsx: a component renders a child component in its JSX.
//   - emitter: EventEmitter emit("x") reaches the on("x") listener.
//   - nest-event: NestJS emit("x") reaches an @OnEvent("x") handler.
//   - socket: socket emit("x") reaches the on("x") handler in the same repo.
//
// Every edge carries its channel and sits at the medium tier: the link is
// inferred from names, not proven by a compiler. A flow is shipped only when
// it closes end to end: an emit without a listener, a listener without an
// emit, a setter without its state or a JSX child without a definition
// produce no edge.
package dispatch

import (
	"regexp"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Channel names how an edge is dispatched.
type Channel string

const (
	ChannelReactState Channel = "react-state"
	ChannelReactJSX   Channel = "react-jsx"
	ChannelEmitter    Channel = "emitter"
	ChannelNestEvent  Channel = "nest-event"
	ChannelSocket     Channel = "socket"
)

// File is one source file of the application.
type File struct {
	Path string
	Src  []byte
}

// Site is a place in the source: the enclosing function or component.
type Site struct {
	File     string `json:"file"`
	Function string `json:"function"`
	Line     int    `json:"line"`
}

// Edge is one dispatch edge from the dispatching site to the receiving one.
type Edge struct {
	Channel    Channel          `json:"channel"`
	Key        string           `json:"key"` // event name, state variable or child component
	From       Site             `json:"from"`
	To         Site             `json:"to"`
	Confidence model.Confidence `json:"confidence"`
}

var (
	funcDeclRe  = regexp.MustCompile(`(?:function\s+([A-Za-z_$][\w$]*)\s*\(|(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*(?::[^=]+)?=>|^\s*(?:public\s+|private\s+|async\s+)*([A-Za-z_$][\w$]*)\s*\([^)]*\)\s*(?::\s*[\w<>\[\]| ]+)?\s*\{)`)
	useStateRe  = regexp.MustCompile(`\[\s*[A-Za-z_$][\w$]*\s*,\s*([A-Za-z_$][\w$]*)\s*\]\s*=\s*(?:React\.)?use(?:State|Reducer)\s*\(`)
	jsxChildRe  = regexp.MustCompile(`<([A-Z][\w$]*)[\s/>]`)
	emitRe      = regexp.MustCompile(`\b([A-Za-z_$][\w$.]*)\.emit\(\s*['"` + "`" + `]([^'"` + "`" + `]+)['"` + "`" + `]`)
	onRe        = regexp.MustCompile(`\b([A-Za-z_$][\w$.]*)\.(?:on|once|addListener)\(\s*['"` + "`" + `]([^'"` + "`" + `]+)['"` + "`" + `]`)
	onEventRe   = regexp.MustCompile(`@OnEvent\(\s*['"` + "`" + `]([^'"` + "`" + `]+)['"` + "`" + `]`)
	subscribeRe = regexp.MustCompile(`@SubscribeMessage\(\s*['"` + "`" + `]([^'"` + "`" + `]+)['"` + "`" + `]`)
)

type funcSpan struct {
	name        string
	start, end  int // 1-based inclusive lines
	isComponent bool
}

type parsed struct {
	path  string
	lines []string
	funcs []funcSpan
}

// Extract returns the dispatch edges that close end to end, sorted for
// stable output.
func Extract(files []File) []Edge {
	ps := make([]*parsed, 0, len(files))
	for _, f := range files {
		if !isSource(f.Path) {
			continue
		}
		ps = append(ps, parse(f))
	}
	var out []Edge
	out = append(out, reactEdges(ps)...)
	out = append(out, eventEdges(ps)...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Channel != b.Channel {
			return a.Channel < b.Channel
		}
		if a.From.File != b.From.File {
			return a.From.File < b.From.File
		}
		if a.From.Line != b.From.Line {
			return a.From.Line < b.From.Line
		}
		return a.To.File+a.To.Function < b.To.File+b.To.Function
	})
	return out
}

func isSource(p string) bool {
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

// parse finds function-like spans by brace matching from each declaration.
func parse(f File) *parsed {
	p := &parsed{path: f.Path, lines: strings.Split(string(f.Src), "\n")}
	for i, ln := range p.lines {
		m := funcDeclRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		name := firstNonEmpty(m[1], m[2], m[3])
		if name == "" || isKeyword(name) {
			continue
		}
		end := matchEnd(p.lines, i)
		if end < i {
			continue
		}
		p.funcs = append(p.funcs, funcSpan{name: name, start: i + 1, end: end + 1,
			isComponent: name[0] >= 'A' && name[0] <= 'Z'})
	}
	return p
}

func isKeyword(s string) bool {
	switch s {
	case "if", "for", "while", "switch", "catch", "return", "function", "constructor":
		return s != "constructor" // a constructor is a legitimate method name
	}
	return false
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// matchEnd returns the line index where the braces opened from line start
// close. Braces inside the start line before any "{" do not count; a one-line
// arrow expression without braces ends on its own line.
func matchEnd(lines []string, start int) int {
	depth, opened := 0, false
	for i := start; i < len(lines); i++ {
		for _, r := range lines[i] {
			switch r {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
				if opened && depth == 0 {
					return i
				}
			}
		}
		if !opened && i == start && !strings.Contains(lines[i], "(") {
			return i
		}
		if !opened && i > start+2 {
			return start
		}
	}
	return len(lines) - 1
}

// enclosing returns the innermost function span containing the line.
func (p *parsed) enclosing(line int) (funcSpan, bool) {
	best, ok := funcSpan{}, false
	for _, f := range p.funcs {
		if line >= f.start && line <= f.end && (!ok || f.end-f.start < best.end-best.start) {
			best, ok = f, true
		}
	}
	return best, ok
}

func reactEdges(ps []*parsed) []Edge {
	components := map[string]Site{} // name -> definition
	for _, p := range ps {
		for _, f := range p.funcs {
			if f.isComponent && (strings.HasSuffix(p.path, "x") || hasJSX(p, f)) {
				if _, dup := components[f.name]; !dup {
					components[f.name] = Site{File: p.path, Function: f.name, Line: f.start}
				}
			}
		}
	}
	var out []Edge
	for _, p := range ps {
		for _, comp := range p.funcs {
			if !comp.isComponent {
				continue
			}
			// state setters declared directly in this component
			setters := map[string]int{}
			for ln := comp.start; ln <= comp.end; ln++ {
				if m := useStateRe.FindStringSubmatch(p.lines[ln-1]); m != nil {
					setters[m[1]] = ln
				}
			}
			for ln := comp.start; ln <= comp.end; ln++ {
				text := p.lines[ln-1]
				for setter := range setters {
					if ln == setters[setter] || !callsName(text, setter) {
						continue
					}
					from := Site{File: p.path, Function: comp.name, Line: ln}
					if fn, ok := p.enclosing(ln); ok && fn.name != comp.name {
						from.Function = fn.name
					}
					out = append(out, Edge{Channel: ChannelReactState, Key: setter, From: from,
						To:         Site{File: p.path, Function: comp.name, Line: comp.start},
						Confidence: model.ConfidenceMedium})
				}
				for _, m := range jsxChildRe.FindAllStringSubmatch(text, -1) {
					child, ok := components[m[1]]
					if !ok || m[1] == comp.name {
						continue
					}
					out = append(out, Edge{Channel: ChannelReactJSX, Key: m[1],
						From:       Site{File: p.path, Function: comp.name, Line: ln},
						To:         child,
						Confidence: model.ConfidenceMedium})
				}
			}
		}
	}
	return out
}

func hasJSX(p *parsed, f funcSpan) bool {
	for ln := f.start; ln <= f.end; ln++ {
		if jsxChildRe.MatchString(p.lines[ln-1]) || strings.Contains(p.lines[ln-1], "</") {
			return true
		}
	}
	return false
}

// callsName reports whether text calls name: name, not preceded by a word
// character, '$' or '.', then optional white space and '('. It is the match
// of `(^|[^\w$.])name\s*\(` done by hand. reactEdges asks it for every line
// of a component and every setter the component declares, and compiling that
// pattern on each call was most of the cost of the pass.
func callsName(text, name string) bool {
	for from := 0; from <= len(text); {
		j := strings.Index(text[from:], name)
		if j < 0 {
			return false
		}
		i := from + j
		if i == 0 || !isCallPrefixByte(text[i-1]) {
			k := i + len(name)
			for k < len(text) && isRegexpSpace(text[k]) {
				k++
			}
			if k < len(text) && text[k] == '(' {
				return true
			}
		}
		from = i + 1
	}
	return false
}

// isCallPrefixByte reports whether b is one of [0-9A-Za-z_$.], the bytes
// that may not come right before a called name. A byte of a multi-byte rune
// is never one of them, as the rune is not.
func isCallPrefixByte(b byte) bool {
	return b == '_' || b == '$' || b == '.' ||
		'0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

// isRegexpSpace reports whether b is in RE2's \s: [\t\n\f\r ].
func isRegexpSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

type site struct {
	Site
	channel Channel
}

func eventEdges(ps []*parsed) []Edge {
	emits := map[string][]site{}   // key -> emit sites, per channel family
	listens := map[string][]site{} // key -> listener sites
	for _, p := range ps {
		for i, ln := range p.lines {
			line := i + 1
			for _, m := range emitRe.FindAllStringSubmatch(ln, -1) {
				emits[m[2]] = append(emits[m[2]], site{p.site(line), emitChannel(m[1])})
			}
			for _, m := range onRe.FindAllStringSubmatch(ln, -1) {
				listens[m[2]] = append(listens[m[2]], site{p.site(line), emitChannel(m[1])})
			}
			if m := onEventRe.FindStringSubmatch(ln); m != nil {
				listens[m[1]] = append(listens[m[1]], site{p.decoratedSite(line), ChannelNestEvent})
			}
			if m := subscribeRe.FindStringSubmatch(ln); m != nil {
				listens[m[1]] = append(listens[m[1]], site{p.decoratedSite(line), ChannelSocket})
			}
		}
	}
	var out []Edge
	for key, es := range emits {
		for _, l := range listens[key] {
			for _, e := range es {
				if !compatible(e.channel, l.channel) {
					continue
				}
				ch := l.channel
				if ch == ChannelEmitter {
					ch = e.channel
				}
				out = append(out, Edge{Channel: ch, Key: key, From: e.Site, To: l.Site,
					Confidence: model.ConfidenceMedium})
			}
		}
	}
	return out
}

// compatible lets a socket or nest listener pair with an emit on the generic
// emitter, but never a socket emit with a Nest event handler.
func compatible(emit, listen Channel) bool {
	if emit == listen {
		return true
	}
	if emit == ChannelEmitter {
		return listen == ChannelNestEvent || listen == ChannelSocket
	}
	return false
}

func emitChannel(recv string) Channel {
	r := strings.ToLower(recv)
	if r == "io" || strings.HasSuffix(r, ".io") || strings.Contains(r, "socket") {
		return ChannelSocket
	}
	return ChannelEmitter
}

func (p *parsed) site(line int) Site {
	s := Site{File: p.path, Line: line}
	if fn, ok := p.enclosing(line); ok {
		s.Function = fn.name
	}
	return s
}

// decoratedSite names the method a decorator on line applies to.
func (p *parsed) decoratedSite(line int) Site {
	for i := line; i < len(p.lines) && i < line+4; i++ {
		for _, f := range p.funcs {
			if f.start == i+1 {
				return Site{File: p.path, Function: f.name, Line: f.start}
			}
		}
	}
	return p.site(line)
}
