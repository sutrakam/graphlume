package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sutrakam/graphlume/internal/childenv"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/errs"
	"github.com/sutrakam/graphlume/internal/janitor"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/security"
)

// Execution is the outcome of running one indexer over one project.
type Execution struct {
	Project Project
	Indexer Indexer

	// IndexPath is the .scip file, ready for scip.Ingester.IngestFile. Empty
	// when the run failed.
	IndexPath string

	// Bytes is the size of that file. Zero bytes with exit code 0 is a real
	// failure mode for these tools and the caller should treat it as one.
	Bytes int64

	Argv     []string
	ExitCode int
	Duration time.Duration
	// PeakRSS is the indexer's peak resident memory in bytes, when the OS
	// reports it (0 otherwise): what decides how many can run at once.
	PeakRSS  int64
	TimedOut bool

	// Diagnostic is a bounded excerpt of the tool's output, kept only for a
	// failed run. It may contain fragments of source code, so it belongs in a
	// message shown to the user who asked for the index — never in a log file
	// and never in errs.Fields.
	Diagnostic string
}

// Executor runs indexers.
type Executor struct {
	Runner Runner
	Audit  AuditSink

	// InstalledGo is the release of the go command on PATH ("go1.24.2"),
	// empty when unknown. scip-go runs with it unless a project needs newer.
	InstalledGo string

	// Log receives the notice that names a Go release before scip-go makes
	// the go command download it. Nil discards it.
	Log *slog.Logger

	// MountLocalArtifacts gives a containerised build the invoking user's
	// artifact cache. Off unless user config asked for it; see
	// config.UserConfig for what it costs.
	MountLocalArtifacts bool

	// ContainerWorkcopy is config accuracy.indexers.container_workcopy.
	ContainerWorkcopy bool
	// JavaOffline is config accuracy.indexers.java_offline.
	JavaOffline bool
	// JavaNetwork is config accuracy.indexers.java_network: the user's
	// opt-in to a network for the containerised Java build. Off, the
	// container runs with --network=none.
	JavaNetwork bool
	// NoDownloads is set when GRAPHLUME_OFFLINE or a restriction forbids
	// network downloads. scip-go then runs the Go command with GOPROXY=off,
	// so loading packages reads the module cache and never fetches a module.
	NoDownloads bool
	// ManagedNodeBin is the bin directory of a managed Node, put first on
	// PATH for the native TypeScript and Python indexers.
	ManagedNodeBin string

	// Timeout bounds one indexer. This is config.Config.IndexerTimeout: a
	// Gradle build on a cold cache genuinely takes minutes, and the user is the
	// only one who knows how many they are willing to wait.
	Timeout time.Duration

	// RunnerKind is "native" or "docker"; Containers overrides it to docker
	// for the languages it names.
	RunnerKind string
	Containers map[Language]bool
	// Toolchain is what the plan probed; a native Java run is given the JDK,
	// Maven and Gradle it found off PATH.
	Toolchain Toolchain

	// AllowRepoBuild is the user's opt-in to running the repository's own
	// build. For Rust it decides whether build scripts and procedural macros
	// are switched off.
	AllowRepoBuild bool

	// BuildAllowedFor is the per-language consent recorded in the user
	// config (accuracy.indexers.repo_builds). Consent to Java's build is not
	// consent to C++'s. Nil means none recorded.
	BuildAllowedFor func(Language) bool

	// Restrictions are the tighten-only limits the plan carried (OS policy,
	// environment, user config, repository config). A layer that forbids
	// repository builds beats AllowRepoBuild and BuildAllowedFor, and it
	// refuses a containerised Java build too: Maven or Gradle in a container
	// still runs the repository's build scripts and plugins.
	Restrictions security.Restrictions

	// NodeHeapMB configures maximum old space size in MB for Node-based indexers (scip-python, scip-typescript).
	NodeHeapMB int

	// PassEnv is config indexers.pass_env: variables the user wants passed to
	// every indexer beyond childenv's allow-list. Credentials are stripped
	// whatever it says.
	PassEnv []string

	// ContainerMemory and ContainerCPUs are config
	// accuracy.indexers.container_memory and container_cpus: the --memory and
	// --cpus every indexer container runs with. Empty means
	// DefaultContainerMemory and DefaultContainerCPUs.
	ContainerMemory string
	ContainerCPUs   string

	// rust is the copy of the Rust sources the runs share; see rustCopy.
	rust struct {
		once sync.Once
		dir  string
		err  error
	}
}

// rustCopy is the copyRustTree of repoRoot, made at the first call. Close
// removes it.
func (e *Executor) rustCopy(repoRoot, outDir string) (string, error) {
	e.rust.once.Do(func() {
		e.rust.dir, e.rust.err = os.MkdirTemp(outDir, "rust-src-")
		if e.rust.err == nil {
			e.rust.err = copyRustTree(repoRoot, e.rust.dir)
		}
	})
	return e.rust.dir, e.rust.err
}

// Close removes what the runs shared.
func (e *Executor) Close() {
	if e.rust.dir != "" {
		_ = os.RemoveAll(e.rust.dir)
	}
}

// DefaultContainerMemory and DefaultContainerCPUs bound an indexer container
// when the user config sets no limit of its own.
const (
	DefaultContainerMemory = "4g"
	DefaultContainerCPUs   = "2"
)

// containerLimits is the --memory and --cpus pair for an indexer container.
func (e *Executor) containerLimits() []string {
	mem, cpus := strings.TrimSpace(e.ContainerMemory), strings.TrimSpace(e.ContainerCPUs)
	if mem == "" {
		mem = DefaultContainerMemory
	}
	if cpus == "" {
		cpus = DefaultContainerCPUs
	}
	return []string{"--memory=" + mem, "--cpus=" + cpus}
}

// OutputDir creates the one directory this package writes to.
//
// It is under os.TempDir and owned by this process. Nothing GraphLume produces
// is written into the repository, so indexing a repository never dirties a
// working tree or, worse, overwrites a file in it. (A Java build still writes
// its own target/ — that is Maven's doing and refusing it would mean refusing
// exact Java altogether.)
func OutputDir() (string, error) {
	dir, _, err := janitor.MkdirTemp("", "graphlume-scip-")
	if err != nil {
		return "", errs.Wrap(errs.KindInternal, "indexer.OutputDir", err)
	}
	return dir, nil
}

// partialIndexSuffix ends the name an indexer writes to. It keeps the .scip
// ending, from which scip-java chooses the format.
const partialIndexSuffix = ".partial.scip"

