package pipeline

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// jCall is a call as written in source: by name, so a later edit to the
// callee leaves it as it was.
type jCall struct {
	Class  string
	Method string
	Args   int
	Static bool // written Class.m() rather than new Class().m()
}

type jMethod struct {
	ID      int
	Name    string
	Params  int
	Ret     string
	Private bool
	Static  bool
	Extra   int // comment lines in the body: a body-only edit
	Calls   []jCall
}

type jClass struct {
	ID      int
	Dir     string
	Name    string
	Extends int // a class ID, or -1
	Imports []int
	Methods []jMethod
}

type jModel struct {
	Classes []jClass
	Markers []string // directories holding a pom.xml; "" is the root
}

const jRoot = "src/main/java/"

var (
	jDirs = []string{"com/a", "com/b", "com/c"}
	jRets = []string{"void", "int", "String"}
)

func pkgOf(dir string) string { return strings.ReplaceAll(dir, "/", ".") }

func classPath(c jClass) string { return jRoot + c.Dir + "/" + c.Name + ".java" }

func (m *jModel) class(id int) *jClass {
	for i := range m.Classes {
		if m.Classes[i].ID == id {
			return &m.Classes[i]
		}
	}
	return nil
}

func addImport(c *jClass, id int) {
	if !slices.Contains(c.Imports, id) {
		c.Imports = append(c.Imports, id)
	}
}

func (m jModel) clone() jModel {
	out := jModel{Markers: slices.Clone(m.Markers)}
	for _, c := range m.Classes {
		cc := c
		cc.Imports = slices.Clone(c.Imports)
		cc.Methods = nil
		for _, mt := range c.Methods {
			mm := mt
			mm.Calls = slices.Clone(mt.Calls)
			cc.Methods = append(cc.Methods, mm)
		}
		out.Classes = append(out.Classes, cc)
	}
	return out
}

// genModel is a random program of 4 to 7 classes in three packages. A class
// extends only an earlier one, so the hierarchy has no cycle.
func genModel(seed uint64) jModel {
	rng := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)) //nolint:gosec // G404: test data
	n := 4 + rng.IntN(4)
	m := jModel{Markers: []string{""}}
	for i := 0; i < n; i++ {
		c := jClass{ID: i, Dir: jDirs[rng.IntN(len(jDirs))], Name: fmt.Sprintf("C%d", i), Extends: -1}
		if i > 0 && rng.IntN(3) == 0 {
			c.Extends = rng.IntN(i)
		}
		for k := 0; k < 1+rng.IntN(3); k++ {
			c.Methods = append(c.Methods, jMethod{
				ID: i*10 + k, Name: fmt.Sprintf("m%d", k), Params: rng.IntN(3), Ret: jRets[rng.IntN(len(jRets))],
				Private: rng.IntN(5) == 0, Static: rng.IntN(5) == 0,
			})
		}
		m.Classes = append(m.Classes, c)
	}
	for ci := range m.Classes {
		c := &m.Classes[ci]
		if e := m.class(c.Extends); e != nil && e.Dir != c.Dir {
			addImport(c, e.ID)
		}
		for mi := range c.Methods {
			for range rng.IntN(3) {
				tc := m.Classes[rng.IntN(n)]
				tm := tc.Methods[rng.IntN(len(tc.Methods))]
				c.Methods[mi].Calls = append(c.Methods[mi].Calls, jCall{Class: tc.Name, Method: tm.Name, Args: tm.Params, Static: tm.Static})
				if tc.Dir != c.Dir {
					addImport(c, tc.ID)
				}
			}
		}
	}
	return m
}

