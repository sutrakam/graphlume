package cli

import (
	"io"
	"sync"
	"time"

	"github.com/spf13/cobra"
)

// activityDelay is how long a command may run before it shows it is working.
// A command that answers faster prints its answer and nothing else.
const activityDelay = 600 * time.Millisecond

// noActivity names the commands that must not get a spinner: those that
// draw their own progress, ask questions, read standard input, serve or
// follow something for as long as they live, or answer in microseconds.
var noActivity = map[string]bool{
	"init": true, "setup": true, "index": true, "resolve": true, "status": true,
	"enrich": true, "upkeep": true, "auto-index": true, "clean": true, "uninstall": true,
	"install": true, "semantic": true, "indexers": true,
	"serve": true, "watch": true, "service": true, "ui": true, "hook": true, "statusline": true,
	"prompt": true, "tool": true, "logs": true, "ps": true,
	"minimize-diff": true, "trace-lookup": true, "stats": true,
	"version": true, "help": true, "completion": true, "agent": true,
	"upgrade": true,
}

// activityMessages is what a waiting command says, in the words of its own
// work. The line cycles every couple of seconds, so a long wait still moves.
var activityMessages = map[string][]string{
	"callers":         {"Following call edges into the symbol...", "Ranking callers by how sure the index is..."},
	"callees":         {"Following call edges out of the symbol...", "Ranking callees by how sure the index is..."},
	"references":      {"Collecting every place the symbol is used...", "Grouping references by file..."},
	"explore":         {"Looking up the definition...", "Gathering callers, callees and routes..."},
	"context":         {"Finding the code this task touches...", "Fitting the answer to the token budget..."},
	"symbol":          {"Looking the name up in the index..."},
	"search":          {"Searching the indexed files...", "Ranking the matches..."},
	"impact":          {"Reading the commits in the range...", "Tracing what the changed code reaches..."},
	"pr-impact":       {"Reading the diff...", "Tracing the blast radius of each change..."},
	"dead-code":       {"Listing definitions nothing references...", "Ruling out entry points and exported API..."},
	"deprecated":      {"Finding definitions marked deprecated...", "Collecting the callers that remain..."},
	"hotspots":        {"Reading Git history...", "Ranking files by churn against size..."},
	"bus-factor":      {"Reading Git history...", "Counting who holds the context..."},
	"owners":          {"Reading Git history...", "Finding who knows this code..."},
	"communities":     {"Reading the reference graph...", "Grouping files that refer to each other..."},
	"doctor":          {"Checking the environment...", "Verifying the index's integrity...", "Looking for stale or missing data..."},
	"blindspots":      {"Looking for unresolved calls...", "Checking which entry points have no tests...", "Finding files the index could not read..."},
	"bundle":          {"Collecting index health and configuration...", "Removing paths and secrets from the report..."},
	"export":          {"Reading the code graph...", "Writing the interchange file..."},
	"pack":            {"Walking the repository...", "Screening files for secrets...", "Building the prompt pack..."},
	"docs-check":      {"Reading the index...", "Checking the documents against it..."},
	"docs":            {"Reading the index...", "Writing the architecture documents..."},
	"sbom":            {"Reading declared dependencies...", "Writing the CycloneDX document..."},
	"vulns":           {"Reading declared dependencies...", "Matching them against the advisories..."},
	"deps":            {"Reading dependency manifests...", "Checking which ones the code imports..."},
	"db":              {"Finding database access in the code...", "Matching queries to tables..."},
	"api":             {"Finding HTTP routes...", "Matching handlers to their code..."},
	"events":          {"Finding producers and consumers...", "Mapping topics across brokers..."},
	"infra":           {"Reading deployment files...", "Collecting services, ports and settings..."},
	"config":          {"Finding configuration keys...", "Matching them to the code that reads them..."},
	"arch":            {"Reading the declared architecture...", "Checking the code's dependencies against it..."},
	"diff":            {"Opening the two indexed runs...", "Comparing their facts..."},
	"compare":         {"Opening the two commit indexes...", "Comparing their facts..."},
	"coverage":        {"Reading the coverage report...", "Matching it to indexed files..."},
	"accuracy":        {"Reading the compiler index...", "Measuring precision and recall..."},
	"bench":           {"Running the retrieval cases...", "Scoring what each one found..."},
	"trace":           {"Reading the trace export...", "Matching spans to the code..."},
	"path":            {"Searching the graph...", "Finding the shortest chain of calls..."},
	"tests":           {"Finding the symbol's callers...", "Selecting the tests that reach it..."},
	"tour":            {"Finding entry points...", "Ordering the code by what calls what..."},
	"scope":           {"Finding the entry files...", "Choosing the tests to run..."},
	"handoff":         {"Collecting the session's changes...", "Fitting the capsule to its budget..."},
	"plan-change":     {"Finding every affected caller...", "Planning the steps and test gates..."},
	"partition":       {"Reading the symbols the task changes...", "Splitting them into independent groups..."},
	"compile":         {"Reading the request...", "Writing the task contract..."},
	"verify":          {"Checking the change against the index...", "Checking it against the task contract..."},
	"guard":           {"Parsing the changed code...", "Running the anti-slop checks..."},
	"rename":          {"Finding every site that names the symbol...", "Keeping only the sites GraphLume can defend..."},
	"move":            {"Finding the declaration...", "Planning the edit..."},
	"mentions":        {"Searching the documents...", "Matching names to symbols..."},
	"implementations": {"Finding types that implement or extend it...", "Resolving the hierarchy..."},
	"outline":         {"Parsing the file...", "Removing bodies, keeping signatures..."},
	"query":           {"Running the query against the index..."},
	"languages":       {"Checking each language's parser and indexers..."},
	"snapshot":        {"Checking the index...", "Packing it into one verified file..."},
	"migrate":         {"Reading the schema version...", "Upgrading the index in place..."},
	"brief":           {"Reading the repository's shape...", "Writing the brief..."},
	"lock":            {"Reading the locks..."},
	"note":            {"Reading the notes...", "Checking them against the code..."},
	"invariant":       {"Reading the declared invariants...", "Checking them against the graph..."},
	"policy":          {"Reading the policy rules...", "Checking the code against them..."},
	"ci":              {"Reading the change...", "Running the gates..."},
	"system":          {"Opening each repository's index...", "Joining their graphs..."},
	"workspace":       {"Reading the workspace registry...", "Checking each project..."},
	"gain":            {"Reading the local ledger...", "Totalling what the hook kept out of context..."},
	"discover":        {"Reading the hook's ledger...", "Finding what it could have shortened..."},
	"lesson":          {"Reading the lesson log..."},
	"why":             {"Finding the recorded relationship...", "Following it hop by hop..."},
	"report":          {"Reading the command output...", "Rendering the report..."},
	"reload":          {"Asking the running server to read its tokens again..."},
	"licenses":        {"Reading the bundled license notices..."},
	"scip":            {"Reading the compiler index...", "Importing what it proves..."},
	"prune":           {"Finding data the index no longer needs...", "Removing it..."},
}

