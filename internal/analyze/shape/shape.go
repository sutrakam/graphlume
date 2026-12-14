// Package shape compares what an HTTP handler sends with what its consumers
// read. It works on source text and nothing else: the handler's response
// fields come from the struct or object literal it writes, and a consumer's
// reads are the property accesses on the value its request call produced. Both
// sides are read lexically, so a result is a lead, never a proof, and a shape
// the text does not reveal is reported as unknown rather than guessed.
package shape

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// ResponseFields returns the top-level field names a handler body writes to
// its response, and false when the text does not reveal them. lookupType
// returns the source of a named type's declaration (for a Go struct) or "".
func ResponseFields(body string, lookupType func(name string) string) ([]string, bool) {
	// An object or map literal written inside the response call.
	if f := literalKeys(responseArg(body)); len(f) > 0 {
		return f, true
	}
	if t := responseType(body); t != "" && lookupType != nil {
		if src := lookupType(t); src != "" {
			if f := structFields(src); len(f) > 0 {
				return f, true
			}
		}
	}
	return nil, false
}

var respCall = regexp.MustCompile(`(?:\bEncode|\bJSON|\bIndentedJSON|\bjsonify|\bjson|\bsend|\bWriteJSON|\bwriteJSON|\brespondJSON|\bJsonResponse)\s*\(`)

// responseArg is the text of the arguments of the first response call.
func responseArg(body string) string {
	loc := respCall.FindStringIndex(body)
	if loc == nil {
		// a returned object literal: return { a, b } / return {"a": 1}
		if i := strings.Index(body, "return {"); i >= 0 {
			return body[i+len("return "):]
		}
		return ""
	}
	return balanced(body[loc[1]-1:], '(', ')')
}

// balanced returns s from its opening bracket to the matching close.
func balanced(s string, open, closeb byte) string {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case open:
			depth++
		case closeb:
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}

var (
	litType   = regexp.MustCompile(`&?([A-Za-z_][\w.]*)\{`)
	varDecl   = regexp.MustCompile(`(?:var\s+(\w+)\s+\*?([A-Z]\w*)|(\w+)\s*:=\s*&?([A-Z]\w*)\{)`)
	argIdent  = regexp.MustCompile(`^\(\s*(?:\d+\s*,\s*|http\.Status\w+\s*,\s*)?&?(\w+)\s*\)$`)
	mapLitHdr = regexp.MustCompile(`^(?:map\[string\][\w.]+|gin\.H|fiber\.Map|echo\.Map|H)$`)
)

// responseType names the struct type the response call writes, found as a
// literal in the call or through the variable the call is given.
func responseType(body string) string {
	arg := responseArg(body)
	if arg == "" {
		return ""
	}
	if m := litType.FindStringSubmatch(arg); m != nil && !mapLitHdr.MatchString(m[1]) {
		return lastSeg(m[1])
	}
	if m := argIdent.FindStringSubmatch(strings.TrimSpace(arg)); m != nil {
		for _, d := range varDecl.FindAllStringSubmatch(body, -1) {
			if d[1] == m[1] {
				return d[2]
			}
			if d[3] == m[1] {
				return d[4]
			}
		}
	}
	return ""
}

func lastSeg(s string) string {
	if i := strings.LastIndex(s, "."); i >= 0 {
		return s[i+1:]
	}
	return s
}

// structFields parses a Go struct declaration and returns its JSON field
// names: the tag name, else the Go name. A field tagged "-" is left out.
func structFields(src string) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", "package p\n"+src, 0)
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, sp := range gd.Specs {
			ts, ok := sp.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, fld := range st.Fields.List {
				name := ""
				if len(fld.Names) > 0 {
					name = fld.Names[0].Name
					if !ast.IsExported(name) {
						continue
					}
				}
				if fld.Tag != nil {
					tag := reflect.StructTag(strings.Trim(fld.Tag.Value, "`")).Get("json")
					tn := strings.Split(tag, ",")[0]
					if tn == "-" {
						continue
					}
					if tn != "" {
						name = tn
					}
				}
				if name != "" {
					out = append(out, name)
				}
			}
		}
	}
	return out
}

