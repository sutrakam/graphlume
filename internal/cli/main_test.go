package cli

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// detachedStarts records every command this package's code tried to start
// detached (startDetached). None is started: see TestMain.
var detachedStarts struct {
	sync.Mutex
	cmds [][]string
}

// recordDetached replaces startDetached for the whole test binary.
func recordDetached(c *exec.Cmd) error {
	detachedStarts.Lock()
	defer detachedStarts.Unlock()
	detachedStarts.cmds = append(detachedStarts.cmds, append([]string(nil), c.Args...))
	return nil
}

// isDetachedChild reports whether args are those spawnEnricher gives the
// binary it re-runs. When this test binary is that binary, it must exit at
// once: it does not understand them, and would otherwise run the whole suite
// again, detached, outliving the test that started it.
func isDetachedChild(args []string) bool {
	return len(args) > 1 && args[1] == "enrich"
}

// TestMain runs this package's tests with a throwaway home directory.
//
// Commands here write to the user's home: `init` registers the project in
// ~/.graphlume/registry.json, `install` and `clean` edit agent configs, and
// the user config is read from it. Run against the developer's real home,
// the suite left test temp directories in their project registry and read
// their personal configuration. Go's own caches are pinned first, because
// they default to locations under HOME and the type-checking tests need them.
//
// No test may start a detached child of the test binary. Every detached start
// is recorded instead of made (recordDetached), and a test binary re-run as
// `cli.test enrich ...` (by a test built before that, or by hand) exits at
// once (isDetachedChild).
func TestMain(m *testing.M) {
	if isDetachedChild(os.Args) {
		os.Exit(0)
	}
	startDetached = recordDetached
	if out, err := exec.Command("go", "env", "GOPATH", "GOMODCACHE", "GOCACHE").Output(); err == nil {
		vals := strings.Split(strings.TrimSpace(string(out)), "\n")
		for i, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
			if i < len(vals) && os.Getenv(k) == "" && vals[i] != "" {
				_ = os.Setenv(k, vals[i])
			}
		}
	}
	home, err := os.MkdirTemp("", "graphlume-cli-home-*")
	if err != nil {
		panic(err)
	}
	// Every variable that points a command at a config outside HOME goes too:
	// with CODEX_HOME set in the developer's shell, the suite wrote a test
	// directory into their real ~/.codex/config.toml.
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "CODEX_HOME", "KIMI_CODE_HOME",
		"APPDATA", "LOCALAPPDATA", "GRAPHLUME_CONFIG_HOME", "GRAPHLUME_AUDIT_LOG", "GRAPHLUME_MCP_TOKEN"} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