// Run executes one indexer and returns the index it produced.
//
// The repository directory crosses into the subprocess as Command.Dir, never as
// an argument. Every argument below is either a compile-time constant or a path
// this package constructed inside its own temp directory.
func (e *Executor) Run(ctx context.Context, inst Installed, p Project, repoRoot, outDir string) (Execution, error) {
	if !filepath.IsAbs(repoRoot) || !filepath.IsAbs(outDir) {
		return Execution{}, errs.New(errs.KindInvalid, "indexer.Run",
			"repository root and output directory must be absolute")
	}
	rel, err := sanitizeRel(p.Dir)
	if err != nil {
		return Execution{}, errs.Wrap(errs.KindInvalid, "indexer.Run", err)
	}
	// The plan already gates these, but Run is what executes, so it checks
	// again and fails closed: no route to Run can start a build nobody agreed
	// to, nor one a restriction forbids (in a container or not).
	if err := repoBuildForbidden(e.Restrictions, p.Language); err != nil {
		return Execution{}, errs.Wrap(errs.KindInvalid, "indexer.Run", err)
	}
	if needsBuildConsent(p.Language, e.kindFor(p.Language)) && !e.buildAllowed(p.Language) {
		return Execution{}, errs.Wrap(errs.KindInvalid, "indexer.Run",
			fmt.Errorf("%w: %s", ErrRepoBuildNotAllowed, p.Language))
	}
	projectDir := repoRoot
	if rel != "" {
		projectDir = filepath.Join(repoRoot, filepath.FromSlash(rel))
	}
	// The tool writes beside the index an earlier run left, which is replaced
	// only by a complete new one: a run that fails or is killed costs nothing
	// that was there before it.
	finalPath := filepath.Join(outDir, slugFor(p)+".scip")
	indexPath := filepath.Join(outDir, slugFor(p)+partialIndexSuffix)
	if err := os.Remove(indexPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Execution{}, errs.Wrap(errs.KindInternal, "indexer.Run", err)
	}
	defer func() { _ = os.Remove(indexPath) }()

	// Maven runs `clean`, which must never touch the user's target/: build
	// in a disposable copy. Paths in the index are relative to the project,
	// so the copy indexes the same names (javacopy.go).
	if inst.Indexer == SCIPJava && javaBuildTool(p) == "maven" {
		copyRoot := filepath.Join(outDir, slugFor(p)+"-src")
		if err := copyJavaTree(repoRoot, copyRoot); err != nil {
			_ = os.RemoveAll(copyRoot)
			return Execution{}, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("%w: %w", errNoJavaCopy, err))
		}
		defer func() { _ = os.RemoveAll(copyRoot) }()
		repoRoot = copyRoot
		projectDir = repoRoot
		if rel != "" {
			projectDir = filepath.Join(repoRoot, filepath.FromSlash(rel))
		}
	}

	if inst.Indexer == SCIPRustAnalyzer && !e.buildAllowed(LangRust) {
		copyRoot, err := e.rustCopy(repoRoot, outDir)
		if err != nil {
			return Execution{}, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("copy the Rust sources: %w", err))
		}
		repoRoot = copyRoot
		projectDir = filepath.Join(repoRoot, filepath.FromSlash(rel))
	}

	cmd, err := e.command(inst, p, rel, projectDir, repoRoot, outDir, indexPath)
	if err != nil {
		return Execution{}, err
	}
	cmd.Timeout = e.timeout()
	if cmd.cleanup != nil {
		defer cmd.cleanup()
	}

	var res Result
	var runErr error
	fetched := true
	if cmd.fetch != nil {
		// What the indexer needs from the network (the pinned Node package,
		// the JDKs scip-java's container runs the build on) is fetched by a
		// container that does not see the repository. Without it there is
		// nothing to run on the repository, so a failed fetch is the result
		// of this run.
		res, fetched, runErr = e.fetchTool(ctx, inst, p, cmd.fetch)
	}
	if fetched {
		res, runErr = e.Runner.Run(ctx, cmd)
		recordErr(e.Audit, ActionIndex, AuditRecord{
			Indexer: inst.Indexer, Language: p.Language, Result: res,
		}, runErr)
	}
	work := filepath.Join(outDir, slugFor(p))
	for attempt := 0; attempt < 3; attempt++ {
		retry, ok := fallbackCommand(inst, e.kindFor(p.Language), cmd, res, runErr, work, repoRoot)
		if !ok {
			break
		}
		cmd = retry
		res, runErr = e.Runner.Run(ctx, cmd)
		recordErr(e.Audit, ActionIndex, AuditRecord{
			Indexer: inst.Indexer, Language: p.Language, Result: res,
		}, runErr)
	}

	if inst.Indexer == SCIPJava && e.kindFor(p.Language) == RunnerDocker && e.ContainerWorkcopy && runErr == nil && res.ExitCode == 0 && !JVMHomeWarmed() {
		_ = MarkJVMHomeWarmed()
	}

	ex := Execution{
		Project:  p,
		Indexer:  inst.Indexer,
		Argv:     res.Argv,
		ExitCode: res.ExitCode,
		Duration: res.Duration,
		PeakRSS:  res.PeakRSS,
		TimedOut: res.TimedOut,
	}
	if runErr != nil {
		ex.Diagnostic = res.Diagnostic()
		// A timeout unwraps to context.DeadlineExceeded, which errs classifies
		// as KindCancelled — a run we stopped, not a fault to report as a bug.
		return ex, errs.Wrap(errs.KindOf(runErr), "indexer.Run",
			fmt.Errorf("%s on %s: %w", inst.Indexer, p, runErr)).
			WithField("language", string(p.Language)).
			WithField("project_dir", p.Dir)
	}
	if res.ExitCode != 0 {
		ex.Diagnostic = res.Diagnostic()
		if hint := failureHint(inst.Indexer, ex.Diagnostic); hint != "" {
			ex.Diagnostic = hint + "\n" + ex.Diagnostic
		}
		if res.ExitCode == 137 || res.Signal == syscall.SIGKILL {
			diag := "process terminated by Out-Of-Memory / SIGKILL (exit 137); consider increasing accuracy.indexers.node_heap_mb"
			if res.Signal == syscall.SIGKILL {
				diag = "killed by the system or by another process, most often for want of memory: close other programs and run it again"
			}
			if ex.Diagnostic != "" {
				ex.Diagnostic = diag + "\n" + ex.Diagnostic
			} else {
				ex.Diagnostic = diag
			}
		}
		// KindUnsupported: the tool ran and could not index this project. In
		// `auto` the caller degrades to heuristics; in `exact` it must fail.
		// Either way it is not a GraphLume bug and not retryable.
		return ex, errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%s %s for %s", inst.Indexer, res.ending(), p)).
			WithField("language", string(p.Language)).
			WithField("project_dir", p.Dir).
			WithField("exit_code", res.ExitCode)
	}

	info, statErr := os.Stat(indexPath)
	if statErr != nil {
		// Exit 0 and no output. Reporting success here would hand the caller a
		// path that does not exist, and a later "file not found" would look
		// like a GraphLume bug rather than an indexer that produced nothing.
		ex.Diagnostic = res.Diagnostic()
		return ex, errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%s reported success but wrote no index for %s", inst.Indexer, p)).
			WithField("language", string(p.Language)).
			WithField("project_dir", p.Dir)
	}
	if info.Size() == 0 {
		ex.Diagnostic = res.Diagnostic()
		return ex, errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%s reported success but wrote an empty (0-byte) index for %s", inst.Indexer, p)).
			WithField("language", string(p.Language)).
			WithField("project_dir", p.Dir)
	}
	// Exit 0 and an index with no documents. This is not a hypothetical: it is
	// how scip-go reports a module go/packages could not load, and it reached
	// import as "none of the index's 0 definition(s) matched a symbol in this
	// repository" — a message that blames the repository. See scipcontent.go.
	//
	// A file we cannot parse is reported as itself rather than as empty, and is
	// not treated as a reason to reject an index the tool says it wrote.
	hasDocs, scanErr := scipHasDocuments(indexPath)
	if scanErr != nil {
		ex.Diagnostic = res.Diagnostic()
		return ex, errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%s wrote an unreadable index for %s: %w", inst.Indexer, p, scanErr)).
			WithField("language", string(p.Language)).
			WithField("project_dir", p.Dir)
	}
	if !hasDocs {
		ex.Diagnostic = res.Diagnostic()
		return ex, emptyIndexError(inst.Indexer, p)
	}

	if err := os.Rename(indexPath, finalPath); err != nil {
		return ex, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("keep the index of %s: %w", p, err))
	}
	ex.IndexPath = finalPath
	ex.Bytes = info.Size()
	return ex, nil
}

func (e *Executor) timeout() time.Duration {
	if e.Timeout > 0 {
		return e.Timeout
	}
	return DefaultTimeout
}

// scipGoEnv is the environment scip-go runs with. Under a download
// restriction GOPROXY=off keeps go/packages from fetching the modules a
// go.mod requires: a module not in the cache is reported missing and its
// package indexed with less, as the built-in type check does. Without it,
// enrichment under GRAPHLUME_OFFLINE=1 downloaded the fixture's
// golang.org/x/net through the module proxy.
func (e *Executor) scipGoEnv(projectDir string) []string {
	env := goEnvFrom(childenv.For("go", e.PassEnv), "GOTOOLCHAIN="+e.goToolchain(projectDir))
	if e.NoDownloads {
		env = envWith(env, "GOPROXY=off")
	}
	return env
}

