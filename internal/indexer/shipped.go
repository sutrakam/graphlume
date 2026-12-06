package indexer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ShippedMarker, at the root of a full edition's toolchains folder, lists
// every file in it with the size and SHA-256 it had when the edition was
// built and checked against the pins.
const ShippedMarker = ".graphlume-toolchains.json"

type shippedFile struct {
	Path   string `json:"path"` // slash-separated, under the folder
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type shippedManifest struct {
	Platform string        `json:"platform"`
	Files    []shippedFile `json:"files"`
}

// shippedRoot is the read-only toolchains folder a full edition ships beside
// its binary, <bin>/../share/graphlume/toolchains, from the binary's real
// path (Homebrew and Scoop reach it through a link). A variable for tests.
var shippedRoot = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Join(filepath.Dir(filepath.Dir(exe)), "share", "graphlume", "toolchains")
}

// ShippedRoot is where this binary looks for a full edition's toolchains.
func ShippedRoot() string { return shippedRoot() }

// shipped is the marker as read once per process: the folder, and each
// <tool>@<version> directory whose every listed file is present at its
// recorded size. Contents are not hashed here; doctor --verify-toolchains
// does that on demand.
var shipped struct {
	once sync.Once
	root string
	dirs map[string]bool
}

func shippedToolchains() (string, map[string]bool) {
	shipped.once.Do(func() {
		root := shippedRoot()
		if root == "" {
			return
		}
		m, err := readShippedManifest(root)
		if err != nil || m.Platform != hostPlatform() {
			return
		}
		ok, bad := map[string]bool{}, map[string]bool{}
		for _, f := range m.Files {
			top, _, _ := strings.Cut(f.Path, "/")
			fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f.Path)))
			if err != nil || !fi.Mode().IsRegular() || fi.Size() != f.Size {
				bad[top] = true
				continue
			}
			ok[top] = true
		}
		for d := range bad {
			delete(ok, d)
		}
		shipped.root, shipped.dirs = root, ok
	})
	return shipped.root, shipped.dirs
}

// ShippedToolchainsDir is the full edition's toolchains folder when this
// binary has a usable one, else "".
func ShippedToolchainsDir() string {
	root, dirs := shippedToolchains()
	if len(dirs) == 0 {
		return ""
	}
	return root
}

func readShippedManifest(root string) (shippedManifest, error) {
	var m shippedManifest
	b, err := os.ReadFile(filepath.Join(root, ShippedMarker)) //nolint:gosec // G304: the folder beside our own binary
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s: %w", ShippedMarker, err)
	}
	for _, f := range m.Files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return shippedManifest{}, fmt.Errorf("%s lists %q, outside its folder", ShippedMarker, f.Path)
		}
	}
	return m, nil
}

// findToolchainDir is where a pinned toolchain is looked up:
// GRAPHLUME_TOOLCHAIN_DIR when it holds it, then the full edition's folder,
// then where installs go (ToolchainDir). Installs never use the shipped one.
func findToolchainDir(ix Indexer, version string) string {
	name := string(ix) + "@" + version
	if v := strings.TrimSpace(os.Getenv(ToolchainDirEnv)); v != "" {
		if fi, err := os.Stat(filepath.Join(v, name)); err == nil && fi.IsDir() {
			return filepath.Join(v, name)
		}
	}
	if root, dirs := shippedToolchains(); dirs[name] {
		return filepath.Join(root, name)
	}
	return ToolchainDir(ix, version)
}
