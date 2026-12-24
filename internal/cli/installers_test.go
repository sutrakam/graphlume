package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/indexer"
)

// repoFile reads a file from the repository root.
func repoFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// releaseArchive is one archive the release workflow builds.
type releaseArchive struct {
	name    string   // as written in the workflow, with ${VERSION} in it
	members []string // the paths packed, in order
}

// workflowArchives reads the archive layout out of the release workflow: the
// name of each versioned archive and the paths it packs. The workflow builds
// them with two command shapes, and both list their members explicitly:
//
//	tar -cf - -C dist/DIR member member ... | xz -T0 -9e > "dist/NAME.tar.xz"
//	(cd dist/DIR && zip -qr "../NAME.zip" member member ...)
func workflowArchives(t *testing.T) []releaseArchive {
	t.Helper()
	wf := repoFile(t, buildWorkflow)
	if regexp.MustCompile(`tar -c\S*z\S* "dist/graphlume_`).MatchString(wf) {
		t.Error("build-release.yml still gzips a release archive; the macOS and Linux archives are .tar.xz")
	}
	var out []releaseArchive
	tarRE := regexp.MustCompile(`tar -cf - -C dist/\S+ (.+) \| xz -T0 -9e > "dist/(graphlume_\$\{VERSION\}_[a-z0-9_]+\.tar\.xz)"`)
	for _, m := range tarRE.FindAllStringSubmatch(wf, -1) {
		// The _cgo archives are optional extras (the cgo tree-sitter runtime)
		// that no installer asks for; the installers' targets are the
		// pure-Go archives, and those are what this test pins. Their layout
		// is still checked below.
		if strings.HasSuffix(m[2], "_cgo.tar.xz") {
			if got := strings.Fields(m[1]); len(got) == 0 || got[0] != "graphlume" {
				t.Errorf("%s packs %v; the binary must be the first member, at the root", m[2], got)
			}
			continue
		}
		out = append(out, releaseArchive{name: m[2], members: strings.Fields(m[1])})
	}
	zipRE := regexp.MustCompile(`zip -qr "\.\./(graphlume_\$\{VERSION\}_[a-z0-9_]+\.zip)" ([^)]+)\)`)
	for _, m := range zipRE.FindAllStringSubmatch(wf, -1) {
		out = append(out, releaseArchive{name: m[1], members: strings.Fields(m[2])})
	}
	if len(out) != 11 {
		t.Fatalf("read %d versioned archives out of build-release.yml, want the 11 release targets: %+v\n"+
			"If the workflow now builds archives another way, teach this test the new shape; "+
			"the installers depend on the layout it is checking.", len(out), out)
	}
	return out
}

