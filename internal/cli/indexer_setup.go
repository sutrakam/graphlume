package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/indexer"
)

// The guided setup `graphlume init` runs before indexing: for each language no
// compiler can check yet, it says what is missing, what would be downloaded or
// run, where it comes from and roughly how big it is, and asks.
//
// Defaults follow cost. A small pinned, checksum-verified indexer defaults to
// yes. A toolchain (the .NET SDK, Node.js, a JDK, Maven, Gradle) and anything
// that runs the repository's own build default to no. Without a terminal
// nothing is asked and nothing is installed: the plan is printed, --yes
// accepts the default-yes offers only, and --allow-repo-build is what lets a
// repository build run. A toolchain is never installed without a typed yes.
//
// A declined offer is remembered in the user config
// (accuracy.indexers.declined). At a terminal the next run offers it again
// with no as the default, so Enter keeps it skipped and a typed yes forgets
// the no; without a terminal it is skipped until
// `graphlume indexers install --ask-again`. Nothing is ever written into the
// repository's configuration, and nothing here can stop the onboarding.

// setupRunner runs the commands an accepted offer names. The real one streams
// their output to the terminal: a toolchain install takes minutes, and a
// silent one looks hung.
type setupRunner interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, dir string, argv []string, out io.Writer) error
}

type execSetupRunner struct{}

