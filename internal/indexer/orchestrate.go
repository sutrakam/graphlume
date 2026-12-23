package indexer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/errs"
	"github.com/sutrakam/graphlume/internal/janitor"
	"github.com/sutrakam/graphlume/internal/security"
)

// Options are the caller's decisions. Everything here comes from the CLI
// invocation or from trusted user config; nothing in this struct may be filled
// in from the repository being indexed.
type Options struct {
	// Runner reaches the operating system. Nil means ExecRunner.
	Runner Runner

	// Audit receives one record per subprocess. Nil discards them, which is
	// allowed but is not what the CLI should do.
	Audit AuditSink

	// Logger receives progress. Nil is silent.
	Logger *slog.Logger

	// OutputDir is where .scip files are written. Empty means a fresh temp
	// directory, which is the normal case; the caller owns removing it.
	OutputDir string

	// Prompt asks the user to approve one install. Nil means there is nobody to
	// ask, which under ProvisionPrompt refuses rather than assumes.
	Prompt PromptFunc

	// AssumeYes is the explicit non-interactive opt-in (the CLI's --yes). It
	// only has effect under ProvisionPrompt, and it exists so that "install
	// third-party binaries without asking" is always something a human typed.
	// A TTY check must never be used in its place: `graphlume index` in CI has
	// no TTY and that is exactly the case that must not auto-install.
	AssumeYes bool

	// AllowRepoBuild authorises indexers that execute the repository's own
	// build system.
	//
	// For scip-java, indexing a Maven or Gradle project means running Maven
	// or Gradle, and their plugins and build scripts are arbitrary code by
	// design. There is no version of that which is safe on an unread
	// repository, so it is off by default and Java projects are reported as
	// blocked with the reason spelled out. The docker runner needs it too:
	// the container keeps the build off the host, not the repository's code
	// out of the build. A restriction layer that sets allow_repo_build:
	// false beats this flag under either runner; the plan and the Executor
	// both apply it, whatever the caller passes here.
	AllowRepoBuild bool

	// OnStepStart is called when an individual indexer begins running.
	OnStepStart func(step Step, current, total int)

	// OnStepDone is called when an individual indexer finishes running.
	OnStepDone func(step Step, current, total int, d time.Duration, err error)

	// OnStepResult, when set, is given each step's outcome as soon as that
	// step has ended, before Execute returns: exactly one of out and skip is
	// set, and it is the Execution or the Skip that Results will hold for the
	// step unless Execute ends with an error (cancelled; in exact mode a
	// failure ends it so and is not reported here). It is called from the
	// goroutine that ran the step, so a caller can use one index while the
	// other indexers are still running.
	OnStepResult func(step Step, out *Execution, skip *Skip)

	// OnInstall is called before a step's indexer is downloaded or built,
	// which can take minutes (go install, npm install); the function it
	// returns is called when the install has ended, either way.
	OnInstall func(step Step) (done func())
}

func (o Options) withDefaults() Options {
	if o.Runner == nil {
		o.Runner = ExecRunner{}
	}
	return o
}

func (o Options) log() *slog.Logger {
	if o.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return o.Logger
}

// Step is one indexer that would run, or one that cannot.
type Step struct {
	Project Project
	Indexer Indexer
	Pin     Pin

	// Installed is set when the indexer is already usable. Preexisting tells
	// you whether it was found or would be installed.
	Installed Installed

	// NeedsProvision means the indexer is absent and would have to be
	// installed before this step could run.
	NeedsProvision bool

	// ProvisionRefused means the indexer is absent and the configuration
	// forbids installing it: accuracy.indexers.provision is never, or a
	// restriction (GRAPHLUME_OFFLINE among them) forbids downloads. Reason
	// says which.
	ProvisionRefused bool `json:",omitempty"`

	// NeedsBuildConsent means the step is blocked only because running it
	// runs the repository's own build, which the user has not agreed to for
	// this repository. Every tool it needs is present.
	NeedsBuildConsent bool

	// Advisory is a condition that degrades the index without stopping it.
	//
	// It exists because the worst outcome here is not a failure, it is a
	// SUCCESS-SHAPED one. scip-typescript on a project whose dependencies are
	// not installed exits 0, prints "done", and writes a smaller index with
	// external imports unresolved -- measured at 675 bytes against 732 for the
	// same project after `npm install`. Nothing in that run says the result is
	// worse; the user just gets fewer edges and no reason why.
	//
	// Advisory is not Blocked: a partial index is still worth having, and
	// refusing to build one would be the false-block failure the release check
	// is careful to avoid.
	Advisory string

	// Notes say what this step covers and what it leaves out, in sentences for
	// a user: a Cargo workspace's member count, and what a Rust run without the
	// build opt-in cannot see. They are printed with the run so that a reduced
	// proof is stated where it happens.
	Notes []string

	// NeedsManagedNode means the step lacks a usable Node.js (none, or one
	// older than MinNodeMajor) and is not blocked only because managed_node is
	// on: Execute installs the managed Node before running it, and skips the
	// step (or fails, under exact) when that install does not happen.
	NeedsManagedNode bool `json:",omitempty"`

	// MissingTools are the toolchain gaps blocking this step. A missing
	// toolchain is not fixable by provisioning: GraphLume will install
	// scip-java, it will not install a JDK.
	MissingTools []Tool

	// Blocked means this step cannot run as configured, and Reason says why in
	// a sentence meant for a user.
	Blocked bool
	Reason  string

	// Excluded distinguishes "the user told us not to" from "we cannot".
	//
	// It exists because of exact mode. Failing a run because a language the
	// user explicitly removed from accuracy.indexers.languages was not indexed
	// would be obeying and then punishing the same instruction. An excluded
	// step is reported as a skip and never counts toward Plan.Err.
	Excluded bool
}