// command builds the argv for one indexer.
//
// Read this function as a list of what is NOT here. No --config flag pointing
// at a repository file. No project name taken from .graphlume.yml. No package
// manager install step: `npm install` and `mvn dependency:resolve` both execute
// repository-supplied code, so scip-typescript indexes whatever node_modules is
// already on disk and reports less rather than GraphLume running the repository's
// install hooks. And no interpolation anywhere — every element is appended as
// its own argv slot.
func (e *Executor) command(inst Installed, p Project, rel, projectDir, repoRoot, outDir, indexPath string) (Command, error) {
	switch inst.Indexer {
	case SCIPGo:
		return Command{
			Path: inst.Path,
			Args: []string{"--output", indexPath},
			Dir:  projectDir,
			// scip-go drives go/packages, which reads the repository's go.mod.
			// GOTOOLCHAIN must therefore be chosen by us, or a
			// `toolchain go1.99.9` line in an untrusted repository would make
			// the Go command download and execute a compiler of the
			// repository's choosing. It is also the reason Go indexing produced
			// nothing at all until now: see gotoolchain.go for the failure and
			// for why raising the pin to the project's `go` directive — and to
			// nothing else — keeps the guarantee.
			Env: e.scipGoEnv(projectDir),
		}, nil

	case SCIPTypeScript:
		if e.kindFor(p.Language) == RunnerDocker {
			return e.dockerNodeCommand(inst, p, rel, repoRoot, outDir, indexPath)
		}
		args := []string{"index", "--output", indexPath}
		if dir, ok := vueShadowStandIn(projectDir, filepath.Join(outDir, slugFor(p)+vueShadowDirSuffix)); ok {
			args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
		} else if !p.hasMarker("tsconfig.json") {
			standIn := filepath.Join(outDir, slugFor(p)+workspaceDirSuffix)
			if dir, ok := workspaceStandIn(projectDir, repoRoot, standIn); ok {
				// A workspace root that was never installed: one program
				// over every member, with each member's name mapped to its
				// source, so an import of a sibling package is followed.
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else if dir, ok := svelteStandIn(projectDir, repoRoot, standIn); ok {
				// A Svelte project: SvelteKit's $lib mapped (svelteStandIn).
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else if dir := filepath.Join(outDir, slugFor(p)+inferredDirSuffix); writeInferredTsconfig(dir, projectDir, projectDir) == nil {
				// What --infer-tsconfig decides, written beside the index
				// instead of into the user's project.
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else {
				// The output directory could not be written: the flag, as
				// before, whose tsconfig.json the staging ledger covers.
				args = append(args, "--infer-tsconfig")
			}
		}
		env := download.ChildEnv(childenv.For("node", e.PassEnv))
		if e.ManagedNodeBin != "" {
			env = prependEnv(env, "PATH", e.ManagedNodeBin, filepath.ListSeparator)
		}
		if e.NodeHeapMB > 0 {
			env = setEnv(env, "NODE_OPTIONS", fmt.Sprintf("--max-old-space-size=%d", e.NodeHeapMB))
		}
		return Command{Path: inst.Path, Args: args, Dir: projectDir, Env: env}, nil

	case SCIPPython:
		if e.kindFor(p.Language) == RunnerDocker {
			return e.dockerNodeCommand(inst, p, rel, repoRoot, outDir, indexPath)
		}
		args := []string{
			"index", "--output", indexPath,
			// Fixed literals. scip-python wants a project name and version,
			// and the tempting sources for them — package.json's "name",
			// pyproject.toml's [project], .graphlume.yml's project.name — are
			// all attacker-controlled strings that would land in an argv. The
			// name only labels the index, so a constant costs nothing.
			"--project-name", "graphlume-repository",
			"--project-version", "0.0.0",
		}
		env := download.ChildEnv(childenv.For("python", e.PassEnv))
		if e.ManagedNodeBin != "" {
			env = prependEnv(env, "PATH", e.ManagedNodeBin, filepath.ListSeparator)
		}
		// A virtualenv or a shared/common/lib directory found in the checkout
		// is repository content: putting its bin on PATH makes scip-python
		// run the repository's python and pip, and putting a directory on
		// PYTHONPATH makes the interpreter import a sitecustomize.py or .pth
		// file from it. That is running the repository's code, so it waits
		// for the same consent a repository build does. Without it the host's
		// own interpreter is used and package discovery is switched off with
		// --environment, because discovery runs pip with the project as its
		// working directory, where a planted pip package shadows the real one.
		repoEnv := e.buildAllowed(LangPython)
		hasVenvPip := false
		if venv := findPythonVenv(projectDir, repoRoot); repoEnv && venv != "" {
			env = setEnv(env, "VIRTUAL_ENV", venv)
			binDir := filepath.Join(venv, "bin")
			if fi, err := os.Stat(binDir); err != nil || !fi.IsDir() {
				binDir = filepath.Join(venv, "Scripts")
			}
			env = prependEnv(env, "PATH", binDir, filepath.ListSeparator)
			if exists(filepath.Join(binDir, "pip")) || exists(filepath.Join(binDir, "pip3")) || exists(filepath.Join(binDir, "pip.exe")) {
				hasVenvPip = true
			}
		}
		if pyPath := findPythonPath(projectDir, repoRoot); repoEnv && pyPath != "" {
			env = prependEnv(env, "PYTHONPATH", pyPath, filepath.ListSeparator)
		}
		if !repoEnv || (!hasVenvPip && !hasPip(e.Runner)) {
			envFile := filepath.Join(outDir, slugFor(p)+".environment.json")
			if err := writeEmptyEnvironment(envFile); err != nil {
				return Command{}, err
			}
			args = append(args, "--environment", envFile)
		}
		if e.NodeHeapMB > 0 {
			env = setEnv(env, "NODE_OPTIONS", fmt.Sprintf("--max-old-space-size=%d", e.NodeHeapMB))
		}
		return Command{
			Path: inst.Path,
			Args: args,
			Dir:  projectDir,
			Env:  env,
		}, nil

	case SCIPClang:
		// Run from the project directory, which scip-clang's documentation
		// asks for ("the project root, not the build root"). Both arguments
		// are fixed names or a path built here; the compilation database is
		// the file whose NAME made this a runnable project.
		return Command{
			Path: inst.Path,
			Args: []string{"--compdb-path=compile_commands.json", "--index-output-path=" + indexPath},
			Dir:  projectDir,
			Env:  childenv.For("clang", e.PassEnv),
		}, nil

	case SCIPRustAnalyzer:
		// `rust-analyzer scip <path> --output <file>`. The path is the literal
		// "." with Dir set, so no repository-derived string is an argument.
		// In a Cargo workspace Dir is the workspace root, and one run reads
		// every member crate.
		args := []string{"scip", ".", "--output", indexPath}
		// Never let rustup fetch a toolchain a rust-toolchain file names: that
		// is a download the repository chose.
		env := setEnv(childenv.For("rust", e.PassEnv), "RUSTUP_AUTO_INSTALL", "0")
		if !e.buildAllowed(LangRust) {
			// Safe by default: build scripts (build.rs) and procedural macros
			// are repository code that rust-analyzer would otherwise run while
			// loading the workspace, and cargo would fetch crates over the
			// network. A fixed configuration switches the first two off and
			// the environment keeps cargo offline.
			cfg := filepath.Join(outDir, slugFor(p)+".rust-analyzer.json")
			if err := writeRustSafeConfig(cfg); err != nil {
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run", err)
			}
			args = append(args, "--config-path", cfg)
			env = setEnv(env, "CARGO_NET_OFFLINE", "true")
			// Variables win over a cargo configuration file. The repository's is
			// not in the copy this runs on (copyRustTree); these hold for one
			// that is found some other way.
			env = setEnv(env, "RUSTC", "rustc")
			env = setEnv(env, "RUSTC_WRAPPER", "")
			env = setEnv(env, "RUSTC_WORKSPACE_WRAPPER", "")
		}
		return Command{Path: inst.Path, Args: args, Dir: projectDir, Env: env}, nil

	case SCIPDotnet:
		// `scip-dotnet index --output <file>`.
		args := []string{"index", "--output", indexPath}
		if e.NoDownloads {
			// Its first step is `dotnet restore`, which fetches the project's
			// packages. Those restored before are found without it.
			args = append(args, "--skip-dotnet-restore")
		}
		return Command{
			Path: inst.Path,
			Args: args,
			Dir:  projectDir,
			Env:  childenv.For("dotnet", e.PassEnv),
		}, nil

	case SCIPRuby:
		// Left to itself scip-ruby writes index.scip in the project, through
		// whatever symbolic link the repository has there, so the output is
		// always named. --no-config: sorbet/config is a file of arguments that
		// belongs to the repository, and could name an output of its own.
		return Command{
			Path: inst.Path,
			Args: []string{"--no-config", "--index-file", indexPath, "--gem-metadata", slugFor(p) + "@0.0.1", "."},
			Dir:  projectDir,
			Env:  childenv.For("ruby", e.PassEnv),
		}, nil

	case SCIPJava:
		if e.kindFor(p.Language) == RunnerDocker {
			return e.dockerJavaCommand(inst, p, rel, repoRoot, outDir, indexPath)
		}
		// Native scip-java drives Maven or Gradle over the repository's own
		// build files. See Options.AllowRepoBuild for why reaching this point
		// requires an explicit decision, and java.go for why the argv is not
		// simply "index --output".
		env := jvmEnv(childenv.For("java", e.PassEnv), e.Toolchain)
		if searchesOffPath(e.Runner) {
			if javaBuildTool(p) == "gradle" {
				// See gradlejdk.go: an older Gradle does not run on a newer JDK.
				if home, gradle, maxJDK := gradleJDKHome(projectDir, currentJDKHome(env), installedJDKHomes()); home != "" {
					env = setEnv(env, "JAVA_HOME", home)
					env = prependEnv(env, "PATH", filepath.Join(home, "bin"), filepath.ListSeparator)
					if e.Log != nil {
						e.Log.Info("running the Gradle build on an older JDK", "gradle", gradle, "newest_jdk_it_runs_on", maxJDK, "java_home", home)
					}
				}
			}
			if dir := oldBashShim(env); dir != "" {
				// See bashshim.go: scip-java's javac stand-in fails on bash 3.2.
				env = prependEnv(env, "PATH", dir, filepath.ListSeparator)
			}
		}
		if e.NoDownloads && javaBuildTool(p) == "maven" {
			// Maven 3.9 reads the variable; an older one, and a wrapper that
			// starts one, reads the file. The tree is a copy (Run).
			env = setEnv(env, "MAVEN_ARGS", "-o")
			if err := mavenOffline(repoRoot, rel); err != nil {
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run", err)
			}
		}
		return Command{
			Path: inst.Path,
			Args: javaArgsWith(p, indexPath, filepath.Join(outDir, slugFor(p)+"-targetroot"), e.NoDownloads),
			Dir:  projectDir,
			Env:  env,
		}, nil
	}
	return Command{}, errs.New(errs.KindInternal, "indexer.Run",
		"no command defined for indexer "+string(inst.Indexer))
}

// dockerJavaCommand builds the container invocation.
//
// The container is the security feature: the repository's build system executes
// inside it, so a malicious Maven plugin gets a container filesystem rather than
// the developer's home directory. That property is only real if the flags below
// hold, which is why each is spelled out rather than inherited from a helper:
//
//   - The checkout is never a writable mount. Maven and Gradle write target/,
//     build/ and .gradle/ beside the sources and fail on a read-only tree, so
//     the build is given a disposable copy (Maven's is made by Run, Gradle's
//     here), or under podman an overlay whose writes are discarded.
//   - The output directory is a separate mount, so the index cannot be written
//     into the tree.
//   - --rm leaves nothing behind, and the image is always referenced by digest.
//   - No --privileged, no docker socket, no --network host.
//   - --network=none unless the user config asks for a network
//     (java_network): a build nobody has read does not get to reach out.
//   - The JDKs the image's scip-java script runs the build on are not in the
//     image: it asks coursier for them. They are fetched once by a container
//     that has the network and nothing of the repository (Command.fetch,
//     javaToolsFetch) into a cache directory of GraphLume's own, which this
//     container gets read-only, with coursier told to use only its cache. So
//     a build with no dependencies to download works with no network on a
//     cold machine. What the repository's build itself downloads (its
//     dependencies and plugins, the distribution a Gradle or Maven wrapper
//     names, a JVM its lsif-java.json names) is chosen by repository
//     content, cannot be fetched without reading it, and stays behind
//     java_network, under which the container fetches its JDK itself as
//     it always did.
//   - The container runs as the invoking uid so the .scip file is readable
//     afterwards and is not left root-owned in the user's temp directory.
func (e *Executor) dockerJavaCommand(inst Installed, p Project, rel, repoRoot, outDir, indexPath string) (Command, error) {
	docker, err := e.Runner.LookPath(string(ToolDocker))
	if err != nil {
		return Command{}, errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("runner is docker but docker is unavailable: %w", err))
	}
	if inst.Image == "" {
		return Command{}, errs.New(errs.KindInvalid, "indexer.Run",
			"docker runner requires a pinned image digest")
	}

	const workMount, outMount = "/work", "/out"
	workdir := workMount
	if rel != "" {
		// rel has been through sanitizeRel: no "..", no leading dash, no
		// absolute path. It is a single argv element either way.
		workdir = workMount + "/" + rel
	}

	repoMount := repoRoot + ":" + workMount
	var cleanup func()
	// A Maven run already built on a copy under outDir (Run); a copy of
	// that copy would only cost time. Anything else is the checkout, which
	// the build must not be able to write.
	if !pathWithin(outDir, repoRoot) {
		if isPodman(e.Runner, docker) {
			repoMount = repoRoot + ":" + workMount + ":O"
		} else {
			copyDir, done, err := makeWorkCopy(repoRoot)
			if err != nil {
				return Command{}, errs.Wrap(errs.KindUnsupported, "indexer.Run", fmt.Errorf("copy the repository for the container build: %w", err))
			}
			repoMount, cleanup = copyDir+":"+workMount, done
		}
	}
	if e.ContainerWorkcopy {
		// SemanticDB lands in the output directory (javaArgs); it is not
		// needed once the index is written.
		hostTR := filepath.Join(outDir, slugFor(p)+"-targetroot")
		prev := cleanup
		cleanup = func() {
			_ = os.RemoveAll(hostTR)
			if prev != nil {
				prev()
			}
		}
	}
	// No network unless the user config asks for one. With java_offline as
	// well, the network is used only until one build has filled the
	// persistent cache (container_workcopy).
	offline := !e.JavaNetwork || e.NoDownloads || (e.ContainerWorkcopy && e.JavaOffline && JVMHomeWarmed())
	args := []string{
		"run", "--rm",
		"-v", repoMount,
		"-v", outDir + ":" + outMount,
		"-w", workdir,
	}
	// The repository's build runs in this container. The memory and CPU
	// limits apply always; the read-only root, dropped capabilities and
	// persistent cache come with container_workcopy.
	args = append(args, e.containerLimits()...)
	if e.ContainerWorkcopy {
		args = append(args, "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=4096",
			"--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=2g")
	}
	if strings.HasSuffix(repoMount, ":O") {
		args = append(args, "--userns=keep-id")
	}
	if offline {
		args = append(args, "--network=none")
		if javaBuildTool(p) == "maven" {
			args = append(args, "-e", "MAVEN_ARGS=-o")
		}
	}
	// containerHome is the home the container's user is given, "" when it
	// keeps the image's own.
	containerHome := ""
	if uid := currentUser(); uid != "" {
		args = append(args, "-u", uid)
		// A numeric uid has no passwd entry inside the image, so HOME resolves
		// to "/" and every tool that wants a cache directory fails on it.
		// scip-java dies immediately: coursier tries to create /.cache and
		// gets AccessDeniedException before the build starts, which surfaced
		// only as "indexer failed".
		//
		// The output mount is already writable by this uid — it has to be, the
		// index is written there — so it is the one directory guaranteed to
		// work. Caches land beside the index and are discarded with it, which
		// costs a cold dependency download per run and is the right trade for
		// a container whose whole point is leaving no trace on the host.
		home := outMount
		if e.ContainerWorkcopy {
			// A persistent, uid-owned home: Maven, Gradle and coursier
			// caches survive between runs instead of being discarded with
			// the output directory (a named volume would be root-owned).
			jh := JVMHomeDir()
			if jh == "" || os.MkdirAll(jh, 0o750) != nil {
				if cleanup != nil {
					cleanup()
				}
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run", errNoJVMHome)
			}
			args = append(args, "-v", jh+":/jvm-home")
			home = "/jvm-home"
		}
		args = append(args, "-e", "HOME="+home)
		containerHome = home

		// HOME is not what a JVM reads. Its `user.home` property comes from
		// the passwd entry for the running uid, and a numeric uid the image
		// has never heard of resolves it to "?". scip-java's wrapper fetches
		// its own JDK through `coursier java`, coursier is a JVM program, and
		// its cache root is `${user.home}/.cache/coursier` — so on the first
		// repository Java was measured on, 611 MB of Temurin landed in a
		// directory literally named `?` at the root of the indexed
		// repository: untracked, not gitignored, and outside every mount
		// above. The output mount is the home the shell was just given, so
		// the JVM gets the same one.
		//
		// JDK_JAVA_OPTIONS rather than JAVA_TOOL_OPTIONS: every JDK 9+
		// launcher reads it, and it does not displace the JAVA_TOOL_OPTIONS
		// the image sets for container memory limits — which this runner
		// would otherwise have to know and repeat to keep.
		args = append(args, "-e", "JDK_JAVA_OPTIONS=-Duser.home="+home)

		// The local artifact cache, when the user has asked for it.
		//
		// Without this a private dependency cannot resolve inside the
		// container and Java indexing is impossible for exactly the
		// repositories most worth indexing — the ones with internal libraries.
		// Mounted at the HOME the container was just given, which is where
		// Maven looks.
		if e.MountLocalArtifacts {
			if userHome, err := os.UserHomeDir(); err == nil {
				if m2 := filepath.Join(userHome, ".m2"); dirExists(m2) {
					args = append(args, "-v", m2+":"+home+"/.m2")
				}
			}
		}
	}
	// The JDKs, from GraphLume's own cache, for a build that has no network.
	// Three builds keep coursier as the image has it: one the user gave a
	// network (java_network: it may fetch what it needs, as before, and a
	// container that has both a network and the repository must not be able
	// to write the cache every later build trusts); one whose repository
	// names a JVM of its own (lsif-java.json: which JDK is then repository
	// content); and one whose persistent home an earlier online run already
	// put a JDK in, which goes on using it.
	var fetch *toolFetch
	projectDir := repoRoot
	if rel != "" {
		projectDir = filepath.Join(repoRoot, filepath.FromSlash(rel))
	}
	_, namesJVM := os.Stat(filepath.Join(projectDir, "lsif-java.json"))
	homeHasJDK := containerHome == "/jvm-home" && coursierHoldsJDK(filepath.Join(JVMHomeDir(), filepath.FromSlash(coursierCacheRel)))
	if offline && namesJVM != nil && !homeHasJDK {
		tools := JVMToolsDir()
		if tools == "" || safefile.MkdirPrivate(tools) != nil {
			// No user cache directory: beside the output, for this run only.
			tools = filepath.Join(outDir, "jvm-tools")
		}
		hostCache := filepath.Join(tools, filepath.FromSlash(coursierCacheRel))
		// Made here, by this user: docker would make a missing mount source
		// or target as root.
		hostHome := outDir
		if containerHome == "/jvm-home" {
			hostHome = JVMHomeDir()
		}
		dirs := []string{hostCache}
		if containerHome != "" {
			// The mount's target is inside another mount of the host.
			dirs = append(dirs, filepath.Join(hostHome, filepath.FromSlash(coursierCacheRel)))
		}
		for _, dir := range dirs {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				if cleanup != nil {
					cleanup()
				}
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("creating the JDK cache directory: %w", err))
			}
		}
		target := cmpOrString(containerHome, "/root") + "/" + coursierCacheRel
		args = append(args, "-v", hostCache+":"+target+":ro")
		args = append(args, coursierEnv(target)...)
		// Only what is in the cache: no index refresh over a network that
		// is not there, and nothing written to a read-only mount.
		args = append(args, "-e", "COURSIER_MODE=offline")
		fetch = e.javaToolsFetch(docker, inst.Image, tools)
	}

	args = append(args, inst.Image)
	args = append(args, inst.DockerEntryOr("scip-java")...)
	args = append(args, javaArgsWith(p, outMount+"/"+filepath.Base(indexPath), outMount+"/"+slugFor(p)+"-targetroot", offline)...)

	cmd := Command{Path: docker, Args: args, Env: os.Environ(), cleanup: cleanup}
	if fetch != nil && !fetch.done() {
		cmd.fetch = fetch
	}
	return cmd, nil
}

