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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	gfs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic/builtin"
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
	// SourceBuiltin is the model compiled into this binary: nothing was
	// downloaded or written.
	SourceBuiltin Source = "built-in"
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
	// Restrictions are the machine's tighten-only limits (the OS policy,
	// the environment, the user and repository config): which assets may
	// be used, whether anything may be downloaded, and from which hosts.
	// The zero value restricts nothing.
	Restrictions security.Restrictions
	// UserConfig is the user config file consent is read from and written
	// to; empty means config.UserConfigPath().
	UserConfig string
}

// Result is a verified asset in the cache.
type Result struct {
	Path   string
	Source Source
	// URL is what was downloaded, empty when nothing was, with any
	// user:password in it redacted: it is shown and reported.
	URL string
	// Notes are things the user should know that did not stop the asset
	// from being used, such as a licence that could not be written beside
	// it.
	Notes []string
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

// url is where the asset is downloaded from: the mirror, or "" when none is
// set. There is no default download location: release binaries carry the
// model (internal/semantic/builtin), and any other build gets it from
// --model-dir, the cache or a mirror the user names.
func (o Options) url() string {
	if m := o.mirror(); m != "" {
		return strings.TrimRight(m, "/") + "/" + o.Pin.AssetName
	}
	return ""
}

// ErrNoSource is returned when this build has no built-in model and nothing
// names where to get it: no --model-dir, no cached copy and no mirror.
var ErrNoSource = errors.New("this GraphLume build has no built-in semantic model")

func (o Options) noSource() error {
	return fmt.Errorf("%w (it was built from source without -tags embedmodel); use a release binary, "+
		"pass --model-dir DIR with a directory holding %s, or set %s to a URL serving it "+
		"(scripts/release/build-model.sh builds the file from the pinned upstream weights)",
		ErrNoSource, o.Pin.AssetName, MirrorEnv)
}

func (o Options) offline() bool { return o.Offline || download.Offline() }

// Permitted refuses a pinned asset whose SHA-256 the restrictions'
// allowed_model_sha256 leaves out. It is checked before an asset is
// downloaded, installed from --model-dir, taken from the cache or loaded.
func Permitted(r security.Restrictions, pin semantic.Pin) error {
	if r.ModelSHA256.Allows(pin.SHA256) {
		return nil
	}
	return fmt.Errorf("%w: semantic model %s (sha256 %s) is not in %s, set by %s",
		security.ErrRestricted, pin.ModelID, pin.SHA256, security.KeyAllowedModelSHA256, r.ModelSHA256.By)
}

// downloadPermitted refuses a download the restrictions forbid: any
// download, or one from a host allowed_model_hosts leaves out. It names the
// layer, and what to do instead.
func (o Options) downloadPermitted() error {
	r := o.Restrictions
	if r.DownloadsForbidden() {
		return fmt.Errorf("%w: %s sets %s: false, so the semantic model %s is not downloaded; "+
			"pass --model-dir DIR with a directory holding %s, or copy it into the model cache",
			security.ErrRestricted, r.DownloadsForbiddenBy, security.KeyAllowNetworkDownloads, o.Pin.ModelID, o.Pin.AssetName)
	}
	if u := o.url(); !r.ModelHostAllowed(u) {
		return fmt.Errorf("%w: %s is not in %s, set by %s; point %s at an allowed host or pass --model-dir DIR",
			security.ErrRestricted, download.Redact(u), security.KeyAllowedModelHosts, r.ModelHosts.By, MirrorEnv)
	}
	return nil
}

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
//  2. The cache: a verified hit is used as it is, and needs no write (a
//     read-only, pre-seeded cache works); a corrupt file is replaced.
//  3. Offline: fail, saying how to proceed.
//  4. Download from the mirror or the release into a temporary file in the
//     cache, verified by size and SHA-256, then renamed into place.
//
// Every write to the cache happens under the cache's lock for this asset, so
// processes that enable at the same time download once: the first holds the
// lock and downloads, the others wait for it and find the verified asset.
// Holding the lock also makes any other temporary download of this asset an
// orphan (a process killed part way), which is removed.
//
// Ensure does not ask anyone: the caller holds the consent (Enable does).
func Ensure(ctx context.Context, o Options) (Result, error) {
	pin := o.Pin
	if err := checkPin(pin); err != nil {
		return Result{}, err
	}
	if err := Permitted(o.Restrictions, pin); err != nil {
		return Result{}, err
	}
	dir, err := o.cacheDir()
	if err != nil {
		return Result{}, err
	}
	path := filepath.Join(dir, pin.AssetName)

	if o.ModelDir != "" {
		src := filepath.Join(o.ModelDir, pin.AssetName)
		if err := Verify(src, pin); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return Result{}, fmt.Errorf("--model-dir: %s does not exist; it must hold the pinned asset %s", src, pin.AssetName)
			}
			return Result{}, fmt.Errorf("--model-dir: %w", err)
		}
		unlock, err := lockCache(ctx, dir, pin)
		if err != nil {
			return Result{}, err
		}
		defer unlock()
		removeOrphans(dir, pin)
		if err := installFrom(src, dir, pin); err != nil {
			return Result{}, err
		}
		return Result{Path: path, Source: SourceModelDir}, nil
	}

	if res, ok := cached(dir, pin); ok {
		tidy(dir, pin)
		return res, nil
	}

	if o.url() == "" {
		return Result{}, o.noSource()
	}
	// Offline forbids the network. Plain http to a loopback address is this
	// machine, not the network, and download.Verified permits it offline;
	// the same rule applies here so the two never disagree.
	if o.offline() && !download.AllowedLoopback(o.url()) {
		return Result{}, fmt.Errorf("%w: semantic model %s is not in the cache (%s); copy %s there, "+
			"pass --model-dir DIR with a directory holding it, or unset %s",
			download.ErrOffline, pin.ModelID, dir, pin.AssetName, download.OfflineEnv)
	}
	if err := o.downloadPermitted(); err != nil {
		return Result{}, err
	}

	unlock, err := lockCache(ctx, dir, pin)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	// Another process may have finished while this one waited for the lock.
	if res, ok := cached(dir, pin); ok {
		return res, nil
	}
	removeOrphans(dir, pin)
	if err := Verify(path, pin); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Only ever a file this package put there: replace it.
		_ = os.Remove(path)
	}

	url, source := o.url(), SourceDownload
	if o.mirror() != "" {
		source = SourceMirror
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.%d.download", pin.AssetName, os.Getpid()))
	defer func() { _ = os.Remove(tmp) }()
	if err := download.Verified(ctx, download.Request{
		URL: url, SHA256: pin.SHA256, Size: pin.Size, Dest: tmp, Mode: 0o600, What: pin.AssetName,
		Restrictions: o.Restrictions,
	}); err != nil {
		return Result{}, err
	}
	if err := writeLicense(dir, pin); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return Result{}, fmt.Errorf("semantic model cache: %w", err)
	}
	return Result{Path: path, Source: source, URL: download.Redact(url)}, nil
}