func (execSetupRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (execSetupRunner) Run(ctx context.Context, dir string, argv []string, out io.Writer) error {
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	c := exec.CommandContext(ctx, bin, argv[1:]...) //nolint:gosec // argv comes from indexer.SetupItems' compile-time tables
	c.Dir = dir
	c.Stdout, c.Stderr = out, out
	c.Stdin = nil
	extra := setupEnvFrom(ctx)
	if filepath.Base(argv[0]) == "go" && os.Getenv("GOTOOLCHAIN") == "" && !hasEnvKey(extra, "GOTOOLCHAIN") {
		// The offer named the dependencies it downloads, not a Go toolchain.
		// Without this, a go.mod that asks for a newer Go makes the go command
		// fetch a whole toolchain, unannounced. A user who set GOTOOLCHAIN keeps
		// it, and an offer that named the Go it downloads sets it (extra).
		extra = append(extra, "GOTOOLCHAIN=local")
	}
	if len(extra) > 0 {
		c.Env = append(os.Environ(), extra...)
	}
	return c.Run()
}

type setupEnvKey struct{}

// withSetupEnv carries an offer's environment (indexer.SetupItem.Env) to the
// runner without widening the setupRunner interface.
func withSetupEnv(ctx context.Context, env []string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	return context.WithValue(ctx, setupEnvKey{}, env)
}

func setupEnvFrom(ctx context.Context) []string {
	env, _ := ctx.Value(setupEnvKey{}).([]string)
	return append([]string(nil), env...)
}

func hasEnvKey(env []string, key string) bool {
	for _, e := range env {
		if strings.HasPrefix(e, key+"=") {
			return true
		}
	}
	return false
}

// Seams for tests: whether a person is at the terminal, and what runs.
var (
	setupInteractive                    = isInteractiveTerminal
	newSetupRunner   func() setupRunner = func() setupRunner { return execSetupRunner{} }
	setupProvision                      = indexer.Provision
	setupGOOS                           = runtime.GOOS
)

// guidedSetup carries one run of the setup.
type guidedSetup struct {
	ctx         context.Context
	g           *Global
	cfg         config.Config
	out         io.Writer
	in          *bufio.Reader
	interactive bool
	yes         bool
	allowBuild  bool
	run         setupRunner
	declined    map[string]bool
	// again marks the offers declined in an earlier run that this run makes
	// again at the terminal, with no as the default.
	again      map[string]bool
	configPath string
	// present marks a toolchain offer as satisfied in this run, so the
	// indexer that depends on it is offered next.
	present map[string]bool
	// installed counts what this run installed or generated.
	installed int
}

// runGuidedSetup walks the user through the offers for this repository. It
// returns whether anything was installed or generated, so the caller knows
// the plan changed.
func runGuidedSetup(ctx context.Context, g *Global, in io.Reader, out io.Writer, yes, allowBuild bool) bool {
	cfg := g.Config()
	// The scan reads the whole tree and says nothing until it is done, which
	// on a large repository is long enough to look like a hang.
	stopScan := func() {}
	if colorSupported(out) {
		stopScan = busyOn(out, "Looking for the languages and the compiler indexers they can use")
	} else {
		_, _ = fmt.Fprintf(out, "\nLooking for the languages in %s and the compiler indexers they can use...\n", cfg.RepoRoot)
	}
	plan, err := indexer.NewPlanWith(ctx, cfg.RepoRoot, cfg, indexer.Options{AllowRepoBuild: allowBuild})
	stopScan()
	if err != nil {
		_, _ = fmt.Fprintf(out, "Could not plan compiler indexers (%v); indexing without them.\n", err)
		return false
	}
	run := newSetupRunner()
	home, _ := os.UserHomeDir()
	items := indexer.SetupItems(plan, indexer.SetupEnv{GOOS: setupGOOS, LookPath: run.LookPath, Home: home})
	if by := plan.DownloadsForbiddenBy(); by != "" {
		_, _ = fmt.Fprintf(out, "Downloads are forbidden (%s), so nothing that downloads an indexer, a toolchain or dependencies is offered.\n", by)
	} else if cfg.ProvisionPolicy == config.ProvisionNever && provisionWithheld(plan) {
		// The offers it withholds are left out of the list, so say why
		// rather than leave the languages graded with no reason.
		_, _ = fmt.Fprintf(out, "accuracy.indexers.provision is never in your user config, so no compiler indexer or Node.js is downloaded or installed; set it to prompt to be offered them.\n")
	}
	if len(items) == 0 {
		return false
	}
	s := &guidedSetup{
		ctx: ctx, g: g, cfg: cfg, out: out, in: bufio.NewReader(in),
		// Under --json the output is discarded: a question would be
		// invisible and its read would wait for ever, so nothing is asked.
		interactive: setupInteractive() && !g.JSON, yes: yes, allowBuild: allowBuild,
		run: run, declined: map[string]bool{}, again: map[string]bool{}, present: map[string]bool{},
	}
	s.configPath, _ = config.UserConfigPath()
	for _, k := range cfg.IndexerDeclined {
		s.declined[k] = true
	}
	s.walk(items)
	return s.installed > 0
}

// provisionWithheld reports whether the plan has an indexer that is not
// installed and that provisioning would have installed, or a step waiting on
// a Node.js the managed Node would have provided.
func provisionWithheld(plan indexer.Plan) bool {
	for _, st := range plan.Steps {
		if st.ProvisionRefused {
			return true
		}
		for _, t := range st.MissingTools {
			if t == indexer.ToolNode {
				return true
			}
		}
	}
	return false
}

func (s *guidedSetup) printf(format string, a ...any) { _, _ = fmt.Fprintf(s.out, format, a...) }

func (s *guidedSetup) walk(items []indexer.SetupItem) {
	s.printf("\nCompiler indexers prove most relationships in a language; without one, its answers are graded, not proven.\n")
	if s.interactive {
		s.printf("For each language below, GraphLume says what is missing and asks before it installs or runs anything.\n")
	} else {
		s.printf("No terminal to ask, so this is the plan only.")
		noDownloads := indexer.DownloadsForbiddenBy(s.cfg.Restrictions) != ""
		switch {
		case noDownloads && s.allowBuild:
			s.printf(" Nothing is downloaded; --allow-repo-build runs the C/C++ build steps.\n")
		case noDownloads:
			s.printf(" Nothing is downloaded or installed.\n")
		case s.yes && s.allowBuild:
			s.printf(" --yes installs the pinned indexers; --allow-repo-build runs the C/C++ build steps.\n")
		case s.yes:
			s.printf(" --yes installs the pinned indexers, whose default is yes; nothing else.\n")
		case s.allowBuild:
			s.printf(" --allow-repo-build runs the C/C++ build steps; nothing is installed.\n")
		default:
			s.printf(" Nothing is installed: re-run with --yes to install the pinned indexers, whose default is yes.\n")
		}
	}
	handled := s.bundle(items)
	for _, it := range items {
		if handled[it.Key] {
			continue
		}
		if it.After != "" && !s.present[it.After] {
			continue
		}
		if s.declined[it.Key] && s.interactive {
			// A person at the terminal gets the choice again; Enter keeps
			// the earlier no.
			s.again[it.Key] = true
			it.DefaultYes = false
			s.offer(it)
			continue
		}
		if s.declined[it.Key] {
			ui := NewUI(s.out)
			if ui.color {
				s.printf("\n")
				ui.ActionNotice("warn",
					fmt.Sprintf("%s: skipped %s", it.Language, firstWordLower(it.Missing)),
					"you declined it before",
					nil,
					"Re-ask & install", "graphlume indexers install --ask-again")
			} else {
				s.printf("\n%s: skipped %s; you declined it before (graphlume indexers install --ask-again asks again).\n",
					it.Language, firstWordLower(it.Missing))
			}
			continue
		}
		s.offer(it)
	}
	s.close()
}

func firstWordLower(s string) string {
	if i := strings.Index(s, ","); i > 0 {
		return s[:i]
	}
	return s
}

// describe prints what an offer is about.
func (s *guidedSetup) describe(it indexer.SetupItem) {
	if it.Kind == indexer.SetupFetch {
		s.printf("\n%s: dependencies needed for full type-checking (built-in go/types).\n", it.Language)
	} else {
		s.printf("\n%s: no compiler indexer can run yet.\n", it.Language)
	}
	row := func(k, v string) {
		if v != "" {
			s.printf("    %-9s %s\n", k+":", v)
		}
	}
	row("Missing", it.Missing)
	row("Download", it.Download)
	row("From", it.Source)
	row("Size", it.Size)
	if (it.Kind == indexer.SetupIndexer || it.Kind == indexer.SetupContainer || it.Kind == indexer.SetupBuildConsent) && it.Install != nil {
		row("Command", "installs "+it.Install.Ref+" into "+it.Install.Where())
	} else {
		row("Command", it.Manual)
	}
	for _, n := range it.Notes {
		s.printf("    %s\n", n)
	}
}

// decide returns whether to act on an offer.
func (s *guidedSetup) decide(it indexer.SetupItem) bool {
	if s.again[it.Key] {
		// An earlier no is overridden only by a typed yes, never by --yes or
		// --allow-repo-build.
		s.printf("    You declined this before; Enter keeps it skipped.\n")
		// The earlier no is forgotten by offer, once the yes has been
		// carried out: a failed install leaves the user config as it was.
		ok, _ := s.ask(it.Question, false)
		return ok
	}
	if s.yes && (it.Kind == indexer.SetupIndexer || it.Kind == indexer.SetupFetch || it.Kind == indexer.SetupContainer || it.Kind == indexer.SetupManagedNode) {
		return true
	}
	if s.allowBuild && it.Kind == indexer.SetupRepoBuild && len(it.Prereq) == 0 {
		return true
	}
	if s.allowBuild && it.Kind == indexer.SetupBuildConsent {
		return true
	}
	if s.interactive {
		if it.Kind == indexer.SetupBuildConsent {
			ans, answered := s.askConsent(it.Question)
			switch {
			case ans == consentCI:
				s.recordCIOnly(it)
				return false
			case ans == consentNo && answered:
				s.remember(it.Key)
			}
			return ans == consentYes
		}
		ok, answered := s.ask(it.Question, it.DefaultYes)
		if !ok && answered {
			s.remember(it.Key)
		}
		return ok
	}
	switch it.Kind {
	case indexer.SetupIndexer, indexer.SetupFetch, indexer.SetupContainer, indexer.SetupManagedNode:
		if s.yes {
			return true
		}
		s.printf("    Not run: no terminal to ask. --yes accepts it.\n")
	case indexer.SetupBuildConsent:
		s.printf("    Not run: running a repository's build needs a yes at a terminal, or --allow-repo-build.\n")
	case indexer.SetupRepoBuild:
		if s.allowBuild && len(it.Prereq) == 0 {
			return true
		}
		if s.allowBuild {
			s.printf("    Not run: its build helpers must be installed first, and a toolchain is never installed without a yes at a terminal.\n")
		} else {
			s.printf("    Not run: a repository build needs a yes at a terminal, or --allow-repo-build.\n")
		}
	default:
		s.printf("    Not installed: a toolchain is installed only after a yes at a terminal. To do it yourself: %s\n", it.Manual)
	}
	return false
}

// ask prints the question and reads one answer. answered is false when input
// ended before an answer, which is not remembered as a decline.
func (s *guidedSetup) ask(q string, def bool) (yes bool, answered bool) {
	ui := NewUI(s.out)
	for {
		ui.Prompt(q, def)
		line, err := s.readLine()
		if s.ctx.Err() != nil {
			// Ctrl-C at the question: stop here, install nothing more.
			s.printf("\n  Stopped. Nothing else was installed.\n")
			s.interactive = false
			return false, false
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if err != nil && ans == "" {
			s.printf("\n")
			s.interactive = false
			return false, false
		}
		switch ans {
		case "":
			return def, true
		case "y", "yes":
			return true, true
		case "n", "no":
			return false, true
		}
		s.printf("  Please answer y or n.\n")
	}
}

type consentAnswer int

const (
	consentNo consentAnswer = iota
	consentYes
	consentCI
)

// askConsent is ask with a third answer: c, build this only in CI.
func (s *guidedSetup) askConsent(q string) (consentAnswer, bool) {
	for {
		s.printf("  ? %s [y/N/c] ", q)
		line, err := s.readLine()
		if s.ctx.Err() != nil {
			s.printf("\n  Stopped. Nothing else was installed.\n")
			s.interactive = false
			return consentNo, false
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if err != nil && ans == "" {
			s.printf("\n")
			s.interactive = false
			return consentNo, false
		}
		switch ans {
		case "", "n", "no":
			return consentNo, true
		case "y", "yes":
			return consentYes, true
		case "c", "ci":
			return consentCI, true
		}
		s.printf("  Please answer y, n or c (build it in CI only).\n")
	}
}

// ciSnippet is the workflow that builds and uploads the compiler index.
const ciSnippet = `    - uses: sutrakam/graphlume@v1
      with:
        upload-scip: true`

// recordCIOnly remembers a "CI only" answer and says how to get the proof.
func (s *guidedSetup) recordCIOnly(it indexer.SetupItem) {
	if it.Install == nil {
		return
	}
	lang := string(it.Install.Language)
	if s.configPath != "" {
		if err := config.RecordCIProved(s.configPath, s.cfg.RepoRoot, lang); err != nil {
			s.printf("    Could not record the answer in %s: %v\n", s.configPath, err)
		}
	}
	rb := config.RepoBuild{Path: s.cfg.RepoRoot, Languages: []string{lang}}
	s.cfg.IndexerCIProved = append(s.cfg.IndexerCIProved, rb)
	s.g.cfg.IndexerCIProved = append(s.g.cfg.IndexerCIProved, rb)
	s.printf("    %s is never built on this machine. Add this to a workflow that runs on push:\n\n%s\n\n", it.Language, ciSnippet)
	s.printf("    Then run graphlume scip pull to import the compiler index CI built.\n")
}

// readLine reads one answer, or gives up when the context is cancelled: the
// terminal read itself cannot be interrupted, so it runs on its own goroutine.
func (s *guidedSetup) readLine() (string, error) {
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := s.in.ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case a := <-got:
		return a.line, a.err
	case <-s.ctx.Done():
		return "", s.ctx.Err()
	}
}

// forget drops an earlier no the person has just answered yes to.
func (s *guidedSetup) forget(key string) {
	delete(s.declined, key)
	if s.configPath == "" {
		return
	}
	if err := config.ForgetDeclinedKey(s.configPath, key); err != nil {
		s.printf("    (could not forget the earlier no in %s: %v)\n", s.configPath, err)
	}
}

func (s *guidedSetup) remember(key string) {
	s.declined[key] = true
	if s.configPath == "" {
		return
	}
	if err := config.RememberDeclined(s.configPath, key); err != nil {
		s.printf("    (could not remember this answer in %s: %v)\n", s.configPath, err)
		return
	}
	ui := NewUI(s.out)
	if ui.color {
		s.printf("    %sRemembered in %s%s\n", ansiDim, s.configPath, ansiReset)
		ui.ActionHint("To re-prompt", "graphlume indexers install --ask-again")
	} else {
		s.printf("    Remembered in %s; graphlume indexers install --ask-again asks again.\n", s.configPath)
	}
}

// offer describes one item, asks or applies the non-interactive rule, and
// carries it out. A failure is reported and the walk goes on.
func (s *guidedSetup) offer(it indexer.SetupItem) {
	s.describe(it)
	if it.Question == "" {
		// Nothing GraphLume can run: the description is the advice.
		return
	}
	if why := s.refusal(it); why != "" {
		s.printf("    Not run: %s.\n", why)
		return
	}
	if (it.Kind == indexer.SetupToolchain || it.Kind == indexer.SetupUserIndexer) && len(it.Commands) == 0 {
		s.printf("    GraphLume cannot install this here. To install it yourself: %s\n", it.Manual)
		return
	}
	if !s.decide(it) {
		return
	}
	if err := s.carryOut(it); err != nil {
		s.printf("    Failed: %v\n", err)
		if it.Manual != "" && it.Kind != indexer.SetupIndexer {
			s.printf("    To do it yourself: %s\n", it.Manual)
		}
		s.printf("    %s is indexed without the compiler: graded edges only.\n", it.Language)
		return
	}
	if s.again[it.Key] {
		s.forget(it.Key)
	}
	s.installed++
}

// refusal says why the restrictions forbid carrying out an offer (brew,
// rustup, go mod download, an indexer install or a repository build), or is
// empty when they do not. It is checked here, before the person is asked or
// anything runs, rather than left to the offer list alone.
func (s *guidedSetup) refusal(it indexer.SetupItem) string {
	if it.Downloads() {
		if by := indexer.DownloadsForbiddenBy(s.cfg.Restrictions); by != "" {
			return "downloads are forbidden (" + by + ")"
		}
	}
	if it.RunsRepoBuild() && s.cfg.Restrictions.RepoBuildForbidden() {
		return "repository builds are forbidden (" + s.cfg.Restrictions.RepoBuildForbiddenBy + ")"
	}
	return ""
}

func (s *guidedSetup) carryOut(it indexer.SetupItem) error {
	switch it.Kind {
	case indexer.SetupContainer:
		if it.Install == nil {
			return fmt.Errorf("GraphLume cannot do this here; %s", it.Manual)
		}
		lang := string(it.Install.Language)
		if s.configPath == "" {
			return fmt.Errorf("no user config to record this in; %s", it.Manual)
		}
		// The image is pulled first and the answer recorded only after: a
		// failed pull leaves the user config as it was. provision reads the
		// containers from s.cfg, so the language is added there for it.
		prev := s.cfg.IndexerContainers
		s.cfg.IndexerContainers = append(append([]string(nil), prev...), lang)
		if err := s.provision(it); err != nil {
			s.cfg.IndexerContainers = prev
			return err
		}
		if err := config.AddContainerLanguage(s.configPath, lang); err != nil {
			s.cfg.IndexerContainers = prev
			return fmt.Errorf("record %s in %s: %w", lang, s.configPath, err)
		}
		// This run's resolve reads the configuration already loaded.
		s.g.cfg.IndexerContainers = append(s.g.cfg.IndexerContainers, lang)
		s.printf("    %s runs in a container from now on (accuracy.indexers.containers in %s).\n", it.Language, s.configPath)
		// The question that follows it (the build consent) can be asked now.
		s.present[it.Key] = true
		return nil
	case indexer.SetupIndexer:
		return s.provision(it)
	case indexer.SetupManagedNode:
		// The answer to this offer is the consent; the configured provision
		// policy still applies (never refuses), and managed_node is recorded
		// only once the Node is installed.
		ui := NewUI(s.out)
		stop := whileRunning(ui, "  Downloading Node.js "+indexer.ManagedNodeVersion)
		prov := indexer.Plan{ManagedNode: true, ProvisionPolicy: s.cfg.ProvisionPolicy, Restrictions: s.cfg.Restrictions, Timeout: s.cfg.IndexerTimeout}.
			NewProvisioner(true, indexer.LogAudit{Logger: s.g.Log()}, nil)
		prov.Log = s.g.Log()
		_, err := prov.EnsureManagedNode(s.ctx)
		stop()
		if err != nil {
			return err
		}
		if s.configPath == "" {
			s.printf("    No user config to record accuracy.indexers.managed_node in; this run uses the Node all the same.\n")
		} else if err := config.EnableManagedNode(s.configPath); err != nil {
			s.printf("    Could not record accuracy.indexers.managed_node in %s: %v\n", s.configPath, err)
		}
		s.cfg.IndexerManagedNode = true
		s.g.cfg.IndexerManagedNode = true
		s.present[it.Key] = true
		s.printf("    Done. Node.js %s is kept by GraphLume and not added to your PATH.\n", indexer.ManagedNodeVersion)
		return nil
	case indexer.SetupBuildConsent:
		if it.Install == nil {
			return fmt.Errorf("nothing to install; %s", it.Manual)
		}
		lang := string(it.Install.Language)
		if s.configPath == "" {
			return fmt.Errorf("no user config to record this in; %s", it.Manual)
		}
		// Installed first, recorded after: a failed install leaves the user
		// config as it was, and the next run asks again.
		if err := s.provision(it); err != nil {
			return err
		}
		if err := config.AllowRepoBuild(s.configPath, s.cfg.RepoRoot, lang); err != nil {
			return fmt.Errorf("record the answer in %s: %w", s.configPath, err)
		}
		rb := config.NewRepoBuild(s.cfg.RepoRoot, lang)
		s.cfg.IndexerRepoBuilds = append(s.cfg.IndexerRepoBuilds, rb)
		s.g.cfg.IndexerRepoBuilds = append(s.g.cfg.IndexerRepoBuilds, rb)
		s.printf("    Remembered for this repository in %s.\n", s.configPath)
		return nil
	case indexer.SetupToolchain, indexer.SetupUserIndexer, indexer.SetupFetch:
		if len(it.Commands) == 0 {
			return fmt.Errorf("GraphLume cannot install this here; %s", it.Manual)
		}
		if it.PathAdd != "" {
			// Before the commands, not after: a tool a command installs into
			// a directory that is not on PATH (Homebrew's rustup) has to be
			// found by the command that follows it.
			_ = os.Setenv("PATH", it.PathAdd+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		dirs := []string{it.Dir}
		if len(it.Dirs) > 0 {
			dirs = it.Dirs
		}
		if len(it.Env) > 0 {
			prev := s.ctx
			s.ctx = withSetupEnv(s.ctx, it.Env)
			defer func() { s.ctx = prev }()
		}
		if len(dirs) == 1 {
			if err := s.runAll(dirs[0], it.Commands); err != nil {
				return err
			}
		} else if err := s.runEach(dirs, it.Commands); err != nil {
			return err
		}
		s.present[it.Key] = true
		s.printf("    Done.\n")
		return nil
	case indexer.SetupRepoBuild:
		if err := s.runAll(it.Dir, it.Prereq); err != nil {
			return err
		}
		if err := s.runAll(it.Dir, it.Commands); err != nil {
			return err
		}
		if it.CopyFrom != "" {
			if err := copyFile(it.CopyFrom, it.CopyTo); err != nil {
				return err
			}
		}
		target := it.CopyTo
		if target == "" {
			target = filepath.Join(it.Dir, "compile_commands.json")
		}
		if _, err := os.Stat(target); err != nil {
			return fmt.Errorf("the build finished but wrote no %s", target)
		}
		s.printf("    Wrote %s.\n", target)
		return nil
	}
	return fmt.Errorf("unknown offer kind %q", it.Kind)
}

func (s *guidedSetup) runAll(dir string, cmds [][]string) error {
	for _, argv := range cmds {
		s.printf("    $ %s\n", strings.Join(argv, " "))
		if err := s.run.Run(s.ctx, dir, argv, s.out); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
		}
	}
	return nil
}

// heartbeat prints "<what>, <n>s" every heartbeatEvery until the returned
// function is called, so a long step never runs silent.
func (s *guidedSetup) heartbeat(what string) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	began := time.Now()
	ticks, stopTicker := heartbeatTicker(heartbeatEvery)
	go func() {
		defer close(finished)
		defer stopTicker()
		for {
			select {
			case <-done:
				return
			case <-ticks:
				s.printf("    %s, %ds\n", what, int(time.Since(began).Seconds()))
			}
		}
	}()
	return func() { close(done); <-finished }
}

// heartbeatEvery is how often a long setup step says it is still running, and
// heartbeatTicker makes the ticks; tests replace it to tick on demand.
var (
	heartbeatEvery  = 15 * time.Second
	heartbeatTicker = func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	}
)

// runEach runs the same commands in several directories. The command is
// printed once; after it, one progress line names the directory being worked
// on: rewritten in place on a terminal, one line per directory otherwise, so
// a log still says which directory a failure came from.
func (s *guidedSetup) runEach(dirs []string, cmds [][]string) error {
	names := make([]string, 0, len(cmds))
	for _, argv := range cmds {
		names = append(names, strings.Join(argv, " "))
	}
	s.printf("    $ %s  (in each of %d directories)\n", strings.Join(names, " && "), len(dirs))
	live := colorSupported(s.out)
	var failed []string
	var firstErr error
	for i, d := range dirs {
		rel, err := filepath.Rel(s.cfg.RepoRoot, d)
		if err != nil || rel == "" {
			rel = d
		}
		if live {
			s.printf(crMark+escMark+"[K    [%d/%d] %s", i+1, len(dirs), filepath.ToSlash(rel))
		} else {
			s.printf("    [%d/%d] %s\n", i+1, len(dirs), filepath.ToSlash(rel))
		}
		for _, argv := range cmds {
			var said strings.Builder
			if err := s.run.Run(s.ctx, d, argv, &said); err != nil {
				failed = append(failed, filepath.ToSlash(rel))
				if firstErr == nil {
					last := strings.TrimSpace(said.String())
					if i := strings.LastIndexByte(last, '\n'); i >= 0 {
						last = last[i+1:]
					}
					firstErr = fmt.Errorf("%s in %s: %w: %s", strings.Join(argv, " "), filepath.ToSlash(rel), err, last)
				}
				break
			}
		}
		if err := s.ctx.Err(); err != nil {
			if live {
				s.printf("\n")
			}
			return err
		}
	}
	if live {
		s.printf("%s", crMark+escMark+"[K")
	}
	if len(failed) == 0 {
		return nil
	}
	// When every directory failed, the caller reports that one failure; when
	// only some did, the rest still gained full type-checking, so say which.
	if len(failed) == len(dirs) {
		return firstErr
	}
	s.printf("    %d of %d directories could not be prepared; they stay graded rather than proven. First failure: %v\n",
		len(failed), len(dirs), firstErr)
	return nil
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from) //nolint:gosec // a build tree GraphLume chose, under .graphlume
	if err != nil {
		return fmt.Errorf("read %s: %w", from, err)
	}
	// Replaced atomically: an interrupted copy never leaves a half-written
	// file in the project directory.
	if err := writeFileAtomic(to, b); err != nil {
		return fmt.Errorf("write %s: %w", to, err)
	}
	return nil
}

