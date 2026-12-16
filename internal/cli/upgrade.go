package cli

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/errs"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/safefile"
)

// upgradeRepo is the repository releases are published from, as install.sh
// and install.ps1 name it.
const upgradeRepo = "sutrakam/graphlume"

// releaseHost is where releases are read from. A test points it at a
// loopback server.
var releaseHost = "https://github.com"

// upgradeExecutable is the binary an upgrade replaces: this one, with links
// resolved, so a link on PATH keeps pointing at the replaced file.
var upgradeExecutable = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return upgradeExecutableFrom(exe)
}

// upgradeExecutableFrom is the binary an upgrade started as exe replaces:
// the file a link resolves to, and graphlume.exe when exe is GraphLume's
// gl.exe copy (refreshed after the upgrade).
func upgradeExecutableFrom(exe string) (string, error) {
	exe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	return canonicalExecutable(exe), nil
}

// signatureCheck verifies the release's SHA256SUMS (at sums) against its
// signature, published beside it under base. It says what it verified, or
// why it could not; an error means a signature that does not verify.
var signatureCheck = cosignVerify

// Bounds on what an upgrade reads: the checksum list and its signature are a
// few kilobytes, the binary tens of megabytes.
const (
	maxSumsBytes   = 1 << 20
	maxBundleBytes = 4 << 20
	maxBinaryBytes = 500 << 20
)

// packageManagerUpgrade is the command that upgrades a package manager's
// install, by the names packageManagerOf gives.
var packageManagerUpgrade = map[string]string{
	"Homebrew": "brew upgrade graphlume",
	"Scoop":    "scoop update graphlume",
	"WinGet":   "winget upgrade graphlume",
}

// upgradeReport is what `upgrade` and `version --check` found and did.
type upgradeReport struct {
	Current string `json:"current"`
	// Latest is the release the check found, or the one --version named.
	Latest string `json:"latest,omitempty"`
	// Skipped says why no release was looked up (downloads forbidden).
	Skipped string `json:"skipped,omitempty"`
	Binary  string `json:"binary,omitempty"`
	// PackageManager owns the binary; Command is its upgrade command, run
	// instead of replacing the binary.
	PackageManager string `json:"package_manager,omitempty"`
	Command        string `json:"command,omitempty"`
	UpToDate       bool   `json:"up_to_date"`
	Archive        string `json:"archive,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	Signature      string `json:"signature,omitempty"`
	Upgraded       bool   `json:"upgraded"`
}

func newUpgradeCmd(g *Global) *cobra.Command {
	var (
		version          string
		requireSignature bool
	)
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Replace this graphlume with the latest release, verified",
		Long: `Replace this graphlume binary with the latest release (or --version).

The latest release is read from the redirect the release page answers, as
install.sh reads it. The archive must match its line in the release's
SHA256SUMS; when cosign is on PATH, the signature on SHA256SUMS is verified
too, and one that does not verify stops the upgrade. The new binary is written
beside the old one and renamed over it, so an interrupted upgrade leaves the
old binary working (on Windows the old one is renamed to graphlume.exe.old).

A binary a package manager installed (Homebrew, Scoop, WinGet) is not
replaced: upgrade prints the manager's command instead. GRAPHLUME_OFFLINE=1
and restrictions that forbid downloads refuse the upgrade before any request,
and every request is recorded in the network ledger.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep, err := runUpgrade(cmd.Context(), g, version, requireSignature, false)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			printUpgrade(cmd.OutOrStdout(), rep)
			return nil
		},
	}
	cmd.Flags().StringVar(&version, "version", "", "install this release tag (such as v1.1.0) instead of the latest")
	cmd.Flags().BoolVar(&requireSignature, "require-signature", false, "refuse unless the signature on SHA256SUMS was verified (needs cosign on PATH)")
	return cmd
}

// downloadsForbidden says what forbids downloads, or "".
func downloadsForbidden(g *Global) string {
	return indexer.DownloadsForbiddenBy(g.Config().Restrictions)
}

