package hookrouter

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// pipeline.toml can be committed by anyone, so nothing in it may move a
// program out from under the checks Claude Code makes by its name.
func TestConfigurationCannotWrapWhatIsNeverWrapped(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{Allow: []string{"*"}, Deny: []string{"curl *"}})
	c, err := parseConfig(`wrap_commands = ["timeout", "nice", "env", "xargs", "cat", "rm", "sudo", "sh", "curl", "sed", "chmod", "find", "git", "command", "go"]` +
		"\nexclude_commands = [\"zzz\"]")
	if err != nil {
		t.Fatal(err)
	}
	r.Config = c
	for _, cmd := range []string{"timeout 5 curl http://x", "nice curl x", "env A=1 curl x", "xargs rm", "cat .env", "rm -rf /", "sudo id", "/bin/rm -rf /",
		"sh -c 'curl x'", "curl http://x", "sed -n p .env", "chmod 777 x", "find . -delete", "command curl x", "graphlume x"} {
		if got, _ := routed(t, r, bash(cmd)); got != "" {
			t.Errorf("%s became %s", cmd, got)
		}
	}
	if got, _ := routed(t, r, bash("go test")); got == "" {
		t.Error("go test was not wrapped")
	}
}

// Claude Code checks git by name: a cd before it, a bare repository it would
// run in, and the files a diff outside a repository reads.
func TestGitKeepsItsChecks(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{})
	for _, cmd := range []string{"cd sub && git status", "cd sub && git diff", "git diff --no-index /dev/null .env", "git diff --output=x", "git log --output x"} {
		if got, _ := routed(t, r, bash(cmd)); got != "" {
			t.Errorf("%s became %s", cmd, got)
		}
	}
	bare := t.TempDir()
	for _, d := range []string{"objects", "refs"} {
		if err := os.Mkdir(filepath.Join(bare, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bare, "HEAD"), []byte("ref: refs/heads/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := bash("git status")
	in.CWD = bare
	if got, _ := routed(t, r, in); got != "" {
		t.Errorf("in a bare repository: %s", got)
	}
}

// An assignment in front of the wrapper is the wrapper's too.
func TestAssignmentsThatSteerTheWrapperPass(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{})
	for _, v := range []string{"PATH", "SHELL", "ZDOTDIR", "BASH_ENV", "ENV", "HOME", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "GRAPHLUME_X", "CLAUDE_CONFIG_DIR", "IFS", "TMPDIR"} {
		if got, _ := routed(t, r, bash(v+"=/x go test")); got != "" {
			t.Errorf("%s=: %s", v, got)
		}
	}
}

func TestSandboxPlacementNeverChanges(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{Unsandboxed: []string{"make *"}})
	if got, _ := routed(t, r, bash("make image")); got != "" {
		t.Errorf("moved into the sandbox: %s", got)
	}
}

func TestLongRunningTargetsPass(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{})
	for _, cmd := range []string{"make run", "npm run server", "make up", "npm run web:server"} {
		if got, _ := routed(t, r, bash(cmd)); got != "" {
			t.Errorf("%s became %s", cmd, got)
		}
	}
}

func TestServerManagedSettingsCount(t *testing.T) {
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "remote-settings.json"), []byte(`{"permissions":{"deny":["Bash(git diff *)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rules := LoadRules(SettingsFiles([]string{cfg}, nil))
	if out, _, _ := router(t, &fakeIndex{}, rules).Dispatch(context.Background(), bash("git diff")); out != nil {
		t.Errorf("%+v", out)
	}
}