// Plan is what would happen. It is data: producing one changes nothing.
type Plan struct {
	RepoRoot string
	Accuracy config.AccuracyMode

	// ProvisionPolicy is carried from user config so Execute honours the same
	// policy the plan was computed under. A zero value means `never`; see
	// policyOrDefault.
	ProvisionPolicy config.ProvisionPolicy

	// Restrictions are carried from the configuration for the same reason:
	// what the OS policy, the environment, the user config and the
	// repository config forbid (downloads, repository builds).
	Restrictions security.Restrictions

	Runner string
	// Containers names languages indexed in a container whatever Runner says
	// (accuracy.indexers.containers). Use RunnerFor.
	Containers map[Language]bool
	Timeout    time.Duration
	Projects   []Project
	Toolchain  Toolchain
	Steps      []Step

	// SvelteProjects are the TypeScript projects with a Svelte config file,
	// and Svelte2TSX the pinned converter that turns their components into
	// TypeScript for scip-typescript, when it is installed. Both stay empty
	// under the container runner, where the converter is not run. Not part
	// of the JSON form, which predates them.
	SvelteProjects []string  `json:"-"`
	Svelte2TSX     Installed `json:"-"`

	NodeHeapMB  int
	MaxParallel int

	// PassEnv is accuracy.indexers.pass_env (user config only): variables
	// passed to every indexer beyond childenv's allow-list.
	PassEnv []string

	// ContainerMemory and ContainerCPUs bound every indexer container
	// (accuracy.indexers.container_memory and container_cpus, user config
	// only). Empty means the Executor's defaults.
	ContainerMemory string `json:"-"`
	ContainerCPUs   string `json:"-"`

	// AllowRepoBuild is the caller's opt-in to indexers that run the
	// repository's own build, carried so that Execute builds the same
	// commands the plan described: a Rust run without it is told not to run
	// build scripts or procedural macros.
	AllowRepoBuild bool

	// BuildConsent is the per-language consent from the user config, so
	// Execute honours what the plan was computed under.
	BuildConsent map[Language]bool

	// CIProved is the set of languages the user answered "CI only" for in
	// RepoRoot.
	CIProved map[Language]bool

	// MountLocalArtifacts carries the user's opt-in to giving a containerised
	// build the host's artifact cache (~/.m2). USER config only: a repository
	// must never be able to ask for its own build to be handed the developer's
	// cache. Off by default.
	MountLocalArtifacts bool

	// W6 keys copied from config (user config only).
	NPMInstall        string
	ManagedNode       bool
	ContainerWorkcopy bool
	JavaOffline       bool
	// JavaNetwork is accuracy.indexers.java_network: the containerised Java
	// build has a network. Off, it runs with --network=none.
	JavaNetwork bool
	// ManagedNodeBin is the bin directory of the managed Node that stands in
	// for the system one, or "" when none is used.
	ManagedNodeBin string

	// Sources counts source files per language for the languages whose code
	// can exist without a project marker (Python, C and C++, C#). It is how
	// `indexers list` reports twelve Python scripts with no pyproject.toml, or
	// a C++ tree built by SCons, instead of saying nothing about them.
	Sources map[Language]int `json:",omitempty"`

	// Note explains a plan with no steps, so that `graphlume indexers list` on a
	// fast-mode configuration says why rather than printing nothing.
	Note string
}

// Runnable returns the steps that would actually execute.
func (p Plan) Runnable() []Step {
	var out []Step
	for _, s := range p.Steps {
		if !s.Blocked {
			out = append(out, s)
		}
	}
	return out
}

// BlockedSteps returns the steps that cannot run and why.
func (p Plan) BlockedSteps() []Step {
	var out []Step
	for _, s := range p.Steps {
		if s.Blocked {
			out = append(out, s)
		}
	}
	return out
}

// Err reports why this plan cannot be carried out as configured, or nil.
//
// Only AccuracyExact can produce an error here, and that is the entire point of
// the mode. `auto` skipping a language is correct behaviour — the run continues
// with heuristic edges, labelled as such. `exact` skipping a language would mean
// publishing a run marked exact whose Java edges were guessed, which is the one
// thing the confidence system exists to make impossible. So it fails, and the
// message names the language and the missing tool, because "exact mode failed"
// with no further detail is an error a user cannot act on.
func (p Plan) Err() error {
	if p.Accuracy != config.AccuracyExact {
		return nil
	}
	blocked := p.BlockedSteps()
	if len(blocked) == 0 {
		return nil
	}
	var (
		langs []string
		seen  = map[Language]bool{}
		parts []string
	)
	for _, s := range blocked {
		if s.Excluded {
			continue
		}
		if !seen[s.Project.Language] {
			seen[s.Project.Language] = true
			langs = append(langs, string(s.Project.Language))
		}
		parts = append(parts, fmt.Sprintf("%s (%s): %s", s.Project.Language, s.Project.Dir, s.Reason))
	}
	if len(parts) == 0 {
		return nil
	}
	sort.Strings(langs)
	err := errs.Wrap(errs.KindUnsupported, "indexer.Plan", fmt.Errorf(
		"accuracy.mode=exact requires compiler-backed indexing for every detected language, "+
			"but %s cannot be indexed here:\n  - %s\n"+
			"install the missing tools, or set accuracy.mode to auto to accept heuristic edges for them",
		strings.Join(langs, ", "), strings.Join(parts, "\n  - ")))
	// Languages and tool names are a fixed public vocabulary, so they are safe
	// in Fields; nothing here is repository content. See internal/errs.
	return err.WithField("languages", langs).WithField("mode", string(config.AccuracyExact))
}

// Results is what Execute did.
type Results struct {
	// Indexes are the .scip files produced, ready for scip.Ingester.
	Indexes []Execution

	// OutputDir holds them, and nothing else: Execute prunes every build cache
	// a contained run wrote beside them before returning, and removes the
	// directory outright when it produced no index. The caller removes what
	// is left (CleanupOutput) once the indexes have been ingested.
	OutputDir string

	// Provisioned lists indexers installed during this run. Empty is the good
	// case.
	Provisioned []Installed

	// Skipped explains everything that did not run. In `auto` this is normal
	// and must be surfaced: a user whose Java edges are heuristic deserves to
	// know it was because mvn is missing, not because GraphLume decided Java was
	// unimportant.
	Skipped []Skip
}

