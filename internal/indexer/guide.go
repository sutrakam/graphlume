package indexer

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/security"
)

// This file turns a Plan into the offers `graphlume init` walks a user
// through: for each language with no compiler proof, what is missing, what
// would be downloaded or run, where it comes from and roughly how big it is.
//
// Everything an offer says or runs comes from the tables below and from the
// Plan, which itself reads only marker file NAMES from the repository. The one
// repository-derived value that reaches a command is a directory, passed as
// the working directory, never as an argument.

// SetupKind classifies an offer by what saying yes costs.
type SetupKind string

const (
	// SetupIndexer is a pinned, checksum-verified indexer GraphLume installs
	// itself. Small, and the only kind whose default answer is yes.
	SetupIndexer SetupKind = "indexer"
	// SetupToolchain is a language toolchain (the .NET SDK, Node.js, a JDK,
	// Maven, Gradle). Large, installed system-wide; default no.
	SetupToolchain SetupKind = "toolchain"
	// SetupUserIndexer is something GraphLume has no pinned release of,
	// installed by the tool's own installer, or only reported. Default no.
	SetupUserIndexer SetupKind = "user-indexer"
	// SetupRepoBuild runs the repository's own build configuration to produce
	// compile_commands.json for scip-clang. It executes code the repository
	// chooses; default no, and never without an explicit yes or
	// --allow-repo-build.
	SetupRepoBuild SetupKind = "repo-build"
	// SetupFetch fetches module dependencies over the network without running
	// repository code (`go mod download`). Default yes.
	SetupFetch SetupKind = "fetch"
	// SetupContainer runs one language's indexer in a container from now on
	// (accuracy.indexers.containers in the user config) and pulls its pinned
	// image. The build it runs stays inside the container. Default yes.
	SetupContainer SetupKind = "container"
	// SetupBuildConsent records the user's yes to running this repository's
	// own build for a language's indexer (accuracy.indexers.repo_builds) and
	// installs the indexer. Asked once per repository; default no.
	SetupBuildConsent SetupKind = "build-consent"
	// SetupManagedNode lets GraphLume download its own pinned, SHA-256-checked
	// Node.js into its toolchain directory (accuracy.indexers.managed_node),
	// for a machine with no Node and no package manager to install one. It is
	// not put on PATH and nothing system-wide changes. Default yes.
	SetupManagedNode SetupKind = "managed-node"
)

// SetupItem is one yes/no offer.
type SetupItem struct {
	// Key identifies the offer in accuracy.indexers.declined, so a declined
	// offer is not made again. Toolchains and indexers are machine-wide keys
	// ("toolchain:dotnet"); a repository build names its directory.
	Key  string
	Kind SetupKind

	// Language is who benefits, for display ("C#", "Python").
	Language string
	// Question is what the user is asked, without the [Y/n].
	Question string

	Missing  string
	Download string
	Source   string
	Size     string

	// Prereq are toolchain installs a repository build needs first (bear,
	// cmake), run only after an interactive yes: never from a flag alone.
	Prereq [][]string
	// Commands run on yes, in order. Empty means GraphLume cannot run it here
	// and Manual is printed instead.
	Commands [][]string
	// Dir is the absolute working directory for Commands (repository builds).
	Dir string
	// Dirs, when non-empty, runs Commands across each of these directories in order.
	Dirs []string
	// Manual is the command or URL to show, and to print when not run.
	Manual string
	// Notes are printed under the offer.
	Notes []string

	// Install is set for SetupIndexer.
	Install *Install

	// After names the Key of a toolchain or an earlier offer this one
	// depends on: it is made only once that is present or was carried out.
	After string

	// PathAdd is a directory to put on PATH for this run, before the
	// commands run (Homebrew's keg-only rustup), so that a command finds what
	// the one before it installed and the resolve that follows finds the tool.
	PathAdd string

	// Env is added to the environment of Commands. A go command that may
	// download the Go a go.mod asks for is given GOTOOLCHAIN here, after the
	// offer has named that download.
	Env []string

	// CopyFrom and CopyTo move a compilation database a build tree wrote into
	// the project directory, where detection looks for it.
	CopyFrom, CopyTo string

	DefaultYes bool
}

// SetupEnv is what offers depend on beyond the plan.
type SetupEnv struct {
	// GOOS selects Homebrew commands (darwin) or official download pages.
	GOOS string
	// LookPath finds a helper (brew, bear, cmake, scons). Nil means none.
	LookPath func(string) (string, error)
	// Home is the user's home directory.
	Home string

	// noManagedNode withholds the managed Node offer: set by setupItems when
	// accuracy.indexers.provision is never, which covers Node too.
	noManagedNode bool
}

func (e SetupEnv) has(name string) bool {
	if e.LookPath == nil {
		return false
	}
	_, err := e.LookPath(name)
	return err == nil
}

// brew reports whether Homebrew commands should be offered.
func (e SetupEnv) brew() bool { return e.GOOS == "darwin" && e.has("brew") }

// LanguageLabel is a language as people write it.
func LanguageLabel(l Language) string {
	switch l {
	case LangGo:
		return "Go"
	case LangTypeScript:
		return "TypeScript/JavaScript"
	case LangPython:
		return "Python"
	case LangJava:
		return "Java"
	case LangCPP:
		return "C/C++"
	case LangRust:
		return "Rust"
	case LangCSharp:
		return "C#"
	case LangRuby:
		return "Ruby"
	}
	return string(l)
}

// toolchainOffer is how one missing toolchain is obtained.
type toolchainOffer struct {
	name string
	brew []string
	url  string
	size string
	note string
	// admin: Homebrew installs it with the system installer, which asks
	// for an administrator password (a cask shipped as a .pkg).
	admin bool
}

