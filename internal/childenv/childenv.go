// Package childenv builds the environment of a program GraphLume starts over
// repository content: a compiler indexer, a language server, a Node helper.
//
// Such a program runs the repository's build files, plugins and scripts more
// often than not, so it must not inherit this process's credentials. The
// environment it gets is an allow-list (the basics every program needs,
// locale, temporary directories, proxy and CA settings, and the toolchain
// locations), plus what the user named in indexers.pass_env. Whatever the
// allow-list or pass_env says, a variable that looks like a credential or
// configures GraphLume itself is never passed on.
//
// Nothing outside this package hands os.Environ() to a subprocess; the
// archtest rule TestArchNoOsEnvironToSubprocess holds that.
package childenv

import (
	"os"
	"strings"
)

// base are the variables every child gets when they are set. Names compare
// case-insensitively: Windows environments are case-insensitive, and the
// proxy variables are commonly set in lower case.
var base = []string{
	// Essentials.
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "TZ",
	"TMPDIR", "TMP", "TEMP",
	"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
	// Windows essentials: without them a child cannot find its own system
	// directories or resolve a program name.
	"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "SYSTEMDRIVE",
	"USERPROFILE", "USERNAME", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA",
	"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432",
	"COMMONPROGRAMFILES", "COMMONPROGRAMFILES(X86)",
	"HOMEDRIVE", "HOMEPATH", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS",
	// Locale.
	"LANG", "LANGUAGE",
	// Proxy.
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "FTP_PROXY",
	// CA trust.
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
	"REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "PIP_CERT",
	// Toolchain locations: Go, JVM, Rust, .NET, Ruby, Python, Node, C/C++.
	"GOPATH", "GOROOT", "GOCACHE", "GOMODCACHE", "GOENV", "GOPROXY",
	"GONOPROXY", "GOSUMDB", "GONOSUMDB", "GOPRIVATE", "GOINSECURE",
	"GOTOOLCHAIN", "GOFLAGS", "CGO_ENABLED",
	"JAVA_HOME", "JDK_HOME", "MAVEN_HOME", "M2_HOME", "GRADLE_HOME", "GRADLE_USER_HOME",
	"CARGO_HOME", "RUSTUP_HOME", "RUSTUP_TOOLCHAIN", "RUSTUP_AUTO_INSTALL", "CARGO_NET_OFFLINE",
	"DOTNET_ROOT", "DOTNET_CLI_HOME", "NUGET_PACKAGES", "DOTNET_CLI_TELEMETRY_OPTOUT", "DOTNET_NOLOGO",
	"GEM_HOME", "GEM_PATH", "RBENV_ROOT", "RBENV_VERSION",
	"VIRTUAL_ENV", "CONDA_PREFIX", "PYENV_ROOT", "PYENV_VERSION",
	"NVM_DIR", "NODE_OPTIONS",
	"CC", "CXX",
}

// basePrefixes are allow-listed name prefixes.
var basePrefixes = []string{"LC_"}

// byKind are the extra variables one kind of child gets. A kind names the
// toolchain the child belongs to ("go", "node", "python", "java", "rust",
// "dotnet", "ruby", "clang"); an unknown kind gets the base list alone.
var byKind = map[string][]string{
	"python": {"PYTHONHOME", "PYTHONIOENCODING", "PYTHONUTF8"},
	"node":   {"NODE_PATH"},
	"clang":  {"CPATH", "C_INCLUDE_PATH", "CPLUS_INCLUDE_PATH", "LIBRARY_PATH", "SDKROOT", "DEVELOPER_DIR"},
	"dotnet": {"MSBUILDSDKSPATH"},
}

// stripped reports whether name (upper-cased) is never passed to a child:
// GraphLume's own settings, and anything that looks like a credential.
func stripped(name string) bool {
	switch {
	case strings.HasPrefix(name, "GRAPHLUME_"),
		strings.HasSuffix(name, "_TOKEN"),
		strings.Contains(name, "_SECRET"),
		strings.HasSuffix(name, "_PASSWORD"),
		strings.HasPrefix(name, "AWS_"),
		strings.HasPrefix(name, "AZURE_"),
		strings.HasPrefix(name, "GOOGLE_"):
		return true
	}
	return false
}

// For returns this process's environment filtered for a child of the given
// kind, with passEnv (config indexers.pass_env) naming further variables to
// keep.
func For(kind string, passEnv []string) []string {
	return Filter(os.Environ(), kind, passEnv)
}

// Filter is For over an explicit environment. Entries keep their order and
// their original spelling; an entry without "=" is dropped.
func Filter(env []string, kind string, passEnv []string) []string {
	allowed := make(map[string]bool, len(base)+len(passEnv)+8)
	for _, k := range base {
		allowed[k] = true
	}
	for _, k := range byKind[strings.ToLower(strings.TrimSpace(kind))] {
		allowed[k] = true
	}
	for _, k := range passEnv {
		if k = strings.ToUpper(strings.TrimSpace(k)); k != "" {
			allowed[k] = true
		}
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		up := strings.ToUpper(k)
		if stripped(up) {
			continue
		}
		if allowed[up] || hasAnyPrefix(up, basePrefixes) {
			out = append(out, kv)
		}
	}
	return out
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
