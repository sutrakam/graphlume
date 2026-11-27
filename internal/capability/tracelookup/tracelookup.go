// Package tracelookup resolves a parsed stack trace against the index: which
// frames are this repository's code, which definition each one's line falls
// in, what that definition's declaration says, and which tests reach it.
//
// # How a frame is tied to a file
//
// A trace names files as the machine that ran the code saw them: under /app/,
// /go/src/<module>/, /home/runner/work/<repo>/<repo>/ or C:\a\. A list of such
// prefixes is never complete, so none is trusted. A Go, Python or JavaScript
// frame is matched by the longest run of trailing path components it shares
// with an indexed file: /app/internal/pay/charge.go reaches
// internal/pay/charge.go, and reaches it before pay/charge.go.
//
// A Java or Kotlin frame names only the file (OrderService.java), so a suffix
// would match every OrderService.java in a multi-module repository. It is
// resolved through its class instead: com.shop.orders.OrderService in
// OrderService.java is the indexed file ending com/shop/orders/OrderService.java.
//
// # What it refuses to guess
//
// When two indexed files match a frame equally well, the frame is left
// ambiguous with both candidates, and no symbol is chosen. A frame that
// matches nothing is unmatched, not "third-party": the index skips generated,
// oversized and excluded files, and absence from it is not absence from the
// repository. Only a path or class the runtime's own layout marks as a
// dependency or the standard library (site-packages, node_modules, the Go
// module cache, GOROOT, java.*) is called external, and only when no indexed
// file matches it whole.
//
// # Confidence
//
// Nothing here is compiler-proven, so nothing is exact. A frame whose file was
// matched by a whole indexed path, or by its class, and whose line falls in a
// definition of the name the frame gives, is high. A match on part of the
// path, a line in a definition of another name (a closure, a lambda, a
// generator) or a frame with no line is medium. A match on the file name alone
// is low.
package tracelookup

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/stacktrace"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Registry is the read surface the resolver needs. Nothing here writes.
type Registry interface {
	Files(ctx context.Context, runID int64) ([]model.File, error)
	FileDefinitions(ctx context.Context, runID, fileID int64) ([]model.Symbol, error)
	FileText(ctx context.Context, runID int64, path string) (string, bool, error)
}

var _ Registry = (*registry.Registry)(nil)

// Status says whose code a frame is.
type Status string

const (
	// StatusOwned is a frame tied to one indexed file.
	StatusOwned Status = "owned"
	// StatusAmbiguous is a frame that matched several indexed files equally
	// well. It is unresolved; Candidates lists them.
	StatusAmbiguous Status = "ambiguous"
	// StatusExternal is a frame in the standard library or a dependency, by
	// the runtime's own layout.
	StatusExternal Status = "external"
	// StatusUnmatched is a frame no indexed file matches. It may be a
	// dependency, or a repository file the index does not hold.
	StatusUnmatched Status = "unmatched"
)

// Match says how an owned or ambiguous frame was tied to its file.
type Match string

const (
	// MatchPathSuffix: the whole indexed path ends the trace's path.
	MatchPathSuffix Match = "path_suffix"
	// MatchPartialSuffix: the longest shared run of trailing directories,
	// shorter than the indexed path (code deployed from a subdirectory).
	MatchPartialSuffix Match = "partial_suffix"
	// MatchFileName: only the file name is shared.
	MatchFileName Match = "file_name"
	// MatchPackageClass: a Java or Kotlin frame's package and file name.
	MatchPackageClass Match = "package_class"
)

// Test is one test that reaches an owned frame's definition.
type Test struct {
	Name       string           `json:"name"`
	Path       string           `json:"path"`
	Signal     string           `json:"signal"`
	Confidence model.Confidence `json:"confidence"`
}

