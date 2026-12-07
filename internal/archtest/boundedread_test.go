package archtest

import (
	"go/ast"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 11: reads of repository-controlled files are bounded and refuse
// devices.
//
// A file the repository controls can be a gigabyte, a symbolic link to
// /dev/zero, or a FIFO that blocks the reader forever. The bounded way to
// read one is security.ReadFileContained (or pipeline.readRegular over it),
// security.ReadRegularFile for a file found by a fixed name,
// or the pattern config.loadRepoConfig follows: a regular-file check before
// the open and io.LimitReader on the read. In the packages that read
// repository files while indexing, the rule flags:
//
//   - os.ReadFile, ioutil.ReadFile and (*os.Root).ReadFile: unbounded, and
//     they open a FIFO or device like any file;
//   - io.ReadAll (or ioutil.ReadAll) of an *os.File that is not wrapped in
//     io.LimitReader;
//   - io.ReadAll(io.LimitReader(f, n)) of an *os.File in a function that
//     makes no regular-file check: no call to a method IsRegular and no call
//     to a function whose name contains "Regular"/"regular" (readRegular,
//     regularIn, openRegular).
//
// The packages are the indexing pipeline and the producers it runs
// (boundedReadPkgs). internal/cli is left out on purpose: most of its reads
// are of files the operator named on the command line or GraphLume's own
// state, and covering it would make the allow-list unreviewable; its repo
// config loaders are in internal/config, which is covered. Reads of files
// GraphLume itself wrote, or that belong to the user or the toolchain rather
// than to the repository, are on the allow-list with that reason.

var boundedReadPkgs = []string{
	"internal/pipeline",
	"internal/indexer",
	"internal/resolve/gotypes",
	"internal/resolve/scip",
	"internal/resolve/scipimport",
	"internal/acquire/git",
	"internal/acquire/workspace",
	"internal/config",
}

var boundedReadAllow = allowList{
	// internal/pipeline
	"internal/pipeline.readSidecar":   "the compiler-cache sidecar GraphLume wrote under .graphlume",
	"internal/pipeline.fileDigest":    "a staged file named in GraphLume's own staging ledger",
	"internal/pipeline.recoverStaged": "GraphLume's own staging ledger",
	"internal/pipeline.SweepStaged":   "GraphLume's own staging ledger",
	"internal/pipeline.readBounded":   "bounded; reads the output file the Svelte driver GraphLume ran just wrote",
	// internal/indexer
	"internal/indexer.oldBashShim":            "GraphLume's own bash shim under its user directory",
	"internal/indexer.packPlatformOf":         "the manifest of a pack GraphLume unpacked into its own temporary directory",
	"internal/indexer.dockerCredentialHelper": "the Docker CLI's own config file under the user's home",
	"internal/indexer.jdkMajor":               "an installed JDK's release file at a fixed install location",
	"internal/indexer.packageVersionAt":       "package.json of an indexer package GraphLume installed, read through an os.Root of its install directory",
	"internal/indexer.readShippedManifest":    "the shipped-indexers manifest in the folder beside GraphLume's own binary",
	// internal/resolve/gotypes
	"internal/resolve/gotypes.rootSatisfies":    "the Go installation's own VERSION file",
	"internal/resolve/gotypes.exportCache.read": "GraphLume's own export-data cache",
	"internal/resolve/gotypes.loader.readAll":   "Go source of the toolchain or module cache, not the repository",
	// internal/acquire/git
	"internal/acquire/git.Repo.shallowSet": "fixed files (commondir, shallow) inside the repository's git directory",
	"internal/acquire/git.readHead":        "HEAD inside the git directory, through an os.Root",
	"internal/acquire/git.commonDir":       "commondir inside the git directory, through an os.Root",
	"internal/acquire/git.readLooseRef":    "a loose ref inside the git directory, through an os.Root",
	"internal/acquire/git.readPackedRefs":  "packed-refs inside the git directory, through an os.Root",
	// internal/acquire/workspace
	// internal/config
	"internal/config.loadUserConfig":     "the user's own config file under the OS config directory, never repository-derived",
	"internal/config.readUserDoc":        "the user's own config file (UserConfigPath)",
	"internal/config.readUserConfigFile": "the user's own config file (UserConfigPath)",
}

func boundedReadRule(pkgs []*packages.Package, covered []string) []finding {
	in := map[string]bool{}
	for _, c := range covered {
		in[c] = true
	}
	var out []finding
	eachFunc(pkgs, func(p *packages.Package, file *ast.File, decl *ast.FuncDecl) {
		if !in[p.PkgPath] && !in[strings.TrimPrefix(p.PkgPath, modulePath+"/")] {
			return
		}
		info := p.TypesInfo
		checksRegular := makesRegularCheck(info, decl.Body)
		add := func(n ast.Node, msg string) {
			out = append(out, finding{pos: p.Fset.Position(n.Pos()), key: placeKey(p, file, n.Pos()), msg: msg})
		}
		ast.Inspect(decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(info, call)
			switch {
			case isPkgFunc(f, "os", "ReadFile"), isPkgFunc(f, "io/ioutil", "ReadFile"), isRootReadFile(f):
				add(call, "reads a whole file unbounded, and a FIFO or device like any file; use readRegular / security.ReadFileContained, or a regular-file check and io.LimitReader")
			case isPkgFunc(f, "io", "ReadAll"), isPkgFunc(f, "io/ioutil", "ReadAll"):
				if len(call.Args) != 1 {
					return true
				}
				arg := ast.Unparen(call.Args[0])
				if lc, ok := arg.(*ast.CallExpr); ok && isPkgFunc(calledFunc(info, lc), "io", "LimitReader") && len(lc.Args) == 2 {
					if isNamed(info.TypeOf(lc.Args[0]), "os", "File") && !checksRegular {
						add(call, "bounds the read but never checks the file is regular; a FIFO blocks the open and a device the read")
					}
					return true
				}
				if isNamed(info.TypeOf(arg), "os", "File") {
					add(call, "reads an *os.File to the end, unbounded; wrap it in io.LimitReader after a regular-file check")
				}
			}
			return true
		})
	})
	return out
}

func isRootReadFile(f *types.Func) bool {
	if f == nil || f.Name() != "ReadFile" {
		return false
	}
	sig, ok := f.Type().(*types.Signature)
	return ok && sig.Recv() != nil && isNamed(sig.Recv().Type(), "os", "Root")
}

// makesRegularCheck reports whether body calls a method IsRegular, or a
// function whose name says it checks or reads a regular file.
func makesRegularCheck(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok {
			var name string
			switch fn := ast.Unparen(call.Fun).(type) {
			case *ast.SelectorExpr:
				name = fn.Sel.Name
			case *ast.Ident:
				name = fn.Name
			}
			if name == "IsRegular" || strings.Contains(name, "Regular") || strings.HasPrefix(name, "regular") {
				found = true
			}
		}
		return true
	})
	return found
}

func TestRepositoryReadsAreBounded(t *testing.T) {
	boundedReadAllow.check(t, boundedReadRule(loadModule(t), boundedReadPkgs))
}

func TestBoundedReadRuleCatchesPlantedReads(t *testing.T) {
	pkgs := loadFixture(t, "boundedread")
	wantFindings(t, pkgs, boundedReadRule(pkgs, []string{pkgs[0].PkgPath}))
}
