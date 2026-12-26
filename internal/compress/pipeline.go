// Package compress shortens a command's output for an agent: it drops what
// carries nothing (colour, progress, passing tests), gathers diagnostics by
// file, folds repeated lines, hides credentials, and fits the rest in a
// budget with the beginning, the errors and the end kept.
//
// It is text in and text out, the same every time: no clock, no network, no
// model. What it drops it counts, so a shortened output never reads as a whole
// one.
package compress

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Options says how to shorten one output.
type Options struct {
	// MaxTokens is the budget, a token being 4 bytes. Zero means 1200.
	MaxTokens int
	// Args is the command, which says whether the output is a diff: there
	// every line is content, and a blank or repeated one is not noise.
	Args []string
	// Symbol names the definition holding a line of a file as a tool printed
	// it, and the file's own path, or nothing. hint is the package the tool
	// was talking about.
	Symbol func(path string, line int, hint string) (name, file string)
}

// maxGrowth is how many bytes definitions and the index of failures may add.
const maxGrowth = 400

// Tokens estimates s's tokens as its bytes divided by 4.
func Tokens(s string) int { return len(s) / 4 }

// CodeTokens estimates tokens for code/punctuation-heavy output (~3 bytes/token
// when punctuation exceeds 12%, otherwise bytes/4).
func CodeTokens(s string) int {
	n := len(s)
	if n == 0 {
		return 0
	}
	punct := 0
	for i := 0; i < n; i++ {
		c := s[i]
		if (c >= '!' && c <= '/') || (c >= ':' && c <= '@') || (c >= '[' && c <= '`') || (c >= '{' && c <= '~') {
			punct++
		}
	}
	if punct*8 >= n {
		return (n + 2) / 3
	}
	return Tokens(s)
}

// Run shortens raw.
func Run(raw string, o Options) string {
	out, _ := Shorten(raw, o)
	return out
}

// Shorten is Run, and reports whether a part of raw is missing from what it
// returns. Passing tests and repeated lines, which are counted and carry
// nothing, are not a part that is missing.
func Shorten(raw string, o Options) (string, bool) {
	if o.MaxTokens <= 0 {
		o.MaxTokens = 1200
	}
	raw = strings.ToValidUTF8(raw, "\uFFFD")
	diff := isDiff(o.Args)
	s := excerpt(raw, diff)
	whole := CollapseBlobs(s)
	cut := len(s) != len(raw) || whole != s
	var out string
	if diff {
		out = clean(whole)
	} else {
		lines := Filter(whole)
		lines = Group(lines, o.Symbol)
		out = strings.Join(Deduplicate(lines), "\n")
		// Naming the definitions can make a short output longer than it was.
		// A little is what the names are worth; past that it is shown as it
		// came.
		if len(out) > len(s)+maxGrowth {
			out = clean(s)
		}
	}
	out = strings.Trim(ScrubSecrets(out), "\n")
	if len(out) <= o.MaxTokens*4 {
		return out, cut
	}
	if diff {
		return budgetDiff(out, o.MaxTokens*4), true
	}
	least := ""
	if strings.Contains(out, "\n"+skimStopped+"\n") {
		least = "at least "
	}
	out, left := budget(out, o.MaxTokens*4)
	if left > 0 {
		out += fmt.Sprintf("\n[%s%d of the lines left out tell of a failure]", least, left)
	}
	return out, true
}

// What is read of an output too long to read whole: far more than any budget
// shows. The caller keeps the rest.
const (
	headBytes = 256 << 10
	tailBytes = 768 << 10
)

// excerpt is s's beginning and end, cut at line ends, and what Skim keeps of
// the part between them, when s is very long.
func excerpt(s string, diff bool) string {
	if len(s) <= headBytes+tailBytes {
		return s
	}
	a := strings.LastIndexByte(s[:headBytes], '\n') + 1
	b := len(s) - tailBytes
	if i := strings.IndexByte(s[b:], '\n'); i >= 0 && i < tailBytes/2 {
		b += i + 1
	}
	head, tail := s[:a], strings.ToValidUTF8(s[b:], "")
	if a == 0 {
		// One line longer than the head: its beginning is still shown.
		head = strings.ToValidUTF8(s[:headBytes], "") + "\n"
		a = headBytes
	}
	between, _ := skim(strings.NewReader(s[a:b]), diff) // a string is read without an error
	return head + between + tail
}