// toolchainOffers is the closed set of toolchains setup can offer. Sizes are
// approximate and stated as such.
var toolchainOffers = map[Tool]toolchainOffer{
	ToolNode: {
		name: "Node.js (node and npm)", brew: []string{"brew", "install", "node"},
		url: "https://nodejs.org/en/download", size: "about 30 MB download, about 100 MB installed",
	},
	ToolDotnet: {
		name: "the .NET SDK (dotnet)", brew: []string{"brew", "install", "--cask", "dotnet-sdk"},
		url: "https://dotnet.microsoft.com/download", size: "about 220 MB download, about 700 MB installed",
		admin: true,
	},
	ToolJava: {
		name: "a JDK (java)", brew: []string{"brew", "install", "--cask", "temurin"},
		url: "https://adoptium.net", size: "about 190 MB download, about 330 MB installed",
		admin: true,
		note:  "Java is then indexed only with --allow-repo-build, because scip-java runs the project's own Maven or Gradle build.",
	},
	ToolMaven: {
		name: "Maven (mvn)", brew: []string{"brew", "install", "maven"},
		url: "https://maven.apache.org/download.cgi", size: "about 10 MB, plus a JDK",
		note: "Java is then indexed only with --allow-repo-build, because scip-java runs the project's own Maven build.",
	},
	ToolGradle: {
		name: "Gradle", brew: []string{"brew", "install", "gradle"},
		url: "https://gradle.org/install/", size: "about 140 MB, plus a JDK",
		note: "Java is then indexed only with --allow-repo-build, because scip-java runs the project's own Gradle build.",
	},
	ToolGo: {
		name: "Go (go)", brew: []string{"brew", "install", "go"},
		url: "https://go.dev/dl/", size: "about 60 MB download, about 250 MB installed",
	},
}

// javaItem is the offer that gets Java a compiler indexer, best route first:
// natively when a JDK and the project's build tool are here (found off PATH
// too), since scip-java's release runs on them; otherwise in a container when
// a Docker daemon answers; otherwise what to install.
func javaItem(plan Plan, s Step, env SetupEnv) SetupItem {
	if !s.NeedsBuildConsent {
		return javaContainerItem(plan, env, s.MissingTools)
	}
	pin := s.Pin
	tool := "Maven"
	if b := javaBuildTool(s.Project); b == "gradle" {
		tool = "Gradle"
	}
	if plan.RunnerFor(LangJava) == RunnerDocker {
		return javaContainerBuildItem(plan, s, tool)
	}
	in := Install{Indexer: pin.Indexer, Language: LangJava, Ref: pin.Ref(), Source: pin.Source(), Pin: pin}
	where := "your JDK"
	if st, ok := plan.Toolchain.Tools[ToolJava]; ok && st.Path != "" {
		where = "the JDK at " + filepath.Dir(filepath.Dir(st.Path))
	}
	return SetupItem{
		Key:      "build:java:" + s.Project.Dir,
		Kind:     SetupBuildConsent,
		Language: LanguageLabel(LangJava),
		Question: fmt.Sprintf("Index Java by running this repository's %s build with scip-java?", tool),
		Missing:  "your yes to run this repository's " + tool + " build: scip-java indexes Java by compiling it",
		Download: "scip-java " + pin.Version + " (pinned release, SHA-256 checked) into GraphLume's own bin directory",
		Source:   pin.Source(),
		Size:     "about 85 MB, once",
		Manual:   "graphlume resolve --allow-repo-build",
		Install:  &in,
		Dir:      plan.RepoRoot,
		Notes: []string{
			"It runs the build as building the project would: its plugins and build scripts run on this machine. Say yes only for code you trust.",
			"It runs on " + where + "; no container and no new JDK.",
			"Asked once for this repository: the answer is kept in your user config (accuracy.indexers.repo_builds).",
		},
		DefaultYes: false,
	}
}

// javaContainerBuildItem asks for the yes to run this repository's Maven or
// Gradle build in the container Java is indexed in. The container keeps the
// build off this machine; it does not make the build's code trusted.
func javaContainerBuildItem(plan Plan, s Step, tool string) SetupItem {
	pin := s.Pin
	if pin.Image == "" {
		pin, _ = PinFor(LangJava)
	}
	source := "the image's registry, pulled by Docker and checked against the pinned digest"
	in := Install{Indexer: pin.Indexer, Language: LangJava, Ref: pin.Image + "@" + pin.ImageDigest, Source: source, Pin: pin}
	return SetupItem{
		Key:      "build:java:" + s.Project.Dir,
		Kind:     SetupBuildConsent,
		Language: LanguageLabel(LangJava),
		Question: fmt.Sprintf("Index Java by running this repository's %s build with scip-java, in a container?", tool),
		Missing:  "your yes to run this repository's " + tool + " build in a container: scip-java indexes Java by compiling it",
		Download: pin.Image + " (pinned by digest)",
		Source:   source,
		Size:     "about 1.8 GB download, once",
		Manual:   "graphlume resolve --allow-repo-build",
		Install:  &in,
		Dir:      plan.RepoRoot,
		Notes: []string{
			"The build's plugins and build scripts run inside the container, on a copy of the repository. Say yes only for code you trust.",
			"The container has no network unless accuracy.indexers.java_network: true is set in your user config; a build that downloads its dependencies needs it.",
			"Asked once for this repository: the answer is kept in your user config (accuracy.indexers.repo_builds).",
		},
		DefaultYes: false,
	}
}

