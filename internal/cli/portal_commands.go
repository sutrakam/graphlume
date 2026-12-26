package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

// The portal's Commands page: what each command is for, from the command's own
// help, and where its answer is found. A command the portal has a page for
// leads to that page; the rest are run in a shell, and the page says when.

// commandPlace is where a command's answer is found.
type commandPlace struct {
	// page is the portal's address for it, "" for a command only a shell has.
	page string
	// use says when to reach for it, or how to find the answer on the page.
	use string
}

const byName = "Search for a name and open it."

// commandPlaces places every command a person can run, by its words after
// "graphlume". A subcommand is listed only where its place differs from its
// command's. TestEveryCommandHasAPlaceInThePortal fails when one is missing.
func commandPlaces() map[string]commandPlace {
	return map[string]commandPlace{
		// Set up and keep current.
		"init":       {use: "Once in a repository GraphLume does not know yet. With --index it only builds the index; with --all it also connects every coding agent it finds."},
		"setup":      {use: "Once on a new machine: it initialises, connects the agents it finds and builds the index."},
		"index":      {use: "After pulling or editing, when nothing keeps the index current for you."},
		"resolve":    {use: "After installing a compiler indexer, or when Index Health says few references are connected."},
		"migrate":    {use: "After an upgrade, when GraphLume says the index has an older format."},
		"scip":       {use: "When your build already writes a SCIP file: import it for exact relationships."},
		"indexers":   {page: "languages"},
		"semantic":   {use: "To search by meaning as well as by words. It is off until you turn it on, and runs on this machine."},
		"enrich":     {page: "doctor", use: "Raise accuracy starts it."},
		"logs":       {use: "When background indexing or a server did not do what you expected."},
		"install":    {page: "agents"},
		"agent":      {use: "To register GraphLume with an agent by hand, when install does not know it."},
		"brief":      {use: "To give agents a short description of this repository in AGENTS.md."},
		"hooks":      {use: "To have Git refresh the index after every commit, merge and checkout."},
		"hook":       {use: "You do not run it: Claude Code does, once install has registered it."},
		"watch":      {use: "While you work, to keep the index current as you save."},
		"service":    {use: "To keep every index on this machine current from login on."},
		"clean":      {page: "indexes"},
		"uninstall":  {use: "To remove GraphLume and what it registered from this machine."},
		"upgrade":    {use: "To move to the latest release."},
		"snapshot":   {use: "To share a built index, so a colleague or a CI job need not build it again."},
		"statusline": {use: "To see the prompt cache's state in Claude Code while you work."},

		// Ask the graph.
		"context":         {page: "map", use: "Context, on a selected function."},
		"search":          {page: "home", use: "The search box."},
		"symbol":          {page: "home", use: byName},
		"explore":         {page: "home", use: byName},
		"references":      {page: "home", use: byName},
		"callers":         {page: "home", use: byName},
		"callees":         {page: "home", use: byName},
		"why":             {page: "home", use: "The why? link beside a caller."},
		"implementations": {page: "home", use: byName},
		"tests":           {page: "home", use: byName},
		"outline":         {page: "home", use: "Search for a file and open it."},
		"path":            {page: "path"},
		"tour":            {page: "home", use: "Find your way around."},
		"mentions":        {use: "Before renaming something, to see which documents name it."},
		"pattern":         {use: "To find code by its shape rather than its words, for example every call that ignores an error."},
		"api":             {page: "endpoints"},
		"db":              {page: "tables"},
		"config":          {page: "config"},
		"deps":            {page: "deps"},
		"events":          {page: "events"},
		"infra":           {page: "config"},
		"communities":     {page: "map", use: "Communities."},
		"wiki":            {use: "To write browsable documentation of the code, one Markdown page per group of files."},
		"query":           {page: "sql"},
		"prompt":          {use: "To add the names and files a short prompt is about before you give it to an agent."},
		"scope":           {page: "change"},
		"trace-lookup":    {page: "trace"},

		// Before and after a change.
		"impact":        {page: "impact"},
		"pr-impact":     {page: "impact"},
		"overlap":       {use: "Before merging, to see which open pull requests change the same code."},
		"plan-change":   {page: "change"},
		"rename":        {page: "change", use: "The page plans it; the command makes the edits."},
		"move":          {use: "To move a Go declaration to another file of its package, imports included."},
		"owners":        {page: "home", use: byName},
		"compile":       {use: "To turn a loose request into a written contract an agent's change can be checked against."},
		"verify":        {use: "After an agent's change, before you commit it: it checks the edited code against the index and, if you have one, the task contract."},
		"diff":          {page: "doctor", use: "What changed between runs."},
		"compat":        {page: "contracts"},
		"compare":       {use: "To list the definitions and relationships two indexed commits differ in."},
		"affected":      {use: "In a workspace of several projects, to run CI only for the ones a change can break."},
		"minimize-diff": {use: "To give an agent a large diff in fewer tokens."},
		"handoff":       {page: "agents"},
		"partition":     {use: "Before several agents work at once, to split a task into parts that do not touch."},
		"guard":         {use: "On a change, usually in CI, to catch calls to names the index does not hold, copied code and other signs of careless generation."},

		// Check the repository and the index.
		"status":     {page: "doctor"},
		"doctor":     {page: "doctor"},
		"ps":         {use: "To see which GraphLume servers and watchers are running, and which have stopped."},
		"reload":     {use: "After editing a shared server's tokens file, without restarting it."},
		"bundle":     {use: "When reporting a problem: a file for the issue, with names and paths taken out."},
		"languages":  {page: "languages"},
		"blindspots": {page: "blindspots"},
		"edge":       {use: "When the index is wrong about one relationship: declare one it missed, or dispute one it invented."},
		"lesson":     {page: "notes", use: "The page reads them; the command records one."},
		"invariant":  {page: "invariants", use: "The page reads them; the command approves and changes them."},
		"note":       {page: "notes", use: "The page reads them; the command writes one."},
		"lock":       {use: "When agents work in several worktrees: say which code yours is changing, so another keeps off it."},
		"dead-code":  {page: "health"},
		"deprecated": {page: "contracts"},
		"hotspots":   {page: "health"},
		"bus-factor": {page: "health"},
		"arch":       {page: "policy"},
		"policy":     {page: "policy"},
		"accuracy":   {use: "To measure how right the index's relationships are, against a compiler's own."},
		"bench":      {use: "To measure whether the context GraphLume gives an agent holds the right code."},
		"vulns":      {page: "deps"},
		"coverage":   {use: "To import your test run's coverage, so the pages can say which code no test executes."},
		"docs-check": {use: "Before a release, to find documentation that names code or files that no longer exist."},
		"du":         {use: "When disk space is short, to see what GraphLume keeps outside the projects."},
		"gc":         {use: "After du, to remove what no project uses any more. It only lists it until you pass --apply."},

		// Serve agents and integrate.
		"serve":     {use: "To give an agent the index over MCP, or a team one shared server over HTTP."},
		"tool":      {use: "To call an agent's tool from a shell or a CI step."},
		"stats":     {use: "To sum up an audit log: which tools agents used, how large the answers were, what failed."},
		"audit":     {use: "To check that a shared server's audit log is whole, and who asked what."},
		"ui":        {page: "indexes"},
		"ui export": {use: "To save the portal as files anyone can open without GraphLume, for example for a review."},
		"view":      {use: "To let someone else look at one index in their browser, with a link that works once."},
		"system":    {page: "estate"},
		"trace":     {use: "To compare a trace export from a running system with the calls the index holds."},
		"traces":    {use: "To add calls seen in a profile of the running program, where the code alone does not show them."},
		"export":    {use: "To open the code graph in another tool, or keep it in an interchange format."},
		"pack":      {use: "To put a repository in one file for a model that cannot call tools."},
		"docs":      {use: "To write architecture documentation from the index."},
		"report":    {use: "In CI, to turn another command's result into a pull-request comment or a code-scanning report."},
		"sbom":      {page: "deps", use: "The command writes the CycloneDX file."},
		"ci":        {use: "In CI, to stop a change whose risk is above the limit you set."},
		"workspace": {use: "To see which projects one repository holds and which are registered on this machine."},
		"discover":  {use: "To see which of your agent's commands could have cost fewer tokens."},
		"gain":      {page: "savings"},
		"exec":      {use: "To run a command with its output shortened, the way the Claude Code hook does."},

		// Housekeeping.
		"completion": {use: "Once, so that your shell completes GraphLume's commands with Tab."},
		"help":       {use: "To read everything a command can do, with every flag."},
		"licenses":   {page: "deps"},
		"version":    {use: "To see which build this is, for example when reporting a problem."},
		"auto-index": {use: "To choose whether a new worktree gets its index by itself."},
		"upkeep":     {page: "doctor"},
	}
}