// activity is the spinner of one command run. It starts after activityDelay
// and ends the moment the command writes anything, so a spinner never
// shares a line with an answer.
type activity struct {
	mu      sync.Mutex
	bar     *progressBar
	msgs    []string
	timer   *time.Timer
	stopped bool
}

func (a *activity) start() {
	a.timer = time.AfterFunc(activityDelay, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if !a.stopped {
			a.bar.StartSpinCycle(a.msgs)
		}
	})
}

func (a *activity) stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return
	}
	a.stopped = true
	a.timer.Stop()
	a.bar.Stop()
}

// stopOnWrite ends the activity before the first byte reaches w. Fd is
// passed through, so a terminal is still recognised as one.
type stopOnWrite struct {
	w io.Writer
	a *activity
}

func (s *stopOnWrite) Write(p []byte) (int, error) {
	s.a.stop()
	return s.w.Write(p)
}

func (s *stopOnWrite) Fd() uintptr {
	if f, ok := s.w.(interface{ Fd() uintptr }); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}

// addActivity gives every command that can wait a spinner worded for its
// work. It shows only on a terminal, never with --json or --quiet, and only
// once a command has run for activityDelay.
func addActivity(root *cobra.Command, g *Global) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		subs := c.Commands()
		for _, s := range subs {
			walk(s)
		}
		if c == root || len(subs) > 0 || c.RunE == nil || noActivity[c.Name()] {
			return
		}
		if c.Parent() != nil && c.Parent() != root && noActivity[c.Parent().Name()] {
			return
		}
		run := c.RunE
		name := c.Name()
		c.RunE = func(cmd *cobra.Command, args []string) error {
			errW := cmd.ErrOrStderr()
			if g.Quiet || g.JSON || !colorSupported(errW) {
				return run(cmd, args)
			}
			msgs := activityMessages[name]
			if len(msgs) == 0 {
				msgs = []string{"Working on " + cmd.CommandPath() + "..."}
			}
			a := &activity{bar: newProgressBar(errW, name, false), msgs: msgs}
			outW := cmd.OutOrStdout()
			cmd.SetOut(&stopOnWrite{w: outW, a: a})
			cmd.SetErr(&stopOnWrite{w: errW, a: a})
			a.start()
			defer func() {
				a.stop()
				cmd.SetOut(outW)
				cmd.SetErr(errW)
			}()
			return run(cmd, args)
		}
	}
	walk(root)
}
