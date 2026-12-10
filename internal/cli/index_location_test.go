package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"

	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
)

// foreignCheckout makes a read-only git checkout with an origin and points
// HOME and the shared store at temp directories.
func foreignCheckout(t *testing.T) (root, store string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root can write a read-only directory")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root = t.TempDir()
	repo, err := gogit.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{"https://example.com/team/shared.git"}}); err != nil {
		t.Fatal(err)
	}
	store = filepath.Join(home, ".graphlume", "stores")
	prev := sharedstore.BaseDir
	sharedstore.BaseDir = func() string { return store }
	t.Cleanup(func() { sharedstore.BaseDir = prev; _ = os.Chmod(root, 0o755) })
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	return root, store
}

func withIndexLocation(t *testing.T, v string) {
	t.Helper()
	prev := indexLocation
	indexLocation = func() string { return v }
	t.Cleanup(func() { indexLocation = prev })
}

// TestSharedCheckoutUsesUserLocation: with index.location: user, a checkout
// this user cannot write keeps its index under ~/.graphlume/stores/<key>.
func TestSharedCheckoutUsesUserLocation(t *testing.T) {
	root, store := foreignCheckout(t)

	withIndexLocation(t, "user")
	got := projectIndexPath(root)
	if !strings.HasPrefix(got, store+string(filepath.Separator)) || filepath.Base(got) != IndexFile {
		t.Fatalf("index at %s, want under %s", got, store)
	}

	withIndexLocation(t, "")
	if got := projectIndexPath(root); got != filepath.Join(root, IndexDir, IndexFile) {
		t.Errorf("default location: index at %s, want in the checkout", got)
	}

	// A checkout this user can write stays put even with location: user.
	withIndexLocation(t, "user")
	own := t.TempDir()
	if got := projectIndexPath(own); got != filepath.Join(own, IndexDir, IndexFile) {
		t.Errorf("own checkout: index at %s, want in the checkout", got)
	}
}

// TestNoWriteToForeignCheckout: resolving and creating the index of a foreign
// checkout leaves the checkout untouched.
func TestNoWriteToForeignCheckout(t *testing.T) {
	root, _ := foreignCheckout(t)
	withIndexLocation(t, "user")

	p := projectIndexPath(root)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatalf("create the user-location directory: %v", err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatalf("write the index: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Errorf("the checkout has a %s directory (err %v)", IndexDir, err)
	}
}
