package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/errs"
	"github.com/sutrakam/graphlume/internal/janitor"
	"github.com/sutrakam/graphlume/internal/security"
)

// Indexer names a compiler-backed SCIP indexer.
type Indexer string

const (
	SCIPGo         Indexer = "scip-go"
	SCIPTypeScript Indexer = "scip-typescript"
	SCIPPython     Indexer = "scip-python"
	SCIPJava       Indexer = "scip-java"
	SCIPClang      Indexer = "scip-clang"
	// SCIPRustAnalyzer is `rust-analyzer scip`: the indexer is a subcommand of
	// the language server, so the binary is rust-analyzer.
	SCIPRustAnalyzer Indexer = "rust-analyzer"
	SCIPDotnet       Indexer = "scip-dotnet"
	SCIPRuby         Indexer = "scip-ruby"
	Svelte2TSX       Indexer = "svelte2tsx"
)

// Channel is how an indexer is obtained.
type Channel string

const (
	// ChannelGoInstall builds from source with `go install`. Integrity comes
	// from the Go module checksum database, a public transparency log: `go
	// install module@version` refuses to proceed if the module bytes do not
	// match the logged hash. goEnv exists to make sure none of the environment
	// variables that disable that check are in effect.
	ChannelGoInstall Channel = "go-install"

	// ChannelNPM installs a published npm package globally. npm verifies the
	// registry's own integrity hash, which only proves the registry served what
	// it recorded — it is trust-on-first-use against the registry itself. So
	// this channel additionally packs the tarball first and compares its SHA256
	// against a digest pinned in this file before anything is installed.
	//
	// Only the package's own tarball and its pinned peers' tarballs are
	// checked that way. Their dependencies are not: npm resolves each one
	// from the registry by the semver range in package.json at install time,
	// with no lockfile and no digest of ours. --ignore-scripts stops npm's
	// install-time lifecycle scripts and nothing else.
	ChannelNPM Channel = "npm"

	// ChannelDocker pulls an image BY DIGEST. Pulling by digest is the
	// verification: the daemon refuses content whose manifest does not hash to
	// the requested value, so a compromised tag cannot substitute an image.
	ChannelDocker Channel = "docker"

	// ChannelUser is an indexer GraphLume never installs: it runs the one the
	// user put on PATH and says how to get it when it is absent. It is used
	// where no exact version AND digest could be recorded from a source that
	// was readable offline, and inventing either would be worse than saying
	// so. See userPins.
	ChannelUser Channel = "user"

	// ChannelStandaloneRelease fetches a standalone pre-compiled binary release,
	// verifies its SHA-256 digest against ReleaseSHA256, and installs it into
	// ~/.graphlume/bin.
	ChannelStandaloneRelease Channel = "standalone-release"

	// ChannelNuGetTool installs a .NET tool package. The package file is
	// fetched from ReleaseURL and checked against ReleaseSHA256 before
	// anything in it is run; `dotnet tool install` is then given that one
	// verified file as its only source and an explicit --version, and puts the
	// tool into ~/.graphlume/dotnet, a directory GraphLume owns, rather than
	// into the user's global tools.
	ChannelNuGetTool Channel = "nuget-tool"
)

// RunnerNative and RunnerDocker are config.Config.IndexerRunner's two values.
const (
	RunnerNative = "native"
	RunnerDocker = "docker"
)

// Pin is the pinned identity of one indexer release.
//
// Pins are compile-time constants. There is no code path that reads a version
// or a URL from anywhere else — not from a repository, not from the network,
// not from user config. `latest` does not appear in this package, because
// "install whatever is newest" means "execute whatever was published five
// minutes ago", and a supply-chain compromise of any of these packages would
// otherwise reach every GraphLume user within the hour.
type Pin struct {
	Indexer  Indexer
	Language Language
	Version  string

	// Binary is the executable name once installed.
	Binary string

	// VersionArgs asks the installed binary what it is, for the "already on
	// PATH" path where the version is recorded rather than assumed.
	VersionArgs []string

	Channel Channel

	// Module is the `go install` target, without the version.
	Module string

	// NPMPackage is the registry package name, without the version.
	NPMPackage string

	// TarballSHA256 is the hex SHA256 of the published npm tarball for exactly
	// this version. Empty means "not recorded", and provisioning REFUSES rather
	// than installing a package whose own tarball is unverified. See
	// ErrNoRecordedDigest. It covers that tarball only: the package's
	// dependencies are fetched by semver range and are not digest-checked
	// (see ChannelNPM).
	TarballSHA256 string

	// Peers are npm peer dependencies installed with the package from their
	// own verified tarballs (npm is told not to fetch peers itself), for a
	// package whose output depends on its peers' versions.
	Peers []NPMPeer `json:",omitempty"`

	// Library marks an npm package that is a library, not a command: it
	// installs no executable, so it is found by its package directory, in
	// its toolchain directory (ToolchainDir), or in GraphLume's npm prefix
	// (NPMModuleDir) for a 1.0 install, and its version is read from that
	// directory's package.json. Binary and VersionArgs are empty.
	Library bool `json:",omitempty"`

	// Image and ImageDigest identify a container image. ImageDigest is the
	// "sha256:..." manifest digest and, as with TarballSHA256, an empty value
	// refuses the pull.
	Image       string
	ImageDigest string

	// MaxLanguageRelease is the highest language level this pinned indexer can
	// compile, or 0 when the question does not apply.
	//
	// It exists because "ready" was a lie. The Java pin reported ready against a
	// Java 25 project, ran the repository's Maven build for seven minutes, and
	// failed with `error: release version 25 not supported` -- the image ships
	// JDK 17. Nothing about that needed a build to discover: the project
	// declares its release in pom.xml and the image's JDK is a property of the
	// digest we pinned. Comparing two numbers is cheaper than a build, and it
	// is the difference between a tool that reports a mismatch and one that
	// makes the user find it.
	MaxLanguageRelease int

	// DockerEntry is the argv prefix inside the image, before this package's
	// own arguments. Kept as data because it is the thing most likely to change
	// when the image is rebuilt. For the npm-channel indexers the image is
	// plain Node and this is the entry point of NPMPackage at Version, which
	// a container that does not see the repository installs once
	// (dockerNodeCommand).
	DockerEntry []string

	// ReleaseURL and ReleaseSHA256 locate and verify a standalone single-binary
	// release, or (ChannelNuGetTool) a .NET tool's package file.
	ReleaseURL    string
	ReleaseSHA256 string
	// ReleaseArchive is how ReleaseURL packs the binary: ArchiveNone for the
	// executable itself, else gz, tar.gz or zip. ReleaseSHA256 is then the
	// archive's digest, checked before anything in it is read.
	ReleaseArchive ReleaseArchive `json:",omitempty"`
	// ReleaseEntry is the archive member that is the binary (tar.gz, zip).
	// Its base name is the installed file's name.
	ReleaseEntry string `json:",omitempty"`

	// NuGetPackage is the package id of a .NET tool (ChannelNuGetTool).
	NuGetPackage string

	// InstallHint is the tool's own install instruction, shown where
	// GraphLume cannot or will not install it. Compile-time text only.
	InstallHint string
}

// NPMPeer is a peer dependency pinned to an exact version and the SHA-256 of
// its published tarball.
type NPMPeer struct {
	Package, Version, TarballSHA256 string
}

