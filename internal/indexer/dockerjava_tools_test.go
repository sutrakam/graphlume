package indexer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/download"
)

const javaImage = "img@sha256:x"

// fakeJavaDocker answers `docker run` for the Java container: a coursier
// fetch leaves a JDK where coursier would (unless fetchExit says it failed),
// and the build writes an index.
func fakeJavaDocker(t *testing.T, fr *fakeRunner, out string, fetchExit int) {
	t.Helper()
	fr.handle("docker", func(c Command) (Result, error) {
		if !slices.Contains(c.Args, "run") {
			return Result{Stdout: []byte("Docker version 27.0.0")}, nil
		}
		_, inside := containerArgv(t, c.Args, javaImage)
		switch {
		case len(inside) > 0 && inside[0] == "coursier":
			if fetchExit != 0 {
				return Result{ExitCode: fetchExit, Stderr: []byte("coursier: download error")}, nil
			}
			for _, src := range mountSources(c.Args) {
				if host, ok := strings.CutSuffix(src, ":"+jvmToolsMount); ok {
					jdk := filepath.Join(host, ".cache", "coursier", "arc", "https", "jdk-"+flagValue(inside, "--jvm"))
					if err := os.MkdirAll(jdk, 0o700); err != nil {
						t.Error(err)
					}
				}
			}
		case slices.Contains(inside, "index"):
			if err := os.WriteFile(filepath.Join(out, flagBase(inside)), minimalSCIPIndex, 0o600); err != nil {
				t.Error(err)
			}
		}
		return Result{}, nil
	})
}

// javaContainer is one `docker run` of the Java image, as the test reads it.
type javaContainer struct {
	flags, inside []string
	argv          string
}

func (c javaContainer) online() bool { return !slices.Contains(c.flags, "--network=none") }

// inRepo reports a container that has the repository: the build's working
// directory is the mounted tree (a copy of the checkout, or the checkout
// itself as an overlay).
func (c javaContainer) inRepo(repo string) bool { return seesRepository(c.flags, repo) }

func javaContainers(t *testing.T, calls []Command) []javaContainer {
	t.Helper()
	var out []javaContainer
	for _, c := range calls {
		if !slices.Contains(c.Args, "run") {
			continue // `docker --version`, which tells podman apart
		}
		flags, inside := containerArgv(t, c.Args, javaImage)
		out = append(out, javaContainer{flags: flags, inside: inside, argv: strings.Join(c.Argv(), " ")})
	}
	return out
}

func consentingJavaFixture(t *testing.T) (*Executor, *fakeRunner, string, string) {
	t.Helper()
	e, repo, out := dockerJavaFixture(t, false)
	e.ContainerWorkcopy = false
	e.AllowRepoBuild = true
	fr := e.Runner.(*fakeRunner)
	fakeJavaDocker(t, fr, out, 0)
	return e, fr, repo, out
}

// TestJavaContainerFetchesItsJDKsWithoutTheRepository: the scip-java image
// holds no JDK the build can run on; its script asks coursier for one. With
// --network=none and nothing cached, the first containerised Java run on a
// machine failed before the build started. The JDKs are now fetched once by
// containers that have the network and nothing of the repository, into a
// cache of GraphLume's own that the build container gets read-only, so no
// container has the network and the repository together and a cold run works
// with no network.
func TestJavaContainerFetchesItsJDKsWithoutTheRepository(t *testing.T) {
	for _, p := range []Project{gradleProject, {Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}} {
		t.Run(javaBuildTool(p), func(t *testing.T) {
			e, fr, repo, out := consentingJavaFixture(t)
			// Twice: the run that fills the cache, and a run after it.
			for run := 1; run <= 2; run++ {
				before := len(fr.calls())
				if _, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: javaImage}, p, repo, out); err != nil {
					t.Fatalf("run %d: %v\n%s", run, err, strings.Join(fr.argvs(), "\n"))
				}
				var fetched []string
				built := 0
				for _, c := range javaContainers(t, fr.calls()[before:]) {
					if c.online() && c.inRepo(repo) {
						t.Errorf("run %d: a container has the network and the repository together:\n%s", run, c.argv)
					}
					if c.inRepo(repo) {
						built++
						ro := false
						for _, src := range mountSources(c.flags) {
							if strings.HasSuffix(src, ":"+jvmToolsMount) {
								t.Errorf("run %d: the build container can write the JDK cache: %s", run, src)
							}
							if strings.HasPrefix(src, JVMToolsDir()) {
								if !strings.HasSuffix(src, "/.cache/coursier:ro") {
									t.Errorf("run %d: the JDK cache is not a read-only coursier cache in the build container: %s", run, src)
								}
								ro = true
							}
						}
						if !ro {
							t.Errorf("run %d: the build container is not given the JDK cache:\n%s", run, c.argv)
						}
						if !slices.Contains(c.flags, "COURSIER_MODE=offline") {
							t.Errorf("run %d: coursier is not told to use only its cache:\n%s", run, c.argv)
						}
						continue
					}
					// A fetch: the image's coursier, as its script calls it.
					if len(c.inside) == 0 || c.inside[0] != "coursier" || !slices.Contains(c.inside, coursierJVMIndex) {
						t.Errorf("run %d: a container without the repository is not a JDK fetch:\n%s", run, c.argv)
						continue
					}
					fetched = append(fetched, flagValue(c.inside, "--jvm"))
					for _, src := range mountSources(c.flags) {
						if !strings.HasPrefix(src, JVMToolsDir()) {
							t.Errorf("run %d: the fetch mounts something other than the JDK cache: %s", run, src)
						}
					}
					for _, want := range []string{"--cap-drop=ALL", "--security-opt=no-new-privileges"} {
						if !slices.Contains(c.flags, want) {
							t.Errorf("run %d: the fetch container lacks %s:\n%s", run, want, c.argv)
						}
					}
				}
				if built != 1 {
					t.Errorf("run %d: %d containers had the repository, want 1", run, built)
				}
				want := dockerJavaJVMs
				if run == 2 {
					want = nil
				}
				if !slices.Equal(fetched, want) {
					t.Errorf("run %d: fetched JDKs %v, want %v", run, fetched, want)
				}
			}
		})
	}
}