// Frame is one frame of the trace and what the index says about it.
type Frame struct {
	stacktrace.Frame

	// Section and Position place the frame: Position 0 is the innermost frame
	// of its section.
	Section  int `json:"section"`
	Position int `json:"position"`

	Status Status `json:"status"`
	Match  Match  `json:"match,omitempty"`

	// Path is the indexed file of an owned frame. Candidates are the indexed
	// files an ambiguous frame matched, sorted, at most maxCandidates of
	// CandidateCount.
	Path           string   `json:"path,omitempty"`
	Candidates     []string `json:"candidates,omitempty"`
	CandidateCount int      `json:"candidate_count,omitempty"`

	// The definition the frame's line falls in. Empty when the line is outside
	// every definition (top-level code) or the runtime printed no line.
	SymbolID  int64  `json:"symbol_id,omitempty"`
	Symbol    string `json:"symbol,omitempty"`
	FQN       string `json:"fqn,omitempty"`
	Kind      string `json:"kind,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`

	// Signature is the definition's declaration as the skeleton keeps it:
	// its stored signature, or its declaration line(s) from the indexed text
	// with the body cut. Repository content: untrusted.
	Signature string `json:"signature,omitempty"`

	// Confidence grades the tie from frame to file and definition. Never
	// exact.
	Confidence model.Confidence `json:"confidence,omitempty"`

	Tests []Test `json:"tests,omitempty"`
	// TestsNote says why Tests is empty or short when that is not "none
	// found": the search was not run for this frame, or could not see.
	TestsNote string `json:"tests_note,omitempty"`

	// Why says how the frame was classified, in one sentence.
	Why string `json:"why"`
}

// Section is one stack of the trace, resolved.
type Section struct {
	Language   stacktrace.Language `json:"language"`
	Header     string              `json:"header,omitempty"`
	Omitted    int                 `json:"omitted,omitempty"`
	CausedBy   bool                `json:"caused_by,omitempty"`
	Suppressed bool                `json:"suppressed,omitempty"`
	Root       bool                `json:"root,omitempty"`
	Frames     []Frame             `json:"frames"`
}

// Report is one resolved trace.
type Report struct {
	Sections []Section `json:"sections"`

	// Primary is the probable fault: the innermost owned frame of the root
	// section, or of the first section holding one when the root holds none.
	// Nil when no frame is owned.
	Primary *Frame `json:"primary,omitempty"`

	Frames    int `json:"frames"`
	Owned     int `json:"owned"`
	Ambiguous int `json:"ambiguous"`
	External  int `json:"external"`
	Unmatched int `json:"unmatched"`

	Notes []string `json:"notes,omitempty"`
}

// Options bounds one resolution.
type Options struct {
	// MaxTestsPerFrame is how many tests an owned frame lists. Default 5.
	MaxTestsPerFrame int
	// MaxTestedSymbols is how many distinct definitions are searched for
	// tests, the primary suspect first. Default 20.
	MaxTestedSymbols int
}

const (
	defaultTestsPerFrame = 5
	defaultTestedSymbols = 20
	maxCandidates        = 10
	maxSignatureLines    = 6
	maxSignatureBytes    = 300
)

// Resolve ties the frames of tr to the index of run runID. deps answers the
// test search; a Deps without a graph skips it and says so.
func Resolve(ctx context.Context, reg Registry, deps capability.Deps, runID int64, tr stacktrace.Trace, opts Options) (Report, error) {
	if opts.MaxTestsPerFrame <= 0 {
		opts.MaxTestsPerFrame = defaultTestsPerFrame
	}
	if opts.MaxTestedSymbols <= 0 {
		opts.MaxTestedSymbols = defaultTestedSymbols
	}
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return Report{}, err
	}
	r := &resolver{
		ctx: ctx, reg: reg, runID: runID,
		idx:  newFileIndex(files),
		defs: map[int64][]model.Symbol{},
		text: map[string][]string{},
	}

	rep := Report{Sections: make([]Section, 0, len(tr.Sections))}
	for si, s := range tr.Sections {
		sec := Section{
			Language: s.Language, Header: s.Header, Omitted: s.Omitted,
			CausedBy: s.CausedBy, Suppressed: s.Suppressed, Root: si == tr.Root,
			Frames: make([]Frame, 0, len(s.Frames)),
		}
		for fi, f := range s.Frames {
			rf, err := r.frame(f)
			if err != nil {
				return Report{}, err
			}
			rf.Section, rf.Position = si, fi
			sec.Frames = append(sec.Frames, rf)
			rep.count(rf.Status)
		}
		rep.Sections = append(rep.Sections, sec)
	}

	primary := rep.primary(tr.Root)
	if err := rep.attachTests(ctx, deps, runID, primary, opts); err != nil {
		return Report{}, err
	}
	if primary != nil {
		p := rep.Sections[primary[0]].Frames[primary[1]]
		rep.Primary = &p
		if !rep.Sections[primary[0]].Root {
			rep.Notes = append(rep.Notes, fmt.Sprintf("No frame of the root-cause section (%d) is owned by this "+
				"repository; the primary suspect is the innermost owned frame of section %d.", tr.Root, primary[0]))
		}
	}
	rep.Notes = append(rep.Notes, rep.notes()...)
	return rep, nil
}