// javaContainerItem is the way Java gets a compiler indexer: scip-java is
// installed only as a container image, and run natively it would execute the
// repository's Maven or Gradle build on this machine. With a Docker daemon
// answering, it offers to run Java alone in a container; without one it says
// what to start or install. Every other language keeps its own runner.
func javaContainerItem(plan Plan, env SetupEnv, missing []Tool) SetupItem {
	pin, _ := PinFor(LangJava)
	it := SetupItem{
		Key:      "container:java",
		Kind:     SetupContainer,
		Language: LanguageLabel(LangJava),
		Missing:  "scip-java, the Java compiler indexer, which GraphLume runs only in a container",
		Download: pin.Image + " (pinned by digest)",
		Source:   "the image's registry, pulled by Docker and checked against the pinned digest",
		Size:     "about 1.8 GB download, once",
		Manual:   "add java to accuracy.indexers.containers in your user config, then run graphlume indexers install",
		Notes: []string{
			"Only Java runs in the container; every other language keeps running as it does now.",
			"Maven or Gradle runs inside the container, so no JDK, Maven or Gradle is needed here.",
		},
		DefaultYes: true,
	}
	if plan.Toolchain.Has(ToolDocker) {
		in := Install{Indexer: pin.Indexer, Language: LangJava, Ref: pin.Image + "@" + pin.ImageDigest, Source: it.Source, Pin: pin}
		it.Install = &in
		it.Question = "Index Java in a container from now on?"
		return it
	}
	// No question: nothing GraphLume can do here would work yet. Natively
	// scip-java needs a JDK and the build tool; say which are missing.
	names := make([]string, 0, len(missing))
	for _, t := range missing {
		names = append(names, toolLabel(t))
	}
	it.Missing = "a JDK and the project's build tool, or Docker"
	if len(names) > 0 {
		it.Missing = strings.Join(names, " and ") + " (not found on PATH or where they are usually installed), or Docker"
	}
	it.Notes = []string{
		"Install them (a JDK from https://adoptium.net, Maven from https://maven.apache.org) and run graphlume init --all again: scip-java then runs on them, with no container.",
	}
	if env.has("docker") {
		it.Notes = append(it.Notes, "Or start Docker Desktop (or the docker service): Java is then offered in a container, which needs no JDK here.")
	} else {
		it.Notes = append(it.Notes, "Or install Docker (https://docs.docker.com/get-docker/): Java is then offered in a container, which needs no JDK here.")
	}
	return it
}

// indexerSize is the approximate installed size of a pinned indexer.
var indexerSize = map[Indexer]string{
	SCIPPython:     "about 20 MB installed",
	SCIPTypeScript: "about 25 MB installed, with the TypeScript compiler it uses",
	// The sum of the registry's unpacked sizes of svelte2tsx, svelte and
	// typescript at their pins and of their dependencies (23 packages).
	Svelte2TSX: "about 30 MB installed, with the svelte compiler and TypeScript it uses",
	SCIPGo:     "about 15 MB installed",
	SCIPDotnet: "about 160 MB installed (a 57 MB download)",
	SCIPRuby:   "about 20 MB installed",
	SCIPJava:   "about 85 MB, once",
}

// LooseLanguage is a language with source files and no project to index them
// with a compiler.
type LooseLanguage struct {
	Language Language
	Files    int
	// Dir is where the build lives (C/C++), or "." when unknown.
	Dir string
	// Why says why there is no project, in a sentence.
	Why string
}

// Unplanned lists languages with source files but no detected project. A
// handful of Python scripts with no pyproject.toml, or a C++ tree built with
// SCons, used to be absent from `indexers list` altogether; this is the row
// that says they exist and what a compiler pass for them needs.
func (p Plan) Unplanned() []LooseLanguage {
	has := map[Language]bool{}
	for _, pr := range p.Projects {
		has[pr.Language] = true
	}
	var out []LooseLanguage
	for _, l := range []Language{LangCPP, LangCSharp, LangPython} {
		n := p.Sources[l]
		if n == 0 || has[l] {
			continue
		}
		ll := LooseLanguage{Language: l, Files: n, Dir: "."}
		switch l {
		case LangPython:
			ll.Why = "no pyproject.toml, setup.py, setup.cfg, requirements.txt or Pipfile, so there is no Python project " +
				"for scip-python to index; add one at the root of the Python code to plan it"
		case LangCSharp:
			ll.Why = "no .csproj, so there is no .NET project for scip-dotnet to load"
		case LangCPP:
			b := FindCBuild(p.RepoRoot, ".")
			ll.Dir = b.Dir
			ll.Why = "no compile_commands.json, which scip-clang reads"
		}
		out = append(out, ll)
	}
	return out
}

// CBuild is the build system found for C or C++ code.
type CBuild struct {
	// System is cmake, meson, scons, make, or "" when none was found.
	System string
	// Dir is the directory holding the build file, relative to the repository
	// root, slash-separated.
	Dir string
	// File is the build file's name.
	File string
}

// cBuildFiles are checked in this order within one directory.
var cBuildFiles = []struct{ file, system string }{
	{"CMakeLists.txt", "cmake"},
	{"meson.build", "meson"},
	{"SConstruct", "scons"},
	{"GNUmakefile", "make"},
	{"Makefile", "make"},
	{"makefile", "make"},
}

// cBuildMaxDepth bounds the search below the starting directory.
const cBuildMaxDepth = 2

// FindCBuild finds the shallowest C or C++ build file at or below dir (relative
// to repoRoot), breadth first and at most two levels down. Like Detect it
// reads names only, never a file's content.
func FindCBuild(repoRoot, dir string) CBuild {
	if dir == "" {
		dir = "."
	}
	level := []string{dir}
	for depth := 0; depth <= cBuildMaxDepth && len(level) > 0; depth++ {
		var next []string
		for _, d := range level {
			abs := filepath.Join(repoRoot, filepath.FromSlash(d))
			for _, f := range cBuildFiles {
				if fi, err := os.Lstat(filepath.Join(abs, f.file)); err == nil && fi.Mode().IsRegular() {
					return CBuild{System: f.system, Dir: d, File: f.file}
				}
			}
			entries, err := os.ReadDir(abs)
			if err != nil {
				continue
			}
			for _, e := range entries {
				name := e.Name()
				if !e.IsDir() || skipDirs[name] || strings.HasPrefix(name, ".") {
					continue
				}
				next = append(next, path.Join(d, name))
			}
		}
		sort.Strings(next)
		level = next
	}
	return CBuild{Dir: dir}
}

// Downloads reports whether saying yes to the offer makes GraphLume fetch
// something over the network: an indexer, a container image, module
// dependencies, or a toolchain or helper its installer downloads.
func (it SetupItem) Downloads() bool {
	switch it.Kind {
	case SetupIndexer, SetupFetch, SetupBuildConsent, SetupManagedNode:
		return true
	case SetupContainer:
		return it.Question != ""
	case SetupRepoBuild:
		return len(it.Prereq) > 0
	default:
		return len(it.Commands) > 0 || len(it.Prereq) > 0
	}
}