// pins is the pin table.
//
// Bumping a version here is a security decision, not a chore: it authorises
// every GraphLume user to download and execute new third-party code. A bump must
// change the digest in the same commit, and the digest must be obtained from the
// artifact itself rather than from whatever the release notes claim.
//
// HONEST NOTE ON THE DIGESTS. The npm and container digests below are
// deliberately empty. This package was written without network access, so any
// value here would be invented, and an invented digest is worse than none: it
// fails at install time with "checksum mismatch", which reads like a compromise
// and trains whoever hits it to paste in whatever hash they observed — which is
// exactly the habit that makes pinning worthless. Empty means Provisioner
// refuses to install through that channel, which is the fail-closed behaviour;
// see TestProvisionRefusesWithoutRecordedDigest. Users who already have these
// tools on PATH are unaffected, since a preexisting binary is used as-is.
var fixedPins = []Pin{
	{
		Indexer:     SCIPGo,
		Language:    LangGo,
		Version:     "v0.2.10",
		Binary:      "scip-go",
		VersionArgs: []string{"--version"},
		Channel:     ChannelGoInstall,
		Module:      "github.com/scip-code/scip-go/cmd/scip-go",
	},
	{
		Indexer:       SCIPTypeScript,
		Language:      LangTypeScript,
		Version:       "0.3.14",
		Binary:        "scip-typescript",
		VersionArgs:   []string{"--version"},
		Channel:       ChannelNPM,
		NPMPackage:    "@sourcegraph/scip-typescript",
		TarballSHA256: "92a88678bcc021e7ff2afd0ab2684c1094344796840e582578aa4595020cc3f5",
		// scip-typescript declares typescript ^5.6.2 as a dependency, so the
		// compiler it analyses with was whatever npm resolved that day.
		// typescript 5.9.3 (published 2025-09-30, the tarball svelte2tsx
		// already pins) is installed beside it, and npmInstall removes the
		// copy npm nests under the package so Node loads this one.
		Peers: []NPMPeer{
			{Package: "typescript", Version: "5.9.3", TarballSHA256: "10e108c9cf7d5f2879053dff18515fb405abf2ccef63eaaf017d9c571687a1d3"},
		},
		Image:       "node",
		ImageDigest: "sha256:e13726ca604184d7a91fcacab1fc09eefd642dc28e79ac34e85540dd93b78cfb",
		DockerEntry: []string{"scip-typescript"},
	},
	{
		Indexer:       SCIPPython,
		Language:      LangPython,
		Version:       "0.6.8",
		Binary:        "scip-python",
		VersionArgs:   []string{"--version"},
		Channel:       ChannelNPM,
		NPMPackage:    "@sourcegraph/scip-python",
		TarballSHA256: "2fbf424f75d83bcc2815d37e3fba55272a1456f957c60a3fdbeaa93fcb015653",
		Image:         "node",
		ImageDigest:   "sha256:e13726ca604184d7a91fcacab1fc09eefd642dc28e79ac34e85540dd93b78cfb",
		DockerEntry:   []string{"scip-python"},
	},
	{
		// scip-dotnet is a .NET tool: a NuGet package that `dotnet tool install`
		// unpacks. The package is fetched by GraphLume and its SHA-256 compared
		// with the one recorded here before dotnet sees it; dotnet is then
		// pointed at that single file (--source) with this exact --version, so
		// nothing else is resolved and nothing newer can be substituted.
		//
		// The package targets .NET 10 (its runtimeconfig names
		// Microsoft.NETCore.App 10.0.0), so the .NET 10 SDK or runtime has to be
		// present. Indexing a C# project loads it through MSBuild, which runs the
		// repository's own targets, and restores its packages over the network:
		// see Options.AllowRepoBuild.
		Indexer:       SCIPDotnet,
		Language:      LangCSharp,
		Version:       "0.2.16",
		Binary:        "scip-dotnet",
		VersionArgs:   []string{"--version"},
		Channel:       ChannelNuGetTool,
		NuGetPackage:  "scip-dotnet",
		ReleaseURL:    "https://api.nuget.org/v3-flatcontainer/scip-dotnet/0.2.16/scip-dotnet.0.2.16.nupkg",
		ReleaseSHA256: "70255008a2f3054701bafb551b51c3af0c1e0ac7624e63ec2e852b3f72e5df58",
		InstallHint:   "install the .NET SDK first (" + dotnetSDKHint + "), then run `graphlume indexers install`",
	},
	{
		// scip-java drives the project's own Maven or Gradle build with a
		// compiler plugin that records what javac resolved. Two ways to run
		// it, both pinned:
		//
		// Natively, the release launcher: one file, a POSIX sh preamble that
		// execs `$JAVA_HOME/bin/java -jar` on itself, followed by the jar.
		// It runs on the host JDK and the host's Maven or Gradle (found off
		// PATH too, jvmtools.go), so the Java release ceiling is the
		// project's own JDK. Verified 2026-11-25: downloaded from
		// github.com/scip-code/scip-java/releases/tag/v0.14.1, 84,819,140
		// bytes; SHA-256 matches the release's .sha256 file and the GitHub
		// API digest. The build is the repository's code, so a native run
		// needs the user's yes for this repository (accuracy.indexers.
		// repo_builds, or --allow-repo-build).
		//
		// In a container, the image: an OCI index for linux/amd64 and
		// linux/arm64 (the 0.12.2 image was amd64 only and ran under
		// emulation on Apple silicon, at 2.7 GB). Verified 2026-11-25 from
		// registry-1.docker.io: index digest below; the config of both
		// platform images reads JAVA_VERSION=jdk-25.0.5+8 and PATH carries
		// /opt/maven/bin and /opt/gradle/bin; history copies
		// scip-java-docker-script.sh to /usr/bin/scip-java. Nothing was run.
		Indexer:       SCIPJava,
		Language:      LangJava,
		Version:       "0.14.1",
		Binary:        "scip-java",
		VersionArgs:   []string{"--version"},
		Channel:       ChannelStandaloneRelease,
		ReleaseURL:    "https://github.com/scip-code/scip-java/releases/download/v0.14.1/scip-java-v0.14.1",
		ReleaseSHA256: "06be799e2d9914e142ede285bb21c0f077e9ea84b6a835c90893c2fb048eeb53",
		Image:         "sourcegraph/scip-java",
		ImageDigest:   "sha256:73da20ce90986c63cd79627de6c3216012d7b0fcbd3eb881cba349dda8fd8c51",
		DockerEntry:   []string{"scip-java"},
		InstallHint:   "graphlume indexers install (downloads the pinned scip-java release; it runs on your JDK)",
		// The JDK in the image. Applies to the container only: natively the
		// project builds with the host JDK it was written for.
		MaxLanguageRelease: 25,
	},
	{
		// svelte2tsx is the Svelte language tools' converter from a .svelte
		// component to TypeScript, with a source map back to the component.
		// It is a library with no command: GraphLume runs it with node through
		// a script of its own (internal/pipeline/svelte2tsx.cjs). Its closure,
		// the svelte compiler it parses with, typescript and their
		// dependencies, is pinned by SHA-512 in npmManifests.
		Indexer:       Svelte2TSX,
		Language:      "svelte",
		Version:       "0.7.63",
		Library:       true,
		Channel:       ChannelNPM,
		NPMPackage:    "svelte2tsx",
		TarballSHA256: "f7232c6bbd19be3fc1cbc16f6e1e0c0ab228edfc21e5b2c9e66dcfa63a479e79",
		// A pin is a release that had been public for at least 14 days when
		// it was pinned, so a supply-chain problem has had time to surface:
		// svelte 5.57.3 was published 2026-10-26, typescript 5.9.3 2025-09-30.
		InstallHint: "graphlume init --indexers (offered for a TypeScript project with a svelte.config file)",
	},
}

