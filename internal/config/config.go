// Package config loads GraphLume settings from two distinct trust domains.
//
// THE SECURITY BOUNDARY IN THIS FILE IS LOAD-BEARING.
//
// Repository config (.graphlume.yml, committed and therefore attacker-supplied
// when you clone an untrusted repo) may only influence what gets indexed.
// It may never influence what gets EXECUTED.
//
// Indexer provisioning runs third-party binaries and build systems — Maven and
// Gradle plugins execute arbitrary code by design. If a repo could name the
// indexer to run or the URL to fetch it from, then `git clone && graphlume
// index` would be remote code execution. So those settings live exclusively in
// user config (see UserConfigPath; ~/.config on Linux, ~/Library/Application
// Support on macOS), which the repo cannot write.
//
// Spec §33 lists "avoid arbitrary command execution" in the threat model; this
// package is where that is enforced.
package config

import (
	"github.com/sutrakam/graphlume/internal/arch"
	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/internal/security"

	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

// AccuracyMode selects how cross-file references are resolved.
type AccuracyMode string

const (
	// AccuracyFast uses tree-sitter only. No toolchain, seconds to index,
	// heuristic confidence.
	AccuracyFast AccuracyMode = "fast"

	// AccuracyAuto uses compiler-backed indexers where a toolchain is present
	// and falls back to heuristics elsewhere, labelling each edge accordingly.
	AccuracyAuto AccuracyMode = "auto"

	// AccuracyExact requires compiler-backed indexing for every detected
	// language and fails loudly when that is impossible. Slow — it runs real
	// builds — but every edge is compiler-proven.
	AccuracyExact AccuracyMode = "exact"
)

func (m AccuracyMode) Valid() bool {
	switch m {
	case AccuracyFast, AccuracyAuto, AccuracyExact:
		return true
	}
	return false
}

// ProvisionPolicy controls whether GraphLume may install third-party indexers.
type ProvisionPolicy string

const (
	// ProvisionNever refuses to download anything. Safest; `exact` mode then
	// works only with already-installed indexers.
	ProvisionNever ProvisionPolicy = "never"

	// ProvisionPrompt asks before each download. The default: provisioning is
	// never silent.
	ProvisionPrompt ProvisionPolicy = "prompt"

	// ProvisionAuto downloads without asking. Requires an explicit opt-in and
	// still verifies checksums.
	ProvisionAuto ProvisionPolicy = "auto"
)

func (p ProvisionPolicy) Valid() bool {
	switch p {
	case ProvisionNever, ProvisionPrompt, ProvisionAuto:
		return true
	}
	return false
}

// How GraphLume installs its npm-distributed indexers
// (accuracy.indexers.npm_install).
const (
	// NPMInstallNPM runs `npm install --global --prefix ~/.graphlume/npm`
	// over tarballs GraphLume verified, for a private registry. npm resolves
	// the dependencies.
	NPMInstallNPM = "npm"
	// NPMInstallNative fetches every package of the closure from an
	// embedded manifest, checks each SHA-512, and unpacks it with no npm:
	// the default.
	NPMInstallNative = "native"
	// NPMInstallNPMCI writes the embedded closure as a package-lock.json and
	// runs `npm ci --ignore-scripts`, so npm installs exactly that closure.
	NPMInstallNPMCI = "npm-ci"
)

// Where Vue single-file-component mirrors are written
// (accuracy.indexers.vue_mirrors).
const (
	VueMirrorsBeside = "beside" // <file>.vue.ts next to the component (1.0)
	VueMirrorsShadow = "shadow" // <project>/.graphlume/shadow/<rel>.vue.ts
)

// MCPProfile bounds how many tools are exposed to an agent.
//
// This is a correctness setting, not cosmetics: every exposed tool's schema is
// injected into the agent's context on every request. A server exposing forty
// tools degrades tool selection and burns the very context GraphLume exists to
// save.
type MCPProfile string

const (
	// Counts are deliberately not stated here. They were, and they were wrong
	// in both directions — "~6" for a set of 7 and "~15" for a set of 9 — because
	// a number in a comment beside a list in another package drifts the first
	// time either changes. internal/mcp.profileTools is the definition, and
	// `graphlume serve --list-tools` prints what a profile actually exposes.
	MCPMinimal   MCPProfile = "minimal"   // lookup, search and task context
	MCPStandard  MCPProfile = "standard"  // adds blast radius and test discovery
	MCPFull      MCPProfile = "full"      // every enabled capability
	MCPCompact   MCPProfile = "compact"   // single front-door tool: saves prompt tokens
	MCPFrontdoor MCPProfile = "frontdoor" // alias for compact
)

// DefaultProfile is the MCP profile used when nothing chooses one: what
// `serve` exposes without --profile or mcp.profile, and therefore what an
// entry written by `install`, `init` or `setup` gets when the user named no
// profile and the client has none of its own (the entry then names none; see
// entryProfile in internal/cli). One constant, so the commands cannot drift
// apart again; TestDefaultProfileAgreement and
// TestEveryEntryPointWritesTheSameProfile (internal/cli) fail if one does.
//
// minimal. Which of minimal or compact serves agents better is for a paired
// agent evaluation to decide, not schema size.
const DefaultProfile = MCPMinimal

// TextOnly reports whether the profile answers in text alone unless
// mcp.structured_content asks for the structured copy: the two profiles built
// to be cheap in an agent's context. An empty profile is the default one.
func (p MCPProfile) TextOnly() bool {
	switch p {
	case "", MCPMinimal, MCPCompact, MCPFrontdoor:
		return true
	}
	return false
}

func (p MCPProfile) Valid() bool {
	switch p {
	case MCPMinimal, MCPStandard, MCPFull, MCPCompact, MCPFrontdoor:
		return true
	}
	return false
}

// RepoConfig is the repository-scoped configuration (.graphlume.yml).
//
// UNTRUSTED. Everything here describes *what to index*, never *what to run*.
// Adding an execution-capable field to this struct reintroduces the RCE this
// package exists to prevent.
type RepoConfig struct {
	Project struct {
		Name string `yaml:"name"`
	} `yaml:"project"`

	Index struct {
		Include []string `yaml:"include"`
		Exclude []string `yaml:"exclude"`

		// LanguageOverrides maps a glob to the language its files are written
		// in, for the cases content heuristics cannot settle.
		//
		// SAFE IN UNTRUSTED CONFIG, for the reason architecture rules are: it
		// is declarative data. A glob is matched by the hand-written matcher
		// index.include uses, never compiled as a regular expression, and the
		// value can only name a grammar that is already compiled in. The worst
		// a hostile entry can do is route files to the wrong grammar, which
		// costs symbols from those files and is bounded by the per-file parse
		// timeout: the same reach a repository already has by committing a
		// file with a misleading extension.
		LanguageOverrides LanguageOverrides `yaml:"language_overrides"`

		// MaxFileBytes is the largest file that is read, parsed and
		// text-indexed. A larger text file, up to OversizedScanMaxBytes, is
		// marked oversized: its text is searchable and a line scan finds its
		// definitions, but it is not parsed. Anything larger is recorded as
		// skipped, with its size, and named by `graphlume index` and
		// `graphlume status`.
		//
		// SAFE IN UNTRUSTED CONFIG ONLY BECAUSE IT IS BOUNDED. Parsing costs
		// memory in proportion to the source, so an unbounded value here would
		// let a cloned repository choose how much memory `graphlume index`
		// uses. Validate rejects anything outside
		// MinMaxFileBytes..HardMaxFileBytes, and the pipeline admits large
		// files a few at a time whatever the limit is.
		MaxFileBytes int64 `yaml:"max_file_bytes"`

		// AutoCompact, when false, stops index, resolve and watch from
		// returning the index database's free pages to the file system after
		// a write (see store.Compact). Unset means on.
		//
		// SAFE IN UNTRUSTED CONFIG: it decides only whether a file on the
		// user's disk shrinks, never what is read, run or answered.
		AutoCompact *bool `yaml:"auto_compact"`

		// IncludeDataDumps, when true, indexes the files the walk otherwise
		// leaves out as data (skip reason data_dump): SQL whose head is rows
		// and no schema, and SQL, CSV, TSV, JSON-lines and dump files over
		// the size limit (which are then reported as too large, as before).
		//
		// SAFE IN UNTRUSTED CONFIG: what it admits is still bounded by
		// index.max_file_bytes.
		IncludeDataDumps bool `yaml:"include_data_dumps"`

		// Submodules, when true, walks into git submodule checkouts (a
		// directory whose .git is a file naming a modules/ git dir). They are
		// skipped by default: a submodule is another repository's code. A
		// linked worktree is never walked, whatever this says.
		//
		// SAFE IN UNTRUSTED CONFIG: it widens what the walk reads only to
		// directories already inside the repository root.
		Submodules bool `yaml:"submodules"`

		// Capture lists the optional families of nodes and edges the index
		// keeps: "fields" and "io" (see CaptureGroups). Unset keeps every
		// family; a list keeps only those named, and [] keeps none.
		//
		// SAFE IN UNTRUSTED CONFIG: it can only remove rows from the index,
		// never read, run or answer anything new, and names are checked
		// against a fixed list.
		Capture []string `yaml:"capture"`

		// IncrementalEngine is how an incremental pass replaces a changed file
		// and chooses which other files to resolve again: "v1" (the default)
		// or "v2" (stable symbol ids and bounded selection; see
		// internal/pipeline/engine.go). Off by default for one release.
		//
		// SAFE IN UNTRUSTED CONFIG: both engines must leave the index a full
		// build would leave; v2 only does less work to get there. It decides
		// nothing about what is read, run or answered.
		IncrementalEngine string `yaml:"incremental_engine"`

		// AtomicPassFiles and AtomicPassBudget bound the incremental pass
		// that is published whole, as one write transaction, so a reader
		// never sees it part way (pipeline.AtomicPass): at most this many
		// changed files, whose estimated work fits the budget (a duration
		// such as 2s). Larger passes are applied in slices. 0 files turns it
		// off.
		//
		// SAFE IN UNTRUSTED CONFIG: either way the index ends the same; they
		// decide only whether a pass commits once or in steps, and a pass
		// over twice the budget commits and goes on in steps. Both are
		// capped (MaxAtomicPassFiles, MaxAtomicPassBudget), so a checked-in
		// value cannot hold the write lock and the WAL past those bounds.
		AtomicPassFiles  *int   `yaml:"atomic_pass_files"`
		AtomicPassBudget string `yaml:"atomic_pass_budget"`

		// GoBuildTags and GoGOOS name extra build configurations the Go type
		// check also loads, besides the host's: each listed GOOS (and the
		// tags, if any) is checked as another variant, and a file that only
		// builds there then carries compiler-proved edges too. Files no
		// variant accepts are listed as unchecked in answers.
		//
		// SAFE IN UNTRUSTED CONFIG: they only choose which source files the
		// checker parses (never run), validated as plain identifiers, and the
		// number of variants is capped (MaxGoVariants).
		GoBuildTags []string `yaml:"go_build_tags"`
		GoGOOS      []string `yaml:"go_goos"`
	} `yaml:"index"`

	// Engine switches on behaviour that ships off for one release before it
	// becomes the default.
	//
	// SAFE IN UNTRUSTED CONFIG: each switch only makes answers more
	// conservative (fewer exact claims, fewer test matches, a capped CI
	// level) or narrows which packages the Go type check re-reads. None
	// chooses what runs.
	Engine struct {
		EdgeCorrectness *bool  `yaml:"edge_correctness"`
		GoTypesScope    string `yaml:"gotypes_scope"`
	} `yaml:"engine"`

	Languages []string `yaml:"languages"`

	Capabilities []string `yaml:"capabilities"`

	// Semantic is captured and ignored, with a warning (see applyRepo). It
	// is accepted rather than refused by KnownFields because a repository
	// may reasonably document the setting for its contributors; it still
	// changes nothing.
	Semantic yaml.Node `yaml:"semantic"`

	Context struct {
		MaxFiles      int `yaml:"max_files"`
		MaxSymbols    int `yaml:"max_symbols"`
		MaxLines      int `yaml:"max_lines"`
		MaxGraphDepth int `yaml:"max_graph_depth"`
	} `yaml:"context"`

	MCP struct {
		Profile MCPProfile `yaml:"profile"`
		// StructuredContent sends every answer as structuredContent too and
		// advertises an output schema, on the profiles that send text only
		// (compact and minimal). See Config.MCPStructuredContent.
		StructuredContent bool `yaml:"structured_content"`
	} `yaml:"mcp"`

	// There is deliberately no `security:` block here, and its absence is the
	// stronger version of an option that could only restate default behaviour.
	//
	// A `security.redact_secrets` key would be set to `true` (which would be
	// the default) or to `false` (which would be parsed and then ignored, so that a
	// cloned repository could not switch off redaction of its own secrets).
	// Neither value could reach a decision: redaction is unconditional in
	// pipeline.RegistrySink, which calls security.RedactFile on every file's
	// text before the search row is written. A key whose only permitted value
	// is the behaviour you already get is not a control, it is a claim — and it
	// invited the reading that redaction is optional.
	//
	// Removing it keeps the asymmetry and hardens it. KnownFields(true) now
	// makes `security:` an outright parse error, so a repository cannot express
	// an opinion about redaction at all, and a user who wrote `redact_secrets:
	// false` learns that it was never honoured instead of believing it was.
	// TestRepoCannotDisableRedaction guards exactly that.

	// Architecture holds component definitions and dependency rules.
	//
	// SAFE IN UNTRUSTED CONFIG, and the reasoning matters because everything
	// else in this struct is here on the grounds that it cannot cause
	// execution. Architecture rules are pure declarative data: path globs and
	// lists of component names. They are matched by a hand-written glob
	// matcher, never compiled as a regular expression, so a hostile pattern
	// cannot become a catastrophic backtrack either. Nothing here selects a
	// tool, a path to run, or an argument.
	//
	// And this IS the right place for them. Architecture rules describe the
	// repository they live in and change with it; putting them in user config
	// would mean every contributor maintaining their own copy of a shared
	// constraint, which is how the constraint stops being enforced.
	Architecture arch.Model `yaml:"architecture"`

	// Policy holds the rules `graphlume policy check` and `ci check` enforce.
	//
	// SAFE IN UNTRUSTED CONFIG because it can only ADD checks. Every field is
	// a number, an enum, or a repository-relative path that Validate keeps
	// inside the repository; nothing in it names a command, a URL or a file to
	// write. A hostile policy can make a check fail, which is all a policy is.
	// It lives here, next to architecture:, for the same reason: a constraint
	// that belongs to the repository must travel with it.
	Policy policy.Policy `yaml:"policy"`

	// Workspaces name sparse workspaces of a monorepo, for `--workspace`.
	// SAFE IN UNTRUSTED CONFIG: they can only narrow the index; see
	// WorkspaceDef.
	Workspaces []WorkspaceDef `yaml:"workspaces"`

	// Estate names the estate file (graphlume.system.yml format) the MCP
	// server's estate tool reads, relative to the repository root.
	//
	// UNTRUSTED like the rest of this struct, so it is held to the rule
	// policy.contracts.estate is held to: Validate refuses an absolute path or
	// one that climbs out of the repository, and the server resolves symlinks
	// before reading it and refuses a file that lands outside the root. A
	// trusted source (serve --estate, or estate: in user config) wins over it.
	Estate string `yaml:"estate"`

	// Restrictions may only tighten what the policy, the environment and
	// the user config allow: see restrictions.go. A value that would relax
	// one is reported and ignored.
	Restrictions restrictionsYAML `yaml:"restrictions"`

	// Deps can lower the deps.db size cap, never raise it. SAFE IN
	// UNTRUSTED CONFIG because it only tightens; see applyRepoDeps.
	Deps DepsRepoConfig `yaml:"deps"`
}

// LanguageOverride routes the files a glob matches to one language.
type LanguageOverride struct {
	Pattern  string
	Language string
}

// LanguageOverrides is index.language_overrides: a YAML mapping from glob to
// language that keeps the order it was written in.
//
// Order matters because the last matching entry wins, as in .gitattributes: a
// broad rule is written first and narrowed by the lines after it. A Go map
// would lose that order, and with it the meaning of two overlapping globs, so
// the mapping node is decoded by hand.
type LanguageOverrides []LanguageOverride

// MaxLanguageOverrides bounds the list. Every entry is matched against every
// file in the repository, and this file is untrusted.
const MaxLanguageOverrides = 256

// UnmarshalYAML decodes the mapping in document order.
func (o *LanguageOverrides) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("index.language_overrides: want a mapping from glob to language, such as %q",
			`"*.h": cpp`)
	}
	if n := len(node.Content) / 2; n > MaxLanguageOverrides {
		return fmt.Errorf("index.language_overrides has %d entries, over the %d limit", n, MaxLanguageOverrides)
	}
	out := make(LanguageOverrides, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode || val.Kind != yaml.ScalarNode {
			return fmt.Errorf("index.language_overrides line %d: want %q", key.Line, `"<glob>": <language>`)
		}
		pattern, language := strings.TrimSpace(key.Value), strings.TrimSpace(val.Value)
		if pattern == "" || language == "" {
			return fmt.Errorf("index.language_overrides line %d: the glob and the language must both be set", key.Line)
		}
		out = append(out, LanguageOverride{Pattern: pattern, Language: language})
	}
	*o = out
	return nil
}

