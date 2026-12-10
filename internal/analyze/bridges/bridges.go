// Package bridges links a JavaScript or TypeScript call into a native module
// to the native method that serves it.
//
// The two sides share no symbol: JS names a module and a method as strings
// (NativeModules.Calendar.addEvent), and the native side exports the same
// strings through a macro, an annotation or an @objc name. Detection is
// textual and per file; the link is by module name and method name, both of
// which must match exactly. Because only strings tie the sides together the
// edge is never better than medium confidence.
package bridges

import (
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Languages reported in Export.Lang.
const (
	ObjC   = "objc"
	Swift  = "swift"
	Kotlin = "kotlin"
	Java   = "java"
)

// Call is a JS/TS call of a method on a native module.
type Call struct {
	File   string
	Line   int // 1-based
	Module string
	Method string
}

// Export is a native method reachable from JS under Module.Method.
type Export struct {
	File   string
	Line   int // 1-based
	Lang   string
	Module string
	Method string
}

// Edge joins a Call to the Export that serves it.
type Edge struct {
	From       Call
	To         Export
	Confidence model.Confidence
}

const maxLineBytes = 4096

var (
	jsDirect  = relazy.New(`\bNativeModules\.(\w+)\.(\w+)\s*\(`)
	jsDestr   = relazy.New(`\{([^}]*)\}\s*=\s*NativeModules\b`)
	jsAssign  = relazy.New(`\b(?:const|let|var)\s+(\w+)\s*=\s*(?:NativeModules\.(\w+)\b|(?:TurboModuleRegistry\.(?:get|getEnforcing)|requireNativeModule|requireOptionalNativeModule)\s*(?:<[^>]*>)?\s*\(\s*['"` + "`" + `](\w+)['"` + "`" + `])`)
	jsMember  = relazy.New(`\b(\w+)\.(\w+)\s*\(`)
	jsLangExt = map[string]bool{".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true, ".cjs": true}
)

// Calls returns the native-module calls in a JS/TS file, in line order.
func Calls(file string, src []byte) []Call {
	if !jsLangExt[strings.ToLower(path.Ext(file))] {
		return nil
	}
	text := string(src)
	if !strings.Contains(text, "NativeModules") && !strings.Contains(text, "TurboModuleRegistry") &&
		!strings.Contains(text, "requireNativeModule") && !strings.Contains(text, "requireOptionalNativeModule") {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if len(l) > maxLineBytes {
			lines[i] = l[:maxLineBytes]
		}
	}
	alias := map[string]string{} // local name -> module
	for _, l := range lines {
		for _, m := range jsDestr.FindAllStringSubmatch(l, -1) {
			for _, part := range strings.Split(m[1], ",") {
				name := strings.TrimSpace(part)
				mod := name
				if k := strings.Index(name, ":"); k >= 0 {
					mod = strings.TrimSpace(name[:k])
					name = strings.TrimSpace(name[k+1:])
				}
				if name != "" {
					alias[name] = mod
				}
			}
		}
		for _, m := range jsAssign.FindAllStringSubmatch(l, -1) {
			if m[2] != "" {
				alias[m[1]] = m[2]
			} else if m[3] != "" {
				alias[m[1]] = m[3]
			}
		}
	}
	var out []Call
	for i, l := range lines {
		seen := map[string]bool{} // module.method already recorded on this line
		for _, m := range jsDirect.FindAllStringSubmatch(l, -1) {
			if k := m[1] + "." + m[2]; !seen[k] {
				seen[k] = true
				out = append(out, Call{File: file, Line: i + 1, Module: m[1], Method: m[2]})
			}
		}
		if len(alias) == 0 {
			continue
		}
		for _, m := range jsMember.FindAllStringSubmatch(l, -1) {
			if mod, ok := alias[m[1]]; ok && !seen[mod+"."+m[2]] {
				seen[mod+"."+m[2]] = true
				out = append(out, Call{File: file, Line: i + 1, Module: mod, Method: m[2]})
			}
		}
	}
	return out
}

var (
	objcModule     = relazy.New(`\bRCT_(?:EXPORT|EXTERN)_MODULE\s*\(\s*(\w*)`)
	objcImpl       = relazy.New(`^\s*@implementation\s+(\w+)`)
	objcMethod     = relazy.New(`\bRCT_(?:EXPORT|EXTERN)_METHOD\s*\(\s*(\w+)`)
	objcRemap      = relazy.New(`\bRCT_(?:EXPORT|EXTERN)_REMAP_METHOD\s*\(\s*(\w+)\s*,`)
	swiftObjcCls   = relazy.New(`@objc\(\s*(\w+)\s*\)\s*(?:@\w+\s+)*(?:public\s+|open\s+|final\s+)*class\s+(\w+)`)
	swiftObjcAlone = relazy.New(`^\s*@objc\(\s*([\w:]+)\s*\)\s*$`)
	swiftClass     = relazy.New(`\bclass\s+(\w+)`)
	swiftObjcSel   = relazy.New(`@objc\(\s*(\w+)[^)]*\)\s*(?:@\w+\s+)*(?:public\s+|open\s+|static\s+|final\s+)*func\b`)
	swiftObjcFn    = relazy.New(`@objc\s+(?:@\w+\s+)*(?:public\s+|open\s+|final\s+)*func\s+(\w+)`)
	jvmName        = relazy.New(`(?s)\bgetName\s*\(\s*\)[^"{};]{0,60}(?:\{\s*return\s*)?"([^"]+)"`)
	jvmReactMod    = relazy.New(`@ReactModule\s*\(\s*name\s*=\s*"([^"]+)"`)
	jvmExpoName    = relazy.New(`\bName\s*\(\s*"([^"]+)"\s*\)`)
	jvmExpoFn      = relazy.New(`\b(?:Async)?Function\s*\(\s*"(\w+)"`)
	jvmAnnot       = relazy.New(`@ReactMethod\b`)
	kotlinFun      = relazy.New(`\bfun\s+(?:<[^>]*>\s*)?(?:\w+\.)?(\w+)\s*\(`)
	javaMethod     = relazy.New(`\b(\w+)\s*\([^)]*\)\s*(?:throws\s+[\w.,\s]+)?\{`)
)

func lineOf(text string, off int) int { return strings.Count(text[:off], "\n") + 1 }

// Exports returns the methods a native file exposes to JS. Objective-C, Swift,
// Kotlin and Java files are read; any other file yields nothing.
func Exports(file string, src []byte) []Export {
	text := string(src)
	switch strings.ToLower(path.Ext(file)) {
	case ".m", ".mm", ".h":
		return objcExports(file, text)
	case ".swift":
		return swiftExports(file, text)
	case ".kt", ".kts":
		return jvmExports(file, text, Kotlin)
	case ".java":
		return jvmExports(file, text, Java)
	}
	return nil
}

func eachLine(text string, f func(i int, l string)) {
	for i, l := range strings.Split(text, "\n") {
		if len(l) > maxLineBytes {
			l = l[:maxLineBytes]
		}
		f(i+1, l)
	}
}

func objcExports(file, text string) []Export {
	if !strings.Contains(text, "RCT_") {
		return nil
	}
	var out []Export
	module, impl := "", ""
	eachLine(text, func(n int, l string) {
		if m := objcImpl.FindStringSubmatch(l); m != nil {
			impl = strings.TrimPrefix(m[1], "RCT")
			return
		}
		if m := objcModule.FindStringSubmatch(l); m != nil {
			module = m[1]
			if module == "" {
				module = impl
			}
			return
		}
		if m := objcRemap.FindStringSubmatch(l); m != nil && module != "" {
			out = append(out, Export{File: file, Line: n, Lang: ObjC, Module: module, Method: m[1]})
			return
		}
		if m := objcMethod.FindStringSubmatch(l); m != nil && module != "" {
			out = append(out, Export{File: file, Line: n, Lang: ObjC, Module: module, Method: m[1]})
		}
	})
	return out
}

func swiftExports(file, text string) []Export {
	if !strings.Contains(text, "@objc") {
		return nil
	}
	var out []Export
	module, pendingName, pendingSel := "", "", ""
	eachLine(text, func(n int, l string) {
		if m := swiftObjcCls.FindStringSubmatch(l); m != nil {
			module, pendingName = m[2], ""
			if m[1] != "" {
				module = m[1]
			}
			return
		}
		if m := swiftClass.FindStringSubmatch(l); m != nil {
			module = m[1]
			if pendingName != "" {
				module = pendingName
			}
			pendingName = ""
			return
		}
		if m := swiftObjcAlone.FindStringSubmatch(l); m != nil {
			// A bare @objc(Name) is a class name or a selector, told apart by
			// what follows; a selector carries a colon or a func on its line.
			if strings.Contains(m[1], ":") {
				pendingSel = m[1]
			} else {
				pendingName = m[1]
			}
			return
		}
		if module == "" {
			return
		}
		if m := swiftObjcSel.FindStringSubmatch(l); m != nil {
			out = append(out, Export{File: file, Line: n, Lang: Swift, Module: module, Method: m[1]})
			pendingSel = ""
			return
		}
		if strings.Contains(l, "func ") {
			if pendingSel != "" {
				out = append(out, Export{File: file, Line: n, Lang: Swift, Module: module, Method: firstSelector(pendingSel)})
				pendingSel = ""
				return
			}
			if m := swiftObjcFn.FindStringSubmatch(l); m != nil {
				out = append(out, Export{File: file, Line: n, Lang: Swift, Module: module, Method: m[1]})
			}
		}
	})
	return out
}

func firstSelector(sel string) string {
	if i := strings.IndexByte(sel, ':'); i >= 0 {
		return sel[:i]
	}
	return sel
}

func jvmExports(file, text, lang string) []Export {
	module := ""
	if m := jvmName.FindStringSubmatch(text); m != nil {
		module = m[1]
	} else if m := jvmReactMod.FindStringSubmatch(text); m != nil {
		module = m[1]
	} else if m := jvmExpoName.FindStringSubmatch(text); m != nil && lang == Kotlin {
		module = m[1]
	}
	if module == "" {
		return nil
	}
	var out []Export
	pending := false
	eachLine(text, func(n int, l string) {
		if lang == Kotlin {
			if m := jvmExpoFn.FindStringSubmatch(l); m != nil {
				out = append(out, Export{File: file, Line: n, Lang: lang, Module: module, Method: m[1]})
				return
			}
		}
		if jvmAnnot.MatchString(l) {
			pending = true
			// Annotation and declaration may share a line.
			l = l[strings.Index(l, "@ReactMethod")+len("@ReactMethod"):]
		}
		if !pending {
			return
		}
		var name string
		if lang == Kotlin {
			if m := kotlinFun.FindStringSubmatch(l); m != nil {
				name = m[1]
			}
		} else if m := javaMethod.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "@") {
			name = m[1]
		}
		if name != "" {
			out = append(out, Export{File: file, Line: n, Lang: lang, Module: module, Method: name})
			pending = false
		}
	})
	return out
}

// Link returns one medium-confidence edge per Call and matching Export, in
// call order (file, line) and then export order (file, line). A call whose
// module or method no native side exports makes no edge.
func Link(calls []Call, exports []Export) []Edge {
	type key struct{ module, method string }
	by := map[key][]Export{}
	for _, e := range exports {
		k := key{e.Module, e.Method}
		by[k] = append(by[k], e)
	}
	for _, es := range by {
		sort.Slice(es, func(i, j int) bool {
			if es[i].File != es[j].File {
				return es[i].File < es[j].File
			}
			return es[i].Line < es[j].Line
		})
	}
	cs := append([]Call(nil), calls...)
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].File != cs[j].File {
			return cs[i].File < cs[j].File
		}
		return cs[i].Line < cs[j].Line
	})
	var out []Edge
	for _, c := range cs {
		for _, e := range by[key{c.Module, c.Method}] {
			out = append(out, Edge{From: c, To: e, Confidence: model.ConfidenceMedium})
		}
	}
	return out
}
