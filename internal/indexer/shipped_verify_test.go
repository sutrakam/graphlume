package indexer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// M5: --verify-toolchains judges the marker as well as the files.
func TestVerifyShippedToolchainsRefusesABadMarker(t *testing.T) {
	write := func(t *testing.T, body string) string {
		root := t.TempDir()
		writeShippedFile(t, root, "tool@1/bin/tool", "abc")
		if err := os.WriteFile(filepath.Join(root, ShippedMarker), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return root
	}
	for name, body := range map[string]string{
		"corrupt":        "{not json",
		"traversal":      `{"platform":"` + hostPlatform() + `","files":[{"path":"../x","size":1,"sha256":"00"}]}`,
		"no files":       `{"platform":"` + hostPlatform() + `","files":[]}`,
		"other platform": `{"platform":"plan9/mips","files":[{"path":"tool@1/bin/tool","size":3,"sha256":"00"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := VerifyShippedToolchains(write(t, body))
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("err = %v, want a marker that is refused (not a missing one)", err)
			}
		})
	}
	if _, err := VerifyShippedToolchains(t.TempDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no marker: err = %v, want fs.ErrNotExist", err)
	}
}

// M5: a listed file replaced by a link is changed, even when the link leads
// to bytes that match.
func TestVerifyShippedToolchainsDoesNotFollowLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	root := t.TempDir()
	writeShippedFile(t, root, "tool@1/bin/tool", "abc")
	if err := WriteShippedManifest(root, hostPlatform()); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(elsewhere, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "tool@1", "bin", "tool")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, p); err != nil {
		t.Fatal(err)
	}
	if bad, err := VerifyShippedToolchains(root); err != nil || len(bad) != 1 {
		t.Fatalf("bad = %v, err = %v; want the link named", bad, err)
	}
}
