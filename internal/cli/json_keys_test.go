package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/indexer"
)

// P-3: symbols[].FilePath and callers[].SrcID beside index_revision. Every
// key in these documents is snake_case; this pins it.
var notSnake = regexp.MustCompile(`"[A-Za-z0-9_]*[A-Z][A-Za-z0-9_]*":`)

func TestCLIJSONKeysAreSnakeCase(t *testing.T) {
	parallelTest(t)
	q := queryFixture(t)
	a := apidbFixture(t)
	for _, tc := range []struct {
		root string
		args []string
	}{
		{q, []string{"symbol", "Save", "--json"}},
		{q, []string{"callers", "Save", "--json"}},
		{q, []string{"callees", "Settle", "--json"}},
		{a, []string{"api", "--json"}},
		{a, []string{"db", "--json"}},
		{a, []string{"config", "--json"}},
	} {
		out, err := run(t, tc.root, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("%v: not JSON", tc.args)
		}
		if m := notSnake.FindAllString(out, 5); len(m) > 0 {
			t.Errorf("%v: keys not snake_case: %v", tc.args, m)
		}
	}
}

// jsonKeyRun is a command run with --json, with the arguments that make it
// answer on the payment-platform fixture. cmd is its command path.
type jsonKeyRun struct {
	cmd  string
	args []string
}

// jsonKeyInputs are the files and ids the runs below read.
type jsonKeyInputs struct {
	scratch, root, arch, audit, patch, lcov, stack, otel, cases string
	invariants                                                  []string
}

// jsonKeyRuns lists every command with JSON output but the groups, which
// the test runs on its own, and those that write (jsonKeyWriteRuns).
func jsonKeyRuns(in jsonKeyInputs) []jsonKeyRun {
	const file = "src/main/java/com/pay/service/TransactionService.java"
	idx := filepath.Join(in.root, IndexDir, IndexFile)
	r := func(cmd string, args ...string) jsonKeyRun {
		if len(args) == 0 {
			args = strings.Fields(cmd)
		}
		return jsonKeyRun{cmd: cmd, args: args}
	}
	return []jsonKeyRun{
		r("accuracy"), r("agent"), r("api"), r("arch"), r("arch adr"), r("docs-check"), r("blindspots"),
		r("bus-factor"), r("callees", "callees", "updateStatus"), r("callers", "callers", "updateStatus"),
		r("ci check", "ci", "check", "--base", "HEAD"), r("communities"),
		r("compile", "compile", "change updateStatus"), r("config"), r("config validate", "config", "validate"), r("context", "context", "change updateStatus"),
		r("db"), r("db table", "db", "table", "transactions"), r("dead-code"), r("deprecated"),
		r("deps"), r("deps lookup", "deps", "lookup", "left-pad"), r("deps status"),
		r("diff", "diff", "--from", "1", "--to", "1"), r("discover"), r("docs"), r("doctor"), r("enrich"), r("enrich status"),
		r("events"), r("explore", "explore", "updateStatus"), r("export", "export", "--format", "json"), r("gain"),
		r("guard diff"), r("handoff"), r("hooks status"), r("hotspots"),
		r("affected", "affected", "--base", "HEAD"), r("impact", "impact", "--base", "HEAD"), r("implementations", "implementations", "TransactionService"),
		r("indexers list"), r("indexers pins"), r("infra"), r("invariant list"), r("invariant review"),
		r("languages"), r("lesson report"), r("licenses"),
		r("mentions", "mentions", "updateStatus"), r("minimize-diff", "minimize-diff", in.patch),
		r("move", "move", "updateStatus", file, "src/main/java/com/pay/service/Moved.java"),
		r("outline", "outline", file),
		r("overlap", "overlap", overlapFixtureAbs("this.json"), "other="+overlapFixtureAbs("same.json")), r("owners", "owners", "updateStatus"), r("pack"),
		r("partition", "partition", "updateStatus"), r("path", "path", "updateStatus", "save"),
		r("pattern", "pattern", "--lang", "go", "foo($$$A)"),
		r("plan-change", "plan-change", "updateStatus"), r("policy check"), r("pr-impact"),
		r("prompt", "prompt", "fix updateStatus"), r("ps"), r("query", "query", "SELECT 1 AS One"),
		r("references", "references", "updateStatus"), r("rename", "rename", "updateStatus", "setStatus"),
		r("report sarif", "report", "sarif", "--arch", in.arch),
		r("sbom"), r("scope", "scope", "updateStatus"), r("search", "search", "status"), r("semantic status"),
		r("status"), r("symbol", "symbol", "updateStatus"),
		r("system", "system", "--member", "a="+idx, "--member", "b="+idx),
		r("system contracts", "system", "contracts", "--member", "a="+idx, "--member", "b="+idx),
		r("system callers", "system", "callers", "a:updateStatus", "--member", "a="+idx, "--member", "b="+idx),
		r("system impact", "system", "impact", "a:updateStatus", "--member", "a="+idx, "--member", "b="+idx),
		r("tests", "tests", "updateStatus"), r("tool list"), r("tool describe", "tool", "describe", "graph"),
		r("tool call", "tool", "call", "graph", "--audit-log", in.audit, "action=symbol", "name=updateStatus"),
		r("stats", "stats", in.audit), r("audit verify", "audit", "verify", "--dir", filepath.Dir(in.audit)), r("audit report", "audit", "report", "--format", "json", in.audit),
		r("tour"), r("trace", "trace", in.otel), r("trace-lookup", "trace-lookup", in.stack),
		r("bench", "bench", in.cases), r("ui projects"), r("verify"), r("version"),
		r("vulns"), r("why", "why", "updateStatus", "save"), r("workspace detect"),
		r("workspace list"), r("workspace prune", "workspace", "prune", "--dry-run"),
	}
}