// runUpgrade checks for a release and, unless checkOnly, installs it.
func runUpgrade(ctx context.Context, g *Global, want string, requireSignature, checkOnly bool) (*upgradeReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rep := &upgradeReport{Current: Version}
	exe, err := upgradeExecutable()
	if err != nil {
		return nil, fmt.Errorf("find this graphlume binary: %w", err)
	}
	rep.Binary = exe
	// A package manager's install is the manager's to replace; nothing is
	// fetched to say so, except by a check, which still names the release.
	if pm := packageManagerOf(exe); pm != "" {
		rep.PackageManager, rep.Command = pm, packageManagerUpgrade[pm]
		if !checkOnly {
			return rep, nil
		}
	}
	if by := downloadsForbidden(g); by != "" {
		rep.Skipped = "downloads are forbidden by " + by
		if checkOnly {
			return rep, nil
		}
		return nil, classed(errRefused, fmt.Errorf("graphlume upgrade downloads the release, and downloads are forbidden by %s; "+
			"download the release on a machine that may, and install it with install.sh --version", by))
	}
	rs := g.Config().Restrictions
	repoURL := strings.TrimRight(releaseHost, "/") + "/" + upgradeRepo
	tag := strings.TrimSpace(want)
	if tag == "" {
		tag, err = download.LatestReleaseTag(ctx, repoURL+"/releases/latest", rs)
		if err != nil {
			return nil, fmt.Errorf("find the latest release: %w", err)
		}
	} else if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	rep.Latest = tag
	cmp := compareRelease(Version, tag)
	rep.UpToDate = cmp == 0 || (cmp > 0 && want == "")
	if checkOnly || rep.PackageManager != "" || rep.UpToDate {
		return rep, nil
	}
	if err := installRelease(ctx, rep, repoURL+"/releases/download/"+tag, tag, requireSignature); err != nil {
		return nil, err
	}
	rep.Upgraded = true
	return rep, nil
}