// close prints the one line that says what stays graded.
func (s *guidedSetup) close() {
	plan, err := indexer.NewPlanWith(s.ctx, s.cfg.RepoRoot, s.cfg, indexer.Options{AllowRepoBuild: s.allowBuild})
	if err != nil {
		return
	}
	graded := indexer.GradedLanguages(plan)
	if len(graded) == 0 {
		ui := NewUI(s.out)
		if ui.color {
			// Installed is what is known here; whether each one succeeds is
			// known only once resolve has run it, and saying "ready" read as
			// a promise when scip-java then failed on the build.
			s.printf("\n")
			ui.Success("Every detected language has its compiler indexer installed; resolve runs them and reports any that fail.")
			ui.ActionHint("Inspect indexers", "graphlume indexers list")
		} else {
			s.printf("\nEvery detected language has its compiler indexer installed; resolve runs them and reports any that fail. graphlume indexers list shows this again.\n")
		}
		return
	}
	ui := NewUI(s.out)
	if ui.color {
		s.printf("\n")
		langs := joinAnd(graded)
		names, repoBuild := gradedIndexers(plan)
		needs := "a compiler indexer"
		if len(names) > 0 {
			needs = joinAnd(names)
		}
		branches := []string{
			"Needs:            " + needs,
			"Check status:     graphlume indexers list",
		}
		if repoBuild {
			branches = append(branches, "Run proof:        graphlume resolve --allow-repo-build")
		}
		ui.ActionNotice("warn",
			fmt.Sprintf("%s %s graded, not proven", langs, plural(len(graded), "stays", "stay")),
			fmt.Sprintf("until a compiler indexer runs for %s", plural(len(graded), "it", "them")),
			branches,
			"Install indexer", "graphlume indexers install")
		return
	}
	s.printf("\n%s %s graded, not proven, until a compiler indexer runs for %s. graphlume indexers list shows this again.\n",
		joinAnd(graded), plural(len(graded), "stays", "stay"), plural(len(graded), "it", "them"))
}