// RunsRepoBuild reports whether saying yes runs the repository's own build.
func (it SetupItem) RunsRepoBuild() bool {
	return it.Kind == SetupRepoBuild || it.Kind == SetupBuildConsent
}

// DownloadsForbiddenBy names what forbids downloads for this plan (a
// restriction's layer, or GRAPHLUME_OFFLINE), or is empty when nothing does.
func (p Plan) DownloadsForbiddenBy() string { return DownloadsForbiddenBy(p.Restrictions) }

// DownloadsForbiddenBy names what forbids downloads under r (a restriction's
// layer, or GRAPHLUME_OFFLINE as the environment says it now), or is empty
// when nothing does.
func DownloadsForbiddenBy(r security.Restrictions) string {
	if by := r.DownloadsForbiddenBy; by != "" {
		return by
	}
	if download.Offline() {
		return download.OfflineEnv + "=1"
	}
	return ""
}

// SetupItems lists the offers for a plan, in the order they are asked:
// language by language, a toolchain before the indexer that needs it.
func SetupItems(plan Plan, env SetupEnv) []SetupItem {
	return setupItems(plan, env, plan.DownloadsForbiddenBy() != "")
}

// OfflineGaps lists what this machine lacks to prove the plan's languages
// with no network: every offer that would download something, made as if
// downloads were allowed. Empty means it can.
//
// A step that cannot run for a reason no offer covers (a JDK, Maven or Docker
// for Java, a user-installed indexer, an indexer provision: never keeps out,
// a repository build not agreed to) is a gap too, said in the step's own
// words: the question is whether this machine can prove the language, not
// whether GraphLume has something to offer for it.
func OfflineGaps(plan Plan, env SetupEnv) []SetupItem {
	if plan.Accuracy == config.AccuracyFast {
		return []SetupItem{{
			Key: "mode:fast", Kind: SetupToolchain, Language: "every language",
			Missing: "compiler indexing: accuracy.mode is fast, which runs no compiler indexer",
			Manual:  "set accuracy.mode: auto (or exact) in your config",
		}}
	}
	var out []SetupItem
	covered := map[string]bool{}
	for _, it := range setupItems(plan, env, false) {
		if it.Downloads() {
			out = append(out, it)
			covered[it.Language] = true
		}
	}
	seen := map[string]bool{}
	for _, s := range plan.Steps {
		label := LanguageLabel(s.Project.Language)
		if s.Excluded || covered[label] || plan.CIProved[s.Project.Language] {
			continue
		}
		if s.Project.Language == LangGo {
			// Go is proved by the built-in type checker; only a missing go
			// command stops it, and a module cache it needs is offered above.
			if len(s.MissingTools) == 0 {
				continue
			}
		} else if !s.Blocked && !s.NeedsProvision && !s.NeedsManagedNode {
			continue
		}
		it := SetupItem{Key: "gap:" + string(s.Project.Language) + ":" + s.Project.Dir, Language: label}
		switch {
		case s.NeedsManagedNode || (len(s.MissingTools) == 1 && s.MissingTools[0] == ToolNode && ManagedNodeAvailable()):
			it.Kind = SetupManagedNode
			it.Missing = "Node.js " + strconv.Itoa(MinNodeMajor) + " or newer, which the " + label + " compiler indexer needs"
		case s.NeedsProvision && s.Pin.Channel != ChannelUser && s.Pin.Channel != ChannelDocker:
			it.Kind = SetupIndexer
			it.Missing = s.Pin.Ref() + ", the " + label + " compiler indexer"
			if s.Blocked && s.Reason != "" {
				it.Missing += " (" + s.Reason + ")"
			}
			it.Manual = "graphlume indexers install"
		default:
			it.Kind = SetupToolchain
			it.Missing = s.Reason
			if it.Missing == "" {
				it.Missing = string(s.Indexer) + " cannot run"
			}
		}
		if seen[it.Language+"\x00"+it.Missing] {
			continue
		}
		seen[it.Language+"\x00"+it.Missing] = true
		out = append(out, it)
	}
	return out
}

