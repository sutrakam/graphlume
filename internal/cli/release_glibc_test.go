package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The installation page names the oldest system each archive runs on.
func TestDocsListMinOS(t *testing.T) {
	page := repoFile(t, "docs/getting-started/installation.md")
	for _, want := range []string{"## Minimum system versions", "macOS 12", "Windows 10", "glibc 2.17", "musl"} {
		if !strings.Contains(page, want) {
			t.Errorf("installation.md lacks %q", want)
		}
	}
}

// The _cgo Linux archives are built in a manylinux2014 image and each binary is
// checked against the glibc 2.17 ceiling before it is packed.
func TestBuildReleaseCgoUsesOldGlibcBuilder(t *testing.T) {
	wf := repoFile(t, buildWorkflow)
	for _, want := range []string{"manylinux-run.sh", "check-glibc.sh", "2.17"} {
		if !strings.Contains(wf, want) {
			t.Errorf("build-release.yml lacks %q", want)
		}
	}
	if strings.Contains(wf, "CC=aarch64-linux-gnu-gcc") {
		t.Error("the cgo arm64 build must not use the runner's newer-glibc cross compiler")
	}
	run := repoFile(t, "scripts/release/manylinux-run.sh")
	if !strings.Contains(run, "manylinux2014") {
		t.Error("manylinux-run.sh must build in a manylinux2014 image")
	}
	// The shipped _cgo binaries are compiled in these images: a floating tag
	// would let a changed upstream image into a signed release unnoticed.
	pinned := regexp.MustCompile(`image="quay\.io/pypa/manylinux2014_(x86_64|aarch64)(:[\w.-]+)?@sha256:[0-9a-f]{64}"`)
	if n := len(pinned.FindAllString(run, -1)); n != 2 {
		t.Errorf("manylinux-run.sh: want both images pinned by digest, found %d pinned", n)
	}
}

// check-glibc.sh passes at the limit and fails above it, using a fake objdump.
func TestCheckGlibcScript(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "objdump")
	body := "#!/bin/sh\ncat \"$FAKE_SYMS\"\n"
	if err := os.WriteFile(fake, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	script, _ := filepath.Abs("../../scripts/release/check-glibc.sh")
	run := func(syms string) (string, error) {
		f := filepath.Join(dir, "syms")
		if err := os.WriteFile(f, []byte(syms), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", script, "bin", "2.17")
		cmd.Env = append(os.Environ(), "OBJDUMP="+fake, "FAKE_SYMS="+f)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("0 DF *UND* 0 (GLIBC_2.2.5) memcpy\n0 DF *UND* 0 (GLIBC_2.17) clock_gettime\n"); err != nil || !strings.Contains(out, "2.17") {
		t.Errorf("2.17 must pass: %v %s", err, out)
	}
	if out, err := run("0 DF *UND* 0 (GLIBC_2.17) a\n0 DF *UND* 0 (GLIBC_2.34) pthread_create\n"); err == nil || !strings.Contains(out, "2.34") {
		t.Errorf("2.34 must fail naming it: %v %s", err, out)
	}
	if out, err := run("0 DF *UND* 0 (GLIBC_2.9) a\n0 DF *UND* 0 (GLIBC_2.100) b\n"); err == nil {
		t.Errorf("2.100 is newer than 2.17 (numeric compare): %s", out)
	}
	if _, err := run(""); err != nil {
		t.Errorf("no glibc symbols (static) must pass: %v", err)
	}
}