// cached reports a verified asset already in the cache. It writes nothing
// that is required: a licence missing beside the asset is put back when the
// cache can be written, and is a note when it cannot (a read-only cache an
// administrator seeded), since the asset itself needs no write.
func cached(dir string, pin semantic.Pin) (Result, bool) {
	path := filepath.Join(dir, pin.AssetName)
	if Verify(path, pin) != nil {
		return Result{}, false
	}
	res := Result{Path: path, Source: SourceCache}
	if err := writeLicense(dir, pin); err != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("the model's licence could not be written beside it (%v); "+
			"its terms are listed in THIRD_PARTY.md", err))
	}
	return res, true
}

// lockWait is how often a process waiting for another one's download looks
// again.
const lockWait = 50 * time.Millisecond

// lockCache takes the cache's lock for pin's asset, waiting for another
// process that holds it until ctx ends. The lock is an advisory file lock,
// released by the operating system if its holder dies.
func lockCache(ctx context.Context, dir string, pin semantic.Pin) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("semantic model cache: %w", err)
	}
	name := filepath.Join(dir, lockName(pin))
	for {
		l, err := gfs.TryLock(name)
		if err == nil {
			return func() { _ = l.Unlock() }, nil
		}
		if !errors.Is(err, gfs.ErrLocked) {
			return nil, fmt.Errorf("semantic model cache: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockWait):
		}
	}
}

func lockName(pin semantic.Pin) string { return "." + pin.AssetName + ".lock" }

// removeOrphans deletes temporary downloads of pin's asset. The caller holds
// the asset's lock, so no live process of this version is writing one: what
// is left was written by a process that was killed. Best effort.
func removeOrphans(dir string, pin semantic.Pin) {
	for _, pattern := range []string{"." + pin.AssetName + ".*.download", "." + pin.AssetName + ".LICENSE.*.tmp"} {
		leftovers, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, f := range leftovers {
			_ = os.Remove(f)
		}
	}
}

// tidy removes orphaned temporary downloads when the cache's lock is free
// at once. It never waits and never fails: on a read-only cache, or while
// another process downloads, it does nothing.
func tidy(dir string, pin semantic.Pin) {
	l, err := gfs.TryLock(filepath.Join(dir, lockName(pin)))
	if err != nil {
		return
	}
	defer func() { _ = l.Unlock() }()
	removeOrphans(dir, pin)
}