func setupItems(plan Plan, env SetupEnv, noDownloads bool) []SetupItem {
	if plan.Accuracy == config.AccuracyFast {
		return nil
	}
	var items []SetupItem
	seen := map[string]bool{}
	noBuilds := plan.Restrictions.RepoBuildForbidden()
	add := func(it SetupItem) {
		// An offer that cannot be carried out is not made: nothing is
		// downloaded while downloads are forbidden, and no repository build
		// is offered while builds are.
		if (noDownloads && it.Downloads()) || (noBuilds && it.RunsRepoBuild()) {
			return
		}
		if it.Install != nil && it.Install.Indexer == SCIPGo {
			it = withGoToolchainNote(it, plan.Toolchain)
		}
		if !seen[it.Key] {
			seen[it.Key] = true
			items = append(items, it)
		}
	}
	canProvision := plan.ProvisionPolicy != config.ProvisionNever
	env.noManagedNode = !canProvision

	var goModDirs []string
	for _, s := range plan.Steps {
		if s.Excluded {
			continue
		}
		if s.Project.Language == LangGo && s.Project.hasMarker("go.mod") {
			modFile := filepath.Join(plan.RepoRoot, filepath.FromSlash(s.Project.Dir), "go.mod")
			if hasGoModDependencies(modFile) && !goModDepsCached(modFile) {
				goModDirs = append(goModDirs, s.Project.Dir)
			}
			continue
		}
	}
	if len(goModDirs) > 0 {
		if env.has("go") {
			for _, it := range goModDownloadItems(plan.RepoRoot, goModDirs, plan.Toolchain, os.Getenv("GOTOOLCHAIN")) {
				add(it)
			}
		} else {
			if it, ok := toolchainItem(ToolGo, LangGo, env); ok {
				add(it)
			}
		}
	}

	for _, s := range plan.Steps {
		if s.Excluded {
			continue
		}
		if s.Project.Language == LangGo {
			continue
		}
		if s.Project.Language == LangJava && s.Blocked && (plan.RunnerFor(LangJava) != RunnerDocker || s.NeedsBuildConsent) &&
			!strings.HasPrefix(s.Reason, "Android") {
			it := javaItem(plan, s, env)
			add(it)
			if it.Kind == SetupContainer && it.Install != nil {
				// Taking the container is not the yes to the build: that
				// question follows, once Java runs in the container.
				tool := "Maven"
				if javaBuildTool(s.Project) == "gradle" {
					tool = "Gradle"
				}
				consent := javaContainerBuildItem(plan, s, tool)
				consent.After = it.Key
				add(consent)
			}
			continue
		}
		lang := s.Project.Language
		if s.NeedsManagedNode && canProvision {
			// managed_node is on and the managed Node is not installed yet:
			// the run installs it, and setup offers it first.
			if it, ok := managedNodeItem(lang); ok {
				add(it)
			}
		}
		switch {
		case len(s.MissingTools) > 0:
			for _, t := range s.MissingTools {
				if t == ToolCargo && lang == LangRust {
					add(rustToolchainItem(env, true))
					continue
				}
				if it, ok := toolchainItem(t, lang, env); ok {
					add(it)
				}
			}
			after := "toolchain:" + string(s.MissingTools[0])
			if len(s.MissingTools) > 1 {
				// Java with neither a JDK nor Maven: the follow-up waits for
				// all of them, and only the first is checked here; the plan
				// is computed again after any install.
				after = ""
			}
			if after == "" {
				continue
			}
			switch {
			case (lang == LangTypeScript || lang == LangPython) && canProvision && s.Pin.verifiable() == nil &&
				s.Pin.Channel == ChannelNPM:
				add(indexerItem(s.Pin, lang, after))
			case lang == LangCSharp && canProvision && s.Pin.verifiable() == nil:
				add(indexerItem(s.Pin, lang, after))
			}
		case s.Blocked && s.NeedsProvision && lang == LangCSharp:
			// The run itself needs --allow-repo-build; installing the pinned
			// indexer runs nothing of the repository's.
			if canProvision && s.Pin.verifiable() == nil {
				add(indexerItem(s.Pin, lang, ""))
			}
		case s.Blocked && s.NeedsProvision && s.Pin.Channel == ChannelUser:
			if lang == LangRust {
				add(rustToolchainItem(env, false))
			}
		case s.Blocked && lang == LangCPP && !s.Project.hasMarker("compile_commands.json"):
			add(cppBuildItem(plan.RepoRoot, s.Project.Dir, env))
		case !s.Blocked && s.NeedsProvision && lang == LangRust && env.has("rustup"):
			// rustup's component matches the toolchain; the pinned release
			// is for machines without rustup.
			add(rustToolchainItem(env, false))
		case !s.Blocked && s.NeedsProvision && canProvision:
			add(indexerItem(s.Pin, lang, ""))
		}
	}
	if len(plan.SvelteProjects) > 0 && plan.Svelte2TSX.Path == "" && canProvision {
		if pin := Svelte2TSXPin(); pin.verifiable() == nil {
			it := pinnedIndexerItem(pin, LangTypeScript, "")
			it.Missing = "svelte2tsx, which turns Svelte components into TypeScript so scip-typescript can prove their references"
			it.Notes = append(it.Notes, "Without it only the <script> blocks of a .svelte file are read; nothing in its markup is proved.")
			add(it)
		}
	}
	for _, l := range plan.Unplanned() {
		if l.Language == LangCPP {
			add(cppBuildItem(plan.RepoRoot, l.Dir, env))
			continue
		}
		// Nothing to install or run: the code has no project a compiler
		// indexer could load. Said once, so the closing line naming the
		// language as graded is not a surprise.
		pin, _ := PinFor(l.Language)
		add(SetupItem{
			Key:      "info:" + string(l.Language),
			Kind:     SetupUserIndexer,
			Language: LanguageLabel(l.Language),
			Missing:  fmt.Sprintf("a project for %s to load (%d %s, %s)", pin.Indexer, l.Files, filesWord(l.Files), "no project file"),
			Notes:    []string{strings.ToUpper(l.Why[:1]) + l.Why[1:] + "."},
		})
	}
	return items
}

func toolchainItem(t Tool, lang Language, env SetupEnv) (SetupItem, bool) {
	o, ok := toolchainOffers[t]
	if !ok {
		return SetupItem{}, false
	}
	it := SetupItem{
		Key:      "toolchain:" + string(t),
		Kind:     SetupToolchain,
		Language: LanguageLabel(lang),
		Question: "Install " + o.name + " now?",
		Missing:  o.name + ", which the " + LanguageLabel(lang) + " compiler indexer needs",
		Download: o.name,
		Size:     o.size,
	}
	if o.brew != nil && env.brew() {
		it.Commands = [][]string{o.brew}
		it.Manual = strings.Join(o.brew, " ")
		it.Source = "Homebrew (" + o.url + " is the official download)"
		if o.admin {
			it.Notes = append(it.Notes, "Homebrew runs the system installer for it, which asks for your administrator password.")
		}
	} else if mn, ok := managedNodeItem(lang); ok && t == ToolNode && !env.noManagedNode {
		// No package manager to install it with: GraphLume can fetch its own,
		// checked against a SHA-256 recorded in this build.
		mn.Notes = append(mn.Notes, it.Notes...)
		it = mn
	} else {
		it.Manual = "download and install it from " + o.url
		it.Source = o.url
		if t == ToolNode && muslHost() {
			it.Notes = append(it.Notes, muslNodeNote)
		}
	}
	if o.note != "" {
		it.Notes = append(it.Notes, o.note)
	}
	return it, true
}

// managedNodeItem offers GraphLume's own pinned Node.js for lang's indexer,
// when this machine has a pin.
func managedNodeItem(lang Language) (SetupItem, bool) {
	pins := nodePinsForHost()
	o, known := toolchainOffers[ToolNode]
	if len(pins) == 0 || !known {
		return SetupItem{}, false
	}
	np := pins[0]
	return SetupItem{
		Key:        "toolchain:" + string(ToolNode),
		Kind:       SetupManagedNode,
		Language:   LanguageLabel(lang),
		Question:   "Let GraphLume download its own Node.js " + np.Version + " for the indexers?",
		Missing:    o.name + ", which the " + LanguageLabel(lang) + " compiler indexer needs",
		Download:   "Node.js " + np.Version + " (official release, SHA-256 checked); only the node binary is kept",
		Source:     np.URL,
		Size:       "about 30 MB download, about 100 MB installed",
		Manual:     "download and install it from " + o.url + ", or set accuracy.indexers.managed_node: true and run graphlume indexers fix --safe",
		DefaultYes: true,
		Notes:      []string{"It lives in GraphLume's toolchain directory, is used only by the indexers, and is not added to your PATH. Sets accuracy.indexers.managed_node: true in your user config."},
	}, true
}

