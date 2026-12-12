package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/workspace"
)

// maxManifestBytes bounds one manifest read while looking for members.
const maxManifestBytes = 1 << 20

func newAffectedCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "affected",
		Short: "Which workspace members a range of commits puts at risk",
		Long: `Finds the changed symbols of a git range, the workspace member each one
lives in (Go modules, npm/pnpm/yarn workspaces, Maven/Gradle modules, Cargo
crates), and then every member that depends on one of those, directly or
through others. Each member carries the reason it is listed and its tier: the
weakest edge on the strongest path from a changed member.

A member with a dependency the manifests do not let us resolve is listed at
the low tier whenever something outside it changed, because the change cannot
be proven not to reach it.

  graphlume affected --base origin/main
  graphlume affected --base HEAD~3 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runAffected(cmd, g) },
	}
	cmd.Flags().String("base", "", "the revision to compare FROM — any git revision (required)")
	cmd.Flags().String("head", "", "the revision to compare TO (default: HEAD)")
	return cmd
}

func runAffected(cmd *cobra.Command, g *Global) error {
	ctx := cmd.Context()
	base := strings.TrimSpace(mustString(cmd, "base"))
	if base == "" {
		return errors.New("--base is required: name the revision to compare from, " +
			"e.g. --base HEAD~1 or --base origin/main")
	}
	head := strings.TrimSpace(mustString(cmd, "head"))

	root := g.Config().RepoRoot
	repo, err := acquiregit.Open(root)
	if err != nil {
		return fmt.Errorf("affected: open repository at %s: %w", root, err)
	}
	if !repo.IsRepo() {
		return fmt.Errorf("affected: %s is not a git repository; --base and --head name git revisions", root)
	}
	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()

	deps := capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID))
	rep, err := impact.AnalyzeDiff(ctx, deps, s.runID, impact.DiffRequest{
		Changes: repo, BaseRev: base, HeadRev: head,
		Runs: s.reg, Revisions: repo, IndexRoot: canonicalRoot(root),
	})
	if err != nil {
		return fmt.Errorf("affected: changes of %s: %w", rangeLabel(base, head), err)
	}

	members := workspace.Discover(collectManifests(root))
	out := workspace.Affect(members, changeInIndexSpace(rep))
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), struct {
			Base     string               `json:"base"`
			Head     string               `json:"head"`
			Members  int                  `json:"members"`
			Affected []workspace.Affected `json:"affected"`
			Unowned  []string             `json:"unowned,omitempty"`
		}{rep.BaseRev, rep.HeadRev, len(members), out.Affected, out.Unowned})
	}
	writeAffected(cmd.OutOrStdout(), len(members), out)
	return nil
}

// changeInIndexSpace expresses the report's changed files and symbols in the
// space the manifests are found in: relative to the index root.
func changeInIndexSpace(rep impact.DiffReport) workspace.Change {
	ch := workspace.Change{Symbols: map[string][]string{}}
	for _, f := range rep.ChangedFiles {
		if rep.IndexRootPrefix != "" {
			if !strings.HasPrefix(f, rep.IndexRootPrefix) {
				continue
			}
			f = strings.TrimPrefix(f, rep.IndexRootPrefix)
		}
		ch.Files = append(ch.Files, f)
	}
	for _, sd := range rep.Seeds {
		p := sd.IndexedPath
		if p == "" {
			p = sd.FilePath
		}
		ch.Symbols[p] = append(ch.Symbols[p], sd.Name)
	}
	return ch
}

var skipManifestDirs = map[string]bool{
	"node_modules": true, "vendor": true, "target": true, "build": true, "dist": true,
}

// collectManifests reads every workspace manifest under root, skipping hidden
// and dependency directories. Reads go through the contained, size-bounded
// reader.
func collectManifests(root string) map[string][]byte {
	want := map[string]bool{}
	for _, n := range workspace.ManifestNames {
		want[n] = true
	}
	out := map[string][]byte{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped; manifest collection is best-effort
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || skipManifestDirs[d.Name()]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !want[d.Name()] {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil //nolint:nilerr // a path outside root is not a manifest of this repository
		}
		data, _, rerr := security.ReadFileContained(root, rel, security.WithMaxBytes(maxManifestBytes))
		if rerr != nil {
			return nil //nolint:nilerr // an unreadable or oversized manifest is skipped like an absent one
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	return out
}

func writeAffected(out io.Writer, members int, r workspace.Report) {
	if members == 0 {
		fmt.Fprintln(out, "No workspace members found (no go.mod, package.json, Cargo.toml, pom.xml or build.gradle).")
		return
	}
	if len(r.Affected) == 0 {
		fmt.Fprintf(out, "No member of the %d found is affected.\n", members)
	} else {
		fmt.Fprintf(out, "%d of %d members affected:\n", len(r.Affected), members)
		for _, a := range r.Affected {
			fmt.Fprintf(out, "  %-6s %s (%s, %s): %s\n", a.Tier, a.Name, a.Kind, a.Dir, a.Reason)
			if len(a.Symbols) > 0 {
				fmt.Fprintf(out, "         changed symbols: %s\n", strings.Join(a.Symbols, ", "))
			}
		}
	}
	if len(r.Unowned) > 0 {
		fmt.Fprintf(out, "%d changed files belong to no member: %s\n", len(r.Unowned), strings.Join(r.Unowned, ", "))
	}
}
