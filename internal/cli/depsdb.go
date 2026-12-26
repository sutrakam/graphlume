package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/deps"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// The deps.db commands: the signatures of the dependencies a repository
// imports and pins, read from the pinned version (internal/deps). They hang
// under `graphlume deps`, the declared-dependency report.

func addDepsDBCommands(parent *cobra.Command, g *Global) {
	parent.AddCommand(newDepsLookupCmd(g), newDepsWarmCmd(g), newDepsStatusCmd(g), newDepsPruneCmd(g))
}

// indexImports reads the committed run's imports from the index, grouped by
// ecosystem: what deps.db selects from.
func indexImports(reg *registry.Registry) func(context.Context) (deps.Imports, error) {
	return func(ctx context.Context) (deps.Imports, error) {
		var im deps.Imports
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			return im, err
		}
		if run == nil {
			return im, errors.New("no committed index — run 'graphlume index' first")
		}
		sites, err := reg.ImportSites(ctx, run.ID)
		if err != nil {
			return im, err
		}
		for _, s := range sites {
			im.Add(s.Language, s.Path)
		}
		return im, nil
	}
}

// depsService is the service the CLI and serve answer from. lazy lets a
// lookup queue a background fill; reg may be nil when nothing fills.
func depsService(cfg config.Config, reg *registry.Registry, lazy bool) *deps.Service {
	opts := deps.ServiceOptions{RepoRoot: cfg.RepoRoot, MaxBytes: cfg.DepsMaxBytes(), LazyFill: lazy && reg != nil}
	if reg != nil {
		opts.Imports = indexImports(reg)
	}
	return deps.NewService(opts)
}