// Gap is the line that stands for what is left out: how many lines, or how
// many bytes of one.
func Gap(lines, bytes int) string {
	if lines == 0 {
		return fmt.Sprintf("[... %d bytes omitted ...]", bytes)
	}
	return fmt.Sprintf("[... %d lines omitted ...]", lines)
}

func isDiff(args []string) bool {
	if len(args) < 2 || args[0] != "git" {
		return false
	}
	return args[1] == "diff" || args[1] == "show" || args[1] == "log"
}

// ---------------------------------------------------------------- 1. filter

var (
	// ansi is every escape sequence a terminal program prints: CSI, OSC, and
	// the two-character forms.
	ansi = relazy.New("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b\n]*(?:\x07|\x1b\\\\)?|\x1b[PX^_][^\x1b\n]*(?:\x1b\\\\)?|\x1b[ -/]*[0-~]")

	passing = relazy.New(`^\s*(?:--- PASS: |✓ |✔ |√ )|^\S+::\S+ PASSED\b|^test \S.* \.\.\. ok$|` +
		`^\[INFO\] Tests run: \d+, Failures: 0, Errors: 0, Skipped: \d+, Time elapsed: .* in \S+$`)
	chatter = relazy.New(`^\s*=== (?:RUN|PAUSE|CONT|NAME)\b|^go: (?:downloading|finding|extracting) |^\?\s+\S+\s+\[no test files\]|` +
		`^\s*(?:Downloading|Downloaded|Fetching|Resolving|Receiving objects|Counting objects|Compressing objects|Unpacking objects|Resolving deltas)\b.*(?:\d+%|\d+ ?[kMG]i?B)|^npm (?:http|timing|sill|verb) |` +
		`^(?:\[INFO\] )?(?:Downloading|Downloaded) from \S+: |^\[INFO\] Running \S+$`)
	skipped = relazy.New(`^\s*--- SKIP: |^\S+::\S+ SKIPPED\b|^\s*ok \d+\b.*# (?i:skip)`)
	// tapOK is a test that passed in the Test Anything Protocol. Without the
	// dash it is one only in an output that has a plan.
	tapOK      = relazy.New(`^\s*ok \d+(?: - .*| #.*)?$`)
	tapOKPlain = relazy.New(`^\s*ok \d+\b`)
	tapPlan    = relazy.New(`(?m)^\s*(?:TAP version \d+|1\.\.\d+)\s*$`)
	// progress is a line that is only a spinner, or only a bar with how far it
	// is. A line with words beside the figure says something and is kept.
	progress = relazy.New(`^\s*[\x{2800}-\x{28FF}◐◓◑◒]\s.*$|` +
		`^\s*(?:\d{1,3}(?:\.\d+)?\s?%\s*)?[\[|(]?[ ]*[█▓▒░━#=>][█▓▒░▏▎▍▌▋▊▉━╸╺─#=>. ]{4,}[\])|]?\s*(?:\d{1,3}(?:\.\d+)?\s?%)?(?:\s*\|?\s*\d+/\d+)?(?:\s+(?i:eta)\s*[\d:hms]*)?\s*$`)
	percent = relazy.New(`\d\s?%`)
	// dots is pytest's progress; one with an F or E in it is kept.
	dots  = relazy.New(`^\S+\.py [.sSxX]+\s*(?:\[\s*\d+%\])?$|^[.sSxX]+\s+\[\s*\d+%\]$`)
	goOK  = relazy.New(`^ok\s+(\S+)\s+(?:(\d+(?:\.\d+)?)s|\(cached\))$`)
	blank = relazy.New(`^\s*$`)
)

// clean removes escape sequences and what carriage returns overwrote.
func clean(s string) string {
	s, _ = overwrite(s)
	return s
}

// overwrite is clean, and says how many overwritten states of a line it drops.
func overwrite(s string) (string, int) {
	if strings.IndexByte(s, 0x1b) >= 0 {
		s = ansi.ReplaceAllString(s, "")
	}
	if strings.IndexByte(s, '\r') < 0 {
		return s, 0
	}
	n := 0
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			n += strings.Count(l, "\r")
			l = l[j+1:]
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n"), n
}

