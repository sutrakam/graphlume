package indexer

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// DefaultMaxFoldModules caps the modules folded under one build root
// (accuracy.indexers.max_fold_modules). Folding makes one build out of many; a
// huge monorepo must not turn into a single run that times out for everyone,
// so modules past the cap stay separate runs.
const DefaultMaxFoldModules = 200

const maxBuildFileBytes = 1 << 20

var (
	mavenModuleRe  = regexp.MustCompile(`<module>\s*([^<]+?)\s*</module>`)
	gradleIncludeR = regexp.MustCompile(`(?m)^\s*include\b(.*)$`)
	quotedRe       = regexp.MustCompile(`['"]([^'"]+)['"]`)
	slnProjectRe   = regexp.MustCompile(`(?m)^Project\([^)]*\)\s*=\s*"[^"]*"\s*,\s*"([^"]+)"`)
	slnxProjectRe  = regexp.MustCompile(`<Project\s+[^>]*Path="([^"]+)"`)
)

// readBuildFile is the build file at rel (slash-separated, relative to
// repoRoot), or "" when it cannot be read. The file is repository content, so
// it is read through the root: a link leading outside the checkout, a FIFO or
// a file over maxBuildFileBytes reads as no file.
func readBuildFile(repoRoot, rel string) string {
	b, _, err := security.ReadFileContained(repoRoot, rel, security.WithMaxBytes(maxBuildFileBytes))
	if err != nil {
		return ""
	}
	return string(b)
}

// foldBuildRoots drops the project of a module that its build root already
// covers: a Maven module listed in the root pom's <modules>, a Gradle
// subproject named by settings.gradle(.kts), a .csproj listed by a .sln or
// .slnx. The root's own run builds them, so a run each only repeats the work.
// At most max modules fold under one root, in path order; the rest stay.
func foldBuildRoots(repoRoot string, projects []Project, max int) []Project {
	if max <= 0 {
		max = DefaultMaxFoldModules
	}
	idx := map[string]int{} // language+dir -> position
	for i, p := range projects {
		idx[string(p.Language)+"\x00"+p.Dir] = i
	}
	drop := map[int]bool{}
	fold := func(root int, lang Language, dirs []string) {
		sort.Strings(dirs)
		n := 0
		for _, d := range dirs {
			i, ok := idx[string(lang)+"\x00"+d]
			if !ok || i == root || drop[i] {
				continue
			}
			if n >= max {
				return
			}
			drop[i] = true
			n++
		}
	}
	for i, p := range projects {
		switch p.Language {
		case LangJava:
			var dirs []string
			if p.hasMarker("pom.xml") {
				for _, m := range mavenModuleRe.FindAllStringSubmatch(readBuildFile(repoRoot, path.Join(p.Dir, "pom.xml")), -1) {
					dirs = append(dirs, joinRel(p.Dir, strings.TrimSuffix(m[1], "/pom.xml")))
				}
			}
			for _, name := range []string{"settings.gradle", "settings.gradle.kts"} {
				src := readBuildFile(repoRoot, path.Join(p.Dir, name))
				for _, line := range gradleIncludeR.FindAllStringSubmatch(src, -1) {
					for _, q := range quotedRe.FindAllStringSubmatch(line[1], -1) {
						dirs = append(dirs, joinRel(p.Dir, strings.ReplaceAll(strings.Trim(q[1], ":"), ":", "/")))
					}
				}
			}
			fold(i, LangJava, dirs)
		case LangCSharp:
			var dirs []string
			for _, m := range p.Markers {
				var re *regexp.Regexp
				switch {
				case strings.HasSuffix(m, ".slnx"):
					re = slnxProjectRe
				case strings.HasSuffix(m, ".sln"):
					re = slnProjectRe
				default:
					continue
				}
				for _, g := range re.FindAllStringSubmatch(readBuildFile(repoRoot, path.Join(p.Dir, m)), -1) {
					proj := strings.ReplaceAll(g[1], `\`, "/")
					if strings.HasSuffix(strings.ToLower(proj), ".csproj") {
						dirs = append(dirs, joinRel(p.Dir, path.Dir(proj)))
					}
				}
			}
			fold(i, LangCSharp, dirs)
		}
	}
	if len(drop) == 0 {
		return projects
	}
	out := projects[:0:0]
	for i, p := range projects {
		if !drop[i] {
			out = append(out, p)
		}
	}
	return out
}

func joinRel(dir, rel string) string {
	r := path.Clean(path.Join(dir, rel))
	if r == ".." || strings.HasPrefix(r, "../") {
		return "\x00outside"
	}
	return r
}