func (rep *Report) count(s Status) {
	rep.Frames++
	switch s {
	case StatusOwned:
		rep.Owned++
	case StatusAmbiguous:
		rep.Ambiguous++
	case StatusExternal:
		rep.External++
	default:
		rep.Unmatched++
	}
}

// primary returns the section and position of the probable fault, or nil.
func (rep *Report) primary(root int) []int {
	order := make([]int, 0, len(rep.Sections))
	if root >= 0 && root < len(rep.Sections) {
		order = append(order, root)
	}
	for i, s := range rep.Sections {
		if i != root && !s.Suppressed {
			order = append(order, i)
		}
	}
	for _, si := range order {
		for fi, f := range rep.Sections[si].Frames {
			if f.Status == StatusOwned {
				return []int{si, fi}
			}
		}
	}
	return nil
}

func (rep *Report) notes() []string {
	var out []string
	if rep.Frames == 0 {
		out = append(out, "No frame was recognised. Go panics and goroutine dumps, Java and Kotlin exceptions, "+
			"Python tracebacks and V8 (Node.js, Chrome) stacks are read; paste the trace from its first exception line.")
		return out
	}
	if rep.Ambiguous > 0 {
		out = append(out, fmt.Sprintf("%d frame(s) matched more than one indexed file equally well and are left "+
			"unresolved with their candidates; no definition was chosen for them.", rep.Ambiguous))
	}
	if rep.Unmatched > 0 {
		out = append(out, fmt.Sprintf("%d frame(s) matched no indexed file. That is not proof they are third-party: "+
			"generated, oversized and excluded files are not indexed.", rep.Unmatched))
	}
	if rep.Owned > 0 {
		out = append(out, "Lines are matched against the indexed text. A trace from a different revision of the "+
			"code can point at lines that have since moved; check the signature beside each frame.")
	}
	return out
}

// attachTests looks up the tests of each distinct owned definition, the
// primary suspect first, then in section and frame order.
func (rep *Report) attachTests(ctx context.Context, deps capability.Deps, runID int64, primary []int, opts Options) error {
	type at struct{ s, f int }
	var order []at
	if primary != nil {
		order = append(order, at{primary[0], primary[1]})
	}
	for si, s := range rep.Sections {
		for fi := range s.Frames {
			order = append(order, at{si, fi})
		}
	}
	if deps.Validate() != nil {
		for _, a := range order {
			if f := &rep.Sections[a.s].Frames[a.f]; f.SymbolID != 0 {
				f.TestsNote = "not looked up: this answer was built without the call graph"
			}
		}
		return nil
	}

	found := map[int64][]Test{}
	note := map[int64]string{}
	searched := 0
	for _, a := range order {
		f := &rep.Sections[a.s].Frames[a.f]
		if f.SymbolID == 0 {
			continue
		}
		if _, done := found[f.SymbolID]; !done {
			if _, done := note[f.SymbolID]; !done {
				if searched >= opts.MaxTestedSymbols {
					note[f.SymbolID] = fmt.Sprintf("not looked up: tests are searched for the first %d definitions "+
						"of the trace, the primary suspect first", opts.MaxTestedSymbols)
				} else {
					searched++
					ts, n, err := testsFor(ctx, deps, runID, f, opts.MaxTestsPerFrame)
					if err != nil {
						return err
					}
					found[f.SymbolID], note[f.SymbolID] = ts, n
				}
			}
		}
		f.Tests, f.TestsNote = found[f.SymbolID], note[f.SymbolID]
	}
	return nil
}