// Skip is one thing that did not run, and why.
type Skip struct {
	Project      Project
	Indexer      Indexer
	Reason       string
	MissingTools []Tool
	Err          error

	// NotInstalled means the step was skipped because what it needed (its
	// indexer, or the managed Node) could not be installed: a failed install
	// rather than a toolchain the plan already found missing.
	NotInstalled bool `json:",omitempty"`

	// Diagnostic is the first lines the indexer printed before failing.
	//
	// Captured all along and dropped on the floor: a failed Java index
	// surfaced as "scip-java skipped: indexer failed" and nothing else, while
	// the actual cause sat one struct field away —
	// "Multiple build tools detected: Maven, Gradle" for one repository,
	// "AccessDeniedException: /.cache" for another. Neither is guessable, and
	// both name their own fix.
	Diagnostic string
}

// String renders "java at services/api: mvn is not installed".
func (s Skip) String() string { return s.Project.String() + ": " + s.Reason }

// NewPlan reports what indexing this repository would involve.
//
// It is pure inspection: it stats marker files, probes tool versions, and asks
// whether each indexer is already present. It creates no directories, installs
// nothing, prompts nobody and runs no build. That is what makes it safe to call
// from `graphlume indexers list` and from `graphlume doctor`.
//
// The only inputs are repoRoot and cfg. cfg's execution fields — accuracy mode,
// provisioning policy, runner, language filter, timeout — can only have come
// from ~/.config/graphlume/config.yml, because internal/config's repo-side struct
// has no fields that could set them. Nothing is read out of the repository here
// beyond the names of marker files.
//
// (The obvious name for this function is Plan, which is taken by the type it
// returns. NewPlan is the Go-shaped compromise.)
func NewPlan(ctx context.Context, repoRoot string, cfg config.Config) (Plan, error) {
	return NewPlanWith(ctx, repoRoot, cfg, Options{})
}

// NewPlanWith is NewPlan with an injected Runner and audit sink. It exists so
// that planning can be tested without a JVM, a network or a Docker daemon.
func NewPlanWith(ctx context.Context, repoRoot string, cfg config.Config, opts Options) (Plan, error) {
	opts = opts.withDefaults()

	abs, err := filepath.Abs(repoRoot)
	if err != nil {
		return Plan{}, errs.Wrap(errs.KindInvalid, "indexer.Plan", err)
	}

	plan := Plan{
		RepoRoot:            abs,
		Accuracy:            cfg.Accuracy,
		ProvisionPolicy:     cfg.ProvisionPolicy,
		Restrictions:        cfg.Restrictions,
		Runner:              cfg.IndexerRunner,
		Containers:          containerLanguages(cfg.IndexerContainers),
		Timeout:             cfg.IndexerTimeout,
		MountLocalArtifacts: cfg.IndexerMountLocalArtifacts,
		NPMInstall:          cfg.IndexerNPMInstall,
		ManagedNode:         cfg.IndexerManagedNode,
		ContainerWorkcopy:   cfg.IndexerContainerWorkcopy,
		JavaOffline:         cfg.IndexerJavaOffline,
		JavaNetwork:         cfg.IndexerJavaNetwork,
		NodeHeapMB:          cfg.IndexerNodeHeapMB,
		PassEnv:             cfg.IndexerPassEnv,
		ContainerMemory:     cfg.IndexerContainerMemory,
		ContainerCPUs:       cfg.IndexerContainerCPUs,
		MaxParallel:         cfg.IndexerMaxParallel,
		AllowRepoBuild:      cfg.Restrictions.PermitRepoBuild(opts.AllowRepoBuild),
		BuildConsent:        buildConsentFrom(cfg),
		CIProved:            ciProvedFrom(cfg),
	}
	if plan.Runner == "" {
		plan.Runner = RunnerNative
	}
	if plan.Timeout <= 0 {
		plan.Timeout = DefaultTimeout
	}

	if cfg.Accuracy == config.AccuracyFast {
		// Deliberately before detection. `fast` promises tree-sitter only and
		// seconds to index, so it must not pay for a repository walk or a
		// single subprocess.
		plan.Note = "accuracy.mode=fast: no compiler-backed indexer runs"
		return plan, nil
	}

	// Detection skips what index.exclude leaves out: scip-typescript once ran
	// over an excluded folder and its index matched nothing.
	var excluded func(string, bool) bool
	if w, werr := afs.NewWalker(abs, cfg); werr == nil {
		excluded = w.Excluded
	}
	projects, sources, err := detectFolding(ctx, abs, excluded, cfg.IndexerMaxFoldModules)
	if err != nil {
		return plan, err
	}
	plan.Projects = projects
	plan.Sources = sources
	if len(projects) == 0 {
		plan.Note = "no Java, TypeScript, Go, Python, C/C++, C# or Rust project markers found"
		return plan, nil
	}

	plan.Toolchain = Probe(ctx, opts.Runner, opts.Audit, toolsFor(projects, plan.RunnerFor)...)

	// A managed Node the user turned on stands in for a missing or too-old
	// system Node. It is only used when already installed here; Execute
	// installs it.
	if cfg.IndexerManagedNode {
		if bin := ManagedNodeBin(); bin != "" {
			if !plan.Toolchain.Has(ToolNode) || nodeTooOld(plan.Toolchain.Tools[ToolNode].Version) {
				if plan.Toolchain.Tools == nil {
					plan.Toolchain.Tools = map[Tool]ToolStatus{}
				}
				plan.Toolchain.Tools[ToolNode] = ToolStatus{Tool: ToolNode, Present: true,
					Path: filepath.Join(bin, nodeExe()), Version: "v" + ManagedNodeVersion}
				plan.ManagedNodeBin = bin
			}
		}
	}
	// The probe looks in GraphLume's toolchain directories after PATH, so a
	// managed Node that is not on PATH is still found and reported present.
	// The indexers that need it run `exec node`, so its directory has to go
	// on their PATH too, whatever managed_node says now.
	if st := plan.Toolchain.Tools[ToolNode]; plan.ManagedNodeBin == "" && st.Present && st.Path != "" {
		if bin := ManagedNodeBin(); bin != "" && filepath.Dir(st.Path) == bin {
			plan.ManagedNodeBin = bin
		}
	}

	prov := &Provisioner{
		NPMInstall:   cfg.IndexerNPMInstall,
		ManagedNode:  cfg.IndexerManagedNode,
		Runner:       opts.Runner,
		Policy:       cfg.ProvisionPolicy,
		Prompt:       opts.Prompt,
		Audit:        opts.Audit,
		Timeout:      plan.Timeout,
		AssumeYes:    opts.AssumeYes,
		RunnerKind:   plan.Runner,
		Containers:   plan.Containers,
		Restrictions: cfg.Restrictions,
	}

	allowed := languageFilter(cfg.IndexerLanguages)
	found := map[Indexer]Installed{}
	for _, p := range projects {
		if p.Language == LangRust && cargoWorkspaceCovers(abs, projects, p) {
			// A member crate is part of the workspace whose root is already a
			// step: one rust-analyzer run from the root reads all of them.
			continue
		}
		plan.Steps = append(plan.Steps, planStep(ctx, p, plan, cfg, allowed, prov, opts, found))
	}
	if plan.RunnerFor(LangTypeScript) == RunnerNative {
		plan.SvelteProjects = svelteProjects(abs, plan.Steps)
		if len(plan.SvelteProjects) > 0 {
			if inst, ok := prov.Available(ctx, Svelte2TSXPin()); ok {
				plan.Svelte2TSX = inst
			}
		}
	}
	return plan, nil
}