// dotnetSDKHint says where the .NET SDK comes from. scip-dotnet is a .NET tool,
// so without the SDK its own install line fails with "dotnet: command not found".
const dotnetSDKHint = "https://dotnet.microsoft.com/download, or on macOS `brew install --cask dotnet-sdk`"

// UserInstalled returns the indexers GraphLume runs but does not install.
func UserInstalled() []Pin { return append([]Pin(nil), userPins...) }

// Pins returns the pin table, sorted by indexer name.
// Pin provenance, verified. Each digest below was fetched and
// checked, not copied from documentation:
//
//	scip-go          v0.2.10  MODULE PATH MOVED (v0.2.7 onward): github.com/sourcegraph/scip-go
//	                          now declares itself as github.com/scip-code/scip-go,
//	                          so the old path fails with "module declares its
//	                          path as". Confirmed present in the module proxy's version
//	                          list (proxy.golang.org/.../@v/list). `go install`
//	                          verifies against the checksum database itself, so
//	                          no separate digest is recorded.
//	scip-typescript  0.3.14   SHA256 of the published npm tarball. Cross-checked
//	                          against the registry's own sha512 integrity field,
//	                          which matched — independent confirmation the
//	                          artifact was not substituted in transit.
//	scip-python      0.6.8    same method, same cross-check (2026-11-26: SHA-512
//	                          and SHA-1 matched the registry's dist fields).
//	scip-java        0.14.1   release SHA-256 (native) and OCI index digest from
//	                          registry-1.docker.io (container); see the pin.
//	                          NOTE: this repository's tags carry NO "v" prefix,
//	                          and 0.10.5 was never published at all (0.10.4 is
//	                          the highest 0.10.x). A pin of "v0.10.5"
//	                          would fail with "manifest unknown".
//	scip-clang       0.4.1    release SHA-256 per platform (releasepins.go),
//	scip-ruby        0.5.1    read from the GitHub API digest and confirmed
//	rust-analyzer    2026-11-16  by one download each; rust-analyzer's digest
//	                          is the .gz/.zip archive's, checked before unpacking.
//
// scip-java was held at 0.12.2 while every newer image still shipped JDK 17:
// a bump is authorisation for every GraphLume user to execute new third-party
// code, and there was nothing to weigh against that. 0.14.1 changed both
// facts: its image carries JDK 25 for amd64 and arm64, and its release ships a
// launcher that runs on the host JDK with no container. It was bumped on the
// owner's decision, with the verification recorded on the pin.
//
// To refresh:
//
//	npm:    curl -s https://registry.npmjs.org/<pkg>/<ver> | jq -r .dist.tarball
//	        then shasum -a 256 on the downloaded tarball
//	docker: curl -sI -H "Authorization: Bearer $TOKEN" \
//	          -H "Accept: application/vnd.oci.image.index.v1+json" \
//	          https://registry-1.docker.io/v2/<repo>/manifests/<tag> \
//	        and read docker-content-digest
//
// An empty digest means "not recorded", and provisioning REFUSES rather than
// installing something unverified. Failing closed is the correct default: a
// silently unverified indexer is a supply-chain hole, and inventing a digest
// to make the code look finished would be worse than leaving it empty.
func Pins() []Pin {
	out := append([]Pin(nil), pins...)
	sort.Slice(out, func(i, j int) bool { return out[i].Indexer < out[j].Indexer })
	return out
}

// PinFor returns the pin for a language.
func PinFor(l Language) (Pin, bool) {
	for _, p := range pins {
		if p.Language == l {
			return p, true
		}
	}
	for _, p := range userPins {
		if p.Language == l {
			return p, true
		}
	}
	return Pin{}, false
}

// Ref renders the pinned artifact reference for humans and for the prompt.
// An npm pin with peers names them too, since one yes installs all of them.
// It is display text, never an install argument or a file name.
func (p Pin) Ref() string {
	switch p.Channel {
	case ChannelGoInstall:
		return p.Module + "@" + p.Version
	case ChannelNPM:
		ref := p.NPMPackage + "@" + p.Version
		if pp := p.peerPackages(); len(pp) > 0 {
			peers := make([]string, len(pp))
			for i, peer := range pp {
				peers[i] = peer.Package + "@" + peer.Version
			}
			ref += " (with " + strings.Join(peers, ", ") + ")"
		}
		return ref
	case ChannelDocker:
		if p.ImageDigest != "" {
			return p.Image + "@" + p.ImageDigest
		}
		return p.Image + ":" + p.Version
	case ChannelUser:
		return p.Binary + " (user-installed)"
	case ChannelStandaloneRelease:
		return p.Binary + "@" + p.Version + " (standalone release)"
	case ChannelNuGetTool:
		return p.NuGetPackage + "@" + p.Version + " (NuGet)"
	}
	return string(p.Indexer) + "@" + p.Version
}

// Errors from provisioning. Each is a sentinel because a caller genuinely
// branches on it: the CLI prints different advice for "you said never", "I
// cannot ask you" and "the bytes were wrong", and the last of those deserves to
// look nothing like a normal failure.
var (
	// ErrProvisionNotPermitted means accuracy.indexers.provision is `never`.
	ErrProvisionNotPermitted = errors.New("indexer: provisioning is disabled by accuracy.indexers.provision=never")

	// ErrProvisionDeclined means the user was asked and said no.
	ErrProvisionDeclined = errors.New("indexer: provisioning declined")

	// ErrProvisionNeedsConsent means provisioning was required, the policy is
	// `prompt`, and there is nobody to prompt.
	//
	// This is the non-interactive case, and defaulting it to "yes" is exactly
	// the mistake that would make a CI job download and execute third-party
	// binaries without anyone deciding to. The caller has to pass
	// Options.AssumeYes — one explicit flag, at one call site.
	ErrProvisionNeedsConsent = errors.New("indexer: provisioning needs confirmation and the session is not interactive")

	// ErrNoRecordedDigest means the pin has no digest for this channel, so
	// there is nothing to verify against. Refusing is the point.
	ErrNoRecordedDigest = errors.New("indexer: no pinned digest recorded for this artifact; refusing to install it unverified")

	// ErrChecksumMismatch means the artifact is not what was pinned. Treated as
	// unrecoverable rather than retryable on purpose: the plausible causes are
	// a compromised registry, a hijacked package name or a stale pin, and none
	// of them is fixed by downloading it again.
	ErrChecksumMismatch = errors.New("indexer: artifact does not match its pinned digest")
)

// ProvisionRequest is what the user is asked to approve.
//
// Every field is derived from the compile-time pin table, so the sentence shown
// to a user cannot be influenced by the repository being indexed. A prompt whose
// text an attacker can write is not a security control.
type ProvisionRequest struct {
	Indexer  Indexer
	Language Language
	Version  string
	Channel  Channel

	// Ref is the exact artifact, e.g. "@sourcegraph/scip-typescript@0.3.14".
	Ref string

	// Mutates says whether the host is changed. False under the docker runner,
	// where the install lands in the image store and nothing else.
	Mutates bool
}

