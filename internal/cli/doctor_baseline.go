package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

// baselineFlags are doctor's measurement flags.
type baselineFlags struct {
	on        bool
	out       string
	label     string
	traceIn   string
	txStats   string
	enrichLog string
	rssPID    int
	compareTo string
	current   []string
	tolerance float64
	sections  []string
}

func (f *baselineFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.BoolVar(&f.on, "baseline", false, "measure the index and the named run files into a baseline (JSON): sizes per table and index, rows, WAL, and, when given, phase times, write-transaction latency, memory and enrichment lock waits; reads only")
	fl.StringVar(&f.out, "baseline-out", "", "write the --baseline JSON to this file instead of standard output")
	fl.StringVar(&f.label, "baseline-label", "", "a name recorded in the baseline, such as the scenario measured")
	fl.StringVar(&f.traceIn, "trace-in", "", "a --trace-file trace whose phase times go into the baseline")
	fl.StringVar(&f.txStats, "txstats", "", "a GRAPHLUME_TXSTATS file whose write-transaction latencies go into the baseline")
	fl.StringVar(&f.enrichLog, "enrich-log", "", "the enrichment log to count lock waits in (default: .graphlume/logs/enrich.log when present)")
	fl.IntVar(&f.rssPID, "rss-pid", 0, "record this process's resident memory in the baseline")
	fl.StringVar(&f.compareTo, "compare-to", "", "compare with this baseline and exit 1 when a measurement regressed beyond --tolerance")
	fl.StringSliceVar(&f.current, "current", nil, "a baseline to compare (repeatable; the median is compared); default: the one --baseline takes now")
	fl.Float64Var(&f.tolerance, "tolerance", 0.10, "the growth --compare-to allows, as a fraction (0.10 is ten per cent)")
	fl.StringSliceVar(&f.sections, "baseline-sections", []string{"disk", "rows", "tx", "phases", "enrich", "rss"}, "what --baseline measures (also available: coverage)")
}

func (f *baselineFlags) active() bool { return f.on || f.compareTo != "" }

func (f *baselineFlags) wants(section string) bool {
	for _, s := range f.sections {
		if strings.TrimSpace(s) == section {
			return true
		}
	}
	return false
}

// takeBaseline measures the index and the files the flags name.
func takeBaseline(cmd *cobra.Command, g *Global, f *baselineFlags) (baseline.Baseline, error) {
	ctx := cmd.Context()
	b := baseline.NewBaseline(f.label)
	dbPath := g.DBPath()
	if f.wants("disk") || f.wants("rows") {
		db, err := openReadOnly(ctx, dbPath)
		if err != nil {
			return b, err
		}
		defer func() { _ = db.Close() }()
		if f.wants("disk") {
			if b.Disk, err = baseline.ReadDisk(ctx, db.DB, dbPath); err != nil {
				return b, err
			}
		}
		if f.wants("rows") {
			if b.Rows, err = baseline.ReadRows(ctx, db.DB); err != nil {
				return b, err
			}
		}
	}
	if f.wants("tx") && f.txStats != "" {
		s, err := baseline.ReadTxStats(f.txStats)
		if err != nil {
			return b, err
		}
		b.Tx = s
	}
	if f.wants("phases") && f.traceIn != "" {
		p, err := baseline.ReadTrace(f.traceIn)
		if err != nil {
			return b, err
		}
		b.Phases = p
	}
	if f.wants("enrich") {
		path := f.enrichLog
		if path == "" {
			path = filepath.Join(filepath.Dir(dbPath), "logs", "enrich.log")
		}
		e, err := baseline.ReadEnrichLog(path)
		switch {
		case err == nil:
			b.Enrich = e
		case errors.Is(err, os.ErrNotExist) && f.enrichLog == "":
		default:
			return b, err
		}
	}
	if f.wants("rss") && f.rssPID > 0 {
		rss, err := baseline.ReadRSS(f.rssPID)
		if err != nil {
			return b, err
		}
		b.RSSBytes = rss
	}
	if f.wants("coverage") {
		db, err := openReadOnly(ctx, dbPath)
		if err != nil {
			return b, err
		}
		defer func() { _ = db.Close() }()
		var runID int64
		if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID); err != nil {
			return b, fmt.Errorf("coverage: no committed run: %w", err)
		}
		files, err := baseline.FileEdgeCounts(ctx, db.DB, runID)
		if err != nil {
			return b, err
		}
		st, _ := enrich.Load(filepath.Dir(dbPath))
		cov := baseline.Decompose(files, st.Steps, pipeline.LanguageFamily, pipeline.CodeToolchainMissing)
		b.Coverage = &cov
	}
	return b, nil
}

func runDoctorBaseline(cmd *cobra.Command, g *Global, f *baselineFlags) error {
	out := cmd.OutOrStdout()
	var taken *baseline.Baseline
	if f.on {
		b, err := takeBaseline(cmd, g, f)
		if err != nil {
			return err
		}
		taken = &b
		switch {
		case f.out != "":
			if err := baseline.Write(f.out, b); err != nil {
				return err
			}
		case f.compareTo == "":
			return emitJSON(out, b)
		}
	}
	if f.compareTo == "" {
		return nil
	}
	base, err := baseline.Load(f.compareTo)
	if err != nil {
		return err
	}
	var currents []baseline.Baseline
	for _, p := range f.current {
		c, err := baseline.Load(p)
		if err != nil {
			return err
		}
		currents = append(currents, c)
	}
	if len(currents) == 0 {
		if taken == nil {
			return fmt.Errorf("--compare-to needs --current or --baseline")
		}
		currents = append(currents, *taken)
	}
	regs := baseline.Compare(base, currents, f.tolerance)
	if g.JSON {
		if regs == nil {
			regs = []baseline.Regression{}
		}
		if err := emitJSON(out, regs); err != nil {
			return err
		}
	} else if len(regs) == 0 {
		_, _ = fmt.Fprintf(out, "No measurement grew more than %.0f%% over %s.\n", f.tolerance*100, f.compareTo)
	} else {
		_, _ = fmt.Fprintf(out, "%d measurements grew more than %.0f%% over %s:\n", len(regs), f.tolerance*100, f.compareTo)
		for _, r := range regs {
			_, _ = fmt.Fprintf(out, "  %-40s %14.1f -> %14.1f (limit %.1f)\n", r.Metric, r.Base, r.Current, r.Limit)
		}
	}
	if len(regs) > 0 {
		return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("%d measurements regressed", len(regs))}
	}
	return nil
}
