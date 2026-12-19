package archtest

import (
	"go/ast"
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 15: no subprocess inherits this process's whole environment.
//
// A program started over repository content (an indexer, a language server,
// a Node helper) runs the repository's build files and plugins, so whatever
// environment it gets, the repository's code can read: tokens, cloud keys,
// GraphLume's own settings. internal/childenv.For builds an allow-listed
// environment with credentials always stripped. The rule flags every use of
// os.Environ outside internal/childenv, a call or a function value, since
// almost every one ends up as a child's environment.
//
// The allow-list holds the uses whose child is not started over repository
// content, or needs credentials to do its job; each reason says which.
// Maintainer tools under scripts/ are not covered (see maintainerTool).

var osEnvironAllow = allowList{
	"internal/gitexec.Command":                               "git needs the user's SSH agent, credential helpers and GIT_* settings to reach remotes; gitexec turns the repository-chosen hooks, filters and fsmonitor off instead",
	"internal/gitexec.filterDrivers":                         "git config reads driver names and runs no program; same environment as gitexec.Command",
	"internal/cli.slimRelay":                                 "the stdio relay re-runs itself in place (same process, same binary), so it keeps its own environment, with runtime settings added",
	"internal/cli.restoreRelayProcessEnv":                    "reads this process's own environment to put the user's values back into it; nothing is handed to a child here",
	"internal/cli.ghClient.run":                              "gh fetches CI artifacts and needs GH_TOKEN or GITHUB_TOKEN to authenticate; it runs no repository content",
	"internal/cli.execSetupRunner.Run":                       "an install command the user accepted in guided setup (a package manager), which may need a registry token; it runs no repository content",
	"internal/cli.listModules":                               "go list -m over the user's own module with GOTOOLCHAIN=local; private-module settings and netrc credentials decide which modules resolve, and go list runs none of the repository's code",
	"internal/cli.goCommandEnv":                              "as internal/cli.listModules: the go command over the user's module for third-party sources",
	"internal/cli.newGoTool":                                 "go build of the user's own module during a move refactor the user asked for, with GOPROXY=off; private-module settings in the environment decide how it resolves",
	"internal/deps.offlineEnv":                               "go list for dependency facts with GOFLAGS, GOPROXY=off, GOTOOLCHAIN=local and GOVCS forced; it runs none of the repository's code",
	"internal/deps.sitePackages":                             "reads VIRTUAL_ENV from the environment; nothing is started",
	"internal/indexer.goEnv":                                 "go install of a pinned indexer with checksum verification forced; the scip-go run itself gets childenv.For through goEnvFrom",
	"internal/indexer.rustupWhich":                           "a rustup lookup run from the temporary directory with RUSTUP_AUTO_INSTALL=0; no repository content",
	"internal/indexer.probeCommand":                          "toolchain version probes with GOTOOLCHAIN=local, GOPROXY=off and RUSTUP_AUTO_INSTALL=0; no repository content",
	"internal/indexer.Executor.dockerJavaCommand":            "the docker CLI, which needs DOCKER_HOST, DOCKER_CONFIG and its credential helpers; the container gets only the -e values the argv lists",
	"internal/indexer.Executor.dockerNodeCommand":            "as internal/indexer.Executor.dockerJavaCommand",
	"internal/indexer.Executor.javaToolsFetch":               "the docker CLI fetching a JDK into GraphLume's own tools directory, in a container that mounts no repository; it needs DOCKER_HOST, DOCKER_CONFIG and its credential helpers, and the container gets only the -e values the argv lists",
	"internal/indexer.Provisioner.credentialHelperPreflight": "a docker credential helper listing; it needs the user's keychain environment and runs no repository content",
	"internal/indexer.Provisioner.dockerPull":                "docker pull of a pinned indexer image, which may need registry credentials; no repository content",
	"internal/indexer.Provisioner.npmInstall":                "npm installing pinned indexer tarballs with --ignore-scripts, which may need a private registry token; no repository content",
	"internal/indexer.Provisioner.npmCIInstall":              "as internal/indexer.Provisioner.npmInstall, from GraphLume's own lockfile",
	"internal/indexer.Provisioner.packVerified":              "npm pack of a pinned indexer with --ignore-scripts, which may need a private registry token; no repository content",
	"internal/indexer.Provisioner.nugetInstall":              "dotnet installing a pinned, checksum-verified indexer package from a scratch directory; no repository content",
}

func osEnvironRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath == modulePath+"/internal/childenv" || maintainerTool(p) {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || id.Name != "Environ" {
				return true
			}
			f, ok := p.TypesInfo.Uses[id].(*types.Func)
			if !ok || f.Pkg() == nil || f.Pkg().Path() != "os" {
				return true
			}
			out = append(out, finding{
				pos: p.Fset.Position(id.Pos()), key: placeKey(p, file, id.Pos()),
				msg: "os.Environ hands this process's whole environment, credentials included, to a child; use childenv.For",
			})
			return true
		})
	})
	return out
}

func TestArchNoOsEnvironToSubprocess(t *testing.T) {
	osEnvironAllow.check(t, osEnvironRule(loadModule(t)))
}

func TestOsEnvironRuleCatchesPlantedEnvs(t *testing.T) {
	pkgs := loadFixture(t, "childenv")
	wantFindings(t, pkgs, osEnvironRule(pkgs))
}
