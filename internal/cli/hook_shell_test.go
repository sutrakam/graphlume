package cli

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHookShellSelection(t *testing.T) {
	gitBash := filepath.Join("C:", "Git", "bin", "bash.exe")
	gitSh := filepath.Join("C:", "Git", "usr", "bin", "sh.exe")
	gitCmd := filepath.Join("C:", "Git", "cmd", "git.exe")
	gitMingw := filepath.Join("C:", "Git", "mingw64", "bin", "git.exe")
	cases := []struct {
		name   string
		goos   string
		env    map[string]string
		files  []string
		path   map[string]string
		expect string
	}{
		{name: "unix /bin/sh", goos: "linux", files: []string{"/bin/sh"}, expect: "/bin/sh"},
		{name: "unix sh on PATH", goos: "darwin", path: map[string]string{"sh": "/usr/local/bin/sh"}, expect: "/usr/local/bin/sh"},
		{name: "unix nothing found", goos: "linux", expect: "/bin/sh"},
		{name: "windows env bash", goos: "windows", env: map[string]string{gitBashPathEnv: gitBash}, files: []string{gitBash, gitSh},
			path: map[string]string{"git": gitCmd}, expect: gitBash},
		{name: "windows env path missing falls to git", goos: "windows", env: map[string]string{gitBashPathEnv: gitBash}, files: []string{gitSh},
			path: map[string]string{"git": gitCmd}, expect: gitSh},
		{name: "windows git cmd dir", goos: "windows", files: []string{gitSh}, path: map[string]string{"git": gitCmd}, expect: gitSh},
		{name: "windows git mingw dir", goos: "windows", files: []string{gitSh}, path: map[string]string{"git": gitMingw}, expect: gitSh},
		{name: "windows sh on PATH is not trusted", goos: "windows", path: map[string]string{"sh": `C:\tools\sh.exe`, "cmd": `C:\Windows\cmd.exe`}, expect: ""},
		{name: "windows nothing", goos: "windows", expect: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]bool{}
			for _, f := range c.files {
				files[f] = true
			}
			got := selectHookShell(c.goos,
				func(k string) string { return c.env[k] },
				func(p string) bool { return files[p] },
				func(name string) (string, error) {
					if p, ok := c.path[name]; ok {
						return p, nil
					}
					return "", errors.New("not found")
				})
			if got != c.expect {
				t.Errorf("got %q, want %q", got, c.expect)
			}
		})
	}
}

func TestHookShellNeverCmd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows shell selection")
	}
	t.Setenv(gitBashPathEnv, "")
	sh := hookShell()
	if base := strings.ToLower(strings.TrimSuffix(filepath.Base(sh), ".exe")); base == "cmd" || base == "powershell" || base == "pwsh" {
		t.Fatalf("hook shell is %q", sh)
	}
}
