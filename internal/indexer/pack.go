package indexer

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// The release stamps these after building the packs, so a pack's digest is a
// compile-time constant like every other pin:
//
//	-X github.com/satyendrakumarsingh/graphlume/internal/indexer.packVersion=v1.1.0
//	-X github.com/satyendrakumarsingh/graphlume/internal/indexer.packDigests=darwin/arm64=<sha256>,linux/amd64=<sha256>,...
//
// A build without them (go install, a dev build) has no pack and installs
// item by item.
var (
	packVersion string
	packDigests string
)

// packBaseURL is where release assets are published. A variable for tests.
var packBaseURL = "https://github.com/sutrakam/graphlume/releases/download/"

// ErrNoPack means this build records no toolchain pack for the platform.
var ErrNoPack = errors.New("no toolchain pack is recorded in this build for this platform")

// PackFileName is the release asset name of the pack for platform.
func PackFileName(version, platform string) string {
	return "graphlume-toolchains_" + version + "_" + strings.Replace(platform, "/", "_", 1) + ".tar.gz"
}

func packFor(platform string) (url, sum string, ok bool) {
	if packVersion == "" {
		return "", "", false
	}
	for _, kv := range strings.Split(packDigests, ",") {
		k, v, found := strings.Cut(strings.TrimSpace(kv), "=")
		if found && k == platform && len(v) == 64 {
			return packBaseURL + packVersion + "/" + PackFileName(packVersion, platform), strings.ToLower(v), true
		}
	}
	return "", "", false
}

// PackAvailable reports whether this build records a pack for this machine.
func PackAvailable() bool {
	_, _, ok := packFor(hostPlatform())
	return ok
}

// InstallPack downloads this build's toolchain pack for the machine, checks
// it against the digest compiled in, and installs it as indexers install
// --from does: every file is checked against its own pin too. The caller has
// the user's consent; GRAPHLUME_OFFLINE and policy still apply. A non-nil
// sel installs only what it names (see InstallFromBundleOnly).
func (p *Provisioner) InstallPack(ctx context.Context, sel *PackSelection) ([]string, error) {
	if p.Policy == config.ProvisionNever {
		// Refused before the download, not after: a pack that may not be
		// installed is not fetched either.
		return nil, errs.Wrap(errs.KindInvalid, "indexer.InstallPack",
			fmt.Errorf("%w: accuracy.indexers.provision is never, so the toolchain pack is not installed", ErrProvisionNotPermitted))
	}
	url, sum, ok := packFor(p.platform())
	if !ok {
		return nil, ErrNoPack
	}
	scratch, cleanup, err := scratchDir("pack")
	if err != nil {
		return nil, err
	}
	defer cleanup()
	dest := filepath.Join(scratch, path.Base(url))
	if err := p.fetchVerified(ctx, url, sum, dest, 0o600, "toolchain pack "+packVersion); err != nil {
		return nil, err
	}
	return p.InstallFromBundleOnly(ctx, dest, sel)
}