// gradedIndexers names the indexers the graded steps are waiting on, and says
// whether any of them waits only on --allow-repo-build: the warning must not
// name scip-java for a Python repository, nor offer a build opt-in that
// changes nothing for it.
func gradedIndexers(plan indexer.Plan) (names []string, repoBuild bool) {
	proven := map[indexer.Language]bool{}
	for _, st := range plan.Steps {
		if !st.Blocked && !st.NeedsProvision {
			proven[st.Project.Language] = true
		}
	}
	seen := map[string]bool{}
	for _, st := range plan.Steps {
		if st.Project.Language == indexer.LangGo || proven[st.Project.Language] || (!st.Blocked && !st.NeedsProvision) {
			continue
		}
		if n := string(st.Indexer); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
		if st.NeedsBuildConsent || strings.Contains(st.Reason, "--allow-repo-build") {
			repoBuild = true
		}
	}
	sort.Strings(names)
	return names, repoBuild
}

func joinAnd(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// setupHints is the short form for an init that does not run the guided setup
// (no terminal, and neither --indexers nor --all): one line per offer.
func setupHints(ctx context.Context, g *Global, out io.Writer) {
	cfg := g.Config()
	plan, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
	if err != nil {
		return
	}
	run := newSetupRunner()
	home, _ := os.UserHomeDir()
	items := indexer.SetupItems(plan, indexer.SetupEnv{GOOS: setupGOOS, LookPath: run.LookPath, Home: home})
	var lines []string
	for _, it := range items {
		if it.After != "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("  • %s: %s", it.Language, it.Missing))
	}
	if len(lines) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "\nCompiler indexers would prove most relationships for these languages:")
	_, _ = fmt.Fprintln(out, strings.Join(lines, "\n"))
	_, _ = fmt.Fprintln(out, "Run 'graphlume init --indexers' in a terminal to be walked through them, or see 'graphlume indexers list'.")
}