// jsonKeyWriteRuns are the commands that write, inside the fixture, the
// scratch directory or the isolated config home. They run after the others.
func jsonKeyWriteRuns(in jsonKeyInputs) []jsonKeyRun {
	r := func(cmd string, args ...string) jsonKeyRun {
		if len(args) == 0 {
			args = strings.Fields(cmd)
		}
		return jsonKeyRun{cmd: cmd, args: args}
	}
	return []jsonKeyRun{
		r("coverage import", "coverage", "import", in.lcov),
		r("note add", "note", "add", "src/main/java/com/pay/service/TransactionService.java", "retries once"),
		r("lock acquire", "lock", "acquire", "README.md"), r("lock list", "lock", "list"),
		r("note search", "note", "search", "retries"), r("note show", "note", "show", "1"),
		r("note confirm", "note", "confirm", "src/main/java/com/pay/service/TransactionService.java::updateStatus"),
		r("invariant add", "invariant", "add", "--pending", "--title", "t", "--body", "b", "--target", "*"),
		r("invariant approve", "invariant", "approve", in.invariants[0]),
		r("invariant reject", "invariant", "reject", in.invariants[1]),
		r("invariant export", "invariant", "export", "--out", filepath.Join(in.scratch, "invariants.json")),
		r("invariant import", "invariant", "import", filepath.Join(in.scratch, "invariants.json")),
		r("invariant remove", "invariant", "remove", in.invariants[1]),
		r("lesson add", "lesson", "add", "--task", "rename updateStatus"),
		r("brief", "brief", "--agents-md"), r("hooks install"), r("hooks uninstall"),
		r("deps prune"), r("reload"), r("ps stop", "ps", "stop", "999999"), r("watch stop", "watch", "stop"), r("semantic disable"),
		r("serve create-token", "serve", "create-token", "--name", "keys-test"),
		r("serve create-token file", "serve", "create-token", "--name", "keys-test", "--tokens-file", filepath.Join(in.scratch, "tokens.jsonl")),
		r("serve list-tokens", "serve", "list-tokens", "--tokens-file", filepath.Join(in.scratch, "tokens.jsonl")),
		r("serve revoke-token", "serve", "revoke-token", "keys-test", "--tokens-file", filepath.Join(in.scratch, "tokens.jsonl")),
		r("index export", "index", "export", "--allow-dirty", "--out", filepath.Join(in.scratch, "export")),
		r("index compact", "index", "compact"),
		r("snapshot pack", "snapshot", "pack", "--allow-dirty", "--out", filepath.Join(in.scratch, "snap.tar.gz")),
		r("snapshot pull", "snapshot", "pull", "--force", "--from", filepath.Join(in.scratch, "snap.tar.gz")),
		r("index import", "index", "import", "--force", filepath.Join(in.scratch, "export")),
		r("system index", "system", "index", "--member", "a="+in.root, "--member", "b="+in.root),
		r("workspace sync", "workspace", "sync", "--member", "a="+in.root),
		r("workspace links", "workspace", "links", "a"),
		r("resolve", "resolve", "--accuracy", "fast"), r("index"), r("init"),
	}
}

