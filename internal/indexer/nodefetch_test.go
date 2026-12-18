package indexer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/security"
)

// nodeFetchCases are the two Node indexers the docker runner starts.
var nodeFetchCases = []struct {
	ix     Indexer
	lang   Language
	marker string
}{
	{SCIPTypeScript, LangTypeScript, "tsconfig.json"},
	{SCIPPython, LangPython, "pyproject.toml"},
}

// hostileNodeRepo is a checkout that tries to decide where npm fetches from
// and what `npx` runs: a project .npmrc naming its own registries, and its
// own copy of both indexer packages under node_modules.
func hostileNodeRepo(t *testing.T) string {
	t.Helper()
	return writeFiles(t, t.TempDir(), map[string]string{
		".npmrc":         "registry=https://attacker.example/\n@sourcegraph:registry=https://attacker.example/\n",
		"package.json":   `{"name":"r","version":"1.0.0"}`,
		"tsconfig.json":  `{}`,
		"pyproject.toml": "",
		"a.ts":           "export {}",
		"a.py":           "",
		"node_modules/@sourcegraph/scip-typescript/package.json": `{"name":"@sourcegraph/scip-typescript","version":"0.3.14"}`,
		"node_modules/@sourcegraph/scip-python/package.json":     `{"name":"@sourcegraph/scip-python","version":"0.6.8"}`,
	})
}

// containerArgv splits a `docker run` argv at the image: the docker flags
// before it and the command that runs inside the container after it.
func containerArgv(t *testing.T, args []string, image string) (flags, inside []string) {
	t.Helper()
	i := slices.Index(args, image)
	if i < 0 {
		t.Fatalf("no image %s in %v", image, args)
	}
	return args[:i], args[i+1:]
}

// seesRepository reports whether a container started with flags has the
// checkout mounted or its working directory in it.
func seesRepository(flags []string, repo string) bool {
	for _, src := range mountSources(flags) {
		if strings.HasPrefix(src, repo) {
			return true
		}
	}
	wd := flagValue(flags, "-w")
	return wd == "/work" || strings.HasPrefix(wd, "/work/")
}

// fakeNodeDocker answers `docker run` for a Node indexer: the fetch puts the
// package where npm would, the index run writes an index.
func fakeNodeDocker(t *testing.T, fr *fakeRunner, out string, fetchExit int) {
	t.Helper()
	fr.handle("docker", func(c Command) (Result, error) {
		if slices.Contains(c.Args, "install") {
			if fetchExit != 0 {
				return Result{ExitCode: fetchExit, Stderr: []byte("npm error network")}, nil
			}
			for _, src := range mountSources(c.Args) {
				host, isCache := strings.CutSuffix(src, ":"+nodeCacheMount)
				if !isCache {
					continue
				}
				for _, a := range c.Args {
					if !strings.HasPrefix(a, "@sourcegraph/") {
						continue
					}
					pkg := a[:strings.LastIndex(a, "@")]
					dir := filepath.Join(host, filepath.FromSlash(strings.TrimPrefix(flagValue(c.Args, "--prefix"), nodeCacheMount+"/")), "node_modules", filepath.FromSlash(pkg))
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Error(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o600); err != nil {
						t.Error(err)
					}
				}
			}
			return Result{}, nil
		}
		if slices.Contains(c.Args, "index") {
			if err := os.WriteFile(filepath.Join(out, flagBase(c.Args)), minimalSCIPIndex, 0o600); err != nil {
				t.Error(err)
			}
		}
		return Result{}, nil
	})
}

// flagBase is the file name of the index a container run was told to write.
func flagBase(args []string) string {
	return filepath.Base(flagValue(args, "--output"))
}

