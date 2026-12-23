package cli

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/compat"
	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/report"
	"github.com/sutrakam/graphlume/internal/security"
)

// compatFileMaxBytes bounds one .proto or .sql file the command reads.
const compatFileMaxBytes = 4 << 20

// compatFileLimit bounds how many contract files one side may hold.
const compatFileLimit = 5000

func newCompatCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "compat --base <rev>",
		Short: "Classify each contract change since a revision as BREAKING, RISKY or SAFE, with the code that still depends on it",
		Long: `Compares the contracts other code depends on between a base revision and the
current tree, and names each difference BREAKING, RISKY or SAFE:

  protobuf   field-number reuse, type changes, removed messages and rpcs
  SQL        dropped tables and columns, type changes, NOT NULL additions
  routes     removed routes and changed handlers
  signatures exported Go, TypeScript and Java declarations

Each change names the symbols that still read or call the thing it changed, so
"column dropped" and "column dropped while a function still reads it" are
different answers. Readers come from this repository's index; a removed route
or declaration with no reader here may still have consumers elsewhere, so it is
never reported SAFE.

The base revision must have been indexed, the way 'graphlume diff' needs: index
it in its own checkout and pass that index with --base-index, or name a revision
this index recorded.

  graphlume compat --base main --base-index ../main/.graphlume/index.db
  graphlume compat --base 8f3c1ab --changelog
  graphlume compat --base main --sarif compat.sarif --fail-on breaking`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runCompat(cmd, g) },
	}
	cmd.Flags().String("base", "", "the revision to compare against (required)")
	cmd.Flags().String("base-index", "", "the index database holding the base revision's run (default: this project's)")
	cmd.Flags().Bool("changelog", false, "print the changes as release notes (Markdown)")
	cmd.Flags().String("sarif", "", "also write the BREAKING and RISKY changes to this SARIF 2.1.0 file")
	cmd.Flags().String("fail-on", "", "exit non-zero when a change at this level is found: breaking or risky")
	return cmd
}

func runCompat(cmd *cobra.Command, g *Global) error {
	ctx := cmd.Context()
	base, _ := cmd.Flags().GetString("base")
	if strings.TrimSpace(base) == "" {
		return exitUsage(errors.New("compat: --base is required: it compares against a revision and will not guess which one"))
	}
	failOn, _ := cmd.Flags().GetString("fail-on")
	switch failOn {
	case "", "breaking", "risky":
	default:
		return exitUsage(fmt.Errorf("compat: --fail-on %q is not breaking or risky", failOn))
	}
	root := g.Config().RepoRoot
	if root == "" {
		return errors.New("compat: this is not a git repository")
	}
	out, err := gitexec.Command(ctx, root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}").Output()
	if err != nil {
		return fmt.Errorf("compat: %q is not a revision of this repository", base)
	}
	sha := strings.TrimSpace(string(out))

	basePath, _ := cmd.Flags().GetString("base-index")
	cat := &indexCatalogue{g: g, byPath: map[string]*diffIndex{}}
	defer cat.closeAll()
	bs, err := resolveSide(ctx, cat, basePath, sha)
	if err != nil {
		return err
	}
	hs, err := resolveSide(ctx, cat, "", "")
	if err != nil {
		return err
	}
	if bs.RunID == hs.RunID && filepath.Clean(basePath) == "." {
		return fmt.Errorf("compat: %s resolves to the same run as the current index, so nothing would differ. "+
			"Index that revision in its own checkout and pass --base-index", base)
	}
	baseSide, err := sideFor(ctx, bs.Source, bs.RunID)
	if err != nil {
		return err
	}
	headSide, err := sideFor(ctx, hs.Source, hs.RunID)
	if err != nil {
		return err
	}
	var baseSkipped, headSkipped []string
	if baseSide.Files, baseSkipped, err = gitContractFiles(cmd, root, sha); err != nil {
		return err
	}
	if headSide.Files, headSkipped, err = worktreeContractFiles(cmd, root); err != nil {
		return err
	}

	rep := compat.Analyze(baseSide, headSide)
	for _, p := range baseSkipped {
		rep.Notes = append(rep.Notes, fmt.Sprintf("%s at %s was not compared: it is larger than %d bytes or unreadable", p, base, compatFileMaxBytes))
	}
	for _, p := range headSkipped {
		rep.Notes = append(rep.Notes, fmt.Sprintf("%s in the working tree was not compared: it is larger than %d bytes or unreadable", p, compatFileMaxBytes))
	}

	if p, _ := cmd.Flags().GetString("sarif"); p != "" {
		data, err := json.MarshalIndent(report.BuildSARIF(Version, report.CompatFindings(rep)), "", "  ")
		if err != nil {
			return fmt.Errorf("compat: encode SARIF: %w", err)
		}
		if err := writeOutput(cmd, p, data); err != nil {
			return err
		}
	}
	switch {
	case flagBool(cmd, "json"):
		err = emitJSON(cmd.OutOrStdout(), rep)
	case flagBool(cmd, "changelog"):
		_, err = fmt.Fprint(cmd.OutOrStdout(), compat.Changelog(rep))
	default:
		err = compat.Render(cmd.OutOrStdout(), rep)
	}
	if err != nil {
		return fmt.Errorf("compat: write report: %w", err)
	}
	if (failOn == "breaking" && rep.Breaking > 0) || (failOn == "risky" && rep.Breaking+rep.Risky > 0) {
		// A verdict, exit 1, as every gate; 3 is kept for "no answer" (a
		// missing base index), so CI can tell the two apart.
		return exitVerdict(fmt.Errorf("compat: %d breaking and %d risky change(s) found", rep.Breaking, rep.Risky))
	}
	return nil
}