func testsFor(ctx context.Context, deps capability.Deps, runID int64, f *Frame, limit int) ([]Test, string, error) {
	tgt := capability.Target{
		SymbolID: f.SymbolID, Name: f.Symbol, FQN: f.FQN, Kind: f.Kind,
		FilePath: f.Path, Line: f.StartLine,
	}
	rep, err := tests.FindTestsForTarget(ctx, deps, runID, tgt, tests.ProbeOptions())
	if err != nil {
		return nil, "", err
	}
	var out []Test
	for _, t := range rep.Tests {
		if !t.Runnable {
			continue
		}
		if len(out) == limit {
			break
		}
		out = append(out, Test{Name: t.Name, Path: t.FilePath, Signal: string(t.Strongest), Confidence: t.Confidence})
	}
	switch {
	case rep.Inconclusive():
		return out, "unknown: the search stopped at its bound before finding a test", nil
	case len(out) == 0 && rep.Undetermined != "":
		return out, "unknown: " + strings.TrimSuffix(rep.Undetermined, "."), nil
	case len(out) == 0:
		return out, "none found by a call edge, a naming convention or a sibling test file; not proof the code is untested", nil
	}
	return out, "", nil
}

// ---------------------------------------------------------------- frames

type resolver struct {
	ctx   context.Context
	reg   Registry
	runID int64
	idx   *fileIndex
	defs  map[int64][]model.Symbol
	text  map[string][]string
}

func (r *resolver) frame(f stacktrace.Frame) (Frame, error) {
	out := Frame{Frame: f}
	var file *indexedFile
	var base model.Confidence
	if f.Language == stacktrace.Java {
		file, base = r.javaFile(&out)
	} else {
		file, base = r.pathFile(&out)
	}
	if file == nil {
		return out, nil
	}
	out.Status, out.Path = StatusOwned, file.path
	return out, r.definition(&out, file, base)
}

// pathFile ties a Go, Python or JavaScript frame to an indexed file by the
// longest shared run of trailing path components.
func (r *resolver) pathFile(out *Frame) (*indexedFile, model.Confidence) {
	f := out.Frame
	if f.File == "" {
		out.Status, out.Why = StatusUnmatched, "the runtime printed no file for this frame"
		return nil, ""
	}
	comps := pathComponents(f.File)
	if len(comps) == 0 {
		out.Status, out.Why = StatusUnmatched, "the frame's file names no path"
		return nil, ""
	}
	best, tied := r.idx.longestSuffix(comps)
	external, why := externalPath(f, comps)

	switch {
	case len(tied) == 1 && best == len(tied[0].comps):
		out.Match = MatchPathSuffix
		out.Why = fmt.Sprintf("the indexed path %s ends the trace's path", tied[0].path)
		return tied[0], model.ConfidenceHigh
	case external:
		out.Status, out.Why = StatusExternal, why
		return nil, ""
	case len(tied) == 0:
		out.Status, out.Why = StatusUnmatched, "no indexed file has this file name"
		return nil, ""
	case len(tied) > 1:
		r.ambiguous(out, tied, fmt.Sprintf("%d indexed files share the last %d path component(s) with the trace's path", len(tied), best))
		if best == 1 {
			out.Match = MatchFileName
		} else {
			out.Match = MatchPartialSuffix
		}
		return nil, ""
	case best >= 2:
		out.Match = MatchPartialSuffix
		out.Why = fmt.Sprintf("the indexed path %s shares the last %d path components with the trace's path, more than any other indexed file", tied[0].path, best)
		return tied[0], model.ConfidenceMedium
	case len(comps) == 1:
		out.Match = MatchFileName
		out.Why = fmt.Sprintf("the trace names only the file, and %s is the one indexed file of that name", tied[0].path)
		return tied[0], model.ConfidenceMedium
	default:
		out.Match = MatchFileName
		out.Why = fmt.Sprintf("only the file name matches: %s is the one indexed file of that name, and none of its directories match the trace's path", tied[0].path)
		return tied[0], model.ConfidenceLow
	}
}