// dockerJavaJVMs are the JVM releases the scip-java image's script
// (scip-java-docker-script.sh, v0.14.1) asks coursier for, in its order: it
// runs the build on the first, and on the next when that fails. Read from the
// script at the pinned tag, 2026-12-19; a new image pin is the time to read
// it again.
var dockerJavaJVMs = []string{"21", "17"}

// coursierJVMIndex is the JVM index that script names. The fetch names the
// same one, so what it caches is what the script looks up.
const coursierJVMIndex = "https://github.com/coursier/jvm-index/blob/master/index.json"

// coursierCacheRel is coursier's cache directory under a home directory.
const coursierCacheRel = ".cache/coursier"

// jvmToolsMount is where GraphLume's JDK cache directory is mounted in the
// container that fills it.
const jvmToolsMount = "/jvm-tools"

// coursierEnv names coursier's three caches under dir, which is also where
// it keeps them by default under the home the container is given: the
// artifact cache (the JVM index), the archive cache (a JDK, unpacked) and the
// JVM cache earlier releases used.
func coursierEnv(dir string) []string {
	return []string{
		"-e", "COURSIER_CACHE=" + dir + "/v1",
		"-e", "COURSIER_ARCHIVE_CACHE=" + dir + "/arc",
		"-e", "COURSIER_JVM_CACHE=" + dir + "/jvm",
	}
}

// JVMToolsDir is the directory the JDKs of the containerised Java build are
// kept in, beside the toolchain directory, or "" when there is no user cache
// directory. It is written only by the fetch container, which never sees a
// repository, and read by every build container.
func JVMToolsDir() string {
	tc := ToolchainsDir()
	if tc == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(tc), "jvm-tools")
}