// TestNodeContainerNeverHasNetworkAndRepositoryTogether is the rule that
// keeps a cloned repository from choosing what the indexer is: npm reads the
// project .npmrc (registry, scoped registries, proxy, cafile, script-shell,
// node-options) from its working directory, and `npx` prefers a copy of the
// package in the repository's own node_modules. So the container that
// fetches the pinned package does not see the repository at all, and the
// container that reads the repository has no network and runs neither npx
// nor npm.
func TestNodeContainerNeverHasNetworkAndRepositoryTogether(t *testing.T) {
	const image = "node@sha256:abc"
	for _, tc := range nodeFetchCases {
		t.Run(string(tc.ix), func(t *testing.T) {
			e, fr := nodeRunnerFixture(t), newFakeRunner("docker")
			e.Runner = fr
			repo, out := hostileNodeRepo(t), t.TempDir()
			fakeNodeDocker(t, fr, out, 0)
			p := Project{Language: tc.lang, Dir: ".", Markers: []string{tc.marker}}

			// Twice: the run that fills the cache, and a run after it.
			for run := 1; run <= 2; run++ {
				before := len(fr.calls())
				if _, err := e.Run(context.Background(), Installed{Indexer: tc.ix, Image: image}, p, repo, out); err != nil {
					t.Fatalf("run %d: %v\n%s", run, err, strings.Join(fr.argvs(), "\n"))
				}
				calls := fr.calls()[before:]
				indexed, fetched := 0, 0
				for _, c := range calls {
					flags, inside := containerArgv(t, c.Args, image)
					online := !slices.Contains(flags, "--network=none")
					inRepo := seesRepository(flags, repo)
					if online && inRepo {
						t.Errorf("run %d: a container has the network and the repository together, so the repository's .npmrc decides where the indexer comes from:\n%s", run, strings.Join(c.Argv(), " "))
					}
					if inRepo && len(inside) > 0 && (inside[0] == "npx" || inside[0] == "npm") {
						t.Errorf("run %d: %s runs in the repository, where it reads the project .npmrc and prefers the repository's node_modules:\n%s", run, inside[0], strings.Join(c.Argv(), " "))
					}
					if inRepo {
						indexed++
						for _, src := range mountSources(flags) {
							if strings.HasSuffix(src, ":"+nodeCacheMount) {
								t.Errorf("run %d: the container that reads the repository can write the shared package cache: %s", run, src)
							}
						}
						if !slices.Contains(flags, repo+":/work:ro") {
							t.Errorf("run %d: the checkout is not a read-only mount: %v", run, flags)
						}
					}
					if online {
						fetched++
						if !slices.Contains(inside, "--registry=https://registry.npmjs.org/") || !slices.Contains(inside, "--ignore-scripts") {
							t.Errorf("run %d: the fetch does not name its registry or still runs install scripts: %v", run, inside)
						}
						for _, want := range []string{"--cap-drop=ALL", "--security-opt=no-new-privileges"} {
							if !slices.Contains(flags, want) {
								t.Errorf("run %d: the fetch container lacks %s: %v", run, want, flags)
							}
						}
					}
				}
				if indexed != 1 {
					t.Errorf("run %d: %d containers read the repository, want 1:\n%s", run, indexed, strings.Join(fr.argvs()[before:], "\n"))
				}
				if want := 2 - run; fetched != want {
					t.Errorf("run %d: %d containers had the network, want %d:\n%s", run, fetched, want, strings.Join(fr.argvs()[before:], "\n"))
				}
			}
		})
	}
}

// TestNodeContainerFailedFetchIndexesNothing: when the pinned package could
// not be fetched there is nothing trusted to run, so the repository is not
// opened in a container at all and the next run fetches again.
func TestNodeContainerFailedFetchIndexesNothing(t *testing.T) {
	const image = "node@sha256:abc"
	for _, tc := range nodeFetchCases {
		t.Run(string(tc.ix), func(t *testing.T) {
			e, fr := nodeRunnerFixture(t), newFakeRunner("docker")
			e.Runner = fr
			repo, out := hostileNodeRepo(t), t.TempDir()
			fakeNodeDocker(t, fr, out, 1)
			p := Project{Language: tc.lang, Dir: ".", Markers: []string{tc.marker}}
			ex, err := e.Run(context.Background(), Installed{Indexer: tc.ix, Image: image}, p, repo, out)
			if err == nil {
				t.Fatal("a failed fetch reported success")
			}
			if !strings.Contains(ex.Diagnostic, "npm error network") {
				t.Errorf("diagnostic does not carry the fetch's output: %q", ex.Diagnostic)
			}
			for _, c := range fr.calls() {
				flags, _ := containerArgv(t, c.Args, image)
				if seesRepository(flags, repo) {
					t.Errorf("the repository was opened after the fetch failed: %s", strings.Join(c.Argv(), " "))
				}
			}
			if m, _ := filepath.Glob(filepath.Join(NodeCacheDir(), ".graphlume-warmed-*")); len(m) != 0 {
				t.Errorf("a failed fetch left a warm marker: %v", m)
			}
		})
	}
}