func newDepsLookupCmd(g *Global) *cobra.Command {
	var ecosystem, detail string
	cmd := &cobra.Command{
		Use:   "lookup <package> [symbol]",
		Short: "Show a dependency's signatures, read from the version the repository pins",
		Long: `Looks a package up in .graphlume/deps.db: its exported declarations (the
declaration line, no body) and first doc lines, read from the version the
repository pins, from the module cache, node_modules or the active virtualenv.

The package is written as code imports it: a Go import path, an npm specifier
("lodash/fp" is lodash's) or a Python module ("requests.adapters" is
requests'). The symbol is a name, or Type.method.

It only reads. A package deps.db does not hold yet is reported as not indexed,
which is not proof it does not exist: run 'graphlume deps warm' to fill it.
Every signature is high confidence: read from the pinned source, not proof that
a call binds to it.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch detail {
			case "names", "signatures", "full":
			default:
				return fmt.Errorf("--detail %q: want names, signatures or full", detail)
			}
			req := deps.Request{Ecosystem: ecosystem, Package: args[0]}
			if len(args) == 2 {
				req.Symbol = args[1]
			}
			svc := depsService(g.Config(), nil, false)
			defer svc.Close()
			ans, err := svc.Lookup(cmd.Context(), req)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), depsLookupJSON(ans))
			}
			writeDepsLookup(cmd.OutOrStdout(), ans, req, detail)
			return nil
		},
	}
	cmd.Flags().StringVar(&ecosystem, "ecosystem", "", "go, npm or pypi; empty tries each in that order")
	cmd.Flags().StringVar(&detail, "detail", "signatures", "names, signatures or full (adds each declaration's file and line)")
	return cmd
}

func depsLookupJSON(a deps.Answer) map[string]any {
	syms := make([]map[string]any, 0, len(a.Result.Symbols))
	for _, s := range a.Result.Symbols {
		syms = append(syms, map[string]any{
			"name": s.Name, "container": s.Container, "kind": s.Kind, "signature": s.Signature,
			"doc": s.Doc, "file": s.File, "line": s.Line, "confidence": s.Confidence,
		})
	}
	return map[string]any{
		"ecosystem": a.Ecosystem, "package": a.Package, "status": a.Result.Status,
		"module": a.Result.Package.Module, "version": a.Result.Package.Version, "pinned": a.Pinned,
		"files_skipped": a.Result.Package.FilesSkipped, "incomplete": a.Incomplete,
		"truncated": a.Result.Truncated, "symbols": syms, "notes": a.Notes,
	}
}

func writeDepsLookup(out io.Writer, a deps.Answer, req deps.Request, detail string) {
	p := a.Result.Package
	switch a.Result.Status {
	case deps.StatusFound:
		fmt.Fprintf(out, "%s %s (%s, module %s)\n", a.Package, p.Version, a.Ecosystem, p.Module)
		if len(a.Result.Symbols) == 0 && req.Symbol != "" {
			fmt.Fprintf(out, "\nThe pinned version declares nothing exported named %s.\n", req.Symbol)
		}
		for _, s := range a.Result.Symbols {
			name := s.Name
			if s.Container != "" {
				name = s.Container + "." + s.Name
			}
			switch detail {
			case "names":
				fmt.Fprintf(out, "  %s %s\n", s.Kind, name)
				continue
			case "full":
				fmt.Fprintf(out, "\n  %s %s  %s:%d  [%s]\n", s.Kind, name, s.File, s.Line, s.Confidence)
			default:
				fmt.Fprintf(out, "\n  %s %s  [%s]\n", s.Kind, name, s.Confidence)
			}
			fmt.Fprintf(out, "    %s\n", s.Signature)
			if s.Doc != "" {
				fmt.Fprintf(out, "    // %s\n", s.Doc)
			}
		}
		if a.Result.Truncated {
			fmt.Fprintf(out, "\nMore declarations matched than were shown; name a symbol to narrow it.\n")
		}
	case deps.StatusStale:
		fmt.Fprintf(out, "%s is stored at %s, but the repository pins %s: not served.\n", a.Package, p.Version, a.Pinned)
	default:
		fmt.Fprintf(out, "%s: not indexed.\n", a.Package)
	}
	for _, n := range a.Notes {
		_, _ = fmt.Fprintln(out)
		noteLine(out, "note: ", n)
	}
}

func newDepsWarmCmd(g *Global) *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "warm",
		Short: "Fill deps.db with every directly imported, pinned dependency",
		Long: `Selects the packages the index says the repository imports that its manifests
pin directly (go.mod without // indirect; package.json with its lockfile;
pyproject.toml or requirements*.txt with an == pin or their lockfile), and
stores their signatures in .graphlume/deps.db, read from the module cache,
node_modules or the active virtualenv. Packages stored at a version no longer
pinned are replaced; the least recently used are evicted to keep deps.max_mb.

Nothing is downloaded, and go is run only offline (GOPROXY=off,
GOTOOLCHAIN=local); npm, pip and python are never run. A pinned package that is
not on disk is reported as not available locally.

--timeout bounds the fill. What it did not reach is listed, and a later warm
carries on from there.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q, err := openQuery(cmd.Context(), g)
			if err != nil {
				return err
			}
			defer q.close()
			cfg := g.Config()
			svc := depsService(cfg, q.reg, false)
			defer svc.Close()

			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			st, err := deps.Open(ctx, deps.Path(cfg.RepoRoot))
			if errors.Is(err, deps.ErrBusy) {
				return errors.New("another graphlume process is filling deps.db; try again when it finishes")
			}
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			start := time.Now()
			stopWarm := busy(cmd.OutOrStdout(), g, "Reading the dependency caches")
			rep, err := svc.Warm(ctx, st)
			stopWarm()
			if err != nil {
				return err
			}
			status, err := st.Status(cmd.Context())
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"report": rep, "packages": status.Packages, "bytes": status.Bytes,
					"max_bytes": cfg.DepsMaxBytes(), "elapsed_ms": time.Since(start).Milliseconds(),
				})
			}
			writeWarm(cmd.OutOrStdout(), rep, status, cfg.DepsMaxBytes())
			return nil
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "stop filling after this long and list what was not reached")
	return cmd
}