func flagBool(cmd *cobra.Command, name string) bool {
	v, _ := cmd.Flags().GetBool(name)
	return v
}

func sideFor(ctx stdctx.Context, src any, runID int64) (compat.Side, error) {
	s, ok := src.(compat.Source)
	if !ok {
		return compat.Side{}, errors.New("compat: the index cannot be read for contracts")
	}
	return compat.SideFromIndex(ctx, s, runID)
}

func isContractFile(p string) bool {
	return strings.HasSuffix(p, ".proto") || strings.HasSuffix(p, ".sql")
}

func gitContractFiles(cmd *cobra.Command, root, sha string) (map[string]string, []string, error) {
	listing, err := gitOut(cmd, root, "ls-tree", "-r", "-z", "--name-only", sha)
	if err != nil {
		return nil, nil, fmt.Errorf("compat: list files at %s: %w", sha, err)
	}
	files := map[string]string{}
	var skipped []string
	for _, p := range strings.Split(string(listing), "\x00") {
		if !isContractFile(p) {
			continue
		}
		if len(files) >= compatFileLimit {
			return nil, nil, fmt.Errorf("compat: more than %d contract files at %s", compatFileLimit, sha)
		}
		// Ask for the size first so an oversize blob is never read into memory.
		sizeOut, err := gitOut(cmd, root, "cat-file", "-s", sha+":"+p)
		if err != nil {
			return nil, nil, fmt.Errorf("compat: size of %s at %s: %w", p, sha, err)
		}
		if n, perr := strconv.ParseInt(strings.TrimSpace(string(sizeOut)), 10, 64); perr != nil || n > compatFileMaxBytes {
			skipped = append(skipped, p)
			continue
		}
		data, err := gitOut(cmd, root, "show", sha+":"+p)
		if err != nil {
			return nil, nil, fmt.Errorf("compat: read %s at %s: %w", p, sha, err)
		}
		files[p] = string(data)
	}
	return files, skipped, nil
}

func worktreeContractFiles(cmd *cobra.Command, root string) (map[string]string, []string, error) {
	listing, err := gitOut(cmd, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, nil, fmt.Errorf("compat: list working tree files: %w", err)
	}
	files := map[string]string{}
	var skipped []string
	for _, p := range strings.Split(string(listing), "\x00") {
		if !isContractFile(p) {
			continue
		}
		if len(files) >= compatFileLimit {
			return nil, nil, fmt.Errorf("compat: more than %d contract files in the working tree", compatFileLimit)
		}
		data, err := security.ReadRegularFile(filepath.Join(root, filepath.FromSlash(p)), compatFileMaxBytes)
		if err != nil {
			skipped = append(skipped, p) // deleted since the listing, not a regular file, or too large
			continue
		}
		files[p] = string(data)
	}
	return files, skipped, nil
}
