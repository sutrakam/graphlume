package archtest

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/packages"
)

// modulePath is the import path of the module under test.
const modulePath = "github.com/satyendrakumarsingh/graphlume"

// moduleRoot is the module directory, relative to this package.
const moduleRoot = "../.."

const loadMode = packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
	packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports

var (
	moduleOnce sync.Once
	modulePkgs []*packages.Package
	moduleErr  error
)

// loadModule type-checks every non-test package of the module once per test
// binary. Packages with type errors are kept: another change in progress can
// leave one broken, and the rules still see its syntax.
func loadModule(t *testing.T) []*packages.Package {
	t.Helper()
	if testing.Short() {
		t.Skip("loads and type-checks the whole module")
	}
	moduleOnce.Do(func() {
		modulePkgs, moduleErr = load(moduleRoot, "./...")
	})
	if moduleErr != nil {
		t.Fatal(moduleErr)
	}
	logErrors(t, modulePkgs)
	return modulePkgs
}

// loadFixture type-checks one fixture package under testdata/. A fixture must
// compile: a fixture with a type error would let a rule pass on missing type
// information rather than on its own logic.
func loadFixture(t *testing.T, dir string) []*packages.Package {
	t.Helper()
	pkgs, err := load(".", "./testdata/"+dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		for _, e := range p.Errors {
			t.Fatalf("fixture %s does not compile: %v", dir, e)
		}
	}
	return pkgs
}

func load(dir string, patterns ...string) ([]*packages.Package, error) {
	cfg := &packages.Config{Mode: loadMode, Dir: dir, Tests: false}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, err
	}
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no packages matched %v in %s", patterns, dir)
	}
	return pkgs, nil
}

func logErrors(t *testing.T, pkgs []*packages.Package) {
	t.Helper()
	for _, p := range pkgs {
		for _, e := range p.Errors {
			t.Logf("type information may be incomplete: %s: %v", p.PkgPath, e)
		}
	}
}

// finding is one place a rule is broken.
type finding struct {
	pos token.Position
	// key names the place for the allow-list: "pkgpath.Func" or
	// "pkgpath.Func@file.go" (see placeKey).
	key string
	msg string
}

func (f finding) String() string {
	return fmt.Sprintf("%s:%d: %s [%s]", rel(f.pos.Filename), f.pos.Line, f.msg, f.key)
}

// rel shortens a file name to its path inside the module.
func rel(file string) string {
	if i := strings.Index(file, "/internal/"); i >= 0 {
		return file[i+1:]
	}
	if i := strings.Index(file, "/cmd/"); i >= 0 {
		return file[i+1:]
	}
	return filepath.Base(file)
}

// allowList maps a place key (see placeKey) to the reason it is exempt.
type allowList map[string]string

// exportOptional names the allow-list keys for code the public export leaves
// out (scripts/publish-exclude.txt), each with the file that holds it. Where
// that file is absent, as in the export, the entry may match nothing.
var exportOptional = map[string]string{
	"internal/cli.runStudio": "internal/cli/studio.go",
}

// check reports every finding not on the allow-list, and every allow-list
// entry that matched nothing, so a stale exemption is removed with the code
// it exempted.
func (a allowList) check(t *testing.T, found []finding) {
	t.Helper()
	sort.Slice(found, func(i, j int) bool {
		if found[i].pos.Filename != found[j].pos.Filename {
			return found[i].pos.Filename < found[j].pos.Filename
		}
		return found[i].pos.Line < found[j].pos.Line
	})
	used := map[string]bool{}
	for _, f := range found {
		if _, ok := a[f.key]; ok {
			used[f.key] = true
			continue
		}
		t.Error(f.String())
	}
	for k := range a {
		if !used[k] {
			if f, ok := exportOptional[k]; ok {
				if _, err := os.Stat(filepath.Join(moduleRoot, f)); err != nil {
					continue
				}
			}
			t.Errorf("allow-list entry %q matches nothing; remove it", k)
		}
	}
}

