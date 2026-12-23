package archtest

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 10: no started program gets a PATH this package did not vouch for.
//
// A directory put on a child's PATH decides which programs the child runs
// when it runs anything by name. scip-python was once given the bin directory
// of a virtualenv found in the repository, so it ran the repository's python
// and pip; that now happens only with buildAllowed(LangPython). The rule
// flags every place that writes a PATH value into an environment, wherever
// that environment ends up (exec.Cmd.Env, indexer.Command.Env, or this
// process's own, which every child inherits):
//
//   - a string "PATH=" + value (the constant prefix "PATH=" on the left of a
//     concatenation);
//   - a constant "PATH=..." whose value is not an absolute path;
//   - a call to an environment helper, any function returning []string with
//     a constant "PATH" argument followed by the value (setEnv, prependEnv,
//     envWith-style helpers);
//   - os.Setenv("PATH", value).
//
// The value is vouched for when every operand of its concatenation is
// os.Getenv(...), a constant absolute path, a list-separator constant (or
// string(os.PathListSeparator)), or empty. Anything else (a directory found
// on disk, a field, a parameter) must be on the allow-list, whose reason says
// where the directory comes from and why the repository cannot choose it.
//
// Maintainer tools under scripts/ are not covered (see maintainerTool).

var subprocEnvAllow = allowList{
	"internal/indexer.Executor.command": "five PATH prepends: ManagedNodeBin (twice) is GraphLume's own Node install; gradleJDKHome picks among installedJDKHomes (system JDK locations; the repository's wrapper version only selects one); oldBashShim is under GraphLume's user dir; the python venv bin is added only when buildAllowed(LangPython) gave consent",
	"internal/indexer.probeCommand":     "ManagedNodeBin(): the bin directory of GraphLume's own managed Node install under the user's data dir",
	"internal/indexer.jvmEnv":           "the directories of the JDK, Maven and Gradle the toolchain probe found off PATH at fixed install locations (jvmToolLocations), never in the repository",
	"internal/cli.guidedSetup.carryOut": "it.PathAdd comes from indexer.SetupItems' compile-time tables (a toolchain's install directory), prepended to this process's PATH before the offered install command runs",
}

func subprocEnvRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if maintainerTool(p) {
			return
		}
		info := p.TypesInfo
		add := func(n ast.Node, msg string) {
			out = append(out, finding{pos: p.Fset.Position(n.Pos()), key: placeKey(p, file, n.Pos()), msg: msg})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BinaryExpr:
				if x.Op != token.ADD {
					return true
				}
				// The leftmost operand of a + chain: "PATH=" + a + b parses
				// as ("PATH=" + a) + b, so look for the constant prefix at
				// the bottom of the left spine and judge everything after it.
				left, rest := splitConcat(x)
				if s, ok := constString(info, left); ok && strings.HasPrefix(s, "PATH=") {
					if bad := unvouched(info, rest); bad != nil {
						add(x, "puts "+types.ExprString(bad)+" on a child's PATH; use os.Getenv(\"PATH\") or a constant absolute path, or add an allow-list entry saying where the directory comes from")
					}
					return false
				}
			case *ast.BasicLit:
				if s, ok := constString(info, x); ok && strings.HasPrefix(s, "PATH=") {
					if !vouchedConst(strings.TrimPrefix(s, "PATH=")) {
						add(x, "sets PATH to the relative "+quote(strings.TrimPrefix(s, "PATH="))+"; name absolute directories")
					}
				}
			case *ast.CallExpr:
				f := calledFunc(info, x)
				if f == nil {
					return true
				}
				if isPkgFunc(f, "os", "Setenv") && len(x.Args) == 2 {
					if s, ok := constString(info, x.Args[0]); ok && s == "PATH" {
						if bad := unvouched(info, []ast.Expr{x.Args[1]}); bad != nil {
							add(x, "os.Setenv puts "+types.ExprString(bad)+" on PATH for every child; add an allow-list entry saying where the directory comes from")
						}
					}
					return true
				}
				if !returnsStrings(f) {
					return true
				}
				for i := 0; i+1 < len(x.Args); i++ {
					if s, ok := constString(info, x.Args[i]); ok && s == "PATH" {
						if bad := unvouched(info, []ast.Expr{x.Args[i+1]}); bad != nil {
							add(x, f.Name()+" puts "+types.ExprString(bad)+" on a child's PATH; add an allow-list entry saying where the directory comes from")
						}
						break
					}
				}
			}
			return true
		})
	})
	return out
}

// splitConcat returns the leftmost operand of a + chain and the operands after
// it, in order.
func splitConcat(e ast.Expr) (ast.Expr, []ast.Expr) {
	b, ok := ast.Unparen(e).(*ast.BinaryExpr)
	if !ok || b.Op != token.ADD {
		return e, nil
	}
	left, rest := splitConcat(b.X)
	return left, append(rest, b.Y)
}

// unvouched returns the first operand of vals (each possibly a + chain) that
// is not a vouched-for PATH component, or nil.
func unvouched(info *types.Info, vals []ast.Expr) ast.Expr {
	for _, v := range vals {
		left, rest := splitConcat(v)
		for _, e := range append([]ast.Expr{left}, rest...) {
			if !vouchedOperand(info, e) {
				return e
			}
		}
	}
	return nil
}

func vouchedOperand(info *types.Info, e ast.Expr) bool {
	e = ast.Unparen(e)
	if tv := info.Types[e]; tv.Value != nil {
		switch tv.Value.Kind() {
		case constant.String:
			return vouchedConst(constant.StringVal(tv.Value))
		case constant.Int:
			return true // a rune constant: os.PathListSeparator, ':'
		}
	}
	if c, ok := e.(*ast.CallExpr); ok {
		if f := calledFunc(info, c); isPkgFunc(f, "os", "Getenv") {
			return true
		}
		// string(os.PathListSeparator): a conversion of a constant.
		if tv := info.Types[c.Fun]; tv.IsType() && len(c.Args) == 1 {
			return vouchedOperand(info, c.Args[0])
		}
	}
	return false
}

// vouchedConst: empty, a list separator, or every element absolute.
func vouchedConst(s string) bool {
	if s == "" || s == ":" || s == ";" {
		return true
	}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == ';' }) {
		if !absOnAnyOS(part) {
			return false
		}
	}
	return true
}

// absOnAnyOS reports whether p is absolute on this host, a Unix absolute
// path, or a Windows drive path (C:\ or C:/).
func absOnAnyOS(p string) bool {
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func constString(info *types.Info, e ast.Expr) (string, bool) {
	tv := info.Types[e]
	if tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

// returnsStrings reports whether f returns exactly a []string: the shape of an
// environment helper.
func returnsStrings(f *types.Func) bool {
	sig, ok := f.Type().(*types.Signature)
	if !ok || sig.Results().Len() != 1 {
		return false
	}
	s, ok := sig.Results().At(0).Type().Underlying().(*types.Slice)
	if !ok {
		return false
	}
	b, ok := s.Elem().Underlying().(*types.Basic)
	return ok && b.Kind() == types.String
}

func TestChildPATHIsVouchedFor(t *testing.T) {
	subprocEnvAllow.check(t, subprocEnvRule(loadModule(t)))
}

func TestSubprocEnvRuleCatchesPlantedPaths(t *testing.T) {
	pkgs := loadFixture(t, "subprocenv")
	wantFindings(t, pkgs, subprocEnvRule(pkgs))
}
