package cli

import (
	stdctx "context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

func registryEntry(t *testing.T, id string) multirepo.ProjectEntry {
	t.Helper()
	home, _ := os.UserHomeDir()
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := multirepo.FindProjectByID(reg, id)
	if !ok {
		t.Fatalf("%s not in the registry", id)
	}
	return *p
}

// A project that moved on disk keeps its ID, and so its attachment.
func TestUIRelocate(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // a moved directory is pruned by any registration in a shared home
	old := hubRepo(t, "relocate-old")
	id := registered(t, old, "relocate-old")
	if _, err := runUICommand(t, t.TempDir(), "attach", id); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "relocate-new")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	if out, err := runUICommand(t, t.TempDir(), "relocate", id, moved); err != nil {
		t.Fatalf("relocate: %v\n%s", err, out)
	}
	p := registryEntry(t, id)
	if multirepo.CanonicalPath(p.RootPath) != multirepo.CanonicalPath(moved) {
		t.Errorf("root %q, want %q", p.RootPath, moved)
	}
	if !strings.HasPrefix(multirepo.CanonicalPath(p.DBPath), multirepo.CanonicalPath(moved)) && p.DBPath != "" {
		t.Errorf("db path %q was not moved with the root", p.DBPath)
	}
	if !attachedIDs(t).IsAttached(id) {
		t.Error("relocate lost the attachment")
	}
	// A missing directory, and a directory another project owns, are refused.
	if _, err := runUICommand(t, t.TempDir(), "relocate", id, filepath.Join(moved, "nope")); err == nil {
		t.Error("relocate to a missing directory succeeded")
	}
	other := hubRepo(t, "relocate-other")
	registered(t, other, "relocate-other")
	if _, err := runUICommand(t, t.TempDir(), "relocate", id, other); err == nil {
		t.Error("relocate onto another project's directory succeeded")
	}
}

func gitRepoWithOrigin(t *testing.T, name, origin string) string {
	t.Helper()
	dir := hubRepo(t, name)
	gitRun(t, dir, "init", "-q")
	gitRun(t, dir, "remote", "add", "origin", origin)
	gitRun(t, dir, "commit", "-q", "--allow-empty", "-m", "root")
	return dir
}

// A repository seen at a new path, with the origin and root commit of a
// registered project whose directory is gone, is offered the old identity.
func TestUIRebindsSameRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := stdctx.Background()
	home, _ := os.UserHomeDir()
	old := gitRepoWithOrigin(t, "rebind-old", "https://example.com/acme/rebind.git")
	oid, orc := repoIdentity(ctx, old)
	if oid == "" || orc == "" {
		t.Fatalf("identity not read: %q %q", oid, orc)
	}
	id := registered(t, old, "rebind-old")
	if err := multirepo.MutateGlobalRegistry(ctx, home, func(r *multirepo.GlobalRegistry) error {
		p, _ := multirepo.FindProjectByID(r, id)
		p.Origin, p.RootCommit = oid, orc
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The clone is not offered while the old directory still exists.
	fresh := gitRepoWithOrigin(t, "rebind-new", "https://example.com/acme/rebind.git")
	if c := rebindCandidate(ctx, home, fresh); c != nil {
		t.Fatalf("offered %s while %s still exists", c.ID, old)
	}
	moved := filepath.Join(t.TempDir(), "rebind-moved")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	c := rebindCandidate(ctx, home, moved)
	if c == nil || c.ID != id {
		t.Fatalf("candidate = %v, want %s", c, id)
	}
	// Declined: nothing changes. Accepted: the project moves.
	var out strings.Builder
	if offerRebind(ctx, home, moved, c, strings.NewReader("n\n"), &out) {
		t.Error("declined offer rebound")
	}
	if !offerRebind(ctx, home, moved, c, strings.NewReader("y\n"), &out) {
		t.Fatalf("accepted offer did not rebind: %s", out.String())
	}
	if p := registryEntry(t, id); multirepo.CanonicalPath(p.RootPath) != multirepo.CanonicalPath(moved) {
		t.Errorf("root %q, want %q", p.RootPath, moved)
	}
}

// The registry never holds a credential from the origin URL: only a hash of
// the normalised origin is kept, and the https-with-token and ssh spellings
// of one repository hash alike.
func TestRepoIdentityKeepsNoCredential(t *testing.T) {
	ctx := stdctx.Background()
	withToken := gitRepoWithOrigin(t, "ident-token", "https://alice:s3cr3t-token@Example.com/acme/rebind.git")
	ssh := gitRepoWithOrigin(t, "ident-ssh", "git@example.com:acme/rebind")
	a, _ := repoIdentity(ctx, withToken)
	b, _ := repoIdentity(ctx, ssh)
	if a == "" || strings.Contains(a, "s3cr3t") || strings.Contains(a, "alice") || strings.Contains(a, "example.com") {
		t.Errorf("origin key %q is empty or carries the URL", a)
	}
	if a != b {
		t.Errorf("one repository, two keys: %q and %q", a, b)
	}
}

// A shallow clone's first reachable commit is its boundary, which differs
// clone to clone, so it is not recorded as the root commit.
func TestRepoIdentityShallowHasNoRootCommit(t *testing.T) {
	ctx := stdctx.Background()
	src := gitRepoWithOrigin(t, "ident-src", "https://example.com/acme/shallow.git")
	gitRun(t, src, "commit", "-q", "--allow-empty", "-m", "second")
	dst := filepath.Join(t.TempDir(), "ident-shallow")
	gitRun(t, src, "clone", "-q", "--depth", "1", "file://"+src, dst)
	if _, rc := repoIdentity(ctx, dst); rc != "" {
		t.Errorf("shallow clone recorded root commit %q", rc)
	}
	if _, rc := repoIdentity(ctx, src); rc == "" {
		t.Error("full clone recorded no root commit")
	}
}

// Indexing reuses the root commit the registry already holds rather than
// walking the history again.
func TestUpdateProjectRegistryReusesRootCommit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := stdctx.Background()
	home, _ := os.UserHomeDir()
	root := gitRepoWithOrigin(t, "ident-cache", "https://example.com/acme/cache.git")
	id := registered(t, root, "ident-cache")
	const cached = "0000000000000000000000000000000000000001"
	if err := multirepo.MutateGlobalRegistry(ctx, home, func(r *multirepo.GlobalRegistry) error {
		p, _ := multirepo.FindProjectByID(r, id)
		p.RootCommit = cached
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	updateProjectRegistry(ctx, root, "ident-cache", filepath.Join(root, ".graphlume", "index.db"), "", nil)
	p := registryEntry(t, id)
	if p.RootCommit != cached {
		t.Errorf("root commit %q, want the cached %q", p.RootCommit, cached)
	}
	if p.Origin == "" {
		t.Error("origin key not recorded")
	}
}
