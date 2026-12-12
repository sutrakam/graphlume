// Package testhome gives a test binary a throwaway home directory.
//
// A test that runs GraphLume's commands in-process (cli.NewRoot) reaches code
// that writes under the user's home: `init` registers the project in
// ~/.graphlume/registry.json, `install` edits client configs. Called from
// TestMain, Run points every variable those paths come from at a temporary
// directory for the whole binary, so `go test ./...` leaves the developer's
// home byte-identical. tests/architecture requires it wherever tests import
// internal/cli; internal/multirepo panics when a test writes the real registry.
package testhome

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// Vars are cleared before HOME and USERPROFILE are set to the temporary home:
// each points some command at a config outside the working tree. The list is
// internal/cli's TestMain's (main_test.go) plus the XDG base directories.
var Vars = []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
	"XDG_CACHE_HOME", "CODEX_HOME", "KIMI_CODE_HOME", "APPDATA", "LOCALAPPDATA",
	"GRAPHLUME_CONFIG_HOME", "GRAPHLUME_AUDIT_LOG", "GRAPHLUME_MCP_TOKEN"}

// Run isolates the home, runs the tests, removes the home and returns the
// exit code: func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }.
func Run(m *testing.M) int {
	pinGoDirs()
	home, err := os.MkdirTemp("", "graphlume-test-home-*")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(home) }()
	for _, k := range Vars {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	// The machine-wide memory budget is kept under the throwaway home too,
	// even if something read the default before HOME moved: a type-check or
	// parse in a test never reserves in the developer's ~/.graphlume nor
	// shares a budget with a running GraphLume.
	governor.SetDefaultBudgetDir(filepath.Join(home, ".graphlume", "governor"))
	return m.Run()
}

// pinGoDirs fixes GOPATH, GOMODCACHE and GOCACHE at their current values
// before HOME moves: they default to directories under HOME, and the
// type-checking tests need the real module cache.
func pinGoDirs() {
	out, err := exec.Command("go", "env", "GOPATH", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		return
	}
	vals := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
		if i < len(vals) && os.Getenv(k) == "" && vals[i] != "" {
			_ = os.Setenv(k, vals[i])
		}
	}
}