// availableOnce is Provisioner.Available, asked once per indexer for the whole
// plan. A monorepo has a project per package, and every one of them asked the
// same tool for its version: twenty TypeScript projects meant twenty starts of
// a Node program, four seconds of a plan that `resolve` now builds every time.
// Only an indexer that was found is remembered; a missing one is looked up
// again, which costs a PATH search and nothing else.
func availableOnce(ctx context.Context, prov *Provisioner, pin Pin, found map[Indexer]Installed) (Installed, bool) {
	if inst, ok := found[pin.Indexer]; ok {
		return inst, true
	}
	inst, ok := prov.Available(ctx, pin)
	if ok {
		found[pin.Indexer] = inst
	}
	return inst, ok
}

// allowedFor is the plan-time consent for lang. It falls back to
// cfg.RepoBuildAllowed so direct planStep callers without BuildConsent still
// honour recorded consent. It applies the restrictions itself: opts carries
// the raw --allow-repo-build, and a caller that skipped the CLI's clamp must
// still not get a build a layer forbids.
func allowedFor(plan Plan, cfg config.Config, opts Options, lang Language) bool {
	if repoBuildForbiddenBy(plan, cfg) != "" {
		return false
	}
	return opts.AllowRepoBuild || plan.BuildConsent[lang] || cfg.RepoBuildAllowed(string(lang))
}

// repoBuildForbiddenBy names the restriction layer that forbids repository
// builds for this plan, or is empty.
func repoBuildForbiddenBy(plan Plan, cfg config.Config) string {
	if by := plan.Restrictions.RepoBuildForbiddenBy; by != "" {
		return by
	}
	return cfg.Restrictions.RepoBuildForbiddenBy
}

// buildBlockReason is why a step that runs the repository's build is
// blocked: what the build runs, then the way to agree to it, or, when a
// restriction forbids repository builds, the layer that does, since no
// consent or flag lifts it.
func buildBlockReason(plan Plan, cfg config.Config, what, remedy string) string {
	if by := repoBuildForbiddenBy(plan, cfg); by != "" {
		return what + "; " + by + " forbids repository builds (allow_repo_build: false), so it is not run"
	}
	return what + "; " + remedy
}

