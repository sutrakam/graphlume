package architecture

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestTestsThatRunCommandsIsolateTheHome enforces the audit's C-7 rule: a
// package whose tests import internal/cli runs commands in-process, and
// commands write under the user's home (the project registry, client
// configs). Such a package needs a TestMain calling testhome.Run. internal/cli
// is exempt: its own TestMain (main_test.go) does the same and more.
func TestTestsThatRunCommandsIsolateTheHome(t *testing.T) {
	const cli = "github.com/satyendrakumarsingh/graphlume/internal/cli"
	out, err := exec.Command("go", "list", "-f",
		"{{.ImportPath}}\t{{.Dir}}\t{{join .TestImports \" \"}} {{join .XTestImports \" \"}}",
		"github.com/satyendrakumarsingh/graphlume/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	checked := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[0] == cli || !slices.Contains(strings.Fields(parts[2]), cli) {
			continue
		}
		checked++
		if !hasTestHomeMain(t, parts[1]) {
			t.Errorf("%s runs commands in its tests without a TestMain calling testhome.Run; "+
				"its tests write the developer's real ~/.graphlume/registry.json", parts[0])
		}
	}
	if checked == 0 {
		t.Fatal("no test package outside internal/cli imports it; the rule checked nothing")
	}
}

func hasTestHomeMain(t *testing.T, dir string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // G304: a test file of this module
		if err == nil && strings.Contains(string(b), "func TestMain(") && strings.Contains(string(b), "testhome.Run(") {
			return true
		}
	}
	return false
}