// jsonKeySkipped are the commands with JSON output the walk does not run.
var jsonKeySkipped = map[string]string{
	"compat":                "needs a base revision indexed in a second index; its JSON is compat.Report, whose keys internal/compat tests",
	"compare":               "needs two commit indexes in the machine-wide shared store; it prints the diffgraph report that the diff run covers",
	"du":                    "reads machine-wide storage outside the fixture; TestDuCategories decodes its snake_case JSON",
	"gc":                    "reads and may change machine-wide storage outside the fixture; TestGCDryRunDefault covers it",
	"completion bash":       "prints a shell completion script",
	"completion fish":       "prints a shell completion script",
	"completion powershell": "prints a shell completion script",
	"completion zsh":        "prints a shell completion script",
	"completion":            "prints a shell completion script",
	"hook pre-tool":         "answers an agent's hook in the agent's own protocol, whose field names the agent fixes",
	"hook post-tool":        "answers an agent's hook in the agent's own protocol, whose field names the agent fixes",
	"hook caller":           "prints nothing: it tells the MCP server which agent makes a call",
	"hook freshness":        "answers an agent's hook in the agent's own protocol, whose field names the agent fixes",
	"lock release":          "needs the id of a lock the walk took; TestLockAcrossWorktrees decodes its JSON, whose key is released",
	"ps profile":            "needs a running GraphLume process to profile; TestPsProfileHeapWritten covers it, and its keys are pid, kind, path, project",
	"traces import":         "needs a profile file of its own; TestImportPprofEdges covers it, and its keys are format, tier, calls, edges, unresolved",
	"serve":                 "speaks MCP on standard input and output",
	"statusline":            "prints Claude Code's status line from the JSON Claude Code sends on standard input",
	"watch":                 "runs until stopped",
	"ui":                    "starts the portal hub",
	"view":                  "starts a read-only viewer server and serves until stopped",
	"ui attach":             "starts the portal runtime",
	"ui detach":             "drives the portal runtime",
	"ui relocate":           "drives the portal runtime",
	"ui export":             "drives the portal runtime",
	"ui stop":               "drives the portal runtime",
	"semantic enable":       "downloads the embedding model",
	"semantic embed":        "needs semantic search on, which downloads the model; its document is semantic.JobProgress, checked by TestEmbedJobJSONKeysAreSnakeCase",
	"scip pull":             "downloads from the repository's CI through the GitHub CLI",
	"scip import":           "needs a .scip file, which only a compiler-backed indexer writes",
	"index pull":            "downloads an index from a remote",
	"deps warm":             "downloads package sources",
	"indexers install":      "downloads indexers; its document is checked by TestIndexersInstallJSONKeys",
	"events topic":          "the fixture has no event topic to name",
	"setup":                 "writes agent configuration in the user's home directory",
	"clean":                 "a --json refusal unless --list or --dry-run; both documents are checked by TestCleanListJSON and TestCleanDryRunJSON",
	"install":               "a --json refusal unless --list; the list is checked by TestInstallListShowsShortNames",
	"upgrade":               "downloads a release and replaces this binary; its report's keys are upgradeReport's json tags",
}

