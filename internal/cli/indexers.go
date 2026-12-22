package cli

import (
	"bufio"
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/errs"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"

	"github.com/spf13/cobra"
)

func newIndexersCmd(g *Global) *cobra.Command {
	cfgPath, _ := config.UserConfigPath()
	if cfgPath == "" {
		cfgPath = "~/.config/graphlume/config.yml"
	}
	cmd := &cobra.Command{
		Use:   "indexers",
		Short: "Inspect and install compiler-backed indexers",
		Long: fmt.Sprintf(`Compiler-backed indexers produce facts a typechecker proved, which is the
only way an edge earns 'exact' confidence. Where one runs it proves most of a
language's relationships, not all of them; everything else GraphLume grades by
how sure it is.

These are third-party tools that run build systems, so GraphLume will not
install one without being asked. Which indexers may be installed, and whether
installation may happen without prompting, is controlled by your USER config
(%s) and never by the repository — a cloned repo
must not be able to decide what runs on your machine.`, cfgPath),
	}
	cmd.AddCommand(newIndexersListCmd(g), newIndexersInstallCmd(g), newIndexersPinsCmd(g), newIndexersFixCmd(g), newIndexersBundleCmd(g), newIndexersStageCmd(g), newIndexersUninstallCmd(g))
	return cmd
}