// UserConfig is the user-scoped configuration.
//
// The path is OS-dependent and comes from UserConfigPath -- NOT always
// ~/.config. On macOS os.UserConfigDir resolves to ~/Library/Application
// Support, so a file written to ~/.config/graphlume/config.yml there is read by
// nothing. Naming that path unconditionally would cost a
// real debugging session: the indexer tells a user to set
// accuracy.indexers.runner, they set it, and the same message comes back.
//
// TRUSTED. Only the machine's owner can write it, so it alone may authorise
// downloading and executing indexers.
type UserConfig struct {
	AllowEdits bool `yaml:"allow_edits"`

	// Estate is the estate file the MCP server's estate tool reads for every
	// project this user serves: absolute, or relative to this config file.
	// Trusted, so it may name a file anywhere.
	Estate   string `yaml:"estate"`
	Accuracy struct {
		Mode AccuracyMode `yaml:"mode"`
		// Enrichment is where resolve runs the compiler indexers at a
		// terminal: background (the default) or foreground.
		Enrichment EnrichmentMode `yaml:"enrichment"`

		// CalibratedTiers applies the release's calibration table
		// (internal/calibration) to the resolver's edges. USER CONFIG ONLY and
		// off by default for one release: it changes the tier of some edges,
		// and so what callers/impact report at a min_confidence.
		CalibratedTiers bool `yaml:"calibrated_tiers"`
		Indexers        struct {
			Provision ProvisionPolicy `yaml:"provision"`
			Runner    string          `yaml:"runner"` // native | docker
			// Containers names languages indexed in a container whatever
			// Runner says: java, typescript or python. USER CONFIG ONLY, like
			// Runner. `graphlume init` adds java when you accept it.
			Containers []string `yaml:"containers"`
			// RepoBuilds records the repositories whose own build the user
			// agreed to run for a language's indexer (Java: Maven or
			// Gradle), so the question is asked once per repository rather
			// than on every resolve. USER CONFIG ONLY: a repository can
			// never grant itself this.
			RepoBuilds []RepoBuild `yaml:"repo_builds"`
			// CIProved records the repositories and languages whose build the
			// user answered "CI only": never run here, pulled from CI with
			// `graphlume scip pull`. USER CONFIG ONLY, like RepoBuilds.
			CIProved    []RepoBuild `yaml:"ci_proved"`
			Languages   []string    `yaml:"languages"`
			Timeout     string      `yaml:"timeout"`
			MaxParallel int         `yaml:"max_parallel"`
			NodeHeapMB  int         `yaml:"node_heap_mb"`
			// MaxFoldModules caps how many modules of one Maven, Gradle or
			// solution build are folded into its root run (default 200).
			MaxFoldModules int `yaml:"max_fold_modules"`
			// PassEnv names environment variables passed to indexers and
			// language servers beyond the built-in allow-list (see
			// internal/childenv). Credentials (*_TOKEN, *_SECRET*,
			// *_PASSWORD, AWS_*, AZURE_*, GOOGLE_*) and GRAPHLUME_* are
			// stripped whatever it says. USER CONFIG ONLY: a repository
			// must not choose what reaches the programs run over it.
			PassEnv []string `yaml:"pass_env"`
			// ContainerMemory and ContainerCPUs bound every indexer
			// container (docker --memory and --cpus). Empty means 4g and 2.
			ContainerMemory string `yaml:"container_memory"`
			ContainerCPUs   string `yaml:"container_cpus"`
			// JVMCacheMax bounds the JVM home's Maven, Gradle and coursier
			// caches (container_workcopy): `workspace prune` removes the
			// least recently used artifacts until they fit. Empty means 5g.
			JVMCacheMax string `yaml:"jvm_cache_max"`

			// MountLocalArtifacts lets a containerised build read and write the
			// invoking user's local artifact cache (~/.m2).
			//
			// USER CONFIG ONLY, and off by default. The container exists so an
			// untrusted repository's build cannot touch the developer's
			// machine; this hands it one directory of that machine, read-write
			// because Maven writes there. A hostile build could poison a cached
			// artifact that every other project on the host then compiles
			// against, and read any credentials a settings.xml holds.
			//
			// It is offered because for a repository you already build locally
			// the risk is one you have already accepted, and without it a
			// private dependency makes compiler-backed indexing impossible —
			// which is the difference between exact confidence and none.
			MountLocalArtifacts bool `yaml:"mount_local_artifacts"`

			// NPMInstall is how npm-distributed indexers are installed:
			// native (default), npm or npm-ci. USER CONFIG ONLY.
			NPMInstall string `yaml:"npm_install"`
			// ManagedNode lets GraphLume download a pinned, SHA-256-checked
			// Node for the indexers when none is usable. USER CONFIG ONLY.
			ManagedNode bool `yaml:"managed_node"`
			// ContainerWorkcopy runs a containerised build on a disposable
			// copy of the repository instead of the checkout. USER CONFIG ONLY.
			ContainerWorkcopy bool `yaml:"container_workcopy"`
			// JavaOffline runs the containerised Java build with no network,
			// from a cache a previous online run warmed. USER CONFIG ONLY.
			JavaOffline bool `yaml:"java_offline"`
			// JavaNetwork gives the containerised Java build a network, so
			// Maven or Gradle can download dependencies. Off by default: the
			// container runs with --network=none. USER CONFIG ONLY.
			JavaNetwork bool `yaml:"java_network"`
			// VueMirrors is where .vue mirrors are written: beside or shadow.
			VueMirrors string `yaml:"vue_mirrors"`
			// StreamingProof applies each project's compiler proof as soon as
			// that project is imported, instead of after the last one.
			StreamingProof bool `yaml:"streaming_proof"`

			// Declined lists the setup offers this user answered no to in
			// `graphlume init`, so they are not asked again. It is written by
			// RememberDeclined and cleared by ForgetDeclined (`graphlume
			// indexers install --ask-again`). USER config only, like everything
			// that decides what is installed.
			Declined []string `yaml:"declined"`
		} `yaml:"indexers"`
	} `yaml:"accuracy"`

	// PromptGrounding configures opt-in automatic prompt grounding.
	PromptGrounding PromptGroundingUserConfig `yaml:"prompt_grounding,omitempty"`

	// Semantic is the consent to download and use the semantic search
	// model. USER CONFIG ONLY; see SemanticConsent.
	Semantic SemanticConsent `yaml:"semantic,omitempty"`

	// Serve configures `graphlume serve`.
	Serve ServeUserConfig `yaml:"serve,omitempty"`

	// Sync is the sync: block for `serve --all --sync`; see SyncUserConfig.
	Sync SyncUserConfig `yaml:"sync,omitempty"`

	// Pull configures `index pull` and `scip pull`.
	Pull PullUserConfig `yaml:"pull,omitempty"`

	// Audit bounds the audit log that --audit-log writes.
	Audit AuditUserConfig `yaml:"audit,omitempty"`

	// UI configures the portal hub (`graphlume ui`).
	UI UIUserConfig `yaml:"ui,omitempty"`

	// Restrictions tighten what the OS policy and the environment allow on
	// this machine; they cannot relax either. See restrictions.go.
	Restrictions restrictionsYAML `yaml:"restrictions,omitempty"`

	// Workspaces name sparse workspaces, for `--workspace`. One with a repo
	// applies to that repository only. They win over a repository's
	// definition of the same name.
	Workspaces []UserWorkspaceDef `yaml:"workspaces,omitempty"`

	// Deps sizes the dependency signature index, .graphlume/deps.db.
	Deps DepsUserConfig `yaml:"deps,omitempty"`

	// Storage is the storage: block. USER CONFIG ONLY; see StorageUserConfig.
	Storage StorageUserConfig `yaml:"storage,omitempty"`

	// Freshness opts in to the process-model changes; see FreshnessUserConfig.
	Freshness FreshnessUserConfig `yaml:"freshness,omitempty"`

	// Watch is the watch: block. USER CONFIG ONLY; see WatchUserConfig.
	Watch WatchUserConfig `yaml:"watch,omitempty"`

	// The keys below are the ones .graphlume.yml may also set. Here they
	// are the user's own choice, and the repository layer cannot override
	// or raise them: see clampRepoLayer.
	Context      UserContextConfig `yaml:"context,omitempty"`
	MCP          UserMCPConfig     `yaml:"mcp,omitempty"`
	Capabilities []string          `yaml:"capabilities,omitempty"`
	Engine       struct {
		GoTypesScope string `yaml:"gotypes_scope,omitempty"`
	} `yaml:"engine,omitempty"`
	Index struct {
		IncrementalEngine string `yaml:"incremental_engine,omitempty"`
		// Location is index.location: "" or "checkout" keeps the index in
		// the checkout; "user" keeps it under ~/.graphlume/stores for a
		// checkout shared between users (read-only, or owned by another
		// uid). USER CONFIG ONLY: a repository cannot redirect where the
		// index is written.
		Location string `yaml:"location,omitempty"`
	} `yaml:"index,omitempty"`
}

