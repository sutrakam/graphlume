package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/pdg"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"

	"github.com/spf13/cobra"
)

const pdgFlagHelp = "also build the program dependence graph (control dependence and reaching definitions) of every Go, TypeScript, JavaScript, Python and Java function, for the gates and flows-to actions; off by default. A function past the per-function budget is skipped whole and listed as pdg_skipped"

// runPDGPass analyses every indexed function of a supported language from the
// index's own copy of its text and leaves the record (.graphlume/pdg.json)
// that turns on the gates and flows-to actions. The graphs are not stored: an
// answer rebuilds the one function it asks about.
func runPDGPass(cmd *cobra.Command, g *Global) error {
	ctx := cmd.Context()
	dbPath := g.DBPath()
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return fmt.Errorf("pdg: read current index revision: %w", err)
	}
	files, err := reg.Files(ctx, run.ID)
	if err != nil {
		return fmt.Errorf("pdg: list files: %w", err)
	}
	srcs := make([]pdg.Source, 0, len(files))
	for _, f := range files {
		if !pdg.Supported(f.Language) {
			continue
		}
		path := f.Path
		srcs = append(srcs, pdg.Source{Path: path, Lang: f.Language, Text: func(ctx context.Context) (string, bool, error) {
			return reg.FileText(ctx, run.ID, path)
		}})
	}
	rec, err := pdg.Survey(ctx, run.ID, srcs, pdg.Options{})
	if err != nil {
		return fmt.Errorf("pdg: %w", err)
	}
	if err := pdg.Save(filepath.Dir(dbPath), rec); err != nil {
		return err
	}
	// The result line is printed under --quiet too, as the index's own is.
	if !g.JSON {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Program dependence graph: %d function(s) in %d file(s), %d skipped past the per-function budget (%s), %dms\n",
			rec.Functions, rec.Files, rec.Skipped, pdg.SkippedMark, rec.DurationMS)
	}
	return nil
}