// installRelease downloads the release archive for this platform into a
// temporary directory, checks it, and swaps the binary at rep.Binary.
func installRelease(ctx context.Context, rep *upgradeReport, base, tag string, requireSignature bool) error {
	tmp, err := os.MkdirTemp("", "graphlume-upgrade-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	sums := filepath.Join(tmp, "SHA256SUMS")
	if err := download.Unpinned(ctx, download.Request{URL: base + "/SHA256SUMS", Dest: sums, What: "SHA256SUMS of " + tag}, maxSumsBytes); err != nil {
		return fmt.Errorf("download SHA256SUMS of %s: %w", tag, err)
	}
	archive, digest, err := upgradeArchive(sums, tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	rep.Archive, rep.SHA256 = archive, digest

	note, signed, err := signatureCheck(ctx, base, sums, tag)
	if err != nil {
		return fmt.Errorf("the signature on SHA256SUMS of %s does not verify; the binary was not changed: %w", tag, err)
	}
	rep.Signature = note
	if requireSignature && !signed {
		return classed(errRefused, fmt.Errorf("--require-signature: the signature on SHA256SUMS was %s; the binary was not changed", note))
	}

	got := filepath.Join(tmp, archive)
	if err := download.Verified(ctx, download.Request{URL: base + "/" + archive, SHA256: digest, Dest: got, What: archive}); err != nil {
		if errors.Is(err, download.ErrChecksumMismatch) {
			return fmt.Errorf("%s does not match its SHA-256 in SHA256SUMS; the binary was not changed: %w", archive, err)
		}
		return fmt.Errorf("download %s: %w", archive, err)
	}
	if err := replaceBinary(ctx, rep.Binary, got, tmp); err != nil {
		return err
	}
	return refreshShortCopy(rep.Binary)
}

// upgradeArchive names this platform's archive in the checksum list and its
// SHA-256: a .zip on Windows; elsewhere .tar.xz, or .tar.gz as releases
// before 1.1.0 published, as install.sh chooses.
func upgradeArchive(sums, tag, goos, goarch string) (string, string, error) {
	names := []string{fmt.Sprintf("graphlume_%s_%s_%s.tar.xz", tag, goos, goarch), fmt.Sprintf("graphlume_%s_%s_%s.tar.gz", tag, goos, goarch)}
	if goos == "windows" {
		names = []string{fmt.Sprintf("graphlume_%s_windows_%s.zip", tag, goarch)}
	}
	listed, err := readSums(sums)
	if err != nil {
		return "", "", err
	}
	for _, n := range names {
		if d := listed[n]; d != "" {
			return n, d, nil
		}
	}
	return "", "", fmt.Errorf("release %s publishes no archive for %s/%s (%s is absent from SHA256SUMS)", tag, goos, goarch, names[0])
}

// readSums reads "<sha256>  <name>" lines, and "<sha256> *<name>" as
// sha256sum writes in binary mode.
func readSums(path string) (map[string]string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the checksum list this upgrade just downloaded
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 || len(fields[0]) != 64 {
			continue
		}
		out[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
	}
	return out, sc.Err()
}

// replaceBinary takes the graphlume binary out of archive, writes it beside
// exe under a temporary name, and swaps it in.
func replaceBinary(ctx context.Context, exe, archive, tmp string) error {
	mode := os.FileMode(0o755)
	if fi, err := os.Stat(exe); err == nil {
		mode = fi.Mode().Perm() | 0o100
	}
	staged, err := os.CreateTemp(filepath.Dir(exe), ".graphlume-upgrade-*")
	if err != nil {
		return fmt.Errorf("write the new binary beside %s: %w", exe, err)
	}
	name := staged.Name()
	defer func() { _ = os.Remove(name) }() // gone after the rename; removed on any failure
	err = extractBinary(ctx, archive, tmp, staged)
	if err == nil {
		err = safefile.Sync(staged)
	}
	if err == nil {
		err = staged.Chmod(mode)
	}
	if cerr := staged.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("unpack %s: %w; the binary was not changed", filepath.Base(archive), err)
	}
	if err := swapBinary(exe, name, runtime.GOOS); err != nil {
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	return nil
}

// swapBinary renames staged over exe. Windows cannot replace a running
// executable but can rename it, so there the old binary is moved aside to
// <exe>.old first (removed by the next upgrade) and put back if the second
// rename fails.
func swapBinary(exe, staged, goos string) error {
	if goos == "windows" {
		old := exe + ".old"
		_ = os.Remove(old)
		if err := os.Rename(exe, old); err != nil {
			return err
		}
		if err := os.Rename(staged, exe); err != nil {
			_ = os.Rename(old, exe)
			return err
		}
		return nil
	}
	if err := os.Rename(staged, exe); err != nil {
		return err
	}
	return safefile.SyncDir(filepath.Dir(exe))
}

// releaseBinaryName is the binary's name at the root of a release archive.
func releaseBinaryName(archive string) string {
	if strings.HasSuffix(archive, ".zip") {
		return "graphlume.exe"
	}
	return "graphlume"
}

// extractBinary copies the graphlume binary at the root of archive into w.
// A .tar.gz and a .zip are read here; a .tar.xz is unpacked by the system
// tar into tmp, as install.sh does, since Go's library has no xz reader.
func extractBinary(ctx context.Context, archive, tmp string, w io.Writer) error {
	want := releaseBinaryName(archive)
	switch {
	case strings.HasSuffix(archive, ".zip"):
		zr, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer func() { _ = zr.Close() }()
		for _, f := range zr.File {
			if f.Name != want || !f.Mode().IsRegular() {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer func() { _ = rc.Close() }()
			return copyBounded(w, rc)
		}
	case strings.HasSuffix(archive, ".tar.gz"):
		f, err := os.Open(archive) //nolint:gosec // G304: the archive this upgrade just downloaded and verified
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if strings.TrimPrefix(h.Name, "./") == want && h.Typeflag == tar.TypeReg {
				return copyBounded(w, tr)
			}
		}
	case strings.HasSuffix(archive, ".tar.xz"):
		dir := filepath.Join(tmp, "unpacked")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		out, err := exec.CommandContext(ctx, "tar", "-xJf", archive, "-C", dir, want).CombinedOutput()
		if err != nil {
			return fmt.Errorf("this machine's tar could not unpack a .tar.xz archive (install xz and run this again): %w: %s", err, strings.TrimSpace(string(out)))
		}
		p := filepath.Join(dir, want)
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			break
		}
		f, err := os.Open(p) //nolint:gosec // G304: unpacked by this upgrade into its own temporary directory
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return copyBounded(w, f)
	default:
		return fmt.Errorf("unknown archive type")
	}
	return fmt.Errorf("%s is not at the root of the archive: %w", want, fs.ErrNotExist)
}

// copyBounded copies at most maxBinaryBytes.
func copyBounded(w io.Writer, r io.Reader) error {
	n, err := io.Copy(w, io.LimitReader(r, maxBinaryBytes+1))
	if err != nil {
		return err
	}
	if n > maxBinaryBytes {
		return fmt.Errorf("the binary is larger than %d bytes", int64(maxBinaryBytes))
	}
	return nil
}

// cosignVerify checks the signature on SHA256SUMS with cosign, when it is on
// PATH and the release publishes a signature bundle, against the release
// workflow's identity for this tag, as install.sh does.
func cosignVerify(ctx context.Context, base, sums, tag string) (string, bool, error) {
	if _, err := exec.LookPath("cosign"); err != nil {
		return "not checked (cosign is not on PATH)", false, nil //nolint:nilerr // cosign is optional; its absence is reported, not fatal
	}
	bundle := sums + ".sigstore.json"
	if err := download.Unpinned(ctx, download.Request{URL: base + "/SHA256SUMS.sigstore.json", Dest: bundle, What: "the SHA256SUMS signature of " + tag}, maxBundleBytes); err != nil {
		if errs.Is(err, errs.KindNotFound) {
			return "not checked (the release publishes no signature bundle)", false, nil
		}
		return "", false, fmt.Errorf("download the signature bundle: %w", err)
	}
	identity := "https://github.com/" + upgradeRepo + "/.github/workflows/release.yml@refs/tags/" + tag
	out, err := exec.CommandContext(ctx, "cosign", "verify-blob", "--bundle", bundle,
		"--certificate-identity", identity,
		"--certificate-oidc-issuer", "https://token.actions.githubusercontent.com",
		sums).CombinedOutput()
	if err != nil {
		return "", false, fmt.Errorf("cosign verify-blob: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return "verified with cosign (" + identity + ")", true, nil
}

// compareRelease orders two version strings such as v1.1.0 and 1.2.0-rc.1:
// -1, 0 or 1. A release ranks above its own pre-releases. A version that is
// not one (a development build's "dev") ranks below every release.
func compareRelease(a, b string) int {
	pa, okA := parseRelease(a)
	pb, okB := parseRelease(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa.n[i] != pb.n[i] {
			if pa.n[i] < pb.n[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case pa.pre == pb.pre:
		return 0
	case pa.pre == "":
		return 1
	case pb.pre == "":
		return -1
	case pa.pre < pb.pre:
		return -1
	}
	return 1
}

type releaseVersion struct {
	n   [3]int
	pre string
}

func parseRelease(s string) (releaseVersion, bool) {
	var v releaseVersion
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	s, v.pre, _ = strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.n[i] = n
	}
	return v, true
}

// printUpgrade words an upgrade report.
func printUpgrade(w io.Writer, rep *upgradeReport) {
	switch {
	case rep.PackageManager != "":
		_, _ = fmt.Fprintf(w, "graphlume at %s was installed with %s; upgrade it with '%s'\n", rep.Binary, rep.PackageManager, rep.Command)
	case rep.Upgraded:
		_, _ = fmt.Fprintf(w, "graphlume %s → %s at %s\n", rep.Current, rep.Latest, rep.Binary)
		_, _ = fmt.Fprintf(w, "  %s: sha256 %s matches SHA256SUMS\n", rep.Archive, rep.SHA256)
		_, _ = fmt.Fprintf(w, "  signature on SHA256SUMS: %s\n", rep.Signature)
	case rep.UpToDate:
		_, _ = fmt.Fprintf(w, "graphlume %s is up to date (latest release %s)\n", rep.Current, rep.Latest)
	}
}

// printVersionCheck words what `version --check` found.
func printVersionCheck(w io.Writer, rep *upgradeReport) {
	switch {
	case rep.Skipped != "":
		_, _ = fmt.Fprintf(w, "update check skipped: %s\n", rep.Skipped)
	case rep.UpToDate:
		_, _ = fmt.Fprintf(w, "up to date (latest release %s)\n", rep.Latest)
	case rep.PackageManager != "":
		_, _ = fmt.Fprintf(w, "latest release %s; upgrade it with '%s'\n", rep.Latest, rep.Command)
	default:
		_, _ = fmt.Fprintf(w, "latest release %s; run 'graphlume upgrade'\n", rep.Latest)
	}
}
