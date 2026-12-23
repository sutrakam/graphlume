package proofcache

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestKeyOfIsTheFirst16HexDigitsOfSHA256(t *testing.T) {
	for in, want := range map[string]string{"/repo": "816fc349d3faebf8", "": "e3b0c44298fc1c14"} {
		if got := KeyOf(in); got != want {
			t.Errorf("KeyOf(%q) = %q, want %q", in, got, want)
		}
	}
	if first, again := KeyOf("/repo"), KeyOf("/repo"); first != again {
		t.Error("KeyOf is not stable")
	}
	if KeyOf("/repo") == KeyOf("/repo/") {
		t.Error("KeyOf does not clean its input; Dir must, and does, before keying")
	}
}

func TestLanguageFamily(t *testing.T) {
	want := map[string][]string{
		"typescript": {"javascript", "jsx", "svelte", "tsx", "typescript", "vue"},
		"python":     {"python"},
		"java":       {"java", "kotlin", "scala"},
		"go":         {"go"},
		"cpp":        {"c", "cpp"},
		"rust":       {"rust"},
		"csharp":     {"c_sharp", "csharp"},
		"ruby":       {"ruby"},
	}
	for lang, w := range want {
		var got []string
		for l, ok := range LanguageFamily(lang) {
			if ok {
				got = append(got, l)
			}
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(w, ",") {
			t.Errorf("LanguageFamily(%q) = %v, want %v", lang, got, w)
		}
	}
	for _, lang := range []string{"php", "dart", "swift", "", "TypeScript"} {
		if fam := LanguageFamily(lang); fam != nil {
			t.Errorf("LanguageFamily(%q) = %v, want nil: no compiler indexer covers it", lang, fam)
		}
	}
}

func TestDirHonoursAnAbsoluteOverrideOnly(t *testing.T) {
	o := t.TempDir()
	t.Setenv(Env, o+string(filepath.Separator)+".")
	got, err := Dir("/anything")
	if err != nil || got != filepath.Clean(o) {
		t.Errorf("Dir with %s=%s = %q, %v; want %q", Env, o, got, err, filepath.Clean(o))
	}
	t.Setenv(Env, filepath.Join("relative", "dir"))
	if _, err := Dir("/anything"); err == nil || !strings.Contains(err.Error(), "must be an absolute path") {
		t.Errorf("a relative override: err = %v, want a refusal", err)
	}
}

func TestDirKeysTheResolvedRoot(t *testing.T) {
	t.Setenv(Env, "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "local"))
	base, err := Base()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(base) != "scip" || filepath.Base(filepath.Dir(base)) != "graphlume" {
		t.Errorf("Base() = %q, want <cache>/graphlume/scip", base)
	}
	root := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Dir(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, KeyOf(resolved)); got != want {
		t.Errorf("Dir(%s) = %s, want %s", root, got, want)
	}
	viaLink, err := Dir(link)
	if err != nil {
		t.Fatal(err)
	}
	if viaLink != got {
		t.Errorf("Dir(%s) = %s but Dir(%s) = %s: a symlinked root must share its target's cache", link, viaLink, root, got)
	}
}

func TestBaseIgnoresTheOverride(t *testing.T) {
	o := t.TempDir()
	t.Setenv(Env, o)
	base, err := Base()
	if err != nil {
		t.Fatal(err)
	}
	if base == o || filepath.Base(base) != "scip" {
		t.Errorf("Base() = %q with %s=%q; clean --global must never be pointed at the override", base, Env, o)
	}
}

func TestCachedSidecarDecodesOncePerVersion(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.key")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"language":"go","dir":".","files":{"a.go":"h1"}}`)
	before := Decodes()
	rec, ok := cachedSidecar(p)
	if !ok || rec.Language != "go" || rec.Files["a.go"] != "h1" {
		t.Fatalf("first read = %+v, %v", rec, ok)
	}
	if _, ok := cachedSidecar(p); !ok {
		t.Fatal("second read not ok")
	}
	if n := Decodes() - before; n != 1 {
		t.Errorf("decoded %d times for two reads of one version, want 1", n)
	}
	write(`{"language":"python","files":{"b.py":"h2"}}`)
	rec, ok = cachedSidecar(p)
	if !ok || rec.Language != "python" {
		t.Fatalf("after a rewrite = %+v, %v", rec, ok)
	}
	if n := Decodes() - before; n != 2 {
		t.Errorf("decoded %d times after a rewrite, want 2", n)
	}
	write(`not json`)
	if _, ok := cachedSidecar(p); ok {
		t.Error("an undecodable sidecar reads as ok")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, ok := cachedSidecar(p); ok {
		t.Error("a removed sidecar reads as ok")
	}
}

// Pending answers nil before it touches the registry when there is nothing
// to compare: no paths, no root, or a cache directory with no sidecar.
func TestPendingWithNothingToCompareMarksNothing(t *testing.T) {
	ctx := context.Background()
	t.Setenv(Env, t.TempDir())
	root := t.TempDir()
	for _, c := range []struct {
		name  string
		root  string
		paths []string
	}{
		{"no paths", root, nil},
		{"no root", "", []string{"a.go"}},
		{"empty cache directory", root, []string{"a.go"}},
	} {
		got, err := Pending(ctx, nil, 1, c.root, c.paths)
		if err != nil || got != nil {
			t.Errorf("%s: Pending = %v, %v; want nil, nil", c.name, got, err)
		}
	}
}
