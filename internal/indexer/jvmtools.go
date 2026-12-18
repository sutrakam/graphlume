package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// A JDK, Maven or Gradle is often installed and simply not on PATH: an IDE
// downloaded the JDK, SDKMAN or Homebrew put it where only an interactive shell
// looks, or JAVA_HOME names it and PATH does not. Probing PATH alone reported
// them missing, and the user was offered a download of what they already had.
// jvmToolLocations names where each is usually installed; the first that
// exists is used, and the run is given its directory (jvmEnv).

// jvmEnvLookup and jvmHome are seams for tests.
var (
	jvmEnvLookup = os.Getenv
	jvmHome      = func() string { h, _ := os.UserHomeDir(); return h }
)

// jvmToolLocations lists candidate executables for t, most specific first.
// Patterns may contain a glob; the highest-sorting match is taken, which for
// versioned directories (jdk-17, jdk-21) is the newest.
func jvmToolLocations(t Tool) []string {
	home := jvmHome()
	env := func(k string) string { return strings.TrimSpace(jvmEnvLookup(k)) }
	exe := func(name string) string {
		if runtime.GOOS == "windows" {
			return name + ".exe"
		}
		return name
	}
	var out []string
	add := func(dir string, name string) {
		if dir != "" {
			out = append(out, filepath.Join(dir, exe(name)))
		}
	}
	switch t {
	case ToolJava:
		if jh := env("JAVA_HOME"); jh != "" {
			add(filepath.Join(jh, "bin"), "java")
		}
		if home != "" {
			add(filepath.Join(home, ".sdkman", "candidates", "java", "current", "bin"), "java")
			// IntelliJ IDEA downloads JDKs here.
			add(filepath.Join(home, "Library", "Java", "JavaVirtualMachines", "*", "Contents", "Home", "bin"), "java")
			add(filepath.Join(home, ".jdks", "*", "bin"), "java")
		}
		add("/Library/Java/JavaVirtualMachines/*/Contents/Home/bin", "java")
		add("/opt/homebrew/opt/openjdk*/bin", "java")
		add("/usr/local/opt/openjdk*/bin", "java")
		// The JDK Android Studio bundles.
		add("/Applications/Android Studio.app/Contents/jbr/Contents/Home/bin", "java")
		add("/usr/lib/jvm/*/bin", "java")
		add(`C:\Program Files\Java\*\bin`, "java")
		add(`C:\Program Files\Eclipse Adoptium\*\bin`, "java")
		add(`C:\Program Files\Microsoft\jdk-*\bin`, "java")
	case ToolMaven:
		for _, k := range []string{"MAVEN_HOME", "M2_HOME"} {
			if v := env(k); v != "" {
				add(filepath.Join(v, "bin"), "mvn")
			}
		}
		if home != "" {
			add(filepath.Join(home, ".sdkman", "candidates", "maven", "current", "bin"), "mvn")
		}
		add("/opt/homebrew/bin", "mvn")
		add("/usr/local/bin", "mvn")
		// The Maven IntelliJ IDEA bundles.
		add("/Applications/IntelliJ IDEA*.app/Contents/plugins/maven/lib/maven3/bin", "mvn")
	case ToolGradle:
		if v := env("GRADLE_HOME"); v != "" {
			add(filepath.Join(v, "bin"), "gradle")
		}
		if home != "" {
			add(filepath.Join(home, ".sdkman", "candidates", "gradle", "current", "bin"), "gradle")
		}
		add("/opt/homebrew/bin", "gradle")
		add("/usr/local/bin", "gradle")
	case ToolSbt:
		if home != "" {
			add(filepath.Join(home, ".sdkman", "candidates", "sbt", "current", "bin"), "sbt")
		}
		add("/opt/homebrew/bin", "sbt")
		add("/usr/local/bin", "sbt")
	case ToolBazel:
		add("/opt/homebrew/bin", "bazel")
		add("/usr/local/bin", "bazel")
	}
	return out
}

// findOffPath returns the first candidate for t that is an executable file, or
// "" when there is none or t is not a JVM tool.
func findOffPath(t Tool) string {
	for _, pattern := range jvmToolLocations(t) {
		matches := []string{pattern}
		if strings.ContainsAny(pattern, "*?[") {
			m, err := filepath.Glob(pattern)
			if err != nil || len(m) == 0 {
				continue
			}
			sort.Strings(m)
			matches = []string{m[len(m)-1]}
		}
		for _, p := range matches {
			if isExecutableFile(p) {
				return p
			}
		}
	}
	return ""
}

func isExecutableFile(p string) bool {
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || fi.Mode().Perm()&0o111 != 0
}

// jvmEnv gives a native Java run the JDK, Maven and Gradle the probe found
// off PATH: their directories ahead of PATH, and JAVA_HOME when it was unset.
func jvmEnv(env []string, tc Toolchain) []string {
	for _, t := range []Tool{ToolBazel, ToolSbt, ToolGradle, ToolMaven, ToolJava} {
		st, ok := tc.Tools[t]
		if !ok || !st.OffPath || st.Path == "" {
			continue
		}
		env = prependEnv(env, "PATH", filepath.Dir(st.Path), filepath.ListSeparator)
		if t == ToolJava && strings.TrimSpace(jvmEnvLookup("JAVA_HOME")) == "" {
			env = setEnv(env, "JAVA_HOME", filepath.Dir(filepath.Dir(st.Path)))
		}
	}
	return env
}

// searchesOffPath is true for the runner that executes real commands: a fake
// runner in a test decides what exists, and a JDK on the machine running the
// test must not change the answer.
func searchesOffPath(r Runner) bool {
	switch r.(type) {
	case ExecRunner, *ExecRunner:
		return true
	}
	return false
}