// javaToolsFetch is the fetch of dockerJavaJVMs into tools: one container
// for each release, running the image's own coursier as its script would.
// Each has the network and GraphLume's JDK cache directory, and nothing of
// the repository: no mount of it, and a working directory that Executor.Run
// empties first, so no lsif-java.json and no build file is there to read.
func (e *Executor) javaToolsFetch(docker, image, tools string) *toolFetch {
	cache := jvmToolsMount + "/" + coursierCacheRel
	f := &toolFetch{
		what:  "the JDKs (" + strings.Join(dockerJavaJVMs, ", ") + ") the containerised Java build runs on",
		ref:   "jdk " + strings.Join(dockerJavaJVMs, ","),
		host:  urlHost(coursierJVMIndex, ""),
		cache: tools,
		dir:   filepath.Join(tools, "fetch"),
		present: func() bool {
			return coursierHoldsJDK(filepath.Join(tools, filepath.FromSlash(coursierCacheRel)))
		},
		missing: "coursier reported success but left no JDK in " + tools,
		marker:  filepath.Join(tools, ".graphlume-jdk-"+nodeToolName(image+" "+strings.Join(dockerJavaJVMs, " "))),
	}
	for _, jvm := range dockerJavaJVMs {
		args := []string{
			"run", "--rm",
			"-v", tools + ":" + jvmToolsMount,
			"-w", jvmToolsMount + "/fetch",
			"--cap-drop=ALL", "--security-opt=no-new-privileges",
		}
		args = append(args, e.containerLimits()...)
		if uid := currentUser(); uid != "" {
			args = append(args, "-u", uid)
		}
		args = append(args, "-e", "HOME="+jvmToolsMount, "-e", "JDK_JAVA_OPTIONS=-Duser.home="+jvmToolsMount)
		args = append(args, coursierEnv(cache)...)
		args = append(args, image, "coursier", "java", "--jvm", jvm, "--env", "--jvm-index", coursierJVMIndex)
		f.cmds = append(f.cmds, Command{Path: docker, Args: args, Env: os.Environ()})
	}
	return f
}

// coursierHoldsJDK reports whether the coursier cache directory dir holds a
// JDK coursier unpacked: an entry under one of the two caches it keeps them
// in.
func coursierHoldsJDK(dir string) bool {
	for _, sub := range []string{"arc", "jvm"} {
		if m, _ := filepath.Glob(filepath.Join(dir, sub, "*")); len(m) > 0 {
			return true
		}
	}
	return false
}

// cmpOrString is a, or b when a is empty.
func cmpOrString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// pathWithin reports whether p is dir or below it.
func pathWithin(dir, p string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// DockerEntryOr returns the in-image argv prefix, defaulting to the binary name.
func (i Installed) DockerEntryOr(def string) []string {
	if pin, ok := PinFor(languageOf(i.Indexer)); ok && len(pin.DockerEntry) > 0 {
		return pin.DockerEntry
	}
	return []string{def}
}

func languageOf(ix Indexer) Language {
	for _, p := range append(append([]Pin(nil), pins...), userPins...) {
		if p.Indexer == ix {
			return p.Language
		}
	}
	return ""
}

// currentUser renders "uid:gid" for `docker run -u`, or "" where that is
// meaningless. On Windows Getuid returns -1 and containers do not take numeric
// ids, so the flag is simply omitted there.
func currentUser() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	uid, gid := os.Getuid(), os.Getgid()
	if uid < 0 || gid < 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d", uid, gid)
}

// dirExists reports whether path is an existing directory.
func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// dockerNodeCommand builds the container invocation for Node-based indexers (scip-python, scip-typescript).
//
// The image is plain Node, so the pinned indexer package has to be fetched
// once. npm takes its configuration from the working directory: a project
// .npmrc there names the registry (and scoped registries, a proxy, a CA file,
// script-shell, node-options), and `npx` runs a copy of the package found in
// that directory's node_modules in place of the pinned one. A cloned
// repository must decide neither, so there are two containers and no single
// one has both the network and the repository:
//
//   - the fetch (Command.fetch, only until the package is installed): network
//     on, GraphLume's own cache directory mounted, the repository not mounted,
//     working directory and HOME a directory GraphLume has just made empty;
//   - the index run (the Command returned): the repository read-only,
//     --network=none always, the installed package's own entry point started
//     directly (no npx, no npm), and the cache directory read-only, so what
//     runs on one repository cannot change what runs on the next.
func (e *Executor) dockerNodeCommand(inst Installed, p Project, rel, repoRoot, outDir, indexPath string) (Command, error) {
	docker, err := e.Runner.LookPath(string(ToolDocker))
	if err != nil {
		return Command{}, errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("runner is docker but docker is unavailable: %w", err))
	}
	if inst.Image == "" {
		return Command{}, errs.New(errs.KindInvalid, "indexer.Run",
			"docker runner requires a pinned image digest")
	}
	pin, ok := PinFor(languageOf(inst.Indexer))
	if !ok || pin.NPMPackage == "" || pin.Version == "" || pin.Binary == "" {
		return Command{}, errs.New(errs.KindInternal, "indexer.Run",
			"no pinned npm package for indexer "+string(inst.Indexer))
	}
	spec := pin.NPMPackage + "@" + pin.Version

	const workMount, outMount = "/work", "/out"
	workdir := workMount
	if rel != "" {
		workdir = workMount + "/" + rel
	}

	// GraphLume's own cache directory holds npm's download cache and, under
	// tools/, one installed copy of each pinned package. Without a user cache
	// directory it is made beside the output and lasts for this run only.
	cache := NodeCacheDir()
	if cache == "" || safefile.MkdirPrivate(cache) != nil {
		cache = filepath.Join(outDir, "node-cache")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run",
				fmt.Errorf("creating the indexer package directory: %w", err))
		}
	}
	tool := nodeToolName(spec)
	toolMount := nodeCacheMount + "/tools/" + tool
	installed := filepath.Join(cache, "tools", tool, "node_modules", filepath.FromSlash(pin.NPMPackage), "package.json")
	fetch := &toolFetch{
		what:  "the indexer package " + spec,
		ref:   spec,
		host:  urlHost(nodeRegistry, ""),
		cache: cache,
		dir:   filepath.Join(cache, "tools", tool),
		present: func() bool {
			_, err := os.Stat(installed)
			return err == nil
		},
		installed: installed,
		missing:   "npm install " + spec + " reported success but did not install the package",
		marker:    filepath.Join(cache, nodeWarmedMarker([]string{"npx", "-y", spec})),
	}

	// The checkout is read-only: scip-typescript and scip-python only read
	// it, and every file GraphLume writes for them (an inferred tsconfig, the
	// index) goes to the output mount. scip-typescript's --infer-tsconfig,
	// which writes into the project, is never used here (see below). No
	// network, no capabilities, no privilege escalation, bounded memory and
	// CPU.
	args := []string{
		"run", "--rm",
		"-v", repoRoot + ":" + workMount + ":ro",
		"-v", outDir + ":" + outMount,
		"-v", cache + ":" + nodeCacheMount + ":ro",
		"-w", workdir,
		"--network=none",
		"--cap-drop=ALL", "--security-opt=no-new-privileges",
	}
	args = append(args, e.containerLimits()...)
	if uid := currentUser(); uid != "" {
		args = append(args, "-u", uid)
		args = append(args, "-e", "HOME="+outMount)
	}
	if e.NodeHeapMB > 0 {
		args = append(args, "-e", fmt.Sprintf("NODE_OPTIONS=--max-old-space-size=%d", e.NodeHeapMB))
	}
	// Nothing below starts npm. Should the indexer ever do so, it finds the
	// cache and is told not to reach for a registry.
	args = append(args, "-e", "npm_config_cache="+nodeCacheMount, "-e", "npm_config_offline=true")

	args = append(args, inst.Image, toolMount+"/node_modules/.bin/"+pin.Binary)

	outIndex := outMount + "/" + filepath.Base(indexPath)
	switch p.Language {
	case LangTypeScript:
		if !p.hasMarker("tsconfig.json") {
			name := slugFor(p) + inferredDirSuffix
			hostProject := filepath.Join(repoRoot, filepath.FromSlash(rel))
			// scip-typescript's own --infer-tsconfig writes tsconfig.json into
			// the project, which the read-only mount refuses, so there is no
			// in-place fallback here: without the inferred tsconfig on the
			// output mount the run cannot succeed.
			if err := writeInferredTsconfig(filepath.Join(outDir, name), workdir, hostProject); err != nil {
				return Command{}, errs.Wrap(errs.KindInternal, "indexer.Run",
					fmt.Errorf("writing the inferred tsconfig for the read-only container checkout: %w", err))
			}
			args = append(args, "index", "--cwd", workdir, "--output", outIndex, outMount+"/"+name)
			break
		}
		args = append(args, "index", "--output", outIndex)
	case LangPython:
		args = append(args, "index", "--output", outIndex,
			"--project-name", "graphlume-repository",
			"--project-version", "0.0.0",
		)
		args = append(args, "--environment", "[]")
	}

	// The docker CLI's own environment (DOCKER_HOST, DOCKER_CONFIG); neither
	// container gets any of it beyond the -e values listed.
	env := os.Environ()
	cmd := Command{Path: docker, Args: args, Env: env}
	if !fetch.done() {
		c := e.nodeFetchCommand(docker, inst.Image, cache, toolMount, spec)
		c.Env = env
		fetch.cmds = []Command{c}
		cmd.fetch = fetch
	}
	return cmd, nil
}

// nodeRegistry is the one registry the pinned Node indexer packages are
// fetched from in a container. It is given on the command line, which npm
// ranks above every configuration file.
const nodeRegistry = "https://registry.npmjs.org/"