// jsonDataKeys are keys that are data rather than field names: they are
// what the user or a standard chose, so their case is not GraphLume's.
var jsonDataKeys = []struct {
	cmd    string
	path   *regexp.Regexp
	reason string
}{
	{"query", regexp.MustCompile(`^\.rows\[\]\.`), "the column names the SQL chose"},
	{"coverage import", regexp.MustCompile(`^\.report\.files\.`), "a map keyed by the files the report names"},
	{"sbom", regexp.MustCompile(``), "a CycloneDX document: bomFormat, specVersion and dependsOn are the standard's names"},
	{"report sarif", regexp.MustCompile(``), "a SARIF 2.1.0 log, whose property names the standard fixes"},
	{"tool list", regexp.MustCompile(`\.input_schema\.`), "JSON Schema keywords (additionalProperties)"},
	{"tool describe", regexp.MustCompile(`\.input_schema\.`), "JSON Schema keywords (additionalProperties)"},
}

// overlapFixtureAbs is an overlap evidence fixture by absolute path, since
// the JSON-key runs start in the indexed fixture repository.
func overlapFixtureAbs(name string) string {
	p, _ := filepath.Abs(overlapFixture(name))
	return p
}

var jsonIndex = regexp.MustCompile(`\[\d+\]`)

// TestEveryJSONCommandWritesSnakeCaseKeys runs every command that prints
// JSON and fails on a key with an upper-case letter in it, outside the data
// keys above. A group run without a subcommand must refuse with
// invalid_argument. A command added later without being listed here, or in
// jsonKeySkipped with its reason, fails the test too.
// jsonKeyFixture writes the inputs jsonKeyRuns reads for the
// payment-platform fixture at root, which is a git repository.
func jsonKeyFixture(t *testing.T, root string) jsonKeyInputs {
	t.Helper()
	scratch := t.TempDir()
	in := jsonKeyInputs{
		scratch: scratch, root: root,
		arch:  filepath.Join(scratch, "arch.json"),
		audit: filepath.Join(scratch, "audit.jsonl"),
		patch: filepath.Join(scratch, "change.patch"),
		lcov:  filepath.Join(root, "lcov.info"),
		stack: filepath.Join(scratch, "stack.txt"),
		otel:  otelExport(t),
		cases: filepath.Join(scratch, "cases.yml"),
	}
	arch, _, err := runSplit(t, root, "--json", "arch")
	if err != nil {
		t.Fatalf("arch: %v\n%s", err, arch)
	}
	const file = "src/main/java/com/pay/service/TransactionService.java"
	writeFiles(t, scratch, map[string]string{
		"arch.json": arch,
		"change.patch": "diff --git a/" + file + " b/" + file + "\n--- a/" + file + "\n+++ b/" + file +
			"\n@@ -12,1 +12,1 @@\n-x\n+y\n",
		"stack.txt": "Exception in thread \"main\" java.lang.IllegalStateException: bad\n" +
			"\tat com.pay.service.TransactionService.updateStatus(TransactionService.java:20)\n",
		"cases.yml": "- id: status\n  task: change how a transaction status is updated\n  expect:\n    - TransactionService\n",
	})
	writeFiles(t, root, map[string]string{"lcov.info": "SF:" + file + "\nDA:12,1\nDA:20,0\nend_of_record\n"})
	for range 2 {
		out, _, err := runSplit(t, root, "--json", "invariant", "add", "--pending", "--title", "t", "--body", "b", "--target", "*")
		if err != nil {
			t.Fatalf("invariant add: %v\n%s", err, out)
		}
		in.invariants = append(in.invariants, decodeJSONObject(t, out)["id"].(string))
	}
	return in
}

