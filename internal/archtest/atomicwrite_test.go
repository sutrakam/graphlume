package archtest

import (
	"go/ast"
	"go/constant"
	"os"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 7: the CLI replaces a file's content atomically.
//
// A file the CLI writes into the user's repository (agent guidance, hook
// scripts, configuration, generated docs) is written to a temporary file in
// the same directory and renamed over the target, as writeFileAtomic does, so
// an editor, an agent or a second graphlume never reads half of it. In
// internal/cli the rule flags os.WriteFile, os.Create, and os.OpenFile that
// truncates or overwrites (O_TRUNC, or a write without O_APPEND or O_EXCL),
// unless the function it is in also renames (os.Rename): that is the
// temporary file of an atomic write. Everything else is on the allow-list
// with what it writes and why it need not be atomic.

const cliPkg = modulePath + "/internal/cli"

const (
	userOut = "the path the user named with --out (or the like), written once as a report; it may be /dev/stdout or a pipe, which a rename cannot replace"
	marker  = "a marker under .graphlume/ whose presence is what counts; a torn content is read as present"
	profile = "a diagnostic profile streamed to a path the person running the command chose"
)

var atomicAllow = allowList{
	"internal/cli.runGenerateBundle":           userOut,
	"internal/cli.newCICheckCmd":               userOut,
	"internal/cli.writePolicyResult":           userOut,
	"internal/cli.newPRImpactCmd":              userOut,
	"internal/cli.writeOutput":                 userOut,
	"internal/cli.runUIExport":                 userOut,
	"internal/cli.newPackCmd":                  userOut + "; the pack is streamed",
	"internal/cli.startPprof":                  profile,
	"internal/cli.stopPprof":                   profile,
	"internal/cli.startProfiling":              profile,
	"internal/cli.startResolveProfile":         profile,
	"internal/cli.newAutoIndexCmd":             marker + " (reindex.pending)",
	"internal/cli.enrichRun":                   marker + " (the enricher's rerun request, empty)",
	"internal/cli.hubEnricher.Start":           marker + " (the enricher's rerun request, empty)",
	"internal/cli.editRefresher.leaderPass":    marker + " (reindex.pending)",
	"internal/cli.editRefresher.followerCheck": marker + " (reindex.pending)",
	"internal/cli.nameHolder":                  "the lock's .pid note under .graphlume/, read only to name the holder in a message",
	"internal/cli.captureReadResponse":         "a new debug capture under .graphlume/ with a name of its own, never a file someone else reads while it is written",
	"internal/cli.writeOverlay":                "files in a private scratch directory made for one go -overlay build check",
	"internal/cli.ghClient.run":                "a download from gh into a temporary file the caller verifies before it moves anything into place",
	"internal/cli.spawnHub":                    "the hub's log in ~/.graphlume, truncated for the new hub; not in the repository",
	// Files owned by another change in progress; not edited here.
	"internal/cli.writeIfAbsent": "commands.go (owned by another change): creates a missing one-line .gitignore in a directory GraphLume made; it never rewrites an existing file",
	"internal/cli.copyFile":      "indexer_setup.go (owned by another change): copies a built file into the project directory in place; reported, it should use writeFileAtomic",
}

func atomicWriteRule(pkgs []*packages.Package, pkgPath string) []finding {
	var out []finding
	eachFunc(pkgs, func(p *packages.Package, file *ast.File, fd *ast.FuncDecl) {
		if p.PkgPath != pkgPath {
			return
		}
		var writes []*ast.CallExpr
		renames := false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(p.TypesInfo, call)
			switch {
			case isPkgFunc(f, "os", "Rename"):
				renames = true
			case isPkgFunc(f, "os", "WriteFile", "Create"):
				writes = append(writes, call)
			case isPkgFunc(f, "os", "OpenFile") && len(call.Args) == 3 && overwrites(p, call.Args[1]):
				writes = append(writes, call)
			}
			return true
		})
		if renames {
			return
		}
		for _, call := range writes {
			out = append(out, finding{
				pos: p.Fset.Position(call.Pos()),
				key: placeKey(p, file, call.Pos()),
				msg: "writes a file in place; use writeFileAtomic (a temporary file renamed over the target)",
			})
		}
	})
	return out
}

// overwrites reports whether an os.OpenFile flag truncates or writes over
// existing content. A flag that is not a constant counts.
func overwrites(p *packages.Package, flag ast.Expr) bool {
	tv := p.TypesInfo.Types[flag]
	if tv.Value == nil || tv.Value.Kind() != constant.Int {
		return true
	}
	v, ok := constant.Int64Val(tv.Value)
	if !ok {
		return true
	}
	if v&int64(os.O_TRUNC) != 0 {
		return true
	}
	writes := v&int64(os.O_WRONLY|os.O_RDWR) != 0
	return writes && v&int64(os.O_APPEND|os.O_EXCL) == 0
}

func TestCLIWritesFilesAtomically(t *testing.T) {
	atomicAllow.check(t, atomicWriteRule(loadModule(t), cliPkg))
}

func TestAtomicWriteRuleCatchesPlantedWrites(t *testing.T) {
	pkgs := loadFixture(t, "atomicwrite")
	wantFindings(t, pkgs, atomicWriteRule(pkgs, pkgs[0].PkgPath))
}