// toolFetch is the one-time fetch of what an indexer container needs from the
// network (a pinned Node indexer package, the JDKs scip-java builds on) into
// a cache directory of GraphLume's own, by containers that do not see the
// repository.
type toolFetch struct {
	// cmds are the containers that fetch, run in order.
	cmds []Command
	// what names the thing fetched in a message ("the indexer package
	// name@version"); ref is its short name in the download ledger, host
	// where it comes from, and cache the host directory it is kept in.
	what, ref, host, cache string
	// dir is a host directory emptied before the fetch: its working
	// directory, where nothing an earlier run left can configure it.
	dir string
	// present reports what the fetch leaves behind: proof on the host that
	// it produced it (installed, when that is one file). missing is what to
	// say when it reports success and present is still false.
	present   func() bool
	installed string
	missing   string
	// marker records one successful fetch of this exact pin.
	marker string
}

// done reports whether this exact pin was fetched before and is still there.
func (f *toolFetch) done() bool {
	if _, err := os.Stat(f.marker); err != nil {
		return false
	}
	return f.present()
}

// nodeFetchCommand builds the container that installs spec under toolMount.
// It has the network and GraphLume's cache directory, and nothing of the
// repository: no mount, and a working directory and HOME that Executor.Run
// empties first, so npm finds no project or user .npmrc and no node_modules.
// Install scripts are not run.
func (e *Executor) nodeFetchCommand(docker, image, cache, toolMount, spec string) Command {
	args := []string{
		"run", "--rm",
		"-v", cache + ":" + nodeCacheMount,
		"-w", toolMount,
		"--cap-drop=ALL", "--security-opt=no-new-privileges",
	}
	args = append(args, e.containerLimits()...)
	if uid := currentUser(); uid != "" {
		args = append(args, "-u", uid)
	}
	args = append(args,
		"-e", "HOME="+toolMount,
		"-e", "npm_config_cache="+nodeCacheMount,
		"-e", "npm_config_update_notifier=false",
		image,
		"npm", "install",
		"--prefix", toolMount,
		"--registry="+nodeRegistry,
		"--ignore-scripts", "--no-audit", "--no-fund", "--loglevel", "error",
		spec,
	)
	return Command{Path: docker, Args: args}
}

// toolFetchMu keeps two projects of one language from fetching the same
// thing into the same directory at once.
var toolFetchMu sync.Mutex

// fetchTool runs f and reports whether what it fetches is now there. When it
// is not, the result and error are the fetch's, and are what the index run
// reports.
func (e *Executor) fetchTool(ctx context.Context, inst Installed, p Project, f *toolFetch) (Result, bool, error) {
	toolFetchMu.Lock()
	defer toolFetchMu.Unlock()
	if f.done() {
		// Another project's run fetched it while this one waited.
		return Result{}, true, nil
	}
	// The fetch is a download like any other: GRAPHLUME_OFFLINE and
	// allow_network_downloads: false forbid it, and then no container with a
	// network starts. Checked before anything of an earlier fetch is removed.
	if err := e.fetchForbidden(f); err != nil {
		return Result{}, false, err
	}
	_ = os.Remove(f.marker)
	// An empty directory: no .npmrc and no node_modules from anything that
	// ran before, and nothing left of a fetch that stopped half way.
	if err := os.RemoveAll(f.dir); err != nil {
		return Result{}, false, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("emptying the fetch directory: %w", err))
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return Result{}, false, errs.Wrap(errs.KindInternal, "indexer.Run", fmt.Errorf("creating the fetch directory: %w", err))
	}
	if err := recordFetch("indexer.Run", ToolDocker, f.host, f.ref); err != nil {
		return Result{}, false, err
	}
	var res Result
	for _, cmd := range f.cmds {
		cmd.Timeout = e.timeout()
		var runErr error
		res, runErr = e.Runner.Run(ctx, cmd)
		recordErr(e.Audit, ActionProvision, AuditRecord{
			Indexer: inst.Indexer, Language: p.Language, Tool: ToolDocker, Result: res,
		}, runErr)
		if runErr != nil || res.ExitCode != 0 {
			return res, false, runErr
		}
	}
	if !f.present() {
		return res, false, errs.New(errs.KindUnsupported, "indexer.Run", f.missing)
	}
	// It is there: the next run needs no fetch.
	_ = os.WriteFile(f.marker, nil, 0o600)
	return res, true, nil
}

// fetchForbidden is the reason f may not be fetched now, nil when it may: the
// environment's offline switch, or a restriction (allow_network_downloads:
// false) from any layer. It says that the thing is not cached and how the
// fetch is allowed.
func (e *Executor) fetchForbidden(f *toolFetch) error {
	if download.Offline() {
		return errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%w: %s is not in GraphLume's cache (%s) and will not be fetched; "+
				"unset %s for one run to fetch it, after which runs need no network",
				download.ErrOffline, f.what, f.cache, download.OfflineEnv))
	}
	if by := e.Restrictions.DownloadsForbiddenBy; by != "" {
		return errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%w: %s sets %s: false, so %s is not in GraphLume's cache (%s) and will not be fetched; "+
				"allow downloads for one run to fetch it, after which runs need no network",
				security.ErrRestricted, by, security.KeyAllowNetworkDownloads, f.what, f.cache))
	}
	if e.NoDownloads {
		return errs.Wrap(errs.KindUnsupported, "indexer.Run",
			fmt.Errorf("%w: %s is not in GraphLume's cache (%s) and will not be fetched",
				download.ErrOffline, f.what, f.cache))
	}
	return nil
}

// nodeCacheMount is where GraphLume's cache directory is mounted in a Node
// indexer container.
const nodeCacheMount = "/npm-cache"

// NodeCacheDir is the directory the Node indexer containers share, beside
// the toolchain directory, or "" when there is no user cache directory. It
// holds npm's download cache and the installed pinned packages (tools/).
func NodeCacheDir() string {
	tc := ToolchainsDir()
	if tc == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(tc), "node-cache")
}

// nodeWarmedMarker names the file, in NodeCacheDir, that records one
// successful fetch of the container entry: the directory then holds that
// exact pinned package. A new pin has a new name, so it is fetched once.
func nodeWarmedMarker(entry []string) string {
	return ".graphlume-warmed-" + nodeToolName(strings.Join(entry, " "))
}

// nodeToolName turns a package spec into one path element.
func nodeToolName(s string) string {
	return strings.NewReplacer("/", "_", "@", "_", " ", "_", ":", "_", "\\", "_").Replace(s)
}

// findPythonVenv locates a virtual environment for projectDir, checking
// projectDir/.venv, projectDir/venv, OS-specific variants, sibling services in monorepos, and repoRoot.
//
// A candidate must resolve, symbolic links followed, to a directory inside
// the repository (projectDir when repoRoot is empty), and so must its bin or
// Scripts directory. A committed .venv that links elsewhere on the machine is
// not this repository's environment, and the sibling scan below would
// otherwise look in the repository's parent when the project is the root.
func findPythonVenv(projectDir, repoRoot string) string {
	top := repoRoot
	if top == "" {
		top = projectDir
	}
	usable := func(c string) bool { return isVenv(c) && venvInside(top, c) }
	for _, c := range venvCandidates(projectDir) {
		if usable(c) {
			return c
		}
	}

	// Sibling services in monorepos (e.g. backend/python/*/.venv)
	parent := filepath.Dir(projectDir)
	if parent != "" && parent != "." && parent != repoRoot {
		if entries, err := os.ReadDir(parent); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					for _, c := range venvCandidates(filepath.Join(parent, e.Name())) {
						if usable(c) {
							return c
						}
					}
				}
			}
		}
	}

	// Repository root fallback
	if repoRoot != "" && repoRoot != projectDir {
		for _, c := range venvCandidates(repoRoot) {
			if usable(c) {
				return c
			}
		}
	}
	return ""
}

func venvCandidates(dir string) []string {
	if dir == "" {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	// Platform hints first so host-native venvs take priority over cross-platform checkouts
	switch runtime.GOOS {
	case "darwin":
		add(filepath.Join(dir, ".venv-mac"))
		add(filepath.Join(dir, ".venv-darwin"))
		add(filepath.Join(dir, "venv-mac"))
	case "linux":
		add(filepath.Join(dir, ".venv-linux"))
		add(filepath.Join(dir, "venv-linux"))
	case "windows":
		add(filepath.Join(dir, ".venv-win"))
		add(filepath.Join(dir, "venv-win"))
	}

	for _, name := range []string{".venv", "venv", ".env", "env", ".virtualenv"} {
		add(filepath.Join(dir, name))
	}

	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				n := e.Name()
				if strings.HasPrefix(n, ".venv") || strings.HasPrefix(n, "venv") {
					add(filepath.Join(dir, n))
				}
			}
		}
	}
	return out
}

// venvInside reports whether the virtualenv dir, and its bin or Scripts
// directory where present, resolve with symbolic links followed to paths
// inside top.
func venvInside(top, dir string) bool {
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return false
	}
	for _, p := range []string{dir, filepath.Join(dir, "bin"), filepath.Join(dir, "Scripts")} {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			if p == dir {
				return false
			}
			continue // absent; isVenv already required one of the two
		}
		if !isWithin(realTop, real) {
			return false
		}
	}
	return true
}

func isVenv(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	bin := filepath.Join(dir, "bin")
	scripts := filepath.Join(dir, "Scripts")
	hasBin := exists(bin) || exists(scripts)
	if !hasBin {
		return false
	}
	// If a python executable exists in bin/Scripts, verify it resolves to a real target (not a dangling symlink).
	for _, sub := range []string{"bin", "Scripts"} {
		for _, name := range []string{"python", "python3", "python.exe"} {
			p := filepath.Join(dir, sub, name)
			if _, err := os.Lstat(p); err == nil {
				if _, err := os.Stat(p); err != nil {
					return false // Dangling symlink
				}
				return true
			}
		}
	}
	return true
}