// String renders the question.
func (r ProvisionRequest) String() string {
	where := "on this machine"
	if !r.Mutates {
		where = "into the local container image store"
	}
	return fmt.Sprintf("install %s (%s) %s to index %s with compiler accuracy",
		r.Indexer, r.Ref, where, r.Language)
}

// PromptFunc asks the user to approve one install. Returning false is a normal
// answer, not an error; an error means the question could not be asked.
type PromptFunc func(context.Context, ProvisionRequest) (bool, error)

// Installed is a usable indexer.
type Installed struct {
	Indexer Indexer
	Version string

	// Path is the absolute path to the executable, empty for ChannelDocker.
	Path string

	// Image is "repo@sha256:..." for ChannelDocker, empty otherwise.
	Image string

	// Preexisting means it was already on PATH (or already in the image store)
	// and nothing was downloaded. The version recorded is then what the tool
	// reports about itself, not what the pin says — those can differ, and
	// claiming the pinned version for a binary we did not install would be a
	// provenance lie.
	Preexisting bool

	// Shipped means the copy found is the full edition's own, in the
	// toolchains folder beside the binary, not one the user put on PATH.
	Shipped bool

	// ProbeTimedOut means the version probe (or, for an image, `docker image
	// inspect`) did not answer within probeTimeout. The tool was found; what
	// it is, or whether it can run, is unknown. It is said as a timeout, never
	// as "not installed" and never as an empty version.
	ProbeTimedOut bool
}

// Provisioner installs pinned indexers, subject to policy.
type Provisioner struct {
	// NPMInstall is config accuracy.indexers.npm_install: "", "npm",
	// "native" or "npm-ci". Empty means native.
	NPMInstall string
	// ManagedNode is config accuracy.indexers.managed_node.
	ManagedNode bool
	Runner      Runner
	Policy      config.ProvisionPolicy
	Prompt      PromptFunc
	Audit       AuditSink
	Timeout     time.Duration

	// AssumeYes is the caller's explicit opt-in for a non-interactive session.
	// It is a flag the human typed, never a default and never inferred from a
	// TTY check.
	AssumeYes bool

	// Runner selection: under RunnerDocker nothing is installed on the host.
	// Containers names languages whose indexer runs in a container whatever
	// RunnerKind says (accuracy.indexers.containers).
	RunnerKind string
	Containers map[Language]bool

	// InstalledGo is the release of the go command on PATH, empty when
	// unknown, and Log receives the notice that names a Go release before
	// `go install` downloads it. Nil discards it.
	InstalledGo string
	Log         *slog.Logger

	// Restrictions are the machine's tighten-only limits: under
	// allow_network_downloads: false nothing is installed, on any channel,
	// whatever Policy and AssumeYes say.
	Restrictions security.Restrictions

	// Platform is the pack platform installs are laid out for
	// ("linux/arm64"). Empty means this machine; only StageToolchains sets
	// it, to build a full edition for another platform.
	Platform string
}

// Available reports whether the indexer can already be used, without installing
// anything and without asking anyone.
//
// This is what makes `Plan` free of side effects and what implements "if a tool
// is already on PATH, use it and record the version rather than installing".
func (p *Provisioner) Available(ctx context.Context, pin Pin) (Installed, bool) {
	if pin.Library {
		return libraryAvailable(pin)
	}
	if p.kindFor(pin.Language) == RunnerDocker && (pin.Channel == ChannelDocker || pin.Image != "") {
		return p.dockerAvailable(ctx, pin)
	}
	// Under the native runner a container-channel indexer can still be USED if
	// the user installed it themselves — scip-java from coursier is the case —
	// even though this package will not install it that way. Found is found.
	pathTo, err := p.Runner.LookPath(pin.Binary)
	if err != nil {
		return Installed{}, false
	}
	if pin.Indexer == SCIPRustAnalyzer {
		// rustup's own first: it matches the toolchain's proc-macro ABI.
		// Otherwise the one on PATH, as for every tool; the pinned release
		// GraphLume installed is only used when that cannot run, below.
		if real, ok := rustupWhich(ctx, p.Runner, p.Audit); ok {
			pathTo = real
		}
	}
	inst := Installed{Indexer: pin.Indexer, Path: pathTo, Preexisting: true, Shipped: isShipped(pathTo)}
	if len(pin.VersionArgs) > 0 {
		res, runErr := p.probeVersion(ctx, pin, pathTo)
		failed := (runErr != nil || res.ExitCode != 0) && !probeTimedOut(res, runErr)
		if pin.Indexer == SCIPRustAnalyzer && failed {
			// What is on PATH cannot report its version: a rustup proxy
			// without the component, typically. The pinned release, if
			// GraphLume installed it, stands in.
			if own, ok := pinnedBinary(pin); ok && own != pathTo {
				inst.Path, inst.Shipped = own, isShipped(own)
				res, runErr = p.probeVersion(ctx, pin, own)
			}
		}
		switch {
		case runErr == nil && res.ExitCode == 0:
			inst.Version = firstLine(string(res.Stdout))
			if inst.Version == "" {
				inst.Version = firstLine(string(res.Stderr))
			}
		case probeTimedOut(res, runErr):
			// Slow is not absent: a loaded machine misses the deadline, and
			// reading that as "not installed" sent people to install a tool
			// they have. rust-analyzer stays unusable, since a slow binary
			// cannot be told from a proxy without the component, but the
			// caller is told why.
			inst.ProbeTimedOut = true
			if pin.Indexer == SCIPRustAnalyzer {
				return inst, false
			}
		default:
			// A binary that cannot report its version is not something to
			// run: a script whose interpreter is gone, a broken install, or
			// the `rust-analyzer` proxy rustup puts on PATH whether or not
			// the component is installed. Reporting it ready sent a run to
			// fail; not available lets setup and Ensure offer the pin.
			return Installed{}, false
		}
	}
	return inst, true
}

// probeVersion runs pin's version probe on path and audits it.
func (p *Provisioner) probeVersion(ctx context.Context, pin Pin, path string) (Result, error) {
	res, runErr := p.Runner.Run(ctx, probeCommand(path, pin.VersionArgs))
	recordErr(p.Audit, ActionProbe, AuditRecord{
		Indexer: pin.Indexer, Language: pin.Language, Result: res,
	}, runErr)
	return res, runErr
}

func (p *Provisioner) dockerAvailable(ctx context.Context, pin Pin) (Installed, bool) {
	if pin.ImageDigest == "" {
		return Installed{}, false
	}
	docker, err := p.Runner.LookPath(string(ToolDocker))
	if err != nil {
		return Installed{}, false
	}
	ref := pin.Image + "@" + pin.ImageDigest
	res, runErr := p.Runner.Run(ctx, Command{
		Path: docker, Args: []string{"image", "inspect", ref}, Timeout: probeTimeout,
	})
	recordErr(p.Audit, ActionProbe, AuditRecord{
		Indexer: pin.Indexer, Language: pin.Language, Tool: ToolDocker, Result: res,
	}, runErr)
	if probeTimedOut(res, runErr) {
		// The daemon did not answer in time, so whether the image is here is
		// unknown: not usable now, and said as a timeout rather than absence.
		return Installed{Indexer: pin.Indexer, Image: ref, ProbeTimedOut: true}, false
	}
	if runErr != nil || res.ExitCode != 0 {
		return Installed{}, false
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Image: ref, Preexisting: true}, true
}

