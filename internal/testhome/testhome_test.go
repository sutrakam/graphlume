package testhome

import (
	"os"
	"os/user"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(Run(m)) }

func TestHomeIsNotTheRealHome(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skipf("no user record: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if home == u.HomeDir {
		t.Fatalf("HOME is the real home %s", home)
	}
	for _, k := range []string{"XDG_CONFIG_HOME", "CODEX_HOME", "GRAPHLUME_CONFIG_HOME"} {
		if v := os.Getenv(k); v != "" {
			t.Errorf("%s=%s survived isolation", k, v)
		}
	}
	// The module cache stays where it was: type-checking tests need it.
	if mc := os.Getenv("GOMODCACHE"); mc != "" && strings.HasPrefix(mc, home) {
		t.Errorf("GOMODCACHE moved under the temporary home: %s", mc)
	}
}
