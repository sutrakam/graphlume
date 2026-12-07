package indexer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/archive"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// MinNodeMajor is the oldest Node that runs the pinned scip-typescript and
// scip-python: both use syntax and APIs Node 18 introduced.
const MinNodeMajor = 18

// testedNodeMajors are the Node release lines the pinned indexers are run on
// in CI. Another line at or above MinNodeMajor usually works and is reported,
// not refused.
var testedNodeMajors = map[int]bool{20: true, 22: true, 24: true, 26: true}

// ParseNodeMajor reads the major version from `node --version` output
// ("v24.22.3").
func ParseNodeMajor(banner string) (int, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(banner), "v")
	head, _, _ := strings.Cut(s, ".")
	n, err := strconv.Atoi(head)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// nodePreflight judges a `node --version` banner: a reason to block (too
// old to run the indexer), or an advisory (a line CI does not test). An
// empty banner (probe skipped or failed) says nothing either way.
func nodePreflight(banner string) (block, advisory string) {
	major, ok := ParseNodeMajor(banner)
	if !ok {
		return "", ""
	}
	if major < MinNodeMajor {
		return fmt.Sprintf("Node %s is too old for the TypeScript and Python indexers: install Node %d or newer (20, 22, 24 or 26 are tested)",
			strings.TrimSpace(banner), MinNodeMajor), ""
	}
	if !testedNodeMajors[major] {
		return "", fmt.Sprintf("Node %s is not a release line the indexers are tested on (20, 22, 24, 26); if indexing fails, try one of those",
			strings.TrimSpace(banner))
	}
	return "", ""
}

// applyNodePreflight blocks or annotates a native TypeScript or Python step
// by the Node the plan found.
func applyNodePreflight(plan *Plan, step *Step) {
	l := step.Project.Language
	if (l != LangTypeScript && l != LangPython) || plan.RunnerFor(l) != RunnerNative {
		return
	}
	block, adv := nodePreflight(plan.Toolchain.Tools[ToolNode].Version)
	if block != "" {
		// A Node that is too old is a missing Node: listed as such so that
		// NeedsNode, and with it the managed Node, covers this case.
		step.Blocked = true
		step.Reason = block
		step.MissingTools = []Tool{ToolNode}
		return
	}
	if adv != "" && step.Advisory == "" {
		step.Advisory = adv
	}
}

// onlyNodeMissing reports whether Node.js is the one missing tool.
func onlyNodeMissing(missing []Tool) bool {
	return len(missing) == 1 && missing[0] == ToolNode
}

// managedNodeWillProvision reports whether Execute may install the managed
// Node for a step that lacks a usable Node: managed_node is on, none is
// installed yet, this machine has a pin, and neither the provision policy,
// GRAPHLUME_OFFLINE nor a restriction rules the download out. Consent, under
// provision: prompt, is still asked at Execute.
func managedNodeWillProvision(plan Plan, cfg config.Config) bool {
	return cfg.IndexerManagedNode && plan.ManagedNodeBin == "" && ManagedNodeAvailable() &&
		cfg.ProvisionPolicy != config.ProvisionNever && cfg.Restrictions.DownloadsForbiddenBy == "" &&
		!download.Offline()
}

// anyNeedsManagedNode reports whether one of steps waits on the managed Node.
func anyNeedsManagedNode(steps []Step) bool {
	for _, s := range steps {
		if s.NeedsManagedNode {
			return true
		}
	}
	return false
}

// ManagedNodeVersion is the Node GraphLume downloads when
// accuracy.indexers.managed_node is on and no usable Node is installed: the
// newest 24.x "Krypton" LTS at least 14 days old on 2026-12-02.
const ManagedNodeVersion = "24.22.3"

type nodePin struct {
	Version string
	URL     string
	SHA256  string
	Zip     bool
}

