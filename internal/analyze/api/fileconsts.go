package api

import (
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// # Path constants declared in another file
//
// `r.Get(paths.Users, h)`, `@GetMapping(Urls.USERS)` and `app.use(API, r)`
// name a constant another file declares. Extract sees one file, so the part
// is unread there. The pass that sees the whole run finds the declaration
// (pipeline/routeconsts.go), and reads the file again with the name replaced
// by its value: every reader then sees the literal it already understands.

// FileConsts is the string constants of one file as other files see them.
type FileConsts struct {
	// Package is the package a Java or Kotlin file declares.
	Package string
	// Imports maps the name a file uses to what it imports: the import path
	// for Go, the dotted name for Java and Kotlin, "a/b/NAME" for Rust.
	Imports map[string]string
	// Wildcards are the packages and types imported with .*.
	Wildcards []string

	lang  scanLang
	exprs map[string]string
	bad   map[string]bool
	// top holds the names declared outside any type.
	top map[string]bool
	// vals are constants already read, for the languages whose strings
	// evalPath does not read.
	vals map[string]string
}

var (
	jvmPackage  = relazy.New(`(?m)^\s*package\s+([\w.]+)`)
	jvmImport   = relazy.New(`(?m)^\s*import\s+(?:static\s+)?([\w.]+?)(\.\*)?(?:\s+as\s+(\w+))?\s*;?\s*$`)
	goTopConst  = relazy.New(`(?m)^const[ \t]+(\w+)(?:[ \t]+\w+)?[ \t]*=[ \t]*([^\n;]+)`)
	goTopOpen   = relazy.New(`(?m)^const[ \t]*\(`)
	phpConst    = relazy.New(`(?m)(?:^|[{;])\s*(?:(?:public|protected|private|final)\s+)*const\s+(?:string\s+)?(\w+)\s*=\s*('[^'\\]*'|"[^"\\$]*")\s*;`)
	phpTypeDecl = relazy.New(`(?m)^\s*(?:(?:abstract|final|readonly)\s+)*(?:class|interface|enum|trait)\s+(\w+)`)
	swiftConst  = relazy.New(`(?m)^(\s*)(?:(?:public|internal|private|fileprivate)\s+)?(static\s+)?let\s+(\w+)\s*(?::\s*String\s*)?=\s*("[^"\\]*")\s*$`)
	swiftType   = relazy.New(`(?m)^\s*(?:(?:public|internal|private|fileprivate|final)\s+)*(?:enum|struct|class|extension)\s+(\w+)`)
	pyClassHead = relazy.New(`^class\s+(\w+)\s*(?:\(([^)]*)\))?\s*:`)
	pyClassStr  = relazy.New(`^\s+([A-Z][A-Z0-9_]*)\s*(?::\s*(?:str|Final(?:\[str\])?)\s*)?=\s*(.+)$`)
)

// ReadFileConsts reads the constants a file declares for others to use.
func ReadFileConsts(file, src string) *FileConsts {
	f := &FileConsts{Imports: map[string]string{}, exprs: map[string]string{}, bad: map[string]bool{}, top: map[string]bool{}, vals: map[string]string{}}
	set := func(name, val string) {
		if old, seen := f.vals[name]; seen && old != val {
			f.bad[name] = true
		}
		f.vals[name] = val
	}
	switch path.Ext(file) {
	case ".go":
		f.readGo(src)
	case ".java", ".kt", ".kts":
		f.lang = scanJava
		if path.Ext(file) != ".java" {
			f.lang = scanKotlin
		}
		v := newCodeView(src, f.lang)
		if m := jvmPackage.FindStringSubmatch(v.code); m != nil {
			f.Package = m[1]
		}
		for _, m := range jvmImport.FindAllStringSubmatch(v.code, -1) {
			switch {
			case m[2] != "":
				f.Wildcards = append(f.Wildcards, m[1])
			case m[3] != "":
				f.Imports[m[3]] = m[1]
			default:
				f.Imports[m[1][strings.LastIndex(m[1], ".")+1:]] = m[1]
			}
		}
		f.take(readConsts(v))
	case ".rs":
		f.lang = scanRust
		v := newCodeView(src, scanRust)
		for name, segs := range rustUses(v.code) {
			f.Imports[name] = strings.Join(segs, "/")
		}
		f.take(readConsts(v))
	case ".py":
		code := pyCodeLines(strings.Split(src, "\n"))
		for name, val := range pyStringConsts(code) {
			set(name, val)
		}
		// Class attributes are read as constants, but not those of a settings
		// class: the environment replaces its defaults.
		class := ""
		for _, l := range code {
			if m := pyClassHead.FindStringSubmatch(l); m != nil {
				if class = m[1]; strings.Contains(m[2], "Settings") {
					class = ""
				}
				continue
			}
			if l != "" && l[0] != ' ' && l[0] != '\t' {
				class = ""
			}
			if m := pyClassStr.FindStringSubmatch(l); m != nil && class != "" {
				if val, ok := pyStringLiteral(m[2]); ok {
					set(class+"."+m[1], val)
				} else {
					f.bad[class+"."+m[1]] = true
				}
			}
		}
	case ".php":
		classes := phpTypeDecl.FindAllStringSubmatchIndex(src, -1)
		if len(classes) != 1 {
			break
		}
		class := src[classes[0][2]:classes[0][3]]
		for _, m := range phpConst.FindAllStringSubmatch(src, -1) {
			set(class+"."+m[1], m[2][1:len(m[2])-1])
		}
	case ".swift":
		types := swiftType.FindAllStringSubmatchIndex(src, -1)
		for _, m := range swiftConst.FindAllStringSubmatchIndex(src, -1) {
			name, val := src[m[6]:m[7]], src[m[8]+1:m[9]-1]
			switch {
			case m[3] == m[2]:
				set(name, val)
			case m[4] >= 0:
				k := sort.Search(len(types), func(i int) bool { return types[i][0] > m[0] })
				if k > 0 {
					set(src[types[k-1][2]:types[k-1][3]]+"."+name, val)
				}
			}
		}
	}
	return f
}

// take keeps a constant set. A name every declaration of which is inside a
// type is not one of the file's own.
func (f *FileConsts) take(c *constSet) {
	f.exprs, f.bad = c.exprs, c.bad
	inType := map[string]bool{}
	for name := range c.exprs {
		if i := strings.LastIndex(name, "."); i >= 0 {
			inType[name[i+1:]] = true
		}
	}
	for name := range c.exprs {
		if !strings.Contains(name, ".") && !inType[name] {
			f.top[name] = true
		}
	}
}

// readGo reads a Go file's imports and package-level constants.
func (f *FileConsts) readGo(src string) {
	f.lang = scanGo
	v := newCodeView(src, scanGo)
	v.build()
	set := func(m []int, from int) {
		name := v.code[from+m[2] : from+m[3]]
		start := from + m[4]
		expr := v.text(start, start+len(strings.TrimRight(v.code[start:from+m[5]], " \t\r\n,")))
		if old, seen := f.exprs[name]; seen && old != expr {
			f.bad[name] = true
		}
		f.exprs[name], f.top[name] = expr, true
	}
	for _, m := range goTopConst.FindAllStringSubmatchIndex(v.code, -1) {
		set(m, 0)
	}
	for _, m := range goTopOpen.FindAllStringIndex(v.code, -1) {
		if end, ok := v.pair[m[1]-1]; ok {
			for _, c := range goConstLine.FindAllStringSubmatchIndex(v.code[m[1]:end], -1) {
				set(c, m[1])
			}
		}
	}
	inImports := false
	for _, l := range strings.Split(src, "\n") {
		l = strings.TrimSpace(l)
		var m []string
		switch {
		case l == "import (":
			inImports = true
		case strings.HasPrefix(l, "func "), strings.HasPrefix(l, "type "):
			return
		case inImports && l == ")":
			inImports = false
		case inImports:
			m = goImportLine.FindStringSubmatch(l)
		default:
			m = goImportOne.FindStringSubmatch(l)
		}
		if m != nil {
			f.Imports[importName(m[1], m[2])] = m[2]
		}
	}
}

// Declares reports whether the file declares a constant, readable or not.
// A bare name is one declared outside any type.
func (f *FileConsts) Declares(name string) bool {
	if f.bad[name] {
		return true
	}
	if _, ok := f.vals[name]; ok {
		return true
	}
	_, ok := f.exprs[name]
	return ok && (strings.Contains(name, ".") || f.top[name])
}

// Value is a constant's string. outer gives the value of a name the file
// does not declare itself.
func (f *FileConsts) Value(name string, outer func(string) (string, bool)) (string, bool) {
	return f.value(name, outer, 0)
}

func (f *FileConsts) value(name string, outer func(string) (string, bool), depth int) (string, bool) {
	if f.bad[name] || depth > 8 {
		return "", false
	}
	if v, ok := f.vals[name]; ok {
		return v, true
	}
	expr, ok := f.exprs[name]
	if !ok {
		return "", false
	}
	p := evalPath(expr, f.lang, func(n string) (string, bool) {
		n = strings.ReplaceAll(n, "::", ".")
		if _, own := f.exprs[n]; own {
			return f.value(n, outer, depth+1)
		}
		return outer(n)
	})
	return p.val, p.full
}

// fillLang is how one language writes names in its strings.
type fillLang struct {
	scan scanLang
	// inText finds a name written inside a string, as group 1.
	inText *relazy.Regexp
	quote  func(string) string
}

var (
	fillDollar = relazy.New(`\$\{\s*([A-Za-z_][\w.]*)\s*\}|\$([A-Za-z_]\w*)`)
	fillJS     = relazy.New(`\$\{\s*([A-Za-z_$][\w$.]*)\s*\}`)
	fillPython = relazy.New(`\{([A-Za-z_][\w.]*)\}`)
	fillSwift  = relazy.New(`\\\(([A-Za-z_][\w.]*)\)`)
	fillName   = relazy.New(`[A-Za-z_$][\w$]*(?:(?:\.|::)[A-Za-z_$][\w$]*)*`)
)

func fillLangOf(file string) (fillLang, bool) {
	double := func(s string) string { return `"` + s + `"` }
	single := func(s string) string { return "'" + s + "'" }
	switch path.Ext(file) {
	case ".go":
		return fillLang{scanGo, nil, double}, true
	case ".java":
		return fillLang{scanJava, nil, double}, true
	case ".kt", ".kts":
		return fillLang{scanKotlin, fillDollar, double}, true
	case ".rs":
		return fillLang{scanRust, nil, double}, true
	case ".py":
		return fillLang{scanJS, fillPython, double}, true
	case ".php":
		return fillLang{scanJS, nil, single}, true
	case ".swift":
		return fillLang{scanJava, fillSwift, double}, true
	}
	if languageOf(file) == "js" {
		return fillLang{scanJS, fillJS, single}, true
	}
	return fillLang{}, false
}

// FillConsts replaces the names of a file that value knows by their value: a
// string literal in code, the text itself inside a string that interpolates
// it. Lines keep their numbers. A name the file declares or assigns is its
// own and is left alone, whatever another file calls by it.
func FillConsts(file, src string, value func(string) (string, bool)) string {
	fl, ok := fillLangOf(file)
	if !ok {
		return src
	}
	var code string
	if path.Ext(file) == ".py" {
		code = maskPython(src)
	} else {
		code = maskSource(src, fl.scan)
	}
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	known := map[string]*string{}
	lookup := func(name string) (string, bool) {
		if v, seen := known[name]; seen {
			if v == nil {
				return "", false
			}
			return *v, true
		}
		known[name] = nil
		v, ok := value(name)
		// A value that would end the literal it is put in is left out.
		if !ok || len(v) > maxPathExpr || strings.ContainsAny(v, "'\"\\\n`$") || declaresName(code, name) {
			return "", false
		}
		known[name] = &v
		return v, true
	}
	if fl.inText != nil {
		for _, m := range fl.inText.FindAllStringSubmatchIndex(src, -1) {
			g := 2
			if m[2] < 0 {
				g = 4
			}
			if code[m[g]] != ' ' {
				continue // not inside a string
			}
			if v, ok := lookup(src[m[g]:m[g+1]]); ok {
				edits = append(edits, edit{m[0], m[1], v})
			}
		}
	}
	for _, m := range fillName.FindAllStringIndex(code, -1) {
		if m[0] > 0 && (code[m[0]-1] == '.' || code[m[0]-1] == ':' && m[0] > 1 && code[m[0]-2] == ':' || isIdentByte(code[m[0]-1])) {
			continue
		}
		rest := strings.TrimLeft(code[m[1]:min(len(code), m[1]+80)], " \t")
		if rest != "" && (rest[0] == '(' || rest[0] == '.' || rest[0] == ':' && !strings.HasPrefix(rest, "::") && fl.scan == scanJS) {
			continue // a call, a longer chain, an object's key
		}
		if importLine(code, m[0]) {
			continue
		}
		if v, ok := lookup(code[m[0]:m[1]]); ok {
			edits = append(edits, edit{m[0], m[1], fl.quote(v)})
		}
	}
	if len(edits) == 0 {
		return src
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].from < edits[j].from })
	var b strings.Builder
	at := 0
	for _, e := range edits {
		if e.from < at {
			continue
		}
		b.WriteString(src[at:e.from])
		b.WriteString(e.text)
		at = e.to
	}
	b.WriteString(src[at:])
	return b.String()
}