func indexerItem(pin Pin, lang Language, after string) SetupItem {
	it := pinnedIndexerItem(pin, lang, after)
	if lang == LangCSharp {
		it.Notes = append(it.Notes,
			"scip-dotnet "+pin.Version+" runs on the .NET 10 runtime.",
			"C# is then indexed only with --allow-repo-build, because scip-dotnet loads the project through MSBuild "+
				"and restores its NuGet packages, which runs code the repository defines.")
	}
	return it
}

func pinnedIndexerItem(pin Pin, lang Language, after string) SetupItem {
	in := Install{Indexer: pin.Indexer, Language: lang, Ref: pin.Ref(), Source: pin.Source(), Pin: pin}
	// No guess when the size is not recorded: "small" was printed for the
	// 85 MB scip-java release. An empty size leaves the row out.
	size := indexerSize[pin.Indexer]
	pinned := " (pinned version)"
	if len(pin.peerPackages()) > 0 {
		pinned = " (pinned versions)"
	}
	return SetupItem{
		Key:        "indexer:" + string(pin.Indexer),
		Kind:       SetupIndexer,
		Language:   LanguageLabel(lang),
		Question:   "Install " + string(pin.Indexer) + " " + pin.Version + "?",
		Missing:    string(pin.Indexer) + ", the " + LanguageLabel(lang) + " compiler indexer",
		Download:   pin.Ref() + pinned,
		Source:     pin.Source(),
		Size:       size,
		Manual:     "graphlume indexers install",
		Install:    &in,
		After:      after,
		DefaultYes: true,
	}
}

// rustToolchainItem offers rust-analyzer, and the Rust toolchain under it when
// cargo is missing too. Both come from rustup, so one yes covers them: with
// rustup present, `rustup component add rust-analyzer` (after `rustup default
// stable` when there is no toolchain yet); with Homebrew, `brew install
// rustup` first; otherwise the official page is printed and nothing is run.
// It is a toolchain offer: installed system-wide, so the default is no.
func rustToolchainItem(env SetupEnv, cargoMissing bool) SetupItem {
	it := SetupItem{
		Key:      "toolchain:rust",
		Kind:     SetupToolchain,
		Language: "Rust",
		Question: "Install rust-analyzer with rustup now?",
		Missing:  "rust-analyzer, which indexes Rust",
		Download: "the rust-analyzer component for your toolchain",
		Source:   "the Rust project, through rustup",
		Size:     "about 40 MB installed",
		Notes: []string{"Rust is then indexed without running the repository's build scripts or procedural macros; " +
			"--allow-repo-build also runs them."},
	}
	if cargoMissing {
		it.Question = "Install the Rust toolchain and rust-analyzer with rustup now?"
		it.Missing = "cargo and rust-analyzer, which index Rust"
		it.Download = "the stable Rust toolchain and the rust-analyzer component"
		it.Size = "about 300 MB installed"
	}
	toolchain := []string{"rustup", "default", "stable"}
	component := []string{"rustup", "component", "add", "rust-analyzer"}
	switch {
	case env.has("rustup"):
		if cargoMissing {
			it.Commands = append(it.Commands, toolchain)
		}
		it.Commands = append(it.Commands, component)
	case env.brew():
		it.Source = "Homebrew, then the Rust project through rustup"
		it.Commands = [][]string{{"brew", "install", "rustup"}, toolchain, component}
		// Homebrew keeps rustup out of the default PATH (the formula is
		// keg-only), so the commands that follow it need its directory.
		if brewPath, err := env.LookPath("brew"); err == nil {
			it.PathAdd = filepath.Join(filepath.Dir(filepath.Dir(brewPath)), "opt", "rustup", "bin")
		}
	}
	if len(it.Commands) > 0 {
		it.Manual = joinArgv(it.Commands)
		return it
	}
	it.Source = "https://rustup.rs"
	it.Manual = "install Rust from https://rustup.rs, then run: rustup component add rust-analyzer"
	return it
}

// compDBDir is where a CMake or Meson configure writes its build tree: inside
// .graphlume, which is ignored by git and by GraphLume's own walk.
const compDBDir = ".graphlume/compdb"

