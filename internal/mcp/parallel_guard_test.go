package mcp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// minParallelTests is how many tests must run in parallel. It is raised as
// each batch of tests is converted, so a test that loses parallelTest is a
// decision someone makes, not drift.
const minParallelTests = 771

// globalStateCalls are calls that change what the whole process sees: its
// environment, working directory, memory settings, or a hook another package
// holds. A test that makes one, itself or through a helper of this package's
// tests, must not run in parallel with another.
var globalStateCalls = map[string]bool{
	"Setenv": true, "Unsetenv": true, "Clearenv": true, "Chdir": true,
	"SetMemoryLimit": true, "SetGCPercent": true,
	"UserHomeDir": true, "UserConfigDir": true,
	"NumGoroutine": true, "ReadMemStats": true, "Notify": true, "Setrlimit": true,
	"SetSymbolTextRedactor": true,
}

// globalStateWords are string literals naming environment variables a test
// would only name to set them for the whole process.
var globalStateWords = map[string]bool{
	"HOME": true, "USERPROFILE": true, "XDG_CONFIG_HOME": true, "GRAPHLUME_CONFIG_HOME": true,
	"PATH": true, "GRAPHLUME_MCP_ALWAYS_LOAD": true,
}

// testSources is this package's Go files (tests and code), parsed once.
type testSources struct {
	pkgVars map[string]bool          // package-level variables
	topVars map[*ast.Object]bool     //nolint:staticcheck // SA1019: their declarations, for file-local resolution, all a syntax-only guard needs
	funcs   map[string]*ast.FuncDecl // functions declared in _test.go files
	imports map[*ast.FuncDecl]map[string]bool
}