// UserContextConfig is the user's context: block: the budgets a task
// context may spend. A repository can lower each one, never raise it.
type UserContextConfig struct {
	MaxFiles      int `yaml:"max_files,omitempty"`
	MaxSymbols    int `yaml:"max_symbols,omitempty"`
	MaxLines      int `yaml:"max_lines,omitempty"`
	MaxGraphDepth int `yaml:"max_graph_depth,omitempty"`
}

// UserMCPConfig is the user's mcp: block.
type UserMCPConfig struct {
	Profile MCPProfile `yaml:"profile,omitempty"`
	// StructuredContent is mcp.structured_content; see
	// Config.MCPStructuredContent.
	StructuredContent bool `yaml:"structured_content,omitempty"`
}

// AuditUserConfig is the user-scoped audit: block.
//
// USER CONFIG ONLY. The log is the record of what an agent read from a
// repository, so the repository has no say in how much of it is kept:
// .graphlume.yml has no such key, and KnownFields refuses one.
type AuditUserConfig struct {
	// MaxMB rotates the log before a line that would take it past this many
	// MiB. Unset means DefaultAuditMaxMB.
	MaxMB int `yaml:"max_mb,omitempty"`
	// MaxBackups is how many rotated files are kept, the oldest removed
	// first. Unset or 0 keeps them all.
	MaxBackups int `yaml:"max_backups,omitempty"`
	// RetentionDays removes rotated files rotated longer ago than this.
	// Unset or 0 keeps them however old.
	RetentionDays int `yaml:"retention_days,omitempty"`
	// Compliance turns on the regulated mode: retention_days below 365 is
	// refused, and a server answers 503 while the log cannot be written.
	Compliance bool `yaml:"compliance,omitempty"`
	// Syslog, "udp://host:514", "tcp://host:6514" or "unix:///dev/log",
	// also sends every audit line there as an RFC 5424 message.
	Syslog string `yaml:"syslog,omitempty"`
	// OTLPEndpoint, an OTLP/HTTP collector such as http://host:4318, also
	// receives every audit line as a log record.
	OTLPEndpoint string `yaml:"otlp_endpoint,omitempty"`
	// ExportFile also appends every audit line to this JSON-lines file, each
	// line carrying "schema": "graphlume.audit/v1", for a log shipper to
	// collect. A relative path is the project's. GRAPHLUME_AUDIT_EXPORT_FILE
	// wins over it.
	ExportFile string `yaml:"export_file,omitempty"`
}

// MinComplianceRetentionDays is the shortest audit.retention_days that
// audit.compliance accepts.
const MinComplianceRetentionDays = 365

// DefaultAuditMaxMB is the audit log's rotation size when the user sets none.
// Rotation alone removes nothing: max_backups and retention_days are off
// until the user sets them.
const DefaultAuditMaxMB = 100

// Bounds of the audit: block. A value outside them is a typo, refused when the
// file is read rather than turned into a log that rotates every line or keeps
// files for millennia.
const (
	MaxAuditMaxMB         = 10240
	MaxAuditMaxBackups    = 10000
	MaxAuditRetentionDays = 36500
)

// UIUserConfig is the user-scoped ui: block.
//
// USER CONFIG ONLY: how long a hub on this machine lives is the operator's
// choice, not a repository's.
type UIUserConfig struct {
	// IdleExit is how long the hub serves with no request before it exits, as a
	// Go duration such as "8h". Unset means DefaultUIIdleExit; "0" keeps the
	// hub running until it is stopped.
	IdleExit string `yaml:"idle_exit,omitempty"`
}

// DefaultUIIdleExit is the hub's idle lifetime when the user sets none.
const DefaultUIIdleExit = 8 * time.Hour

// ServeUserConfig is the user-scoped serve: block.
//
// USER CONFIG ONLY. How a server on this machine talks to its clients is the
// operator's choice, not a cloned repository's, so .graphlume.yml has no such
// key.
type ServeUserConfig struct {
	// Stateless makes `serve --http` answer without sessions, which is what
	// MCP 2026-07-28 clients negotiate. The --stateless flag, when given,
	// wins over it. It has no effect on stdio.
	Stateless bool `yaml:"stateless,omitempty"`
	// AllowAnyRoot lets the `root` argument of a one-project `serve` name
	// any registered repository, not only the server's own project (its
	// worktrees and the checkouts inside it). The --allow-any-root flag
	// sets it too.
	AllowAnyRoot bool `yaml:"allow_any_root,omitempty"`
}

// SyncUserConfig is the sync: block of user config. USER CONFIG ONLY: it
// paces a server of many repositories on this machine.
type SyncUserConfig struct {
	// Interval is how often `serve --all --sync` fetches every repository
	// and updates its index, as a Go duration such as "5m". Unset means
	// DefaultSyncInterval; "0" syncs only on a push webhook.
	Interval string `yaml:"interval,omitempty"`
}

// DefaultSyncInterval is sync.interval when the user sets none.
const DefaultSyncInterval = 5 * time.Minute

// MinSyncInterval is the shortest sync.interval accepted: a shorter one
// would have the server fetching more than it answers.
const MinSyncInterval = 10 * time.Second

// PullUserConfig is the user-scoped pull: block.
//
// USER CONFIG ONLY. Which CI workflow is trusted to have built a pulled index
// is the operator's decision; a cloned repository naming its own would be
// vouching for itself, so .graphlume.yml has no such key.
type PullUserConfig struct {
	// Workflow pins the workflow file a pulled artifact's run must come
	// from, such as ".github/workflows/graphlume.yml". Empty accepts any
	// workflow on the default branch and reports which one ran.
	Workflow string `yaml:"workflow,omitempty"`
}

// PromptGroundingMode selects when automatic prompt grounding applies.
type PromptGroundingMode string

const (
	PromptModeOff    PromptGroundingMode = "off"
	PromptModeAuto   PromptGroundingMode = "auto"
	PromptModeAlways PromptGroundingMode = "always"
)

func (m PromptGroundingMode) Valid() bool {
	switch m {
	case PromptModeOff, PromptModeAuto, PromptModeAlways:
		return true
	}
	return false
}

// PromptGroundingUserConfig is the user-scoped prompt grounding block.
type PromptGroundingUserConfig struct {
	Enabled     *bool               `yaml:"enabled,omitempty"`
	Mode        PromptGroundingMode `yaml:"mode,omitempty"`
	MaxTokens   int                 `yaml:"max_tokens,omitempty"`
	TimeoutMS   int                 `yaml:"timeout_ms,omitempty"`
	IncludeDiff *bool               `yaml:"include_diff,omitempty"`
}

