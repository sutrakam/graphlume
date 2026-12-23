package monorepo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func dirs(ms []Member) []string {
	var out []string
	for _, m := range ms {
		out = append(out, string(m.Ecosystem)+":"+m.Dir)
	}
	return out
}

func check(t *testing.T, sc Scope, inScope, exclude []string) {
	t.Helper()
	if got := dirs(sc.InScope); !reflect.DeepEqual(got, inScope) {
		t.Errorf("in scope = %v, want %v", got, inScope)
	}
	if !reflect.DeepEqual(sc.Exclude, exclude) {
		t.Errorf("exclude = %v, want %v", sc.Exclude, exclude)
	}
}

func TestResolveGoWork(t *testing.T) {
	root := tree(t, map[string]string{
		"go.work": "go 1.22\n\nuse (\n\t./services/orders\n\t./services/billing // billing\n\t./libs/money\n\t./libs/log\n\t../outside\n)\nuse ./tools\n",
		"services/orders/go.mod": "module example.com/orders\n\ngo 1.22\n\nrequire (\n\texample.com/money v0.0.0\n\tgithub.com/google/uuid v1.6.0 // indirect\n)\n" +
			"replace example.com/log => ../../libs/log\n",
		"services/billing/go.mod": "module example.com/billing\nrequire example.com/money v0.0.0\n",
		"libs/money/go.mod":       "module example.com/money\n",
		"libs/log/go.mod":         "module example.com/log\n",
		"tools/go.mod":            "module example.com/tools\n",
	})
	sc, err := Resolve(context.Background(), root, []string{"services/orders"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, sc,
		[]string{"go:libs/log", "go:libs/money", "go:services/orders"},
		[]string{"services/billing/**", "tools/**"})
	if !reflect.DeepEqual(sc.Manifests, []string{"go.work", "libs/log/go.mod", "libs/money/go.mod",
		"services/billing/go.mod", "services/orders/go.mod", "tools/go.mod"}) {
		t.Errorf("manifests = %v", sc.Manifests)
	}
}

func TestResolvePNPM(t *testing.T) {
	root := tree(t, map[string]string{
		"pnpm-workspace.yaml":                  "packages:\n  - 'apps/*'\n  - 'packages/**'\n  - '!**/fixtures/**'\n",
		"apps/web/package.json":                `{"name":"@acme/web","dependencies":{"@acme/ui":"workspace:*","react":"18.3.1"}}`,
		"apps/admin/package.json":              `{"name":"@acme/admin","dependencies":{"@acme/ui":"workspace:*"}}`,
		"packages/ui/package.json":             `{"name":"@acme/ui","peerDependencies":{"@acme/tokens":"workspace:^"}}`,
		"packages/tokens/package.json":         `{"name":"@acme/tokens"}`,
		"packages/unused/package.json":         `{"name":"@acme/unused"}`,
		"packages/fixtures/package.json":       `{"name":"@acme/fixtures"}`,
		"apps/web/node_modules/x/package.json": `{"name":"x"}`,
	})
	sc, err := Resolve(context.Background(), root, []string{"apps/web"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, sc,
		[]string{"pnpm:apps/web", "pnpm:packages/tokens", "pnpm:packages/ui"},
		[]string{"apps/admin/**", "packages/unused/**"})
}

func TestResolveMaven(t *testing.T) {
	root := tree(t, map[string]string{
		"pom.xml": `<project><groupId>com.acme</groupId><artifactId>parent</artifactId>
<modules><module>orders</module><module>billing</module><module>common</module><module>../escape</module></modules></project>`,
		"orders/pom.xml": `<project><parent><groupId>com.acme</groupId></parent><artifactId>orders</artifactId>
<dependencies><dependency><groupId>com.acme</groupId><artifactId>common</artifactId></dependency>
<dependency><groupId>org.slf4j</groupId><artifactId>slf4j-api</artifactId></dependency></dependencies></project>`,
		"billing/pom.xml": `<project><parent><groupId>com.acme</groupId></parent><artifactId>billing</artifactId></project>`,
		"common/pom.xml": `<project><parent><groupId>com.acme</groupId></parent><artifactId>common</artifactId>
<modules><module>util</module></modules></project>`,
		"common/util/pom.xml": `<project><groupId>com.acme</groupId><artifactId>util</artifactId></project>`,
	})
	sc, err := Resolve(context.Background(), root, []string{"orders"})
	if err != nil {
		t.Fatal(err)
	}
	// common/util is no dependency of orders, but it sits inside common,
	// which is in scope, so it is not excluded either.
	check(t, sc, []string{"maven:common", "maven:orders"}, []string{"billing/**"})
	if got := dirs(sc.Members); !reflect.DeepEqual(got, []string{"maven:billing", "maven:common", "maven:common/util", "maven:orders"}) {
		t.Errorf("members = %v; the ../escape module is outside the repository", got)
	}
}

func TestResolveBazel(t *testing.T) {
	root := tree(t, map[string]string{
		"MODULE.bazel":                  "module(name = \"acme\")\n",
		"BUILD.bazel":                   "",
		"services/orders/BUILD.bazel":   "go_library(name = \"orders\", deps = [\"//libs/money:money\", \":local\", \"@com_github_x//:x\"])\n",
		"services/billing/BUILD":        "go_library(name = \"billing\", deps = [\"//libs/money\"])\n",
		"libs/money/BUILD.bazel":        "go_library(name = \"money\", deps = [\"@//libs/round\"])\n",
		"libs/round/BUILD.bazel":        "go_library(name = \"round\")\n",
		"libs/unused/BUILD.bazel":       "go_library(name = \"unused\")\n",
		"bazel-out/k8/BUILD.bazel":      "",
		"services/orders/BUILD.missing": "",
	})
	sc, err := Resolve(context.Background(), root, []string{"services/orders"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, sc,
		[]string{"bazel:libs/money", "bazel:libs/round", "bazel:services/orders"},
		[]string{"libs/unused/**", "services/billing/**"})
}

// TestResolveRootInsideAndAboveMembers: a root inside a member brings that
// member in; a root above two members brings both; a member that contains
// something in scope is never excluded.
func TestResolveRootInsideAndAboveMembers(t *testing.T) {
	root := tree(t, map[string]string{
		"go.work":                    "use (\n\t./svc\n\t./svc/orders\n\t./svc/billing\n\t./lib\n)\n",
		"svc/go.mod":                 "module example.com/svc\n",
		"svc/orders/go.mod":          "module example.com/orders\n",
		"svc/billing/go.mod":         "module example.com/billing\n",
		"lib/go.mod":                 "module example.com/lib\n",
		"svc/orders/internal/x/x.go": "package x\n",
	})
	sc, err := Resolve(context.Background(), root, []string{"svc/orders/internal/x"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, sc, []string{"go:svc/orders"}, []string{"lib/**", "svc/billing/**"})

	sc, err = Resolve(context.Background(), root, []string{"svc"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, sc, []string{"go:svc", "go:svc/billing", "go:svc/orders"}, []string{"lib/**"})
}

// TestResolveStaysInsideTheRepository: roots and manifest paths that climb
// out of the repository are refused or ignored, and a symlinked manifest
// that points outside is not read.
func TestResolveStaysInsideTheRepository(t *testing.T) {
	outside := tree(t, map[string]string{"go.mod": "module example.com/secret\n"})
	root := tree(t, map[string]string{
		"go.work":    "use (\n\t./a\n\t./link\n\t../" + filepath.Base(outside) + "\n\t" + outside + "\n)\n",
		"a/go.mod":   "module example.com/a\n",
		"link/.keep": "",
	})
	if err := os.Symlink(filepath.Join(outside, "go.mod"), filepath.Join(root, "link", "go.mod")); err != nil {
		t.Fatal(err)
	}
	sc, err := Resolve(context.Background(), root, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := dirs(sc.Members); !reflect.DeepEqual(got, []string{"go:a"}) {
		t.Errorf("members = %v, want only go:a", got)
	}
	for _, bad := range []string{"../x", "/abs", `C:\x`, ".."} {
		if _, err := Resolve(context.Background(), root, []string{bad}); err == nil {
			t.Errorf("root %q was accepted", bad)
		}
	}
}

// TestResolveIsDeterministic: the same tree gives the same scope.
func TestResolveIsDeterministic(t *testing.T) {
	root := tree(t, map[string]string{
		"pnpm-workspace.yaml": "packages: ['p/*']\n",
		"p/a/package.json":    `{"name":"a","dependencies":{"b":"*","c":"*"}}`,
		"p/b/package.json":    `{"name":"b"}`,
		"p/c/package.json":    `{"name":"c"}`,
		"p/d/package.json":    `{"name":"d"}`,
		"go.work":             "use ./g\n",
		"g/go.mod":            "module g\n",
	})
	first, err := Resolve(context.Background(), root, []string{"p/a", "p/a/"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		again, err := Resolve(context.Background(), root, []string{"p/a"})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs:\n%+v\n%+v", i, first, again)
		}
	}
	check(t, first, []string{"pnpm:p/a", "pnpm:p/b", "pnpm:p/c"}, []string{"g/**", "p/d/**"})
}

// TestResolveReportsManifestsThatDoNotParse: a broken manifest declares no
// members and says so, instead of being taken as an empty workspace.
func TestResolveReportsManifestsThatDoNotParse(t *testing.T) {
	root := tree(t, map[string]string{
		"pnpm-workspace.yaml": "packages: [p/*\n",
		"pom.xml":             "<project><modules><module>a</module></modules></project>",
		"a/pom.xml":           "<project><artifactId>a</artifactId>",
		"go.work":             "use ./g\n",
		"g/go.mod":            "module g\n",
	})
	sc, err := Resolve(context.Background(), root, []string{"g"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Problems) != 2 || !strings.HasPrefix(sc.Problems[0], "a/pom.xml does not parse") ||
		!strings.HasPrefix(sc.Problems[1], "pnpm-workspace.yaml does not parse") {
		t.Fatalf("problems = %q", sc.Problems)
	}
	check(t, sc, []string{"go:g"}, nil)
}

// TestWorkspaceGlobLinearTime: a pnpm-workspace.yaml glob of forty "**"
// segments, checked against a directory forty deep, is decided in time
// linear in the two, not by trying every way to split the path between the
// "**" segments.
func TestWorkspaceGlobLinearTime(t *testing.T) {
	deep := strings.TrimSuffix(strings.Repeat("a/", 40), "/")
	globs := []string{
		strings.Repeat("**/", 40) + "zz",
		strings.Repeat("**/a*/", 40) + "zz",
	}
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		for i := 0; i < 40; i++ {
			// Every prefix of the deep directory, as the walk lists them.
			if matchAny(globs, strings.Join(strings.Split(deep, "/")[:i+1], "/")) {
				t.Error("a glob ending in zz matched a directory of a/a/...")
			}
		}
		done <- time.Since(start)
	}()
	select {
	case d := <-done:
		if d > 50*time.Millisecond {
			t.Errorf("matching took %v, want under 50ms", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("matching did not finish in 5s")
	}

	root := tree(t, map[string]string{
		"pnpm-workspace.yaml":      "packages:\n  - '" + strings.Repeat("**/", 40) + "pkg'\n",
		deep + "/pkg/package.json": `{"name":"deep"}`,
		"apps/web/package.json":    `{"name":"web"}`,
	})
	sc, err := Resolve(context.Background(), root, []string{"apps"})
	if err != nil {
		t.Fatal(err)
	}
	if got := dirs(sc.Members); len(got) != 1 || got[0] != "pnpm:"+deep+"/pkg" {
		t.Errorf("members = %v, want only the deep package", got)
	}
}

// TestWorkspaceGlobCap: a manifest listing more globs than MaxManifestGlobs
// declares nothing, and says so.
func TestWorkspaceGlobCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("packages:\n")
	for i := 0; i <= MaxManifestGlobs; i++ {
		b.WriteString("  - 'p" + strconv.Itoa(i) + "/*'\n")
	}
	root := tree(t, map[string]string{
		"pnpm-workspace.yaml":    b.String(),
		"p1/web/package.json":    `{"name":"web"}`,
		"p2/orders/package.json": `{"name":"orders"}`,
	})
	sc, err := Resolve(context.Background(), root, []string{"p1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Members) != 0 {
		t.Errorf("members = %v, want none from an over-long manifest", dirs(sc.Members))
	}
	if len(sc.Problems) != 1 || !strings.Contains(sc.Problems[0], "pnpm-workspace.yaml") ||
		!strings.Contains(sc.Problems[0], strconv.Itoa(MaxManifestGlobs)) {
		t.Errorf("problems = %q, want one naming the manifest and the limit", sc.Problems)
	}
}

// TestResolveHonoursContext: a cancelled context stops Resolve.
func TestResolveHonoursContext(t *testing.T) {
	root := tree(t, map[string]string{
		"pnpm-workspace.yaml":   "packages:\n  - 'apps/*'\n",
		"apps/web/package.json": `{"name":"web"}`,
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Resolve(ctx, root, []string{"apps"}); !errors.Is(err, context.Canceled) {
		t.Errorf("Resolve with a cancelled context = %v, want context.Canceled", err)
	}
}
