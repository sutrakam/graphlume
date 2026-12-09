package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/archive"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// npmInstalledMarker records, inside a toolchain directory, the closure that
// was installed there. Doctor, bundle and fix read it.
const npmInstalledMarker = ".graphlume-installed.json"

// installNPMPin is Ensure's ChannelNPM arm: the configured install method
// (unset means native, the default), falling back to npm for a pin with no
// embedded closure. A library pin
// (svelte2tsx) under npm installs its closure with npm ci: it has no peer
// list a bare npm install could install it with.
func (p *Provisioner) installNPMPin(ctx context.Context, pin Pin) (Installed, error) {
	m, ok := NPMManifestFor(pin.Indexer)
	mode := p.NPMInstall
	if mode == "" {
		mode = config.NPMInstallNative
	}
	switch {
	case ok && mode == config.NPMInstallNative:
		return p.nativeInstallManifest(ctx, pin, m, NPMPackage.URL)
	case ok && mode == config.NPMInstallNPMCI:
		return p.npmCIInstall(ctx, pin, m)
	case ok:
		// No npm here (a machine with GraphLume's managed Node, which keeps
		// only the node binary): the embedded closure installs the same
		// packages, every tarball checked against its recorded SHA-512.
		if _, err := p.Runner.LookPath(string(ToolNPM)); err != nil {
			return p.nativeInstallManifest(ctx, pin, m, NPMPackage.URL)
		}
		if pin.Library {
			return p.npmCIInstall(ctx, pin, m)
		}
	}
	return p.npmInstall(ctx, pin)
}

// nativeInstallManifest installs m with no package manager: each tarball is
// fetched, checked against its SHA-512 (and the top one also against the
// pin's SHA-256), and unpacked at its install directory (node_modules/<name>
// unless the manifest nests it), so Node's resolution from the top package
// finds every dependency. A launcher in <toolchain>/bin runs the entry script
// with node; a library gets none and is found at its package directory.
//
// The tree is built in a sibling ".partial" directory and renamed into place
// only when complete, so a failed or interrupted install leaves nothing a
// later LookPath could pick up.
func (p *Provisioner) nativeInstallManifest(ctx context.Context, pin Pin, m NPMManifest, urlOf func(NPMPackage) string) (Installed, error) {
	const op = "indexer.nativeInstall"
	final := ToolchainDir(pin.Indexer, pin.Version)
	if final == "" {
		return Installed{}, errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	stage, err := stageFor(final)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	scratch, cleanup, err := scratchDir("npm-native")
	if err != nil {
		return Installed{}, err
	}
	defer cleanup()

	all := append([]NPMPackage{m.Top}, m.Deps...)
	for i, pk := range all {
		tgz := filepath.Join(scratch, fmt.Sprintf("%d.tgz", i))
		req := download.Request{URL: urlOf(pk), SHA512: pk.Integrity, Dest: tgz, Mode: 0o600,
			What: pk.Name + "@" + pk.Version, Restrictions: p.Restrictions}
		if i == 0 {
			req.SHA256 = pin.TarballSHA256
		}
		if err := verifiedDownload(ctx, req); err != nil {
			if errors.Is(err, download.ErrChecksumMismatch) {
				return Installed{}, errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("%w: %w", ErrChecksumMismatch, err))
			}
			return Installed{}, err
		}
		dest := filepath.Join(stage, filepath.FromSlash(pk.Dir()))
		if _, err := archive.ExtractTarGz(tgz, dest, archive.Options{Select: stripFirstComponent}); err != nil {
			return Installed{}, errs.Wrap(errs.KindCorrupt, op, fmt.Errorf("unpack %s: %w", pk.Name, err))
		}
	}
	path, err := installEntry(stage, final, pin, m, p.targetWindows())
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := writeInstalledMarker(stage, m); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := replaceDir(stage, final, filepath.Join(final, npmInstalledMarker)); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: pin.Indexer, Language: pin.Language}, nil)
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Path: path}, nil
}

// stripFirstComponent drops the top directory every npm tarball wraps its
// files in ("package/" almost always, but not by rule).
func stripFirstComponent(name string) (string, bool) {
	_, rest, ok := strings.Cut(name, "/")
	return rest, ok && rest != ""
}

// targetWindows reports whether installs are laid out for Windows.
func (p *Provisioner) targetWindows() bool { return strings.HasPrefix(p.platform(), "windows/") }

// installEntry is what an install under stage (renamed to final) is found by:
// a library's top package directory, with no launcher, or else the launcher
// it writes for the pin's binary.
func installEntry(stage, final string, pin Pin, m NPMManifest, windows bool) (string, error) {
	if pin.Library {
		return filepath.Join(final, filepath.FromSlash(m.Top.Dir())), nil
	}
	return writeLauncher(stage, final, pin.Binary, path.Join("node_modules", m.Top.Name, m.Entry), windows)
}