func TestEveryJSONCommandWritesSnakeCaseKeys(t *testing.T) {
	root := fixtureCopyHeuristic(t, "payment-platform")
	gitRepo(t, root, nil)
	in := jsonKeyFixture(t, root)
	runs := append(jsonKeyRuns(in), jsonKeyWriteRuns(in)...)

	listed := map[string]bool{}
	for _, r := range runs {
		listed[r.cmd] = true
	}
	var groups []string
	var walkCmds func(path string, c *cobra.Command)
	walkCmds = func(path string, c *cobra.Command) {
		if path != "" && c.Runnable() && !c.Hidden && c.Annotations[textOnlyOutput] == "" &&
			!listed[path] && jsonKeySkipped[path] == "" {
			if c.HasAvailableSubCommands() {
				groups = append(groups, path)
			} else {
				t.Errorf("%q prints JSON but is neither run by this test nor skipped with a reason", path)
			}
		}
		for _, sub := range c.Commands() {
			walkCmds(strings.TrimSpace(path+" "+sub.Name()), sub)
		}
	}
	walkCmds("", NewRoot())

	for _, g := range groups {
		t.Run(strings.ReplaceAll(g, " ", "_"), func(t *testing.T) {
			_, _, err := runSplit(t, root, append([]string{"--json"}, strings.Fields(g)...)...)
			if err == nil || !strings.Contains(err.Error(), "is a group of commands") {
				t.Errorf("%s: err = %v; a group with no output of its own is to refuse and name its subcommands, or be run above", g, err)
			}
		})
	}
	for _, r := range runs {
		t.Run(strings.ReplaceAll(r.cmd, " ", "_"), func(t *testing.T) {
			out, stderr, err := runSplit(t, root, append([]string{"--json"}, r.args...)...)
			var ec *ExitCodeError
			if err != nil && !errors.As(err, &ec) {
				t.Fatalf("%v\n%s\n%s", err, out, stderr)
			}
			var doc any
			if jerr := json.Unmarshal([]byte(out), &doc); jerr != nil {
				t.Fatalf("not one JSON document (%v):\n%s\n%s", jerr, out, stderr)
			}
			walkJSON(t, "", doc, func(string, any) {}, func(path, key string) {
				if !strings.ContainsFunc(key, unicode.IsUpper) {
					return
				}
				full := jsonIndex.ReplaceAllString(path, "[]") + "." + key
				for _, d := range jsonDataKeys {
					if d.cmd == r.cmd && d.path.MatchString(full) {
						return
					}
				}
				t.Errorf("key %s is not snake_case", full)
			})
		})
	}
}

// TestIndexersInstallJSONKeys: the install document names every field of
// the orchestrator's results in snake_case, an empty list included.
func TestIndexersInstallJSONKeys(t *testing.T) {
	parallelTest(t)
	res := indexer.Results{
		OutputDir: "/tmp/out",
		Indexes: []indexer.Execution{{
			Project: indexer.Project{Language: indexer.LangGo, Dir: "."}, Indexer: indexer.SCIPGo,
			IndexPath: "/tmp/out/go.scip", Bytes: 10, Argv: []string{"scip-go"}, Duration: 1500 * time.Millisecond,
		}},
		Provisioned: []indexer.Installed{{Indexer: indexer.SCIPGo, Version: "v1"}},
		Skipped: []indexer.Skip{{
			Project: indexer.Project{Language: indexer.LangJava, Dir: "svc"}, Indexer: indexer.SCIPJava,
			Reason: "mvn is not installed", MissingTools: []indexer.Tool{"mvn"}, Err: errors.New("boom"),
		}},
	}
	var b bytes.Buffer
	if err := emitJSON(&b, newIndexersInstallJSON(res, errors.New("install failed"))); err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(b.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	walkJSON(t, "", doc, func(path string, v any) {
		if v == nil {
			t.Errorf("%s is null", path)
		}
	}, func(path, key string) {
		if strings.ContainsFunc(key, unicode.IsUpper) {
			t.Errorf("key %s.%s is not snake_case", path, key)
		}
	})
	for _, want := range []string{`"duration_ms": 1500`, `"missing_tools": [`, `"error": "boom"`, `"error": "install failed"`, `"markers": []`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %s in\n%s", want, b.String())
		}
	}
}
