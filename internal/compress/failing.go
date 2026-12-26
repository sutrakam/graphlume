package compress

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// How much a line of output matters when there is no room for all of them.
const (
	plain   = iota
	warning // a warning, or a deprecation
	telling // a word that often stands near a failure: "expected", "invalid"
	failing // a line that reports a failure
)

// sign is something in a line that says how much it matters. hint is a part of
// it in lower case, looked for first because that is far cheaper than a
// pattern; with no pattern the hint is the whole of it.
type sign struct {
	hint   string
	weight int
	re     *relazy.Regexp
}

// signs of a failure ask for the form a report has ("error:", "error in",
// "3 errors") and not for the bare word, so that a line of code returning an
// error is not taken for a program's failure.
var signs = func() []sign {
	unable := relazy.New(`(?i)(?:^|[:>\]])\s*(?:cannot|can't|could not|couldn't|unable to)\b|` +
		`\bcannot (?:find|open|read|write|access|resolve|load|connect|use|allocate|create|assign)\b`)
	out := []sign{
		{"not ok", failing, relazy.New(`^\s*not ok\b`)},
		{"error", failing, relazy.New(`\bERROR\b|\b[A-Za-z]\w*Error(?::|\)|\s+(?:at|in)\s|\s*$)|(?i:\berrors?(?:\s+[\w'"(\[<]|\s*[:!\[]|\s*$))`)},
		{"exception", failing, relazy.New(`\b[A-Za-z]\w*Exception(?::|\)|\s+(?:at|in)\s|\s*$)|(?i:\bexception(?::|\s+in\s+thread\b)|\b(?:unhandled|uncaught)\s+exception\b)`)},
		{"fail", failing, relazy.New(`\bFAIL(?:ED|URES?|ING)?\b|(?i:\bfailed\b|\bfailures?:|\bfail(?:s|ures?|ing)?\b\s*[:=]?\s*[1-9]|\b[1-9]\d*\s+(?:\w+\s+)?fail(?:s|ures?|ing)\b)`)},
		{"fatal", failing, relazy.New(`\bFATAL\b|(?i:\bfatal(?::|\s+\w))`)},
		{"panic", failing, relazy.New(`\bPANIC\b|(?i:\bpanic(?:ked\b|:))`)},
		{"conflict", failing, relazy.New(`\bCONFLICT\b`)},
		{"critical", failing, relazy.New(`\bCRITICAL\b`)},
		{"problem", failing, relazy.New(`(?i)\b[1-9]\d*\s+problems?\b`)},
		{"cannot", failing, unable}, {"can't", failing, unable}, {"could", failing, unable}, {"unable", failing, unable},
		{"not found", failing, relazy.New(`(?i)\bnot found (?:for|in)\b|:\s+not found\s*$`)},
		{"is not ", failing, relazy.New(`(?i)\bis not (?:defined|recognized)\b`)},
		{"undefined", failing, relazy.New(`(?i)\bundefined(?::|\s+(?:reference|symbol|method|local|variable|function)\b)`)},
		{"unresolved", failing, relazy.New(`(?i)\bunresolved (?:external|import|reference|symbol)`)},
		{"assertion", failing, relazy.New(`(?i)\bassertion\b`)},
		// With a % it is the line of a test's code that prints it.
		{"want", failing, relazy.New(`(?i)\bgot\b[^%]*\bwant(?:ed)?\b|\bwant(?:ed)?\b[^%]*\bgot\b`)},
	}
	for _, h := range []string{"npm err!", "permission denied", "access denied", "access is denied", "not permitted", "command not found",
		"no such file", "connection refused", "connection reset", "timed out", "out of memory", "no space left", "core dumped",
		"segmentation fault", "segfault", "bus error", "illegal instruction", "stack overflow", "traceback (",
		"eacces", "eperm:", "enoent", "enospc", "emfile", "eaddrinuse", "econnrefused", "econnreset", "enotfound", "etimedout", "eresolve", "elifecycle"} {
		out = append(out, sign{hint: h, weight: failing})
	}
	// Parts of words seen beside failures, and elsewhere.
	for _, h := range []string{"error", "fail", "panic", "fatal", "exception", "undefined", "cannot", "assert", "expected", "received", "traceback",
		"denied", "refused", "rejected", "aborted", "killed", "crash", "timeout", "invalid", "missing", "mismatch", "conflict", "not found",
		"unable to", "could not", "dropped", "violat"} {
		out = append(out, sign{hint: h, weight: telling})
	}
	return append(out, sign{hint: "warn", weight: warning}, sign{hint: "deprecat", weight: warning})
}()