// foldOK is how many "ok" package lines are listed before they are counted.
const foldOK = 8

// Filter drops what carries nothing, and says how much of what it dropped.
func Filter(s string) []string {
	var out []string
	s, status := overwrite(s)
	ok := tapOK
	if tapPlan.MatchString(s) {
		ok = tapOKPlain
	}
	passed, skips, oks, lastOK := 0, 0, 0, -1
	var slowest string
	var slow float64
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, " \t")
		switch {
		case skipped.MatchString(l):
			skips++
			continue
		case passing.MatchString(l), ok.MatchString(l):
			passed++
			continue
		case chatter.MatchString(l), dots.MatchString(l), isProgress(l):
			status++
			continue
		case blank.MatchString(l):
			if len(out) == 0 || out[len(out)-1] == "" {
				continue
			}
			l = ""
		}
		if m := goOK.FindStringSubmatch(l); m != nil {
			oks++
			lastOK = len(out)
			if d, err := strconv.ParseFloat(m[2], 64); err == nil && d > slow {
				slow, slowest = d, m[1]
			}
		}
		out = append(out, l)
	}
	if oks > foldOK {
		kept := out[:0]
		for i, l := range out {
			if !goOK.MatchString(l) {
				kept = append(kept, l)
			} else if i == lastOK {
				line := fmt.Sprintf("ok  \t%d packages", oks)
				if slowest != "" {
					line += fmt.Sprintf(" (slowest %s %gs)", slowest, slow)
				}
				kept = append(kept, line)
			}
		}
		out = kept
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	var hid []string
	for _, h := range []struct {
		n    int
		what string
	}{{passed, "passing tests"}, {skips, "skipped tests"}, {status, "status lines"}} {
		if h.n > 0 {
			hid = append(hid, fmt.Sprintf("%d %s", h.n, h.what))
		}
	}
	if len(hid) > 0 {
		out = append(out, "[not shown: "+strings.Join(hid, ", ")+"]")
	}
	return out
}

// isProgress reports a spinner, or a bar with how far it is: a bar without a
// figure is a rule somebody drew.
func isProgress(l string) bool {
	if !progress.MatchString(l) {
		return false
	}
	return percent.MatchString(l) || strings.ContainsFunc(l, func(r rune) bool { return r >= 0x2800 && r <= 0x28FF || strings.ContainsRune("◐◓◑◒", r) })
}

// ----------------------------------------------------------------- 2. group

// Ref is a place in a file that a line of output names.
type Ref struct {
	Path      string
	Line, Col int
	Message   string
	// Hint is the package the line was printed for, when the output says.
	Hint string
}

// pathRe is a file name with an extension, possibly under folders or a drive.
const pathRe = `((?:[A-Za-z]:[\\/])?[^\s:()"'<>|]*[^\s:()"'<>|/\\]\.[A-Za-z][A-Za-z0-9]{0,7})`

var (
	colonRef  = relazy.New(`^\s*(?:❯ |× |✗ |→ |> |--> )?` + pathRe + `:(\d+)(?::(\d+))?:?(?:\s+(.*))?$`)
	tscRef    = relazy.New(`^\s*` + pathRe + `\((\d+),(\d+)\):\s+(.*)$`)
	pythonRef = relazy.New(`^\s*File "([^"]+)", line (\d+)(?:, in (.*))?$`)
	stackRef  = relazy.New(`^\s+at (?:(.*) \()?(?:file://)?` + pathRe + `:(\d+):(\d+)\)?$`)
	eslintRow = relazy.New(`^\s+(\d+):(\d+)\s+((?:error|warning)\s+.*)$`)
	eslintHdr = relazy.New(`^` + pathRe + `$`)
	goResult  = relazy.New(`^(?:FAIL|ok)\s+(\S+)\s+(?:\d|\(cached\)|\[)`)
	goBuild   = relazy.New(`^# (\S+)`)
	timestamp = relazy.New(`^\d{1,2}\.\d{1,2}$`)
)