// Ensure makes the indexer usable, installing it if policy allows.
//
// The order is deliberate and each step is a gate:
//
//  1. Already available? Use it. Nothing is downloaded and nobody is asked.
//  2. Policy `never`, GRAPHLUME_OFFLINE set, or a restriction forbidding
//     downloads? Refuse.
//  3. Is there a digest to verify against? No digest, no install.
//  4. Ask, unless the policy is `auto` (which is itself an explicit opt-in
//     written into the user's own config file) or the caller passed AssumeYes.
//  5. Fetch, verify, install.
//
// Step 3 sits before step 4 so a user is never asked to approve an install that
// was going to be refused anyway.
func (p *Provisioner) Ensure(ctx context.Context, pin Pin) (Installed, error) {
	if inst, ok := p.Available(ctx, pin); ok {
		return inst, nil
	}

	if p.Policy == config.ProvisionNever {
		return Installed{}, errs.Wrap(errs.KindInvalid, "indexer.Ensure",
			fmt.Errorf("%w: %s is not installed", ErrProvisionNotPermitted, pin.Ref())).
			WithField("indexer", string(pin.Indexer)).
			WithField("language", string(pin.Language))
	}

	// GRAPHLUME_OFFLINE forbids every channel, including the ones a tool
	// (go, npm, docker, dotnet) would fetch for us, and is checked before
	// anyone is asked: there is no point approving a download that cannot
	// happen.
	if download.Offline() {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("%w: %s is not installed and will not be fetched; install it yourself or unset %s",
				download.ErrOffline, pin.Ref(), download.OfflineEnv)).
			WithField("indexer", string(pin.Indexer))
	}

	if by := p.Restrictions.DownloadsForbiddenBy; by != "" {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("%w: %s sets %s: false, so %s is not installed and will not be fetched; install it yourself",
				security.ErrRestricted, by, security.KeyAllowNetworkDownloads, pin.Ref())).
			WithField("indexer", string(pin.Indexer))
	}

	if err := pin.verifiable(); err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure", err).
			WithField("indexer", string(pin.Indexer))
	}

	mutates := pin.Channel != ChannelDocker
	if p.kindFor(pin.Language) == RunnerDocker {
		mutates = false
	}
	ref := pin.Ref()
	reqChannel := pin.Channel
	if p.kindFor(pin.Language) == RunnerDocker && pin.Image != "" {
		reqChannel = ChannelDocker
		if pin.ImageDigest != "" {
			ref = pin.Image + "@" + pin.ImageDigest
		}
	}
	req := ProvisionRequest{
		Indexer:  pin.Indexer,
		Language: pin.Language,
		Version:  pin.Version,
		Channel:  reqChannel,
		Ref:      ref,
		Mutates:  mutates,
	}
	if err := p.consent(ctx, req); err != nil {
		return Installed{}, err
	}

	if p.kindFor(pin.Language) == RunnerDocker && pin.Image != "" {
		return p.dockerPull(ctx, pin)
	}

	switch pin.Channel {
	case ChannelGoInstall:
		return p.goInstall(ctx, pin)
	case ChannelNPM:
		return p.installNPMPin(ctx, pin)
	case ChannelDocker:
		return p.dockerPull(ctx, pin)
	case ChannelStandaloneRelease:
		return p.standaloneInstall(ctx, pin)
	case ChannelNuGetTool:
		return p.nugetInstall(ctx, pin)
	}
	return Installed{}, errs.New(errs.KindInternal, "indexer.Ensure",
		"unknown provisioning channel "+string(pin.Channel))
}

// verifiable reports whether there is anything to check the download against.
func (pin Pin) verifiable() error {
	switch pin.Channel {
	case ChannelUser:
		return fmt.Errorf("%w: %s is user-installed, GraphLume has no pinned release of it (%s)",
			ErrNoRecordedDigest, pin.Binary, pin.InstallHint)
	case ChannelNPM:
		if pin.TarballSHA256 == "" {
			return fmt.Errorf("%w: %s", ErrNoRecordedDigest, pin.Ref())
		}
	case ChannelDocker:
		if pin.ImageDigest == "" {
			return fmt.Errorf("%w: %s", ErrNoRecordedDigest, pin.Ref())
		}
	case ChannelStandaloneRelease:
		if pin.ReleaseURL == "" || pin.ReleaseSHA256 == "" {
			return fmt.Errorf("%w: %s (no release url or digest)", ErrNoRecordedDigest, pin.Ref())
		}
	case ChannelNuGetTool:
		if pin.NuGetPackage == "" || pin.ReleaseURL == "" || pin.ReleaseSHA256 == "" || pin.Version == "" {
			return fmt.Errorf("%w: %s (no package, version, url or digest)", ErrNoRecordedDigest, pin.Ref())
		}
	case ChannelGoInstall:
		// The Go module checksum database is the verification here, and it is
		// enforced by goEnv rather than by a constant in this file. Recording a
		// second hash would not add a check; disabling GOSUMDB would remove
		// one, which is why goEnv clears every variable that could.
		if pin.Module == "" || !strings.HasPrefix(pin.Version, "v") {
			return fmt.Errorf("%w: malformed go pin %q", ErrNoRecordedDigest, pin.Ref())
		}
	}
	return nil
}

// consent applies the provisioning policy.
func (p *Provisioner) consent(ctx context.Context, req ProvisionRequest) error {
	switch p.Policy {
	case config.ProvisionAuto:
		// The user wrote provision: auto in their own config file. That IS the
		// consent; digests are still verified.
		return nil

	case config.ProvisionPrompt:
		if p.Prompt != nil {
			ok, err := p.Prompt(ctx, req)
			if err != nil {
				return errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
			}
			if !ok {
				return errs.Wrap(errs.KindInvalid, "indexer.Ensure",
					fmt.Errorf("%w: %s", ErrProvisionDeclined, req.Ref))
			}
			return nil
		}
		if p.AssumeYes {
			return nil
		}
		return errs.Wrap(errs.KindInvalid, "indexer.Ensure",
			fmt.Errorf("%w: %s", ErrProvisionNeedsConsent, req.Ref)).
			WithField("indexer", string(req.Indexer))

	default:
		return errs.New(errs.KindInvalid, "indexer.Ensure",
			"unknown provisioning policy "+string(p.Policy))
	}
}

func (p *Provisioner) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return DefaultTimeout
}

// scratchDir makes a private working directory for a provisioning step.
//
// Provisioning NEVER runs with the repository as its working directory. `go
// install` in a repository reads that repository's go.mod (including its
// `toolchain` directive) and `npm` in a repository reads its .npmrc, which can
// redirect the registry to an attacker's host. A temp directory has neither.
func scratchDir(purpose string) (string, func(), error) {
	dir, cleanup, err := janitor.MkdirTemp("", "graphlume-provision-"+purpose+"-")
	if err != nil {
		return "", func() {}, fmt.Errorf("indexer: create scratch dir: %w", err)
	}
	return dir, cleanup, nil
}

