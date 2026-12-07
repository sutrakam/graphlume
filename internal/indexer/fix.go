package indexer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// FixKind names a remedy.
type FixKind string

const (
	FixInstallPin     FixKind = "install-pin"     // safe: a fully pinned install
	FixManagedNode    FixKind = "managed-node"    // safe when managed_node is on
	FixMigrateLegacy  FixKind = "migrate-legacy"  // safe: a verified move
	FixRemovePartials FixKind = "remove-partials" // safe: our own leftovers
	FixPrint          FixKind = "print"           // never run by GraphLume
)

// Fix is one remedy for what a plan found.
type Fix struct {
	Kind    FixKind
	Safe    bool
	Indexer Indexer
	Pin     Pin
	What    string // a sentence for the user
}

// safePin reports whether installing pin is on the safe allowlist: every
// byte pinned, nothing of the repository run.
func safePin(pin Pin) bool {
	switch pin.Channel {
	case ChannelStandaloneRelease:
		return pin.ReleaseSHA256 != ""
	case ChannelNPM:
		_, ok := NPMManifestFor(pin.Indexer)
		return ok
	}
	return false
}

// FixesFor lists the remedies for a plan, safe ones first, each once
// however many projects need it.
func FixesFor(plan Plan) []Fix {
	var safe, printed []Fix
	seen := map[string]bool{}
	add := func(list *[]Fix, f Fix) {
		key := string(f.Kind) + "\x00" + f.What
		if f.Kind == FixManagedNode {
			key = string(f.Kind)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		*list = append(*list, f)
	}
	nodeFix := Fix{Kind: FixManagedNode, Safe: true, Indexer: "node", What: "install the pinned Node " + ManagedNodeVersion + " for the TypeScript and Python indexers"}
	for _, s := range plan.Steps {
		if s.NeedsManagedNode {
			add(&safe, nodeFix)
		}
		switch {
		case len(s.MissingTools) > 0:
			if plan.ManagedNode && len(s.MissingTools) == 1 && s.MissingTools[0] == ToolNode && len(nodePinsForHost()) > 0 {
				add(&safe, nodeFix)
				continue
			}
			var names []string
			for _, t := range s.MissingTools {
				names = append(names, string(t))
			}
			add(&printed, Fix{Kind: FixPrint, Indexer: s.Indexer, What: fmt.Sprintf("%s needs %s: install it yourself (%s)", s.Indexer, strings.Join(names, ", "), s.Reason)})
		case s.Blocked:
			add(&printed, Fix{Kind: FixPrint, Indexer: s.Indexer, What: fmt.Sprintf("%s: %s", s.Indexer, s.Reason)})
		case s.NeedsProvision && safePin(s.Pin):
			add(&safe, Fix{Kind: FixInstallPin, Safe: true, Indexer: s.Indexer, Pin: s.Pin, What: "install " + s.Pin.Ref()})
		case s.NeedsProvision:
			add(&printed, Fix{Kind: FixPrint, Indexer: s.Indexer, Pin: s.Pin, What: "graphlume indexers install   # " + s.Pin.Ref()})
		}
	}
	if len(plan.SvelteProjects) > 0 && plan.Svelte2TSX.Path == "" {
		// The converter Svelte components need before scip-typescript can
		// read their markup.
		if pin := Svelte2TSXPin(); safePin(pin) {
			add(&safe, Fix{Kind: FixInstallPin, Safe: true, Indexer: pin.Indexer, Pin: pin, What: "install " + pin.Ref()})
		}
	}
	for _, pin := range Pins() {
		if pin.Channel == ChannelStandaloneRelease && legacyCopyMatches(pin) {
			add(&safe, Fix{Kind: FixMigrateLegacy, Safe: true, Indexer: pin.Indexer, Pin: pin, What: "move " + pin.Binary + " from ~/.graphlume/bin to the toolchains directory"})
		}
	}
	if len(stalePartials()) > 0 {
		add(&safe, Fix{Kind: FixRemovePartials, Safe: true, What: "remove interrupted toolchain installs"})
	}
	return append(safe, printed...)
}

// legacyCopyMatches reports a 1.0 binary that is the pinned release byte for
// byte, so the listed move is one migrateLegacyBinary will make.
func legacyCopyMatches(pin Pin) bool {
	dir := GraphlumeBinDir()
	if dir == "" || pin.ReleaseSHA256 == "" || pin.ReleaseArchive != ArchiveNone {
		return false
	}
	got, err := download.SHA256File(filepath.Join(dir, legacyBinaryName(dir, pin)))
	return err == nil && download.EqualHex(got, pin.ReleaseSHA256)
}

// stalePartials lists toolchain staging directories an interrupted install
// left, and old installs replaceDir moved aside and could not remove.
func stalePartials() []string {
	base := ToolchainsDir()
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && (strings.Contains(e.Name(), ".partial") || strings.Contains(e.Name(), ".old-")) {
			out = append(out, filepath.Join(base, e.Name()))
		}
	}
	return out
}

// NewProvisioner is the provisioner a plan's own settings describe, for
// callers outside Execute that install on its behalf.
func (plan Plan) NewProvisioner(assumeYes bool, audit AuditSink, prompt PromptFunc) *Provisioner {
	return &Provisioner{
		NPMInstall:   plan.NPMInstall,
		ManagedNode:  plan.ManagedNode,
		Runner:       ExecRunner{},
		Policy:       policyOrDefault(plan),
		Prompt:       prompt,
		Audit:        audit,
		Timeout:      plan.Timeout,
		AssumeYes:    assumeYes,
		RunnerKind:   plan.Runner,
		Containers:   plan.Containers,
		Restrictions: plan.Restrictions,
	}
}

// ApplySafe applies one safe fix. Installs go through Ensure, so policy,
// restrictions and consent apply exactly as for `indexers install`; an npm
// pin is installed natively whatever npm_install says, which is what makes
// it safe.
func (p *Provisioner) ApplySafe(ctx context.Context, f Fix) error {
	if !f.Safe {
		return fmt.Errorf("%s is not a safe fix", f.Kind)
	}
	switch f.Kind {
	case FixInstallPin:
		saved := p.NPMInstall
		p.NPMInstall = config.NPMInstallNative
		defer func() { p.NPMInstall = saved }()
		_, err := p.Ensure(ctx, f.Pin)
		return err
	case FixManagedNode:
		_, err := p.EnsureManagedNode(ctx)
		return err
	case FixMigrateLegacy:
		_, err := migrateLegacyBinary(f.Pin)
		return err
	case FixRemovePartials:
		for _, d := range stalePartials() {
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("unknown fix %s", f.Kind)
}
