package indexer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/archive"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// bundleEntry is one file of an air-gap bundle, as this binary's pins
// describe it.
type bundleEntry struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // npm | release | node
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256,omitempty"`
	SHA512  string `json:"sha512,omitempty"`
	License string `json:"license,omitempty"`
	Source  string `json:"source"`
}

func npmBundlePath(pk NPMPackage) string {
	return "npm/" + strings.ReplaceAll(pk.Name, "/", "__") + "-" + pk.Version + ".tgz"
}

// npmClosures are the npm-installed indexers whose closures a bundle carries.
var npmClosures = []Indexer{SCIPTypeScript, SCIPPython, Svelte2TSX}

// PackPlatforms are the platforms a toolchain pack is built for: the release
// targets, and musl Linux, where glibc builds do not run. A pack holds only
// what has a pin for its platform (linux-musl/arm64 carries only the npm
// closures, as rust-analyzer and Node publish no arm64 musl build; windows/arm64 carries Node and
// rust-analyzer, and no scip-clang or scip-ruby, which publish no build for it).
var PackPlatforms = []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "linux-musl/amd64", "linux-musl/arm64", "windows/amd64", "windows/arm64"}

// HostPlatform is this machine's pack platform.
func HostPlatform() string { return hostPlatform() }

// ValidPackPlatform reports whether a pack can be built for platform.
func ValidPackPlatform(platform string) error {
	if slices.Contains(PackPlatforms, platform) {
		return nil
	}
	return fmt.Errorf("no toolchain pack for %q; one of: %s", platform, strings.Join(PackPlatforms, ", "))
}

// bundleEntries lists every file a pack for this machine holds.
func bundleEntries() []bundleEntry { return bundleEntriesFor(hostPlatform()) }

// bundleEntriesFor lists every file a pack for platform holds, from the pins
// compiled into this binary as they resolve on that platform.
func bundleEntriesFor(platform string) []bundleEntry {
	fetchable, _ := pinsFor(platform)
	var out []bundleEntry
	for _, ix := range npmClosures {
		m, ok := NPMManifestFor(ix)
		if !ok {
			continue
		}
		for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
			out = append(out, bundleEntry{Path: npmBundlePath(pk), Kind: "npm", Name: pk.Name, Version: pk.Version,
				SHA512: pk.Integrity, License: pk.License, Source: pk.URL()})
		}
	}
	for _, pin := range fetchable {
		if pin.Channel == ChannelStandaloneRelease && pin.ReleaseSHA256 != "" {
			out = append(out, bundleEntry{Path: "release/" + pin.Binary + "-" + pin.Version, Kind: "release", Name: pin.Binary,
				Version: pin.Version, SHA256: pin.ReleaseSHA256, Source: pin.ReleaseURL})
		}
	}
	if np, ok := nodePinFor(platform); ok {
		out = append(out, bundleEntry{Path: "node/" + path.Base(np.URL), Kind: "node", Name: "node", Version: np.Version,
			SHA256: np.SHA256, License: "MIT", Source: np.URL})
	}
	// Closures share packages (typescript 5.9.3); keep one entry.
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	uniq := out[:0]
	for i, e := range out {
		if i == 0 || e.Path != out[i-1].Path {
			uniq = append(uniq, e)
		}
	}
	return uniq
}

// WriteBundle downloads every pinned file for platform, verified, and writes
// them with a manifest and a licence notice to out (a .tar.gz).
func (p *Provisioner) WriteBundle(ctx context.Context, out, platform string) error {
	if err := ValidPackPlatform(platform); err != nil {
		return err
	}
	scratch, cleanup, err := scratchDir("bundle")
	if err != nil {
		return err
	}
	defer cleanup()
	entries := bundleEntriesFor(platform)
	for _, e := range entries {
		dest := filepath.Join(scratch, filepath.FromSlash(e.Path))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return err
		}
		if err := verifiedDownload(ctx, download.Request{URL: e.Source, SHA256: e.SHA256, SHA512: e.SHA512, Dest: dest,
			Mode: 0o600, What: e.Name + "@" + e.Version, Restrictions: p.Restrictions}); err != nil {
			return err
		}
	}
	return writePackArchive(out, platform, entries, scratch)
}

