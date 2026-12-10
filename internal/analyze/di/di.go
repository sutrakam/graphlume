// Package di finds dependency-injection wiring and annotation-generated members
// in Java source that uses Spring and Lombok.
//
// Three kinds of fact are reported, all at medium confidence because the text
// is read without a type checker:
//
//   - INJECTS: a Spring bean class receives another type through an
//     @Autowired or @Inject field, a constructor, or the parameters of a
//     @Bean factory method.
//   - ADVISED_BY: a type named in a Spring AOP pointcut (@Around, @Before, ...)
//     is advised by the aspect method that carries the annotation.
//   - Synthetic members: Lombok @Data, @Getter, @Setter, @Builder and @Value
//     create methods that are not in the source; they are reported so a call to
//     getName() has something to land on.
//
// Only a pointcut or injection point that names a concrete type is reported;
// wildcards and types read from a variable are omitted rather than guessed.
package di

import (
	"regexp"
	"sort"
	"strings"
)

// Edge kinds.
const (
	Injects    = "INJECTS"
	AdvisedBy  = "ADVISED_BY"
	Medium     = "medium"
	maxLineLen = 4096
)

// Edge is one relationship found in a file. From and To are simple type names;
// for ADVISED_BY, To is "Aspect.method".
type Edge struct {
	Kind       string
	From       string
	To         string
	File       string
	Line       int // 1-based
	Confidence string
}

// Member is a method a Lombok annotation generates.
type Member struct {
	Owner      string
	Name       string
	Static     bool
	File       string
	Line       int // 1-based line of the annotation or field that causes it
	Confidence string
}

// Result is everything Detect finds in one file.
type Result struct {
	Edges   []Edge
	Members []Member
}

var (
	classRe  = regexp.MustCompile(`\b(?:class|record|enum)\s+([A-Z]\w*)`)
	annoRe   = regexp.MustCompile(`@([A-Za-z]\w*)(?:\s*\(([^)]*)\))?`)
	fieldRe  = regexp.MustCompile(`^\s*(?:(?:private|protected|public|static|final|transient)\s+)*([A-Za-z][\w.]*(?:<[^>]*>)?(?:\[\])?)\s+([a-z_]\w*)\s*(?:=[^;]*)?;`)
	methodRe = regexp.MustCompile(`^\s*(?:(?:public|protected|private|static|final|abstract|synchronized)\s+)*(?:<[^>]*>\s*)?([A-Za-z][\w.]*(?:<[^>]*>)?)\s+([a-z_]\w*)\s*\(([^)]*)\)`)
	ctorRe   = regexp.MustCompile(`^\s*(?:(?:public|protected|private)\s+)?([A-Z]\w*)\s*\(([^)]*)\)\s*(?:throws [\w., ]+)?\s*\{`)
	execRe   = regexp.MustCompile(`(?:execution|within)\(\s*(?:[\w.*]+\s+)*?((?:[a-z]\w*\.)*)([A-Z]\w*)(?:\.[\w*]+)?`)
)

var notType = map[string]bool{"return": true, "throw": true, "new": true, "import": true, "package": true}

var beanStereotypes = map[string]bool{
	"Component": true, "Service": true, "Repository": true, "Controller": true,
	"RestController": true, "Configuration": true, "ControllerAdvice": true,
	"RestControllerAdvice": true,
}

var adviceAnnos = map[string]bool{
	"Around": true, "Before": true, "After": true, "AfterReturning": true, "AfterThrowing": true,
}

var lombokClassAnnos = map[string]bool{
	"Data": true, "Getter": true, "Setter": true, "Builder": true, "Value": true,
}

type field struct {
	name, typ string
	static    bool
	final     bool
	line      int
	getter    bool
	setter    bool
}

type class struct {
	name     string
	depth    int // brace depth of the class body
	annos    map[string]bool
	line     int
	fields   []field
	ctors    []ctor
	injectCT bool
}

type ctor struct {
	params []string
	line   int
	inject bool
}