func writeWarm(out io.Writer, rep deps.WarmReport, st deps.Status, maxBytes int64) {
	f := rep.Fill
	fmt.Fprintf(out, "deps.db: %d package(s), %s of the %s cap.\n", st.Packages, humanBytes(st.Bytes), humanBytes(maxBytes))
	fmt.Fprintf(out, "%d indexed, %d already current, %d replaced or dropped for a moved pin, %d evicted to keep the cap.\n",
		len(f.Indexed), len(f.Current), len(f.Invalidated), len(f.Evicted))
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	section := func(title string, n int) {
		if n > 0 {
			_ = tw.Flush()
			fmt.Fprintf(out, "\n%s (%d)\n", title, n)
		}
	}
	section("INDEXED", len(f.Indexed))
	for _, p := range f.Indexed {
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%d declarations\t%d files skipped\n", p.Ecosystem, p.ImportPath, p.Version, p.Symbols, p.FilesSkipped)
	}
	section("NOT AVAILABLE LOCALLY (never fetched)", len(f.Missing))
	for _, m := range f.Missing {
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", m.Ecosystem, m.ImportPath, m.Version, m.Reason)
	}
	section("NOT STORED", len(f.Skipped))
	for _, s := range f.Skipped {
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", s.Package.Ecosystem, s.Package.ImportPath, s.Package.Version, s.Reason)
	}
	section("EVICTED (least recently used)", len(f.Evicted))
	for _, p := range f.Evicted {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", p.Ecosystem, p.ImportPath, p.Version)
	}
	section("NOT REACHED before --timeout", len(rep.NotReached))
	for _, c := range rep.NotReached {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", c.Ecosystem, c.ImportPath, c.Version)
	}
	section("IMPORTED BUT NOT A DIRECT PIN", len(rep.Excluded))
	for _, x := range rep.Excluded {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", x.Ecosystem, x.ImportPath, x.Reason)
	}
	_ = tw.Flush()
}

func newDepsStatusCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show what deps.db holds and its size against deps.max_mb",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := g.Config()
			st, ok, err := readDepsStatus(cmd.Context(), cfg)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"path": deps.Path(cfg.RepoRoot), "exists": ok, "packages": st.Packages, "bytes": st.Bytes,
					"max_bytes": cfg.DepsMaxBytes(), "clock": st.Clock, "list": st.List,
				})
			}
			out := cmd.OutOrStdout()
			if !ok {
				fmt.Fprintf(out, "No deps.db at %s. Run 'graphlume deps warm' to fill it.\n", deps.Path(cfg.RepoRoot))
				return nil
			}
			fmt.Fprintf(out, "%s: %d package(s), %s of the %s cap (deps.max_mb).\n",
				deps.Path(cfg.RepoRoot), st.Packages, humanBytes(st.Bytes), humanBytes(cfg.DepsMaxBytes()))
			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			if len(st.List) > 0 {
				fmt.Fprintln(tw, "\nECOSYSTEM\tPACKAGE\tVERSION\tDECLARATIONS\tFILES SKIPPED\tBYTES\tLAST USED")
			}
			for _, p := range st.List {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%d\n", p.Ecosystem, p.ImportPath, p.Version, p.Symbols, p.FilesSkipped, p.Bytes, p.LastAccess)
			}
			_ = tw.Flush()
			return nil
		},
	}
}

// readDepsStatus reads deps.db's status, read-only; ok is false when there
// is no deps.db.
func readDepsStatus(ctx context.Context, cfg config.Config) (deps.Status, bool, error) {
	p := deps.Path(cfg.RepoRoot)
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return deps.Status{}, false, nil
	}
	st, err := deps.OpenReadOnly(ctx, p)
	if errors.Is(err, store.ErrDepsForeign) {
		return deps.Status{}, false, nil
	}
	if err != nil {
		return deps.Status{}, true, err
	}
	defer func() { _ = st.Close() }()
	s, err := st.Status(ctx)
	return s, true, err
}