// planStep decides the fate of one project. It calls Provisioner.Available,
// which looks the binary up and asks its version — read-only, and the reason
// "already installed" never turns into a download here.
func planStep(ctx context.Context, p Project, plan Plan, cfg config.Config,
	allowed map[Language]bool, prov *Provisioner, opts Options, found map[Indexer]Installed) Step {

	step := Step{Project: p}

	pin, ok := PinFor(p.Language)
	if !ok {
		step.Blocked = true
		step.Reason = "no SCIP indexer is wired up for " + string(p.Language)
		return step
	}
	step.Pin = pin
	step.Indexer = pin.Indexer

	// A user who restricted accuracy.indexers.languages made a deliberate
	// choice in their own config file, so an excluded language is a skip rather
	// than a failure — including under `exact`, where honouring the restriction
	// is what the user asked for. It is still reported.
	if allowed != nil && !allowed[p.Language] {
		step.Blocked = true
		step.Excluded = true
		step.Reason = "excluded by accuracy.indexers.languages"
		return step
	}

	// Before the tools: an Android project is not indexed whatever is
	// installed, so a JDK or Docker offered for it is an errand.
	if p.Language == LangJava && isAndroidProject(filepath.Join(plan.RepoRoot, p.Dir)) {
		step.Blocked = true
		step.Reason = "Android Gradle project detected; scip-java does not index Android builds without the Android SDK. Tree-sitter indexing is active for its Java/Kotlin files."
		return step
	}

	if missing := plan.Toolchain.Missing(RequiredTools(p, plan.RunnerFor(p.Language))...); len(missing) > 0 {
		step.MissingTools = missing
		step.Blocked = true
		step.Reason = missingToolsReason(missing, plan.RunnerFor(p.Language))
	} else {
		applyNodePreflight(&plan, &step)
	}
	if step.Blocked && onlyNodeMissing(step.MissingTools) && managedNodeWillProvision(plan, cfg) {
		// Node is the only gap and Execute installs the managed Node first.
		step.Blocked, step.Reason, step.MissingTools = false, "", nil
		step.NeedsManagedNode = true
	}
	if step.Blocked {
		return step
	}

	// Reasons a project cannot be indexed that cost nothing to find out and
	// that no install fixes. They come before availability: a user told to
	// install an indexer and then told it cannot run has been sent on an
	// errand.
	if why := projectBlock(plan.RepoRoot, p); why != "" {
		step.Blocked = true
		step.Reason = why
		return step
	}

	// Preflight before consent, deliberately. Asking a user to accept running
	// an untrusted build, and only then discovering the indexer could never
	// have compiled it, spends their trust on nothing.
	step.Advisory = dependencyAdvisory(p, filepath.Join(plan.RepoRoot, p.Dir))

	if plan.RunnerFor(p.Language) == RunnerDocker {
		if why := releaseMismatch(pin, filepath.Join(plan.RepoRoot, p.Dir)); why != "" {
			step.Blocked = true
			step.Reason = why
			return step
		}
	}

	if plan.CIProved[p.Language] && needsBuildConsent(p.Language, plan.RunnerFor(p.Language)) && !allowedFor(plan, cfg, opts, p.Language) {
		// The user chose to build this only in CI. Not a question to ask
		// again: say where the proof comes from.
		step.Blocked = true
		step.Reason = "proved in CI: run `graphlume scip pull` after CI has run to import the compiler index"
		return step
	}

	if p.Language == LangCPP && !allowedFor(plan, cfg, opts, LangCPP) {
		// scip-clang reads the compiler invocations out of the repository's own
		// compile_commands.json: which compiler, with which flags. That file is
		// repository-controlled, so what it names is code the repository
		// chooses, and running it needs the same explicit opt-in as a build.
		step.Blocked = true
		step.Reason = buildBlockReason(plan, cfg, "indexing C/C++ runs the compilers and flags named in the repository's "+
			"compile_commands.json, which executes code the repository chooses",
			"`graphlume init` asks once for this repository, or re-run with --allow-repo-build")
		step.NeedsBuildConsent = true
		return step
	}

	if p.Language == LangRust {
		// Not blocked without the opt-in: rust-analyzer is run with its build
		// scripts and procedural macros switched off and cargo kept offline,
		// which executes nothing the repository wrote. The notes say what that
		// costs the proof; --allow-repo-build runs them.
		step.Notes = rustNotes(plan.RepoRoot, p, allowedFor(plan, cfg, opts, LangRust))
	}

	if p.Language == LangCSharp && !allowedFor(plan, cfg, opts, LangCSharp) {
		// scip-dotnet opens the project through MSBuild, which evaluates the
		// repository's project files and runs the targets and tasks they (and
		// the props and targets they import) define, and it runs
		// `dotnet restore` first, which fetches NuGet packages over the
		// network. Neither can be switched off to a point where the repository
		// has no say, so it needs the same explicit opt-in as a Maven build.
		step.Blocked = true
		step.Reason = buildBlockReason(plan, cfg, "indexing C# loads the projects through MSBuild and restores their NuGet packages, "+
			"which runs targets and tasks the repository defines and fetches packages over the network, "+
			"which executes code the repository chooses",
			"`graphlume init` asks once for this repository, or re-run with --allow-repo-build")
		step.NeedsBuildConsent = true
		// Whether the indexer is installed is still worth knowing: it lets
		// guided setup offer the pinned install, which runs nothing of the
		// repository's.
		if inst, available := availableOnce(ctx, prov, pin, found); available {
			step.Installed = inst
		} else {
			step.NeedsProvision = true
		}
		return step
	}

	if p.Language == LangJava && !allowedFor(plan, cfg, opts, LangJava) {
		step.Blocked = true
		if plan.RunnerFor(LangJava) == RunnerDocker {
			// The container keeps the build off the host, but Maven or Gradle
			// still run the repository's build scripts and plugins in it, so
			// it needs the same yes as the native build, and a layer that
			// forbids repository builds forbids this one too.
			step.Reason = buildBlockReason(plan, cfg, "indexing Java runs the repository's own "+javaBuildName(p)+" build, in a container here, "+
				"which still executes code from the repository",
				"`graphlume init` asks once for this repository, or resolve with --allow-repo-build")
		} else {
			step.Reason = buildBlockReason(plan, cfg, "indexing Java runs the repository's own "+javaBuildName(p)+" build, which executes "+
				"arbitrary code from the repository",
				"`graphlume init` asks once for this repository, or resolve with --allow-repo-build")
		}
		// Not a consent question while a layer forbids builds: no answer
		// lifts that.
		step.NeedsBuildConsent = repoBuildForbiddenBy(plan, cfg) == ""
		return step
	}

	if p.Language == LangJava && plan.RunnerFor(LangJava) == RunnerDocker {
		var adv string
		switch {
		case !plan.JavaNetwork:
			adv = "the Java build container has no network (its JDK is fetched apart, without the repository), " +
				"so a build that has to download dependencies or a wrapper's distribution fails; " +
				"accuracy.indexers.java_network: true in your user config gives it one " +
				"(with container_workcopy: true the downloads are kept, and later runs need none)"
		case !plan.JavaOffline:
		case !plan.ContainerWorkcopy:
			adv = "java_offline needs container_workcopy: true (the offline build uses its persistent cache); running online"
		case !JVMHomeWarmed():
			adv = "java_offline: the first run is online, to fill the build cache; later runs have no network"
		}
		if adv != "" {
			if step.Advisory != "" {
				step.Advisory += "; "
			}
			step.Advisory += adv
		}
	}

	inst, available := availableOnce(ctx, prov, pin, found)
	if available {
		step.Installed = inst
		if inst.ProbeTimedOut {
			step.Notes = append(step.Notes, probeTimedOutNote(pin))
		}
		return step
	}
	if inst.ProbeTimedOut {
		// Found, but it did not answer in time, so whether it can run is
		// unknown. "Not installed" here sent people to install a tool they
		// have; nothing is offered or installed for a timeout.
		step.Blocked = true
		step.Reason = probeTimedOutReason(pin, inst)
		return step
	}

	step.NeedsProvision = true
	if pin.Channel == ChannelUser {
		step.Blocked = true
		step.Reason = pin.Binary + " is not installed; it is user-installed, and GraphLume does not install it (no pinned release of it): " + pin.InstallHint
		return step
	}
	if pin.Channel == ChannelDocker && plan.RunnerFor(p.Language) != RunnerDocker {
		// Installing scip-java natively means letting coursier fetch JVM
		// artifacts and wiring it into the build — a host mutation with a much
		// larger surface than `go install` or `npm i -g`, and one this package
		// declines to perform on the user's behalf.
		step.Blocked = true
		step.Reason = pin.Binary + " is not installed; GraphLume installs it only as a container image, " +
			"so either install it yourself or set accuracy.indexers.runner to docker"
		return step
	}
	if cfg.ProvisionPolicy == config.ProvisionNever {
		step.Blocked = true
		step.ProvisionRefused = true
		step.Reason = fmt.Sprintf("%s is not installed and accuracy.indexers.provision is never", pin.Ref())
		return step
	}
	if by := cfg.Restrictions.DownloadsForbiddenBy; by != "" {
		step.Blocked = true
		step.ProvisionRefused = true
		step.Reason = fmt.Sprintf("%s is not installed and %s forbids network downloads; install it yourself", pin.Ref(), by)
		return step
	}
	if err := pin.verifiable(); err != nil {
		// No recorded digest means provisioning would refuse anyway; saying so
		// in the plan is better than promising an install that cannot happen.
		step.Blocked = true
		step.Reason = fmt.Sprintf("%s is not installed and has no pinned digest recorded, so it cannot be verified", pin.Ref())
		return step
	}
	return step
}