func cppBuildItem(repoRoot, dir string, env SetupEnv) SetupItem {
	b := FindCBuild(repoRoot, dir)
	absDir := filepath.Join(repoRoot, filepath.FromSlash(b.Dir))
	label := b.Dir
	if label == "." {
		label = "the repository root"
	}
	it := SetupItem{
		Key:      "repo-build:" + absDir,
		Kind:     SetupRepoBuild,
		Language: "C/C++",
		Missing:  "compile_commands.json, the compilation database scip-clang reads",
		Dir:      absDir,
		Notes: []string{
			"This runs the repository's own build scripts (" + b.File + " in " + label + "), which execute code from the repository.",
		},
	}
	buildTree := filepath.Join(repoRoot, filepath.FromSlash(compDBDir))
	needTool := func(tool, formula string) {
		if env.has(tool) {
			return
		}
		if env.brew() {
			it.Prereq = append(it.Prereq, []string{"brew", "install", formula})
		} else {
			it.Notes = append(it.Notes, tool+" is not installed: install it first.")
		}
	}
	switch b.System {
	case "cmake":
		it.Question = "Run CMake's configure step to generate compile_commands.json?"
		it.Download = "nothing from GraphLume; CMake configures the project"
		needTool("cmake", "cmake")
		it.Commands = [][]string{{"cmake", "-S", ".", "-B", buildTree, "-DCMAKE_EXPORT_COMPILE_COMMANDS=ON"}}
		it.CopyFrom = filepath.Join(buildTree, "compile_commands.json")
	case "meson":
		it.Question = "Run Meson's setup step to generate compile_commands.json?"
		it.Download = "nothing from GraphLume; Meson configures the project"
		needTool("meson", "meson")
		it.Commands = [][]string{{"meson", "setup", buildTree, "."}}
		it.CopyFrom = filepath.Join(buildTree, "compile_commands.json")
	case "scons", "make":
		it.Question = "Build the project under bear to record compile_commands.json?"
		it.Download = "bear (records the compiler calls of a build), if it is missing"
		needTool("bear", "bear")
		if b.System == "scons" {
			needTool("scons", "scons")
		}
		it.Commands = [][]string{{"bear", "--", b.System}}
		it.Notes = append(it.Notes, "It performs a full build of the project, which can take a long time.")
	default:
		it.Question = ""
		it.Download = "nothing"
		it.Notes = []string{"No CMake, Meson, SCons or make build was found. Generate compile_commands.json with your " +
			"build (for example under bear) and copy it beside the code."}
		it.Manual = "see https://clang.llvm.org/docs/JSONCompilationDatabase.html"
		return it
	}
	if len(it.Prereq) > 0 && env.brew() {
		it.Source = "Homebrew, for the build helpers (" + joinArgv(it.Prereq) + ")"
		it.Size = "a few MB for each helper"
	} else {
		it.Source = "the repository's own build"
		it.Size = "no download"
	}
	it.CopyTo = filepath.Join(absDir, "compile_commands.json")
	if it.CopyFrom == "" {
		it.CopyTo = ""
	}
	cmds := append(append([][]string(nil), it.Prereq...), it.Commands...)
	it.Manual = "cd " + absDir + " && " + joinArgv(cmds)
	if it.CopyFrom != "" {
		it.Manual += " && cp " + it.CopyFrom + " " + it.CopyTo
	}
	if !env.has("scip-clang") {
		pin, _ := PinFor(LangCPP)
		it.Notes = append(it.Notes, "scip-clang itself is not installed: "+pin.InstallHint+".")
	}
	it.Notes = append(it.Notes, "Then index C/C++ with: graphlume resolve --allow-repo-build")
	return it
}

func filesWord(n int) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

func joinArgv(cmds [][]string) string {
	parts := make([]string, len(cmds))
	for i, c := range cmds {
		parts[i] = strings.Join(c, " ")
	}
	return strings.Join(parts, " && ")
}

// GradedLanguages lists, by label, the languages in the plan (and with loose
// sources) that no compiler will check as the plan stands: their answers stay
// graded rather than proven. Go is never listed, since the type checker built
// into GraphLume proves it.
func GradedLanguages(plan Plan) []string {
	proven := map[Language]bool{}
	graded := map[Language]bool{}
	for _, s := range plan.Steps {
		l := s.Project.Language
		if l == LangGo {
			continue
		}
		if !s.Blocked && !s.NeedsProvision {
			proven[l] = true
		} else {
			graded[l] = true
		}
	}
	for _, l := range plan.Unplanned() {
		graded[l.Language] = true
	}
	var out []string
	for l := range graded {
		if !proven[l] {
			out = append(out, LanguageLabel(l))
		}
	}
	sort.Strings(out)
	return out
}

func hasGoModDependencies(modFile string) bool {
	raw, ok := readLimited(modFile, maxCargoManifest)
	if !ok {
		return false
	}
	return bytes.Contains(raw, []byte("require"))
}

// goModDownloadItems offers `go mod download` so go/types reads real
// dependencies. A module whose go.mod asks for a newer Go than the installed one
// cannot be fetched with the installed Go: `go mod download` there either
// downloads that Go, unannounced, or (GOTOOLCHAIN=local) fails. Those modules
// get their own offer that names the Go it downloads, and runs with GOTOOLCHAIN
// set to it; the rest get the plain offer. A user who set GOTOOLCHAIN=local has
// refused such downloads, and is told what to install instead.
func goModDownloadItems(repoRoot string, projectDirs []string, tc Toolchain, gotoolchain string) []SetupItem {
	installed, known := installedGo(tc)
	var plain, newer []string
	var want goVersion
	for _, pd := range projectDirs {
		v, ok := goModRelease(filepath.Join(repoRoot, filepath.FromSlash(pd)))
		if known && ok && v.newer(installed) {
			newer = append(newer, pd)
			if v.newer(want) {
				want = v
			}
			continue
		}
		plain = append(plain, pd)
	}
	var out []SetupItem
	if len(plain) > 0 {
		out = append(out, goModDownloadItem(repoRoot, plain))
	}
	if len(newer) == 0 {
		return out
	}
	it := goModDownloadItem(repoRoot, newer)
	it.Key = "fetch:go-mod-download:" + want.toolchain()
	modules := "this module's go.mod asks"
	if len(newer) > 1 {
		modules = fmt.Sprintf("these %d modules' go.mod files ask", len(newer))
	}
	it.Missing = fmt.Sprintf("Go %s: %s for it, and your Go is %s", want.String()[2:], modules, installed.String())
	it.Download = fmt.Sprintf("Go %s (an official Go release, checksum-verified, about 70 MB), then the dependencies in go.mod", want.String()[2:])
	it.Size = "about 70 MB, plus the declared modules"
	it.Notes = []string{
		fmt.Sprintf("The go command keeps that Go in its module cache; your installed %s is not changed.", installed.String()),
		fmt.Sprintf("To use your own instead, install Go %s (https://go.dev/dl/) and run graphlume init --all again.", want.String()[2:]),
	}
	if isGoToolchainCached(want.toolchain()) {
		it.Notes = append(it.Notes, fmt.Sprintf("Go %s was detected in your local Go module cache and will be reused directly.", want.String()[2:]))
	}
	it.Manual = "GOTOOLCHAIN=" + want.toolchain() + " go mod download"
	if strings.TrimSpace(gotoolchain) == "local" {
		// The user refused toolchain downloads: no question, only the advice.
		it.Question = ""
		it.Notes = []string{fmt.Sprintf("GOTOOLCHAIN=local is set, so the go command will not download Go %s. Install it (https://go.dev/dl/), or unset GOTOOLCHAIN, and run graphlume init --all again.", want.String()[2:])}
		return append(out, it)
	}
	it.Question = fmt.Sprintf("Let the go command download Go %s and fetch the dependencies?", want.String()[2:])
	if len(newer) > 1 {
		it.Question = fmt.Sprintf("Let the go command download Go %s and fetch the dependencies of %d modules?", want.String()[2:], len(newer))
	}
	it.Env = []string{"GOTOOLCHAIN=" + want.toolchain()}
	return append(out, it)
}