func newDepsPruneCmd(g *Global) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Drop what deps.db no longer needs, and shrink it under deps.max_mb",
		Long: `Removes from .graphlume/deps.db the packages the repository no longer selects
(no longer imported, no longer a direct pin, or pinned at another version), then
evicts the least recently used until it is under deps.max_mb, which matters
after the cap was lowered. --all empties it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			if _, err := os.Stat(deps.Path(cfg.RepoRoot)); errors.Is(err, os.ErrNotExist) {
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{
						"removed": []string{}, "evicted": []string{}, "packages": 0,
						"bytes": 0, "max_bytes": cfg.DepsMaxBytes(),
					})
				}
				fmt.Fprintln(cmd.OutOrStdout(), "No deps.db; nothing to prune.")
				return nil
			}
			var keep func(deps.Package) bool
			if !all {
				q, err := openQuery(ctx, g)
				if err != nil {
					return err
				}
				defer q.close()
				im, err := indexImports(q.reg)(ctx)
				if err != nil {
					return err
				}
				sel, err := deps.Select(ctx, cfg.RepoRoot, im, deps.SelectOptions{})
				if err != nil {
					return err
				}
				selected := map[deps.PackageKey]string{}
				for _, c := range sel.Candidates {
					selected[deps.PackageKey{Ecosystem: c.Ecosystem, ImportPath: c.ImportPath}] = c.Version
				}
				keep = func(p deps.Package) bool {
					v, ok := selected[deps.PackageKey{Ecosystem: p.Ecosystem, ImportPath: p.ImportPath}]
					return ok && v == p.Version
				}
			}
			st, err := deps.Open(ctx, deps.Path(cfg.RepoRoot))
			if errors.Is(err, deps.ErrBusy) {
				return errors.New("another graphlume process is filling deps.db; try again when it finishes")
			}
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			removed, evicted, err := st.Prune(ctx, keep, cfg.DepsMaxBytes())
			if err != nil {
				return err
			}
			status, err := st.Status(ctx)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"removed": removed, "evicted": evicted, "packages": status.Packages,
					"bytes": status.Bytes, "max_bytes": cfg.DepsMaxBytes(),
				})
			}
			out := cmd.OutOrStdout()
			for _, p := range removed {
				fmt.Fprintf(out, "removed  %s %s %s\n", p.Ecosystem, p.ImportPath, p.Version)
			}
			for _, p := range evicted {
				fmt.Fprintf(out, "evicted  %s %s %s (least recently used)\n", p.Ecosystem, p.ImportPath, p.Version)
			}
			fmt.Fprintf(out, "deps.db: %d package(s), %s of the %s cap.\n", status.Packages, humanBytes(status.Bytes), humanBytes(cfg.DepsMaxBytes()))
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "remove every package")
	return cmd
}

// depsDoctorCheck reports deps.db's size against deps.max_mb. Absent is
// fine: it is filled on demand.
func depsDoctorCheck(ctx context.Context, cfg config.Config) check {
	st, ok, err := readDepsStatus(ctx, cfg)
	c := check{Name: "deps.db", Status: "ok"}
	switch {
	case err != nil:
		c.Status, c.Detail = "warn", err.Error()
		c.Remedy = "run 'graphlume deps prune --all' and 'graphlume deps warm' to rebuild it"
	case !ok:
		c.Detail = "absent; 'graphlume deps warm' fills it, and serve fills it on demand"
	default:
		c.Detail = fmt.Sprintf("%d package(s), %s of the %s cap (deps.max_mb)",
			st.Packages, humanBytes(st.Bytes), humanBytes(cfg.DepsMaxBytes()))
		if st.Bytes > cfg.DepsMaxBytes() {
			c.Status = "warn"
			c.Remedy = "run 'graphlume deps prune' to evict down to the cap, which was lowered since it was filled"
		}
	}
	return c
}