// wantFindings fails unless the fixture produced findings at exactly the
// lines marked with a "// want" comment, so a planted violation that the rule
// stops seeing, or a clean line it starts flagging, fails the test.
func wantFindings(t *testing.T, pkgs []*packages.Package, found []finding) {
	t.Helper()
	want := map[string]bool{}
	for _, p := range pkgs {
		for _, f := range p.Syntax {
			for _, cg := range f.Comments {
				for _, c := range cg.List {
					if strings.HasPrefix(c.Text, "// want") {
						pos := p.Fset.Position(c.Pos())
						want[fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)] = true
					}
				}
			}
		}
	}
	if len(want) == 0 {
		t.Fatal("fixture marks no violation with // want")
	}
	got := map[string]bool{}
	for _, f := range found {
		got[fmt.Sprintf("%s:%d", filepath.Base(f.pos.Filename), f.pos.Line)] = true
	}
	for k := range want {
		if !got[k] {
			t.Errorf("planted violation at %s was not reported", k)
		}
	}
	for _, f := range found {
		if !want[fmt.Sprintf("%s:%d", filepath.Base(f.pos.Filename), f.pos.Line)] {
			t.Errorf("reported a line not marked // want: %s", f)
		}
	}
}

// eachFunc calls fn for every function body in the packages, with the
// function's place key. Function literals belong to the declaration they are
// written in.
func eachFunc(pkgs []*packages.Package, fn func(p *packages.Package, file *ast.File, decl *ast.FuncDecl)) {
	for _, p := range pkgs {
		for _, f := range p.Syntax {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					fn(p, f, fd)
				}
			}
		}
	}
}

// maintainerTool reports whether p is a program under scripts/: tools a
// maintainer runs with go run (benchmarks, manifest generators), which are
// not built into the graphlume binary. The process and network rules do not
// cover them.
func maintainerTool(p *packages.Package) bool {
	return strings.HasPrefix(p.PkgPath, modulePath+"/scripts/")
}

// eachFile calls fn for every file of the packages.
func eachFile(pkgs []*packages.Package, fn func(p *packages.Package, file *ast.File)) {
	for _, p := range pkgs {
		for _, f := range p.Syntax {
			fn(p, f)
		}
	}
}

// placeKey names the declaration enclosing pos: "pkg.Func", "pkg.Type.Method",
// or "pkg.<file.go>" for code outside a function (a package-level var). The
// package is the import path with the module prefix trimmed.
func placeKey(p *packages.Package, file *ast.File, pos token.Pos) string {
	pkg := strings.TrimPrefix(p.PkgPath, modulePath+"/")
	for _, d := range file.Decls {
		if pos < d.Pos() || pos >= d.End() {
			continue
		}
		if fd, ok := d.(*ast.FuncDecl); ok {
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				return pkg + "." + recvName(fd.Recv.List[0].Type) + "." + fd.Name.Name
			}
			return pkg + "." + fd.Name.Name
		}
	}
	return pkg + ".<" + filepath.Base(p.Fset.Position(pos).Filename) + ">"
}

func recvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return recvName(x.X)
	case *ast.IndexExpr:
		return recvName(x.X)
	case *ast.IndexListExpr:
		return recvName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return "?"
}

// calledFunc is the package-level function or method a call invokes, or nil.
func calledFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	var id *ast.Ident
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		id = fn
	case *ast.SelectorExpr:
		id = fn.Sel
	case *ast.IndexExpr:
		return calledFunc(info, &ast.CallExpr{Fun: fn.X})
	default:
		return nil
	}
	f, _ := info.Uses[id].(*types.Func)
	return f
}

// isPkgFunc reports whether f is the package-level function pkg.name.
func isPkgFunc(f *types.Func, pkg string, names ...string) bool {
	if f == nil || f.Pkg() == nil || f.Pkg().Path() != pkg {
		return false
	}
	if sig, ok := f.Type().(*types.Signature); !ok || sig.Recv() != nil {
		return false
	}
	for _, n := range names {
		if f.Name() == n {
			return true
		}
	}
	return false
}

// isNamed reports whether t, or what it points to, is the named type pkg.name.
func isNamed(t types.Type, pkg, name string) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return false
	}
	return n.Obj().Pkg().Path() == pkg && n.Obj().Name() == name
}

func TestLoadModule(t *testing.T) {
	pkgs := loadModule(t)
	n := 0
	for _, p := range pkgs {
		n += len(p.Syntax)
	}
	t.Logf("%d packages, %d files", len(pkgs), n)
}