// install.ps1 copied $tmp\graphlume_<tag>_windows_amd64\graphlume.exe, a
// path no release archive has ever contained: the workflow zips the files at
// the archive root. Every Windows install failed at Copy-Item. Nothing
// compared the script with the workflow, so nothing noticed.
//
// This reads both and compares them: the archive each installer asks for is
// one the workflow builds, and the path each installer takes the binary from
// is where the workflow puts it.
func TestInstallersMatchTheReleaseWorkflow(t *testing.T) {
	parallelTest(t)
	archives := workflowArchives(t)
	byName := map[string]releaseArchive{}
	for _, a := range archives {
		byName[a.name] = a
		// The binary is the first member and sits at the root of the archive.
		want := "graphlume"
		if strings.Contains(a.name, "windows") {
			want = "graphlume.exe"
		}
		if len(a.members) == 0 || a.members[0] != want {
			t.Errorf("%s packs %v; the installers expect %s at the archive root", a.name, a.members, want)
		}
		for _, m := range a.members {
			if strings.ContainsAny(m, `/\`) {
				t.Errorf("%s packs %q inside a directory; the installers read the archive root", a.name, m)
			}
		}
	}

	// install.sh builds the archive name from uname, for these combinations.
	sh := repoFile(t, "install.sh")
	if !strings.Contains(sh, `archive="graphlume_${VERSION}_${os}_${arch}.tar.xz"`) {
		t.Fatal("install.sh no longer names its archive graphlume_${VERSION}_${os}_${arch}.tar.xz; update this test")
	}
	if !strings.Contains(sh, `tar -xJf "${tmp}/${archive}"`) {
		t.Error("install.sh does not unpack the .tar.xz archive with tar -xJf")
	}
	for _, target := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64", "linux_armv7", "linux_386", "freebsd_amd64", "freebsd_arm64"} {
		name := "graphlume_${VERSION}_" + target + ".tar.xz"
		if _, ok := byName[name]; !ok {
			t.Errorf("install.sh can ask for %s, which build-release.yml does not build", name)
		}
	}
	if !strings.Contains(sh, `extracted="${tmp}/graphlume"`) {
		t.Error(`install.sh does not take the binary from "${tmp}/graphlume", the archive root`)
	}

	ps := repoFile(t, "install.ps1")
	if !strings.Contains(ps, `$archive = "graphlume_${Version}_windows_${arch}.zip"`) {
		t.Fatal("install.ps1 no longer names its archive graphlume_${Version}_windows_${arch}.zip; update this test")
	}
	for _, arch := range []string{"amd64", "arm64", "386"} {
		if !strings.Contains(ps, `{ $arch = "`+arch+`" }`) {
			t.Errorf("install.ps1 does not choose %s for any processor", arch)
		}
		if _, ok := byName["graphlume_${VERSION}_windows_"+arch+".zip"]; !ok {
			t.Errorf("install.ps1 can ask for graphlume_${VERSION}_windows_%s.zip, which build-release.yml does not build", arch)
		}
	}
	if !strings.Contains(ps, `$src = Join-Path $tmp "graphlume.exe"`) {
		t.Error(`install.ps1 does not take the binary from (Join-Path $tmp "graphlume.exe"), the archive root`)
	}
	// Any path into a subdirectory of the extracted archive is a path to
	// nothing.
	if m := regexp.MustCompile(`Join-Path \$tmp "[^"]*[\\/][^"]*"`).FindString(ps); m != "" {
		t.Errorf("install.ps1 reads a subdirectory of the archive, which has none: %s", m)
	}

	// Both verify against SHA256SUMS, which the workflow writes with bare
	// file names.
	wf := repoFile(t, buildWorkflow)
	if !strings.Contains(wf, "shasum -a 256 *.tar.xz *.tar.gz *.zip *.exe > SHA256SUMS") {
		t.Error("build-release.yml no longer writes SHA256SUMS with bare archive names; both installers look names up in it")
	}
}

// An installer line that links, copies or moves a file onto itself is a
// defect: in install.sh, `ln -sf X X` replaces the installed binary with a
// symlink to itself.
func TestInstallersDoNotOperateOnOneFileTwice(t *testing.T) {
	parallelTest(t)
	sh := repoFile(t, "install.sh")
	for _, line := range strings.Split(sh, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		for i := 0; i+2 < len(f); i++ {
			if (f[i] == "ln" || f[i] == "cp" || f[i] == "mv") && strings.HasPrefix(f[i+1], "-") &&
				f[i+2] != "" && i+3 < len(f) && f[i+2] == f[i+3] {
				t.Errorf("install.sh: %s with the same source and destination: %s", f[i], strings.TrimSpace(line))
			}
		}
	}
	for name, text := range map[string]string{"install.sh": sh, "install.ps1": repoFile(t, "install.ps1")} {
		// install.ps1 has to name PowerShell's own gl alias, which hides the
		// gl.exe -ShortName installs; install.sh has no such alias to name.
		if name == "install.sh" && strings.Contains(text, "alias") {
			t.Errorf("%s still mentions an alias; gl is a link, not an alias", name)
		}
		seen := map[string]bool{}
		for _, line := range strings.Split(text, "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "Copy-Item") || strings.HasPrefix(l, "xattr -d") {
				if seen[l] {
					t.Errorf("%s repeats a line: %s", name, l)
				}
				seen[l] = true
			}
		}
	}
}

// Windows PowerShell 5.1 reads a script with no byte-order mark as the ANSI
// code page. The bytes of a UTF-8 dash include 0x94, which that code page
// reads as a closing smart quote, and PowerShell accepts a smart quote as a
// string delimiter: a dash inside a string ends the string and the script does
// not parse. The file is kept ASCII so it means the same in every encoding.
func TestInstallPS1IsASCII(t *testing.T) {
	parallelTest(t)
	for i, line := range strings.Split(repoFile(t, "install.ps1"), "\n") {
		for _, r := range line {
			if r > 127 {
				t.Errorf("install.ps1:%d has a non-ASCII character %q: %s", i+1, r, line)
				break
			}
		}
	}
}

// Parses install.ps1 with PowerShell where one is installed, which is every
// Windows CI runner and few other places. Skipped elsewhere: the structural
// tests above do not need it.
func TestInstallPS1Parses(t *testing.T) {
	parallelTest(t)
	shell := ""
	for _, name := range []string{"pwsh", "powershell"} {
		if p, err := exec.LookPath(name); err == nil {
			shell = p
			break
		}
	}
	if shell == "" {
		t.Skip("no PowerShell on PATH")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	check := `$errs = $null; $null = [System.Management.Automation.Language.Parser]::ParseFile($env:RC_PS1, [ref]$null, [ref]$errs); ` +
		`if ($errs.Count -gt 0) { $errs | ForEach-Object { Write-Output $_.ToString() }; exit 1 }`
	cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", check) //nolint:gosec // a fixed command over a repository file
	cmd.Env = append(os.Environ(), "RC_PS1="+script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("install.ps1 does not parse: %v\n%s", err, out)
	}
}

// install.ps1 -Full installs the offline toolchain pack beside the binary, as
// install.sh --full does: the same asset name, checked against SHA256SUMS
// before the binary installs it. The structural check runs everywhere; the
// behavioural pwsh test (Pester, card 12.32) runs where pwsh is installed.
func TestInstallPS1FullInstallsTheToolchainPack(t *testing.T) {
	parallelTest(t)
	ps := repoFile(t, "install.ps1")
	if !regexp.MustCompile(`(?m)^\s*\[switch\]\$Full,?\s*$`).MatchString(ps) {
		t.Fatal("install.ps1 has no -Full switch in its param block")
	}
	if !strings.Contains(ps, `$pack = "graphlume-toolchains_${Version}_windows_${arch}.tar.gz"`) {
		t.Error("install.ps1 does not name the toolchain pack graphlume-toolchains_${Version}_windows_${arch}.tar.gz as install.sh --full does")
	}
	if !strings.Contains(ps, `Get-Release "$base/$pack"`) {
		t.Error("install.ps1 does not download the toolchain pack through Get-Release, so it is not checked against SHA256SUMS")
	}
	if !strings.Contains(ps, `indexers install --from`) || !strings.Contains(ps, `--yes`) {
		t.Error("install.ps1 -Full does not run graphlume indexers install --from <pack> --yes")
	}
	if !strings.Contains(ps, "no toolchain pack") {
		t.Error("install.ps1 does not refuse -Full on a platform with no pack (x86) before downloading anything")
	}
}

// hostTarget is the os and arch install.sh picks on this machine, or a skip.
func hostTarget(t *testing.T) (osName, arch string) {
	t.Helper()
	osName = map[string]string{"darwin": "darwin", "linux": "linux"}[runtime.GOOS]
	arch = map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if osName == "" || arch == "" {
		t.Skipf("install.sh has no archive for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	// uname decides the archive, not the Go toolchain: an amd64 toolchain on
	// an arm64 machine still installs the arm64 archive.
	if out, err := exec.Command("uname", "-m").Output(); err == nil {
		switch strings.TrimSpace(string(out)) {
		case "x86_64", "amd64":
			arch = "amd64"
		case "arm64", "aarch64":
			arch = "arm64"
		}
	}
	// As install.sh does: a process under Rosetta on Apple silicon reports
	// x86_64, and the machine still gets the arm64 archive.
	if osName == "darwin" && arch == "amd64" {
		if out, err := exec.Command("sysctl", "-n", "sysctl.proc_translated").Output(); err == nil && strings.TrimSpace(string(out)) == "1" {
			arch = "arm64"
		}
	}
	return osName, arch
}

// tarMember is one file of a test archive.
type tarMember struct {
	name, body string
	mode       int64
}

// tarBytes is an uncompressed tar of members.
func tarBytes(t *testing.T, members []tarMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: m.mode, Size: int64(len(m.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(m.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// compress compresses b as the release does for a name ending .tar.xz (the
// xz command; the test is skipped without it) or .tar.gz.
func compress(t *testing.T, name string, b []byte) []byte {
	t.Helper()
	if strings.HasSuffix(name, ".tar.xz") {
		if _, err := exec.LookPath("xz"); err != nil {
			t.Skip("xz is not on PATH")
		}
		cmd := exec.Command("xz", "-c")
		cmd.Stdin = bytes.NewReader(b)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// addAsset writes data into release as name and appends its hash to the
// release's SHA256SUMS. It returns the hash.
func addAsset(t *testing.T, release, name string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(release, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	f, err := os.OpenFile(filepath.Join(release, "SHA256SUMS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the test's own directory
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := fmt.Fprintf(f, "%s  %s\n", hex.EncodeToString(sum[:]), name); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(sum[:])
}

// standInBinary prints its version for any command and, when
// GRAPHLUME_STANDIN_LOG is set, appends its arguments to that file.
func standInBinary(version string) string {
	return "#!/bin/sh\n[ -z \"${GRAPHLUME_STANDIN_LOG:-}\" ] || echo \"$*\" >> \"$GRAPHLUME_STANDIN_LOG\"\n" +
		"echo \"graphlume " + version + " (stand-in)\"\n"
}

// installShRelease lays out, in a temporary directory, the release install.sh
// asks for on this machine (installShReleaseFor with this machine's target).
func installShRelease(t *testing.T, version string) (release, archive, sums, sumHex string) {
	t.Helper()
	osName, arch := hostTarget(t)
	return installShReleaseFor(t, version, osName, arch, ".tar.xz")
}

// installShReleaseFor lays out the release for osName/arch: the archive (with
// the members build-release.yml packs and a stand-in binary that prints its
// version) and a SHA256SUMS that also lists a second archive whose name
// contains the first. ext is .tar.xz, or .tar.gz for a release before v1.1.0.
// It returns the directory, the archive name, the SHA256SUMS text and the
// archive's hash.
func installShReleaseFor(t *testing.T, version, osName, arch, ext string) (release, archive, sums, sumHex string) {
	t.Helper()
	release = t.TempDir()
	archive = fmt.Sprintf("graphlume_%s_%s_%s%s", version, osName, arch, ext)

	// The members the workflow packs, at the root, with a stand-in binary.
	var members []string
	want := fmt.Sprintf("graphlume_${VERSION}_%s_%s.tar.xz", osName, arch)
	for _, a := range workflowArchives(t) {
		if a.name == want {
			members = a.members
		}
	}
	if len(members) == 0 {
		t.Fatalf("build-release.yml builds no %s", want)
	}
	var files []tarMember
	for _, m := range members {
		tm := tarMember{name: m, body: m + "\n", mode: 0o644}
		if m == "graphlume" {
			tm.body, tm.mode = standInBinary(version), 0o755
		}
		files = append(files, tm)
	}
	data := compress(t, archive, tarBytes(t, files))
	// A second archive whose name contains the first, as a real SHA256SUMS
	// can: the lookup must not take its hash.
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS"),
		[]byte(strings.Repeat("0", 64)+"  "+archive+".sbom\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sumHex = addAsset(t, release, archive, data)
	b, err := os.ReadFile(filepath.Join(release, "SHA256SUMS")) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	return release, archive, string(b), sumHex
}

// serveCurl is a stand-in for curl -fsSL [-C -] <url> -o <file>: it serves
// the URL's last path element from release, and exits 22 (an HTTP error) for
// a file the release does not have. With log set it records each name.
func serveCurl(release, log string) string {
	body := "#!/bin/sh\nurl=\"\"; out=\"\"\nwhile [ $# -gt 0 ]; do\n  case \"$1\" in\n    -o) out=\"$2\"; shift 2 ;;\n" +
		"    -*) shift ;;\n    *) url=\"$1\"; shift ;;\n  esac\ndone\n"
	if log != "" {
		body += "echo \"${url##*/}\" >> \"" + log + "\"\n"
	}
	return body + "[ -f \"" + release + "/${url##*/}\" ] || exit 22\ncp \"" + release + "/${url##*/}\" \"$out\"\n"
}

// runInstallSh runs install.sh with args, PATH holding bin (the stand-ins)
// and the host tools, and env added. It returns the combined output.
func runInstallSh(t *testing.T, bin string, env []string, args ...string) (string, error) {
	t.Helper()
	script, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	tools := hostTools(t)
	cmd := exec.Command(filepath.Join(tools, "sh"), append([]string{script}, args...)...) //nolint:gosec // the repository's own installer
	cmd.Env = append(append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+tools, "HOME="+t.TempDir()), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Runs install.sh for real, against a release laid out exactly as the workflow
// lays one out, with `curl` replaced by a script that serves it from disk.
// This is the test that would have caught `ln -sf X X`: the installer ran to
// the end only on paper.
func TestInstallShInstallsFromAReleaseArchive(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk", "uname"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}

	const version = "v9.9.9"
	release, _, sums, sumHex := installShRelease(t, version)

	bin := t.TempDir()
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))

	dest := filepath.Join(t.TempDir(), "bin")
	out, err := runInstallSh(t, bin, nil, "--dir", dest, "--version", version)
	if err != nil {
		t.Fatalf("install.sh failed: %v\n%s", err, out)
	}

	installed := filepath.Join(dest, "graphlume")
	info, err := os.Lstat(installed)
	if err != nil {
		t.Fatalf("nothing was installed: %v\n%s", err, out)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("%s is %v, want an executable regular file\n%s", installed, info.Mode(), out)
	}
	ran, err := exec.Command(installed, "version").CombinedOutput() //nolint:gosec // the stand-in this test just installed
	if err != nil || !strings.Contains(string(ran), version) {
		t.Errorf("the installed command does not run: %v\n%s", err, ran)
	}
	if !strings.Contains(out, "graphlume "+version) {
		t.Errorf("install.sh did not finish by running the installed command:\n%s", out)
	}
	if strings.Contains(out, "toolchain pack") {
		t.Errorf("install.sh without --full mentions the toolchain pack:\n%s", out)
	}

	// And it refuses an archive whose checksum does not match.
	bad := strings.Replace(sums, sumHex, strings.Repeat("1", 64), 1)
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS"), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runInstallSh(t, bin, nil, "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version); err == nil || !strings.Contains(out, "checksum mismatch") {
		t.Errorf("install.sh accepted an archive with the wrong checksum: %v\n%s", err, out)
	}
}

// A release made before v1.1.0 published .tar.gz archives: install.sh takes
// the name SHA256SUMS lists, so --version v1.0.0 still installs.
func TestInstallShInstallsAGzipReleaseBeforeXz(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	osName, arch := hostTarget(t)
	const version = "v1.0.0"
	release, archive, _, _ := installShReleaseFor(t, version, osName, arch, ".tar.gz")
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, log), "#!/bin/sh\n"))
	dest := filepath.Join(t.TempDir(), "bin")
	out, err := runInstallSh(t, bin, nil, "--dir", dest, "--version", version)
	if err != nil {
		t.Fatalf("install.sh did not install a .tar.gz release: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(log) //nolint:gosec // the stand-in's own log
	if !strings.Contains(string(calls), archive) || strings.Contains(string(calls), ".tar.xz") {
		t.Errorf("install.sh asked for the wrong archive; calls:\n%s", calls)
	}
}

// A tar that cannot read xz (GNU tar without the xz program) fails with a
// message that says so and what to install, not with tar's own error alone.
func TestInstallShSaysWhenTarCannotReadXz(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	const version = "v9.9.9"
	release, _, _, _ := installShRelease(t, version)
	bin := t.TempDir()
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))
	writeStub(t, bin, "tar", "echo 'tar: xz: Cannot exec: No such file or directory' >&2\nexit 2\n")
	dest := filepath.Join(t.TempDir(), "bin")
	out, err := runInstallSh(t, bin, nil, "--dir", dest, "--version", version)
	if err == nil || !strings.Contains(out, "cannot read .tar.xz") || !strings.Contains(out, "Install xz") {
		t.Fatalf("install.sh with a tar that cannot read xz: %v\n%s", err, out)
	}
	if fileExists(filepath.Join(dest, "graphlume")) {
		t.Error("install.sh installed a binary it could not unpack")
	}
}

// --full installs the binary, then downloads the toolchain pack for this
// platform, checks it against SHA256SUMS like the archive, and has the
// installed binary install it with `indexers install --from <pack> --yes`.
func TestInstallShFullInstallsTheToolchainPack(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk", "uname", "cp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	sh := repoFile(t, "install.sh")
	if !strings.Contains(sh, `pack="graphlume-toolchains_${VERSION}_${pack_os}_${arch}.tar.gz"`) {
		t.Fatal("install.sh does not name the toolchain pack as build-release.yml builds it")
	}
	if strings.Contains(sh, "graphlume-full_") || strings.Contains(sh, "share/graphlume") {
		t.Error("install.sh still installs the full edition's archive or share folder")
	}
	const version = "v9.9.9"
	osName, arch := hostTarget(t)
	release, _, _, _ := installShReleaseFor(t, version, osName, arch, ".tar.xz")
	pack := "graphlume-toolchains_" + version + "_" + osName + "_" + arch + ".tar.gz"
	packSum := addAsset(t, release, pack, compress(t, pack, tarBytes(t, []tarMember{{"manifest.json", "{}\n", 0o644}})))

	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, calls), "#!/bin/sh\n"))
	ran := filepath.Join(t.TempDir(), "ran")
	dest := filepath.Join(t.TempDir(), "bin")
	out, err := runInstallSh(t, bin, []string{"GRAPHLUME_STANDIN_LOG=" + ran}, "--full", "--dir", dest, "--version", version)
	if err != nil {
		t.Fatalf("install.sh --full failed: %v\n%s", err, out)
	}
	if fi, err := os.Stat(filepath.Join(dest, "graphlume")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("binary: %v\n%s", err, out)
	}
	got, _ := os.ReadFile(ran) //nolint:gosec // the stand-in's own log
	if !regexp.MustCompile(`(?m)^indexers install --from \S+/` + regexp.QuoteMeta(pack) + ` --yes$`).Match(got) {
		t.Errorf("install.sh --full did not have the binary install %s; the binary ran with:\n%s\n%s", pack, got, out)
	}
	if fileExists(filepath.Join(filepath.Dir(dest), "share")) {
		t.Error("install.sh --full still made a share folder beside the binary")
	}

	// A pack that does not match SHA256SUMS is refused before anything is
	// installed.
	b, _ := os.ReadFile(filepath.Join(release, "SHA256SUMS")) //nolint:gosec // the test's own file
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS"), []byte(strings.Replace(string(b), packSum, strings.Repeat("2", 64), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	dest2 := filepath.Join(t.TempDir(), "bin")
	if out, err := runInstallSh(t, bin, nil, "--full", "--dir", dest2, "--version", version); err == nil || !strings.Contains(out, "checksum mismatch for "+pack) {
		t.Errorf("install.sh --full accepted a pack with the wrong checksum: %v\n%s", err, out)
	}
	if fileExists(filepath.Join(dest2, "graphlume")) {
		t.Error("install.sh --full installed the binary before refusing the pack")
	}

	// A release that publishes no pack for this platform is refused before
	// any download but SHA256SUMS.
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS"), b[:strings.Index(string(b), packSum)], 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(calls)
	if out, err := runInstallSh(t, bin, nil, "--full", "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version); err == nil || !strings.Contains(out, "without --full") {
		t.Errorf("install.sh --full with no pack published: %v\n%s", err, out)
	}
	if c, _ := os.ReadFile(calls); strings.TrimSpace(string(c)) != "SHA256SUMS" { //nolint:gosec // the stand-in's own log
		t.Errorf("install.sh --full downloaded more than SHA256SUMS before refusing; calls:\n%s", c)
	}
}

// On musl Linux (Alpine) GraphLume looks for linux-musl toolchains, so --full
// fetches the linux-musl pack, which exists for amd64 only; on arm64 musl it
// is refused before anything is downloaded. uname and ldd are stand-ins that
// describe an Alpine machine.
func TestInstallShFullOnMuslUsesTheMuslPack(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	if !strings.Contains(strings.Join(indexer.PackPlatforms, " "), "linux-musl/amd64") {
		t.Fatal("no linux-musl/amd64 pack is built; install.sh --full asks for one")
	}
	const version = "v9.9.9"
	release, archive, _, _ := installShReleaseFor(t, version, "linux", "amd64", ".tar.xz")
	pack := "graphlume-toolchains_" + version + "_linux-musl_amd64.tar.gz"
	addAsset(t, release, pack, compress(t, pack, tarBytes(t, []tarMember{{"manifest.json", "{}\n", 0o644}})))

	alpine := func(machine string) (string, string) {
		bin := t.TempDir()
		log := filepath.Join(t.TempDir(), "curl-calls")
		writeStub(t, bin, "uname", "case \"$1\" in -s) echo Linux ;; -m) echo "+machine+" ;; *) echo Linux ;; esac\n")
		writeStub(t, bin, "ldd", "echo 'musl libc (x86_64)' >&2\necho 'Version 1.2.5' >&2\nexit 1\n")
		writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, log), "#!/bin/sh\n"))
		return bin, log
	}

	bin, log := alpine("x86_64")
	ran := filepath.Join(t.TempDir(), "ran")
	out, err := runInstallSh(t, bin, []string{"GRAPHLUME_STANDIN_LOG=" + ran}, "--full", "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version)
	if err != nil {
		t.Fatalf("install.sh --full on amd64 musl: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(log) //nolint:gosec // the stand-in's own log
	if !strings.Contains(string(calls), archive) || !strings.Contains(string(calls), pack) {
		t.Errorf("install.sh --full on musl did not fetch %s and %s; calls:\n%s", archive, pack, calls)
	}
	if got, _ := os.ReadFile(ran); !strings.Contains(string(got), "indexers install --from") || !strings.Contains(string(got), pack) { //nolint:gosec // the stand-in's own log
		t.Errorf("the binary did not install the musl pack; it ran with:\n%s", got)
	}

	// arm64 musl (Alpine on ARM) has its own pack.
	release2, archive2, _, _ := installShReleaseFor(t, version, "linux", "arm64", ".tar.xz")
	pack2 := "graphlume-toolchains_" + version + "_linux-musl_arm64.tar.gz"
	addAsset(t, release2, pack2, compress(t, pack2, tarBytes(t, []tarMember{{"manifest.json", "{}\n", 0o644}})))
	bin = t.TempDir()
	log = filepath.Join(t.TempDir(), "curl-calls")
	writeStub(t, bin, "uname", "case \"$1\" in -s) echo Linux ;; -m) echo aarch64 ;; *) echo Linux ;; esac\n")
	writeStub(t, bin, "ldd", "echo 'musl libc (aarch64)' >&2\nexit 1\n")
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release2, log), "#!/bin/sh\n"))
	out, err = runInstallSh(t, bin, []string{"GRAPHLUME_STANDIN_LOG=" + ran}, "--full", "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version)
	if err != nil {
		t.Fatalf("install.sh --full on arm64 musl: %v\n%s", err, out)
	}
	calls, _ = os.ReadFile(log) //nolint:gosec // the stand-in's own log
	if !strings.Contains(string(calls), archive2) || !strings.Contains(string(calls), pack2) {
		t.Errorf("install.sh --full on arm64 musl did not fetch %s and %s; calls:\n%s", archive2, pack2, calls)
	}
}

// install.sh names the archive for 32-bit ARM, 32-bit x86 and FreeBSD from
// uname, and refuses a combination the release does not build.
func TestInstallShDetectsArmv7(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	const version = "v9.9.9"
	for _, tc := range []struct{ sys, machine, osName, arch string }{
		{"Linux", "armv7l", "linux", "armv7"},
		{"Linux", "armv8l", "linux", "armv7"},
		{"Linux", "i686", "linux", "386"},
		{"Linux", "i386", "linux", "386"},
		{"FreeBSD", "amd64", "freebsd", "amd64"},
		{"FreeBSD", "arm64", "freebsd", "arm64"},
	} {
		release, archive, _, _ := installShReleaseFor(t, version, tc.osName, tc.arch, ".tar.xz")
		bin := t.TempDir()
		log := filepath.Join(t.TempDir(), "curl-calls")
		writeStub(t, bin, "uname", "case \"$1\" in -s) echo "+tc.sys+" ;; -m) echo "+tc.machine+" ;; *) echo "+tc.sys+" ;; esac\n")
		writeStub(t, bin, "ldd", "echo 'ldd (GNU libc) 2.36'\n")
		writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, log), "#!/bin/sh\n"))
		out, err := runInstallSh(t, bin, nil, "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version)
		if err != nil {
			t.Errorf("%s %s: install.sh failed: %v\n%s", tc.sys, tc.machine, err, out)
			continue
		}
		if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), archive) { //nolint:gosec // the stand-in's own log
			t.Errorf("%s %s: want a download of %s; calls:\n%s", tc.sys, tc.machine, archive, calls)
		}
	}

	// --full has no pack for these platforms; refuse before downloading.
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "curl-calls")
	writeStub(t, bin, "uname", "case \"$1\" in -s) echo Linux ;; -m) echo armv7l ;; *) echo Linux ;; esac\n")
	writeStub(t, bin, "ldd", "echo 'ldd (GNU libc) 2.36'\n")
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(t.TempDir(), log), "#!/bin/sh\n"))
	out, err := runInstallSh(t, bin, nil, "--full", "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version)
	if err == nil || !strings.Contains(out, "no toolchain pack") {
		t.Errorf("--full on armv7: %v\n%s", err, out)
	}
	if calls, _ := os.ReadFile(log); len(calls) > 0 { //nolint:gosec // the stand-in's own log
		t.Errorf("install.sh downloaded before refusing:\n%s", calls)
	}

	// A build the release does not make is refused by name.
	writeStub(t, bin, "uname", "case \"$1\" in -s) echo FreeBSD ;; -m) echo armv7l ;; *) echo FreeBSD ;; esac\n")
	if out, err := runInstallSh(t, bin, nil, "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version); err == nil || !strings.Contains(out, "unsupported") {
		t.Errorf("FreeBSD armv7: %v\n%s", err, out)
	}
}

// A connection dropped halfway through the archive is resumed from where it
// stopped (curl -C -) and the install completes; an HTTP error, such as a tag
// with no such asset, is reported at once and not retried. The stand-in curl
// writes half the archive and exits 18 (a partial transfer) the first time,
// and on a resumed call appends the rest.
func TestInstallShResumesAnInterruptedDownload(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk", "uname", "head", "tail", "wc"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	const version = "v9.9.8"
	release, archive, _, _ := installShRelease(t, version)
	info, err := os.Stat(filepath.Join(release, archive))
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	fake := `#!/bin/sh
url=""; out=""; resume=0
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -C) resume=1; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
name="${url##*/}"
echo "$name resume=$resume" >> "$FAKE_LOG"
src="$FAKE_RELEASE/$name"
if [ "$FAKE_MODE" = http-error ] && [ "$name" != SHA256SUMS ]; then exit 22; fi
if [ "$name" != SHA256SUMS ] && [ ! -f "$FAKE_STATE" ]; then
  : > "$FAKE_STATE"
  head -c "$FAKE_HALF" "$src" > "$out"
  exit 18
fi
if [ "$resume" = 1 ] && [ -f "$out" ]; then
  have=$(wc -c < "$out" | tr -d ' ')
  tail -c +$((have + 1)) "$src" >> "$out"
else
  cp "$src" "$out"
fi
`
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(fake), 0o755); err != nil { //nolint:gosec // a test double that must be executable
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode string) (string, string, error) {
		state := t.TempDir()
		log := filepath.Join(state, "calls")
		cmd := exec.Command("sh", script, "--dir", filepath.Join(t.TempDir(), "bin"), "--version", version) //nolint:gosec // the repository's own installer
		cmd.Env = append(os.Environ(),
			"PATH="+bin+string(os.PathListSeparator)+hostTools(t), "HOME="+t.TempDir(),
			"FAKE_LOG="+log, "FAKE_RELEASE="+release, "FAKE_STATE="+filepath.Join(state, "dropped"),
			"FAKE_MODE="+mode, fmt.Sprintf("FAKE_HALF=%d", info.Size()/2))
		out, err := cmd.CombinedOutput()
		calls, _ := os.ReadFile(log) //nolint:gosec // the stand-in's own log
		return string(out), string(calls), err
	}

	out, calls, err := run("drop")
	if err != nil {
		t.Fatalf("install.sh did not recover from a dropped download: %v\n%s\ncalls:\n%s", err, out, calls)
	}
	if want := "SHA256SUMS resume=1\n" + archive + " resume=1\n" + archive + " resume=1\n"; !strings.HasPrefix(calls, want) {
		t.Errorf("install.sh did not resume the archive with -C - after the drop; calls:\n%s", calls)
	}
	if !strings.Contains(out, "attempt 2 of 4") || !strings.Contains(out, "graphlume "+version) {
		t.Errorf("install.sh did not say it resumed, or did not finish:\n%s", out)
	}

	out, calls, err = run("http-error")
	if err == nil || !strings.Contains(out, "could not download") {
		t.Errorf("install.sh did not stop on an HTTP error: %v\n%s", err, out)
	}
	if n := strings.Count(calls, archive); n != 1 {
		t.Errorf("install.sh asked for %s %d times after an HTTP error, want once:\n%s", archive, n, calls)
	}
}

// hostTools returns a directory of symbolic links to the system tools
// install.sh and its test stand-ins use, so a test's PATH holds those and
// the stand-ins it adds, and nothing else installed on this machine (a real
// cosign or gh would change the result).
func hostTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range []string{"sh", "tar", "gzip", "xz", "awk", "uname", "sed", "head", "tail", "wc", "tr", "cut",
		"mktemp", "rm", "cp", "mv", "install", "chmod", "mkdir", "cat", "sleep", "sysctl", "xattr", "sha256sum",
		"shasum", "env", "ls", "dirname", "basename", "grep", "printf", "perl", "ln", "readlink"} {
		p, err := exec.LookPath(tool)
		if tool == "sh" {
			// Debian's and Ubuntu's sh. It sets no variable bash would (SHELL),
			// so a script that needs one fails here as it does there.
			if dash, derr := exec.LookPath("dash"); derr == nil {
				p, err = dash, nil
			}
		}
		if err != nil {
			continue
		}
		if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// writeStub writes an executable shell script into dir.
func writeStub(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // a test double that must be executable
		t.Fatal(err)
	}
}

// The installer verifies what this machine can: the cosign signature on
// SHA256SUMS (bound to the release workflow and the tag), else the build
// provenance with gh, else one line saying provenance was not checked. A
// verification that fails always aborts; --require-provenance (or
// GRAPHLUME_REQUIRE_PROVENANCE=1) turns "not checked" into an error.
func TestInstallShVerifiesProvenanceWhenItCan(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	const version = "v9.9.7"
	release, _, _, _ := installShRelease(t, version)
	if err := os.WriteFile(filepath.Join(release, "SHA256SUMS.sigstore.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	tools := hostTools(t)
	curl := "url=\"\"; out=\"\"\nwhile [ $# -gt 0 ]; do\n  case \"$1\" in\n    -o) out=\"$2\"; shift 2 ;;\n    -C) shift 2 ;;\n" +
		"    -*) shift ;;\n    *) url=\"$1\"; shift ;;\n  esac\ndone\ncp \"" + release + "/${url##*/}\" \"$out\"\n"

	type stubs struct{ cosign, gh string } // empty = absent
	cases := []struct {
		name    string
		stubs   stubs
		args    []string
		env     []string
		ok      bool
		want    string
		wantLog string
	}{
		{name: "cosign verifies", stubs: stubs{cosign: `echo "$*" >> "$STUB_LOG"; exit 0`},
			ok: true, want: "verified with cosign",
			wantLog: "verify-blob --bundle"},
		{name: "cosign refuses", stubs: stubs{cosign: `echo "no matching signatures" >&2; exit 1`},
			ok: false, want: "does not verify"},
		{name: "gh verifies", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.97.0 (2026-07-31)";; auth) exit 0;; attestation) echo "$*" >> "$STUB_LOG"; exit 0;; esac`},
			ok: true, want: "verified with gh attestation verify",
			wantLog: "--signer-workflow sutrakam/graphlume/.github/workflows/build-release.yml --source-ref refs/tags/" + version},
		{name: "gh refuses", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.97.0";; auth) exit 0;; attestation) exit 1;; esac`},
			ok: false, want: "does not verify"},
		{name: "gh too old", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.60.1";; *) exit 0;; esac`},
			ok: true, want: "provenance not checked"},
		{name: "gh signed out", stubs: stubs{gh: `case "$1" in --version) echo "gh version 2.97.0";; auth) exit 1;; esac`},
			ok: true, want: "provenance not checked"},
		{name: "nothing to verify with", ok: true, want: "provenance not checked"},
		{name: "required by flag", args: []string{"--require-provenance"}, ok: false, want: "provenance not checked"},
		{name: "required by env", env: []string{"GRAPHLUME_REQUIRE_PROVENANCE=1"}, ok: false, want: "provenance not checked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			writeStub(t, bin, "curl", curl)
			if tc.stubs.cosign != "" {
				writeStub(t, bin, "cosign", tc.stubs.cosign)
			}
			if tc.stubs.gh != "" {
				writeStub(t, bin, "gh", tc.stubs.gh)
			}
			log := filepath.Join(t.TempDir(), "stub.log")
			dest := filepath.Join(t.TempDir(), "bin")
			args := append([]string{script, "--dir", dest, "--version", version}, tc.args...)
			cmd := exec.Command(filepath.Join(tools, "sh"), args...) //nolint:gosec // the repository's own installer
			cmd.Env = append([]string{"PATH=" + bin + string(os.PathListSeparator) + tools, "HOME=" + t.TempDir(), "STUB_LOG=" + log}, tc.env...)
			out, err := cmd.CombinedOutput()
			if tc.ok != (err == nil) {
				t.Fatalf("install.sh ok=%v, want %v: %v\n%s", err == nil, tc.ok, err, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
			if !tc.ok && fileExists(filepath.Join(dest, "graphlume")) {
				t.Errorf("a refused install still installed the binary")
			}
			if tc.wantLog != "" {
				got, _ := os.ReadFile(log) //nolint:gosec // the stub's own log
				if !strings.Contains(string(got), tc.wantLog) {
					t.Errorf("verifier was called with %q, want it to contain %q", got, tc.wantLog)
				}
			}
		})
	}
	// The cosign identity is the release workflow at this exact tag.
	sh := repoFile(t, "install.sh")
	for _, want := range []string{
		`--certificate-identity "$cert_identity"`,
		`cert_identity="https://github.com/${REPO}/.github/workflows/release.yml@refs/tags/${VERSION}"`,
		`--certificate-oidc-issuer "$oidc_issuer"`,
		"--deny-self-hosted-runners",
	} {
		if !strings.Contains(sh, want) {
			t.Errorf("install.sh lacks %s", want)
		}
	}
}