func newIndexersListCmd(g *Global) *cobra.Command {
	var strict bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show what would run, and what is missing",
		Long: `Reports the languages detected in this project, whether the toolchain
each indexer needs is present, and what would have to be installed.

This is pure inspection: it changes nothing and installs nothing.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()

			stopPlan := busy(cmd.OutOrStdout(), g, "Looking for languages and their compiler indexers")
			plan, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
			stopPlan()
			if err != nil {
				return fmt.Errorf("plan indexers: %w", err)
			}

			rows := listRows(plan, indexCoverage(ctx, g))
			if g.JSON {
				if err := emitJSON(cmd.OutOrStdout(), newPlanJSON(plan, rows)); err != nil {
					return err
				}
				return strictExit(strict, rows)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Accuracy mode: %s\n", plan.Accuracy)
			// The toolchain line lists the tools the detected projects need.
			// A plan that needs none (C/C++ only, or nothing detected) has
			// nothing to say there, and an empty "Toolchain:" reads as a bug.
			if sum := plan.Toolchain.Summary(); sum != "" {
				fmt.Fprintf(out, "Toolchain:     %s\n", sum)
			}
			fmt.Fprintln(out)

			loose := plan.Unplanned()
			if len(plan.Projects) == 0 && len(loose) == 0 {
				fmt.Fprintln(out, "No indexable projects detected (no pom.xml, go.mod, tsconfig.json, pyproject.toml, .csproj, CMakeLists.txt …).")
				if plan.Note != "" && plan.Accuracy == config.AccuracyFast {
					fmt.Fprintf(out, "\n%s\n", plan.Note)
				}
				return nil
			}

			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			color := colorSupported(out)
			fmt.Fprintf(w, "LANGUAGE\tINDEXER\t%s\tFILES\tPROOF\tFIX\tPATH\n", statusCell(color, "STATUS"))
			// Reasons are collected and printed under the table rather than in
			// it: they are sentences, and a sentence in a tabwriter column
			// destroys the alignment of every other row.
			var blocked []string
			seenReason := map[string]bool{}
			for i, s := range plan.Steps {
				status := stepStatus(plan, s)
				switch {
				case len(s.MissingTools) > 0:
					// A missing toolchain is not something provisioning can
					// fix: GraphLume installs scip-java, not a JDK. Saying so
					// here is the difference between an actionable message and
					// a user running `indexers install` in a loop.
					if s.Reason != "" && !seenReason[s.Reason] {
						seenReason[s.Reason] = true
						blocked = append(blocked, string(s.Indexer)+": "+s.Reason)
					}
				case s.Blocked:
					// Without this case a blocked step fell through to "ready".
					// Java is the one that bites: indexing it runs the
					// repository's own Maven or Gradle build, so the planner
					// blocks it pending an explicit opt-in — and the table
					// announced the indexer as ready to use. A safety gate the
					// interface does not show is a safety gate the user works
					// around by accident.
					if s.Reason != "" && !seenReason[s.Reason] {
						seenReason[s.Reason] = true
						blocked = append(blocked, string(s.Indexer)+": "+s.Reason)
					}
				}
				// An advisory attaches to a step that WILL run, so it cannot be
				// folded into the blocked list. It is printed with the blocked
				// reasons because both answer the same question -- what will I
				// not get, and why -- and a warning shown nowhere is a warning
				// that does not exist.
				if s.Advisory != "" && !seenReason[s.Advisory] {
					seenReason[s.Advisory] = true
					blocked = append(blocked, string(s.Indexer)+" (will run, degraded): "+s.Advisory)
				}
				if !s.Blocked && len(s.MissingTools) == 0 {
					for _, n := range s.Notes {
						if !seenReason[n] {
							seenReason[n] = true
							blocked = append(blocked, string(s.Indexer)+" (will run): "+n)
						}
					}
				}
				name := string(s.Indexer)
				if s.Project.Language == indexer.LangGo {
					// resolve never runs scip-go: the type checker built into
					// this binary proves Go (see pipeline.RunCompilerIndexers),
					// so naming scip-go here described a tool that does not run.
					name = "go/types"
				}
				files, proof := "-", "-"
				if r := rows[i]; r.ProofPct != nil {
					files = strconv.FormatInt(r.Files, 10)
					proof = fmt.Sprintf("%.1f%%", *r.ProofPct)
				}
				fix := rows[i].Fix
				if fix == "" {
					fix = "-"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.Project.Language, name, statusCell(color, status), files, proof, fix, s.Project.Dir)
			}
			// Languages with source files and no project: listed, with the
			// file count, rather than left out. Twelve Python scripts with no
			// pyproject.toml used to vanish from this table.
			for _, l := range loose {
				pin, _ := indexer.PinFor(l.Language)
				status := fmt.Sprintf("not planned: %d %s, no project", l.Files, plural(l.Files, "file", "files"))
				if l.Language == indexer.LangCPP {
					status = fmt.Sprintf("blocked: %d %s, no compile_commands.json", l.Files, plural(l.Files, "file", "files"))
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t-\t-\t-\t%s\n", l.Language, pin.Indexer, statusCell(color, status), l.Dir)
				if l.Language != indexer.LangCPP {
					blocked = append(blocked, string(pin.Indexer)+": "+l.Why)
				}
			}
			if err := w.Flush(); err != nil {
				return err
			}

			for _, b := range blocked {
				fmt.Fprintf(out, "\n%s\n", b)
			}
			if note := cppNote(plan, loose); note != "" {
				fmt.Fprintf(out, "\n%s\n", note)
			}

			if plan.Note != "" && len(plan.Projects) > 0 {
				fmt.Fprintf(out, "\n%s\n", plan.Note)
			}
			if len(cfg.IndexerDeclined) > 0 {
				ui := NewUI(out)
				if ui.color {
					fmt.Fprintln(out)
					ui.ActionNotice("warn",
						"Declined during setup",
						"offered again at a terminal, default no",
						[]string{
							fmt.Sprintf("Declined items: %s", strings.Join(cfg.IndexerDeclined, ", ")),
						},
						"To re-enable offers", "graphlume indexers install --ask-again")
				} else {
					fmt.Fprintf(out, "\nDeclined during setup: %s\n(init offers them again at a terminal, with no as the default; graphlume indexers install --ask-again forgets these answers.)\n",
						strings.Join(cfg.IndexerDeclined, ", "))
				}
			}
			return strictExit(strict, rows)
		},
	}
	cmd.Flags().BoolVar(&strict, "strict", false, "exit 1 when any detected language's indexer is not ready")
	addFailOnGate(cmd, "strict", "not-ready")
	return cmd
}

// stepStatus is the STATUS cell of a step, without colour.
func stepStatus(plan indexer.Plan, s indexer.Step) string {
	status := "ready"
	switch {
	case len(s.MissingTools) > 0:
		var names []string
		for _, t := range s.MissingTools {
			names = append(names, string(t))
		}
		status = "blocked: needs " + strings.Join(names, ", ")
	case s.NeedsManagedNode:
		status = "needs node (managed Node is installed on the first run)"
	case s.Blocked:
		status = "blocked"
	case s.NeedsProvision:
		status = "not installed"
	case s.Installed.Shipped:
		status = "ready (full edition)"
	case s.Installed.Managed():
		status = "ready (installed by GraphLume)"
	case s.Installed.Preexisting:
		status = "ready (found on PATH)"
	}
	if s.Advisory != "" && (strings.HasPrefix(status, "ready (") || status == "not installed") {
		status += ", degraded"
	}
	if s.Project.Language == indexer.LangGo {
		status = "built in"
		if plan.Accuracy == config.AccuracyFast {
			status = "skipped (accuracy fast)"
		}
	}
	return status
}

// listRow is one row of `indexers list`, for --json and the table.
type listRow struct {
	Language string   `json:"language"`
	Indexer  string   `json:"indexer"`
	Status   string   `json:"status"`
	Dir      string   `json:"dir"`
	Files    int64    `json:"files"`
	Checked  int64    `json:"checked_files"`
	ProofPct *float64 `json:"proof_pct,omitempty"` // nil when there is no index to read
	Fix      string   `json:"fix,omitempty"`       // set by `indexers fix`
}

// listRows joins the plan's steps with the index's compiler coverage. A row's
// files are the ones of its language in its own project: a file inside a
// deeper project of that language counts there. Every row used to carry the
// language's total for the whole repository, so each of ten TypeScript
// packages claimed all ten packages' files and proof.
func listRows(plan indexer.Plan, cov []registry.CheckedFile) []listRow {
	counts := projectCoverage(plan, cov)
	rows := make([]listRow, 0, len(plan.Steps))
	for i, s := range plan.Steps {
		name := string(s.Indexer)
		if s.Project.Language == indexer.LangGo {
			name = "go/types"
		}
		r := listRow{Language: string(s.Project.Language), Indexer: name, Status: stepStatus(plan, s), Dir: s.Project.Dir}
		if c := counts[i]; c.Files > 0 {
			r.Files, r.Checked = c.Files, c.Checked
			pct := float64(int(float64(c.Checked)*1000/float64(c.Files))) / 10
			r.ProofPct = &pct
		}
		rows = append(rows, r)
	}
	fixes := indexer.FixesFor(plan)
	for i, s := range plan.Steps {
		for _, f := range fixes {
			if f.Indexer != s.Indexer {
				continue
			}
			if f.Safe {
				rows[i].Fix = "safe"
				break
			}
			rows[i].Fix = "manual"
		}
	}
	return rows
}

// projectCoverage counts cov's files per step of plan, in step order. Each
// file goes to the deepest project of its language that holds it, and to none
// when it lies outside them all.
func projectCoverage(plan indexer.Plan, cov []registry.CheckedFile) []registry.CheckedLanguage {
	type project struct{ language, dir string }
	step := map[project]int{}
	for i, s := range plan.Steps {
		step[project{string(s.Project.Language), path.Clean(s.Project.Dir)}] = i
	}
	counts := make([]registry.CheckedLanguage, len(plan.Steps))
	for _, f := range cov {
		for dir := path.Dir(f.Path); ; dir = path.Dir(dir) {
			if i, ok := step[project{f.Language, dir}]; ok {
				counts[i].Files++
				if f.Checked {
					counts[i].Checked++
				}
				break
			}
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	return counts
}

// indexCoverage reads the committed run's compiler coverage, or nil when
// there is no index or it cannot be read. Never fatal: list works before the
// first index.
func indexCoverage(ctx stdctx.Context, g *Global) []registry.CheckedFile {
	if _, err := os.Stat(g.DBPath()); err != nil {
		return nil
	}
	db, err := openReadOnly(ctx, g.DBPath())
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()
	var runID int64
	if db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID) != nil {
		return nil
	}
	cov, err := registry.New(db).CompilerCoverageFiles(ctx, runID, gotypes.Detail)
	if err != nil {
		return nil
	}
	return cov
}

// strictExit is --strict: exit status 1, after the report, when any row is
// not ready to run.
func strictExit(strict bool, rows []listRow) error {
	if !strict {
		return nil
	}
	for _, r := range rows {
		if !strings.HasPrefix(r.Status, "ready") && r.Status != "built in" {
			return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("%s (%s) is %s", r.Indexer, r.Language, r.Status)}
		}
	}
	return nil
}

// cppNote explains, once, what a compiler pass over C or C++ needs: a
// compile_commands.json from a working build, and --allow-repo-build, and how
// to produce the file for the build system this repository uses.
func cppNote(plan indexer.Plan, loose []indexer.LooseLanguage) string {
	dir := ""
	hasDB := false
	for _, p := range plan.Projects {
		if p.Language == indexer.LangCPP {
			if dir == "" {
				dir = p.Dir
			}
			for _, m := range p.Markers {
				if m == "compile_commands.json" {
					hasDB = true
				}
			}
		}
	}
	for _, l := range loose {
		if l.Language == indexer.LangCPP {
			dir = l.Dir
		}
	}
	if dir == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("scip-clang (C/C++): needs compile_commands.json from a working build of the project, and runs only " +
		"with --allow-repo-build, because it executes the compilers and flags that file names.")
	if hasDB {
		b.WriteString(" A compile_commands.json is present: graphlume resolve --allow-repo-build indexes it.")
		return b.String()
	}
	build := indexer.FindCBuild(plan.RepoRoot, dir)
	where := build.Dir
	if where == "." {
		where = "the repository root"
	}
	switch build.System {
	case "cmake":
		fmt.Fprintf(&b, " This project builds with CMake (%s): cmake -S . -B build -DCMAKE_EXPORT_COMPILE_COMMANDS=ON, "+
			"then copy build/compile_commands.json into %s.", where, where)
	case "meson":
		fmt.Fprintf(&b, " This project builds with Meson (%s): meson setup build writes build/compile_commands.json; "+
			"copy it into %s.", where, where)
	case "scons", "make":
		fmt.Fprintf(&b, " This project builds with %s (%s): run the build under bear (bear -- %s, in %s; "+
			"bear comes from your package manager, for example brew install bear).", buildLabel(build.System), where, build.System, where)
	default:
		b.WriteString(" No CMake, Meson, SCons or make build was found: generate the file with your build, for example under bear.")
	}
	b.WriteString(" graphlume init --index offers to do this at a terminal.")
	return b.String()
}

func buildLabel(system string) string {
	if system == "scons" {
		return "SCons"
	}
	return system
}

func newIndexersPinsCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "pins",
		Short: "Print the pinned indexer versions and digests",
		Long: `Prints one line per compiler-backed indexer this build of GraphLume may
install: name, version, channel, the reference it installs, and the digest it
verifies (or "-" where the channel verifies itself, as go install does against
the checksum database). A pin installed with pinned peer packages lists their
digests after its own, comma-separated as package@version=sha256. A pin whose
whole npm closure is pinned by SHA-512 ends with closure=sha256:<hex>, one hash
of every package in that closure.

The output depends on nothing but the binary — no repository, config or
network is read — which makes it a sound CI cache key: when a pin changes, the
key changes.

  graphlume indexers pins > indexer-pins.txt`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pins := indexer.Pins()
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), newPinsJSON(pins))
			}
			return writePins(cmd.OutOrStdout(), pins)
		},
	}
}

// writePins renders one tab-separated line per pin. Every line has five fields;
// an absent digest is "-" so a consumer splitting on tabs never sees a short row.
func writePins(w io.Writer, pins []indexer.Pin) error {
	line := func(p indexer.Pin, channel indexer.Channel, ref, digest string) error {
		if digest == "" {
			digest = "-"
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", p.Indexer, p.Version, channel, ref, digest); err != nil {
			return fmt.Errorf("write pins: %w", err)
		}
		return nil
	}
	for _, p := range pins {
		// The digest that verifies the artifact the line names: the release
		// file, the npm tarball or the image, never another route's.
		digest := p.TarballSHA256
		switch {
		case p.Channel == indexer.ChannelStandaloneRelease && p.ReleaseSHA256 != "":
			digest = "sha256:" + p.ReleaseSHA256
		case p.Channel == indexer.ChannelDocker && p.ImageDigest != "":
			digest = p.ImageDigest
		}
		// Peers are installed with the pin, so their digests are part of
		// the key: a re-pinned peer changes the line.
		for _, peer := range p.Peers {
			digest += "," + peer.Package + "@" + peer.Version + "=" + peer.TarballSHA256
		}
		// So is a closure pinned by SHA-512 (the native npm install): one
		// hash of all of it, so re-pinning any package in it changes the line.
		if m, ok := indexer.NPMManifestFor(p.Indexer); ok {
			digest += ",closure=sha256:" + m.ClosureDigest()
		}
		// One line per pin: callers key caches on it. A pin's container image
		// shares its version, and --json lists the image digest too.
		if err := line(p, p.Channel, p.Ref(), digest); err != nil {
			return err
		}
	}
	return nil
}

// prepareIndexerOutDir turns --out-dir into the absolute directory Execute
// writes .scip files into.
//
// New or empty, never "whatever is there": CI imports every *.scip in it, and a
// stale index left by an earlier run would be imported as if this run had
// produced it.
func prepareIndexerOutDir(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("--out-dir %q: %w", raw, err)
	}
	entries, err := os.ReadDir(abs)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Windows reports ReadDir on a regular file as "path not found", which
		// would otherwise surface as a confusing mkdir failure below.
		if fi, statErr := os.Stat(abs); statErr == nil && !fi.IsDir() {
			return "", fmt.Errorf("--out-dir %q is not a directory", raw)
		}
		if mkErr := os.MkdirAll(abs, 0o700); mkErr != nil {
			return "", fmt.Errorf("--out-dir %q: create: %w", raw, mkErr)
		}
		return abs, nil
	case err != nil:
		return "", fmt.Errorf("--out-dir %q: %w", raw, err)
	case len(entries) > 0:
		return "", fmt.Errorf("--out-dir %q is not empty; pass a new or empty directory so no earlier index is imported as this run's", raw)
	}
	return abs, nil
}

func newIndexersInstallCmd(g *Global) *cobra.Command {
	var yes bool
	var allowBuild bool
	var askAgain bool
	var managedNode bool
	var outDir string
	var from string

	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the indexers this project needs",
		Long: `Installs the compiler-backed indexers for the languages detected here.

Every download is pinned to an exact version and verified against a recorded
digest; a mismatch refuses rather than installing. An indexer with no recorded
digest is never fetched at all.

Installing requires consent: without --yes you are asked per indexer, unless
your user config sets accuracy.indexers.provision to auto.

Java is refused by default: indexing it runs the repository's own Maven or
Gradle build, which executes arbitrary code from the repository — a build
script, a plugin, or any dependency's build hook. --allow-repo-build is how you
say you have decided that is acceptable for THIS repository. Prefer
accuracy.indexers.runner=docker, which gets the same index without trusting the
repo with your machine.

--ask-again forgets the setup offers you declined during 'graphlume init'
(accuracy.indexers.declined in your user config), so the next init asks about
them again. It installs nothing.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()

			if askAgain {
				path, err := config.UserConfigPath()
				if err != nil {
					return fmt.Errorf("find user config: %w", err)
				}
				n, err := config.ForgetDeclined(path)
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"forgotten": n, "config": path})
				}
				fmt.Fprintf(cmd.OutOrStdout(), donePrefix(cmd.OutOrStdout())+"Forgot %d declined setup %s in %s; graphlume init --index asks about them again.\n",
					n, plural(n, "answer", "answers"), path)
				return nil
			}

			if from != "" {
				plan, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
				if err != nil {
					return fmt.Errorf("plan indexers: %w", err)
				}
				prov := plan.NewProvisioner(yes, indexer.LogAudit{Logger: g.Log()}, nil)
				prov.Log = g.Log()
				done, err := prov.InstallFromBundle(ctx, from)
				if g.JSON {
					// One document: the root prints the error object when
					// there is an error, so nothing else may be on stdout.
					if err != nil {
						return err
					}
					if done == nil {
						done = []string{}
					}
					return emitJSON(cmd.OutOrStdout(), map[string]any{"installed": done, "from": from})
				}
				for _, d := range done {
					fmt.Fprintf(cmd.OutOrStdout(), "  installed %s\n", d)
				}
				return err
			}

			// The opt-in has to reach NewPlanWith, not just Execute: the Java
			// block is computed while PLANNING, so passing it only to Execute
			// leaves the step already marked blocked and the flag silently
			// inert.
			plan, err := indexer.NewPlanWith(ctx, cfg.RepoRoot, cfg, indexer.Options{AllowRepoBuild: allowBuild})
			if err != nil {
				return fmt.Errorf("plan indexers: %w", err)
			}
			if len(plan.Steps) == 0 {
				why := "no indexable projects detected"
				if plan.Accuracy == config.AccuracyFast {
					// Fast plans no compiler indexer, whatever is detected.
					why = "accuracy.mode is fast, which runs no compiler indexer"
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"installed": []string{}, "nothing_to_install": why})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Nothing to install: %s.\n", why)
				return nil
			}

			// Python and TypeScript indexers need Node.js. When there is none,
			// GraphLume can fetch its own pinned, checksum-verified copy; that
			// needs a yes at a terminal or --managed-node, then is remembered.
			// The Node is installed here, before the indexers are listed: the
			// steps that need it stay blocked until it exists, and Execute
			// never reaches a run with nothing runnable.
			// Under --json nothing is printed to stdout but the JSON, and
			// nobody is asked: --managed-node, or managed_node with --yes, is
			// the answer.
			var nodeErr error
			if plan.NeedsNode() && indexer.ManagedNodeAvailable() {
				out := cmd.OutOrStdout()
				ok := managedNode || (cfg.IndexerManagedNode && yes)
				if !ok && !g.JSON && setupInteractive() {
					fmt.Fprintf(out, "Node.js is not installed, and the Python and TypeScript indexers need it.\n"+
						"GraphLume can download its own Node.js %s (official release, SHA-256 checked, about 30 MB).\n"+
						"It stays in GraphLume's toolchain directory, is not added to your PATH, and is remembered as accuracy.indexers.managed_node.\n",
						indexer.ManagedNodeVersion)
					ok, err = askYesNo(cmd.InOrStdin(), out, "Download it?", true)
					if err != nil {
						return err
					}
				}
				if ok {
					// The yes above is the consent for this download.
					np := plan
					np.ManagedNode = true
					prov := np.NewProvisioner(true, indexer.LogAudit{Logger: g.Log()}, nil)
					prov.Log = g.Log()
					stop := func() {}
					if !g.Quiet && !g.JSON {
						stop = whileRunning(NewUI(out), "Downloading Node.js "+indexer.ManagedNodeVersion)
					}
					_, nerr := prov.EnsureManagedNode(ctx)
					stop()
					replan := cfg
					if nerr != nil {
						nodeErr = fmt.Errorf("node.js was not installed: %w", nerr)
						if !g.JSON {
							fmt.Fprintf(out, "Node.js was not installed: %v\n", nerr)
						}
						// Execute is not to try the same download again.
						replan.IndexerManagedNode = false
					} else {
						if !g.JSON {
							fmt.Fprintf(out, "Node.js %s is installed for GraphLume and not added to your PATH.\n", indexer.ManagedNodeVersion)
						}
						// Recorded only now that the Node exists. This run uses
						// it whether or not the record can be written.
						if !cfg.IndexerManagedNode {
							path, perr := config.UserConfigPath()
							if perr == nil {
								perr = config.EnableManagedNode(path)
							}
							if perr != nil {
								fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not record accuracy.indexers.managed_node: %v\n", perr)
							}
							g.cfg.IndexerManagedNode = true
						}
						cfg.IndexerManagedNode = true
						replan = cfg
					}
					if plan, err = indexer.NewPlanWith(ctx, cfg.RepoRoot, replan, indexer.Options{AllowRepoBuild: allowBuild}); err != nil {
						return fmt.Errorf("plan indexers: %w", err)
					}
				} else if !g.JSON {
					if cfg.ProvisionPolicy == config.ProvisionNever {
						fmt.Fprintln(out, "Node.js stays missing, so those indexers are skipped. accuracy.indexers.provision is never, so GraphLume does not download one; install it yourself: https://nodejs.org/en/download")
					} else {
						fmt.Fprintln(out, "Node.js stays missing, so those indexers are skipped. To install it: graphlume indexers install --managed-node, or https://nodejs.org/en/download")
					}
				}
			}

			if installs := plan.Installs(false); len(installs) > 0 && !g.JSON {
				fmt.Fprintln(cmd.OutOrStdout(), "About to install:")
				fmt.Fprint(cmd.OutOrStdout(), indexer.DescribeInstalls(installs))
				// A person at a terminal is the consent: ask once instead of
				// refusing as if no one were there. --yes stays the only way
				// without a terminal.
				if !yes && setupInteractive() {
					ok, err := askYesNo(cmd.InOrStdin(), cmd.OutOrStdout(), "Install these?", true)
					if err != nil {
						return err
					}
					if !ok {
						fmt.Fprintln(cmd.OutOrStdout(), "Nothing installed.")
						return nil
					}
					yes = true
				}
			}

			opts := indexer.Options{
				AssumeYes:      yes,
				AllowRepoBuild: allowBuild,
				Logger:         g.Log(),
				Audit:          indexer.LogAudit{Logger: g.Log()},
			}
			if outDir != "" {
				dir, err := prepareIndexerOutDir(outDir)
				if err != nil {
					return err
				}
				opts.OutputDir = dir
			}
			// Installing builds or downloads each indexer, then every one
			// runs over its project: minutes either way, so a terminal sees
			// what is under way and for how long.
			if !g.Quiet && !g.JSON {
				ui := NewUI(cmd.OutOrStdout())
				progress := newCompilerProgress(ui)
				defer progress.stop()
				opts.OnInstall = func(step indexer.Step) func() {
					return whileRunning(ui, "Installing "+step.Pin.Ref())
				}
				opts.OnStepStart = func(step indexer.Step, _, total int) { progress.started(step, total) }
				opts.OnStepDone = func(step indexer.Step, _, total int, d time.Duration, err error) {
					progress.finished(step, total, d, err)
				}
			}
			results, err := indexer.Execute(ctx, plan, opts)
			if err != nil {
				return err
			}
			// An install that failed is a failed `indexers install`, whatever
			// accuracy.mode lets a run carry on without.
			failed := installFailure(nodeErr, results.Skipped)
			if failed == nil {
				failed = planInstallFailure(plan)
			}

			if g.JSON {
				// One document on stdout: the failure goes into it, and its
				// reason to stderr, rather than a second error object.
				if jerr := emitJSON(cmd.OutOrStdout(), newIndexersInstallJSON(results, failed)); jerr != nil {
					return jerr
				}
				if failed != nil {
					errorLine(cmd.ErrOrStderr(), failed.Error())
					return &ExitCodeError{Code: 1, Silent: true, Err: failed}
				}
				return nil
			}
			out := cmd.OutOrStdout()
			for _, e := range results.Indexes {
				// Zero bytes with a clean exit is a real failure mode for these
				// tools, so report the size rather than just the path: a 0 B
				// index that looks successful is worse than an error.
				fmt.Fprintf(out, "  %-16s %s (%s)\n", e.Indexer, e.IndexPath, humanBytes(e.Bytes))
			}
			seenSkip := map[string]bool{}
			for _, s := range results.Skipped {
				// The same reason on many projects is said once.
				k := string(s.Indexer) + "\x00" + s.Reason
				if seenSkip[k] {
					continue
				}
				seenSkip[k] = true
				same := 0
				for _, o := range results.Skipped {
					if o.Indexer == s.Indexer && o.Reason == s.Reason {
						same++
					}
				}
				reason := s.Reason
				if s.NotInstalled && s.Err != nil && !strings.Contains(reason, s.Err.Error()) {
					reason += ": " + s.Err.Error()
				}
				if same > 1 {
					fmt.Fprintf(out, "  %-16s skipped on %d projects: %s\n", s.Indexer, same, reason)
				} else {
					fmt.Fprintf(out, "  %-16s skipped: %s\n", s.Indexer, reason)
				}
				// The indexer's own words. Without them "indexer failed" is a
				// dead end: the cause is usually a build detail only the tool
				// saw, and it usually names its own fix.
				for _, line := range strings.Split(strings.TrimSpace(s.Diagnostic), "\n") {
					if line != "" {
						fmt.Fprintf(out, "  %-16s   %s\n", "", line)
					}
				}
			}
			return failed
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "install without prompting (still verifies digests)")
	// Named for what it costs, not for what it unlocks. The blocked-step
	// message points here; before this flag existed it named an opt-in with no
	// CLI surface at all, so the only way past the Java gate was to edit config
	// — which is why Java shipped unmeasured.
	cmd.Flags().BoolVar(&allowBuild, "allow-repo-build", false,
		"permit indexers that execute code the repository chooses (Java build, C/C++ compile_commands.json, Rust cargo); it executes code from the repo")
	cmd.Flags().BoolVar(&managedNode, "managed-node", false,
		"let GraphLume download its own pinned, SHA-256-checked Node.js when none is installed (kept off your PATH; remembered in your user config)")
	cmd.Flags().BoolVar(&askAgain, "ask-again", false,
		"forget the setup offers you declined during init, so init asks again; installs nothing")
	cmd.Flags().StringVar(&from, "from", "",
		"install from a bundle written by \"graphlume indexers bundle\", for a machine with no network; every file is still checked against this binary's pins")
	cmd.Flags().StringVar(&outDir, "out-dir", "",
		"write .scip files here (created if absent, must be empty) instead of a temporary directory")
	return cmd
}