// PromptGroundingConfig is the resolved prompt grounding configuration.
type PromptGroundingConfig struct {
	// Enabled is the default, then the user config, then the environment.
	// It is off unless someone turned it on.
	Enabled     bool
	Mode        PromptGroundingMode
	MaxTokens   int
	TimeoutMS   int
	IncludeDiff bool
	// EnvOverride is GRAPHLUME_PROMPT_GROUNDING when it is set, nil when it
	// is not. It outranks every other source, a command-line flag included:
	// precedence is environment, then flag, then user config, then default.
	EnvOverride *bool
	// EnvError is why GRAPHLUME_PROMPT_GROUNDING could not be read, "" when
	// it could. Load does not fail on it: only grounding refuses, so a typo
	// in this opt-in switch cannot stop status, index or serve.
	EnvError string
}

// The bounds of prompt_grounding.timeout_ms and `prompt --timeout-ms`.
// Below 50 ms no lookup finishes; above 5 s a prompt hook stalls the person
// typing.
const (
	MinPromptTimeoutMS = 50
	MaxPromptTimeoutMS = 5000
)

// PromptGroundingEnv is the environment variable that turns prompt grounding
// on or off for one shell or one hook, whatever the flags and config say.
const PromptGroundingEnv = "GRAPHLUME_PROMPT_GROUNDING"

// promptGroundingFromEnv reads PromptGroundingEnv: nil when unset or empty,
// an error when it is set to something that is not a yes or a no, because a
// switch silently ignored is worse than one refused.
func promptGroundingFromEnv() (*bool, error) {
	env := strings.TrimSpace(os.Getenv(PromptGroundingEnv))
	if env == "" {
		return nil, nil
	}
	var on bool
	switch strings.ToLower(env) {
	case "0", "false", "off", "no":
		on = false
	case "1", "true", "on", "yes":
		on = true
	default:
		return nil, fmt.Errorf("%s=%q: want 1, 0, true, false, on, off, yes or no", PromptGroundingEnv, env)
	}
	return &on, nil
}

// applyPromptGroundingEnv makes the environment win over the user config.
// Turning grounding on from the environment when the mode is off moves the
// mode to auto, so "on" means on.
func applyPromptGroundingEnv(pg *PromptGroundingConfig, on *bool) {
	pg.EnvOverride = on
	if on == nil {
		return
	}
	pg.Enabled = *on
	if *on && pg.Mode == PromptModeOff {
		pg.Mode = PromptModeAuto
	}
	if !*on {
		pg.Mode = PromptModeOff
	}
}

// GroundingSource names what decided whether prompt grounding runs.
type GroundingSource string

const (
	GroundingFromEnv    GroundingSource = "environment"
	GroundingFromFlag   GroundingSource = "flag"
	GroundingFromConfig GroundingSource = "config"
)

// Resolve decides whether grounding runs for one command, given its --ground
// and --no-ground flags: the environment first, then a flag, then the user
// config, then the default (off). It also says which source decided.
func (pg PromptGroundingConfig) Resolve(flagOn, flagOff bool) (bool, GroundingSource) {
	switch {
	case pg.EnvOverride != nil:
		return *pg.EnvOverride, GroundingFromEnv
	case flagOn:
		return true, GroundingFromFlag
	case flagOff:
		return false, GroundingFromFlag
	default:
		return pg.Enabled, GroundingFromConfig
	}
}

// Config is the resolved configuration the rest of the system consumes.
type Config struct {
	ProjectName  string
	Include      []string
	Exclude      []string
	Languages    []string
	Capabilities []string

	// LanguageOverrides is index.language_overrides, in file order. Language
	// names are checked where the grammars are known: fs.NewWalker refuses a
	// name no grammar exists for.
	LanguageOverrides []LanguageOverride

	// MaxFileBytes is the size limit for indexing: index.max_file_bytes, or
	// DefaultMaxFileBytes.
	MaxFileBytes int64

	// IncludeDataDumps is index.include_data_dumps: index data dumps instead
	// of skipping them as data_dump. Default false.
	IncludeDataDumps bool

	// Submodules is index.submodules: walk into submodule checkouts instead
	// of skipping them. Default false.
	Submodules bool

	// Capture is index.capture. nil means every family is kept; a non-nil
	// list keeps only the families it names. Use CaptureEnabled.
	Capture []string

	// AutoCompact is index.auto_compact: whether writes to the index return
	// its free pages to the file system. Defaults to true.
	AutoCompact bool

	// IncrementalEngine is index.incremental_engine: "v1" or "v2".
	IncrementalEngine string

	// AtomicPassFiles is index.atomic_pass_files (default
	// DefaultAtomicPassFiles); AtomicPassBudget is index.atomic_pass_budget,
	// read with AtomicPassBudgetDuration.
	AtomicPassFiles int
	// GoBuildTags is index.go_build_tags and GoGOOS is index.go_goos: the
	// extra build configurations the Go type check loads.
	GoBuildTags      []string
	GoGOOS           []string
	AtomicPassBudget string

	MaxFiles      int
	MaxSymbols    int
	MaxLines      int
	MaxGraphDepth int

	MCPProfile MCPProfile
	// MCPStructuredContent is mcp.structured_content. The compact and minimal
	// profiles answer in text only: no structuredContent in a result and no
	// outputSchema in tools/list, because the structured copy repeats the text
	// and more than doubled every answer on the wire. Set, every profile
	// sends both, as standard and full always do. Either config may set it.
	MCPStructuredContent bool

	// There is no RedactSecrets field. Redaction is not configurable: see the
	// note in RepoConfig, and pipeline.RegistrySink for where it happens.

	// Architecture is the declared component model and its dependency rules.
	// Empty when the repository declares none, which is the normal case:
	// architecture governance is opt-in.
	Architecture arch.Model

	// Policy is the policy: block. Empty when the repository declares none,
	// which means `policy check` has nothing to evaluate and says so.
	Policy policy.Policy

	// Execution-domain settings. These come from user config only; see the
	// package comment.
	Accuracy        AccuracyMode
	ProvisionPolicy ProvisionPolicy
	IndexerRunner   string
	// IndexerContainers is accuracy.indexers.containers: languages indexed
	// in a container whatever IndexerRunner says.
	IndexerContainers []string
	// IndexerRepoBuilds is accuracy.indexers.repo_builds.
	IndexerRepoBuilds []RepoBuild
	// IndexerCIProved is accuracy.indexers.ci_proved.
	IndexerCIProved []RepoBuild
	// Enrichment is accuracy.enrichment.
	Enrichment EnrichmentMode

	// CalibratedTiers is accuracy.calibrated_tiers. User config only.
	CalibratedTiers bool

	// IndexerMountLocalArtifacts mirrors
	// UserConfig.Accuracy.Indexers.MountLocalArtifacts. Only user config can
	// set it — a repository must never be able to ask for its own build to be
	// given the host's artifact cache.
	IndexerMountLocalArtifacts bool
	IndexerLanguages           []string
	IndexerTimeout             time.Duration
	IndexerMaxParallel         int
	IndexerNodeHeapMB          int
	// IndexerMaxFoldModules is accuracy.indexers.max_fold_modules (0 = 200).
	IndexerMaxFoldModules int
	// IndexerPassEnv is accuracy.indexers.pass_env. User config only.
	IndexerPassEnv []string
	// IndexerContainerMemory and IndexerContainerCPUs are
	// accuracy.indexers.container_memory and container_cpus. User config only.
	IndexerContainerMemory string
	IndexerContainerCPUs   string
	// IndexerJVMCacheMax is accuracy.indexers.jvm_cache_max. User config only.
	IndexerJVMCacheMax string

	// W6 keys; see UserConfig.Accuracy.Indexers. User config only.
	IndexerNPMInstall        string
	IndexerManagedNode       bool
	IndexerContainerWorkcopy bool
	IndexerJavaOffline       bool
	IndexerJavaNetwork       bool
	IndexerVueMirrors        string
	IndexerStreamingProof    bool

	// IndexerDeclined is accuracy.indexers.declined: the setup offers the
	// user said no to. User config only.
	IndexerDeclined   []string
	RepoRoot          string
	RepoConfigFile    string
	UserConfigPresent bool
	AllowEdits        bool
	// ReadOnly is serve --read-only: the server drops its write actions.
	ReadOnly bool

	// Estate is the estate file from user config, absolute. Trusted.
	Estate string

	// ServeStateless is serve.stateless from user config: `serve --http`
	// without sessions unless --stateless says otherwise. User config only.
	ServeStateless bool

	// ServeAllowAnyRoot is serve.allow_any_root from user config: a
	// one-project `serve` answers `root` for any registered repository.
	// User config only, so a cloned repository cannot widen what a server
	// started in it reaches.
	ServeAllowAnyRoot bool

	// PullWorkflow is pull.workflow from user config. User config only.
	PullWorkflow string

	// UIIdleExit is ui.idle_exit from user config, as written. Read it
	// through UIIdleExitDuration. User config only.
	UIIdleExit string
	// SyncInterval is sync.interval from user config, as written. Read it
	// through SyncIntervalDuration. User config only.
	SyncInterval string

	// AuditMaxMB, AuditMaxBackups and AuditRetentionDays are the audit:
	// block of user config. User config only.
	AuditMaxMB         int
	AuditMaxBackups    int
	AuditRetentionDays int
	// AuditCompliance, AuditSyslog, AuditOTLPEndpoint and AuditExportFile
	// are the rest of the audit: block; see AuditUserConfig.
	AuditCompliance   bool
	AuditSyslog       string
	AuditOTLPEndpoint string
	AuditExportFile   string

	// Freshness is the user's freshness: block, as written.
	Freshness FreshnessUserConfig
	// Watch is the user's watch: block, as written.
	Watch WatchUserConfig
	// RepoEstate is estate: from .graphlume.yml, relative to RepoRoot and
	// lexically inside it. Untrusted: resolve it with symlinks before use.
	RepoEstate string

	// PromptGrounding controls opt-in automatic prompt grounding.
	PromptGrounding PromptGroundingConfig

	// Semantic is the user config's semantic: block. Nothing in the
	// repository config can change it.
	Semantic SemanticConsent

	// Restrictions are the tighten-only limits merged from the OS policy,
	// the environment, the user config and the repository config, and
	// RejectedOverrides the values a weaker layer set that would have
	// relaxed them. OSPolicy is the policy file as it was read. See
	// restrictions.go.
	Restrictions      security.Restrictions
	RejectedOverrides []security.Override
	OSPolicy          security.PolicyFile

	// Workspaces are the sparse workspaces `--workspace` can name: the user
	// config's for this repository, then .graphlume.yml's whose names the
	// user did not take. Each can only narrow the index.
	Workspaces []WorkspaceDef

	// DepsMaxMB is deps.max_mb: the deps.db cap in MiB. The user config
	// sets it; .graphlume.yml can only lower it.
	DepsMaxMB int

	// Storage is the user config's storage: block. Nothing in the
	// repository config can change it.
	Storage StorageUserConfig

	// IndexLocation is the user config's index.location ("", "checkout" or
	// "user"). Nothing in the repository config can set it.
	IndexLocation string

	// Warnings are settings that were read and deliberately ignored, one
	// line each, for the CLI to print. Never an error: ignoring them is the
	// safe behaviour.
	Warnings []string

	// EdgeCorrectness is engine.edge_correctness; see internal/engine.
	EdgeCorrectness bool
	// GoTypesScope is engine.gotypes_scope: GoTypesScopeFull or
	// GoTypesScopeAffected.
	GoTypesScope string

	// userSet records which of the keys .graphlume.yml can also set were
	// set by the user config, so clampRepoLayer can let the user's choice
	// win over the repository's.
	userSet userSetKeys
}