// writePackArchive writes entries (read from src, at their pack paths) to out
// with manifest.json, which names platform, and licenses/NOTICE.txt.
func writePackArchive(out, platform string, entries []bundleEntry, src string) error {
	goos, goarch, _ := strings.Cut(platform, "/")
	var notice strings.Builder
	notice.WriteString("Third-party software in this GraphLume indexer bundle.\nEach archive carries its own licence text.\nDocker images are not included; use `docker save` for those.\n\n")
	for _, e := range entries {
		fmt.Fprintf(&notice, "%s %s\t%s\t%s\n", e.Name, e.Version, e.License, e.Source)
	}
	manifest, _ := json.MarshalIndent(map[string]any{"platform": platform, "goos": strings.TrimSuffix(goos, "-musl"),
		"goarch": goarch, "entries": entries}, "", "  ")
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the path the user gave
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	add := func(name string, r io.Reader, size int64) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: size}); err != nil {
			return err
		}
		_, err := io.Copy(tw, r)
		return err
	}
	werr := add("manifest.json", strings.NewReader(string(manifest)), int64(len(manifest)))
	if werr == nil {
		werr = add("licenses/NOTICE.txt", strings.NewReader(notice.String()), int64(notice.Len()))
	}
	for _, e := range entries {
		if werr != nil {
			break
		}
		file := filepath.Join(src, filepath.FromSlash(e.Path))
		fi, err := os.Stat(file)
		if err != nil {
			werr = err
			break
		}
		in, err := os.Open(file) //nolint:gosec // our scratch file
		if err != nil {
			werr = err
			break
		}
		werr = add(e.Path, in, fi.Size())
		_ = in.Close()
	}
	if err := tw.Close(); werr == nil {
		werr = err
	}
	if err := gz.Close(); werr == nil {
		werr = err
	}
	if err := f.Close(); werr == nil {
		werr = err
	}
	if werr != nil {
		_ = os.Remove(out)
	}
	return werr
}

func (p *Provisioner) platform() string {
	if p.Platform != "" {
		return p.Platform
	}
	return hostPlatform()
}

