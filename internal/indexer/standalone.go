package indexer

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/satyendrakumarsingh/graphlume/internal/archive"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// ReleaseArchive is how a standalone release packs its binary.
type ReleaseArchive string

const (
	ArchiveNone  ReleaseArchive = ""
	ArchiveGz    ReleaseArchive = "gz"
	ArchiveTarGz ReleaseArchive = "tar.gz"
	ArchiveZip   ReleaseArchive = "zip"
)

// installedName is the file name a standalone pin installs as: the archive
// member's base name (rust-analyzer.exe on Windows), else the binary name.
func installedName(pin Pin) string {
	if pin.ReleaseEntry != "" {
		return path.Base(pin.ReleaseEntry)
	}
	return pin.Binary
}

// archivedInstall installs a standalone release shipped as an archive. The
// archive is verified against the pin first and only then opened; the one
// binary in it is extracted into a staging directory that replaces the
// toolchain directory whole, so a failure leaves nothing behind.
func (p *Provisioner) archivedInstall(ctx context.Context, pin Pin) (Installed, error) {
	const op = "indexer.standaloneInstall"
	final := ToolchainDir(pin.Indexer, pin.Version)
	if final == "" {
		return Installed{}, errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	scratch, cleanup, err := scratchDir(string(pin.Indexer))
	if err != nil {
		return Installed{}, err
	}
	defer cleanup()
	archivePath := filepath.Join(scratch, "release-archive")
	if err := p.fetchVerified(ctx, pin.ReleaseURL, pin.ReleaseSHA256, archivePath, 0o600, pin.Binary); err != nil {
		return Installed{}, err
	}
	name := installedName(pin)
	want := "bin/" + name
	stage := final + ".partial"
	_ = os.RemoveAll(stage)
	sel := func(n string) (string, bool) {
		if n == pin.ReleaseEntry {
			return want, true
		}
		return "", false
	}
	var written []string
	switch pin.ReleaseArchive {
	case ArchiveGz:
		written, err = archive.ExtractGz(archivePath, stage, want, 0o755, archive.Options{})
	case ArchiveTarGz:
		written, err = archive.ExtractTarGz(archivePath, stage, archive.Options{Select: sel})
	case ArchiveZip:
		written, err = archive.ExtractZip(archivePath, stage, archive.Options{Select: sel})
	default:
		err = fmt.Errorf("unknown release archive %q", pin.ReleaseArchive)
	}
	if err == nil && !slices.Contains(written, want) {
		err = fmt.Errorf("%s has no %s", pin.ReleaseURL, pin.ReleaseEntry)
	}
	if err == nil {
		// Zip members made on Windows carry no exec bit.
		err = os.Chmod(filepath.Join(stage, "bin", name), 0o755) //nolint:gosec // G302: an executable
	}
	if err != nil {
		_ = os.RemoveAll(stage)
		return Installed{}, errs.Wrap(errs.KindCorrupt, op, err)
	}
	_ = os.RemoveAll(final)
	if err := os.Rename(stage, final); err != nil {
		_ = os.RemoveAll(stage)
		return Installed{}, errs.Wrap(errs.KindInternal, op, err)
	}
	return Installed{Indexer: pin.Indexer, Path: filepath.Join(final, "bin", name), Version: pin.Version}, nil
}