// install.ps1 verifies provenance the way install.sh does: cosign first,
// then gh 2.67+, else a warning, and -RequireProvenance or
// GRAPHLUME_REQUIRE_PROVENANCE=1 makes "not checked" an error.
func TestInstallPS1VerifiesProvenanceLikeInstallSh(t *testing.T) {
	parallelTest(t)
	ps := repoFile(t, "install.ps1")
	for _, want := range []string{
		"[switch]$RequireProvenance",
		`$env:GRAPHLUME_REQUIRE_PROVENANCE -eq "1"`,
		`$identity = "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$Version"`,
		"verify-blob --bundle $bundle --certificate-identity $identity --certificate-oidc-issuer $issuer",
		`--signer-workflow "$repo/.github/workflows/$signer" --source-ref "refs/tags/$Version" --deny-self-hosted-runners`,
		`foreach ($signer in @("build-release.yml", "release.yml"))`,
		"provenance not checked",
		"function Test-GhVersion",
	} {
		if !strings.Contains(ps, want) {
			t.Errorf("install.ps1 lacks %s", want)
		}
	}
	// The verification runs after the checksum and before the archive is
	// unblocked and expanded.
	iSum := strings.Index(ps, "checksum mismatch")
	iVer := strings.Index(ps, "provenance not checked")
	iExp := strings.Index(ps, "Expand-Archive")
	if iSum >= iVer || iVer >= iExp {
		t.Error("install.ps1 must verify provenance after the checksum and before Expand-Archive")
	}
}