var (
	quotedKey = regexp.MustCompile(`^["'` + "`" + `]([\w\-$]+)["'` + "`" + `]\s*:`)
	bareKey   = regexp.MustCompile(`^([A-Za-z_$][\w$]*)\s*(?::|,|\}|$)`)
	kwKey     = regexp.MustCompile(`(?:^|[(,])\s*([A-Za-z_]\w*)\s*=`)
)

// literalKeys returns the top-level keys of the first object, map or keyword
// literal in s: {"a": 1}, { a, b: 2 }, gin.H{"a": x}, jsonify(a=1).
func literalKeys(s string) []string {
	i := strings.IndexByte(s, '{')
	if i < 0 {
		// keyword arguments: jsonify(a=1, b=2)
		if strings.HasPrefix(s, "(") {
			var out []string
			for _, m := range kwKey.FindAllStringSubmatch(balanced(s, '(', ')'), -1) {
				out = append(out, m[1])
			}
			return out
		}
		return nil
	}
	lit := balanced(s[i:], '{', '}')
	inner := lit[1:]
	inner = strings.TrimSuffix(inner, "}")
	var out []string
	for _, part := range splitTop(inner) {
		part = strings.TrimSpace(part)
		if part == "" || strings.HasPrefix(part, "...") || strings.HasPrefix(part, "**") {
			continue
		}
		if m := quotedKey.FindStringSubmatch(part); m != nil {
			out = append(out, m[1])
		} else if m := bareKey.FindStringSubmatch(part); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// splitTop splits at commas that are outside brackets and strings.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{' || c == '(' || c == '[':
			depth++
		case c == '}' || c == ')' || c == ']':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// Read is one property a consumer reads off the response.
type Read struct {
	Name string
	Line int // 1-based line in the consumer's file
}

var (
	assignRe   = regexp.MustCompile(`(?:(?:const|let|var)\s+)?(\w+)\s*(?::=|=)\s*(?:await\s+)?`)
	destructRe = regexp.MustCompile(`(?:const|let|var)\s*\{([^}]*)\}\s*=\s*(?:await\s+)?(\w+)`)
	thenRe     = regexp.MustCompile(`\.then\(\s*\(?\s*(\w+)`)
	decodeRe   = regexp.MustCompile(`(?:Decode|Unmarshal)\([^)]*&(\w+)\)`)
	jsonRe     = regexp.MustCompile(`(\w+)\s*(?::=|=)\s*(?:await\s+)?(\w+)\.json\(\)`)
	stop       = regexp.MustCompile(`^(?:func |function |def |class |export |async function )`)
)

// ignored are the properties of a response object itself, not of its body.
var ignored = map[string]bool{
	"json": true, "then": true, "catch": true, "finally": true, "ok": true, "status": true,
	"statusText": true, "headers": true, "length": true, "map": true, "forEach": true,
	"filter": true, "text": true, "body": true, "Body": true, "Close": true, "StatusCode": true,
	"Header": true, "Status": true, "get": true, "items": true, "keys": true, "values": true,
	"push": true, "slice": true, "join": true, "includes": true, "find": true, "reduce": true,
}

// readReCap bounds readRes: past it a new name's pattern is compiled and
// used but not kept, so a repository of unusual names cannot grow the cache
// without limit.
const readReCap = 1024

var (
	readReMu sync.Mutex
	readRes  = map[string]*regexp.Regexp{}
)

// readRe is the pattern that finds the properties read off variable v:
// `v.name`, `v?.name` and `v["name"]`. Variable names repeat from file to
// file (res, data, response), so each is compiled once per process, not once
// per call of Reads. A *regexp.Regexp is safe for concurrent use.
func readRe(v string) *regexp.Regexp {
	readReMu.Lock()
	re, ok := readRes[v]
	readReMu.Unlock()
	if ok {
		return re
	}
	q := regexp.QuoteMeta(v)
	re = regexp.MustCompile(`\b` + q + `(?:\?)?\.(\w+)|\b` + q + `\[["'](\w+)["']\]`)
	readReMu.Lock()
	if len(readRes) < readReCap {
		readRes[v] = re
	}
	readReMu.Unlock()
	return re
}

// Reads returns the properties read off the value produced by the request
// call on line callLine (1-based) of text, within the code that follows it.
// The value is the variable the call is assigned to, a destructuring of it, a
// .then parameter, or what a Decode or .json() of it fills.
func Reads(text string, callLine int) []Read {
	lines := strings.Split(text, "\n")
	if callLine < 1 || callLine > len(lines) {
		return nil
	}
	end := min(callLine+30, len(lines))
	for i := callLine; i < end; i++ { // lines after the call, until the next declaration
		if stop.MatchString(lines[i]) {
			end = i
			break
		}
	}
	window := lines[callLine-1 : end]

	vars := map[string]bool{}
	var out []Read
	for i, ln := range window {
		if i < 4 { // the call's own statement
			if i == 0 {
				if m := assignRe.FindStringSubmatch(ln); m != nil {
					vars[m[1]] = true
				}
			}
			for _, m := range thenRe.FindAllStringSubmatch(ln, -1) {
				vars[m[1]] = true
			}
		}
		for _, m := range decodeRe.FindAllStringSubmatch(ln, -1) {
			vars[m[1]] = true
		}
		for _, m := range jsonRe.FindAllStringSubmatch(ln, -1) {
			if vars[m[2]] {
				vars[m[1]] = true
			}
		}
		if m := destructRe.FindStringSubmatch(ln); m != nil && (vars[m[2]] || i == 0) {
			for _, f := range strings.Split(m[1], ",") {
				f = strings.TrimSpace(strings.SplitN(f, ":", 2)[0])
				f = strings.TrimSpace(strings.SplitN(f, "=", 2)[0])
				if f != "" && !strings.HasPrefix(f, "...") {
					out = append(out, Read{f, callLine + i})
				}
			}
		}
	}
	for v := range vars {
		re := readRe(v)
		for i, ln := range window {
			for _, m := range re.FindAllStringSubmatch(ln, -1) {
				name := m[1]
				if name == "" {
					name = m[2]
				}
				if name == "" || ignored[name] {
					continue
				}
				out = append(out, Read{name, callLine + i})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Name < out[j].Name
	})
	return dedupe(out)
}

func dedupe(rs []Read) []Read {
	seen := map[string]bool{}
	var out []Read
	for _, r := range rs {
		if seen[r.Name] {
			continue
		}
		seen[r.Name] = true
		out = append(out, r)
	}
	return out
}

// Mismatch is a read that no response field answers.
type Mismatch struct {
	Read
	// Renamed is the response field the read most likely meant, or "".
	Renamed string
}

// Compare returns the reads that match no response field. foldCase compares
// without regard to case or underscores (a Go consumer reading a struct field
// whose tag the text does not show).
func Compare(fields []string, reads []Read, foldCase bool) []Mismatch {
	have := map[string]bool{}
	for _, f := range fields {
		have[key(f, foldCase)] = true
	}
	used := map[string]bool{}
	for _, r := range reads {
		used[key(r.Name, foldCase)] = true
	}
	var out []Mismatch
	for _, r := range reads {
		if have[key(r.Name, foldCase)] {
			continue
		}
		m := Mismatch{Read: r}
		best := 3
		for _, f := range fields {
			if used[key(f, foldCase)] {
				continue
			}
			d := 0
			if norm(f) != norm(r.Name) {
				d = lev(norm(f), norm(r.Name))
				if d == 0 {
					d = 1
				}
			}
			if d < best && d <= max(1, len(norm(r.Name))/3) {
				best, m.Renamed = d, f
			}
		}
		out = append(out, m)
	}
	return out
}

func key(s string, fold bool) string {
	if fold {
		return norm(s)
	}
	return s
}

func norm(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", "")) }

func lev(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev = cur
	}
	return prev[len(b)]
}
