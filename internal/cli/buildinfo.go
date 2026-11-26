package cli

import (
	"regexp"
	"runtime/debug"
)

// A release build stamps Version with -ldflags. `go install
// github.com/sutrakam/graphlume/cmd/graphlume@v1.0.1` cannot pass -ldflags,
// so that binary reported "dev" although Go had recorded the exact module
// version it was built from. The recorded version is used when nothing was
// stamped, and only when it names a release: a pseudo-version (a commit
// between tags) or a "+dirty" local build stays "dev".
func init() {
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