func (p *Provisioner) goInstall(ctx context.Context, pin Pin) (Installed, error) {
	goBin, err := p.Runner.LookPath(string(ToolGo))
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("go toolchain is required to install %s: %w", pin.Indexer, err))
	}
	scratch, cleanup, err := scratchDir("go")
	if err != nil {
		return Installed{}, err
	}
	defer cleanup()

	cmd := Command{
		Path:    goBin,
		Args:    []string{"install", pin.Module + "@" + pin.Version},
		Dir:     scratch,
		Env:     goEnv(p.goInstallToolchain(pin)),
		Timeout: p.timeout(),
	}
	if err := recordFetch("indexer.Ensure", ToolGo, goFetchHost(cmd.Env, pin.Module), pin.Module+"@"+pin.Version); err != nil {
		return Installed{}, err
	}
	res, runErr := p.Runner.Run(ctx, cmd)
	recordErr(p.Audit, ActionProvision, AuditRecord{
		Indexer: pin.Indexer, Language: pin.Language, Result: res,
	}, runErr)
	if runErr != nil {
		return Installed{}, errs.Wrap(errs.KindOf(runErr), "indexer.Ensure", runErr)
	}
	if res.ExitCode != 0 {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("go install %s exited %d: %s", pin.Ref(), res.ExitCode, res.Diagnostic()))
	}
	return p.locateInstalled(pin)
}

// npmInstall packs, verifies, then installs.
//
// The two-step shape is the whole point. `npm install -g pkg@version` would
// install whatever the registry serves; packing first produces a local tarball
// whose SHA256 can be compared against the pin before a single line of that
// package's code has a chance to run. --ignore-scripts on both commands is the
// other half: an npm lifecycle script executes as the invoking user at install
// time, which would defeat verifying the payload we then never trusted enough
// to execute.
func (p *Provisioner) npmInstall(ctx context.Context, pin Pin) (Installed, error) {
	npmBin, err := p.Runner.LookPath(string(ToolNPM))
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("npm is required to install %s: %w", pin.Indexer, err))
	}
	scratch, cleanup, err := scratchDir("npm")
	if err != nil {
		return Installed{}, err
	}
	defer cleanup()

	tarball, err := p.packVerified(ctx, npmBin, scratch, pin, pin.NPMPackage, pin.Version, pin.TarballSHA256)
	if err != nil {
		return Installed{}, err
	}
	tarballs := []string{tarball}
	for _, peer := range pin.Peers {
		dir := filepath.Join(scratch, "peer-"+peer.Package)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Installed{}, errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
		}
		t, err := p.packVerified(ctx, npmBin, dir, pin, peer.Package, peer.Version, peer.TarballSHA256)
		if err != nil {
			return Installed{}, err
		}
		tarballs = append(tarballs, t)
	}

	// Into a prefix GraphLume owns, not npm's global one. The global prefix is
	// often unwritable (a system Node) or its bin directory is not on PATH
	// (nvm, volta, a custom prefix): both ended in "installed but not on PATH"
	// or a permission error, and either way mutated a directory the user
	// manages. ExecRunner.LookPath searches this prefix.
	prefix := NPMPrefixDir()
	if prefix == "" {
		return Installed{}, errs.New(errs.KindInternal, "indexer.Ensure",
			"unable to locate the user home directory for ~/.graphlume/npm")
	}
	installCmd := Command{
		Path: npmBin,
		Args: append([]string{
			"install", "--global", "--prefix", prefix, "--ignore-scripts", "--legacy-peer-deps",
			"--no-audit", "--no-fund", "--loglevel", "error",
		}, tarballs...),
		Dir:     scratch,
		Env:     download.ChildEnv(os.Environ()),
		Timeout: p.timeout(),
	}
	if err := recordFetch("indexer.Ensure", ToolNPM, npmFetchHost(installCmd.Env), pin.Ref()); err != nil {
		return Installed{}, err
	}
	res, runErr := p.Runner.Run(ctx, installCmd)
	recordErr(p.Audit, ActionProvision, AuditRecord{
		Indexer: pin.Indexer, Language: pin.Language, Result: res,
	}, runErr)
	if runErr != nil {
		return Installed{}, errs.Wrap(errs.KindOf(runErr), "indexer.Ensure", runErr)
	}
	if res.ExitCode != 0 {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("npm install %s exited %d: %s", pin.Ref(), res.ExitCode, res.Diagnostic()))
	}
	if err := dropNestedPeers(pin); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	return p.locateInstalled(pin)
}

// packVerified packs pkg@version into dir and checks the tarball against
// sha before anything installs it.
func (p *Provisioner) packVerified(ctx context.Context, npmBin, dir string, pin Pin, pkg, version, sha string) (string, error) {
	if err := recordFetch("indexer.Ensure", ToolNPM, npmFetchHost(os.Environ()), pkg+"@"+version); err != nil {
		return "", err
	}
	res, runErr := p.Runner.Run(ctx, Command{
		Path: npmBin,
		Args: []string{
			"pack", pkg + "@" + version,
			"--pack-destination", dir,
			"--ignore-scripts",
			"--no-audit", "--no-fund", "--loglevel", "error",
		},
		Dir:     dir,
		Env:     download.ChildEnv(os.Environ()),
		Timeout: p.timeout(),
	})
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: pin.Indexer, Language: pin.Language, Result: res}, runErr)
	if runErr != nil {
		return "", errs.Wrap(errs.KindOf(runErr), "indexer.Ensure", runErr)
	}
	if res.ExitCode != 0 {
		return "", errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("npm pack %s@%s exited %d: %s", pkg, version, res.ExitCode, res.Diagnostic()))
	}
	tarball, err := soleTarball(dir)
	if err != nil {
		return "", errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	sum, err := download.SHA256File(tarball)
	if err != nil {
		return "", errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	if !download.EqualHex(sum, sha) {
		return "", errs.Wrap(errs.KindCorrupt, "indexer.Ensure",
			fmt.Errorf("%w: %s@%s has sha256 %s, pinned %s", ErrChecksumMismatch, pkg, version, sum, sha)).
			WithField("indexer", string(pin.Indexer))
	}
	return tarball, nil
}

// dockerPull fetches the image by digest.
func (p *Provisioner) dockerPull(ctx context.Context, pin Pin) (Installed, error) {
	docker, err := p.Runner.LookPath(string(ToolDocker))
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("docker is required to provision %s: %w", pin.Indexer, err))
	}
	// The one failure `docker pull` cannot report: a credential helper that
	// never returns. See credentialHelperPreflight.
	if err := p.credentialHelperPreflight(ctx, pin); err != nil {
		return Installed{}, err
	}
	ref := pin.Image + "@" + pin.ImageDigest
	cmd := Command{
		Path: docker, Args: []string{"pull", "--quiet", ref},
		Env: os.Environ(), Timeout: pullTimeout(p.timeout()),
	}
	if err := recordFetch("indexer.Ensure", ToolDocker, imageHost(pin.Image), ref); err != nil {
		return Installed{}, err
	}
	res, runErr := p.Runner.Run(ctx, cmd)
	recordErr(p.Audit, ActionProvision, AuditRecord{
		Indexer: pin.Indexer, Language: pin.Language, Tool: ToolDocker, Result: res,
	}, runErr)
	if runErr != nil {
		return Installed{}, errs.Wrap(errs.KindOf(runErr), "indexer.Ensure", runErr)
	}
	if res.ExitCode != 0 {
		// A digest that does not resolve is indistinguishable at this level
		// from a network failure, and saying "checksum mismatch" when the
		// answer might be "you are offline" would be dishonest. The daemon's
		// own message is carried through instead.
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("docker pull %s exited %d: %s", ref, res.ExitCode, res.Diagnostic()))
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Image: ref}, nil
}