// javaFile ties a Java or Kotlin frame to an indexed file through its package
// and file name.
func (r *resolver) javaFile(out *Frame) (*indexedFile, model.Confidence) {
	f := out.Frame
	pkg, simple := "", f.Class
	if dot := strings.LastIndex(f.Class, "."); dot >= 0 {
		pkg, simple = f.Class[:dot], f.Class[dot+1:]
	}
	outer, _, _ := strings.Cut(simple, "$")
	names := []string{f.File}
	if f.File == "" || !strings.Contains(f.File, ".") {
		names = []string{outer + ".java", outer + ".kt"}
	}
	dir := strings.ReplaceAll(pkg, ".", "/")
	var matches []*indexedFile
	var wants []string
	for _, name := range names {
		want := name
		if dir != "" {
			want = dir + "/" + name
		}
		wants = append(wants, want)
		matches = append(matches, r.idx.endingWith(want)...)
	}
	switch {
	case len(matches) == 1:
		out.Match = MatchPackageClass
		out.Why = fmt.Sprintf("class %s in %s is the indexed file %s", f.Class, names[0], matches[0].path)
		return matches[0], model.ConfidenceHigh
	case len(matches) > 1:
		out.Match = MatchPackageClass
		r.ambiguous(out, matches, fmt.Sprintf("%d indexed files end %s", len(matches), strings.Join(wants, " or ")))
		return nil, ""
	case javaExternal(f.Class):
		out.Status = StatusExternal
		out.Why = fmt.Sprintf("%s is in the Java, Kotlin or Scala runtime", f.Class)
		return nil, ""
	default:
		out.Status = StatusUnmatched
		out.Why = fmt.Sprintf("no indexed file ends %s", strings.Join(wants, " or "))
		return nil, ""
	}
}

func (r *resolver) ambiguous(out *Frame, files []*indexedFile, why string) {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.path)
	}
	sort.Strings(paths)
	out.Status, out.CandidateCount = StatusAmbiguous, len(paths)
	if len(paths) > maxCandidates {
		paths = paths[:maxCandidates]
	}
	out.Candidates = paths
	out.Why = why + "; unresolved"
}

// definition finds the definition the frame's line falls in, and its
// declaration.
func (r *resolver) definition(out *Frame, file *indexedFile, base model.Confidence) error {
	defs, ok := r.defs[file.id]
	if !ok {
		var err error
		if defs, err = r.reg.FileDefinitions(r.ctx, r.runID, file.id); err != nil {
			return err
		}
		r.defs[file.id] = defs
	}
	out.Confidence = base

	names := frameNames(out.Frame)
	var sym *model.Symbol
	byLine := out.Line > 0
	if byLine {
		sym = innermost(defs, out.Line, isCallable)
		if sym == nil {
			sym = innermost(defs, out.Line, isContainer)
		}
	} else if method := lastName(out.Frame); method != "" {
		var named []*model.Symbol
		for i := range defs {
			if isCallable(defs[i].Kind) && defs[i].Name == method {
				named = append(named, &defs[i])
			}
		}
		if len(named) == 1 {
			sym = named[0]
		}
	}
	if sym == nil {
		if byLine {
			out.Why += fmt.Sprintf("; line %d is outside every indexed definition", out.Line)
		} else {
			out.Why += "; the runtime printed no line, and no one definition has the frame's name"
		}
		return nil
	}

	out.SymbolID, out.Symbol, out.FQN, out.Kind = sym.ID, sym.Name, sym.FQN, string(sym.Kind)
	out.StartLine, out.EndLine = sym.Range.Start.Line, sym.Range.End.Line
	switch {
	case !byLine:
		out.Confidence = weaker(base, model.ConfidenceMedium)
		out.Why += fmt.Sprintf("; no line was printed, and %s is the one definition of that name in the file", sym.Name)
	case names[sym.Name]:
		out.Why += fmt.Sprintf("; line %d is in %s (lines %d-%d)", out.Line, sym.Name, out.StartLine, out.EndLine)
	default:
		out.Confidence = weaker(base, model.ConfidenceMedium)
		out.Why += fmt.Sprintf("; line %d is in %s (lines %d-%d), which the frame does not name: a closure, lambda "+
			"or generator inside it, or code that has moved since it was indexed", out.Line, sym.Name, out.StartLine, out.EndLine)
	}

	sig, err := r.signature(file.path, sym)
	if err != nil {
		return err
	}
	out.Signature = sig
	return nil
}