// starts is the signs by the first byte of their hint.
var starts = func() (at [256][]int) {
	for i, s := range signs {
		at[s.hint[0]] = append(at[s.hint[0]], i)
	}
	return at
}()

// none is a count of no failures, which reports that there are none.
var none = relazy.New(`(?i)\b(?:no|zero|without(?: any)?)\s+(?:errors?|fail(?:ed|ures?|ing)|problems?|warnings?|exceptions?|conflicts?)\b|` +
	`(?:^|[^\w.])0\s+(?:errors?|failures?|problems?|warnings?|exceptions?|conflicts?|fatal)\b(?:\(s\))?|` +
	`(?:^|[^\w.\s])\s*0\s+(?:tests?\s+)?fail(?:ed|ing|s)?\b|` +
	`\b(?:errors?|fail(?:ed|ures?|s|ing)?|problems?|warnings?|exceptions?|conflicts?)(?:\(s\))?(?:=0\b|\s*:?\s*0\s*(?:\.?\s*$|[,;)|\]]))`)

// Failing reports a line that tells of a failure: a failed test, an error, a
// crash. A count of none ("0 errors") and a file named after errors do not.
func Failing(line string) bool { return weigh(line) == failing }

// weigh says how much a line matters.
func weigh(l string) int {
	if t := strings.TrimLeft(l, " \t"); t != "" && t[0] >= 0x80 {
		for _, mark := range []string{"✕", "✗", "✘", "✖", "×", "❌", "●"} {
			if strings.HasPrefix(t, mark) {
				return failing
			}
		}
	}
	if len(l) > 1 && l[0] == 'E' && (l[1] == ' ' || l[1] == '\t') {
		return failing // pytest's explanation of a failure
	}
	low := strings.ToLower(l)
	if heaviest("", low) == plain {
		return plain // most lines, after one look
	}
	l = dropNames(l)
	if strings.Contains(l, "0") || strings.Contains(low, "no ") || strings.Contains(low, "zero") || strings.Contains(low, "without") {
		l = none.ReplaceAllString(l, " ")
	}
	return heaviest(l, strings.ToLower(l))
}

// heaviest is the weight of the weightiest sign in l, which low is in lower
// case. With no l, the hints alone are looked for.
func heaviest(l, low string) int {
	best := plain
	for i := range len(low) {
		for _, k := range starts[low[i]] {
			s := &signs[k]
			if s.weight > best && strings.HasPrefix(low[i:], s.hint) && (l == "" || s.re == nil || s.re.MatchString(l)) {
				if best = s.weight; best == failing || l == "" {
					return best
				}
			}
		}
	}
	return best
}

// dropNames is l without the paths and file names in it: a file called after
// errors ("error_test.go", "pkg/errors") is not one.
func dropNames(l string) string {
	if !strings.ContainsAny(l, `./\`) {
		return l
	}
	inName := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(`_.@~+-/\`, c) >= 0
	}
	var b strings.Builder
	for i := 0; i < len(l); {
		end := i
		for end < len(l) && inName(l[end]) {
			end++
		}
		if end == i {
			b.WriteByte(l[i])
			i++
			continue
		}
		if !isName(l[i:end]) {
			b.WriteString(l[i:end])
		}
		i = end
	}
	return b.String()
}

// isName reports a path, or a name with a short lower-case extension.
func isName(w string) bool {
	if len(w) > 1 && strings.ContainsAny(w, `/\`) {
		return true
	}
	i := strings.LastIndexByte(w, '.')
	if i <= 0 || i == len(w)-1 {
		return false
	}
	ext := w[i+1:]
	for j := range len(ext) {
		if c := ext[j]; (c < 'a' || c > 'z') && (j == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return len(ext) <= 4 || ext == "swift" || ext == "scala"
}