// locateInstalled finds the binary that was just installed and records what it
// says its version is, rather than assuming the pin took effect.
func (p *Provisioner) locateInstalled(pin Pin) (Installed, error) {
	if pin.Library {
		inst, ok := libraryAvailable(pin)
		if !ok {
			return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
				fmt.Errorf("installed %s but %s does not hold every package of it at its pinned version", pin.Ref(), NPMPrefixDir()))
		}
		inst.Preexisting = false
		return inst, nil
	}
	pathTo, err := p.Runner.LookPath(pin.Binary)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("installed %s but %s is not on PATH: %w", pin.Ref(), pin.Binary, err))
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Path: pathTo}, nil
}

// soleTarball returns the single .tgz in dir.
//
// Insisting there is exactly one is a small integrity check of its own: `npm
// pack` on a package with bundled dependencies can emit more than one, and
// installing an unexamined extra file would sidestep the digest comparison this
// whole function exists to serve.
func soleTarball(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read scratch dir: %w", err)
	}
	var found []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".tgz") {
			found = append(found, filepath.Join(dir, e.Name()))
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("expected exactly one packed tarball, found %d", len(found))
	}
	return found[0], nil
}

// GraphlumeBinDir returns ~/.graphlume/bin on disk.
func GraphlumeBinDir() string { return download.UserDir("bin") }

// NPMPrefixDir is the npm prefix GraphLume installs its npm-distributed
// indexers into: ~/.graphlume/npm.
func NPMPrefixDir() string { return download.UserDir("npm") }

// NPMModuleDir is where npm puts package pkg installed into GraphLume's npm
// prefix: <prefix>/lib/node_modules/<pkg> on Unix, <prefix>/node_modules/<pkg>
// on Windows.
func NPMModuleDir(pkg string) string {
	prefix := NPMPrefixDir()
	if prefix == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(prefix, "node_modules", filepath.FromSlash(pkg))
	}
	return filepath.Join(prefix, "lib", "node_modules", filepath.FromSlash(pkg))
}

// dropNestedPeers removes each pinned peer's copy that npm nested under the
// package itself (<module>/node_modules/<peer>). npm installs a package's own
// dependency range there even when the pinned peer is installed beside it,
// and Node resolves the nested copy first, so without this the pin would not
// be the version that runs.
func dropNestedPeers(pin Pin) error {
	mod := NPMModuleDir(pin.NPMPackage)
	if mod == "" {
		return nil
	}
	for _, peer := range pin.peerPackages() {
		nested := filepath.Join(mod, "node_modules", filepath.FromSlash(peer.Package))
		if err := os.RemoveAll(nested); err != nil {
			return fmt.Errorf("remove the unpinned %s under %s: %w", peer.Package, pin.NPMPackage, err)
		}
	}
	return nil
}

// libraryAvailable finds a Library pin at exactly the pinned version: first
// its whole closure in its toolchain directory (every manifest package at its
// install directory, with its name and pinned version), else a 1.0 install
// under GraphLume's npm prefix with every peer it pins at exactly its pinned
// version beside it. Another version is not the one pinned, and a copy
// anywhere else is not one GraphLume verified. A missing or stale package
// makes the pin not ready, so a re-pinned package reaches an existing install.
func libraryAvailable(pin Pin) (Installed, bool) {
	if m, ok := NPMManifestFor(pin.Indexer); ok {
		if dir := findToolchainDir(pin.Indexer, pin.Version); dir != "" && closureInstalledAt(dir, m) {
			return Installed{Indexer: pin.Indexer, Version: pin.Version,
				Path: filepath.Join(dir, filepath.FromSlash(m.Top.Dir())), Preexisting: true, Shipped: isShipped(dir)}, true
		}
	}
	if v, ok := installedVersion(pin.NPMPackage); !ok || v != pin.Version {
		return Installed{}, false
	}
	for _, peer := range pin.peerPackages() {
		if v, ok := installedVersion(peer.Package); !ok || v != peer.Version {
			return Installed{}, false
		}
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Path: NPMModuleDir(pin.NPMPackage), Preexisting: true}, true
}

// closureInstalledAt reports whether every package of m is under dir at its
// install directory, at its pinned version.
func closureInstalledAt(dir string, m NPMManifest) bool {
	for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
		if v, ok := packageVersionAt(filepath.Join(dir, filepath.FromSlash(pk.Dir())), pk.Name); !ok || v != pk.Version {
			return false
		}
	}
	return true
}

// installedVersion reads the version of npm package pkg installed under
// GraphLume's npm prefix from its package.json, which must name pkg.
func installedVersion(pkg string) (string, bool) {
	return packageVersionAt(NPMModuleDir(pkg), pkg)
}

// packageVersionAt reads the version of npm package pkg from the
// package.json in dir, which must name pkg.
func packageVersionAt(dir, pkg string) (string, bool) {
	if dir == "" {
		return "", false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", false
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("package.json")
	if err != nil {
		return "", false
	}
	var meta struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.Name != pkg || meta.Version == "" {
		return "", false
	}
	return meta.Version, true
}

// peerPackages are the packages installed beside an npm pin: its own Peers
// when it pins them, else the peers its npm manifest names, at the version
// the closure pins (with no SHA-256: the closure is checked by SHA-512).
func (p Pin) peerPackages() []NPMPeer {
	if len(p.Peers) > 0 {
		return p.Peers
	}
	m, ok := NPMManifestFor(p.Indexer)
	if !ok {
		return nil
	}
	var out []NPMPeer
	for _, name := range m.Peers {
		for _, d := range m.Deps {
			if d.Name == name {
				out = append(out, NPMPeer{Package: name, Version: d.Version})
				break
			}
		}
	}
	return out
}

// Svelte2TSXPin is the pin of the Svelte component converter.
func Svelte2TSXPin() Pin {
	for _, p := range pins {
		if p.Indexer == Svelte2TSX {
			return p
		}
	}
	return Pin{}
}

// npmBinDir is where npm puts executables for a prefix: <prefix>/bin on Unix,
// the prefix itself on Windows.
//
// It holds the commands of every package installed into the prefix, peers
// included: typescript's tsc and tsserver sit beside the indexers. So it is
// never put on PATH and never searched before PATH (ExecRunner.LookPath looks
// there only after PATH has no answer), or a user's own tsc would be
// shadowed by one GraphLume installed for svelte2tsx.
func npmBinDir() string {
	prefix := NPMPrefixDir()
	if prefix == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return prefix
	}
	return filepath.Join(prefix, "bin")
}