func loadTestSources(t *testing.T) *testSources {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSources{pkgVars: map[string]bool{}, topVars: map[*ast.Object]bool{}, //nolint:staticcheck // SA1019: as above
		funcs: map[string]*ast.FuncDecl{}, imports: map[*ast.FuncDecl]map[string]bool{}}
	fset := token.NewFileSet()
	for _, p := range paths {
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		imp := map[string]bool{}
		for _, is := range f.Imports {
			path, _ := strconv.Unquote(is.Path.Value)
			name := path[strings.LastIndex(path, "/")+1:]
			if is.Name != nil {
				name = is.Name.Name
			}
			imp[name] = true
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				if d.Tok != token.VAR {
					continue
				}
				for _, sp := range d.Specs {
					for _, n := range sp.(*ast.ValueSpec).Names {
						s.pkgVars[n.Name] = true
						if n.Obj != nil {
							s.topVars[n.Obj] = true
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil && strings.HasSuffix(p, "_test.go") {
					s.funcs[d.Name.Name] = d
					s.imports[d] = imp
				}
			}
		}
	}
	return s
}

// globalStateUse lists why fn, or a helper it reaches, may not run in
// parallel with another test. Helpers named in exempt are not followed.
func (s *testSources) globalStateUse(fn *ast.FuncDecl, exempt map[string]bool) []string {
	seen := map[*ast.FuncDecl]bool{}
	reasons := map[string]bool{}
	var visit func(*ast.FuncDecl)
	visit = func(fn *ast.FuncDecl) {
		if seen[fn] || fn.Body == nil {
			return
		}
		seen[fn] = true
		imp := s.imports[fn]
		assigned := func(e ast.Expr) {
			for {
				switch x := e.(type) {
				case *ast.SelectorExpr:
					e = x.X
					continue
				case *ast.IndexExpr:
					e = x.X
					continue
				case *ast.StarExpr:
					e = x.X
					continue
				case *ast.ParenExpr:
					e = x.X
					continue
				case *ast.Ident:
					top := x.Obj == nil || s.topVars[x.Obj]
					if top && x.Name != "_" && (s.pkgVars[x.Name] || imp[x.Name]) {
						reasons[fn.Name.Name+" assigns "+x.Name] = true
					}
				}
				return
			}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if n.Tok != token.DEFINE {
					for _, l := range n.Lhs {
						assigned(l)
					}
				}
			case *ast.IncDecStmt:
				assigned(n.X)
			case *ast.SelectorExpr:
				if strings.HasSuffix(n.Sel.Name, "ForTest") || strings.HasSuffix(n.Sel.Name, "ForTesting") {
					reasons[fn.Name.Name+" swaps "+n.Sel.Name] = true
				}
				if globalStateCalls[n.Sel.Name] {
					reasons[fn.Name.Name+" calls "+n.Sel.Name] = true
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING {
					if v, err := strconv.Unquote(n.Value); err == nil && globalStateWords[v] {
						reasons[fn.Name.Name+" names "+strconv.Quote(v)] = true
					}
				}
			case *ast.Ident:
				if h, ok := s.funcs[n.Name]; ok && (n.Obj == nil || n.Obj.Decl == h) {
					if !exempt[n.Name] {
						visit(h)
					}
				}
			}
			return true
		})
	}
	visit(fn)
	out := make([]string, 0, len(reasons))
	for r := range reasons {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// runsInParallel reports whether a test calls t.Parallel, directly or
// through parallelTest.
func runsInParallel(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch f := c.Fun.(type) {
		case *ast.SelectorExpr:
			found = found || f.Sel.Name == "Parallel"
		case *ast.Ident:
			found = found || f.Name == "parallelTest"
		}
		return true
	})
	return found
}

// parallelTestFirst reports whether fn's first statement is parallelTest(t):
// nothing earlier may change process-global state.
func parallelTestFirst(fn *ast.FuncDecl) bool {
	if len(fn.Body.List) == 0 {
		return false
	}
	es, ok := fn.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	c, ok := es.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	id, ok := c.Fun.(*ast.Ident)
	return ok && id.Name == "parallelTest"
}

// A test that runs in parallel touches no process-global state: no
// environment or working-directory change, no package variable or hook
// swapped. Each server carries its own bounds (Server.lexicalBudget and the
// rest), so a test shortens them on its own server, never on the package.
func TestParallelTestsTouchNoProcessGlobalState(t *testing.T) {
	parallelTest(t)
	s := loadTestSources(t)
	names := make([]string, 0, len(s.funcs))
	for name := range s.funcs {
		names = append(names, name)
	}
	sort.Strings(names)
	parallel := 0
	for _, name := range names {
		fn := s.funcs[name]
		if !strings.HasPrefix(name, "Test") || name == "TestMain" || !runsInParallel(fn) {
			continue
		}
		parallel++
		usesHelper := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "parallelTest" {
				usesHelper = true
			}
			return true
		})
		if usesHelper && !parallelTestFirst(fn) {
			t.Errorf("%s calls parallelTest, but not as its first statement", name)
		}
		if r := s.globalStateUse(fn, map[string]bool{"parallelTest": true}); len(r) > 0 {
			t.Errorf("%s runs in parallel but touches process-global state: %s", name, strings.Join(r, "; "))
		}
	}
	t.Logf("%d tests run in parallel", parallel)
	if parallel < minParallelTests {
		t.Errorf("%d tests run in parallel, want at least %d", parallel, minParallelTests)
	}
}

// The analysis sees what it is meant to see.
func TestGlobalStateUseFindsEnvAndPackageVariables(t *testing.T) {
	parallelTest(t)
	s := loadTestSources(t)
	for name, want := range map[string]string{
		"TestResolvedRootIsAbsolute":            "TestResolvedRootIsAbsolute calls Chdir",
		"TestProjectsActionIsScopedUnlessLocal": "TestProjectsActionIsScopedUnlessLocal calls Setenv",
		"TestAuditSaltWithoutHardLinks":         "TestAuditSaltWithoutHardLinks assigns linkAuditSalt",
	} {
		fn, ok := s.funcs[name]
		if !ok {
			t.Errorf("no test %s; pick another example of %q", name, want)
			continue
		}
		if r := strings.Join(s.globalStateUse(fn, nil), "|"); !strings.Contains(r, want) {
			t.Errorf("%s: %v, want %q", name, r, want)
		}
	}
	if r := s.globalStateUse(s.funcs["parallelTest"], nil); len(r) != 0 {
		t.Errorf("parallelTest: %v, want nothing", r)
	}
}