// installFrom copies a pre-seeded asset into the cache through a temporary
// file and verifies the copy, so what is installed is what was checked. The
// caller holds the cache's lock.
func installFrom(src, dir string, pin semantic.Pin) error {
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

// writeLicense puts the pin's licence beside the asset, atomically, through a
// temporary file of its own: two processes writing the same licence at once
// each rename their own file, and either result is the same text.
func writeLicense(dir string, pin semantic.Pin) error {
	if pin.LicenseText == "" {
		return nil
	}
	path := filepath.Join(dir, pin.AssetName+".LICENSE")
	if licenseIsCurrent(path, pin) {
		return nil
	}
	f, err := os.CreateTemp(dir, "."+pin.AssetName+".LICENSE.*.tmp")
	if err != nil {
		return fmt.Errorf("semantic model licence: %w", err)
	}
	tmp := f.Name()
	_, werr := f.WriteString(pin.LicenseText)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("semantic model licence: %w", werr)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		if licenseIsCurrent(path, pin) {
			return nil // another writer put the same text there
		}
		return fmt.Errorf("semantic model licence: %w", err)
	}
	return nil
}

func licenseIsCurrent(path string, pin semantic.Pin) bool {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a fixed name in the model cache
	return err == nil && string(b) == pin.LicenseText
}

// Open is the runtime path: the model a user consented to, from this binary
// when it carries it (the path is then empty), otherwise read from the cache
// once, checked against its pin (size and SHA-256) and decoded from
// those same bytes, so the file cannot be swapped between the check and the
// load. It never dials. Callers fail open on its error: one diagnostic, then
// lexical-only results.
func Open(c config.SemanticConsent, pin semantic.Pin, cacheDir string) (*semantic.Model, string, error) {
	if !c.Covers(pin.ModelID, pin.SHA256) {
		return nil, "", fmt.Errorf("%w (%s); run `graphlume semantic enable`", ErrNotConsented, pin.ModelID)
	}
	if b, ok := builtin.Asset(pin); ok {
		m, err := decode(b, pin)
		return m, "", err
	}
	if cacheDir == "" {
		cacheDir = DefaultCacheDir()
	}
	path := filepath.Join(cacheDir, pin.AssetName)
	data, err := readPinned(path, pin)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, path, fmt.Errorf("%w: %s; run `graphlume semantic enable` to fetch it again", ErrNotCached, path)
		}
		return nil, path, err
	}
	m, err := decode(data, pin)
	return m, path, err
}

// Present reports, cheaply, whether Open can be expected to find the model:
// consented, and built into this binary or cached as a regular file of the
// pinned size. It reads no bytes; Open still checks the SHA-256 when it loads.
func Present(c config.SemanticConsent, pin semantic.Pin, cacheDir string) bool {
	if !c.Covers(pin.ModelID, pin.SHA256) {
		return false
	}
	if builtin.Has(pin) {
		return true
	}
	if cacheDir == "" {
		cacheDir = DefaultCacheDir()
	}
	fi, err := os.Stat(filepath.Join(cacheDir, pin.AssetName))
	return err == nil && fi.Mode().IsRegular() && fi.Size() == pin.Size
}

// decode turns verified asset bytes into a model.
func decode(data []byte, pin semantic.Pin) (*semantic.Model, error) {
	a, err := semantic.Decode(data, semantic.Expect{ModelID: pin.ModelID, Dim: pin.Dim})
	if err != nil {
		return nil, err
	}
	return semantic.NewModel(a)
}

// readPinned reads the file at path, refusing it unless it is a regular file
// of the pinned size whose bytes hash to the pinned SHA-256. The size is
// checked before anything is read, and the read is bounded by it.
func readPinned(path string, pin semantic.Pin) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the asset's name in the model cache
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() != pin.Size {
		return nil, fmt.Errorf("%w: %s is %d bytes, pinned %d", ErrModelMismatch, path, fi.Size(), pin.Size)
	}
	data := make([]byte, pin.Size)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrModelMismatch, path, err)
	}
	if n, _ := f.Read(make([]byte, 1)); n != 0 {
		return nil, fmt.Errorf("%w: %s grew while it was read", ErrModelMismatch, path)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); !download.EqualHex(got, pin.SHA256) {
		return nil, fmt.Errorf("%w: %s has sha256 %s, pinned %s", ErrModelMismatch, path, got, pin.SHA256)
	}
	return data, nil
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
		for _, name := range []string{p.AssetName, p.AssetName + ".LICENSE", p.AssetName + ".LICENSE.tmp", lockName(p)} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("purge %s: %w", name, err)
			}
		}
		var leftovers []string
		for _, pattern := range []string{"." + p.AssetName + ".*.download", "." + p.AssetName + ".LICENSE.*.tmp"} {
			m, _ := filepath.Glob(filepath.Join(dir, pattern))
			leftovers = append(leftovers, m...)
		}
		for _, f := range leftovers {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("purge %s: %w", filepath.Base(f), err)
			}
		}
	}
	return nil
}
