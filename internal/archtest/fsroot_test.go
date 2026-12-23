package archtest

import (
	"go/ast"
	"path/filepath"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 2: the walk opens repository files only through the root helpers.
//
// walk.go, ignore.go and datadump.go in internal/acquire/fs reach repository
// content through an *os.Root (openRegular, readDirIn in rootopen.go), so no
// path component, a symbolic link swapped in included, leads outside the
// repository, and a FIFO does not block. The rule flags every call in those
// files to an os or path/filepath function that opens, lists, stats or
// resolves a path by name. os.OpenRoot, which makes the root, is allowed.

const fsPkg = modulePath + "/internal/acquire/fs"

// rootOnlyFiles are the files the rule covers.
var rootOnlyFiles = map[string]bool{"walk.go": true, "ignore.go": true, "datadump.go": true}

// pathFuncs are the functions that touch the file system by path name.
var pathFuncs = map[string][]string{
	"os": {"Open", "OpenFile", "ReadFile", "Stat", "Lstat", "ReadDir", "Readlink",
		"DirFS", "Create", "WriteFile", "Chdir", "OpenInRoot"},
	"path/filepath": {"EvalSymlinks", "Walk", "WalkDir", "Glob"},
	"io/ioutil":     {"ReadFile", "ReadDir"},
}

var fsRootAllow = allowList{
	"internal/acquire/fs.NewWalker":         "resolves and stats the root itself, before there is an os.Root to open through",
	"internal/acquire/fs.walkState.symlink": "resolves a link's target only to report why it was skipped; the target is never opened",
}

func fsRootRule(pkgs []*packages.Package, pkgPath string) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath != pkgPath || !rootOnlyFiles[filepath.Base(p.Fset.Position(file.Pos()).Filename)] {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(p.TypesInfo, call)
			for pkg, names := range pathFuncs {
				if isPkgFunc(f, pkg, names...) {
					out = append(out, finding{
						pos: p.Fset.Position(call.Pos()),
						key: placeKey(p, file, call.Pos()),
						msg: f.Pkg().Name() + "." + f.Name() + " reaches a repository path by name; go through the root (openRegular, readDirIn)",
					})
				}
			}
			return true
		})
	})
	return out
}

func TestWalkOpensThroughTheRoot(t *testing.T) {
	fsRootAllow.check(t, fsRootRule(loadModule(t), fsPkg))
}

func TestFSRootRuleCatchesPlantedOpens(t *testing.T) {
	pkgs := loadFixture(t, "fsroot")
	wantFindings(t, pkgs, fsRootRule(pkgs, pkgs[0].PkgPath))
}