func missingToolsReason(missing []Tool, runner string) string {
	names := make([]string, len(missing))
	for i, t := range missing {
		names[i] = string(t)
	}
	if runner == RunnerDocker && len(missing) == 1 && missing[0] == ToolDocker {
		return "accuracy.indexers.runner is docker but no Docker daemon answered"
	}
	verb := "is"
	if len(missing) > 1 {
		verb = "are"
	}
	reason := strings.Join(names, ", ") + " " + verb + " not installed"
	// A JVM build tool is the one a user may not want to install for the
	// sake of an index, and the container route needs none of them.
	for _, t := range missing {
		if t == ToolDotnet {
			return reason + ": scip-dotnet needs the .NET SDK first (" + dotnetSDKHint + "), then " +
				"`dotnet tool install --global scip-dotnet`"
		}
		if t == ToolSbt {
			return reason + ": this is an sbt build (build.sbt), and scip-java indexes it by running sbt " +
				"on a JDK; Gradle and Maven are not used. Install sbt (https://www.scala-sbt.org/download) " +
				"and run graphlume init --all again"
		}
		if t == ToolBazel {
			return reason + ": this is a Bazel build (MODULE.bazel or WORKSPACE), and scip-java indexes it " +
				"by running bazel; Gradle and Maven are not used. Install Bazel (https://bazel.build/install) " +
				"and run graphlume init --all again"
		}
	}
	for _, t := range missing {
		if t == ToolJava || t == ToolMaven || t == ToolGradle {
			return reason + " (looked on PATH and where JDKs, Maven and Gradle are usually installed): " +
				"install it and run graphlume init --all again, or run Java in a container " +
				"(accuracy.indexers.containers: [java]), which needs none of them on this machine"
		}
	}
	return reason
}

// probeTimedOutNote goes with a step whose indexer was found but did not
// answer its version probe in time: it runs, with its version unknown.
func probeTimedOutNote(pin Pin) string {
	return fmt.Sprintf("%s did not answer %s within %s (timed out); its version is unknown for this run",
		pin.Binary, strings.Join(pin.VersionArgs, " "), probeTimeout)
}

// probeTimedOutReason is why a step is blocked when the probe that decides
// whether its indexer can run timed out.
func probeTimedOutReason(pin Pin, inst Installed) string {
	if inst.Image != "" {
		return fmt.Sprintf("docker did not answer `docker image inspect %s` within %s (timed out), so whether the "+
			"pinned image is present is unknown; nothing was pulled or run: resolve again when the machine is less busy",
			inst.Image, probeTimeout)
	}
	return fmt.Sprintf("%s was found but did not answer %s within %s (timed out), so whether it can run is unknown; "+
		"nothing was installed or run: resolve again when the machine is less busy",
		pin.Binary, strings.Join(pin.VersionArgs, " "), probeTimeout)
}

// languageFilter turns accuracy.indexers.languages into a set. Nil means no
// restriction, which is different from an empty set.
func languageFilter(langs []string) map[Language]bool {
	if len(langs) == 0 {
		return nil
	}
	set := make(map[Language]bool, len(langs))
	for _, l := range langs {
		set[Language(strings.ToLower(strings.TrimSpace(l)))] = true
	}
	// A user writing `languages: [ts]` or `[js]` means TypeScript. Accepting
	// the obvious aliases beats silently indexing nothing.
	if set["ts"] || set["javascript"] || set["js"] {
		set[LangTypeScript] = true
	}
	if set["py"] {
		set[LangPython] = true
	}
	if set["c"] || set["c++"] || set["cxx"] {
		set[LangCPP] = true
	}
	if set["rs"] {
		set[LangRust] = true
	}
	if set["golang"] {
		set[LangGo] = true
	}
	if set["jvm"] || set["kotlin"] || set["scala"] {
		set[LangJava] = true
	}
	return set
}

