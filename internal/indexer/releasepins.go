package indexer

import (
	"runtime"
	"strings"
)

// releaseAsset is one platform's file of a pinned standalone release.
type releaseAsset struct {
	URL, SHA256 string
	Archive     ReleaseArchive
	Entry       string
}

// platformPin is a standalone release published for some platforms only.
// Where it has an asset the pin is a verified download; elsewhere the
// user-installed entry stands, with the tool's own install line.
type platformPin struct {
	base   Pin
	user   Pin
	assets map[string]releaseAsset
}

// hostPlatform is the key of platformPin.assets: GOOS/arch with the CPU the
// machine has (hostArch), and "linux-musl" on a musl Linux, where glibc
// builds do not run.
func hostPlatform() string {
	goos := runtime.GOOS
	if goos == "linux" && muslHost() {
		goos = "linux-musl"
	}
	return goos + "/" + hostArch()
}

var pins, userPins = pinsFor(hostPlatform())

// pinsFor returns the pins GraphLume may fetch on platform, and the
// indexers it runs there only when the user installed them.
func pinsFor(platform string) (fetchable, user []Pin) {
	fetchable = append([]Pin(nil), fixedPins...)
	for _, pp := range platformPins {
		a, ok := pp.assets[platform]
		if !ok {
			user = append(user, pp.user)
			continue
		}
		pin := pp.base
		pin.ReleaseURL, pin.ReleaseSHA256, pin.ReleaseArchive, pin.ReleaseEntry = a.URL, a.SHA256, a.Archive, a.Entry
		fetchable = append(fetchable, pin)
	}
	return fetchable, user
}

const (
	clangRelease = "https://github.com/sourcegraph/scip-clang/releases/download/v0.4.1/"
	raRelease    = "https://github.com/rust-lang/rust-analyzer/releases/download/2026-11-16/"
	rubyRelease  = "https://github.com/sourcegraph/scip-ruby/releases/download/scip-ruby-v0.5.1/"
)