// userSetKeys names the shared keys the user config set.
type userSetKeys struct {
	MaxFiles, MaxSymbols, MaxLines, MaxGraphDepth          bool
	Profile, Capabilities, GoTypesScope, IncrementalEngine bool
}

// DefaultMaxFileBytes is the size limit when a repository sets none: 2 MiB.
//
// It was effectively 256 KiB (the parser refused anything larger while
// discovery admitted 2 MiB), which dropped hand-written files at the centre of
// real programs: seven of redis's core sources are between 256 KiB and 700 KiB.
// The measurements behind the new figure are beside
// parse.DefaultMaxSourceBytes.
const DefaultMaxFileBytes int64 = 2 << 20

// GoTypesScopeFull and GoTypesScopeAffected are the values of
// engine.gotypes_scope. Full re-checks every Go package after a Go edit;
// affected re-checks the dirty packages, their reverse importers and the
// packages a changed method name could make implement an interface
// (pipeline.GoTypesScope), and ends in the edges a full check holds
// (pipeline.TestAffectedScopeEqualsFull). Full stays the default until that
// equality is shown on real repositories as well as the fixtures.
const (
	GoTypesScopeFull     = "full"
	GoTypesScopeAffected = "affected"
)

// MinMaxFileBytes and HardMaxFileBytes bound index.max_file_bytes.
//
// The floor exists so a typo (a limit of 10, meaning megabytes) is an error and
// not an index of nothing. The ceiling is the security control: .graphlume.yml
// arrives with the repository, and a file at 8 MiB costs on the order of a
// gigabyte to parse. To index something larger, split it or exclude it.
const (
	MinMaxFileBytes  int64 = 1 << 10
	HardMaxFileBytes int64 = 8 << 20
)

// OversizedScanMaxBytes is the largest text file over index.max_file_bytes
// that is still read, for full-text search and a line-level definition scan
// (see parse.ScanDefinitions). It is not parsed, so it costs memory in
// proportion to its size and not to a syntax tree; the bound is fixed and
// not configurable, so a cloned repository cannot choose it. A file over it
// is recorded as too large, as before.
const OversizedScanMaxBytes int64 = 16 << 20

// DefaultBuildOutputExcludes returns the default any-depth build-output
// exclude globs. Callers apply them only to directories that hold no tracked
// source files (unless .gitignore lists them).
//
// bin/ is not one of them: Perl, OCaml (dune), shell and Node projects keep
// the programs they ship there as source, and a repository that is not under
// git has no tracked files to keep them by. The compiled files a .NET or
// Java bin/ holds are binary and skipped as such.
func DefaultBuildOutputExcludes() []string {
	return []string{
		"**/target/**", "**/build/**", "**/dist/**", "**/obj/**", "**/out/**",
	}
}

// DefaultDependencyExcludes returns the any-depth globs for directories that
// are never a repository's own source: installed dependencies, virtual
// environments, bytecode caches and IDE build products. Unlike the
// build-output names (a build/ or out/ directory is often source), these
// apply whether or not git tracks files in them, so committing a
// node_modules tree does not make GraphLume index it, as the guide promises.
func DefaultDependencyExcludes() []string {
	return []string{
		"**/node_modules/**", "**/venv/**", "**/.venv/**",
		"**/__pycache__/**", "**/Pods/**", "**/DerivedData/**",
	}
}

// DefaultAtomicPassFiles and DefaultAtomicPassBudget are the limits of an
// incremental pass published whole (index.atomic_pass_files,
// index.atomic_pass_budget).
const (
	DefaultAtomicPassFiles  = 200
	DefaultAtomicPassBudget = 2 * time.Second
)

// MaxAtomicPassFiles and MaxAtomicPassBudget cap index.atomic_pass_files and
// index.atomic_pass_budget: a larger value is read as the cap. They bound how
// long one pass holds the write lock, which writers in other processes wait
// on, and keeps the WAL from being reset.
const (
	MaxAtomicPassFiles  = 1000
	MaxAtomicPassBudget = 10 * time.Second
)

// AtomicPassBudgetDuration is index.atomic_pass_budget: DefaultAtomicPassBudget
// when unset, or when Validate would refuse the value, and at most
// MaxAtomicPassBudget.
func (c Config) AtomicPassBudgetDuration() time.Duration {
	if c.AtomicPassBudget == "" {
		return DefaultAtomicPassBudget
	}
	d, err := time.ParseDuration(c.AtomicPassBudget)
	if err != nil || d <= 0 {
		return DefaultAtomicPassBudget
	}
	return min(d, MaxAtomicPassBudget)
}

// SyncIntervalDuration is how often serve --all --sync syncs each
// repository: DefaultSyncInterval when unset, 0 meaning only on a push. A
// value Validate would refuse also yields the default.
func (c Config) SyncIntervalDuration() time.Duration {
	if c.SyncInterval == "" {
		return DefaultSyncInterval
	}
	d, err := time.ParseDuration(c.SyncInterval)
	if err != nil || d < 0 || (d > 0 && d < MinSyncInterval) {
		return DefaultSyncInterval
	}
	return d
}

// UIIdleExitDuration is how long the hub may serve with no request before it
// exits: DefaultUIIdleExit when unset, 0 meaning never. A value Validate would
// refuse also yields the default.
func (c Config) UIIdleExitDuration() time.Duration {
	if c.UIIdleExit == "" {
		return DefaultUIIdleExit
	}
	d, err := time.ParseDuration(c.UIIdleExit)
	if err != nil || d < 0 {
		return DefaultUIIdleExit
	}
	return d
}

// Defaults returns a Config with safe defaults applied.
//
// The defaults are deliberately conservative: heuristics rather than executing
// builds, prompting rather than downloading, minimal tool surface.
func Defaults() Config {
	exclude := []string{".git/**", "vendor/**"}
	exclude = append(exclude, DefaultDependencyExcludes()...)
	exclude = append(exclude, DefaultBuildOutputExcludes()...)
	exclude = append(exclude, "coverage/**", ".graphlume/**", "**/*.min.js", "**/*.lock", "**/testdata/**")
	// Lockfiles, minified stylesheets, source maps and bundles are generated.
	exclude = append(exclude, "**/package-lock.json", "**/pnpm-lock.yaml", "**/yarn.lock",
		"**/*.min.css", "**/*.map", "**/*.bundle.js")
	return Config{
		Include:            []string{"**"},
		Exclude:            exclude,
		Capabilities:       []string{"code"},
		MaxFileBytes:       DefaultMaxFileBytes,
		AutoCompact:        true,
		IncrementalEngine:  "v1",
		AtomicPassFiles:    DefaultAtomicPassFiles,
		MaxFiles:           20,
		MaxSymbols:         100,
		MaxLines:           5000,
		MaxGraphDepth:      3,
		MCPProfile:         DefaultProfile,
		Accuracy:           AccuracyAuto,
		ProvisionPolicy:    ProvisionPrompt,
		IndexerRunner:      "native",
		IndexerNPMInstall:  NPMInstallNative,
		IndexerVueMirrors:  VueMirrorsBeside,
		IndexerTimeout:     10 * time.Minute,
		IndexerMaxParallel: defaultIndexerParallel(),
		// Every indexer container is bounded (indexer.DefaultContainerMemory
		// and DefaultContainerCPUs hold the same values).
		IndexerContainerMemory: "4g",
		IndexerContainerCPUs:   "2",
		IndexerJVMCacheMax:     "5g",
		// Prompt grounding is opt-in: off until the user config, a flag or
		// the environment turns it on.
		PromptGrounding: PromptGroundingConfig{
			Enabled:     false,
			Mode:        PromptModeAuto,
			MaxTokens:   1200,
			TimeoutMS:   200,
			IncludeDiff: true,
		},
		// Semantic search is off until the user consents to its model.
		Semantic:     SemanticConsent{MaxSymbols: DefaultSemanticMaxSymbols},
		AuditMaxMB:   DefaultAuditMaxMB,
		DepsMaxMB:    DefaultDepsMaxMB,
		GoTypesScope: GoTypesScopeFull,
	}
}

func defaultIndexerParallel() int {
	n := runtime.NumCPU()
	if n <= 1 {
		return 1
	}
	p := n / 2
	if p < 2 {
		p = 2
	}
	if p > 4 {
		p = 4
	}
	return p
}

// RepoConfigName is the per-repository config filename.
const RepoConfigName = ".graphlume.yml"

// Load resolves configuration for repoRoot under the machine's OS policy
// file (security.PolicyPath).
func Load(repoRoot string) (Config, error) {
	return LoadWith(repoRoot, LoadOptions{OSPolicy: security.LoadPolicyFile(security.PolicyPath())})
}

