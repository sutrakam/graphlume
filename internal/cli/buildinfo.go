package cli

import (
	"fmt"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// A release build stamps Version with -ldflags. `go install
// github.com/sutrakam/graphlume/cmd/graphlume@v1.0.1` cannot pass -ldflags,
// so that binary reported "dev" although Go had recorded the exact module
// version it was built from. The recorded version is used when nothing was
// stamped, and only when it names a release: a pseudo-version (a commit
// between tags) or a "+dirty" local build stays "dev".
//
// The commit is filled in the same way when Go recorded one, whatever the
// version says: a build stamped with a version alone looked like every other
// build of it.
func init() {
	if Commit == "none" {
		if c := recordedCommit(debug.ReadBuildInfo()); c != "" {
			Commit = c
		}
	}
	if Version != "dev" {
		return
	}
	if v := moduleReleaseVersion(debug.ReadBuildInfo()); v != "" {
		Version = v
	}
}

var (
	// vMAJOR.MINOR.PATCH with an optional pre-release, and no build suffix.
	releaseTagRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	// The timestamp-and-commit tail every Go pseudo-version ends in.
	pseudoTailRE = regexp.MustCompile(`[-.][0-9]{14}-[0-9a-f]{12}$`)
)

// moduleReleaseVersion returns the main module's version from the build
// information when it is a release tag, and "" otherwise.
func moduleReleaseVersion(info *debug.BuildInfo, ok bool) string {
	if !ok || info == nil {
		return ""
	}
	v := info.Main.Version
	if !releaseTagRE.MatchString(v) || pseudoTailRE.MatchString(v) {
		return ""
	}
	return v
}

// recordedCommit is the commit Go recorded for a build made inside a git
// checkout, shortened, with "-dirty" when files were changed since it; "" when
// none was recorded.
func recordedCommit(info *debug.BuildInfo, ok bool) string {
	if !ok || info == nil {
		return ""
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision":
			rev = s.Value
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "-dirty"
		}
	}
	if len(rev) < 12 {
		return ""
	}
	return rev[:12] + dirty
}

// BuildTags are the build tags this binary was compiled with (cgo_parser,
// embedmodel, otel, ...), sorted, as Go recorded them. Two builds of one
// commit with different tags carry different features (the parser backend,
// the built-in model, telemetry export), so `version` names them: without
// them the two printed the same line.
var BuildTags = buildTags(debug.ReadBuildInfo())

// buildTags returns the -tags build setting of info, split, sorted and
// without duplicates; nil when there were none.
//
// The tags that choose the grammars (scripts/grammar-tags.sh: grammar_subset,
// gotreesitter_no_copyleft and a grammar_subset_<name> for each of some two
// hundred grammars) are left out. Every build is meant to carry them, so they
// tell no two builds apart, and they would make the version line pages long.
func buildTags(info *debug.BuildInfo, ok bool) []string {
	if !ok || info == nil {
		return nil
	}
	var raw string
	for _, s := range info.Settings {
		if s.Key == "-tags" {
			raw = s.Value
		}
	}
	var tags []string
	for _, t := range splitTags(raw) {
		if !isGrammarTag(t) {
			tags = append(tags, t)
		}
	}
	return tags
}

// isGrammarTag reports whether a build tag is one of those that choose the
// grammars a binary links.
func isGrammarTag(tag string) bool {
	return tag == "gotreesitter_no_copyleft" || tag == "grammar_subset" || strings.HasPrefix(tag, "grammar_subset_")
}

// splitTags splits a -tags value (comma separated; a space separated list is
// still accepted by the go command) into its sorted, distinct tags.
func splitTags(raw string) []string {
	seen := map[string]bool{}
	var tags []string
	for _, t := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' }) {
		if !seen[t] {
			seen[t] = true
			tags = append(tags, t)
		}
	}
	sort.Strings(tags)
	return tags
}

// buildTagsText is the tag list as the version line and --json show it:
// comma separated, "" for none.
func buildTagsText(tags []string) string { return strings.Join(tags, ",") }

// versionLine is what `graphlume version` prints first. A build with tags
// names them, so builds from one commit with different features differ.
func versionLine(tags []string) string {
	line := fmt.Sprintf("graphlume %s (commit %s, built %s, %s/%s", Version, Commit, BuildTime, osName(), archName())
	if len(tags) > 0 {
		line += ", tags " + buildTagsText(tags)
	}
	return line + ")"
}

// grammarSetName is "release" for a binary built with the grammar tags
// (scripts/grammar-tags.sh) and "development" for one built without them.
func grammarSetName(linked bool) string {
	if linked {
		return "release"
	}
	return "development"
}

// grammarSetNote is the line `version` adds for a binary built without the
// grammar tags, and "" for a release build. Such a binary embeds four grammar
// tables (caddy, disassembly, jq, nim) whose licences this project does not
// ship under. It never loads them, but the binary must not be handed on, and
// the release check (scripts/release/verify-stamp.sh) refuses one.
func grammarSetNote(linked bool) string {
	if linked {
		return ""
	}
	return `grammar set: development (built without the grammar tags; do not redistribute this binary, rebuild with -tags "$(scripts/grammar-tags.sh)")`
}

// grammarsLinked is grammarset.Linked, held in a variable so tests can set it.
var grammarsLinked = grammarset.Linked