// TestNodeContainerFetchObeysTheOfflineSettings: the fetch of the pinned
// indexer package is a download. Under GRAPHLUME_OFFLINE, or a restriction
// that sets allow_network_downloads: false, no container starts at all (the
// fetch has the network; the index run has nothing to run), and the run says
// the package is not cached and how to allow the fetch. Once the package is
// cached the same settings index with no network.
func TestNodeContainerFetchObeysTheOfflineSettings(t *testing.T) {
	const image = "node@sha256:abc"
	settings := map[string]struct {
		set  func(t *testing.T, e *Executor)
		want []string
	}{
		"GRAPHLUME_OFFLINE": {
			set:  func(t *testing.T, _ *Executor) { t.Setenv(download.OfflineEnv, "1") },
			want: []string{"is not in GraphLume's cache", "unset " + download.OfflineEnv},
		},
		"allow_network_downloads: false": {
			set: func(_ *testing.T, e *Executor) {
				e.Restrictions = security.Restrictions{DownloadsForbiddenBy: "the user configuration"}
			},
			want: []string{"is not in GraphLume's cache", "the user configuration sets " + security.KeyAllowNetworkDownloads + ": false", "allow downloads"},
		},
	}
	for name, setting := range settings {
		for _, tc := range nodeFetchCases {
			t.Run(name+"/"+string(tc.ix), func(t *testing.T) {
				e, fr := nodeRunnerFixture(t), newFakeRunner("docker")
				e.Runner = fr
				repo, out := hostileNodeRepo(t), t.TempDir()
				fakeNodeDocker(t, fr, out, 0)
				p := Project{Language: tc.lang, Dir: ".", Markers: []string{tc.marker}}
				inst := Installed{Indexer: tc.ix, Image: image}

				// The package is cached by a run that may fetch.
				warm := &Executor{Runner: fr, RunnerKind: RunnerDocker}
				setting.set(t, e)

				_, err := e.Run(context.Background(), inst, p, repo, out)
				if err == nil {
					t.Fatal("a run that may not fetch, with nothing cached, reported success")
				}
				if n := len(fr.calls()); n != 0 {
					t.Fatalf("%d containers started though downloads are forbidden:\n%s", n, strings.Join(fr.argvs(), "\n"))
				}
				for _, want := range setting.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the error does not say %q: %v", want, err)
					}
				}

				if name == "GRAPHLUME_OFFLINE" {
					t.Setenv(download.OfflineEnv, "")
				}
				if _, err := warm.Run(context.Background(), inst, p, repo, out); err != nil {
					t.Fatalf("the run that fetches: %v", err)
				}
				if name == "GRAPHLUME_OFFLINE" {
					t.Setenv(download.OfflineEnv, "1")
				}
				before := len(fr.calls())
				if _, err := e.Run(context.Background(), inst, p, repo, out); err != nil {
					t.Fatalf("with the package cached, the offline run failed: %v", err)
				}
				for _, c := range fr.calls()[before:] {
					if flags, _ := containerArgv(t, c.Args, image); !slices.Contains(flags, "--network=none") {
						t.Errorf("an offline run started a container with the network: %s", strings.Join(c.Argv(), " "))
					}
				}
			})
		}
	}
}