// LoadWith resolves configuration for repoRoot.
//
// Settings: defaults, then user config (trusted), then the environment
// (GRAPHLUME_PROMPT_GROUNDING), then repo config (untrusted, and structurally
// unable to set execution settings).
//
// Restrictions, separately: opts.OSPolicy, then the environment, then the
// user config, then the repo config, each only tightening (restrictions.go).
func LoadWith(repoRoot string, opts LoadOptions) (Config, error) {
	cfg := Defaults()
	cfg.RepoRoot = repoRoot
	var userLayer, repoLayer security.Layer
	var userWS []WorkspaceDef

	userPath, err := UserConfigPath()
	if err == nil {
		uc, found, err := loadUserConfig(userPath)
		if err != nil {
			return cfg, fmt.Errorf("user config %s: %w", userPath, err)
		}
		if found {
			if err := uc.Restrictions.Validate(); err != nil {
				return cfg, fmt.Errorf("user config %s: restrictions: %w", userPath, err)
			}
			userLayer = uc.Restrictions.Layer
			userLayer.Name = "user config " + userPath
			cfg.UserConfigPresent = true
			applyUser(&cfg, uc)
			userWS = userWorkspaces(uc.Workspaces, userPath, repoRoot)
			if err := validateWorkspaces(userWS); err != nil {
				return cfg, fmt.Errorf("user config %s: %w", userPath, err)
			}
			if e := strings.TrimSpace(uc.Estate); e != "" {
				if !filepath.IsAbs(e) {
					e = filepath.Join(filepath.Dir(userPath), e)
				}
				cfg.Estate = filepath.Clean(e)
			}
		}
	}

	// The environment is read whether or not a user config file exists: a
	// person with no config at all must still be able to switch grounding
	// on or off for a shell or a hook.
	if envGround, err := promptGroundingFromEnv(); err != nil {
		cfg.PromptGrounding.EnvError = err.Error()
	} else {
		applyPromptGroundingEnv(&cfg.PromptGrounding, envGround)
	}

	repoConfigFile := filepath.Join(repoRoot, RepoConfigName)

	rc, found, err := loadRepoConfig(repoConfigFile)
	if err != nil {
		return cfg, fmt.Errorf("repo config: %w", err)
	}
	if found {
		if err := rc.Restrictions.Validate(); err != nil {
			return cfg, fmt.Errorf("repo config: %s: restrictions: %w", RepoConfigName, err)
		}
		repoLayer = rc.Restrictions.Layer
		repoLayer.Name = "repo config " + repoConfigFile
		cfg.RepoConfigFile = repoConfigFile
		userCfg := cfg
		applyRepo(&cfg, rc)
		cfg.Warnings = append(cfg.Warnings, clampRepoLayer(&userCfg, &cfg)...)
		if err := validateWorkspaces(rc.Workspaces); err != nil {
			return cfg, fmt.Errorf("repo config: %w", err)
		}
	}
	applyRestrictions(&cfg, opts.OSPolicy, userLayer, repoLayer)
	cfg.Workspaces = mergeWorkspaces(userWS, rc.Workspaces)

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// UserConfigPath returns the trusted config location for this OS.
func UserConfigPath() (string, error) {
	if v := os.Getenv("GRAPHLUME_CONFIG_HOME"); v != "" {
		return filepath.Join(v, "config.yml"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		if runtime.GOOS == "windows" {
			return "", errors.New("cannot determine user config directory")
		}
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", herr
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "graphlume", "config.yml"), nil
}

func loadUserConfig(path string) (UserConfig, bool, error) {
	var uc UserConfig
	b, err := os.ReadFile(path) //nolint:gosec // path is UserConfigPath(), derived from the OS config dir, never from user input
	if err != nil {
		if os.IsNotExist(err) {
			return uc, false, nil
		}
		return uc, false, err
	}
	if err := yaml.Unmarshal(b, &uc); err != nil {
		return uc, false, fmt.Errorf("parse: %w", friendlyYAMLError(err, b))
	}
	return uc, true, nil
}

// maxRepoConfigBytes bounds .graphlume.yml.
//
// This file arrives WITH the repository and is therefore untrusted, and it is
// read by every single subcommand — so an unbounded one is a denial of service
// against the whole tool, not against one command. Measured before this cap: a
// 17 MB .graphlume.yml drove `graphlume status` to 495 MB of resident memory,
// roughly 29x amplification, on a command that only prints counts.
//
// 1 MiB matches the ceilings already used for .gitignore and for configuration
// files elsewhere in the analysis layer. A hand-written project config is
// measured in kilobytes; one that is not is generated or hostile.
const maxRepoConfigBytes = 1 << 20

// ReadRepoConfig reads a project config file under the size cap. It returns
// (nil, false, nil) when the file does not exist, and an error for anything
// that is not a regular file or is over the limit; callers that parse or
// rewrite .graphlume.yml use it so no path reads the file unbounded.
func ReadRepoConfig(path string) ([]byte, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	// The size check alone is not a bound: a committed link to /dev/zero or
	// a pipe reports size 0 and never ends when read. So the file must be a
	// regular one, checked before the open (which a pipe with no writer would
	// not return from), and the read itself stops one byte past the limit in
	// case the file grows between the check and the read.
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a regular file", RepoConfigName)
	}
	tooLarge := func(size int64) error {
		return fmt.Errorf("%s is %d bytes, over the %d limit; "+
			"a project config this large is generated or hostile, and parsing it would "+
			"cost far more memory than the file",
			RepoConfigName, size, maxRepoConfigBytes)
	}
	if info.Size() > maxRepoConfigBytes {
		return nil, false, tooLarge(info.Size())
	}
	f, err := os.Open(path) //nolint:gosec // path is repoRoot + a fixed filename; repoRoot is validated by the CLI
	if err != nil {
		return nil, false, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRepoConfigBytes+1))
	_ = f.Close()
	if err != nil {
		return nil, false, err
	}
	if len(b) > maxRepoConfigBytes {
		return nil, false, tooLarge(int64(len(b)))
	}
	return b, true, nil
}

func loadRepoConfig(path string) (RepoConfig, bool, error) {
	var rc RepoConfig
	b, ok, err := ReadRepoConfig(path)
	if err != nil || !ok {
		return rc, false, err
	}
	// KnownFields makes an unrecognised key an error rather than a silent
	// no-op. If a repo tries to set an execution field, the user finds out.
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&rc); err != nil {
		// An empty or comment-only file has no YAML document, which the
		// decoder reports as EOF. That is a config that sets nothing, i.e.
		// the defaults, not a parse failure.
		if errors.Is(err, io.EOF) {
			return RepoConfig{}, true, nil
		}
		return rc, false, fmt.Errorf("parse %s: %w", RepoConfigName, friendlyYAMLError(err, b))
	}
	return rc, true, nil
}

// yamlTypeRe matches the decoder's "cannot unmarshal !!int `5` into
// config.X" wording.
var yamlTypeRe = regexp.MustCompile("^(line \\d+): cannot unmarshal !!(\\w+) (?:`(.*)` )?into (.+)$")

// friendlyYAMLError rewrites a yaml.TypeError so it does not name Go struct
// types. The decoder only knows the Go type, so the message says what value
// was found and what kind of value the key wants.
func friendlyYAMLError(err error, src []byte) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err
	}
	msgs := make([]string, 0, len(te.Errors))
	for _, m := range te.Errors {
		sm := yamlTypeRe.FindStringSubmatch(m)
		if sm == nil {
			msgs = append(msgs, m)
			continue
		}
		found := yamlKindNames[sm[2]]
		if found == "" {
			found = sm[2]
		}
		want := goTypeWant(sm[4])
		where := sm[1]
		if k := yamlKeyAtLine(src, sm[1]); k != "" {
			where += ", key " + k
		}
		if sm[3] != "" {
			msgs = append(msgs, fmt.Sprintf("%s: got %s (%s), want %s", where, found, sm[3], want))
		} else {
			msgs = append(msgs, fmt.Sprintf("%s: got %s, want %s", where, found, want))
		}
	}
	return errors.New("invalid value: " + strings.Join(msgs, "; "))
}

var yamlKindNames = map[string]string{
	"int": "a number", "float": "a number", "str": "a string", "bool": "a boolean",
	"seq": "a list", "map": "a mapping", "null": "null",
}

// yamlKeyAtLine returns the mapping key written on a "line N" location, or "".
func yamlKeyAtLine(src []byte, loc string) string {
	n, err := strconv.Atoi(strings.TrimPrefix(loc, "line "))
	lines := strings.Split(string(src), "\n")
	if err != nil || n < 1 || n > len(lines) {
		return ""
	}
	key, _, ok := strings.Cut(strings.TrimSpace(lines[n-1]), ":")
	key = strings.Trim(strings.TrimPrefix(key, "- "), `"' `)
	if !ok || key == "" {
		return ""
	}
	return key
}

// goTypeWant describes a Go target type in config terms.
func goTypeWant(t string) string {
	switch {
	case strings.HasPrefix(t, "[]"):
		return "a list"
	case strings.HasPrefix(t, "map["):
		return "a mapping"
	case t == "string" || t == "config.AccuracyMode" || t == "config.MCPProfile" || t == "config.ProvisionPolicy":
		return "a string"
	case strings.HasPrefix(t, "int") || strings.HasPrefix(t, "uint") || strings.HasPrefix(t, "float"):
		return "a number"
	case t == "bool":
		return "true or false"
	default:
		return "a mapping of nested keys"
	}
}

// checkGlob reports a malformed glob component, such as an unclosed "[". The
// walker matches each path component with path.Match and treats a pattern it
// cannot parse as never matching, so without this check a typo excludes
// nothing and says nothing.
func checkGlob(g string) error {
	g = strings.TrimPrefix(g, "!")
	for _, part := range strings.Split(g, "/") {
		if part == "**" {
			continue
		}
		if _, err := path.Match(part, ""); err != nil {
			return err
		}
	}
	return nil
}

func applyUser(cfg *Config, uc UserConfig) {
	cfg.Storage = uc.Storage
	cfg.IndexLocation = strings.TrimSpace(uc.Index.Location)
	cfg.Freshness = uc.Freshness
	cfg.Watch = uc.Watch
	if uc.AllowEdits {
		cfg.AllowEdits = true
	}
	cfg.ServeStateless = uc.Serve.Stateless
	cfg.ServeAllowAnyRoot = uc.Serve.AllowAnyRoot
	cfg.PullWorkflow = strings.TrimSpace(uc.Pull.Workflow)
	cfg.UIIdleExit = strings.TrimSpace(uc.UI.IdleExit)
	cfg.SyncInterval = strings.TrimSpace(uc.Sync.Interval)
	// Applied when set at all, so a negative value reaches Validate and is
	// refused instead of being quietly replaced by the default.
	if uc.Audit.MaxMB != 0 {
		cfg.AuditMaxMB = uc.Audit.MaxMB
	}
	cfg.AuditMaxBackups = uc.Audit.MaxBackups
	cfg.AuditRetentionDays = uc.Audit.RetentionDays
	cfg.AuditCompliance = uc.Audit.Compliance
	cfg.AuditSyslog = strings.TrimSpace(uc.Audit.Syslog)
	cfg.AuditOTLPEndpoint = strings.TrimSpace(uc.Audit.OTLPEndpoint)
	cfg.AuditExportFile = strings.TrimSpace(uc.Audit.ExportFile)
	if uc.Accuracy.Mode != "" {
		cfg.Accuracy = uc.Accuracy.Mode
	}
	if uc.Accuracy.Indexers.Provision != "" {
		cfg.ProvisionPolicy = uc.Accuracy.Indexers.Provision
	}
	if uc.Accuracy.CalibratedTiers {
		cfg.CalibratedTiers = true
	}
	if uc.Accuracy.Indexers.MountLocalArtifacts {
		cfg.IndexerMountLocalArtifacts = true
	}
	if uc.Accuracy.Indexers.Runner != "" {
		cfg.IndexerRunner = uc.Accuracy.Indexers.Runner
	}
	cfg.IndexerContainers = append([]string(nil), uc.Accuracy.Indexers.Containers...)
	cfg.IndexerRepoBuilds = append([]RepoBuild(nil), uc.Accuracy.Indexers.RepoBuilds...)
	cfg.IndexerCIProved = append([]RepoBuild(nil), uc.Accuracy.Indexers.CIProved...)
	if uc.Accuracy.Enrichment != "" {
		cfg.Enrichment = uc.Accuracy.Enrichment
	}
	if len(uc.Accuracy.Indexers.Languages) > 0 {
		cfg.IndexerLanguages = uc.Accuracy.Indexers.Languages
	}
	// The YAML key must be applied: parsing and then dropping it
	// would leave a user setting it with no error and no effect. A silently
	// ignored setting is worse than an unsupported one.
	if uc.Accuracy.Indexers.Timeout != "" {
		if d, err := time.ParseDuration(uc.Accuracy.Indexers.Timeout); err == nil {
			cfg.IndexerTimeout = d
		}
	}
	if uc.Accuracy.Indexers.MaxParallel > 0 {
		cfg.IndexerMaxParallel = uc.Accuracy.Indexers.MaxParallel
	}
	if uc.Accuracy.Indexers.MaxFoldModules > 0 {
		cfg.IndexerMaxFoldModules = uc.Accuracy.Indexers.MaxFoldModules
	}
	if uc.Accuracy.Indexers.NodeHeapMB > 0 {
		cfg.IndexerNodeHeapMB = uc.Accuracy.Indexers.NodeHeapMB
	}
	for _, k := range uc.Accuracy.Indexers.PassEnv {
		if k = strings.TrimSpace(k); k != "" {
			cfg.IndexerPassEnv = append(cfg.IndexerPassEnv, k)
		}
	}
	if v := strings.TrimSpace(uc.Accuracy.Indexers.ContainerMemory); v != "" {
		cfg.IndexerContainerMemory = v
	}
	if v := strings.TrimSpace(uc.Accuracy.Indexers.ContainerCPUs); v != "" {
		cfg.IndexerContainerCPUs = v
	}
	if v := strings.TrimSpace(uc.Accuracy.Indexers.JVMCacheMax); v != "" {
		cfg.IndexerJVMCacheMax = v
	}
	if v := strings.TrimSpace(uc.Accuracy.Indexers.NPMInstall); v != "" {
		cfg.IndexerNPMInstall = v
	}
	if v := strings.TrimSpace(uc.Accuracy.Indexers.VueMirrors); v != "" {
		cfg.IndexerVueMirrors = v
	}
	cfg.IndexerManagedNode = uc.Accuracy.Indexers.ManagedNode
	cfg.IndexerContainerWorkcopy = uc.Accuracy.Indexers.ContainerWorkcopy
	cfg.IndexerJavaOffline = uc.Accuracy.Indexers.JavaOffline
	cfg.IndexerJavaNetwork = uc.Accuracy.Indexers.JavaNetwork
	cfg.IndexerStreamingProof = uc.Accuracy.Indexers.StreamingProof
	cfg.IndexerDeclined = append([]string(nil), uc.Accuracy.Indexers.Declined...)
	if uc.PromptGrounding.Enabled != nil {
		cfg.PromptGrounding.Enabled = *uc.PromptGrounding.Enabled
	}
	if uc.PromptGrounding.Mode != "" {
		cfg.PromptGrounding.Mode = uc.PromptGrounding.Mode
	}
	if uc.PromptGrounding.MaxTokens > 0 {
		cfg.PromptGrounding.MaxTokens = uc.PromptGrounding.MaxTokens
	}
	if uc.PromptGrounding.TimeoutMS != 0 {
		// Applied when set at all, so a negative value reaches Validate and
		// is refused instead of being quietly replaced by the default.
		cfg.PromptGrounding.TimeoutMS = uc.PromptGrounding.TimeoutMS
	}
	if uc.PromptGrounding.IncludeDiff != nil {
		cfg.PromptGrounding.IncludeDiff = *uc.PromptGrounding.IncludeDiff
	}
	cfg.Semantic = uc.Semantic.withDefaultCap()
	if uc.Deps.MaxMB != 0 {
		// Taken as written, so Validate can name a value that is no cap.
		cfg.DepsMaxMB = uc.Deps.MaxMB
	}
	applyUserShared(cfg, uc)
}