// writeLauncher writes the bin/<binary> launcher under stage that runs rel
// (slash-separated, under the toolchain directory) with node, and returns the
// launcher's final path. The launcher finds rel from its own directory, so
// the toolchain directory can be moved.
func writeLauncher(stage, final, binary, rel string, windows bool) (string, error) {
	name := binary
	mode := os.FileMode(0o755)
	if windows {
		name += ".cmd"
		mode = 0o644
	}
	if err := os.MkdirAll(filepath.Join(stage, "bin"), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage, "bin", name), []byte(launcherScript(rel, windows)), mode); err != nil { //nolint:gosec // G306: an executable launcher
		return "", err
	}
	return filepath.Join(final, "bin", name), nil
}

// launcherScript is the text of a launcher in <toolchain>/bin that runs
// <toolchain>/<rel> with the node on PATH (the Executor puts a managed Node
// first when one is in use).
func launcherScript(rel string, windows bool) string {
	if windows {
		win := strings.ReplaceAll(strings.ReplaceAll(rel, "/", `\`), "%", "%%")
		return "@echo off\r\nnode \"%~dp0..\\" + win + "\" %*\r\n"
	}
	return "#!/bin/sh\nhere=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd -P) || exit 1\nexec node \"$here\"/" + shQuote("../"+rel) + " \"$@\"\n"
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func writeInstalledMarker(dir string, m NPMManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, npmInstalledMarker), b, 0o600)
}

// npmCIFiles returns the package.json and the lockfileVersion 3
// package-lock.json that make `npm ci` install exactly m: every package at
// its pinned version, from the registry URL, checked by npm against the
// integrity written here.
func npmCIFiles(m NPMManifest) (pkgJSON, lock []byte, err error) {
	pkg := map[string]any{
		"name": "graphlume-toolchain", "version": "0.0.0", "private": true,
		"dependencies": map[string]string{m.Top.Name: m.Top.Version},
	}
	if pkgJSON, err = json.MarshalIndent(pkg, "", "  "); err != nil {
		return nil, nil, err
	}
	// The top package's view is the hoisted copy of each package: a copy
	// nested under another package is found from its own location key, and
	// must not stand in for the hoisted one.
	topDeps := map[string]string{}
	for _, d := range m.Deps {
		if d.Dir() == "node_modules/"+d.Name {
			topDeps[d.Name] = d.Version
		}
	}
	packages := map[string]any{
		"": map[string]any{"name": "graphlume-toolchain", "version": "0.0.0",
			"dependencies": map[string]string{m.Top.Name: m.Top.Version}},
	}
	for i, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
		e := map[string]any{"version": pk.Version, "resolved": pk.URL(), "integrity": pk.Integrity, "license": pk.License}
		if i == 0 && len(topDeps) > 0 {
			e["dependencies"] = topDeps
		}
		packages[pk.Dir()] = e
	}
	lockDoc := map[string]any{"name": "graphlume-toolchain", "version": "0.0.0", "lockfileVersion": 3,
		"requires": true, "packages": packages}
	lock, err = json.MarshalIndent(lockDoc, "", "  ")
	return pkgJSON, lock, err
}

// npmCIInstall has npm install exactly the embedded closure: `npm ci
// --ignore-scripts` from a lockfile GraphLume wrote, in a staging directory
// renamed into place on success. npm checks each integrity; GraphLume then
// checks the top package's version on disk.
func (p *Provisioner) npmCIInstall(ctx context.Context, pin Pin, m NPMManifest) (Installed, error) {
	const op = "indexer.npmCIInstall"
	npmBin, err := p.Runner.LookPath(string(ToolNPM))
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("npm is required to install %s: %w", pin.Indexer, err))
	}
	final := ToolchainDir(pin.Indexer, pin.Version)
	if final == "" {
		return Installed{}, errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	stage, err := stageFor(final)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	pkgJSON, lock, err := npmCIFiles(m)
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := os.WriteFile(filepath.Join(stage, "package.json"), pkgJSON, 0o600); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := os.WriteFile(filepath.Join(stage, "package-lock.json"), lock, 0o600); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := recordFetch(op, ToolNPM, npmFetchHost(os.Environ()), pin.Ref()); err != nil {
		return Installed{}, err
	}
	res, runErr := p.Runner.Run(ctx, Command{
		Path: npmBin,
		Args: []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund", "--loglevel", "error"},
		Dir:  stage, Env: download.ChildEnv(os.Environ()), Timeout: p.timeout(),
	})
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: pin.Indexer, Language: pin.Language, Result: res}, runErr)
	if runErr != nil {
		return Installed{}, errs.Wrap(errs.KindOf(runErr), op, runErr)
	}
	if res.ExitCode != 0 {
		return Installed{}, errs.Wrap(errs.KindUnsupported, op, fmt.Errorf("npm ci %s exited %d: %s", pin.Ref(), res.ExitCode, res.Diagnostic()))
	}
	path, err := installEntry(stage, final, pin, m, p.targetWindows())
	if err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := writeInstalledMarker(stage, m); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	if err := replaceDir(stage, final, filepath.Join(final, npmInstalledMarker)); err != nil {
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	return Installed{Indexer: pin.Indexer, Version: pin.Version, Path: path}, nil
}
