package archtest

import (
	"go/ast"
	"path"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 14: git runs only through internal/gitexec.
//
// A repository can make git run programs it names: an fsmonitor hook, a
// filter driver, submodule recursion. internal/gitexec.Command turns them all
// off; a git started any other way keeps them on. The rule flags, outside
// internal/gitexec, every exec.Command or exec.CommandContext whose program
// is a constant naming git ("git", "git.exe", or a path ending in one), and
// every exec.LookPath("git"), since a resolved path is how a run slips past
// the constant check (use gitexec.Path to ask whether git is installed).
//
// Tests are not loaded, so fixtures that set a repository up with plain git
// are not covered; maintainer tools under scripts/ are not either.

var gitExecAllow = allowList{}

// gitexecPkg is the one package allowed to start git.
const gitexecPkg = modulePath + "/internal/gitexec"

func isGitProgram(name string) bool {
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	return base == "git" || strings.EqualFold(base, "git.exe")
}

func gitExecRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath == gitexecPkg || maintainerTool(p) {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(p.TypesInfo, call)
			if !isPkgFunc(f, "os/exec", "Command", "CommandContext", "LookPath") {
				return true
			}
			i := 0
			if f.Name() == "CommandContext" {
				i = 1
			}
			if i >= len(call.Args) {
				return true
			}
			if name, ok := constString(p.TypesInfo, call.Args[i]); ok && isGitProgram(name) {
				msg := "exec." + f.Name() + " starts git directly, with the repository's fsmonitor hook and filter drivers on; use gitexec.Command"
				if f.Name() == "LookPath" {
					msg = "exec.LookPath resolves git for a run that bypasses internal/gitexec; use gitexec.Path or gitexec.Command"
				}
				out = append(out, finding{pos: p.Fset.Position(call.Pos()), key: placeKey(p, file, call.Pos()), msg: msg})
			}
			return true
		})
	})
	return out
}

func TestArchNoDirectGitExec(t *testing.T) {
	gitExecAllow.check(t, gitExecRule(loadModule(t)))
}

func TestGitExecRuleCatchesPlantedRuns(t *testing.T) {
	pkgs := loadFixture(t, "gitexec")
	wantFindings(t, pkgs, gitExecRule(pkgs))
}