// siblingModel is n packages s0..s(n-1) each defining H.handle, and app.Main
// calling new H().handle() without an import: n candidates for one name.
func siblingModel(n int) jModel {
	m := jModel{Markers: []string{""}}
	for k := 0; k < n; k++ {
		m.Classes = append(m.Classes, jClass{ID: k, Dir: fmt.Sprintf("s%d", k), Name: "H", Extends: -1,
			Methods: []jMethod{{ID: k * 10, Name: "handle", Ret: "void"}}})
	}
	m.Classes = append(m.Classes, jClass{ID: 100, Dir: "app", Name: "Main", Extends: -1,
		Methods: []jMethod{{ID: 1000, Name: "main", Ret: "void", Calls: []jCall{{Class: "H", Method: "handle"}}}}})
	return m
}

// render writes the model as a source tree.
func render(m jModel) map[string]string {
	out := map[string]string{}
	for _, d := range m.Markers {
		p := "pom.xml"
		if d != "" {
			p = d + "/pom.xml"
		}
		out[p] = "<project></project>\n"
	}
	for _, c := range m.Classes {
		var b strings.Builder
		fmt.Fprintf(&b, "package %s;\n\n", pkgOf(c.Dir))
		for _, id := range c.Imports {
			if ic := m.class(id); ic != nil {
				fmt.Fprintf(&b, "import %s.%s;\n", pkgOf(ic.Dir), ic.Name)
			}
		}
		b.WriteString("\npublic class " + c.Name)
		if e := m.class(c.Extends); e != nil {
			b.WriteString(" extends " + e.Name)
		}
		b.WriteString(" {\n")
		for _, mt := range c.Methods {
			vis := "public "
			if mt.Private {
				vis = "private "
			}
			static := ""
			if mt.Static {
				static = "static "
			}
			params := make([]string, mt.Params)
			for i := range params {
				params[i] = fmt.Sprintf("int p%d", i)
			}
			fmt.Fprintf(&b, "    %s%s%s %s(%s) {\n", vis, static, mt.Ret, mt.Name, strings.Join(params, ", "))
			for range mt.Extra {
				b.WriteString("        // edited\n")
			}
			for _, call := range mt.Calls {
				args := strings.TrimSuffix(strings.Repeat("0, ", call.Args), ", ")
				if call.Static {
					fmt.Fprintf(&b, "        %s.%s(%s);\n", call.Class, call.Method, args)
				} else {
					fmt.Fprintf(&b, "        new %s().%s(%s);\n", call.Class, call.Method, args)
				}
			}
			switch mt.Ret {
			case "int":
				b.WriteString("        return 0;\n")
			case "String":
				b.WriteString("        return \"\";\n")
			}
			b.WriteString("    }\n")
		}
		b.WriteString("}\n")
		out[classPath(c)] = b.String()
	}
	return out
}

// editFn changes the model's class `target` (its first method where the edit
// is to a method) and returns the path the edit touched.
type editFn func(m *jModel, target int) string

var editClasses = map[string]editFn{
	"body-only": func(m *jModel, id int) string { c := m.class(id); c.Methods[0].Extra++; return classPath(*c) },
	"rename":    func(m *jModel, id int) string { c := m.class(id); c.Methods[0].Name += "x"; return classPath(*c) },
	"param-count": func(m *jModel, id int) string {
		c := m.class(id)
		c.Methods[0].Params++
		return classPath(*c)
	},
	"return-type": func(m *jModel, id int) string {
		c := m.class(id)
		i := slices.Index(jRets, c.Methods[0].Ret)
		c.Methods[0].Ret = jRets[(i+1)%len(jRets)]
		return classPath(*c)
	},
	"private": func(m *jModel, id int) string {
		c := m.class(id)
		c.Methods[0].Private = !c.Methods[0].Private
		return classPath(*c)
	},
	"static": func(m *jModel, id int) string {
		c := m.class(id)
		c.Methods[0].Static = !c.Methods[0].Static
		return classPath(*c)
	},
	"supertype": func(m *jModel, id int) string {
		c := m.class(id)
		if c.Extends >= 0 {
			c.Extends = -1
		} else {
			base := m.Classes[0]
			c.Extends = base.ID
			if base.Dir != c.Dir {
				addImport(c, base.ID)
			}
		}
		return classPath(*c)
	},
	"import": func(m *jModel, id int) string {
		c := m.class(id)
		if len(c.Imports) > 0 {
			c.Imports = c.Imports[1:]
			return classPath(*c)
		}
		for _, o := range m.Classes {
			if o.Dir != c.Dir {
				addImport(c, o.ID)
				return classPath(*c)
			}
		}
		addImport(c, m.Classes[0].ID)
		return classPath(*c)
	},
	"marker-move": func(m *jModel, id int) string {
		m.Markers = []string{jRoot + m.class(id).Dir}
		return "pom.xml"
	},
}

