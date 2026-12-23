package indexer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// nodeRunnerFixture is an Executor on the docker runner with a private
// toolchain directory, so the npm cache it mounts is the test's own.
func nodeRunnerFixture(t *testing.T) *Executor {
	t.Helper()
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "toolchains"))
	return &Executor{
		Runner:     &fakeRunner{present: map[string]bool{"docker": true}},
		RunnerKind: RunnerDocker,
	}
}

func nodeRunnerArgs(t *testing.T, e *Executor, ix Indexer, lang Language) Command {
	t.Helper()
	out := t.TempDir()
	p := Project{Language: lang, Dir: ".", Markers: []string{"tsconfig.json", "pyproject.toml"}}
	cmd, err := e.dockerNodeCommand(Installed{Indexer: ix, Image: "node@sha256:abc"}, p, "", "/repo", out, filepath.Join(out, "x.scip"))
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}

// TestNodeRunnerArgsAreConfined checks that scip-typescript and scip-python
// containers cannot write the checkout, gain privileges, use the network once
// the pinned package is cached, or take the whole machine.
func TestNodeRunnerArgsAreConfined(t *testing.T) {
	for _, tc := range []struct {
		ix   Indexer
		lang Language
	}{{SCIPTypeScript, LangTypeScript}, {SCIPPython, LangPython}} {
		t.Run(string(tc.ix), func(t *testing.T) {
			e := nodeRunnerFixture(t)
			first := nodeRunnerArgs(t, e, tc.ix, tc.lang)
			if first.fetch == nil {
				t.Fatal("first run fetches nothing")
			}
			// What a successful fetch leaves: the installed package and
			// the marker for this pin.
			if err := os.MkdirAll(filepath.Dir(first.fetch.installed), 0o700); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{first.fetch.installed, first.fetch.marker} {
				if err := os.WriteFile(f, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := nodeRunnerArgs(t, e, tc.ix, tc.lang)
			for _, want := range []string{"--network=none", "--cap-drop=ALL", "--security-opt=no-new-privileges",
				"--memory=4g", "--cpus=2", "/repo:/work:ro", "npm_config_offline=true"} {
				if !slices.Contains(cmd.Args, want) {
					t.Errorf("missing %s in %v", want, cmd.Args)
				}
			}
			if cmd.fetch != nil {
				t.Errorf("a warmed run still fetches: %v", cmd.fetch.cmds[0].Args)
			}
		})
	}
}

// TestNodeRunnerFirstRunFillsTheCacheOnline checks the one container that may
// use the network: the fetch of the pinned package into GraphLume's own
// directory, which does not see the repository. The index run that follows
// is offline already and can only read that directory.
func TestNodeRunnerFirstRunFillsTheCacheOnline(t *testing.T) {
	e := nodeRunnerFixture(t)
	e.ContainerMemory, e.ContainerCPUs = "6g", "3"
	cmd := nodeRunnerArgs(t, e, SCIPTypeScript, LangTypeScript)
	if cmd.fetch == nil {
		t.Fatal("nothing fetches the pinned package before the first run")
	}
	fetch := cmd.fetch.cmds[0].Args
	if slices.Contains(fetch, "--network=none") {
		t.Fatalf("the fetch has no network: %v", fetch)
	}
	joined := strings.Join(fetch, " ")
	for _, want := range []string{"--cap-drop=ALL", "--security-opt=no-new-privileges", "--memory=6g", "--cpus=3",
		"-v " + NodeCacheDir() + ":/npm-cache ", "npm_config_cache=/npm-cache",
		"npm install --prefix /npm-cache/tools/_sourcegraph_scip-typescript_0.3.14 --registry=https://registry.npmjs.org/ --ignore-scripts",
		" @sourcegraph/scip-typescript@0.3.14"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in %s", want, joined)
		}
	}
	if strings.Contains(joined, "/repo") || strings.Contains(joined, "/work") {
		t.Errorf("the fetch sees the repository: %s", joined)
	}
	if wd, home := flagValue(fetch, "-w"), "HOME=/npm-cache/tools/_sourcegraph_scip-typescript_0.3.14"; wd != "/npm-cache/tools/_sourcegraph_scip-typescript_0.3.14" || !slices.Contains(fetch, home) {
		t.Errorf("the fetch does not work in its own empty directory: -w %s, %v", wd, fetch)
	}

	run := strings.Join(cmd.Args, " ")
	for _, want := range []string{"--network=none", "--cap-drop=ALL", "--memory=6g", "--cpus=3", "/repo:/work:ro",
		NodeCacheDir() + ":/npm-cache:ro", "npm_config_offline=true",
		"node@sha256:abc /npm-cache/tools/_sourcegraph_scip-typescript_0.3.14/node_modules/.bin/scip-typescript index"} {
		if !strings.Contains(run, want) {
			t.Errorf("missing %s in %s", want, run)
		}
	}
	if fi, err := os.Stat(NodeCacheDir()); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("cache dir not private: %v %v", fi, err)
	}
}

// TestJavaRunnerGetsResourceLimits checks the Java container keeps its own
// rules and gains the memory and CPU limits.
func TestJavaRunnerGetsResourceLimits(t *testing.T) {
	e, repo, out := dockerJavaFixture(t, false)
	p := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if cmd.cleanup != nil {
		defer cmd.cleanup()
	}
	if !slices.Contains(cmd.Args, "--memory=4g") || !slices.Contains(cmd.Args, "--cpus=2") {
		t.Fatalf("args = %v", cmd.Args)
	}
}