// What a line that names a place is. A message is whole on its line and may
// be gathered with its neighbours; a pointer stands under one; a frame means
// something only among the others of its stack.
type refKind int

const (
	notRef refKind = iota
	message
	pointer
	frame
)

// goFrame is a Go stack's file line.
var goFrame = relazy.New(`^\t\S+:\d+(?: \+0x[0-9a-f]+)?$`)

// parseRef reads a place from one line.
func parseRef(l string) (r Ref, kind refKind) {
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	if m := tscRef.FindStringSubmatch(l); m != nil {
		return Ref{Path: m[1], Line: num(m[2]), Col: num(m[3]), Message: m[4]}, message
	}
	if m := colonRef.FindStringSubmatch(l); m != nil && !timestamp.MatchString(m[1]) && num(m[2]) > 0 {
		r := Ref{Path: m[1], Line: num(m[2]), Col: num(m[3]), Message: m[4]}
		switch {
		case goFrame.MatchString(l):
			r.Message = ""
			return r, frame
		case m[4] == "":
			return r, pointer
		}
		return r, message
	}
	if m := pythonRef.FindStringSubmatch(l); m != nil {
		return Ref{Path: m[1], Line: num(m[2])}, frame
	}
	if m := stackRef.FindStringSubmatch(l); m != nil {
		return Ref{Path: m[2], Line: num(m[3]), Col: num(m[4])}, frame
	}
	return Ref{}, notRef
}

// refs is the place each line names, nil for a line that names none.
func refs(lines []string) (at []*Ref, kinds []refKind) {
	at, kinds = make([]*Ref, len(lines)), make([]refKind, len(lines))
	header := ""
	for i, l := range lines {
		if eslintHdr.MatchString(l) {
			header = l
			continue
		}
		if m := eslintRow.FindStringSubmatch(l); m != nil && header != "" {
			line, _ := strconv.Atoi(m[1])
			col, _ := strconv.Atoi(m[2])
			at[i] = &Ref{Path: header, Line: line, Col: col, Message: m[3]}
			kinds[i] = pointer // already under its file
			continue
		}
		if l == "" {
			header = ""
		}
		if r, k := parseRef(l); k != notRef {
			at[i], kinds[i] = &r, k
		}
	}
	// `go build` names a package before its messages, `go test` after.
	hint := ""
	for i, l := range lines {
		if m := goBuild.FindStringSubmatch(l); m != nil {
			hint = m[1]
		} else if goResult.MatchString(l) || l == "" {
			hint = ""
		}
		if at[i] != nil {
			at[i].Hint = hint
		}
	}
	hint = ""
	for i := len(lines) - 1; i >= 0; i-- {
		if m := goResult.FindStringSubmatch(lines[i]); m != nil {
			hint = m[1]
		}
		if at[i] != nil && at[i].Hint == "" {
			at[i].Hint = hint
		}
	}
	return at, kinds
}

// Refs is every place output names: messages and the places they point at
// first, then the frames of stacks, each in the order printed.
func Refs(output string) []Ref {
	at, kinds := refs(strings.Split(clean(output), "\n"))
	var out, frames []Ref
	for i, r := range at {
		switch {
		case r == nil:
		case kinds[i] == frame:
			frames = append(frames, *r)
		default:
			out = append(out, *r)
		}
	}
	return append(out, frames...)
}

// maxFiles bounds the index of failures put before an output.
const maxFiles = 12