// packPlatformOf reads the platform a pack's manifest.json names. A bundle
// from before packs named one gives goos/goarch.
func packPlatformOf(pack string) (string, error) {
	dir, err := os.MkdirTemp("", "graphlume-pack-manifest-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := archive.ExtractTarGz(pack, dir, archive.Options{Select: func(n string) (string, bool) { return n, n == "manifest.json" }}); err != nil {
		return "", fmt.Errorf("%s is not a GraphLume toolchain pack: %w", pack, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json")) //nolint:gosec // our temp dir
	if err != nil {
		return "", fmt.Errorf("%s is not a GraphLume toolchain pack (no manifest.json)", pack)
	}
	var m struct{ Platform, GOOS, GOARCH string }
	if err := json.Unmarshal(b, &m); err != nil {
		return "", fmt.Errorf("%s is not a GraphLume toolchain pack: manifest.json: %w", pack, err)
	}
	switch {
	case m.Platform != "":
		return m.Platform, nil
	case m.GOOS != "" && m.GOARCH != "":
		return m.GOOS + "/" + m.GOARCH, nil
	}
	return "", fmt.Errorf("%s is not a GraphLume toolchain pack (its manifest names no platform)", pack)
}

// InstallFromBundle installs what bundle holds for the pins compiled into
// this binary, and returns what it installed. Entries the pins do not name
// are never extracted; each file is checked against the pin's digest by the
// same code an online install uses.
//
// GRAPHLUME_OFFLINE forbids the network, not a pack already on disk: that is
// how an offline machine gets its indexers, so the environment's layer alone
// does not refuse it (the files are served on loopback, which it allows). A
// policy, user or repository lock still does.
func (p *Provisioner) InstallFromBundle(ctx context.Context, bundle string) ([]string, error) {
	return p.InstallFromBundleOnly(ctx, bundle, nil)
}

// PackSelection limits what a pack installs to the offers the user agreed
// to. A nil selection installs everything the pack holds.
type PackSelection struct {
	// Indexers are the indexers to install; the pack's others are left.
	Indexers []Indexer
	// Node installs the managed Node the pack carries.
	Node bool
}

func (s *PackSelection) wants(ix Indexer) bool {
	return s == nil || slices.Contains(s.Indexers, ix)
}

func (s *PackSelection) wantsNode() bool { return s == nil || s.Node }

// RunsOnNode reports whether ix is an npm package that runs on Node.js.
func RunsOnNode(ix Indexer) bool { return slices.Contains(npmClosures, ix) }

// InstallFromBundleOnly is InstallFromBundle limited to sel.
//
// The provisioning policy applies as it does to a download: under never
// nothing is installed, and under prompt each install needs a yes (the
// Prompt, or AssumeYes). A closure the pack holds only part of, or an
// indexer or Node the selection names that the pack lacks, is an error.
func (p *Provisioner) InstallFromBundleOnly(ctx context.Context, bundle string, sel *PackSelection) ([]string, error) {
	if p.Policy == config.ProvisionNever {
		return nil, errs.Wrap(errs.KindInvalid, "indexer.InstallFromBundle",
			fmt.Errorf("%w: accuracy.indexers.provision is never, so nothing is installed from %s", ErrProvisionNotPermitted, bundle))
	}
	if by := p.Restrictions.DownloadsForbiddenBy; by != "" {
		// Only the strongest layer is named in DownloadsForbiddenBy; a
		// policy, user or repository lock is kept in DownloadsLockedBy even
		// when GRAPHLUME_OFFLINE outranks it.
		lock := p.Restrictions.DownloadsLockedBy
		if lock == "" && !strings.HasPrefix(by, "environment ("+security.OfflineEnv+"=") {
			lock = by
		}
		if lock != "" {
			return nil, fmt.Errorf("%s forbids installing indexers on this machine; ask whoever manages it", lock)
		}
		cp := *p
		cp.Restrictions.DownloadsForbiddenBy = ""
		p = &cp
	}
	want := p.platform()
	got, err := packPlatformOf(bundle)
	if err != nil {
		return nil, err
	}
	if got != want {
		return nil, fmt.Errorf("%s is the toolchain pack for %s; this machine needs the one for %s (graphlume indexers bundle --platform %s)",
			bundle, got, want, want)
	}
	fetchable, _ := pinsFor(want)
	entries := bundleEntriesFor(want)
	allowed := map[string]bool{}
	for _, e := range entries {
		allowed[e.Path] = true
	}
	dir, err := os.MkdirTemp("", "graphlume-bundle-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if _, err := archive.ExtractTarGz(bundle, dir, archive.Options{Select: func(n string) (string, bool) { return n, allowed[n] }}); err != nil {
		return nil, err
	}
	base, stop, err := serveDir(dir)
	if err != nil {
		return nil, err
	}
	defer stop()
	present := func(e bundleEntry) bool {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(e.Path)))
		return err == nil
	}
	local := func(pk NPMPackage) string { return base + "/" + npmBundlePath(pk) }
	named := func(ix Indexer) bool { return sel != nil && slices.Contains(sel.Indexers, ix) }
	agreed := func(ix Indexer, version string, ch Channel) error {
		return p.consent(ctx, ProvisionRequest{Indexer: ix, Version: version, Channel: ch,
			Ref: string(ix) + "@" + version + " from " + filepath.Base(bundle), Mutates: true})
	}
	var installed []string
	var failures []error
	for _, ix := range npmClosures {
		m, ok := NPMManifestFor(ix)
		if !ok || !sel.wants(ix) {
			continue
		}
		var missing []string
		for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
			if !present(bundleEntry{Path: npmBundlePath(pk)}) {
				missing = append(missing, pk.Name+"@"+pk.Version)
			}
		}
		if len(missing) > 0 {
			// A pack without the closure's own package does not carry it;
			// one with the package and not all its dependencies is broken.
			if present(bundleEntry{Path: npmBundlePath(m.Top)}) || named(ix) {
				failures = append(failures, fmt.Errorf("%s: the pack does not hold %s", ix, strings.Join(missing, ", ")))
			}
			continue
		}
		var pin Pin
		for _, pp := range fetchable {
			if pp.Indexer == ix {
				pin = pp
			}
		}
		if err := agreed(ix, pin.Version, ChannelNPM); err != nil {
			failures = append(failures, err)
			continue
		}
		if _, err := p.nativeInstallManifest(ctx, pin, m, local); err != nil {
			failures = append(failures, err)
			continue
		}
		installed = append(installed, string(ix)+"@"+pin.Version)
	}
	for _, pin := range fetchable {
		e := bundleEntry{Path: "release/" + pin.Binary + "-" + pin.Version}
		if pin.Channel != ChannelStandaloneRelease || !sel.wants(pin.Indexer) {
			continue
		}
		if !present(e) {
			if named(pin.Indexer) {
				failures = append(failures, fmt.Errorf("%s: the pack does not hold %s", pin.Indexer, e.Path))
			}
			continue
		}
		if err := agreed(pin.Indexer, pin.Version, ChannelStandaloneRelease); err != nil {
			failures = append(failures, err)
			continue
		}
		local := pin
		local.ReleaseURL = base + "/" + e.Path
		if _, err := p.standaloneInstall(ctx, local); err != nil {
			failures = append(failures, err)
			continue
		}
		installed = append(installed, string(pin.Indexer)+"@"+pin.Version)
	}
	if np, ok := nodePinFor(want); ok && sel.wantsNode() {
		e := bundleEntry{Path: "node/" + path.Base(np.URL)}
		switch {
		case !present(e):
			if sel != nil && sel.Node {
				failures = append(failures, fmt.Errorf("node: the pack does not hold %s", e.Path))
			}
		default:
			if err := agreed("node", np.Version, ChannelStandaloneRelease); err != nil {
				failures = append(failures, err)
				break
			}
			local := np
			local.URL = base + "/" + e.Path
			if _, err := p.installManagedNode(ctx, local); err != nil {
				failures = append(failures, err)
			} else {
				installed = append(installed, "node@"+np.Version)
			}
		}
	}
	return installed, errors.Join(failures...)
}

// serveDir serves dir on a loopback port until stop is called.
func serveDir(dir string) (base string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		_ = ln.Close()
		return "", nil, err
	}
	srv := &http.Server{Handler: http.FileServerFS(root.FS())} //nolint:gosec // loopback only, for the life of one install
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), func() { _ = srv.Close(); _ = root.Close() }, nil
}