// goModCacheDir is the go command's module cache: GOMODCACHE, else
// GOPATH/pkg/mod, else ~/go/pkg/mod. Empty when none can be named.
func goModCacheDir() string {
	if v := os.Getenv("GOMODCACHE"); v != "" {
		return v
	}
	if gp := os.Getenv("GOPATH"); gp != "" {
		return filepath.Join(filepath.SplitList(gp)[0], "pkg", "mod")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "go", "pkg", "mod")
	}
	return ""
}

// goModRequires lists the module@version pairs a go.mod requires, in the
// single-line and block forms. It reads only what it needs and is not a
// go.mod parser: a line it does not understand is left out.
func goModRequires(raw []byte) [][2]string {
	var out [][2]string
	inBlock := false
	for _, line := range strings.Split(string(raw), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		switch {
		case inBlock && len(f) == 1 && f[0] == ")":
			inBlock = false
		case inBlock && len(f) == 2:
			out = append(out, [2]string{f[0], f[1]})
		case len(f) == 2 && f[0] == "require" && f[1] == "(":
			inBlock = true
		case len(f) == 3 && f[0] == "require":
			out = append(out, [2]string{f[1], f[2]})
		}
	}
	return out
}

// escapeModulePath is the module cache's case encoding: each upper-case
// letter becomes "!" and its lower-case form.
func escapeModulePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// goModDepsCached reports whether every module modFile requires is already
// in the module cache, extracted or as its downloaded zip, so `go mod
// download` has nothing to fetch.
func goModDepsCached(modFile string) bool {
	raw, ok := readLimited(modFile, maxCargoManifest)
	if !ok {
		return false
	}
	reqs := goModRequires(raw)
	cache := goModCacheDir()
	if len(reqs) == 0 || cache == "" {
		return false
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	fsys := root.FS()
	for _, r := range reqs {
		mod, ver := escapeModulePath(r[0]), escapeModulePath(r[1])
		if !fs.ValidPath(mod) || strings.Contains(ver, "/") {
			return false
		}
		if fi, err := fs.Stat(fsys, mod+"@"+ver); err == nil && fi.IsDir() {
			continue
		}
		if _, err := fs.Stat(fsys, path.Join("cache", "download", mod, "@v", ver+".zip")); err == nil {
			continue
		}
		return false
	}
	return true
}

// isGoToolchainCached reports whether the requested Go toolchain version (e.g. "go1.26.5")
// is already present in the local Go module cache.
func isGoToolchainCached(tc string) bool {
	if tc == "" {
		return false
	}
	modCache := goModCacheDir()
	if modCache == "" {
		return false
	}
	// The cache comes from the environment, so every look inside it goes
	// through a root opened on it: a match cannot lead out of the cache.
	root, err := os.OpenRoot(modCache)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	cache := root.FS()
	matches, err := fs.Glob(cache, "golang.org/toolchain@*"+tc+"*")
	if err != nil || len(matches) == 0 {
		return false
	}
	exe := "go"
	if runtime.GOOS == "windows" {
		exe = "go.exe"
	}
	for _, m := range matches {
		if fi, err := fs.Stat(cache, path.Join(m, "bin", exe)); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

func goModDownloadItem(repoRoot string, projectDirs []string) SetupItem {
	var dirs []string
	for _, pd := range projectDirs {
		dirs = append(dirs, filepath.Join(repoRoot, filepath.FromSlash(pd)))
	}
	firstDir := repoRoot
	if len(dirs) > 0 {
		firstDir = dirs[0]
	}
	question := "Run `go mod download` to fetch module dependencies now?"
	if len(dirs) > 1 {
		question = fmt.Sprintf("Run `go mod download` across %d Go modules to fetch dependencies now?", len(dirs))
	}
	key := "fetch:go-mod-download"
	if len(projectDirs) == 1 {
		key += ":" + projectDirs[0]
	}
	return SetupItem{
		Key:        key,
		Kind:       SetupFetch,
		Language:   "Go",
		Question:   question,
		Missing:    "Go module dependencies (empty or incomplete module cache)",
		Download:   "dependencies declared in go.mod",
		Source:     "Go module proxy (proxy.golang.org), checked against go.sum",
		Size:       "depends on declared modules",
		Commands:   [][]string{{"go", "mod", "download"}},
		Dir:        firstDir,
		Dirs:       dirs,
		Manual:     "go mod download",
		Notes:      []string{"Fetches module dependencies without running repository code, so go/types can check packages with full fidelity instead of stubbed imports."},
		DefaultYes: true,
	}
}

// withGoToolchainNote says, in the offer itself, when installing scip-go makes
// the go command download a newer Go first: the pinned build is made with the
// release GraphLume was built with, and an older installed Go fetches it.
func withGoToolchainNote(it SetupItem, tc Toolchain) SetupItem {
	self, ok := parseGoVersion(runtime.Version())
	if !ok {
		return it
	}
	installed, ok := installedGo(tc)
	if !ok || !self.newer(installed) {
		return it
	}
	it.Download += ", built with " + self.String() + ": your " + installed.String() +
		" first downloads " + self.String() + " (an official Go release, checksum-verified, about 70 MB)"
	return it
}

// toolLabel is a tool as people name it.
func toolLabel(t Tool) string {
	switch t {
	case ToolJava:
		return "a JDK (java)"
	case ToolMaven:
		return "Maven (mvn)"
	case ToolGradle:
		return "Gradle"
	case ToolBazel:
		return "Bazel"
	}
	return string(t)
}
