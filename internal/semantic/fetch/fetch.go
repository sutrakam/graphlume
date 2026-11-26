// Package fetch obtains the semantic search model: from the per-user cache,
// from a pre-seeded directory, or (only with the user's consent) by
// downloading the pinned asset through the shared download path.
//
// It is a separate package from internal/semantic on purpose. Loading and
// running the model never touches the network (tests/architecture enforces
// that for internal/semantic); this package is the one place that may, and
// nothing in internal/mcp may import it, so no agent can enable semantic
// search or cause a download.
//
// Two entry points with different powers:
//
//   - Enable is the consent flow behind `init` and `semantic enable`: it may
//     ask, download and record consent in the user config.
//   - Locate is the runtime path behind `index`, `context` and `search`: it
//     reads the consent and the cache and never dials.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// MirrorEnv names a base URL to download pinned assets from instead of the
// release: <mirror>/<asset name>. The pinned SHA-256 and size still apply.
const MirrorEnv = "GRAPHLUME_MODEL_MIRROR"

var (
	// ErrNotConsented means the user config holds no consent for this exact
	// asset: semantic search was never enabled, was disabled, or was enabled
	// for an asset a newer GraphLume no longer pins.
	ErrNotConsented = errors.New("semantic search is not enabled for this model")

	// ErrNotCached means consent exists but the asset is not in the cache.
	ErrNotCached = errors.New("semantic model is not in the cache")

	// ErrModelMismatch means a cached or pre-seeded file is not the pinned
	// asset.
	ErrModelMismatch = errors.New("semantic model file does not match its pin")
)

// Source says where an asset came from.
type Source string

const (
	SourceCache    Source = "cache"
	SourceDownload Source = "download"
	SourceMirror   Source = "mirror"
	SourceModelDir Source = "model-dir"
)

// Options says which model and where to look.
type Options struct {
	Pin semantic.Pin
	// CacheDir is the model cache; empty means DefaultCacheDir().
	CacheDir string
	// ModelDir is --model-dir: a directory holding <asset name>, verified
	// and installed into the cache without the network.
	ModelDir string
	// Mirror is a base URL; empty means $GRAPHLUME_MODEL_MIRROR, and if
	// that is empty too, the pinned release.
	Mirror string
	// Offline forbids the network, as GRAPHLUME_OFFLINE=1 also does.
	Offline bool
	// UserConfig is the user config file consent is read from and written
	// to; empty means config.UserConfigPath().
	UserConfig string
}

// Result is a verified asset in the cache.
type Result struct {
	Path   string
	Source Source
	// URL is what was downloaded, empty when nothing was.
	URL string
}

// DefaultCacheDir is ~/.graphlume/models, beside the provisioned indexers.
func DefaultCacheDir() string { return download.UserDir("models") }

func (o Options) cacheDir() (string, error) {
	if o.CacheDir != "" {
		return o.CacheDir, nil
	}
	if d := DefaultCacheDir(); d != "" {
		return d, nil
	}
	return "", errors.New("semantic model: no home directory for the model cache")
}

func (o Options) userConfig() (string, error) {
	if o.UserConfig != "" {
		return o.UserConfig, nil
	}
	return config.UserConfigPath()
}

func (o Options) mirror() string {
	if o.Mirror != "" {
		return o.Mirror
	}
	return strings.TrimSpace(os.Getenv(MirrorEnv))
}

// url is where the asset is downloaded from, and whether that is a mirror.
func (o Options) url() string {
	if m := o.mirror(); m != "" {
		return strings.TrimRight(m, "/") + "/" + o.Pin.AssetName
	}
	return o.Pin.URL()
}

func (o Options) offline() bool { return o.Offline || download.Offline() }

// Verify checks that the file at path is the pinned asset: size first, then
// SHA-256.
func Verify(path string, pin semantic.Pin) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() != pin.Size {
		return fmt.Errorf("%w: %s is %d bytes, pinned %d", ErrModelMismatch, path, fi.Size(), pin.Size)
	}
	sum, err := download.SHA256File(path)
	if err != nil {
		return err
	}
	if !download.EqualHex(sum, pin.SHA256) {
		return fmt.Errorf("%w: %s has sha256 %s, pinned %s", ErrModelMismatch, path, sum, pin.SHA256)
	}
	return nil
}

func checkPin(pin semantic.Pin) error {
	if pin.ModelID == "" || pin.AssetName == "" || pin.SHA256 == "" || pin.Size <= 0 ||
		pin.AssetName != filepath.Base(pin.AssetName) || strings.HasPrefix(pin.AssetName, ".") {
		return fmt.Errorf("semantic model: pin %q is incomplete", pin.ModelID)
	}
	return nil
}