// Group gathers neighbouring diagnostics under their file, each with the
// definition it is in, and puts an index of every failing place first when
// there is more than one file. No other line is moved: an assertion, a
// traceback or a panic is read together with the lines around it.
func Group(lines []string, symbol func(path string, line int, hint string) (name, file string)) []string {
	if symbol == nil {
		symbol = func(string, int, string) (string, string) { return "", "" }
	}
	at, kinds := refs(lines)
	type site struct{ name, file string }
	cache := map[string]site{}
	// The index is asked about a bounded number of places, however long the
	// output is.
	const maxLookups = 60
	where := func(r *Ref) site {
		key := fmt.Sprintf("%s\x00%d\x00%s", r.Path, r.Line, r.Hint)
		s, ok := cache[key]
		if !ok {
			if len(cache) < maxLookups {
				s.name, s.file = symbol(r.Path, r.Line, r.Hint)
			}
			if s.file == "" {
				s.file = r.Path
			}
			cache[key] = s
		}
		return s
	}

	var out []string
	for i := 0; i < len(lines); {
		end := i
		for end < len(lines) && kinds[end] == message {
			end++
		}
		if end == i {
			out = append(out, lines[i])
			i++
			continue
		}
		var order []string
		byFile := map[string][]string{}
		for _, r := range at[i:end] {
			s := where(r)
			if byFile[s.file] == nil {
				order = append(order, s.file)
			}
			pos := strconv.Itoa(r.Line)
			if r.Col > 0 {
				pos += ":" + strconv.Itoa(r.Col)
			}
			if s.name != "" {
				pos += " in " + s.name
			}
			byFile[s.file] = append(byFile[s.file], pos+": "+r.Message)
		}
		for _, f := range order {
			if msgs := byFile[f]; len(msgs) == 1 {
				out = append(out, f+":"+msgs[0])
			} else {
				out = append(out, f+":")
				for _, m := range msgs {
					out = append(out, "  "+m)
				}
			}
		}
		i = end
	}
	return append(failureIndex(at, kinds, func(r *Ref) (string, string) { s := where(r); return s.name, s.file }), out...)
}

// failureIndex lists the failing places by file when they are in more than
// one file or run, so the list survives whatever the budget cuts below it.
func failureIndex(at []*Ref, kinds []refKind, where func(*Ref) (string, string)) []string {
	var order []string
	places := map[string][]string{}
	seen := map[string]bool{}
	runs := 0
	for i, r := range at {
		if kinds[i] != message && kinds[i] != pointer {
			continue
		}
		if i == 0 || kinds[i-1] != kinds[i] {
			runs++
		}
		name, file := where(r)
		p := strconv.Itoa(r.Line)
		if name != "" {
			p += " " + name
		}
		if seen[file+"\x00"+p] {
			continue
		}
		seen[file+"\x00"+p] = true
		if places[file] == nil {
			order = append(order, file)
		}
		places[file] = append(places[file], p)
	}
	if runs < 2 || len(seen) < 2 {
		return nil
	}
	out := []string{"[failures by file]"}
	for i, f := range order {
		if i == maxFiles {
			out = append(out, fmt.Sprintf("  and %d more files", len(order)-i))
			break
		}
		p := places[f]
		more := ""
		if len(p) > 6 {
			more = fmt.Sprintf(", and %d more", len(p)-6)
			p = p[:6]
		}
		out = append(out, "  "+f+": "+strings.Join(p, ", ")+more)
	}
	return append(out, "")
}

// ----------------------------------------------------------- 3. deduplicate

// repeatable is a line whose later copies say nothing the first does not,
// wherever they are: a log record, a warning, a stack frame.
var repeatable = relazy.New(`(?i)\b(?:warn(?:ing)?|deprecat\w*|info|debug|notice|trace)\b|^\s+at \S|^\t\S+:\d+|^\d{4}[-/]\d\d[-/]\d\d[T ]`)

// Deduplicate folds identical lines: neighbours always, and log, warning and
// stack lines wherever they are.
func Deduplicate(lines []string) []string {
	total := map[string]int{}
	for _, l := range lines {
		if repeatable.MatchString(l) {
			total[l]++
		}
	}
	mark := func(l string, n int) string {
		if n > 1 {
			return l + fmt.Sprintf(" [repeated %dx]", n)
		}
		return l
	}
	var out []string
	shown := map[string]bool{}
	for i := 0; i < len(lines); {
		l := lines[i]
		n := 1
		for i+n < len(lines) && lines[i+n] == l {
			n++
		}
		i += n
		switch {
		case l == "":
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
		case total[l] > 1:
			if !shown[l] {
				shown[l] = true
				out = append(out, mark(l, total[l]))
			}
		case n > 1 && len(l) <= 2:
			// Braces and brackets close what opened above them; folding
			// them would misstate structure to save nothing.
			for range n {
				out = append(out, l)
			}
		default:
			out = append(out, mark(l, n))
		}
	}
	return out
}

// ---------------------------------------------------------------- 4. budget