// provision installs an offer's pinned indexer, saying so first and every
// heartbeatEvery while it runs: a download can take a minute, and silence
// that long reads as a hang.
func (s *guidedSetup) provision(it indexer.SetupItem) error {
	plan := indexer.Plan{
		ProvisionPolicy: s.cfg.ProvisionPolicy, Runner: s.cfg.IndexerRunner, Timeout: s.cfg.IndexerTimeout,
		Restrictions: s.cfg.Restrictions,
	}
	for _, l := range s.cfg.IndexerContainers {
		if plan.Containers == nil {
			plan.Containers = map[indexer.Language]bool{}
		}
		plan.Containers[indexer.Language(l)] = true
	}
	if plan.ProvisionPolicy == config.ProvisionNever {
		return errors.New("accuracy.indexers.provision is never in your user config")
	}
	if plan.ProvisionPolicy == "" {
		plan.ProvisionPolicy = config.ProvisionPrompt
	}
	if plan.Runner == "" {
		plan.Runner = indexer.RunnerNative
	}
	// At a terminal: one live line, spinner and elapsed time, replaced by
	// the result. Elsewhere: the start, a line every heartbeatEvery, the end.
	ui := NewUI(s.out)
	var stop func()
	began := time.Now()
	if ui.color {
		live := "Installing " + it.Install.Ref + sizeNote(it.Size)
		if it.Install.Pin.Channel == indexer.ChannelDocker {
			live = "Downloading the " + string(it.Install.Indexer) + " image (" + it.Size + ")"
		}
		stop = whileRunning(ui, "  "+live)
	} else {
		s.printf("    Installing %s%s...\n", it.Install.Ref, sizeNote(it.Size))
		what := "still installing " + string(it.Install.Indexer)
		if it.Install.Pin.Channel == indexer.ChannelDocker {
			// docker pull is run quietly and says nothing for minutes; the size
			// is what tells a person how long to expect.
			what = "still downloading the " + string(it.Install.Indexer) + " image (" + it.Size + ")"
		}
		stop = s.heartbeat(what)
	}
	done, failed := setupProvision(s.ctx, plan, []indexer.Install{*it.Install}, indexer.Options{
		AssumeYes: true, Logger: s.g.Log(), Audit: indexer.LogAudit{Logger: s.g.Log()},
	})
	stop()
	if len(failed) > 0 {
		return fmt.Errorf("could not install %s: %w", failed[0].Install.Indexer, failed[0].Err)
	}
	for _, d := range done {
		if ui.color {
			s.printf("    %s Installed %s %s %s\n", successMark(s.out), d.Indexer, d.Version,
				dimText("("+roundForPeople(time.Since(began)).Round(time.Second).String()+")"))
			continue
		}
		s.printf("    Installed %s %s.\n", d.Indexer, d.Version)
	}
	return nil
}

// sizeNote is " (<size>)", or nothing when the size is not recorded.
func sizeNote(size string) string {
	if size == "" {
		return ""
	}
	return " (" + size + ")"
}