// findPythonPath locates shared service or library directories to add to PYTHONPATH.
func findPythonPath(projectDir, repoRoot string) string {
	var paths []string
	addIfDir := func(p string) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			paths = append(paths, p)
		}
	}

	// Check sibling directories in monorepo
	parent := filepath.Dir(projectDir)
	if parent != "" && parent != "." && parent != repoRoot {
		if entries, err := os.ReadDir(parent); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				name := strings.ToLower(e.Name())
				if strings.HasPrefix(name, "shared") || strings.HasPrefix(name, "common") || strings.HasPrefix(name, "lib") {
					full := filepath.Join(parent, e.Name())
					if full != projectDir {
						addIfDir(full)
					}
				}
			}
		}
	}

	// Check repoRoot
	if repoRoot != "" && repoRoot != projectDir {
		for _, name := range []string{"shared", "common", "lib", "shared-service"} {
			full := filepath.Join(repoRoot, name)
			if full != projectDir {
				addIfDir(full)
			}
		}
	}

	if len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, string(filepath.ListSeparator))
}

func prependEnv(env []string, key, val string, sep rune) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			old := strings.TrimPrefix(entry, prefix)
			if old == "" {
				env[i] = prefix + val
			} else {
				env[i] = prefix + val + string(sep) + old
			}
			return env
		}
	}
	return append(env, prefix+val)
}

func setEnv(env []string, key, val string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func hasPip(r Runner) bool {
	if r == nil {
		return false
	}
	if _, err := r.LookPath("pip"); err == nil {
		return true
	}
	if _, err := r.LookPath("pip3"); err == nil {
		return true
	}
	return false
}

// fallbackCommand returns the next command to try when an indexer failed in
// a way that has a known, safe workaround, and false otherwise. Run applies at
// most two, so a project can need both.
//
//   - Node ran out of heap (exit 134 or its "heap out of memory" message). A
//     large service needs more than Node's default; the retry raises the
//     limit to largeNodeHeapMB.
//   - scip-python's package discovery failed. It runs a helper script against
//     pyproject.toml, and a pyproject.toml without a [project] table (common
//     with other build tools) makes it exit non-zero. `--environment` names a
//     file listing the installed packages; an empty list skips discovery. The
//     project's own code is still indexed in full; only links into
//     third-party packages are lost, and this index cannot bind those anyway.
//   - scip-typescript found a tsconfig.json that only extends or references a
//     file a framework generates on its first build (.nuxt/tsconfig.json,
//     .svelte-kit/tsconfig.json), absent from a fresh checkout. Generating it
//     means running the project's own build tooling, which indexing never
//     does. Instead the retry points scip-typescript at a tsconfig GraphLume
//     writes beside its own output: every .ts, .tsx and .js file of the
//     project, with the path aliases these frameworks define. Document paths
//     stay relative to the project, because --cwd is the project. The same
//     retry covers a tsconfig that extends a workspace package which is not
//     installed (TS6053) and an inferred-tsconfig walk that crashed on a
//     dangling symbolic link.
//
// work is the per-project base path under the output directory that these
// workarounds write their files beside. repoRoot bounds the search for the
// workspace the stand-in tsconfig maps (see tsworkspace.go); empty means the
// project directory alone.
func fallbackCommand(inst Installed, kind string, cmd Command, res Result, runErr error, work, repoRoot string) (Command, bool) {
	if runErr != nil || res.ExitCode == 0 || res.TimedOut || kind == RunnerDocker {
		return Command{}, false
	}
	if inst.Indexer != SCIPPython && inst.Indexer != SCIPTypeScript {
		return Command{}, false
	}
	if nodeOutOfMemory(res) && nodeHeapMB(cmd.Env) < largeNodeHeapMB {
		retry := cmd
		retry.Env = setEnv(append([]string(nil), cmd.Env...), "NODE_OPTIONS", fmt.Sprintf("--max-old-space-size=%d", largeNodeHeapMB))
		return retry, true
	}
	if inst.Indexer == SCIPTypeScript && isWorkspaceStandIn(cmd.Args) && !nodeOutOfMemory(res) {
		// The workspace stand-in failed for a reason of its own. The inferred
		// tsconfig is what ran before it existed, so it is the one retry.
		retry := cmd
		if dir := work + inferredDirSuffix; writeInferredTsconfig(dir, cmd.Dir, cmd.Dir) == nil {
			retry.Args = []string{"index", "--cwd", cmd.Dir, "--output", argAfter(cmd.Args, "--output"), dir}
		} else {
			retry.Args = []string{"index", "--output", argAfter(cmd.Args, "--output"), "--infer-tsconfig"}
		}
		return retry, true
	}
	if inst.Indexer == SCIPTypeScript && (!hasArg(cmd.Args, "--cwd") || isInferredStandIn(cmd.Args)) && tsconfigUnusable(res) {
		dir := work + "-tsconfig"
		if err := writeStandInTsconfig(dir, cmd.Dir, repoRoot); err != nil {
			return Command{}, false
		}
		retry := cmd
		retry.Args = []string{"index", "--cwd", cmd.Dir, "--output", argAfter(cmd.Args, "--output"), dir}
		return retry, true
	}
	envFile := work + ".environment.json"
	if inst.Indexer == SCIPPython && !hasArg(cmd.Args, "--environment") {
		if err := writeEmptyEnvironment(envFile); err != nil {
			return Command{}, false
		}
		retry := cmd
		retry.Args = append(append([]string(nil), cmd.Args...), "--environment", envFile)
		return retry, true
	}
	return Command{}, false
}

// tsconfigUnusable reports whether scip-typescript failed for want of a usable
// tsconfig rather than because of the code it was asked to read, which a
// tsconfig GraphLume writes can work around:
//
//   - a tsconfig it extends or references is missing: a generated one
//     ("missing tsconfig.json"), or one a workspace package provides through
//     node_modules, which a checkout that was never installed does not have
//     (TS6053 "File '@scope/tsconfig/base.json' not found"), or one a
//     framework writes on its first run (TS5083 "Cannot read file
//     '.nitro/types/tsconfig.json'");
//   - its inferred-tsconfig walk crashed on an entry it could not stat, such
//     as a dangling symbolic link (inferTsconfig.js, ENOENT).
func tsconfigUnusable(res Result) bool {
	out := string(res.Stderr) + "\n" + string(res.Stdout)
	switch {
	case strings.Contains(out, "(missing tsconfig.json)"):
		return true
	case strings.Contains(out, "TS6053") && strings.Contains(out, "' not found"):
		return true
	case strings.Contains(out, "TS5083") && strings.Contains(out, "Cannot read file") && strings.Contains(out, "tsconfig"):
		return true
	case strings.Contains(out, "inferTsconfig.js") && strings.Contains(out, "ENOENT"):
		return true
	}
	return false
}

// largeNodeHeapMB is the heap a retry gives a Node indexer that ran out of
// memory: enough for a service of about 50,000 definitions, measured at
// 6.9 GB peak resident on one.
const largeNodeHeapMB = 8192

// nodeOutOfMemory reports whether a Node indexer died for want of heap. Node
// aborts (SIGABRT) when it reaches its heap limit: a shell reports 134, and
// Go reports a process killed by a signal as -1 with no run error. Its own
// message is at the end of stderr, which the bounded capture may have cut.
func nodeOutOfMemory(res Result) bool {
	if res.ExitCode == 134 || res.ExitCode == -1 {
		return true
	}
	d := res.Diagnostic()
	return strings.Contains(d, "heap out of memory") || strings.Contains(d, "Reached heap limit")
}

// nodeHeapMB reads --max-old-space-size from NODE_OPTIONS, 0 when unset.
func nodeHeapMB(env []string) int {
	heap := 0
	for _, kv := range env {
		v, ok := strings.CutPrefix(kv, "NODE_OPTIONS=")
		if !ok {
			continue
		}
		for _, f := range strings.Fields(v) {
			if n, ok := strings.CutPrefix(f, "--max-old-space-size="); ok {
				_, _ = fmt.Sscanf(n, "%d", &heap)
			}
		}
	}
	return heap
}

// writeEmptyEnvironment writes the package list scip-python reads with
// --environment: an empty list, so it does not run package discovery.
func writeEmptyEnvironment(path string) error {
	return os.WriteFile(path, []byte("[]\n"), 0o600)
}

// argAfter returns the value that follows a flag, or "" when it is absent.
func argAfter(args []string, name string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == name {
			return args[i+1]
		}
	}
	return ""
}

// workspaceDirSuffix names the directory, beside an indexer's output, that
// holds the tsconfig written for an uninstalled workspace root.
const workspaceDirSuffix = "-workspace"

// isWorkspaceStandIn reports whether args are the command built by
// workspaceStandIn or svelteStandIn: the tsconfig directory they pass ends in
// the suffix, and a failure on either is retried with the inferred tsconfig.
func isWorkspaceStandIn(args []string) bool {
	return len(args) > 0 && hasArg(args, "--cwd") && strings.HasSuffix(args[len(args)-1], workspaceDirSuffix)
}

// workspaceStandIn writes the stand-in tsconfig for a project that is the root
// of a JavaScript or TypeScript workspace whose packages were never installed,
// and returns the directory it is in.
//
// Run from the root, one program covers every member and each member's name
// maps to its source, so the compiler sees a call in apps/web and the function
// in packages/ui it reaches as parts of one program and proves the edge in one
// index. Measured on create-t3-turbo, that root run alone proved 89.1% of the
// relationships; the per-package runs with the same map prove 77.6%, and the
// two together 93.0%, so the root run is added to the per-package runs
// rather than replacing them.
//
// It applies only where the inferred tsconfig would have been used (the root
// has no tsconfig.json of its own, so none of its settings is lost) and only
// where nothing is installed (no node_modules directory), because an installed
// workspace already resolves its members through node_modules.
func workspaceStandIn(projectDir, repoRoot, dir string) (string, bool) {
	root, patterns, ok := findWorkspaceRoot(repoRoot, projectDir)
	if !ok || filepath.Clean(root) != filepath.Clean(projectDir) || isRealDir(filepath.Join(projectDir, "node_modules")) {
		return "", false
	}
	if len(workspaceMembers(repoRoot, root, patterns)) == 0 {
		return "", false
	}
	if err := writeStandInTsconfig(dir, projectDir, repoRoot); err != nil {
		return "", false
	}
	return dir, true
}

