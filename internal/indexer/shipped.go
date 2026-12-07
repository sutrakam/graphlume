package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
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

// isShipped reports whether path is inside the full edition's toolchains
// folder.
func isShipped(path string) bool {
	root := ShippedToolchainsDir()
	if root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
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
		if fi, err := os.Stat(filepath.Join(v, name)); err == nil && fi.IsDir() { //nolint:gosec // G703: the toolchain dir the user set, plus a pinned name@version
			return filepath.Join(v, name)
		}
	}
	if root, dirs := shippedToolchains(); dirs[name] {
		return filepath.Join(root, name)
	}
	return ToolchainDir(ix, version)
}

// WriteShippedManifest records every file under root (but the marker) with
// its size and SHA-256, for platform.
func WriteShippedManifest(root, platform string) error {
	m := shippedManifest{Platform: platform}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ShippedMarker {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", rel)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		sum, err := download.SHA256File(p)
		if err != nil {
			return err
		}
		m.Files = append(m.Files, shippedFile{Path: rel, Size: fi.Size(), SHA256: sum})
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, ShippedMarker), b, 0o644) //nolint:gosec // G306: read by every user of the edition
}

// VerifyShippedToolchains re-hashes every file root's marker lists and
// returns those missing or changed. A file that is not a regular file (a
// link, wherever it leads) counts as changed. The error wraps
// fs.ErrNotExist when there is no marker; any other error is a marker that
// cannot be trusted: unreadable, listing a path outside the folder or no
// files at all, or made for another platform.
func VerifyShippedToolchains(root string) (bad []string, err error) {
	m, err := readShippedManifest(root)
	if err != nil {
		return nil, err
	}
	if len(m.Files) == 0 {
		return nil, fmt.Errorf("%s lists no files", ShippedMarker)
	}
	if m.Platform != hostPlatform() {
		return nil, fmt.Errorf("%s is for %s; this machine is %s", ShippedMarker, m.Platform, hostPlatform())
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	for _, f := range m.Files {
		if !shippedFileMatches(r, f) {
			bad = append(bad, f.Path)
		}
	}
	return bad, nil
}

// shippedFileMatches reports whether f is a regular file under r with the
// recorded size and SHA-256. Nothing is followed out of the folder.
func shippedFileMatches(r *os.Root, f shippedFile) bool {
	name := filepath.FromSlash(f.Path)
	fi, err := r.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != f.Size {
		return false
	}
	fh, err := r.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = fh.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, fh); err != nil {
		return false
	}
	return download.EqualHex(hex.EncodeToString(h.Sum(nil)), f.SHA256)
}

// StageToolchains installs pack, for the platform its manifest names, into
// dest (which must not exist) and writes the marker there: the
// share/graphlume/toolchains folder of a full edition. Every file is checked
// against this binary's pins exactly as `indexers install --from` checks it.
// On failure dest is removed.
func (p *Provisioner) StageToolchains(ctx context.Context, pack, dest string) ([]string, error) {
	platform, err := packPlatformOf(pack)
	if err != nil {
		return nil, err
	}
	if err := ValidPackPlatform(platform); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(dest); err == nil {
		return nil, fmt.Errorf("%s exists; stage into a new folder", dest)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil { //nolint:gosec // G301: read by every user of the edition
		return nil, err
	}
	fail := func(err error) ([]string, error) { _ = os.RemoveAll(dest); return nil, err }
	restore := setStageRoot(dest)
	q := *p
	q.Platform = platform
	done, err := q.InstallFromBundle(ctx, pack)
	restore()
	if err != nil {
		return fail(err)
	}
	if len(done) == 0 {
		return fail(fmt.Errorf("%s installed nothing for %s", pack, platform))
	}
	if err := openToAll(dest); err != nil {
		return fail(err)
	}
	if err := WriteShippedManifest(dest, platform); err != nil {
		return fail(err)
	}
	return done, nil
}

// openToAll makes a staged folder readable by every user: installs into a
// user's own toolchain directory are private to that user, but a full
// edition's folder is shared (a container image runs as its own user, a
// package manager's prefix serves every account). Directories and
// executables become 0755, other files 0644; links are left as they are.
func openToAll(root string) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if d.IsDir() || fi.Mode().Perm()&0o100 != 0 {
			mode = 0o755
		}
		return os.Chmod(p, mode) //nolint:gosec // G302: read by every user of the edition
	})
}

// Managed reports whether this copy is one GraphLume installed itself: in its
// toolchains folder, ~/.graphlume/bin or its npm prefix. LookPath searches
// those folders as well as PATH, so a copy it finds is not always one the
// user put on PATH.
func (i Installed) Managed() bool {
	if i.Path == "" || i.Shipped {
		return false
	}
	for _, root := range []string{ToolchainsDir(), GraphlumeBinDir(), NPMPrefixDir()} {
		if root == "" {
			continue
		}
		if rel, err := filepath.Rel(root, i.Path); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}
