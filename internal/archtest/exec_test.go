package archtest

import (
	"go/ast"
	"go/constant"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 6: no program is run by a name this package did not fix.
//
// exec.Command, exec.CommandContext, os.StartProcess, syscall.Exec and
// syscall.ForkExec are flagged when the program they run is not a string
// constant. A constant ("git", "go", "ps") is a fixed program found on PATH.
// Anything else (a path from exec.LookPath, a field, a parameter) must be on
// the allow-list, which says where the name comes from and what limits it.
// The indexer runner (internal/indexer.ExecRunner) is the general path: it takes
// an absolute executable path that its callers found with LookPath or
// installed themselves, and records every run.
//
// Maintainer tools under scripts/ are not covered (see maintainerTool).
// Only the files built for the host platform are loaded; the Windows-only
// calls (taskkill, tasklist, rundll32) run constant names.

var execAllow = allowList{
	"internal/indexer.ExecRunner.Run":  "the indexer runner: an absolute executable path its callers resolved or installed, argv never repository-derived",
	"internal/indexer.bashBefore44":    "the bash found on PATH by LookPath, run with a constant script that prints its version",
	"internal/cli.execSetupRunner.Run": "argv[0] comes from indexer.SetupItems' compile-time tables, resolved with LookPath",
	"internal/cli.spawnEnricherAt":     "this graphlume binary (os.Executable), re-run with fixed arguments",
	"internal/cli.spawnIndexRebuild":   "this graphlume binary (os.Executable), re-run as auto-index with fixed arguments",
	"internal/cli.spawnEmbedder":       "this graphlume binary (os.Executable), re-run with fixed arguments",
	"internal/cli.runIndexChild":       "this graphlume binary (os.Executable), re-run as `index` with fixed arguments",
	"internal/cli.spawnHub":            "this graphlume binary (os.Executable), started with arguments built here",
	"internal/cli.spawnSharedServer":   "this graphlume binary (os.Executable), started as the shared server with arguments built here",
	"internal/cli.<service.go>":        "launchctl, systemctl or schtasks, constants at every call of runServiceTool",
	"internal/cli.slimRelay":           "this graphlume binary (os.Executable), re-run in place with its own arguments and a small runtime",
	"internal/cli.ghClient.run":        "gh as exec.LookPath(\"gh\") found it; arguments are fixed API paths",
	"internal/deps.runGo":              "the go command the caller named (default \"go\"), resolved with exec.LookPath",
	"internal/lsp.StartClient":         "a language server binary resolved with LookPath from the fixed server specs in probe.go",
	"internal/cli.shellTypeGLWith":     "the user's own login shell from $SHELL, only zsh or bash, asked by doctor only at a terminal and outside CI, with the constant script `type gl`, bounded to two seconds",
	"internal/tee.run":                 "the shell from hookShell (/bin/sh, sh on PATH, or on Windows Git's bash or sh), or with none found the command's own first word, running the command the user's own agent asked to run",
}

var execFuncs = map[string][]string{
	"os/exec": {"Command", "CommandContext"},
	"os":      {"StartProcess"},
	"syscall": {"Exec", "ForkExec"},
}

func execRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if maintainerTool(p) {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(p.TypesInfo, call)
			for pkg, names := range execFuncs {
				if !isPkgFunc(f, pkg, names...) {
					continue
				}
				i := 0
				if f.Name() == "CommandContext" {
					i = 1
				}
				if i >= len(call.Args) {
					continue
				}
				if tv := p.TypesInfo.Types[call.Args[i]]; tv.Value != nil && tv.Value.Kind() == constant.String {
					continue
				}
				out = append(out, finding{
					pos: p.Fset.Position(call.Pos()),
					key: placeKey(p, file, call.Pos()),
					msg: f.Pkg().Name() + "." + f.Name() + " runs a program named by " + exprText(call.Args[i]) + ", not a constant; go through the indexer runner or add an allow-list entry saying where the name comes from",
				})
			}
			return true
		})
	})
	return out
}

func exprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprText(x.X) + "." + x.Sel.Name
	}
	return "an expression"
}

func TestProgramsRunByFixedOrAllowedNames(t *testing.T) {
	execAllow.check(t, execRule(loadModule(t)))
}

func TestExecRuleCatchesPlantedCommands(t *testing.T) {
	pkgs := loadFixture(t, "exec")
	wantFindings(t, pkgs, execRule(pkgs))
}
