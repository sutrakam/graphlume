package cli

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

// globalStateCalls are calls that change what the whole process sees (its
// environment, working directory or memory settings) or read the shared
// throwaway home. A test that makes one, itself or through a helper of this
// package's tests, must not run in parallel with another.
var globalStateCalls = map[string]bool{
	"Setenv": true, "Unsetenv": true, "Clearenv": true, "Chdir": true,
	"SetMemoryLimit": true, "SetGCPercent": true,
	"UserHomeDir": true, "UserConfigDir": true, "UserConfigPath": true,
	"NumGoroutine": true, "ReadMemStats": true, "Getpid": true, "Notify": true, "Setrlimit": true,
	"SetLedger": true, "SetDownloadObserver": true, "SetEdgeCorrectness": true, "SwapEdgeCorrectness": true,
}

// A call to another package's ...ForTest or ...ForTesting function swaps
// that package's state for the whole process (a hook, the migration set).

// globalStateNames are this package's process-wide records that code under
// test writes to: a parallel test reading one would see another's entries.
var globalStateNames = map[string]bool{"detachedStarts": true, "recordDetached": true}

// globalStateWords are string literals that name the shared home or a
// command that writes to it (agent configs, the user config, the project
// registry). A parallel test that used them would race another on files
// outside its own temp directory.
var globalStateWords = map[string]bool{
	"HOME": true, "USERPROFILE": true, "XDG_CONFIG_HOME": true, "GRAPHLUME_CONFIG_HOME": true,
	"CODEX_HOME": true, "KIMI_CODE_HOME": true, "APPDATA": true, "LOCALAPPDATA": true,
	"GRAPHLUME_AUDIT_LOG": true, "GRAPHLUME_AUDIT_EXPORT_FILE": true,
	"install": true, "uninstall": true, "setup": true, "clean": true, "workspace": true,
	"projects": true, "statusline": true, "agent": true, "agents": true, "--agents": true,
	"ps": true, "indexers": true, "semantic": true,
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
				if id, ok := n.X.(*ast.Ident); ok && (id.Name == "testhome" || id.Name == "procreg") {
					reasons[fn.Name.Name+" uses "+id.Name] = true
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING {
					if v, err := strconv.Unquote(n.Value); err == nil && globalStateWords[v] {
						reasons[fn.Name.Name+" names "+strconv.Quote(v)] = true
					}
				}
			case *ast.Ident:
				if globalStateNames[n.Name] {
					reasons[fn.Name.Name+" reads "+n.Name] = true
				}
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

// reaches reports whether fn names target, itself or through a helper of
// this package's tests.
func (s *testSources) reaches(fn *ast.FuncDecl, target string) bool {
	seen := map[*ast.FuncDecl]bool{}
	var walk func(*ast.FuncDecl) bool
	walk = func(fn *ast.FuncDecl) bool {
		if seen[fn] || fn.Body == nil {
			return false
		}
		seen[fn] = true
		found := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if found || !ok {
				return !found
			}
			if id.Name == target {
				found = true
			} else if h, ok := s.funcs[id.Name]; ok && (id.Obj == nil || id.Obj.Decl == h) && walk(h) {
				found = true
			}
			return !found
		})
		return found
	}
	return walk(fn)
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

// sharedRegistryTests run in parallel and register projects in the shared
// home's registry on purpose: each under its own name, and the registry takes
// a lock for every write, so they cannot disturb one another.
var sharedRegistryTests = map[string]bool{
	"TestUIAttachAmbiguousNameListsIDs":             true,
	"TestUIAttachRefusesAnUnindexedProject":         true,
	"TestUIAttachWithoutArgumentOrTerminalFails":    true,
	"TestUIPrintURLJSON":                            true,
	"TestUIPrintURLNamesTheIDRegistrationWouldGive": true,
	"TestUIPrintURLNamesTheProjectPath":             true,
	"TestUIProjectsAttachDetach":                    true,
}

// parallelTestFirst reports whether fn's first statement is parallelTest(t):
// isolate, called after it, gives the test a project without setting the
// environment, and nothing earlier may change process-global state.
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
// environment or working-directory change, no package variable swapped, no
// file in the shared home. Parallel tests start only after every sequential
// test has finished, so they overlap only one another. isolate is the one
// helper followed no further: in a test marked by parallelTest it sets no
// environment (see isolate).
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
		if r := s.globalStateUse(fn, map[string]bool{"parallelTest": true, "isolate": true, "graphlumeBinary": true}); len(r) > 0 && !sharedRegistryTests[name] {
			t.Errorf("%s runs in parallel but touches process-global state: %s", name, strings.Join(r, "; "))
		}
	}
	if parallel < minParallelTests {
		t.Errorf("%d tests run in parallel, want at least %d: a default run fits its budget only with them", parallel, minParallelTests)
	}
}

// The analysis sees what it is meant to see.
func TestGlobalStateUseFindsEnvAndPackageVariables(t *testing.T) {
	parallelTest(t)
	s := loadTestSources(t)
	if r := strings.Join(s.globalStateUse(s.funcs["isolate"], nil), "|"); !strings.Contains(r, "isolate calls Setenv") {
		t.Errorf("isolate: %v, want its Setenv", r)
	}
	if r := s.globalStateUse(s.funcs["parallelTest"], nil); len(r) != 0 {
		t.Errorf("parallelTest: %v, want nothing", r)
	}
	r := strings.Join(s.globalStateUse(s.funcs["TestMain"], nil), "|")
	for _, want := range []string{"TestMain assigns startDetached", "TestMain calls Setenv"} {
		if !strings.Contains(r, want) {
			t.Errorf("TestMain: %v, want %q", r, want)
		}
	}
}