// managedNodePins come from https://nodejs.org/dist/v24.22.3/SHASUMS256.txt.
var managedNodePins = map[string]nodePin{
	"darwin/arm64":  {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-darwin-arm64.tar.gz", "ff6e17d4874b76d272212b908cc020d6e815fba5a6c7eaaa06add725840307fd", false},
	"darwin/amd64":  {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-darwin-x64.tar.gz", "977614af0504c81045e7fd85596dbca0e5f951b96681516dadafedcca8c447f7", false},
	"linux/arm64":   {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-linux-arm64.tar.gz", "261af2af250dfd7e9f25cf151d1b2713a0adf8f10a9ad116c4947f68627affe8", false},
	"linux/amd64":   {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-linux-x64.tar.gz", "061ec3e3062115705b56b51fa9cc330ab50d34b6969387d4e4b1a50c6809acc2", false},
	"windows/arm64": {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-win-arm64.zip", "b3cc74a295b39d4f273271e96f58c06dd2b35757ca12abec64c7d0598b434f14", true},
	"windows/amd64": {ManagedNodeVersion, "https://nodejs.org/dist/v24.22.3/node-v24.22.3-win-x64.zip", "e612af99f626ab415ea225af6bce5c971feb448cb5cae250bb1c3fa50c5f7d9f", true},
}

// nodePinsForHost is the managed Node pin for this machine, if there is one.
func nodePinsForHost() []nodePin {
	if muslHost() {
		return nil
	}
	if np, ok := managedNodePins[runtime.GOOS+"/"+runtime.GOARCH]; ok {
		return []nodePin{np}
	}
	return nil
}

// nodePinFor is the managed Node pin for a pack platform. There is none for
// linux-musl: Node's official builds need glibc.
func nodePinFor(platform string) (nodePin, bool) {
	np, ok := managedNodePins[platform]
	return np, ok
}

// muslHost reports a Linux whose C library is musl (Alpine). Node's official
// Linux builds link glibc and do not run there. A variable for tests.
var muslHost = func() bool { return runtime.GOOS == "linux" && detectMusl() }

// detectMusl: /lib/ld-musl-*.so.1 exists and every /lib*/ld-linux-*.so.*
// there is leads to the musl loader or to gcompat, which is what Alpine's
// libc6-compat and gcompat install. install.sh decides the same way.
func detectMusl() bool { return detectMuslAt("/") }

// detectMuslAt is detectMusl for the file system rooted at root.
func detectMuslAt(root string) bool {
	musl, _ := filepath.Glob(filepath.Join(root, "lib", "ld-musl-*.so.1"))
	if len(musl) == 0 {
		return false
	}
	glibc, _ := filepath.Glob(filepath.Join(root, "lib*", "ld-linux-*.so.*"))
	for _, g := range glibc {
		real, err := filepath.EvalSymlinks(g)
		if err != nil {
			continue
		}
		base := filepath.Base(real)
		if !strings.HasPrefix(base, "ld-musl-") && !strings.Contains(base, "gcompat") {
			return false
		}
	}
	return true
}

const muslNodeNote = "This Linux uses musl libc, and Node.js's official builds need glibc, so GraphLume cannot download one here. Install Node.js from your distribution (for example: apk add nodejs)."

// ManagedNodeAvailable reports whether this build has a pinned Node to
// download for this machine.
func ManagedNodeAvailable() bool { return len(nodePinsForHost()) > 0 }

// NeedsNode reports whether any step is held back because Node.js is
// missing or too old, or waits on the managed Node that Execute installs.
func (p Plan) NeedsNode() bool {
	for _, s := range p.Steps {
		if s.NeedsManagedNode {
			return true
		}
		for _, t := range s.MissingTools {
			if t == ToolNode {
				return true
			}
		}
	}
	return false
}

// ManagedNodeBin returns the bin directory of an installed managed Node, or
// "" when there is none.
func ManagedNodeBin() string {
	for _, np := range nodePinsForHost() {
		bin := filepath.Join(findToolchainDir(Indexer("node"), np.Version), "bin")
		name := "node"
		if runtime.GOOS == "windows" {
			name = "node.exe"
		}
		if fi, err := os.Stat(filepath.Join(bin, name)); err == nil && fi.Mode().IsRegular() {
			return bin
		}
	}
	return ""
}

// ErrManagedNodeOff means managed Node was wanted and the user has not
// turned accuracy.indexers.managed_node on.
var ErrManagedNodeOff = errors.New("managed Node is off: set accuracy.indexers.managed_node: true in your user config to let GraphLume download a pinned Node")

// EnsureManagedNode returns the bin directory of the managed Node,
// installing it first when it is missing. Policy and consent apply as for
// any indexer: managed_node: true says which Node to use; the download
// itself still needs consent.
func (p *Provisioner) EnsureManagedNode(ctx context.Context) (string, error) {
	if !p.ManagedNode {
		return "", ErrManagedNodeOff
	}
	if bin := ManagedNodeBin(); bin != "" {
		return bin, nil
	}
	pins := nodePinsForHost()
	if len(pins) == 0 {
		if muslHost() {
			return "", errs.New(errs.KindUnsupported, "indexer.EnsureManagedNode", muslNodeNote)
		}
		return "", errs.New(errs.KindUnsupported, "indexer.EnsureManagedNode", "no managed Node for "+runtime.GOOS+"/"+runtime.GOARCH)
	}
	if p.Policy == config.ProvisionNever {
		return "", errs.New(errs.KindUnsupported, "indexer.EnsureManagedNode", "accuracy.indexers.provision is never")
	}
	np := pins[0]
	if download.Offline() {
		return "", errs.Wrap(errs.KindUnsupported, "indexer.EnsureManagedNode",
			fmt.Errorf("%w: Node.js is not installed and will not be fetched; install it yourself or unset %s",
				download.ErrOffline, download.OfflineEnv))
	}
	if by := p.Restrictions.DownloadsForbiddenBy; by != "" {
		return "", errs.Wrap(errs.KindUnsupported, "indexer.EnsureManagedNode",
			fmt.Errorf("%w: %s sets %s: false, so Node.js is not installed and will not be fetched; install it yourself",
				security.ErrRestricted, by, security.KeyAllowNetworkDownloads))
	}
	if err := p.consent(ctx, ProvisionRequest{Indexer: "node", Version: np.Version, Channel: ChannelStandaloneRelease, Ref: "node@" + np.Version, Mutates: true}); err != nil {
		return "", err
	}
	return p.installManagedNode(ctx, np)
}

// installManagedNode downloads np, checks its SHA-256, and keeps only the
// node binary and its LICENSE: npm, corepack and the headers are not needed
// to run an indexer and are not installed.
func (p *Provisioner) installManagedNode(ctx context.Context, np nodePin) (string, error) {
	const op = "indexer.installManagedNode"
	final := ToolchainDir(Indexer("node"), np.Version)
	if final == "" {
		return "", errs.New(errs.KindInternal, op, "unable to locate the user cache directory for toolchains")
	}
	scratch, cleanup, err := scratchDir("node")
	if err != nil {
		return "", err
	}
	defer cleanup()
	archivePath := filepath.Join(scratch, "node-archive")
	if err := p.fetchVerified(ctx, np.URL, np.SHA256, archivePath, 0o600, "node "+np.Version); err != nil {
		return "", err
	}
	stage, err := stageFor(final)
	if err != nil {
		return "", errs.Wrap(errs.KindInternal, op, err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	sel := func(name string) (string, bool) {
		_, rest, ok := strings.Cut(name, "/")
		if !ok {
			return "", false
		}
		switch rest {
		case "bin/node":
			return "bin/node", true
		case "node.exe":
			return "bin/node.exe", true
		case "LICENSE":
			return "LICENSE", true
		}
		return "", false
	}
	if np.Zip {
		_, err = archive.ExtractZip(archivePath, stage, archive.Options{Select: sel})
	} else {
		_, err = archive.ExtractTarGz(archivePath, stage, archive.Options{Select: sel})
	}
	if err != nil {
		return "", errs.Wrap(errs.KindCorrupt, op, err)
	}
	name := "node"
	if np.Zip {
		name = "node.exe"
	}
	// An archive laid out differently extracts nothing the selector keeps;
	// that is not an install.
	if fi, serr := os.Stat(filepath.Join(stage, "bin", name)); serr != nil || !fi.Mode().IsRegular() {
		return "", errs.New(errs.KindCorrupt, op, "the Node.js archive "+np.URL+" holds no "+name)
	}
	if err := replaceDir(stage, final, filepath.Join(final, "bin", name)); err != nil {
		return "", errs.Wrap(errs.KindInternal, op, err)
	}
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: Indexer("node")}, nil)
	return filepath.Join(final, "bin"), nil
}

func nodeTooOld(banner string) bool {
	b, _ := nodePreflight(banner)
	return b != ""
}

func nodeExe() string {
	if runtime.GOOS == "windows" {
		return "node.exe"
	}
	return "node"
}