// Execute carries out a plan: provisions what policy allows, runs what can run.
//
// The accuracy modes differ only here, and each behaves as documented:
//
//   - fast returns immediately having run nothing.
//   - auto runs every step whose toolchain is present and reports the rest as
//     Skips. The caller falls back to heuristic resolution for those languages
//     and labels the edges accordingly.
//   - exact refuses to start if any detected language is blocked. It does not
//     index the languages it can and quietly omit the rest, because a run
//     published as exact with silent gaps is a false claim about the graph.
func Execute(ctx context.Context, plan Plan, opts Options) (res Results, err error) {
	opts = opts.withDefaults()
	log := opts.log()

	// Whatever way this returns, the output directory holds only the indexes
	// that were produced, and holds nothing at all if none were. The
	// container route points HOME and the JVM's user.home at that directory
	// precisely so the build's caches land there instead of in the
	// repository; that is containment, not a promise to keep 700 MB of
	// somebody else's JDK under the system temp directory until the OS gets
	// round to it. Results.OutputDir outlives this call only so that
	// `scip import` can read the index later, and the index is the only
	// thing that has to survive.
	created := false
	defer func() {
		if res.OutputDir == "" {
			return
		}
		if len(res.Indexes) == 0 && created {
			CleanupOutput(res.OutputDir)
			res.OutputDir = ""
			return
		}
		if pruneErr := pruneOutput(res.OutputDir, res.Indexes); pruneErr != nil {
			log.Warn("could not prune the indexer output directory", "dir", res.OutputDir, "err", pruneErr)
		}
	}()

	if plan.Accuracy == config.AccuracyFast {
		return Results{}, nil
	}
	// Checked before anything is created, installed or run: exact failing must
	// be free of side effects, so that a user who fixes their toolchain and
	// re-runs is not recovering from a half-done state.
	if err := plan.Err(); err != nil {
		return Results{}, err
	}

	res = Results{OutputDir: opts.OutputDir}
	for _, s := range plan.BlockedSteps() {
		res.Skipped = append(res.Skipped, Skip{
			Project: s.Project, Indexer: s.Indexer,
			Reason: s.Reason, MissingTools: s.MissingTools,
		})
	}

	runnable := plan.Runnable()
	if len(runnable) == 0 {
		return res, nil
	}

	if res.OutputDir == "" {
		dir, dirErr := OutputDir()
		if dirErr != nil {
			return res, dirErr
		}
		res.OutputDir = dir
		created = true
	}

	prov := &Provisioner{
		NPMInstall:   plan.NPMInstall,
		ManagedNode:  plan.ManagedNode,
		Runner:       opts.Runner,
		Policy:       policyOrDefault(plan),
		Prompt:       opts.Prompt,
		Audit:        opts.Audit,
		Timeout:      plan.Timeout,
		AssumeYes:    opts.AssumeYes,
		RunnerKind:   plan.Runner,
		Containers:   plan.Containers,
		Restrictions: plan.Restrictions,
	}
	if v, ok := installedGo(plan.Toolchain); ok {
		prov.InstalledGo = v.String()
	}
	prov.Log = log
	if plan.ManagedNodeBin == "" && anyNeedsManagedNode(runnable) {
		bin, nodeErr := prov.EnsureManagedNode(ctx)
		if nodeErr != nil {
			if plan.Accuracy == config.AccuracyExact {
				return res, errs.Wrap(errs.KindOf(nodeErr), "indexer.Execute",
					fmt.Errorf("accuracy.mode=exact needs Node.js %d or newer for the TypeScript and Python indexers, "+
						"and the managed Node was not installed: %w", MinNodeMajor, nodeErr))
			}
			log.Warn("managed Node was not installed: " + nodeErr.Error())
			kept := runnable[:0:0]
			for _, s := range runnable {
				if !s.NeedsManagedNode {
					kept = append(kept, s)
					continue
				}
				res.Skipped = append(res.Skipped, Skip{
					Project: s.Project, Indexer: s.Indexer, MissingTools: []Tool{ToolNode}, Err: nodeErr, NotInstalled: true,
					Reason: "Node.js " + strconv.Itoa(MinNodeMajor) + " or newer is not installed and the managed Node was not installed: " + nodeErr.Error(),
				})
			}
			runnable = kept
			if len(runnable) == 0 {
				return res, nil
			}
		} else {
			plan.ManagedNodeBin = bin
			plan.Toolchain = plan.Toolchain.with(ToolStatus{Tool: ToolNode, Present: true,
				Path: filepath.Join(bin, nodeExe()), Version: "v" + ManagedNodeVersion})
		}
	}
	exec := &Executor{
		ManagedNodeBin:      plan.ManagedNodeBin,
		AllowRepoBuild:      plan.Restrictions.PermitRepoBuild(plan.AllowRepoBuild || opts.AllowRepoBuild),
		BuildAllowedFor:     func(l Language) bool { return plan.BuildConsent[l] },
		Restrictions:        plan.Restrictions,
		Runner:              opts.Runner,
		Audit:               opts.Audit,
		Timeout:             plan.Timeout,
		RunnerKind:          plan.Runner,
		Containers:          plan.Containers,
		Toolchain:           plan.Toolchain,
		MountLocalArtifacts: plan.MountLocalArtifacts,
		ContainerWorkcopy:   plan.ContainerWorkcopy,
		JavaOffline:         plan.JavaOffline,
		JavaNetwork:         plan.JavaNetwork,
		NodeHeapMB:          plan.NodeHeapMB,
		PassEnv:             plan.PassEnv,
		ContainerMemory:     plan.ContainerMemory,
		ContainerCPUs:       plan.ContainerCPUs,
		NoDownloads:         plan.DownloadsForbiddenBy() != "",
	}
	if v, ok := installedGo(plan.Toolchain); ok {
		exec.InstalledGo = v.String()
	}
	exec.Log = log

	if plan.MaxParallel > 1 && len(runnable) > 1 {
		return executeParallel(ctx, plan, runnable, prov, exec, res, opts, log)
	}

	for idx, s := range runnable {
		if err := ctx.Err(); err != nil {
			return res, errs.Wrap(errs.KindCancelled, "indexer.Execute", err)
		}

		inst, ran, err := installStep(ctx, plan, s, idx+1, len(runnable), prov, &res, opts)
		if err != nil {
			return res, err
		}
		if !ran {
			continue
		}

		if opts.OnStepStart != nil {
			opts.OnStepStart(s, idx+1, len(runnable))
		}
		stepStart := time.Now()

		log.Info("running indexer",
			"indexer", string(s.Indexer),
			"language", string(s.Project.Language),
			"project_dir", s.Project.Dir)

		out, err := exec.Run(ctx, inst, s.Project, plan.RepoRoot, res.OutputDir)
		dur := time.Since(stepStart)
		if opts.OnStepDone != nil {
			opts.OnStepDone(s, idx+1, len(runnable), dur, err)
		}
		if err != nil {
			if plan.Accuracy == config.AccuracyExact {
				return res, errs.Wrap(errs.KindOf(err), "indexer.Execute", err)
			}
			skip := Skip{
				Project: s.Project, Indexer: s.Indexer,
				Reason: failureReason(err), Err: err,
				Diagnostic: out.Diagnostic,
			}
			res.Skipped = append(res.Skipped, skip)
			if opts.OnStepResult != nil {
				opts.OnStepResult(s, nil, &skip)
			}
			continue
		}
		res.Indexes = append(res.Indexes, out)
		if opts.OnStepResult != nil {
			opts.OnStepResult(s, &out, nil)
		}
	}
	return res, nil
}