// editClassNames is every edit class, in a fixed order (the fuzzer's index).
var editClassNames = []string{
	"body-only", "rename", "param-count", "return-type", "private", "static",
	"supertype", "import", "sibling-8-to-9", "sibling-9-to-8", "marker-move",
}

// editCase applies one edit class to class target of m.
func editCase(m jModel, class string, target int) (before, after map[string]string, edited string) {
	a := m.clone()
	edited = editClasses[class](&a, target)
	return render(m), render(a), edited
}

// makeEditCase builds one case. target is -1 for the sibling classes, which
// are fixed programs and are not shrunk.
func makeEditCase(class string, seed uint64) (m jModel, target int, before, after map[string]string, edited string) {
	switch class {
	case "sibling-8-to-9":
		return siblingModel(8), -1, render(siblingModel(8)), render(siblingModel(9)), jRoot + "s8/H.java"
	case "sibling-9-to-8":
		return siblingModel(9), -1, render(siblingModel(9)), render(siblingModel(8)), jRoot + "s8/H.java"
	}
	m = genModel(seed)
	target = m.Classes[1+int(seed%uint64(len(m.Classes)-1))].ID
	before, after, edited = editCase(m, class, target)
	return m, target, before, after, edited
}

// onlyClasses keeps the classes whose IDs are in keep, and target. Calls and
// imports into removed classes are kept: they dangle, as they can in source.
func (m jModel) onlyClasses(keep []int, target int) jModel {
	out := m.clone()
	out.Classes = slices.DeleteFunc(out.Classes, func(c jClass) bool { return c.ID != target && !slices.Contains(keep, c.ID) })
	return out
}

// onlyMethods keeps the methods whose IDs are in keep, and targetMethod.
func (m jModel) onlyMethods(keep []int, targetMethod int) jModel {
	out := m.clone()
	for i := range out.Classes {
		out.Classes[i].Methods = slices.DeleteFunc(out.Classes[i].Methods, func(mt jMethod) bool {
			return mt.ID != targetMethod && !slices.Contains(keep, mt.ID)
		})
	}
	return out
}

func dumpTree(tree map[string]string) string {
	var b strings.Builder
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		fmt.Fprintf(&b, "=== %s\n%s", p, tree[p])
	}
	return b.String()
}

func TestJavaModelRendersDeterministicallyAndEveryEditChangesTheTree(t *testing.T) {
	if a, b := render(genModel(7)), render(genModel(7)); !maps.Equal(a, b) {
		t.Fatal("the same seed rendered two different trees")
	}
	if a, b := render(genModel(7)), render(genModel(8)); maps.Equal(a, b) {
		t.Fatal("two seeds rendered the same tree")
	}
	for _, class := range editClassNames {
		for seed := uint64(1); seed <= 3; seed++ {
			_, _, before, after, edited := makeEditCase(class, seed)
			if maps.Equal(before, after) {
				t.Errorf("%s seed %d: the edit changed nothing", class, seed)
			}
			_, inBefore := before[edited]
			_, inAfter := after[edited]
			if !inBefore && !inAfter {
				t.Errorf("%s seed %d: edited path %s is in neither tree", class, seed, edited)
			}
		}
	}
	if n := len(render(siblingModel(9))); n != 11 {
		t.Fatalf("siblingModel(9) renders %d files, want 9 H.java + Main.java + pom.xml", n)
	}
}