// guideCommand is one command as the Commands page shows it. Everything but
// Page and When is the command's own help.
type guideCommand struct {
	Name        string            `json:"name"`
	Group       string            `json:"group"`
	Short       string            `json:"short"`
	Usage       string            `json:"usage"`
	Example     string            `json:"example,omitempty"`
	Page        string            `json:"page,omitempty"`
	When        string            `json:"when,omitempty"`
	Subcommands []guideSubcommand `json:"subcommands,omitempty"`
}

type guideSubcommand struct {
	Name  string `json:"name"`
	Short string `json:"short"`
}

type commandGuide struct {
	SchemaVersion int            `json:"schema_version"`
	Commands      []guideCommand `json:"commands"`
}

// buildCommandGuide reads the guide from a command tree, in the order of its
// help: group by group, and by name within one.
func buildCommandGuide(root *cobra.Command) commandGuide {
	places := commandPlaces()
	guide := commandGuide{SchemaVersion: 1}
	groups := append(root.Groups(), &cobra.Group{Title: "Housekeeping:"})
	for _, group := range groups {
		for _, c := range root.Commands() {
			if c.GroupID != group.ID || !inGuide(c) {
				continue
			}
			title := strings.TrimSuffix(group.Title, ":")
			guide.Commands = append(guide.Commands, guideEntry(c, title, places))
			for _, sub := range c.Commands() {
				if _, apart := places[c.Name()+" "+sub.Name()]; apart && inGuide(sub) {
					guide.Commands = append(guide.Commands, guideEntry(sub, title, places))
				}
			}
		}
	}
	return guide
}

func inGuide(c *cobra.Command) bool { return !c.Hidden && c.Deprecated == "" }

func guideEntry(c *cobra.Command, group string, places map[string]commandPlace) guideCommand {
	name := strings.TrimPrefix(c.CommandPath(), c.Root().Name()+" ")
	place := places[name]
	entry := guideCommand{
		Name: name, Group: group, Short: c.Short,
		Usage:   strings.TrimSpace(strings.TrimSuffix(c.UseLine(), "[flags]")),
		Example: strings.TrimRight(c.Example, "\n"),
		Page:    place.page, When: place.use,
	}
	for _, sub := range c.Commands() {
		if inGuide(sub) {
			entry.Subcommands = append(entry.Subcommands, guideSubcommand{Name: sub.Name(), Short: sub.Short})
		}
	}
	return entry
}
