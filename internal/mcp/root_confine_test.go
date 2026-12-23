package mcp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/multirepo"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// confineFixture is a server for self whose registry also holds other, a
// repository beside it, and member, a repository checked out inside it.
type confineFixture struct {
	self, other, member string
	sess                *sdk.ClientSession
	mu                  sync.Mutex
	built               []string
}

func (f *confineFixture) opened() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.built...)
}

func newConfineFixture(t *testing.T, allowAny bool, deps ...func(*Deps)) *confineFixture {
	t.Helper()
	parent := t.TempDir()
	f := &confineFixture{
		self:  filepath.Join(parent, "self"),
		other: filepath.Join(parent, "other"),
	}
	f.member = filepath.Join(f.self, "services", "api")
	for _, d := range []string{f.self, f.other, f.member} {
		if err := os.MkdirAll(filepath.Join(d, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pool := multirepo.NewPool(multirepo.RuntimePoolConfig{}, func(_ context.Context, root string) (*multirepo.Runtime, error) {
		f.mu.Lock()
		f.built = append(f.built, root)
		f.mu.Unlock()
		return &multirepo.Runtime{Value: fakeRootCaller{root: root}}, nil
	})
	t.Cleanup(pool.Close)
	f.sess = rootTestServerWith(t, &RootRouter{
		Self:       multirepo.CanonicalPath(f.self),
		Registered: func() []string { return []string{f.self, f.other, f.member} },
		Pool:       pool,
		AllowAny:   allowAny,
	}, deps...)
	return f
}

func (f *confineFixture) ask(t *testing.T, root string) string {
	t.Helper()
	return resultText(callTool(t, f.sess, "callers", map[string]any{"name": "x", "root": root}))
}

// D15: a one-project server answers `root` only for its own project. Another
// registered repository, reached by its path, by a symlink inside the
// project or by a `..` out of it, is refused before anything is opened for
// it, and the refusal names what is allowed and the opt-in.
func TestRootConfinedToOwnProject(t *testing.T) {
	parallelTest(t)
	f := newConfineFixture(t, false, func(d *Deps) { d.SessionMode = SessionModeStdio })

	link := filepath.Join(f.self, "vendor-link")
	if err := os.Symlink(f.other, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	sep := string(filepath.Separator)
	escapes := map[string]string{
		"other repository": f.other,
		"symlink escape":   link,
		"dot-dot escape":   f.self + sep + ".." + sep + filepath.Base(f.other),
		"dot-dot member":   f.member + sep + ".." + sep + ".." + sep + ".." + sep + "other",
	}
	for name, root := range escapes {
		text := f.ask(t, root)
		if !strings.Contains(text, "outside the project") {
			t.Errorf("%s (%s) was not refused:\n%s", name, root, text)
			continue
		}
		if strings.Contains(text, "answered") {
			t.Errorf("%s was answered by another runtime:\n%s", name, text)
		}
		if !strings.Contains(text, multirepo.CanonicalPath(f.self)) {
			t.Errorf("%s: the refusal does not name the allowed root:\n%s", name, text)
		}
		if !strings.Contains(text, "--allow-any-root") || !strings.Contains(text, "serve.allow_any_root") {
			t.Errorf("%s: the refusal does not name the opt-in:\n%s", name, text)
		}
	}
	if got := f.opened(); len(got) != 0 {
		t.Errorf("refused roots opened runtimes: %v", got)
	}
}

// The server's own root, spelled any way that reaches it, is answered here;
// a registered repository checked out inside it (a workspace member) is
// answered by its own runtime.
func TestRootOwnProjectAndMembersAnswered(t *testing.T) {
	parallelTest(t)
	f := newConfineFixture(t, false)
	sep := string(filepath.Separator)

	for _, root := range []string{f.self, f.member + sep + ".." + sep + ".."} {
		if text := f.ask(t, root); strings.Contains(text, "answered") || strings.Contains(text, "outside the project") {
			t.Errorf("own root %s was not answered here:\n%s", root, text)
		}
	}
	text := f.ask(t, f.member)
	if !strings.Contains(text, "answered callers from "+multirepo.CanonicalPath(f.member)) {
		t.Errorf("a workspace member was not answered by its runtime:\n%s", text)
	}
	// A symlink inside the project to one of its own members stays inside.
	link := filepath.Join(f.self, "api-link")
	if err := os.Symlink(f.member, link); err == nil {
		if text := f.ask(t, link); !strings.Contains(text, "answered callers from "+multirepo.CanonicalPath(f.member)) {
			t.Errorf("a symlink to a member was not answered by the member:\n%s", text)
		}
	}
	if got := f.opened(); len(got) != 1 || got[0] != multirepo.CanonicalPath(f.member) {
		t.Errorf("opened %v; want only the member", got)
	}
}

// On a case-insensitive file system (macOS, Windows by default) the own
// root spelled in another case is the own root, answered here rather than
// opened a second time.
func TestRootOwnProjectOtherCase(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("case-insensitive file systems are a darwin and windows default")
	}
	f := newConfineFixture(t, false)
	upper := filepath.Join(filepath.Dir(f.self), "SELF")
	if _, err := os.Stat(upper); err != nil {
		t.Skipf("this volume is case-sensitive: %v", err)
	}
	if text := f.ask(t, upper); strings.Contains(text, "answered") || strings.Contains(text, "outside the project") || strings.Contains(text, "UNKNOWN") {
		t.Errorf("own root in another case was not answered here:\n%s", text)
	}
	other := filepath.Join(filepath.Dir(f.other), "OTHER")
	if text := f.ask(t, other); !strings.Contains(text, "outside the project") {
		t.Errorf("another repository in another case was not refused:\n%s", text)
	}
	if got := f.opened(); len(got) != 0 {
		t.Errorf("opened %v; want none", got)
	}
}

// A linked worktree of the server's own repository is the same project.
func TestRootOwnLinkedWorktreeAnswered(t *testing.T) {
	parallelTest(t)
	f := newConfineFixture(t, false)
	wt := filepath.Join(filepath.Dir(f.self), "self-wt")
	admin := filepath.Join(f.self, ".git", "worktrees", "wt")
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte(filepath.Join(wt, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+admin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text := f.ask(t, wt); !strings.Contains(text, "answered callers from "+multirepo.CanonicalPath(wt)) {
		t.Errorf("a linked worktree of the own repository was not answered:\n%s", text)
	}
	// A worktree of the other repository is another project.
	owt := filepath.Join(filepath.Dir(f.self), "other-wt")
	oadmin := filepath.Join(f.other, ".git", "worktrees", "owt")
	if err := os.MkdirAll(oadmin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(owt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oadmin, "gitdir"), []byte(filepath.Join(owt, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(owt, ".git"), []byte("gitdir: "+oadmin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text := f.ask(t, owt); !strings.Contains(text, "outside the project") {
		t.Errorf("a worktree of another repository was not refused:\n%s", text)
	}
}

// A folder the client opened (the roots a stdio client declares) is part of
// what the server answers for.
func TestRootClientFolderAnswered(t *testing.T) {
	parallelTest(t)
	var f *confineFixture
	f = newConfineFixture(t, false, func(d *Deps) {
		d.Roots = func() []RootInfo { return []RootInfo{{Path: f.other, Name: "other"}} }
	})
	if text := f.ask(t, f.other); !strings.Contains(text, "answered callers from "+multirepo.CanonicalPath(f.other)) {
		t.Errorf("a folder the client opened was not answered:\n%s", text)
	}
}

// Over HTTP the refusal does not quote the server's own checkout path.
func TestRootRefusalOverHTTPHidesPath(t *testing.T) {
	parallelTest(t)
	f := newConfineFixture(t, false, func(d *Deps) { d.SessionMode = SessionModeHTTP })
	text := f.ask(t, f.other)
	if !strings.Contains(text, "outside the project") {
		t.Fatalf("not refused:\n%s", text)
	}
	if strings.Contains(text, multirepo.CanonicalPath(f.self)) {
		t.Errorf("an HTTP refusal quotes the server's checkout:\n%s", text)
	}
}

// With the opt-in (serve --allow-any-root, serve.allow_any_root) any
// registered repository is answered, as before; an unregistered one is
// still refused.
func TestRootAllowAnyOptIn(t *testing.T) {
	parallelTest(t)
	f := newConfineFixture(t, true)
	if text := f.ask(t, f.other); !strings.Contains(text, "answered callers from "+multirepo.CanonicalPath(f.other)) {
		t.Errorf("with the opt-in another registered repository was not answered:\n%s", text)
	}
	if text := f.ask(t, t.TempDir()); !strings.Contains(text, "not a registered repository") {
		t.Errorf("with the opt-in an unregistered root was not refused:\n%s", text)
	}
}

// ConfineRoot is the rule itself, without a server.
func TestConfineRoot(t *testing.T) {
	parallelTest(t)
	parent := t.TempDir()
	self, other := filepath.Join(parent, "self"), filepath.Join(parent, "selfish")
	for _, d := range []string{self, other, filepath.Join(self, "a", "b")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]bool{
		self:                             true,
		filepath.Join(self, "a", "b"):    true,
		filepath.Join(self, "missing"):   true,
		other:                            false, // shares a name prefix only
		parent:                           false,
		self + "/a/../../selfish":        false,
		filepath.Join(parent, "missing"): false,
	}
	for root, want := range cases {
		if got := ConfineRoot(self, nil, root); got != want {
			t.Errorf("ConfineRoot(%s) = %v, want %v", root, got, want)
		}
	}
}

// The confinement refusal is guidance that leads UNKNOWN, like the
// unknown-root one.
func TestRootRefusalLeadsUnknown(t *testing.T) {
	parallelTest(t)
	f := newConfineFixture(t, false)
	if first := firstLine(f.ask(t, f.other)); !strings.HasPrefix(first, leadUnknown) || !strings.Contains(first, "outside the project") {
		t.Errorf("first line = %q", first)
	}
}