// Ensure makes the pinned asset present and verified in the cache:
//
//  1. --model-dir: verify the pre-seeded file and install it. Never the
//     network.
//  2. The cache: a verified hit is used as it is; a corrupt file is removed.
//  3. Offline: fail, saying how to proceed.
//  4. Download from the mirror or the release into a temporary file in the
//     cache, verified by size and SHA-256, then renamed into place.
//
// Ensure does not ask anyone: the caller holds the consent (Enable does).
func Ensure(ctx context.Context, o Options) (Result, error) {
	pin := o.Pin
	if err := checkPin(pin); err != nil {
		return Result{}, err
	}
	dir, err := o.cacheDir()
	if err != nil {
		return Result{}, err
	}
	path := filepath.Join(dir, pin.AssetName)

	if o.ModelDir != "" {
		src := filepath.Join(o.ModelDir, pin.AssetName)
		if err := installFrom(src, dir, pin); err != nil {
			return Result{}, err
		}
		return Result{Path: path, Source: SourceModelDir}, nil
	}

	switch err := Verify(path, pin); {
	case err == nil:
		if err := writeLicense(dir, pin); err != nil {
			return Result{}, err
		}
		return Result{Path: path, Source: SourceCache}, nil
	case errors.Is(err, os.ErrNotExist):
	default:
		// Only ever a file this package put there: replace it.
		_ = os.Remove(path)
	}

	if o.offline() {
		return Result{}, fmt.Errorf("%w: semantic model %s is not in the cache (%s); copy %s there, "+
			"pass --model-dir DIR with a directory holding it, or unset %s",
			download.ErrOffline, pin.ModelID, dir, pin.AssetName, download.OfflineEnv)
	}

	url, source := o.url(), SourceDownload
	if o.mirror() != "" {
		source = SourceMirror
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Result{}, fmt.Errorf("semantic model cache: %w", err)
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.%d.download", pin.AssetName, os.Getpid()))
	defer func() { _ = os.Remove(tmp) }()
	if err := download.Verified(ctx, download.Request{
		URL: url, SHA256: pin.SHA256, Size: pin.Size, Dest: tmp, Mode: 0o600, What: pin.AssetName,
	}); err != nil {
		return Result{}, err
	}
	if err := writeLicense(dir, pin); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return Result{}, fmt.Errorf("semantic model cache: %w", err)
	}
	return Result{Path: path, Source: source, URL: url}, nil
}

// installFrom copies a pre-seeded asset into the cache through a temporary
// file and verifies the copy, so what is installed is what was checked.
func installFrom(src, dir string, pin semantic.Pin) error {
	if err := Verify(src, pin); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("--model-dir: %s does not exist; it must hold the pinned asset %s", src, pin.AssetName)
		}
		return fmt.Errorf("--model-dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("semantic model cache: %w", err)
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.%d.download", pin.AssetName, os.Getpid()))
	defer func() { _ = os.Remove(tmp) }()
	if err := copyFile(src, tmp); err != nil {
		return fmt.Errorf("--model-dir: %w", err)
	}
	if err := Verify(tmp, pin); err != nil {
		return fmt.Errorf("--model-dir: %s changed while it was copied: %w", src, err)
	}
	if err := writeLicense(dir, pin); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, pin.AssetName))
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // G304: the directory the user named with --model-dir
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: a temporary name in the model cache
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// writeLicense puts the pin's licence beside the asset, atomically.
func writeLicense(dir string, pin semantic.Pin) error {
	if pin.LicenseText == "" {
		return nil
	}
	path := filepath.Join(dir, pin.AssetName+".LICENSE")
	if b, err := os.ReadFile(path); err == nil && string(b) == pin.LicenseText { //nolint:gosec // G304: a fixed name in the model cache
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(pin.LicenseText), 0o600); err != nil {
		return fmt.Errorf("semantic model licence: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("semantic model licence: %w", err)
	}
	return nil
}

// Locate is the runtime path: the verified cached asset for a model the
// user consented to, without any network access. Callers fail open on its
// error: one diagnostic, then lexical-only results.
func Locate(c config.SemanticConsent, pin semantic.Pin, cacheDir string) (string, error) {
	if !c.Covers(pin.ModelID, pin.SHA256) {
		return "", fmt.Errorf("%w (%s); run `graphlume semantic enable`", ErrNotConsented, pin.ModelID)
	}
	if cacheDir == "" {
		cacheDir = DefaultCacheDir()
	}
	path := filepath.Join(cacheDir, pin.AssetName)
	if err := Verify(path, pin); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s; run `graphlume semantic enable` to fetch it again", ErrNotCached, path)
		}
		return "", err
	}
	return path, nil
}

// Disable clears the consent in the user config and, with purge, removes
// every pinned asset, its licence and any leftover download from the cache.
// Other files in the cache are left alone.
func Disable(o Options, purge bool) error {
	uc, err := o.userConfig()
	if err != nil {
		return err
	}
	if err := config.ClearSemanticConsent(uc); err != nil {
		return err
	}
	if !purge {
		return nil
	}
	dir, err := o.cacheDir()
	if err != nil {
		return err
	}
	pins := semantic.Pins()
	if o.Pin.AssetName != "" {
		pins = append(pins, o.Pin)
	}
	for _, p := range pins {
		if checkPin(p) != nil {
			continue
		}
		for _, name := range []string{p.AssetName, p.AssetName + ".LICENSE", p.AssetName + ".LICENSE.tmp"} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("purge %s: %w", name, err)
			}
		}
		leftovers, _ := filepath.Glob(filepath.Join(dir, "."+p.AssetName+".*.download"))
		for _, f := range leftovers {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("purge %s: %w", filepath.Base(f), err)
			}
		}
	}
	return nil
}