var importHead = relazy.New(`^\s*(?:import|from|use|pub use|export\s*\{|package)\b`)

// importLine reports whether an offset is on a line that imports: a name
// there is what the file calls the constant by.
func importLine(code string, at int) bool {
	from := strings.LastIndexByte(code[:at], '\n') + 1
	return importHead.MatchString(code[from:at])
}

// declaresName reports whether masked code binds a bare name: assigns it,
// declares it, or takes it as a parameter with a type.
func declaresName(code, name string) bool {
	if strings.ContainsAny(name, ".:") {
		return false
	}
	for at := 0; ; {
		i := strings.Index(code[at:], name)
		if i < 0 {
			return false
		}
		from, to := at+i, at+i+len(name)
		at = to
		if from > 0 && (isIdentByte(code[from-1]) || code[from-1] == '.') || to < len(code) && isIdentByte(code[to]) || importLine(code, from) {
			continue
		}
		rest := strings.TrimLeft(code[to:min(len(code), to+80)], " \t")
		if strings.HasPrefix(rest, ":=") || strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==") && !strings.HasPrefix(rest, "=>") {
			// `const { API } = require('./paths')` binds what another file
			// gives, and has a brace between.
			return true
		}
		j := from
		for j > 0 && (code[j-1] == ' ' || code[j-1] == '\t') {
			j--
		}
		k := j
		for k > 0 && isIdentByte(code[k-1]) {
			k--
		}
		switch word := code[k:j]; word {
		case "", "return", "in", "of", "case", "await", "else", "yield", "not", "and", "or", "if", "is", "to":
		default:
			return true // `String NAME`, `const NAME`, `for NAME`
		}
		// `func f(name string)`: a name followed by its type.
		if rest != "" && to < len(code) && code[to] == ' ' && isIdentByte(rest[0]) {
			w, _, _ := strings.Cut(rest, " ")
			switch w {
			case "if", "else", "in", "is", "and", "or", "for", "as", "not":
			default:
				return true
			}
		}
	}
}