// Detect scans one source file. path is recorded in each result and used only
// as a label. Anything that is not .java is ignored.
func Detect(path string, src []byte) Result {
	var res Result
	if !strings.HasSuffix(strings.ToLower(path), ".java") {
		return res
	}
	var (
		stack   []*class
		pending []string // annotations (with args) seen since the last declaration
		depth   int
		done    []*class
	)
	pendArgs := map[string]string{}
	for i, line := range strings.Split(string(src), "\n") {
		if len(line) > maxLineLen {
			line = line[:maxLineLen]
		}
		ln := i + 1
		t := stripLineComment(line)
		if strings.TrimSpace(t) == "" {
			continue
		}
		for _, m := range annoRe.FindAllStringSubmatch(t, -1) {
			pending = append(pending, m[1])
			pendArgs[m[1]] = m[2]
		}
		rest := annoRe.ReplaceAllString(t, " ")
		var cur *class
		if len(stack) > 0 {
			cur = stack[len(stack)-1]
		}
		if m := classRe.FindStringSubmatch(rest); m != nil && strings.Contains(rest, "{") {
			c := &class{name: m[1], depth: depth + 1, annos: map[string]bool{}, line: ln}
			for _, a := range pending {
				c.annos[a] = true
			}
			stack = append(stack, c)
			pending = nil
		} else if cur != nil && depth == cur.depth {
			has := func(n string) bool {
				for _, a := range pending {
					if a == n {
						return true
					}
				}
				return false
			}
			inj := has("Autowired") || has("Inject")
			if m := ctorRe.FindStringSubmatch(rest); m != nil && m[1] == cur.name {
				cur.ctors = append(cur.ctors, ctor{params: paramTypes(m[2]), line: ln, inject: inj})
				pending = nil
			} else if m := methodRe.FindStringSubmatch(rest); m != nil && m[1] != "return" && m[1] != "new" {
				if has("Bean") {
					bean := simple(m[1])
					for _, p := range paramTypes(m[3]) {
						res.Edges = append(res.Edges, Edge{Injects, bean, p, path, ln, Medium})
					}
				}
				for _, a := range pending {
					if adviceAnnos[a] {
						for _, tgt := range pointcutTypes(pendArgs[a]) {
							res.Edges = append(res.Edges, Edge{AdvisedBy, tgt, cur.name + "." + m[2], path, ln, Medium})
						}
					}
				}
				pending = nil
			} else if m := fieldRe.FindStringSubmatch(rest); m != nil && !notType[m[1]] {
				f := field{name: m[2], typ: simple(m[1]), line: ln,
					static: strings.Contains(rest, "static "), final: strings.Contains(rest, "final "),
					getter: has("Getter"), setter: has("Setter")}
				cur.fields = append(cur.fields, f)
				if inj {
					res.Edges = append(res.Edges, Edge{Injects, cur.name, f.typ, path, ln, Medium})
				}
				pending = nil
			} else if strings.Contains(rest, ";") || strings.Contains(rest, "{") || strings.Contains(rest, "}") {
				pending = nil
			}
		} else if strings.Contains(rest, ";") || strings.Contains(rest, "{") || strings.Contains(rest, "}") {
			pending = nil
		}
		depth += strings.Count(t, "{") - strings.Count(t, "}")
		for len(stack) > 0 && depth < stack[len(stack)-1].depth {
			done = append(done, stack[len(stack)-1])
			stack = stack[:len(stack)-1]
		}
	}
	done = append(done, stack...)
	for _, c := range done {
		finishClass(&res, path, c)
	}
	sort.SliceStable(res.Edges, func(i, j int) bool { return res.Edges[i].Line < res.Edges[j].Line })
	sort.SliceStable(res.Members, func(i, j int) bool { return res.Members[i].Line < res.Members[j].Line })
	return res
}

func finishClass(res *Result, path string, c *class) {
	// Constructor injection: an explicit @Autowired/@Inject constructor, or the
	// only constructor of a stereotype-annotated class.
	isBean := false
	for a := range c.annos {
		if beanStereotypes[a] {
			isBean = true
		}
	}
	for _, k := range c.ctors {
		if k.inject || (isBean && len(c.ctors) == 1) {
			for _, p := range k.params {
				res.Edges = append(res.Edges, Edge{Injects, c.name, p, path, k.line, Medium})
			}
		}
	}
	// Lombok members.
	classGet := c.annos["Data"] || c.annos["Getter"] || c.annos["Value"]
	classSet := c.annos["Data"] || c.annos["Setter"]
	for _, f := range c.fields {
		if f.static {
			continue
		}
		if classGet || f.getter {
			pre := "get"
			if f.typ == "boolean" {
				pre = "is"
			}
			res.Members = append(res.Members, Member{c.name, pre + capital(f.name), false, path, f.line, Medium})
		}
		if (classSet && !f.final && !c.annos["Value"]) || (f.setter && !f.final) {
			res.Members = append(res.Members, Member{c.name, "set" + capital(f.name), false, path, f.line, Medium})
		}
	}
	if c.annos["Builder"] {
		res.Members = append(res.Members,
			Member{c.name, "builder", true, path, c.line, Medium},
			Member{c.name + ".Builder", "build", false, path, c.line, Medium})
		for _, f := range c.fields {
			if !f.static {
				res.Members = append(res.Members, Member{c.name + ".Builder", f.name, false, path, f.line, Medium})
			}
		}
	}
	if c.annos["Data"] || c.annos["Value"] {
		res.Members = append(res.Members, Member{c.name, "toString", false, path, c.line, Medium},
			Member{c.name, "equals", false, path, c.line, Medium}, Member{c.name, "hashCode", false, path, c.line, Medium})
	}
}

// pointcutTypes returns the concrete type names a pointcut expression names.
func pointcutTypes(expr string) []string {
	var out []string
	for _, m := range execRe.FindAllStringSubmatch(expr, -1) {
		if strings.Contains(m[2], "*") {
			continue
		}
		out = append(out, m[2])
	}
	return out
}

func paramTypes(list string) []string {
	var out []string
	depth, start := 0, 0
	parts := []string{}
	for i, r := range list {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, list[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, list[start:])
	for _, p := range parts {
		p = strings.TrimSpace(annoRe.ReplaceAllString(p, ""))
		p = strings.TrimSpace(strings.TrimPrefix(p, "final "))
		f := strings.Fields(p)
		if len(f) < 2 {
			continue
		}
		t := simple(strings.Join(f[:len(f)-1], ""))
		if t != "" && t[0] >= 'A' && t[0] <= 'Z' {
			out = append(out, t)
		}
	}
	return out
}

// simple drops a package qualifier and generic arguments: java.util.List<A> is List.
func simple(t string) string {
	if i := strings.IndexByte(t, '<'); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSuffix(t, "[]")
	if i := strings.LastIndexByte(t, '.'); i >= 0 {
		t = t[i+1:]
	}
	return t
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func stripLineComment(s string) string {
	if i := strings.Index(s, "//"); i >= 0 && !strings.Contains(s[:i], `"`) {
		return s[:i]
	}
	return s
}
