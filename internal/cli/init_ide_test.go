package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// ideHome is a machine on which the named clients are installed: each one
// has the marker detection looks for (its detection directory, else its
// binary on PATH, else its config directory). Everything detection reads
// from the environment is pinned to the temporary home and PATH.
func ideHome(t *testing.T, root string, clients []string) string {
	t.Helper()
	home := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KIMI_CODE_HOME", "")
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", bin)
	byName := map[string]mcpClient{}
	for _, c := range mcpClients(home, root) {
		byName[c.Name] = c
	}
	for _, name := range clients {
		c, ok := byName[name]
		if !ok {
			t.Fatalf("no client named %q on %s", name, runtime.GOOS)
		}
		switch {
		case len(c.DetectDirs) > 0:
			if err := os.MkdirAll(c.DetectDirs[0], 0o750); err != nil {
				t.Fatal(err)
			}
		case len(c.DetectBins) > 0:
			exe := filepath.Join(bin, c.DetectBins[0])
			if runtime.GOOS == "windows" {
				exe += ".exe"
			}
			if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		default:
			if err := os.MkdirAll(filepath.Dir(c.Path), 0o750); err != nil {
				t.Fatal(err)
			}
		}
	}
	return home
}

// ideWritten is every client config the run left on disk, keyed by client,
// with the run's own home and project paths replaced so two runs compare.
func ideWritten(t *testing.T, home, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, c := range mcpClients(home, root) {
		b, err := os.ReadFile(c.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, p := range []string{root, filepath.ToSlash(root), home, filepath.ToSlash(home)} {
			s = strings.ReplaceAll(s, p, "<path>")
		}
		got[c.Name] = s
	}
	return got
}

// TestInitIdeAllAliasesAgents: init --ide all is --agents under another name.
// On the same machine it registers GraphLume in exactly the clients --agents
// does, with the same entries; it writes only for clients that are detected
// (nothing is created for one that is not installed), and --local still keeps
// it to the project's own files.
func TestInitIdeAllAliasesAgents(t *testing.T) {
	installed := []string{"Claude Code", "Cursor", "VS Code (Copilot)", "Codex CLI", "Gemini CLI", "Windsurf", "Cline CLI"}
	if runtime.GOOS != "windows" {
		installed = append(installed, "Zed")
	}

	initWith := func(args ...string) map[string]string {
		t.Helper()
		root := t.TempDir()
		home := ideHome(t, root, installed)
		if out, err := run(t, root, append([]string{"init"}, args...)...); err != nil {
			t.Fatalf("init %v: %v\n%s", args, err, out)
		}
		return ideWritten(t, home, root)
	}

	agents := initWith("--agents")
	ide := initWith("--ide", "all")
	if !reflect.DeepEqual(agents, ide) {
		t.Fatalf("init --ide all wrote different client configs from init --agents:\n--agents: %v\n--ide all: %v",
			keysOf(agents), keysOf(ide))
	}
	for _, name := range installed {
		cfg, ok := ide[name]
		if !ok {
			t.Errorf("init --ide all did not register GraphLume in installed client %s", name)
			continue
		}
		if !strings.Contains(cfg, agentMCPName) {
			t.Errorf("%s config has no %s entry:\n%s", name, agentMCPName, cfg)
		}
	}
	// Detection, not creation: a client with no config directory gets nothing.
	for _, absent := range []string{"Goose", "Kiro", "Warp", "Amp"} {
		if _, ok := ide[absent]; ok {
			t.Errorf("init --ide all wrote a config for %s, which is not installed", absent)
		}
	}

	localAgents := initWith("--agents", "--local")
	localIDE := initWith("--ide", "all", "--local")
	if !reflect.DeepEqual(localAgents, localIDE) {
		t.Fatalf("--local: init --ide all wrote %v, init --agents wrote %v", keysOf(localIDE), keysOf(localAgents))
	}
	for name := range localIDE {
		if !strings.Contains(name, "(this project)") {
			t.Errorf("init --ide all --local wrote the user-level config of %s", name)
		}
	}
	if len(localIDE) == 0 {
		t.Error("init --ide all --local wrote no project config")
	}

	root := t.TempDir()
	ideHome(t, root, installed)
	out, err := run(t, root, "init", "--ide", "vim")
	if err == nil || !strings.Contains(err.Error(), `--ide "vim"`) || !strings.Contains(err.Error(), "all") {
		t.Errorf("init --ide vim: want an error naming the one accepted value, got %v\n%s", err, out)
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