// installFailure is the error `indexers install` exits with when the Node it
// was asked for, or an indexer, could not be installed; nil otherwise.
func installFailure(nodeErr error, skipped []indexer.Skip) error {
	if nodeErr != nil {
		return nodeErr
	}
	for _, s := range skipped {
		if s.NotInstalled {
			if s.Err != nil {
				return fmt.Errorf("%s: %s: %w", s.Indexer, s.Reason, s.Err)
			}
			return fmt.Errorf("%s: %s", s.Indexer, s.Reason)
		}
	}
	return nil
}

// planInstallFailure is the error `indexers install` exits with when the plan
// itself rules an install out: the configuration refuses to install an
// absent indexer (provision never, a restriction, GRAPHLUME_OFFLINE), or the
// Node.js the TypeScript and Python indexers need is missing or too old. Nil
// when every step the plan needs installed could be.
func planInstallFailure(plan indexer.Plan) error {
	for _, s := range plan.Steps {
		if s.ProvisionRefused {
			return fmt.Errorf("%s was not installed: %s", s.Indexer, s.Reason)
		}
	}
	for _, s := range plan.Steps {
		for _, t := range s.MissingTools {
			if t == indexer.ToolNode {
				return fmt.Errorf("%s was not installed: %s", s.Indexer, s.Reason)
			}
		}
	}
	return nil
}

