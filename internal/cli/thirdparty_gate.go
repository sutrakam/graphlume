package cli

// The licence gate. THIRD_PARTY.md says what the release binaries link; the
// gate says whether each of those licences is one the project decided to
// ship under. It runs in the release job, after `go mod download`, so a
// licence is never "unknown" for want of a module cache.

import (
	"debug/buildinfo"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"unicode"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// allowedLicenses is every SPDX id a shipped module may carry without a new
// decision. MPL-2.0 is allowed with a source offer (mplSourceOffers), which
// MPL-2.0 §3.2 requires of a distributor of executable form.
var allowedLicenses = map[string]bool{
	"Apache-2.0": true, "MIT": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
	"ISC": true, "MPL-2.0": true, "Unicode-3.0": true,
}

func allowedList() string {
	ids := make([]string, 0, len(allowedLicenses))
	for id := range allowedLicenses {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ", ")
}

// licenseIDs splits an SPDX expression into its licence and exception ids.
func licenseIDs(expr string) []string {
	f := strings.NewReplacer("(", " ", ")", " ").Replace(expr)
	var ids []string
	for _, w := range strings.Fields(f) {
		switch strings.ToUpper(w) {
		case "AND", "OR", "WITH":
			continue
		}
		ids = append(ids, w)
	}
	return ids
}

// gateProblems lists every module whose licence is unknown or holds an id
// outside allowedLicenses. An OR expression is held to every branch: the
// project has not chosen a branch, so each must be acceptable.
func gateProblems(mods []moduleInfo) []string {
	var out []string
	for _, m := range mods {
		ids := licenseIDs(m.License)
		if len(ids) == 0 || strings.EqualFold(m.License, "unknown") {
			out = append(out, fmt.Sprintf("%s %s: licence unknown (run 'go mod download' so the module cache holds it; if it is still unknown, read the module's licence and decide)",
				m.Path, m.Version))
			continue
		}
		for _, id := range ids {
			if !allowedLicenses[id] {
				out = append(out, fmt.Sprintf("%s %s: %s is not on the allowlist (%s)", m.Path, m.Version, id, allowedList()))
			}
		}
	}
	return out
}

// escapeModulePath is the module proxy's case encoding: each upper-case
// letter becomes "!" and its lower-case form.
func escapeModulePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if unicode.IsUpper(r) {
			b.WriteByte('!')
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// mplSourceOffers is one line per linked module whose licence names
// MPL-2.0, saying where its source is available.
func mplSourceOffers(mods []moduleInfo) []string {
	var out []string
	for _, m := range mods {
		for _, id := range licenseIDs(m.License) {
			if id == "MPL-2.0" {
				out = append(out, fmt.Sprintf("- `%s` %s (%s): source at https://proxy.golang.org/%s/@v/%s.zip",
					m.Path, m.Version, m.License, escapeModulePath(m.Path), m.Version))
				break
			}
		}
	}
	return out
}

// binaryDrift compares each binary's linked modules (its build info, as
// `go version -m` prints it) with the inventory, and lists every module or
// version the inventory does not have.
func binaryDrift(paths []string, mods []moduleInfo) ([]string, error) {
	var out []string
	for _, p := range paths {
		bi, err := buildinfo.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read the build info of %s: %w", p, err)
		}
		for _, line := range binaryDriftOf(bi.Deps, mods) {
			out = append(out, filepath.Base(p)+" "+line)
		}
	}
	return out, nil
}

// binaryDriftOf is binaryDrift for one binary's dependencies. An in-tree fork
// (inTreeReplacement) is recorded as "(devel)"; it is checked at the version
// go.mod requires, under which the inventory lists it.
func binaryDriftOf(deps []*debug.Module, mods []moduleInfo) []string {
	have := map[string]string{}
	for _, m := range mods {
		have[m.Path] = m.Version
	}
	var out []string
	for _, d := range deps {
		ver := d.Version
		if d.Replace != nil && !inTreeReplacement(d) {
			ver = d.Replace.Version
		}
		v, ok := have[d.Path]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("links %s %s, which %s does not list", d.Path, ver, thirdPartyFile))
		case v != ver:
			out = append(out, fmt.Sprintf("links %s %s; %s lists %s", d.Path, ver, thirdPartyFile, v))
		}
	}
	return out
}

// npmGateModules is every package of every pinned npm closure GraphLume
// installs, as a module the gate checks, deduplicated by path and version.
func npmGateModules() []moduleInfo {
	var out []moduleInfo
	seen := map[string]bool{}
	for _, m := range indexer.NPMManifests() {
		for _, pk := range append([]indexer.NPMPackage{m.Top}, m.Deps...) {
			key := pk.Name + "@" + pk.Version
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, moduleInfo{Path: "npm:" + pk.Name, Version: pk.Version, License: pk.License})
		}
	}
	return out
}

// inTreeReplacement reports whether a binary's dependency is one of
// inTreeForks, replaced by its directory in this tree. Any other directory
// replacement is not: its recorded version reads as drift.
func inTreeReplacement(d *debug.Module) bool {
	if d.Replace == nil {
		return false
	}
	fork, ok := inTreeForks[d.Path]
	return ok && filepath.ToSlash(d.Replace.Path) == fork.Dir
}