func (p *Provisioner) standaloneInstall(ctx context.Context, pin Pin) (Installed, error) {
	if pin.ReleaseArchive != ArchiveNone {
		return p.archivedInstall(ctx, pin)
	}
	dir := ToolchainDir(pin.Indexer, pin.Version)
	if dir == "" {
		return Installed{}, errs.New(errs.KindInternal, "indexer.standaloneInstall", "unable to locate the user cache directory for toolchains")
	}
	binDir := filepath.Join(dir, "bin")
	target := filepath.Join(binDir, pin.Binary)
	if p.Platform == "" {
		// A 1.0 install of exactly this release is moved, not downloaded again.
		if moved, err := migrateLegacyBinary(pin); err == nil && moved {
			return Installed{Indexer: pin.Indexer, Path: target, Version: pin.Version}, nil
		}
	}
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.standaloneInstall", err)
	}
	// A directory of its own for each download, so two installs of the same
	// pin at once never write the same file.
	tmpDir, err := os.MkdirTemp(binDir, "."+pin.Binary+".download-*")
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.standaloneInstall", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpFile := filepath.Join(tmpDir, pin.Binary)
	if err := p.fetchVerified(ctx, pin.ReleaseURL, pin.ReleaseSHA256, tmpFile, 0o700, pin.Binary); err != nil {
		return Installed{}, err
	}
	if err := os.Rename(tmpFile, target); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.standaloneInstall", err)
	}
	return Installed{Indexer: pin.Indexer, Path: target, Version: pin.Version}, nil
}

// fetchVerified downloads url to dest through the shared download path
// (resume, size cap, https only, GRAPHLUME_OFFLINE) and keeps it only when
// its SHA-256 is want. A mismatch is also this package's ErrChecksumMismatch,
// which the CLI reports differently from an ordinary failure.
func (p *Provisioner) fetchVerified(ctx context.Context, url, want, dest string, mode os.FileMode, what string) error {
	err := verifiedDownload(ctx, download.Request{URL: url, SHA256: want, Dest: dest, Mode: mode, What: what, Restrictions: p.Restrictions})
	if errors.Is(err, download.ErrChecksumMismatch) {
		return errs.Wrap(errs.KindCorrupt, "indexer.fetchVerified", fmt.Errorf("%w: %w", ErrChecksumMismatch, err))
	}
	return err
}

// DotnetToolDir is the directory GraphLume installs .NET tools into:
// ~/.graphlume/dotnet. `dotnet tool install --tool-path` puts the tool's
// executable directly in it.
func DotnetToolDir() string { return download.UserDir("dotnet") }

// nugetInstall fetches the pinned package, verifies it, and installs it with
// `dotnet tool install`.
//
// The order is the point, as in npmInstall: the package is downloaded by
// GraphLume and its SHA-256 compared with the pin BEFORE dotnet opens it, and
// dotnet is then given only that file as its package source (--source replaces
// every configured feed) and an explicit --version. Nothing is resolved from
// the network by the install, and nothing of the repository is involved: the
// command runs in a scratch directory, so no global.json or NuGet.config of a
// repository is read.
func (p *Provisioner) nugetInstall(ctx context.Context, pin Pin) (Installed, error) {
	dotnet, err := p.Runner.LookPath(string(ToolDotnet))
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("the .NET SDK is required to install %s: %w", pin.Indexer, err))
	}
	toolDir := DotnetToolDir()
	if toolDir == "" {
		return Installed{}, errs.New(errs.KindInternal, "indexer.Ensure",
			"unable to locate the user home directory for ~/.graphlume/dotnet")
	}
	scratch, cleanup, err := scratchDir("nuget")
	if err != nil {
		return Installed{}, err
	}
	defer cleanup()

	file := filepath.Join(scratch, strings.ToLower(pin.NuGetPackage)+"."+pin.Version+".nupkg")
	if err := p.fetchVerified(ctx, pin.ReleaseURL, pin.ReleaseSHA256, file, 0o600, pin.Ref()); err != nil {
		return Installed{}, err
	}
	if err := os.MkdirAll(toolDir, 0o750); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	env := os.Environ()
	env = setEnv(env, "DOTNET_CLI_TELEMETRY_OPTOUT", "1")
	env = setEnv(env, "DOTNET_NOLOGO", "1")
	env = setEnv(env, "DOTNET_SKIP_FIRST_TIME_EXPERIENCE", "1")
	env = setEnv(env, "NUGET_PACKAGES", filepath.Join(scratch, "packages"))
	cmd := Command{
		Path: dotnet,
		Args: []string{
			"tool", "install", pin.NuGetPackage,
			"--tool-path", toolDir,
			"--version", pin.Version,
			"--source", scratch,
		},
		Dir:     scratch,
		Env:     env,
		Timeout: p.timeout(),
	}
	// The package itself comes from the verified local file, but its
	// dependencies may still be resolved from NuGet.
	if err := recordFetch("indexer.Ensure", ToolDotnet, "api.nuget.org", pin.Ref()); err != nil {
		return Installed{}, err
	}
	res, runErr := p.Runner.Run(ctx, cmd)
	recordErr(p.Audit, ActionProvision, AuditRecord{
		Indexer: pin.Indexer, Language: pin.Language, Tool: ToolDotnet, Result: res,
	}, runErr)
	if runErr != nil {
		return Installed{}, errs.Wrap(errs.KindOf(runErr), "indexer.Ensure", runErr)
	}
	if res.ExitCode != 0 {
		return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("dotnet tool install %s exited %d: %s", pin.Ref(), res.ExitCode, res.Diagnostic()))
	}
	return p.locateInstalled(pin)
}

// goInstallToolchain is the GOTOOLCHAIN entry for `go install` of a pinned
// indexer. The build uses the release GraphLume was built with, so an older
// installed Go makes the go command download that release first: it is named
// here before that happens, and GOTOOLCHAIN=local in the user's environment
// refuses it (the build then uses the installed Go, and may fail if the
// indexer needs newer).
func (p *Provisioner) goInstallToolchain(pin Pin) string {
	if strings.TrimSpace(os.Getenv("GOTOOLCHAIN")) == "local" {
		return "GOTOOLCHAIN=local"
	}
	self, ok := parseGoVersion(runtime.Version())
	if !ok {
		return "GOTOOLCHAIN=" + runtime.Version()
	}
	if installed, known := parseGoVersion(p.InstalledGo); (!known || self.newer(installed)) && p.Log != nil {
		have := p.InstalledGo
		if have == "" {
			have = "an unknown release"
		}
		p.Log.Warn(fmt.Sprintf("installing %s builds it with %s and your Go is %s, so the go command downloads %s "+
			"first (an official release, checksum-verified, about 70 MB). Set GOTOOLCHAIN=local to prevent this.",
			pin.Indexer, self.toolchain(), have, self.toolchain()))
	}
	return "GOTOOLCHAIN=" + self.toolchain()
}

// runnerFor is the runner an indexer for lang uses: a container for a language
// the user named in accuracy.indexers.containers, otherwise the configured
// runner. Java is the reason: its only installable indexer is a container
// image, and moving every language into containers to index it slowed and
// broke the others.
func runnerFor(kind string, containers map[Language]bool, lang Language) string {
	if containers[lang] {
		return RunnerDocker
	}
	if kind == "" {
		return RunnerNative
	}
	return kind
}

func (p *Provisioner) kindFor(lang Language) string {
	return runnerFor(p.RunnerKind, p.Containers, lang)
}

// imagePullTimeout bounds a docker pull. The indexer run timeout (10 minutes
// by default) is for an indexer reading a project; scip-java's image is a
// 2.7 GB download, which on an ordinary connection outlasts it, and was killed
// at 10 minutes with most of it fetched. Docker keeps the layers it finished,
// so a pull that is stopped still resumes.
const imagePullTimeout = time.Hour

func pullTimeout(run time.Duration) time.Duration {
	if run > imagePullTimeout {
		return run
	}
	return imagePullTimeout
}