func (r *resolver) signature(filePath string, sym *model.Symbol) (string, error) {
	if s := strings.TrimSpace(sym.Signature); s != "" {
		first, _, _ := strings.Cut(s, "\n")
		return capBytes(first, maxSignatureBytes), nil
	}
	lines, ok := r.text[filePath]
	if !ok {
		text, has, err := r.reg.FileText(r.ctx, r.runID, filePath)
		if err != nil {
			return "", err
		}
		if has {
			lines = strings.Split(text, "\n")
		}
		r.text[filePath] = lines
	}
	return declaration(lines, sym.Range.Start.Line), nil
}

// declaration reads a definition's declaration from its first line: the
// lines up to the one that opens its body, with the body cut, as the skeleton
// keeps it. Comments and annotations above the declaration are skipped.
func declaration(lines []string, start int) string {
	var parts []string
	for i := start - 1; i >= 0 && i < len(lines) && i < start-1+maxSignatureLines; i++ {
		l := strings.TrimSpace(lines[i])
		if len(parts) == 0 && (l == "" || strings.HasPrefix(l, "@") || strings.HasPrefix(l, "//") ||
			strings.HasPrefix(l, "#") || strings.HasPrefix(l, "/*") || strings.HasPrefix(l, "*")) {
			continue
		}
		if l == "" {
			break
		}
		done := true
		switch {
		case strings.HasSuffix(l, "{"):
			l = strings.TrimSpace(strings.TrimSuffix(l, "{"))
		case strings.HasSuffix(l, ":"), strings.HasSuffix(l, "=>"), strings.HasSuffix(l, ";"):
		case strings.Contains(l, " {"):
			l = l[:strings.Index(l, " {")]
		default:
			done = false
		}
		parts = append(parts, l)
		if done {
			break
		}
	}
	return capBytes(strings.Join(parts, " "), maxSignatureBytes)
}

func innermost(defs []model.Symbol, line int, want func(model.EntityKind) bool) *model.Symbol {
	var best *model.Symbol
	for i := range defs {
		d := &defs[i]
		if !want(d.Kind) || d.Range.Start.Line <= 0 || d.Range.End.Line < d.Range.Start.Line {
			continue
		}
		if line < d.Range.Start.Line || line > d.Range.End.Line {
			continue
		}
		if best == nil || d.Range.End.Line-d.Range.Start.Line < best.Range.End.Line-best.Range.Start.Line {
			best = d
		}
	}
	return best
}

func isCallable(k model.EntityKind) bool {
	return k == model.KindFunction || k == model.KindMethod || k == model.KindTest
}

func isContainer(k model.EntityKind) bool {
	return k == model.KindClass || k == model.KindInterface || k == model.KindTypeAlias
}

// frameNames are the identifiers a frame's function is spelled with:
// pay.(*Charger).Charge gives pay, Charger and Charge; a Java constructor
// (<init>) or static initialiser (<clinit>) gives its class.
func frameNames(f stacktrace.Frame) map[string]bool {
	fn := f.Function
	if i := strings.Index(fn, " [as "); i >= 0 {
		fn = fn[:i]
	}
	names := map[string]bool{}
	for _, part := range strings.FieldsFunc(fn, func(r rune) bool {
		return strings.ContainsRune("./$#:()*[]<> ", r)
	}) {
		names[part] = true
	}
	if f.Language == stacktrace.Java && (strings.HasSuffix(fn, ".<init>") || strings.HasSuffix(fn, ".<clinit>")) {
		simple := f.Class[strings.LastIndex(f.Class, ".")+1:]
		for _, part := range strings.Split(simple, "$") {
			names[part] = true
		}
	}
	return names
}

// lastName is the method or function a frame names, without its owner.
func lastName(f stacktrace.Frame) string {
	fn := f.Function
	if i := strings.Index(fn, " [as "); i >= 0 {
		fn = fn[:i]
	}
	if i := strings.LastIndexAny(fn, ".#:"); i >= 0 {
		fn = fn[i+1:]
	}
	if strings.ContainsAny(fn, "<>$()") {
		return ""
	}
	return fn
}

func weaker(a, b model.Confidence) model.Confidence {
	if a.Rank() <= b.Rank() {
		return a
	}
	return b
}

func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// ---------------------------------------------------------------- files

type indexedFile struct {
	id    int64
	path  string
	comps []string
}