// A release without a sigstore bundle (a 404 on SHA256SUMS.sigstore.json)
// warns and falls back to the checksum check, as install.sh does, instead of
// stopping the install. The bundle fetch asks Get-Release to allow a 404.
func TestInstallPS1MissingBundleWarns(t *testing.T) {
	ps := repoFile(t, "install.ps1")
	for _, want := range []string{
		"[switch]$AllowMissing",
		"if ($status -eq 404 -and $AllowMissing) { return $false }",
		`Get-Release "$base/SHA256SUMS.sigstore.json" $bundle -AllowMissing`,
		"has no SHA256SUMS.sigstore.json; the signature on SHA256SUMS is not checked; checksum only",
	} {
		if !strings.Contains(ps, want) {
			t.Errorf("install.ps1 lacks %s", want)
		}
	}
	// The warning belongs to the missing-bundle branch, before the gh check
	// that runs next when no cosign signature was verified.
	iWarn := strings.Index(ps, "has no SHA256SUMS.sigstore.json")
	iGh := strings.Index(ps, "$gh.Source auth status")
	if iWarn < 0 || iGh < 0 || iWarn >= iGh {
		t.Error("install.ps1 must warn about the missing bundle before the gh provenance check")
	}
}

// serveWget is a stand-in for wget -q [-c] -O <file> <url>: it serves the
// URL's last path element from release, and exits 8 (a server error response)
// for a file the release does not have.
func serveWget(release string) string {
	return "url=\"\"; out=\"\"\nwhile [ $# -gt 0 ]; do\n  case \"$1\" in\n    -O) out=\"$2\"; shift 2 ;;\n" +
		"    -*) shift ;;\n    *) url=\"$1\"; shift ;;\n  esac\ndone\n" +
		"[ -f \"" + release + "/${url##*/}\" ] || exit 8\ncp \"" + release + "/${url##*/}\" \"$out\"\n"
}