// failureReason renders why one indexer produced nothing.
//
// This was the constant "indexer failed", and the constant is why a real defect
// stayed invisible: scip-go exited 0 having loaded no packages, the tools print
// their progress only to a TTY so Diagnostic was empty, and the user was left
// with "scip-go skipped: indexer failed" and no thread to pull. The error
// already names the tool, the project and what happened; that sentence is the
// entire value of having caught it, and dropping it in favour of two generic
// words is the same mistake as letting failure look like an empty result.
//
// The op prefix ("indexer.Run: ") is stripped because it names a function in
// this package, which tells a user nothing about their repository.
func failureReason(err error) string {
	if err == nil {
		return "indexer failed"
	}
	var e *errs.Error
	if errors.As(err, &e) && e.Err != nil {
		return e.Err.Error()
	}
	return err.Error()
}

// policyOrDefault reads the provisioning policy off the plan, defaulting to the
// most restrictive value.
//
// The default is `never` rather than `prompt` because a Plan is an ordinary
// struct a caller can build by hand, and a zero value must not be able to
// authorise a download. Fail closed on the field that decides whether
// third-party code gets installed.
func policyOrDefault(plan Plan) config.ProvisionPolicy {
	if plan.ProvisionPolicy.Valid() {
		return plan.ProvisionPolicy
	}
	return config.ProvisionNever
}

// CleanupOutput removes an output directory produced by Execute. Callers should
// defer it once the indexes have been ingested.
func CleanupOutput(dir string) {
	owned, ok := ownedOutputDir(dir)
	if !ok {
		return
	}
	_ = os.RemoveAll(owned)
}

// ownedOutputDir reports whether dir is a directory this package created with
// OutputDir — and returns the path to act on if so.
//
// The name prefix alone was the whole check once, and a name is not ownership:
// a repository can contain a directory called graphlume-scip-anything, and a
// symlink under the temp root can carry the prefix while pointing at a home
// directory. Both would have been removed. So the path is resolved through
// every symlink first, and it counts as ours only if what it resolves to
// carries the prefix AND sits directly under the resolved temp root — the two
// facts OutputDir establishes and nothing else can fake. The resolved path is
// what gets acted on, so a link is never followed into somewhere else.
func ownedOutputDir(dir string) (string, bool) {
	if dir == "" || !strings.HasPrefix(filepath.Base(dir), "graphlume-scip-") {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(filepath.Base(resolved), "graphlume-scip-") || filepath.Dir(resolved) != tmp {
		return "", false
	}
	return resolved, true
}

// pruneOutput removes from an output directory everything that is not one of
// the indexes in keep: the build caches a contained run was told to write there
// (Maven's .m2, coursier's JDK archives), a tool's stray log, anything.
//
// Only ever a directory this package created under os.TempDir — the same
// ownership check CleanupOutput applies, see ownedOutputDir — so a
// caller-supplied Options.OutputDir that was not made by OutputDir() is left
// exactly as it was. Errors are collected rather
// than stopping at the first, because a cache that could not be removed is a
// smaller problem than a cache that was skipped because an earlier one failed.
func pruneOutput(dir string, keep []Execution) error {
	owned, ok := ownedOutputDir(dir)
	if !ok {
		return nil
	}
	dir = owned
	kept := make(map[string]bool, len(keep))
	for _, ix := range keep {
		if ix.IndexPath != "" {
			kept[filepath.Base(ix.IndexPath)] = true
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read output directory %s: %w", dir, err)
	}
	var failures []error
	for _, e := range entries {
		if kept[e.Name()] || e.Name() == janitor.OwnerFile {
			continue
		}
		if rmErr := os.RemoveAll(filepath.Join(dir, e.Name())); rmErr != nil {
			failures = append(failures, fmt.Errorf("remove %s: %w", e.Name(), rmErr))
		}
	}
	return errors.Join(failures...)
}

// isAndroidProject reports whether dir appears to be an Android Gradle project.
// scip-java cannot compile Android applications without the Android SDK, custom
// task bindings and AGP toolchain.
func isAndroidProject(dir string) bool {
	for _, m := range []string{"AndroidManifest.xml", "src/main/AndroidManifest.xml", "app/src/main/AndroidManifest.xml"} {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	for _, b := range []string{"build.gradle", "build.gradle.kts", "app/build.gradle", "app/build.gradle.kts"} {
		data, err := security.ReadRegularFile(filepath.Join(dir, b), security.MaxManifestBytes)
		if err == nil {
			s := string(data)
			if strings.Contains(s, "com.android.") || strings.Contains(s, "android {") {
				return true
			}
		}
	}
	return false
}

// RunnerFor is the runner the indexer for lang uses under this plan.
func (p Plan) RunnerFor(lang Language) string { return runnerFor(p.Runner, p.Containers, lang) }

// containerLanguages reads accuracy.indexers.containers.
func containerLanguages(names []string) map[Language]bool {
	if len(names) == 0 {
		return nil
	}
	out := make(map[Language]bool, len(names))
	for _, n := range names {
		out[Language(strings.ToLower(strings.TrimSpace(n)))] = true
	}
	return out
}