// fileIndex finds indexed files by file name, the one component every
// matching path shares.
type fileIndex struct {
	byName map[string][]*indexedFile
}

func newFileIndex(files []model.File) *fileIndex {
	idx := &fileIndex{byName: make(map[string][]*indexedFile, len(files))}
	for _, f := range files {
		comps := strings.Split(f.Path, "/")
		name := comps[len(comps)-1]
		idx.byName[name] = append(idx.byName[name], &indexedFile{id: f.ID, path: f.Path, comps: comps})
	}
	return idx
}

// longestSuffix returns how many trailing components the best-matching
// indexed files share with comps, and those files in path order.
func (idx *fileIndex) longestSuffix(comps []string) (int, []*indexedFile) {
	best := 0
	var tied []*indexedFile
	for _, f := range idx.byName[comps[len(comps)-1]] {
		k := sharedTail(comps, f.comps)
		switch {
		case k > best:
			best, tied = k, []*indexedFile{f}
		case k == best:
			tied = append(tied, f)
		}
	}
	return best, tied
}

// endingWith returns the indexed files whose path is want or ends /want.
func (idx *fileIndex) endingWith(want string) []*indexedFile {
	var out []*indexedFile
	for _, f := range idx.byName[path.Base(want)] {
		if f.path == want || strings.HasSuffix(f.path, "/"+want) {
			out = append(out, f)
		}
	}
	return out
}

func sharedTail(a, b []string) int {
	n := 0
	for i, j := len(a)-1, len(b)-1; i >= 0 && j >= 0 && a[i] == b[j]; i, j = i-1, j-1 {
		n++
	}
	return n
}

// pathComponents splits a path from a trace into components: backslashes are
// separators, a URL scheme (file://, webpack://) and a query are dropped, and
// . and .. are resolved.
func pathComponents(p string) []string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.Index(p, "://"); i > 0 && isScheme(p[:i]) {
		p = p[i+3:]
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.Trim(path.Clean("/"+p), "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func isScheme(s string) bool {
	for i, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && (r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.')
		if !ok {
			return false
		}
	}
	return s != ""
}

// externalPath reports whether the runtime's own layout puts a frame in the
// standard library or a dependency.
func externalPath(f stacktrace.Frame, comps []string) (bool, string) {
	joined := "/" + strings.Join(comps, "/") + "/"
	switch f.Language {
	case stacktrace.Go:
		if strings.Contains(joined, "/pkg/mod/") {
			return true, "the path is in the Go module cache"
		}
		if pkg := goPackage(f.Function); pkg != "" && !strings.Contains(strings.SplitN(pkg, "/", 2)[0], ".") &&
			pkg != "main" && strings.Contains(joined, "/src/"+pkg+"/") {
			return true, fmt.Sprintf("%s is a standard-library package under GOROOT", pkg)
		}
		if f.Function == "panic" || strings.HasPrefix(f.Function, "runtime.") {
			return true, "the frame is in the Go runtime"
		}
	case stacktrace.Python:
		for _, marker := range []string{"/site-packages/", "/dist-packages/"} {
			if strings.Contains(joined, marker) {
				return true, "the path is in an installed package (" + strings.Trim(marker, "/") + ")"
			}
		}
		if strings.HasPrefix(f.File, "<") || strings.Contains(joined, "/lib/python") {
			return true, "the frame is in the Python standard library or interpreter"
		}
	case stacktrace.JavaScript:
		if strings.Contains(joined, "/node_modules/") {
			return true, "the path is in node_modules"
		}
		if strings.HasPrefix(f.File, "node:") || strings.HasPrefix(f.File, "internal/") {
			return true, "the frame is in the Node.js runtime"
		}
	}
	return false, ""
}

// goPackage is the import path of a Go frame's function:
// net/http.(*conn).serve gives net/http.
func goPackage(fn string) string {
	slash := strings.LastIndex(fn, "/")
	dot := strings.Index(fn[slash+1:], ".")
	if dot < 0 {
		return ""
	}
	return fn[:slash+1+dot]
}

func javaExternal(class string) bool {
	for _, p := range []string{"java.", "javax.", "jdk.", "sun.", "com.sun.", "kotlin.", "kotlinx.", "scala."} {
		if strings.HasPrefix(class, p) {
			return true
		}
	}
	return false
}