// applyUserShared applies the user's values for the keys .graphlume.yml can
// also set, and records which were set.
func applyUserShared(cfg *Config, uc UserConfig) {
	set := func(v int, dst *int, flag *bool) {
		if v > 0 {
			*dst, *flag = v, true
		}
	}
	set(uc.Context.MaxFiles, &cfg.MaxFiles, &cfg.userSet.MaxFiles)
	set(uc.Context.MaxSymbols, &cfg.MaxSymbols, &cfg.userSet.MaxSymbols)
	set(uc.Context.MaxLines, &cfg.MaxLines, &cfg.userSet.MaxLines)
	set(uc.Context.MaxGraphDepth, &cfg.MaxGraphDepth, &cfg.userSet.MaxGraphDepth)
	if uc.MCP.Profile != "" {
		cfg.MCPProfile, cfg.userSet.Profile = uc.MCP.Profile, true
	}
	if uc.MCP.StructuredContent {
		cfg.MCPStructuredContent = true
	}
	if len(uc.Capabilities) > 0 {
		cfg.Capabilities, cfg.userSet.Capabilities = append([]string(nil), uc.Capabilities...), true
	}
	if s := strings.TrimSpace(uc.Engine.GoTypesScope); s != "" {
		cfg.GoTypesScope, cfg.userSet.GoTypesScope = s, true
	}
	if s := strings.TrimSpace(uc.Index.IncrementalEngine); s != "" {
		cfg.IncrementalEngine, cfg.userSet.IncrementalEngine = s, true
	}
}

// printableName is a repository's project.name with control characters
// (newlines, carriage returns, escape sequences, line and paragraph
// separators) removed and the ends trimmed. The name is printed at the start
// of status and index lines, and a hostile .graphlume.yml forged whole lines
// there ("evil\e[31m\nINJECTED LINE\r").
func printableName(name string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, name)
	return strings.TrimSpace(clean)
}

// applyRepo merges untrusted repository settings.
//
// Note what is absent: nothing here touches Accuracy, ProvisionPolicy or
// IndexerRunner. That omission is the security control.
func applyRepo(cfg *Config, rc RepoConfig) {
	if name := printableName(rc.Project.Name); name != "" {
		cfg.ProjectName = name
	}
	if len(rc.Index.Include) > 0 {
		cfg.Include = rc.Index.Include
	}
	if len(rc.Index.Exclude) > 0 {
		// Repo excludes ADD to the defaults rather than replacing them, so a
		// repo cannot un-exclude .git or node_modules.
		cfg.Exclude = append(cfg.Exclude, rc.Index.Exclude...)
	}
	if rc.Index.MaxFileBytes != 0 {
		// Taken as written, including a nonsensical value: Validate rejects
		// what is out of range, so a bad limit is an error the user sees and
		// not a setting that silently did nothing.
		cfg.MaxFileBytes = rc.Index.MaxFileBytes
	}
	if rc.Index.AutoCompact != nil {
		cfg.AutoCompact = *rc.Index.AutoCompact
	}
	if rc.Index.Capture != nil {
		cfg.Capture = rc.Index.Capture
	}
	if rc.Index.IncludeDataDumps {
		cfg.IncludeDataDumps = true
	}
	if rc.Index.Submodules {
		cfg.Submodules = true
	}
	if rc.Index.IncrementalEngine != "" {
		cfg.IncrementalEngine = rc.Index.IncrementalEngine
	}
	if len(rc.Index.GoBuildTags) > 0 {
		cfg.GoBuildTags = append([]string(nil), rc.Index.GoBuildTags...)
	}
	if len(rc.Index.GoGOOS) > 0 {
		cfg.GoGOOS = append([]string(nil), rc.Index.GoGOOS...)
	}
	if rc.Index.AtomicPassFiles != nil {
		cfg.AtomicPassFiles = min(*rc.Index.AtomicPassFiles, MaxAtomicPassFiles)
	}
	if s := strings.TrimSpace(rc.Index.AtomicPassBudget); s != "" {
		cfg.AtomicPassBudget = s
	}
	if rc.Engine.EdgeCorrectness != nil {
		cfg.EdgeCorrectness = *rc.Engine.EdgeCorrectness
	}
	if s := strings.TrimSpace(rc.Engine.GoTypesScope); s != "" {
		cfg.GoTypesScope = s
	}
	if len(rc.Languages) > 0 {
		cfg.Languages = rc.Languages
	}
	if len(rc.Index.LanguageOverrides) > 0 {
		cfg.LanguageOverrides = rc.Index.LanguageOverrides
	}
	if len(rc.Capabilities) > 0 {
		cfg.Capabilities = rc.Capabilities
	}
	if rc.Context.MaxFiles > 0 {
		cfg.MaxFiles = rc.Context.MaxFiles
	}
	if rc.Context.MaxSymbols > 0 {
		cfg.MaxSymbols = rc.Context.MaxSymbols
	}
	if rc.Context.MaxLines > 0 {
		cfg.MaxLines = rc.Context.MaxLines
	}
	if rc.Context.MaxGraphDepth > 0 {
		cfg.MaxGraphDepth = rc.Context.MaxGraphDepth
	}
	if rc.MCP.Profile != "" {
		cfg.MCPProfile = rc.MCP.Profile
	}
	if rc.MCP.StructuredContent {
		cfg.MCPStructuredContent = true
	}
	if len(rc.Architecture.Components) > 0 || len(rc.Architecture.Rules) > 0 {
		cfg.Architecture = rc.Architecture
	}
	cfg.Policy = rc.Policy
	cfg.RepoEstate = strings.TrimSpace(rc.Estate)
	// semantic: is read only so it can be refused out loud. Turning semantic
	// search on downloads a model, which a cloned repository must never be
	// able to cause; turning it off is the user's call too.
	if rc.Semantic.Kind != 0 {
		cfg.Warnings = append(cfg.Warnings, semanticRepoWarning(RepoConfigName))
	}
	applyRepoDeps(cfg, rc.Deps)
	// Nothing here touches redaction either, and now it cannot: the repo struct
	// has no security block, so `security: {redact_secrets: false}` is rejected
	// by the decoder rather than accepted and ignored.
}