// statusCell colours an indexer status at a terminal: ready or built in
// green, blocked red, anything that still needs something yellow. Every
// cell, the heading's too, gets codes of the same length, so the tabwriter,
// which counts them as text, still lines the columns up.
func statusCell(color bool, status string) string {
	if !color {
		return status
	}
	code := ansiYellow
	switch {
	case status == "STATUS":
		code = escMark + "[39m" // default colour, same length
	case strings.HasPrefix(status, "ready") && !strings.Contains(status, "degraded"), status == "built in":
		code = ansiGreen
	case strings.HasPrefix(status, "blocked"):
		code = ansiRed
	}
	return code + status + ansiReset
}

func newIndexersFixCmd(g *Global) *cobra.Command {
	var safe, yes bool
	cmd := &cobra.Command{
		Use:         "fix",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "List what would make every detected language's indexer ready; --safe applies the safe part",
		Long: `Lists a remedy for every indexer that is not ready.

--safe applies only remedies on a fixed allowlist: installing a pinned,
checksum-verified indexer that runs nothing of the repository (scip-typescript,
scip-python, a standalone release, the managed Node when managed_node is on),
moving a verified 1.0 install into the toolchains directory, removing
interrupted installs, and removing files an interrupted compiler pass left in
the repository. Everything else (a JDK, Docker images, rustup components, a
repository's own npm install or build) is printed for you to run.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			out := cmd.OutOrStdout()
			plan, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
			if err != nil {
				return fmt.Errorf("plan indexers: %w", err)
			}
			fixes := indexer.FixesFor(plan)
			staged, _ := pipeline.SweepStaged(cfg.RepoRoot, false)
			if !safe {
				for _, f := range fixes {
					mark := "print"
					if f.Safe {
						mark = "safe "
					}
					fmt.Fprintf(out, "%s  %s\n", mark, f.What)
				}
				if staged.Staged > 0 {
					fmt.Fprintf(out, "safe   remove %d file(s) an interrupted compiler pass left\n", staged.Staged)
				}
				if len(fixes) == 0 && staged.Staged == 0 {
					fmt.Fprintln(out, "Nothing to fix.")
					return nil
				}
				fmt.Fprintln(out, "\nRun `graphlume indexers fix --safe` to apply the lines marked safe.")
				return nil
			}
			if len(fixes) == 0 && staged.Staged == 0 {
				fmt.Fprintln(out, "Nothing to fix.")
				return nil
			}
			prov := plan.NewProvisioner(yes, indexer.LogAudit{Logger: g.Log()}, nil)
			prov.Log = g.Log()
			failed := 0
			for _, f := range fixes {
				if !f.Safe {
					fmt.Fprintf(out, "skipped (not safe): %s\n", f.What)
					continue
				}
				if err := prov.ApplySafe(ctx, f); err != nil {
					failed++
					fmt.Fprintf(out, "failed: %s: %v\n", f.What, err)
					continue
				}
				fmt.Fprintf(out, "done: %s\n", f.What)
			}
			if s, err := pipeline.SweepStaged(cfg.RepoRoot, true); err == nil && s.Removed > 0 {
				fmt.Fprintf(out, "done: removed %d staged file(s)\n", s.Removed)
			}
			if failed > 0 {
				return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("%d fix(es) failed", failed)}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&safe, "safe", false, "apply the safe fixes")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "consent to the installs --safe makes, as \"indexers install --yes\" does")
	return cmd
}

func newIndexersBundleCmd(g *Global) *cobra.Command {
	var out, platform string
	cmd := &cobra.Command{
		Use: "bundle",
		// Its output is one line of prose; --json is refused rather than
		// answered with text a script cannot parse.
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Write the pinned indexers for a platform into one file for an offline machine",
		Long: `Downloads every pinned, checksum-verified indexer file for a
platform (this one unless --platform names another): the npm closures of
scip-typescript and scip-python, standalone releases, and the managed Node,
into one .tar.gz with a manifest and a licence notice. Copy it
to the offline machine and run: graphlume indexers install --from <file>

Docker images are not bundled; use docker save for those.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out == "" {
				return errors.New("--out is required")
			}
			if platform == "" {
				platform = indexer.HostPlatform()
			}
			if err := indexer.ValidPackPlatform(platform); err != nil {
				return err
			}
			ctx := cmd.Context()
			cfg := g.Config()
			// A pack is the same whatever repository this runs in: only the
			// configuration's provisioning settings matter, so the working
			// directory is not walked for projects.
			prov := indexer.Plan{
				ProvisionPolicy: cfg.ProvisionPolicy, Restrictions: cfg.Restrictions,
				NPMInstall: cfg.IndexerNPMInstall, ManagedNode: cfg.IndexerManagedNode, Timeout: cfg.IndexerTimeout,
			}.NewProvisioner(false, indexer.LogAudit{Logger: g.Log()}, nil)
			prov.Log = g.Log()
			if err := prov.WriteBundle(ctx, out, platform); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s for %s. Copy it to the offline machine and run: graphlume indexers install --from %s\n", out, platform, out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "the .tar.gz to write (required; must not exist)")
	cmd.Flags().StringVar(&platform, "platform", "", "the platform to build the pack for, as os/arch: "+strings.Join(indexer.PackPlatforms, ", ")+" (default: this machine)")
	return cmd
}

func newIndexersStageCmd(g *Global) *cobra.Command {
	var from, into string
	cmd := &cobra.Command{
		Use: "stage",
		// Prose only, like bundle: --json is refused, not answered in text.
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Lay out a toolchain pack as a full edition's read-only toolchains folder",
		Long: `Installs a pack written by indexers bundle into a new folder, for the
platform the pack was built for, checking every file against this binary's
pins, and writes .graphlume-toolchains.json there with each file's size and
SHA-256. Ship the folder as share/graphlume/toolchains beside bin/graphlume:
that is the full edition. The release runs this; nothing reads the network.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if from == "" || into == "" {
				return errors.New("--from and --into are required")
			}
			cfg := g.Config()
			prov := indexer.Plan{ProvisionPolicy: config.ProvisionAuto, Restrictions: cfg.Restrictions, NPMInstall: cfg.IndexerNPMInstall}.
				NewProvisioner(true, indexer.LogAudit{Logger: g.Log()}, nil)
			prov.Log = g.Log()
			done, err := prov.StageToolchains(cmd.Context(), from, into)
			for _, d := range done {
				fmt.Fprintf(cmd.OutOrStdout(), "  staged %s\n", d)
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s with %s. Ship it as share/graphlume/toolchains beside bin/graphlume.\n", into, indexer.ShippedMarker)
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "the pack to stage (required)")
	cmd.Flags().StringVar(&into, "into", "", "the folder to create (required; must not exist)")
	return cmd
}

// askYesNo asks one yes/no question on out and reads the answer from in.
// Input that ends before an answer is a no, and Enter takes the default.
func askYesNo(in io.Reader, out io.Writer, question string, def bool) (bool, error) {
	NewUI(out).Prompt(question, def)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(out)
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return def, nil
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

func newIndexersUninstallCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use: "uninstall NAME",
		// A line of prose per removal; --json is refused rather than
		// answered with text a script cannot parse.
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Remove one installed indexer or toolchain",
		Long: `Removes every installed version of one indexer or toolchain that GraphLume
installed (for example scip-go, or node), from its own toolchain folder. NAME
is matched exactly: a tool found on PATH, the full edition's shipped
toolchains and every other indexer are left alone. Everything removed can be
fetched again, checked against its pin, by "graphlume indexers install".`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := indexer.Uninstall(args[0])
			w := cmd.OutOrStdout()
			if err != nil {
				// What was removed before a failure is gone: say so, then
				// fail. A name that is not an indexer is a usage mistake (2);
				// a folder that could not be read or removed is operational (3).
				for _, r := range res.Removed {
					fmt.Fprintf(w, donePrefix(w)+"Removed %s\n", r)
				}
				if errs.Is(err, errs.KindInvalid) {
					return exitUsage(err)
				}
				return exitOperational(err)
			}
			if len(res.Removed) == 0 {
				fmt.Fprintf(w, "%s is not installed; nothing to remove.\n", res.Name)
				return nil
			}
			for _, r := range res.Removed {
				fmt.Fprintf(w, donePrefix(w)+"Removed %s\n", r)
			}
			return nil
		},
	}
}