var omitted = relazy.New(`^\[\.\.\. (\d{1,9}) lines omitted \.\.\.\]$`)

const (
	// maxPicks is how many lines are kept from the middle for what they say.
	maxPicks = 24
	// gapCost is room for one "[... N lines omitted ...]" line.
	gapCost = 36
	// leftCost is room for the line that counts the failures left out.
	leftCost = 72
)

// Budget fits s in maxTokens: the beginning, the end, and between them the
// lines that tell of a failure, then those that may, then warnings, with each
// gap counted.
func Budget(s string, maxTokens int) string {
	if len(s) <= maxTokens*4 {
		return s
	}
	out, _ := budget(s, maxTokens*4)
	return out
}

// budget is Budget for an s longer than limit bytes. It says how many lines
// that tell of a failure are left out all the same, and has kept room for the
// line that tells the reader.
func budget(s string, limit int) (string, int) {
	f := newFit(s, limit)
	left := f.pick()
	f.rest()
	return f.String(), left
}

// fit is a long output of which some lines are kept.
type fit struct {
	lines       []string
	keep        []bool
	shortened   []bool // a line of which the end is missing
	limit, used int
	head, tail  int // the lines before head and from tail on are kept
}

// newFit keeps the beginning and the end of s, with room left in limit.
func newFit(s string, limit int) *fit {
	f := &fit{lines: strings.Split(s, "\n"), limit: limit, used: gapCost}
	f.keep, f.shortened = make([]bool, len(f.lines)), make([]bool, len(f.lines))
	// No one line may take the budget.
	most := max(limit/4, 80)
	for i, l := range f.lines {
		if len(l) > most {
			cut := strings.ToValidUTF8(l[:most-40], "")
			f.lines[i], f.shortened[i] = fmt.Sprintf("%s [... %d bytes omitted ...]", cut, len(l)-len(cut)), true
		}
	}
	for f.head < len(f.lines) && f.take(f.head, limit*30/100) {
		f.head++
	}
	f.tail = len(f.lines)
	f.back(limit * 75 / 100)
	return f
}

func (f *fit) take(i, room int) bool {
	if f.keep[i] || f.used+len(f.lines[i])+1 > room {
		return false
	}
	f.keep[i] = true
	f.used += len(f.lines[i]) + 1
	return true
}

func (f *fit) back(room int) {
	for f.tail > f.head && f.take(f.tail-1, room) {
		f.tail--
	}
}

// rest gives what is left to the end, where a run says how it finished.
func (f *fit) rest() { f.back(f.limit) }

// pick keeps the lines of the middle that matter most, and says how many that
// tell of a failure it could not.
func (f *fit) pick() int {
	var by [failing + 1][]int
	for i := f.head; i < f.tail; i++ {
		if w := weigh(f.lines[i]); w != plain {
			by[w] = append(by[w], i)
		}
	}
	if len(by[failing]) > 0 {
		f.used += leftCost
	}
	picks, left := 0, 0
	for w := failing; w > plain && left == 0; w-- {
		for _, i := range by[w] {
			gap := gapCost
			if i > 0 && f.keep[i-1] || i+1 < len(f.keep) && f.keep[i+1] {
				gap = 0 // next to a line that is kept: no gap more
			}
			if picks == maxPicks || !f.take(i, f.limit-gap) {
				left++
				continue
			}
			f.used += gap
			picks++
		}
		if w == failing && left > 0 {
			return left
		}
	}
	return 0
}

func (f *fit) String() string {
	var b strings.Builder
	for i := 0; i < len(f.lines); {
		n, hidden := 0, 0
		for i+n < len(f.lines) && !f.keep[i+n] {
			// A line standing for others counts as those.
			if m := omitted.FindStringSubmatch(f.lines[i+n]); m != nil {
				k, _ := strconv.Atoi(m[1])
				hidden += k - 1
			} else if f.lines[i+n] == skimStopped {
				hidden--
			}
			n++
		}
		if n > 0 {
			fmt.Fprintf(&b, "[... %d lines omitted ...]\n", n+hidden)
			i += n
			continue
		}
		b.WriteString(f.lines[i])
		b.WriteByte('\n')
		i++
	}
	return strings.TrimSuffix(b.String(), "\n")
}
