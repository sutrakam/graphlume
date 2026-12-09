package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// npmLauncherManifest is the part of packaging/npm/graphlume/package.json the
// tests read.
type npmLauncherManifest struct {
	Name                 string            `json:"name"`
	Bin                  map[string]string `json:"bin"`
	Files                []string          `json:"files"`
	Scripts              map[string]string `json:"scripts"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

func readNpmLauncherManifest(t *testing.T) npmLauncherManifest {
	t.Helper()
	var m npmLauncherManifest
	if err := json.Unmarshal([]byte(repoFile(t, "packaging/npm/graphlume/package.json")), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The npm launcher, the script that builds the packages and the release
// workflow describe one set of platforms: every platform package the launcher
// depends on is built, from an archive release.yml builds, and the launcher
// knows how to find it. A package that is listed and never published makes
// every install of that version fail; one that is published and not listed is
// never installed.
func TestNpmPackagesMatchTheReleaseArchives(t *testing.T) {
	m := readNpmLauncherManifest(t)
	if m.Name != "@sutrakam/graphlume" {
		t.Errorf("the launcher is named %q", m.Name)
	}
	if m.Bin["graphlume"] != "bin/graphlume.js" {
		t.Errorf("the launcher's bin is %v, want graphlume -> bin/graphlume.js", m.Bin)
	}
	for _, s := range []string{"preinstall", "install", "postinstall"} {
		if _, ok := m.Scripts[s]; ok {
			t.Errorf("the launcher declares a %s script; nothing may run, or download, at install time", s)
		}
	}
	var listed []string
	for dep := range m.OptionalDependencies {
		target, ok := strings.CutPrefix(dep, "@sutrakam/graphlume-")
		if !ok {
			t.Errorf("unexpected optional dependency %s", dep)
			continue
		}
		listed = append(listed, target)
	}
	sort.Strings(listed)

	// platform <target> "<archive>" <binary>, one line per package.
	script := repoFile(t, "scripts/release/build-npm.sh")
	re := regexp.MustCompile(`(?m)^platform ([a-z0-9]+-[a-z0-9]+) +"graphlume_\$\{tag\}_([a-z0-9_]+\.(?:tar\.xz|zip))" +(\S+)$`)
	archives := map[string]bool{}
	for _, a := range workflowArchives(t) {
		archives[a.name] = true
	}
	var built []string
	for _, b := range re.FindAllStringSubmatch(script, -1) {
		built = append(built, b[1])
		if name := "graphlume_${VERSION}_" + b[2]; !archives[name] {
			t.Errorf("build-npm.sh packs %s from %s, which release.yml does not build", b[1], name)
		}
		if want := map[bool]string{true: "graphlume.exe", false: "graphlume"}[strings.HasPrefix(b[1], "win32-")]; b[3] != want {
			t.Errorf("build-npm.sh takes %s for %s, want %s", b[3], b[1], want)
		}
	}
	sort.Strings(built)
	if strings.Join(built, " ") != strings.Join(listed, " ") {
		t.Errorf("build-npm.sh builds %v; the launcher depends on %v", built, listed)
	}

	launcher := repoFile(t, "packaging/npm/graphlume/bin/graphlume.js")
	sup := regexp.MustCompile(`const SUPPORTED = \[([^\]]*)\]`).FindStringSubmatch(launcher)
	if sup == nil {
		t.Fatal("graphlume.js no longer lists SUPPORTED platforms; update this test")
	}
	var known []string
	for _, f := range strings.Split(sup[1], ",") {
		known = append(known, strings.Trim(strings.TrimSpace(f), `"`))
	}
	sort.Strings(known)
	if strings.Join(known, " ") != strings.Join(listed, " ") {
		t.Errorf("graphlume.js supports %v; the launcher depends on %v", known, listed)
	}

	// The workflow publishes only with a token, and never fails for want of one.
	wf := repoFile(t, ".github/workflows/release.yml")
	for _, want := range []string{
		"NODE_AUTH_TOKEN: ${{ secrets.NPM_TOKEN }}",
		"if: ${{ env.NODE_AUTH_TOKEN != '' }}",
		"if: ${{ env.NODE_AUTH_TOKEN == '' }}",
		"./scripts/release/build-npm.sh \"$TAG_NAME\" dist npm",
		"./scripts/release/smoke-npm.sh \"$TAG_NAME\" npm",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("release.yml's npm job no longer has %q", want)
		}
	}
}

// The launcher runs the platform package's binary with the arguments it was
// given and returns its exit status; without the platform package it says
// which one is missing and why, rather than failing with a stack trace.
func TestNpmLauncherRunsThePlatformBinary(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	out, err := exec.Command(node, "-p", `process.platform + "-" + process.arch`).Output() //nolint:gosec // a fixed expression
	if err != nil {
		t.Fatal(err)
	}
	target := strings.TrimSpace(string(out))
	if _, ok := readNpmLauncherManifest(t).OptionalDependencies["@sutrakam/graphlume-"+target]; !ok {
		t.Skipf("no npm package for %s", target)
	}

	root := t.TempDir()
	launcherDir := filepath.Join(root, "node_modules", "@sutrakam", "graphlume", "bin")
	platDir := filepath.Join(root, "node_modules", "@sutrakam", "graphlume-"+target)
	for _, d := range []string{launcherDir, filepath.Join(platDir, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	launcher := filepath.Join(launcherDir, "graphlume.js")
	if err := os.WriteFile(launcher, []byte(repoFile(t, "packaging/npm/graphlume/bin/graphlume.js")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(platDir, "package.json"), []byte(`{"name":"@sutrakam/graphlume-`+target+`","version":"0.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Written without the executable bit, as some caches unpack: the
	// launcher restores it.
	stand := "#!/bin/sh\necho \"stand-in: $*\"\nread line\necho \"stdin: $line\"\nexit 3\n"
	if err := os.WriteFile(filepath.Join(platDir, "bin", "graphlume"), []byte(stand), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(node, launcher, "serve", "--project", "a b") //nolint:gosec // the repository's own launcher
	cmd.Stdin = strings.NewReader("ping\n")
	got, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("the launcher returned %v, want the binary's exit status 3\n%s", err, got)
	}
	if !strings.Contains(string(got), "stand-in: serve --project a b") || !strings.Contains(string(got), "stdin: ping") {
		t.Errorf("the binary did not get the arguments and standard input:\n%s", got)
	}

	if err := os.RemoveAll(platDir); err != nil {
		t.Fatal(err)
	}
	got, err = exec.Command(node, launcher, "version").CombinedOutput() //nolint:gosec // the repository's own launcher
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("without the platform package the launcher returned %v, want exit status 1\n%s", err, got)
	}
	if want := "@sutrakam/graphlume-" + target + " is not installed"; !strings.Contains(string(got), want) || strings.Contains(string(got), "    at ") {
		t.Errorf("without the platform package the launcher said:\n%s\nwant %q and no stack trace", got, want)
	}
}