// containerMemoryRE and containerCPUsRE are the forms container_memory and
// container_cpus accept: what docker's --memory and --cpus take.
var (
	containerMemoryRE = regexp.MustCompile(`^[0-9]+[bkmgBKMG]?$`)
	containerCPUsRE   = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

// Validate rejects incoherent configuration.
func (c Config) Validate() error {
	if err := c.Storage.Validate(); err != nil {
		return err
	}
	if !ValidIndexLocation(c.IndexLocation) {
		return fmt.Errorf("index.location %q: want checkout or user", c.IndexLocation)
	}
	// Architecture rules are validated here rather than where they are used,
	// so a typo in a component name is reported when the file is read — with
	// every problem at once — instead of surfacing later as a rule that
	// silently matches nothing.
	if err := c.Architecture.Validate(); err != nil {
		return fmt.Errorf("architecture: %w", err)
	}
	if err := c.validatePolicy(); err != nil {
		return err
	}
	if err := validateCapture(c.Capture); err != nil {
		return err
	}
	switch c.IncrementalEngine {
	case "", "v1", "v2":
	default:
		return fmt.Errorf("index.incremental_engine %q: want v1 or v2", c.IncrementalEngine)
	}
	if err := validateGoVariants("index.go_build_tags", c.GoBuildTags); err != nil {
		return err
	}
	if err := validateGoVariants("index.go_goos", c.GoGOOS); err != nil {
		return err
	}
	if c.AtomicPassFiles < 0 {
		return fmt.Errorf("index.atomic_pass_files %d: want 0 (off) or more", c.AtomicPassFiles)
	}
	if c.AtomicPassBudget != "" {
		if d, err := time.ParseDuration(c.AtomicPassBudget); err != nil || d <= 0 {
			return fmt.Errorf("index.atomic_pass_budget %q: want a duration such as 2s", c.AtomicPassBudget)
		}
	}
	// semantic.max_symbols is not checked here: a bad value turns semantic
	// search off with one diagnostic (SemanticConsent.CapProblem) and must
	// not stop index or lexical search.
	if c.RepoEstate != "" {
		if msg := policy.EstatePathProblem(c.RepoEstate); msg != "" {
			return fmt.Errorf("estate %q: %s", c.RepoEstate, msg)
		}
	}
	if !c.Accuracy.Valid() {
		return fmt.Errorf("accuracy.mode %q: want fast, auto or exact", c.Accuracy)
	}
	if !c.ProvisionPolicy.Valid() {
		return fmt.Errorf("accuracy.indexers.provision %q: want never, prompt or auto", c.ProvisionPolicy)
	}
	if !c.MCPProfile.Valid() {
		return fmt.Errorf("mcp.profile %q: want minimal, standard, full, compact or frontdoor", c.MCPProfile)
	}
	if c.IndexerRunner != "native" && c.IndexerRunner != "docker" {
		return fmt.Errorf("accuracy.indexers.runner %q: want native or docker", c.IndexerRunner)
	}
	switch c.IndexerNPMInstall {
	case "", NPMInstallNPM, NPMInstallNative, NPMInstallNPMCI:
	default:
		return fmt.Errorf("accuracy.indexers.npm_install %q: want npm, native or npm-ci", c.IndexerNPMInstall)
	}
	if c.IndexerContainerMemory != "" && !containerMemoryRE.MatchString(c.IndexerContainerMemory) {
		return fmt.Errorf("accuracy.indexers.container_memory %q: want a size such as 4g or 512m", c.IndexerContainerMemory)
	}
	if c.IndexerJVMCacheMax != "" && !containerMemoryRE.MatchString(c.IndexerJVMCacheMax) {
		return fmt.Errorf("accuracy.indexers.jvm_cache_max %q: want a size such as 5g or 512m", c.IndexerJVMCacheMax)
	}
	if c.IndexerContainerCPUs != "" && !containerCPUsRE.MatchString(c.IndexerContainerCPUs) {
		return fmt.Errorf("accuracy.indexers.container_cpus %q: want a number such as 2 or 1.5", c.IndexerContainerCPUs)
	}
	switch c.IndexerVueMirrors {
	case "", VueMirrorsBeside, VueMirrorsShadow:
	default:
		return fmt.Errorf("accuracy.indexers.vue_mirrors %q: want beside or shadow", c.IndexerVueMirrors)
	}
	switch c.Enrichment {
	case "", EnrichmentBackground, EnrichmentForeground:
	default:
		return fmt.Errorf("accuracy.enrichment %q: want background or foreground", c.Enrichment)
	}
	for _, l := range c.IndexerContainers {
		switch strings.ToLower(strings.TrimSpace(l)) {
		case "java", "typescript", "python":
		default:
			return fmt.Errorf("accuracy.indexers.containers %q: want java, typescript or python (the indexers with a container image)", l)
		}
	}
	if c.MaxGraphDepth < 1 || c.MaxGraphDepth > 10 {
		return fmt.Errorf("context.max_graph_depth %d: want 1..10 (unbounded traversal is a DoS on large repos)", c.MaxGraphDepth)
	}
	for _, key := range []struct {
		name string
		list []string
	}{{"index.include", c.Include}, {"index.exclude", c.Exclude}} {
		for _, g := range key.list {
			if err := checkGlob(g); err != nil {
				return fmt.Errorf("%s %q: not a valid glob (%w)", key.name, g, err)
			}
		}
	}
	if c.MaxFiles < 1 {
		return fmt.Errorf("context.max_files %d: must be >= 1", c.MaxFiles)
	}
	if c.DepsMaxMB < 1 {
		return fmt.Errorf("deps.max_mb %d: must be >= 1 (the deps.db size cap in MiB)", c.DepsMaxMB)
	}
	if c.PromptGrounding.Mode != "" && !c.PromptGrounding.Mode.Valid() {
		return fmt.Errorf("prompt_grounding.mode %q: want off, auto or always", c.PromptGrounding.Mode)
	}
	if c.PromptGrounding.MaxTokens < 0 || c.PromptGrounding.MaxTokens > 64000 {
		return fmt.Errorf("prompt_grounding.max_tokens %d: want 0..64000", c.PromptGrounding.MaxTokens)
	}
	if t := c.PromptGrounding.TimeoutMS; t != 0 && (t < MinPromptTimeoutMS || t > MaxPromptTimeoutMS) {
		return fmt.Errorf("prompt_grounding.timeout_ms %d: want %d..%d", t, MinPromptTimeoutMS, MaxPromptTimeoutMS)
	}
	if m := c.Freshness.MaxWatchDirs; m < 0 || m > MaxMaxWatchDirs {
		return fmt.Errorf("freshness.max_watch_dirs %d: want 1..%d (0 keeps the default)", m, MaxMaxWatchDirs)
	}
	if err := c.Watch.validate(); err != nil {
		return err
	}
	if c.UIIdleExit != "" {
		if d, err := time.ParseDuration(c.UIIdleExit); err != nil || d < 0 {
			return fmt.Errorf("ui.idle_exit %q: want a duration such as 8h, or 0 to never exit", c.UIIdleExit)
		}
	}
	if c.SyncInterval != "" {
		if d, err := time.ParseDuration(c.SyncInterval); err != nil || d < 0 || (d > 0 && d < MinSyncInterval) {
			return fmt.Errorf("sync.interval %q: want a duration of at least %s such as 5m, or 0 to sync only on a push", c.SyncInterval, MinSyncInterval)
		}
	}
	if c.AuditMaxMB < 0 || c.AuditMaxMB > MaxAuditMaxMB {
		return fmt.Errorf("audit.max_mb %d: want 1..%d", c.AuditMaxMB, MaxAuditMaxMB)
	}
	if c.AuditMaxBackups < 0 || c.AuditMaxBackups > MaxAuditMaxBackups {
		return fmt.Errorf("audit.max_backups %d: want 0..%d (0 keeps every rotated file)", c.AuditMaxBackups, MaxAuditMaxBackups)
	}
	if c.AuditRetentionDays < 0 || c.AuditRetentionDays > MaxAuditRetentionDays {
		return fmt.Errorf("audit.retention_days %d: want 0..%d (0 keeps rotated files however old)", c.AuditRetentionDays, MaxAuditRetentionDays)
	}
	if c.AuditCompliance && c.AuditRetentionDays != 0 && c.AuditRetentionDays < MinComplianceRetentionDays {
		return fmt.Errorf("audit.retention_days %d: audit.compliance needs at least %d days (or 0 to keep rotated files)", c.AuditRetentionDays, MinComplianceRetentionDays)
	}
	// Zero is "not set" for a Config built by hand (tests, embedders); Load
	// always fills the default in.
	if c.MaxFileBytes != 0 && (c.MaxFileBytes < MinMaxFileBytes || c.MaxFileBytes > HardMaxFileBytes) {
		return fmt.Errorf("index.max_file_bytes %d: want %d..%d (parsing costs memory in proportion to file size, "+
			"so the limit is bounded; exclude or split a larger file)",
			c.MaxFileBytes, MinMaxFileBytes, HardMaxFileBytes)
	}
	switch c.GoTypesScope {
	case "", GoTypesScopeFull, GoTypesScopeAffected:
	default:
		return fmt.Errorf("engine.gotypes_scope %q: want %s or %s", c.GoTypesScope, GoTypesScopeFull, GoTypesScopeAffected)
	}
	return nil
}

// validatePolicy checks the policy block, including the one rule that depends
// on another block: policy.architecture promotes the architecture: block's
// violations, so it needs that block to exist. Without it the rule would pass
// on every run, which is a check that looks enforced and is not.
func (c Config) validatePolicy() error {
	var problems []string
	if err := c.Policy.Validate(); err != nil {
		var ve *policy.ValidationError
		if errors.As(err, &ve) {
			problems = append(problems, ve.Problems...)
		} else {
			problems = append(problems, err.Error())
		}
	}
	if c.Policy.Architecture != nil && len(c.Architecture.Components) == 0 {
		problems = append(problems, "policy.architecture: there is no architecture: block with components, "+
			"so there is nothing to enforce; declare components and rules or remove this rule")
	}
	if len(problems) == 0 {
		return nil
	}
	return &policy.ValidationError{Problems: problems}
}

// RepoBuild is one repository whose own build the user agreed to run, and for
// which languages. Identity is the repository the yes was given for (see
// RepoIdentity); a consent without one, or whose identity no longer matches
// the repository at Path, allows nothing and is asked again.
type RepoBuild struct {
	Path      string        `yaml:"path"`
	Languages []string      `yaml:"languages"`
	Identity  *RepoIdentity `yaml:"identity,omitempty"`
}

// RepoBuildAllowed reports whether the user agreed to run this repository's
// own build for lang's indexer (accuracy.indexers.repo_builds). The repository
// is cfg.RepoRoot, compared after resolving symbolic links, and the agreement
// must carry the identity of the repository now at that path (RepoIdentity):
// a different repository at the same path, or a consent recorded without an
// identity, is not agreed to, so an interactive run asks again and any other
// run refuses. A restriction against repository builds (allow_repo_build:
// false) beats the agreement.
func (c Config) RepoBuildAllowed(lang string) bool {
	root := canonicalDir(c.RepoRoot)
	if root == "" || c.Restrictions.RepoBuildForbidden() {
		return false
	}
	var now *RepoIdentity
	for _, rb := range c.IndexerRepoBuilds {
		if canonicalDir(rb.Path) != root || rb.Identity == nil {
			continue
		}
		for _, l := range rb.Languages {
			if !strings.EqualFold(strings.TrimSpace(l), lang) {
				continue
			}
			if now == nil {
				id := RepoIdentityOf(root)
				now = &id
			}
			if *rb.Identity == *now {
				return true
			}
		}
	}
	return false
}

func canonicalDir(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

// EnrichmentMode is accuracy.enrichment.
type EnrichmentMode string

const (
	// EnrichmentBackground lets resolve finish once the graph is usable and
	// leaves the compiler indexers to a background process, at a terminal.
	EnrichmentBackground EnrichmentMode = "background"
	// EnrichmentForeground makes resolve run them itself, as before.
	EnrichmentForeground EnrichmentMode = "foreground"
)

// MaxGoVariants caps how many entries index.go_build_tags and index.go_goos
// may list: each GOOS is another type-check pass.
const MaxGoVariants = 8

// validateGoVariants accepts only plain identifiers (letters, digits, '_',
// '.'), so a value cannot smuggle a constraint expression or a path.
func validateGoVariants(key string, vals []string) error {
	if len(vals) > MaxGoVariants {
		return fmt.Errorf("%s has %d entries, over the %d limit", key, len(vals), MaxGoVariants)
	}
	for _, v := range vals {
		ok := v != ""
		for _, r := range v {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '.' {
				ok = false
			}
		}
		if !ok {
			return fmt.Errorf("%s %q: want a plain name such as linux or integration", key, v)
		}
	}
	return nil
}
