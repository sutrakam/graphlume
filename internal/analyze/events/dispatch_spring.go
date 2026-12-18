package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

func init() {
	registerDispatch(func(src string, lines []string) []EventBinding { return springEventBindings(".java", src, lines) }, ".java")
	registerDispatch(func(src string, lines []string) []EventBinding { return springEventBindings(".kt", src, lines) }, ".kt")
}

// ---- Java and Kotlin: Spring application events ----

var (
	reJvmPackage  = relazy.New(`(?m)^\s*package\s+([\w.]+)`)
	reJvmImport   = relazy.New(`(?m)^\s*import\s+([\w.]+)\.([A-Z]\w*)\s*;?\s*$`)
	reListenerAnn = relazy.New(`@(?:Transactional)?EventListener\b(?:\s*\(([^)]*)\))?`)
	reClassRef    = relazy.New(`\b([A-Z][\w.]*?)(?:\.class|::class)`)
	reJavaMethod  = relazy.New(`\b\w+\s*\(\s*(?:@\w+\s+)*(?:final\s+)?([A-Z][\w.]*)(?:<[^>]*>)?\s+\w+\s*[,)]`)
	reKtMethod    = relazy.New(`\bfun\s+\w+\s*\(\s*\w+\s*:\s*([A-Z][\w.]*)`)
	reAppListener = relazy.New(`\bApplicationListener\s*<\s*([A-Z][\w.]*)`)
	reOnAppEvent  = relazy.New(`\bonApplicationEvent\s*\(`)
	rePublishEv   = relazy.New(`\bpublishEvent\s*\(\s*(?:new\s+([A-Z][\w.]*)|([A-Z]\w*)\s*\(|(\w+)\s*[,)])`)
)

func springEventBindings(ext, src string, lines []string) []EventBinding {
	listens := strings.Contains(src, "EventListener") || strings.Contains(src, "ApplicationListener")
	publishes := strings.Contains(src, "publishEvent")
	if !listens && !publishes {
		return nil
	}
	pkg := ""
	if m := reJvmPackage.FindStringSubmatch(src); m != nil {
		pkg = m[1]
	}
	imports := map[string]string{}
	for _, m := range reJvmImport.FindAllStringSubmatch(src, -1) {
		imports[m[2]] = m[1] + "." + m[2]
	}
	decls := scanTypes(lines)
	fq := func(name string) string {
		name = stripGenerics(name)
		head, rest, nested := strings.Cut(name, ".")
		if full, ok := imports[head]; ok {
			if nested {
				return full + "." + rest
			}
			return full
		}
		if head != "" && head[0] >= 'a' && head[0] <= 'z' {
			return name // already package-qualified
		}
		prefix := pkg
		if d := declNamed(decls, head); d != nil && len(d.chain) > 0 {
			prefix = strings.Trim(pkg+"."+strings.Join(d.chain, "."), ".")
		}
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}

	var out []EventBinding
	if listens {
		for i, l := range lines {
			m := reListenerAnn.FindStringSubmatch(l)
			if m == nil || strings.HasPrefix(strings.TrimSpace(l), "import") {
				continue
			}
			// The annotated method is the next line that is not an annotation.
			at, typ := -1, ""
			for j := i; j < len(lines) && j <= i+6; j++ {
				text := lines[j]
				if j == i {
					text = strings.Replace(text, m[0], "", 1)
				}
				if ext == ".kt" {
					if k := reKtMethod.FindStringSubmatch(text); k != nil {
						at, typ = j, k[1]
						break
					}
					if strings.Contains(text, "fun ") {
						at = j
						break
					}
					continue
				}
				if k := reJavaMethod.FindStringSubmatch(text); k != nil {
					at, typ = j, k[1]
					break
				}
				if t := strings.TrimSpace(text); t != "" && !strings.HasPrefix(t, "@") && strings.Contains(t, "(") {
					at = j
					break
				}
			}
			if at < 0 {
				continue
			}
			var topics []string
			for _, c := range reClassRef.FindAllStringSubmatch(m[1], -1) {
				topics = append(topics, c[1])
			}
			if len(topics) == 0 && typ != "" {
				topics = []string{typ}
			}
			for _, t := range topics {
				out = append(out, dispatchConsume(BrokerSpringEvent, fq(t), at+1))
			}
		}
		for _, d := range decls {
			if m := reAppListener.FindStringSubmatch(d.header); m != nil {
				if at := firstLine(lines, d.bodyStart, d.bodyEnd, reOnAppEvent); at >= 0 {
					out = append(out, dispatchConsume(BrokerSpringEvent, fq(m[1]), at+1))
				}
			}
		}
	}
	if publishes {
		for i, l := range lines {
			if !strings.Contains(l, "publishEvent") {
				continue
			}
			m := rePublishEv.FindStringSubmatch(joinNext(lines, i))
			if m == nil {
				continue
			}
			typ := m[1]
			if typ == "" && ext == ".kt" {
				typ = m[2]
			}
			if typ == "" && m[3] != "" {
				name := m[3]
				typ = varTypeAbove(lines, i, name,
					relazy.New(`\b`+name+`\s*=\s*(?:new\s+)?([A-Z][\w.]*)\s*[(<]`),
					relazy.New(`\b`+name+`\s*:\s*([A-Z][\w.]*)`),
					relazy.New(`\b([A-Z][\w.]*)(?:<[^>]*>)?\s+`+name+`\s*[,)=;]`))
			}
			if typ == "" || typ == "this" {
				continue
			}
			out = append(out, dispatchPublish(BrokerSpringEvent, fq(typ), i+1))
		}
	}
	return out
}