// platformPins: every asset below was read from the release's asset list
// and its SHA-256 from the GitHub API's digest field on 2026-12-06, then
// downloaded once and hashed. A platform with no asset keeps the
// user-installed entry; no asset is guessed.
//
// How each is invoked comes from the tool's own published interface:
//
//	rust-analyzer scip <path> [--output <file>] [--config-path <file>]
//	    rust-analyzer's crates/rust-analyzer/src/cli/flags.rs: `path` is a
//	    required positional, --output defaults to index.scip, and
//	    --config-path names a JSON file of rust-analyzer settings.
//	scip-clang --compdb-path=<compile_commands.json>   scip-clang's
//	    docs/Development.md: run from the project root, not the build root.
//	    --index-output-path is read from the option name in the driver source
//	    (cliOpts.indexOutputPath) and is NOT confirmed against --help.
var platformPins = []platformPin{
	{
		// scip-clang v0.4.1 (2026-10-22). v0.4.3 (2026-11-24) was under 14
		// days old when this was pinned. Raw binaries; macOS arm64 and
		// glibc x86_64 Linux only. Running it still needs repo-build consent.
		base: Pin{Indexer: SCIPClang, Language: LangCPP, Version: "0.4.1", Binary: "scip-clang",
			VersionArgs: []string{"--version"}, Channel: ChannelStandaloneRelease,
			InstallHint: "graphlume indexers install (downloads the pinned scip-clang release; running it needs --allow-repo-build)"},
		user: Pin{Indexer: SCIPClang, Language: LangCPP, Binary: "scip-clang", VersionArgs: []string{"--version"},
			Channel: ChannelUser, InstallHint: "download the scip-clang release for your platform from " +
				"https://github.com/sourcegraph/scip-clang/releases and put it on PATH"},
		assets: map[string]releaseAsset{
			"darwin/arm64": {URL: clangRelease + "scip-clang-arm64-darwin", SHA256: "34a2eb7a5ef9bbe9849cded59f4eb22a2331bd5b64a5cec2b17ee09b8aa515de"},
			"linux/amd64":  {URL: clangRelease + "scip-clang-x86_64-linux", SHA256: "a434d26a079fd80e1996ba79276cb1ef86b2b2ad28b13e24386285db32c59046"},
		},
	},
	{
		// rust-analyzer 2026-11-16, the newest weekly release at least 14
		// days old. rustup's own rust-analyzer is preferred when present
		// (it matches the toolchain's proc-macro ABI); cargo stays required.
		base: Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Version: "2026-11-16", Binary: "rust-analyzer",
			VersionArgs: []string{"--version"}, Channel: ChannelStandaloneRelease,
			InstallHint: "rustup component add rust-analyzer, or graphlume indexers install (downloads the pinned rust-analyzer release)"},
		user: Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Binary: "rust-analyzer", VersionArgs: []string{"--version"},
			Channel: ChannelUser, InstallHint: "rustup component add rust-analyzer"},
		assets: map[string]releaseAsset{
			"darwin/arm64":     {URL: raRelease + "rust-analyzer-aarch64-apple-darwin.gz", SHA256: "608b7c7d6bec1fcd6c964578b1f8234888afe6d6c0e7915284f1e2fd36ef1343", Archive: ArchiveGz},
			"darwin/amd64":     {URL: raRelease + "rust-analyzer-x86_64-apple-darwin.gz", SHA256: "6901d956b4f2b091343eaf3570944098488f3ffec018987145285ed8253c07d2", Archive: ArchiveGz},
			"linux/amd64":      {URL: raRelease + "rust-analyzer-x86_64-unknown-linux-gnu.gz", SHA256: "4a08727a03094e5114db4438e4bd1d6182cc26eff37d6962115ea1ec1a491ca3", Archive: ArchiveGz},
			"linux/arm64":      {URL: raRelease + "rust-analyzer-aarch64-unknown-linux-gnu.gz", SHA256: "73d8b9b87384b3115a183a8a51db9f7c205ce4c89ea511f3c8c8fea863038a50", Archive: ArchiveGz},
			"linux-musl/amd64": {URL: raRelease + "rust-analyzer-x86_64-unknown-linux-musl.gz", SHA256: "7dbe9f2e0e68ec177a8fa308b7d2aec093ebf04636095af55767e876fa480e29", Archive: ArchiveGz},
			"windows/amd64":    {URL: raRelease + "rust-analyzer-x86_64-pc-windows-msvc.zip", SHA256: "dbf0c36ec54cf727d34cc40c9994fe71b7d52e3c28a3112c3deca1aba46fbc8f", Archive: ArchiveZip, Entry: "rust-analyzer.exe"},
			"windows/arm64":    {URL: raRelease + "rust-analyzer-aarch64-pc-windows-msvc.zip", SHA256: "2e8fd876300eeee87afd6de18c79eb17bab425a9b755043c63d5023d58de37b7", Archive: ArchiveZip, Entry: "rust-analyzer.exe"},
		},
	},
	{
		// scip-ruby is a Sorbet-based standalone binary indexer for Ruby.
		// It reads and type-checks Ruby source code without running
		// repository code. v0.5.1 publishes 12 assets; only these two are
		// standalone release binaries (the rest are gems and asserts/debug
		// builds).
		base: Pin{Indexer: SCIPRuby, Language: LangRuby, Version: "0.5.1", Binary: "scip-ruby",
			VersionArgs: []string{"--version"}, Channel: ChannelStandaloneRelease,
			InstallHint: "download the scip-ruby release from https://github.com/sourcegraph/scip-ruby/releases or run `gem install scip-ruby`"},
		user: Pin{Indexer: SCIPRuby, Language: LangRuby, Binary: "scip-ruby", VersionArgs: []string{"--version"},
			Channel: ChannelUser, InstallHint: "download the scip-ruby release from https://github.com/sourcegraph/scip-ruby/releases or run `gem install scip-ruby`"},
		assets: map[string]releaseAsset{
			"darwin/arm64": {URL: rubyRelease + "scip-ruby-arm64-darwin", SHA256: "af0c8be10e714b56eb4a9ac64ec0014e7eff15cca86eb77a88eac58be222ddb1"},
			"linux/amd64":  {URL: rubyRelease + "scip-ruby-x86_64-linux", SHA256: "3b0eec58c00d2c742e182fc9070a048d933ff6485098bcc3e3c8b28fbcf32c8e"},
		},
	},
}

// proofLabels names the languages whose compiler proof depends on a
// standalone release that exists for some platforms only.
var proofLabels = map[Language]string{LangCPP: "C++", LangRuby: "Ruby"}

// PlatformProofNote says, for a platform key like "linux/arm64", which of
// C++ and Ruby have no pinned compiler indexer to download there, as
// "no C++/Ruby proof on linux/arm64". It is empty when both have one. The
// user can still install the indexer themselves; the note says only that
// GraphLume has no verified download for the platform.
func PlatformProofNote(platform string) string {
	var missing []string
	for _, pp := range platformPins {
		label, ok := proofLabels[pp.user.Language]
		if !ok {
			continue
		}
		if _, has := pp.assets[platform]; !has {
			missing = append(missing, label)
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return "no " + strings.Join(missing, "/") + " proof on " + platform
}

// HostPlatformProofNote is PlatformProofNote for this machine.
func HostPlatformProofNote() string { return PlatformProofNote(hostPlatform()) }