// writeStandInTsconfig writes the tsconfig the TypeScript fallback indexes
// with: the project's own sources, JavaScript allowed, no emit, the "~" and "@"
// aliases Nuxt and Vue projects resolve imports through, the project's own
// baseUrl and paths when its tsconfig chain has them, and one path entry for
// each package of the workspace the project belongs to.
//
// The workspace entries are what an install would have linked into
// node_modules: `import { x } from "@acme/ui"` resolves to the source of
// packages/ui, so the compiler can name the definition the import reaches
// rather than leaving the reference to a guess. The project's own aliases win
// over the workspace's where both name the same key. See tsworkspace.go.
func writeStandInTsconfig(dir, projectDir, repoRoot string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	top := repoRoot
	if top == "" {
		top = projectDir
	}
	baseURL := projectDir
	paths := map[string][]string{}
	for _, alias := range []string{"~", "@", "~~", "@@"} {
		paths[alias+"/*"] = []string{filepath.Join(projectDir, "*")}
	}
	if hasSvelteConfig(projectDir) {
		// SvelteKit's $lib is src/lib unless svelte.config.js moves it, and
		// that file is program text GraphLume does not run: this is what
		// `svelte-kit sync` writes into .svelte-kit/tsconfig.json by default.
		// The project's own paths, merged below, still win.
		lib := filepath.Join(projectDir, "src", "lib")
		paths["$lib"] = []string{lib}
		paths["$lib/*"] = []string{filepath.Join(lib, "*")}
	}
	var members []workspacePackage
	if root, patterns, ok := findWorkspaceRoot(top, projectDir); ok {
		members = workspaceMembers(top, root, patterns)
		for k, v := range workspacePaths(members) {
			paths[k] = v
		}
	}
	own := readTsconfigPaths(top, projectDir, members)
	if own.BaseURL != "" {
		baseURL = own.BaseURL
	}
	for k, v := range own.Paths {
		paths[k] = v
	}
	cfg := map[string]any{
		"compilerOptions": map[string]any{
			"allowJs": true, "checkJs": false, "noEmit": true, "skipLibCheck": true,
			"target": "ESNext", "module": "ESNext", "moduleResolution": "Bundler", "jsx": "preserve",
			"baseUrl": baseURL,
			"paths":   paths,
		},
		"include": []string{
			filepath.Join(projectDir, "**", "*.ts"), filepath.Join(projectDir, "**", "*.tsx"), filepath.Join(projectDir, "**", "*.js"),
		},
		"exclude": []string{
			filepath.Join(projectDir, "node_modules"), filepath.Join(projectDir, ".nuxt"), filepath.Join(projectDir, ".output"),
			filepath.Join(projectDir, ".svelte-kit"), filepath.Join(projectDir, "dist"),
		},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "tsconfig.json"), b, 0o600)
}

func hasArg(args []string, name string) bool {
	for _, a := range args {
		if a == name {
			return true
		}
	}
	return false
}

// failureHint names the fix for an indexer failure whose cause is known from
// its output, so the report says what to do rather than only what broke.
func failureHint(ix Indexer, diag string) string {
	switch {
	case ix == SCIPTypeScript && strings.Contains(diag, ".nuxt/tsconfig.json"):
		return "the project's tsconfig extends .nuxt/tsconfig.json, which Nuxt generates: run `npx nuxi prepare` in the project, then resolve again"
	case ix == SCIPTypeScript && strings.Contains(diag, "TS6053") && strings.Contains(diag, "' not found"):
		return "the project's tsconfig extends a file that comes from a workspace package which is not installed: run the package manager's install (npm install, pnpm install or yarn install) at the workspace root, then resolve again"
	case ix == SCIPTypeScript && strings.Contains(diag, "inferTsconfig.js") && strings.Contains(diag, "ENOENT"):
		return "scip-typescript stopped on a path it could not read, usually a symbolic link whose target is missing: remove or fix the link, or add a tsconfig.json to the project, then resolve again"
	case ix == SCIPRustAnalyzer && (strings.Contains(diag, "config-path") || strings.Contains(diag, "unexpected flag")):
		return "this rust-analyzer does not accept --config-path, which GraphLume uses to switch off build scripts and procedural macros: update it (rustup component add rust-analyzer, or rustup update)"
	case ix == SCIPRustAnalyzer && strings.Contains(diag, "is not installed") && strings.Contains(diag, "toolchain"):
		return "the repository names a Rust toolchain (rust-toolchain.toml) that is not installed, and GraphLume does not let rustup fetch it: install it with rustup, then resolve again"
	case ix == SCIPRustAnalyzer && (strings.Contains(diag, "offline") || strings.Contains(diag, "failed to download") || strings.Contains(diag, "Failed to read Cargo metadata") || strings.Contains(diag, "failed to load workspace")):
		return "cargo could not load the workspace without fetching crates, which GraphLume does not do unless --allow-repo-build is given: run `cargo fetch` yourself in the repository, or re-run with --allow-repo-build"
	case ix == SCIPDotnet && strings.Contains(diag, "You must install or update .NET"):
		return "scip-dotnet needs the .NET 10 runtime: install the .NET 10 SDK, then resolve again"
	case ix == SCIPRuby && (strings.Contains(diag, "Failed to find .gemspec") || strings.Contains(diag, "gemspec")):
		return "scip-ruby needs project metadata: add a .gemspec to the project"
	case ix == SCIPRuby && (strings.Contains(diag, "bundle") || strings.Contains(diag, "Bundler") || strings.Contains(diag, "Gemfile")):
		return "scip-ruby could not resolve dependencies: run bundle install if gems are missing, then resolve again"
	case ix == SCIPTypeScript && strings.Contains(diag, ".svelte-kit/tsconfig.json"):
		return "the project's tsconfig extends .svelte-kit/tsconfig.json, which SvelteKit generates: run `npx svelte-kit sync` in the project, then resolve again"
	case ix == SCIPJava && strings.Contains(diag, "unbound variable"):
		// scip-java's javac stand-in is a bash script that expands an empty
		// array under set -u, which bash before 4.4 rejects; macOS ships 3.2.
		return "scip-java's javac stand-in needs bash 4.4 or later, and the bash on PATH is older (macOS ships 3.2): install a newer bash (brew install bash) so it comes first on PATH, then resolve again"
	case ix == SCIPJava && strings.Contains(diag, "Unsupported class file major version"):
		// The build tool (an old Gradle, usually through the project's
		// wrapper) cannot read classes of the JDK it was started on.
		return "the project's build tool is older than this JDK (\"Unsupported class file major version\"): set JAVA_HOME to a JDK the project's Gradle or Maven supports (for an older Gradle, JDK 17 or 21), then resolve again"
	case ix == SCIPJava && (strings.Contains(diag, "release version") || strings.Contains(diag, "UnsupportedClassVersionError") || strings.Contains(diag, "source release")):
		return "the project requires a newer JDK than this environment provides: configure a compatible JDK or use a supported version"
	case ix == SCIPJava && (strings.Contains(diag, "gradlew: not found") || strings.Contains(diag, "GradleWrapperMain")):
		return "Gradle wrapper is missing or incomplete: run `gradle wrapper` to generate gradlew and wrapper jar"
	case ix == SCIPJava && (strings.Contains(diag, "Could not resolve dependencies") || strings.Contains(diag, "offline mode") || strings.Contains(diag, "Could not transfer artifact") || strings.Contains(diag, "Non-resolvable parent POM")):
		return "build dependencies could not be resolved offline: run with network access or mount host ~/.m2 repository"
	}
	return ""
}

func moveOrCopy(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	sf, err := os.Open(filepath.Clean(src)) //nolint:gosec // temporary index file move
	if err != nil {
		return err
	}
	defer func() { _ = sf.Close() }()
	df, err := os.Create(filepath.Clean(dst)) //nolint:gosec // temporary index file move
	if err != nil {
		return err
	}
	defer func() { _ = df.Close() }()
	if _, err := io.Copy(df, sf); err != nil {
		return err
	}
	_ = sf.Close()
	_ = os.Remove(src)
	return nil
}

// goToolchain picks GOTOOLCHAIN for a scip-go run: relative to the installed Go
// when the plan recorded it, and as before when it did not.
//
// A download is never silent: when the result is a release other than the
// installed one, it is named first, with how to refuse it. GOTOOLCHAIN=local in
// the user's environment refuses it, and scip-go then runs with the installed
// Go (a module that needs newer stays graded rather than proven).
func (e *Executor) goToolchain(projectDir string) string {
	if strings.TrimSpace(os.Getenv("GOTOOLCHAIN")) == "local" {
		return "local"
	}
	v := goIndexToolchain(projectDir)
	installed, known := parseGoVersion(e.InstalledGo)
	if known {
		v = goRunToolchain(projectDir, installed)
	}
	if v != "local" && (!known || v != installed.toolchain()) && e.Log != nil {
		have := e.InstalledGo
		if have == "" {
			have = "an unknown release"
		}
		e.Log.Warn(fmt.Sprintf("scip-go: %s asks for %s and your Go is %s, so the go command downloads %s "+
			"(an official release, checksum-verified, about 70 MB) to index it. Set GOTOOLCHAIN=local to prevent this.",
			projectDir, v, have, v))
	}
	return v
}

func (e *Executor) kindFor(lang Language) string { return runnerFor(e.RunnerKind, e.Containers, lang) }