// With no curl on PATH install.sh downloads with wget; with neither it exits
// 3 and says what to install.
func TestInstallShWgetFallback(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk", "uname"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	const version = "v9.9.9"
	release, _, _, _ := installShRelease(t, version)

	bin := t.TempDir()
	writeStub(t, bin, "wget", serveWget(release))
	dest := filepath.Join(t.TempDir(), "bin")
	out, err := runInstallSh(t, bin, nil, "--dir", dest, "--version", version)
	if err != nil {
		t.Fatalf("install.sh failed with only wget: %v\n%s", err, out)
	}
	if _, err := os.Lstat(filepath.Join(dest, "graphlume")); err != nil {
		t.Errorf("nothing was installed with wget: %v\n%s", err, out)
	}

	out, err = runInstallSh(t, t.TempDir(), nil, "--dir", dest, "--version", version)
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Errorf("with neither curl nor wget want exit 3, got %v\n%s", err, out)
	}
	if !strings.Contains(out, "curl or wget") {
		t.Errorf("the message does not name curl or wget:\n%s", out)
	}
}

// install.sh --uninstall removes the binary, asks it to remove its hooks, and
// takes out the PATH lines the installer added; ~/.graphlume stays unless
// --purge is given. A line the user wrote themselves is never touched.
func TestInstallShUninstall(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}

	setup := func() (home, dir, log, rc string) {
		home = t.TempDir()
		dir = filepath.Join(home, "bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		log = filepath.Join(t.TempDir(), "calls.log")
		if err := os.WriteFile(filepath.Join(dir, "graphlume"), []byte(standInBinary("v9.9.9")), 0o755); err != nil { //nolint:gosec // a stand-in executable
			t.Fatal(err)
		}
		rc = filepath.Join(home, ".zshrc")
		body := "export KEEP=1\n\n# added by the GraphLume installer\nexport PATH=\"" + dir + ":$PATH\"\n" +
			"export PATH=\"" + dir + ":$PATH\" # mine\nexport AFTER=2\n"
		if err := os.WriteFile(rc, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".graphlume"), 0o755); err != nil {
			t.Fatal(err)
		}
		return home, dir, log, rc
	}
	bin := t.TempDir()

	home, dir, log, rc := setup()
	out, err := runInstallSh(t, bin, []string{"HOME=" + home, "GRAPHLUME_STANDIN_LOG=" + log}, "--uninstall", "--dir", dir)
	if err != nil {
		t.Fatalf("--uninstall failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "graphlume")); !os.IsNotExist(err) {
		t.Errorf("the binary is still installed: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(log) //nolint:gosec // the test's own file
	if !strings.Contains(string(calls), "hooks remove --all") {
		t.Errorf("the hooks were not removed through the binary; it was called with %q", calls)
	}
	got, _ := os.ReadFile(rc) //nolint:gosec // the test's own file
	if strings.Contains(string(got), "added by the GraphLume installer") || strings.Count(string(got), dir) != 1 {
		t.Errorf("the installer's PATH lines were not removed exactly:\n%s", got)
	}
	if !strings.Contains(string(got), "export KEEP=1") || !strings.Contains(string(got), "export AFTER=2") || !strings.Contains(string(got), "# mine") {
		t.Errorf("--uninstall changed lines it did not write:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".graphlume")); err != nil {
		t.Errorf("~/.graphlume was removed without --purge: %v", err)
	}

	// --purge also removes ~/.graphlume.
	home, dir, log, _ = setup()
	if out, err := runInstallSh(t, bin, []string{"HOME=" + home, "GRAPHLUME_STANDIN_LOG=" + log}, "--uninstall", "--purge", "--dir", dir); err != nil {
		t.Fatalf("--uninstall --purge failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".graphlume")); !os.IsNotExist(err) {
		t.Errorf("~/.graphlume survived --purge: %v", err)
	}

	// --purge alone is a mistake, not an install.
	if out, err := runInstallSh(t, bin, nil, "--purge"); err == nil || !strings.Contains(out, "--uninstall") {
		t.Errorf("--purge without --uninstall was accepted: %v\n%s", err, out)
	}
}

// A running graphlume.exe cannot be overwritten on Windows, but it can be
// renamed. install.ps1 must move the old binary aside before the copy, and
// sweep the *.old leftovers on the next run (the process that held the file
// has exited by then).
func TestInstallPS1UpgradesAroundARunningExe(t *testing.T) {
	parallelTest(t)
	src := repoFile(t, "install.ps1")
	rename := strings.Index(src, `graphlume.exe.old`)
	if rename < 0 {
		t.Fatal("install.ps1 never renames the running exe to graphlume.exe.old")
	}
	if !strings.Contains(src, "Remove-Item -Force $aside") {
		t.Fatal("install.ps1 does not delete the graphlume.exe.old a previous upgrade left")
	}
	// -Dir is the user's choice (C:\tools, say): a sweep of every *.old there
	// would delete other programs' files.
	if strings.Contains(src, `-Filter "*.old"`) {
		t.Error("install.ps1 deletes every *.old file in the install directory, not just its own")
	}
	copyAt := strings.Index(src, `Copy-Item -Path $src`)
	if copyAt < 0 {
		t.Fatal("install.ps1 no longer copies the new exe")
	}
	if !strings.Contains(src[:copyAt], "Move-Item") {
		t.Error("install.ps1 must move the old exe aside before Copy-Item")
	}
	if !strings.Contains(src[copyAt:], "Move-Item") {
		t.Error("install.ps1 must restore the old exe when the copy fails")
	}
}

// install.ps1 adds the install directory to the user PATH for later sessions.
// The current PowerShell session keeps its own copy of PATH, so the script must
// also add the directory there; otherwise `graphlume` is not found in the same
// window until it is reopened. The pwsh run is in 12.32; this checks the script.
func TestInstallPS1PathSetForSession(t *testing.T) {
	parallelTest(t)
	src := repoFile(t, "install.ps1")
	userSet := strings.Index(src, `SetEnvironmentVariable("Path", $newPath, "User")`)
	if userSet < 0 {
		t.Fatal("install.ps1 no longer writes the user PATH")
	}
	sessionSet := strings.Index(src, `$env:Path = "$env:Path;$Dir"`)
	if sessionSet < 0 {
		t.Fatal("install.ps1 does not add the install dir to $env:Path for the current session")
	}
	if sessionSet < userSet {
		t.Error("install.ps1 sets the session PATH before the user PATH; it should follow it")
	}
	if !strings.Contains(src[:sessionSet], `($env:Path -split ';') -notcontains $Dir`) {
		t.Error("install.ps1 must add the install dir to the session PATH only when it is missing")
	}
}

// install.ps1 resolves "latest" through the releases/latest redirect: GitHub
// answers with a Location header naming the tag, which does not count against
// the unauthenticated API rate limit that the api.github.com call did. The
// behavioural pwsh test (Pester, card 12.32, "latest via redirect") runs where
// pwsh is installed.
func TestInstallPS1ResolvesLatestThroughRedirect(t *testing.T) {
	parallelTest(t)
	ps := repoFile(t, "install.ps1")
	if strings.Contains(ps, "api.github.com") {
		t.Error("install.ps1 resolves latest through the GitHub API; it must follow the releases/latest redirect instead")
	}
	if !strings.Contains(ps, "/releases/latest") {
		t.Fatal("install.ps1 does not request /releases/latest")
	}
	if !strings.Contains(ps, "AllowAutoRedirect = $false") {
		t.Error("install.ps1 does not stop at the releases/latest redirect, so it cannot read the Location header")
	}
	if !strings.Contains(ps, `$loc = $resp.Headers["Location"]`) {
		t.Error("install.ps1 does not read the tag from the Location header of releases/latest")
	}
}

// The Pester file that exercises install.ps1 against a local release server,
// and the install.ps1 hook that points it there.
const installPS1Pester = "scripts/test/install_ps1.Tests.ps1"

// The structural half of TestInstallPS1: it runs everywhere, so a missing
// Pester case or a missing host hook fails on a machine with no PowerShell.
func TestInstallPS1PesterCoversTheInstaller(t *testing.T) {
	parallelTest(t)
	ps := repoFile(t, "install.ps1")
	if !strings.Contains(ps, `$env:GRAPHLUME_INSTALL_HOST`) {
		t.Error("install.ps1 has no GRAPHLUME_INSTALL_HOST hook, so a test cannot point it at a local release server")
	}
	// The hook is for the installer's own tests: confined to loopback, it
	// cannot send a real install, checksums included, to another host.
	if !strings.Contains(ps, ".IsLoopback") {
		t.Error("install.ps1 lets GRAPHLUME_INSTALL_HOST point downloads at any host, not just loopback")
	}
	if strings.Count(ps, `$gitHost`) < 3 {
		t.Error("install.ps1 must build both the releases/latest URL and the download base from $gitHost")
	}
	pester := repoFile(t, installPS1Pester)
	for _, want := range []string{
		"latest via redirect", "missing bundle warns", "upgrade while serve runs",
		"full installs pack", "uninstall removes binary and hooks", "path set for session",
	} {
		if !strings.Contains(pester, want) {
			t.Errorf("%s has no case %q", installPS1Pester, want)
		}
	}
}

// standInExe is the graphlume.exe the fake release ships: it prints a version,
// logs its arguments when GRAPHLUME_STANDIN_LOG is set, and with the argument
// "hold" stays alive so a test can upgrade over a running binary.
const standInExe = `package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	if p := os.Getenv("GRAPHLUME_STANDIN_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
			f.Close()
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "hold" {
		time.Sleep(10 * time.Minute)
	}
	fmt.Println("graphlume v9.9.9 (stand-in)")
}
`

// TestInstallPS1 runs the Pester tests in scripts/test against a local release
// server (the releases/latest redirect, a release with no sigstore bundle, an
// archive and a toolchain pack with their SHA256SUMS). Skipped without pwsh
// and Pester 5; the Pester cases themselves run on Windows, whose exe locking
// and registry PATH are what install.ps1 is written for.
func TestInstallPS1(t *testing.T) {
	parallelTest(t)
	shell, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("no pwsh on PATH")
	}
	probe := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", //nolint:gosec // a fixed command
		`if ((Get-Module -ListAvailable Pester | Where-Object { $_.Version.Major -ge 5 })) { exit 0 } else { exit 1 }`)
	if probe.Run() != nil {
		t.Skip("Pester 5 is not installed for pwsh")
	}

	work := t.TempDir()
	srcDir := filepath.Join(work, "src")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(standInExe), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(work, "graphlume.exe")
	build := exec.Command("go", "build", "-o", exe, "main.go") //nolint:gosec // a fixed command over the test's own source
	build.Dir = srcDir
	build.Env = append(os.Environ(), "GO111MODULE=off", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the stand-in graphlume.exe: %v\n%s", err, out)
	}
	exeBytes, err := os.ReadFile(exe) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}

	const tag = "v9.9.9"
	release := t.TempDir()
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, err := zw.Create("graphlume.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(exeBytes); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	addAsset(t, release, "graphlume_"+tag+"_windows_amd64.zip", zipBuf.Bytes())
	addAsset(t, release, "graphlume-toolchains_"+tag+"_windows_amd64.tar.gz", compress(t, "pack.tar.gz", tarBytes(t, []tarMember{{name: "manifest.json", body: "{}", mode: 0o644}})))

	var mu sync.Mutex
	var requests []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/sutrakam/graphlume/releases/latest":
			http.Redirect(w, r, "/sutrakam/graphlume/releases/tag/"+tag, http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/sutrakam/graphlume/releases/download/"+tag+"/"):
			name := filepath.Base(r.URL.Path)
			if _, err := os.Stat(filepath.Join(release, name)); err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(release, name))
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	script, err := filepath.Abs(filepath.Join("..", "..", installPS1Pester))
	if err != nil {
		t.Fatal(err)
	}
	installer, err := filepath.Abs(filepath.Join("..", "..", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	run := `$r = Invoke-Pester -Path $env:GL_PESTER_FILE -Output Detailed -PassThru; if ($r.FailedCount -gt 0) { exit 1 }`
	cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", run) //nolint:gosec // a fixed command over repository files
	cmd.Env = append(os.Environ(),
		"GL_PESTER_FILE="+script,
		"GL_INSTALL_PS1="+installer,
		"GL_RELEASE_TAG="+tag,
		"GRAPHLUME_INSTALL_HOST="+srv.URL,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Pester failed: %v\n%s", err, out)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range requests {
		if strings.Contains(p, "api") {
			t.Errorf("install.ps1 asked the release server for %s; latest must come from the redirect", p)
		}
	}
}