// maskPython blanks the strings and comments of Python source, keeping every
// offset.
func maskPython(src string) string {
	b := []byte(src)
	for i := 0; i < len(b); {
		c := src[i]
		switch {
		case c == '#':
			for i < len(b) && src[i] != '\n' {
				b[i] = ' '
				i++
			}
		case c == '"' || c == '\'':
			end := string(c)
			if strings.HasPrefix(src[i:], strings.Repeat(end, 3)) {
				end = strings.Repeat(end, 3)
			}
			j := i + len(end)
			for j < len(b) && !strings.HasPrefix(src[j:], end) {
				if len(end) == 1 && src[j] == '\n' {
					break
				}
				if src[j] == '\\' && j+1 < len(b) && src[j+1] != '\n' {
					b[j] = ' '
					j++
				}
				if src[j] != '\n' {
					b[j] = ' '
				}
				j++
			}
			i = min(len(b), j+len(end))
		default:
			i++
		}
	}
	return string(b)
}

// Values is the constants the file gives as plain strings.
func (f *FileConsts) Values() map[string]string {
	out := map[string]string{}
	for name, v := range f.vals {
		if !f.bad[name] {
			out[name] = v
		}
	}
	return out
}

// PythonImports is the names a Python file's imports bind.
func PythonImports(src []byte) map[string]PyImport {
	return pythonImports(pyCodeLines(strings.Split(string(src), "\n")))
}