// A failed JDK fetch opens the repository in no container, and the next run
// fetches again.
func TestJavaContainerFailedJDKFetchBuildsNothing(t *testing.T) {
	e, fr, repo, out := consentingJavaFixture(t)
	fakeJavaDocker(t, fr, out, 1)
	ex, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: javaImage}, gradleProject, repo, out)
	if err == nil {
		t.Fatal("a failed JDK fetch reported success")
	}
	if !strings.Contains(ex.Diagnostic, "coursier: download error") {
		t.Errorf("the diagnostic does not carry the fetch's output: %q", ex.Diagnostic)
	}
	for _, c := range javaContainers(t, fr.calls()) {
		if c.inRepo(repo) {
			t.Errorf("the repository was opened after the JDK fetch failed:\n%s", c.argv)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(JVMToolsDir(), ".graphlume-jdk-*")); len(m) != 0 {
		t.Errorf("a failed fetch left a marker: %v", m)
	}
}

// The JDK fetch is a download: with downloads forbidden and nothing cached no
// container starts, and the run says what is missing and how to allow it.
func TestJavaContainerJDKFetchObeysTheOfflineSettings(t *testing.T) {
	e, fr, repo, out := consentingJavaFixture(t)
	t.Setenv(download.OfflineEnv, "1")
	_, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: javaImage}, gradleProject, repo, out)
	if err == nil {
		t.Fatal("an offline run with no JDK cached reported success")
	}
	if cs := javaContainers(t, fr.calls()); len(cs) != 0 {
		t.Fatalf("%d containers started though downloads are forbidden: %s", len(cs), cs[0].argv)
	}
	for _, want := range []string{"the JDKs (21, 17)", "is not in GraphLume's cache", "unset " + download.OfflineEnv} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
}

// java_network is the user's opt-in to a network beside the repository, for
// what only the repository can name: its dependencies, a wrapper's
// distribution, a JVM its lsif-java.json names. That container keeps coursier
// as the image has it, and is never given the JDK cache the offline builds
// trust: something with a network and the repository cannot write it.
func TestJavaNetworkBuildIsNotGivenTheJDKCache(t *testing.T) {
	e, fr, repo, out := consentingJavaFixture(t)
	e.JavaNetwork = true
	if _, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: javaImage}, gradleProject, repo, out); err != nil {
		t.Fatal(err)
	}
	cs := javaContainers(t, fr.calls())
	if len(cs) != 1 || !cs[0].inRepo(repo) || !cs[0].online() {
		t.Fatalf("java_network: want the one networked build, got %d containers: %+v", len(cs), cs)
	}
	if strings.Contains(cs[0].argv, JVMToolsDir()) || slices.Contains(cs[0].flags, "COURSIER_MODE=offline") {
		t.Errorf("the networked build is given the JDK cache, or a coursier that may not fetch:\n%s", cs[0].argv)
	}
}

// A repository that names its own JVM (lsif-java.json) is not given the
// cached JDKs in place of it: with no network its build fails as it did,
// and nothing is fetched on its word.
func TestJavaRepositoryNamingItsJVMFetchesNothing(t *testing.T) {
	e, fr, repo, out := consentingJavaFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "lsif-java.json"), []byte(`{"jvm":"11"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: javaImage}, gradleProject, repo, out); err != nil {
		t.Fatal(err)
	}
	cs := javaContainers(t, fr.calls())
	if len(cs) != 1 || !cs[0].inRepo(repo) || cs[0].online() {
		t.Fatalf("want the one build with no network, got %d containers: %+v", len(cs), cs)
	}
}

// A persistent home that an earlier online run put a JDK in goes on being
// used: nothing is fetched a second time, and nothing hides it.
func TestJavaHomeThatHoldsAJDKIsUsedAsItIs(t *testing.T) {
	e, fr, repo, out := consentingJavaFixture(t)
	e.ContainerWorkcopy = true
	if err := os.MkdirAll(filepath.Join(JVMHomeDir(), ".cache", "coursier", "arc", "https"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: javaImage}, gradleProject, repo, out); err != nil {
		t.Fatal(err)
	}
	cs := javaContainers(t, fr.calls())
	if len(cs) != 1 || cs[0].online() || strings.Contains(cs[0].argv, JVMToolsDir()) {
		t.Fatalf("want the one offline build on the home as it is, got %d containers: %+v", len(cs), cs)
	}
}
