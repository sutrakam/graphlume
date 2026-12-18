package indexer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/internal/security"
)

// A Gradle build runs on the JDK it is started with, and each Gradle release
// runs only on JDKs up to a version: spring-petclinic-kotlin pins Gradle
// 8.0.2 through its wrapper, and on JDK 25 the build stopped at once with
// "Unsupported class file major version 69", though the machine also had JDK
// 17, 19 and 21. When the project's wrapper names a Gradle older than the JDK
// the run would use, the run is given the newest installed JDK that Gradle
// supports instead (JAVA_HOME and PATH), and nothing else changes.

// gradleMaxJDK is, for each JDK release, the first Gradle release that runs
// on it (Gradle's compatibility matrix, "running Gradle").
var gradleMaxJDK = []struct{ jdk, major, minor int }{
	{11, 5, 0}, {12, 5, 4}, {13, 6, 0}, {14, 6, 3}, {15, 6, 7}, {16, 7, 0}, {17, 7, 3},
	{18, 7, 5}, {19, 7, 6}, {20, 8, 3}, {21, 8, 5}, {22, 8, 8}, {23, 8, 10}, {24, 8, 14}, {25, 9, 1},
}

// maxJDKForGradle is the newest JDK the Gradle release runs on, or 0 when the
// release is older than the table.
func maxJDKForGradle(major, minor int) int {
	best := 0
	for _, r := range gradleMaxJDK {
		if major > r.major || (major == r.major && minor >= r.minor) {
			best = r.jdk
		}
	}
	return best
}

var gradleDistribution = relazy.New(`gradle-(\d+)\.(\d+)(?:\.\d+)?(?:-[a-z0-9]+)?-(?:bin|all)\.zip`)

// gradleWrapperVersion reads the Gradle release the project's wrapper pins.
func gradleWrapperVersion(projectDir string) (major, minor int, ok bool) {
	b, err := security.ReadRegularFile(filepath.Join(projectDir, "gradle", "wrapper", "gradle-wrapper.properties"), security.MaxManifestBytes)
	if err != nil || len(b) > 64<<10 {
		return 0, 0, false
	}
	m := gradleDistribution.FindStringSubmatch(string(b))
	if m == nil {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, true
}

// jdkMajor reads a JDK home's release file: JAVA_VERSION="21.0.5" is 21,
// "1.8.0_202" is 8. 0 when it cannot tell.
func jdkMajor(home string) int {
	b, err := os.ReadFile(filepath.Join(home, "release")) //nolint:gosec // a JDK's own release file
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), "JAVA_VERSION=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"`)
		v = strings.TrimPrefix(v, "1.")
		n, _ := strconv.Atoi(strings.FieldsFunc(v, func(r rune) bool { return r < '0' || r > '9' })[0])
		return n
	}
	return 0
}

// currentJDKHome is the JDK a build started now would use: JAVA_HOME, else
// macOS's default (java_home), else the java on PATH.
func currentJDKHome(env []string) string {
	if jh := strings.TrimSpace(envLast(env, "JAVA_HOME")); jh != "" {
		return jh
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home").Output(); err == nil { //nolint:gosec // fixed system path
			return strings.TrimSpace(string(out))
		}
	}
	if java := lookPathIn("java", envLast(env, "PATH")); java != "" {
		if real, err := filepath.EvalSymlinks(java); err == nil {
			return filepath.Dir(filepath.Dir(real))
		}
	}
	return ""
}

// installedJDKHomes lists the JDK homes in the usual install locations.
func installedJDKHomes() []string {
	seen := map[string]bool{}
	var out []string
	for _, pattern := range jvmToolLocations(ToolJava) {
		matches := []string{pattern}
		if strings.ContainsAny(pattern, "*?[") {
			matches, _ = filepath.Glob(pattern)
		}
		for _, java := range matches {
			if !isExecutableFile(java) {
				continue
			}
			home := filepath.Dir(filepath.Dir(java))
			if real, err := filepath.EvalSymlinks(home); err == nil {
				home = real
			}
			if !seen[home] {
				seen[home] = true
				out = append(out, home)
			}
		}
	}
	sort.Strings(out)
	return out
}

// gradleJDKHome returns a JDK home to run the project's Gradle build on, or
// "" when the JDK the build would use already suits it (or nothing better is
// installed). homes lists the installed JDKs.
func gradleJDKHome(projectDir, current string, homes []string) (home string, gradle string, max int) {
	major, minor, ok := gradleWrapperVersion(projectDir)
	if !ok {
		return "", "", 0
	}
	max = maxJDKForGradle(major, minor)
	gradle = strconv.Itoa(major) + "." + strconv.Itoa(minor)
	if max == 0 || current == "" || jdkMajor(current) <= max {
		return "", gradle, max
	}
	best, bestMajor := "", 0
	for _, h := range homes {
		if m := jdkMajor(h); m <= max && m > bestMajor {
			best, bestMajor = h, m
		}
	}
	return best, gradle, max
}
