package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// The contract harness: every tool the server registers, and every action the
// front door routes, is called against a small real index and held to the
// rules the reply path (reply, indexStateFor) gives an answer:
//
//   - bounded: the text is within the reply size limit, on inputs chosen to
//     produce more than it;
//   - provenance: the metadata above SOURCE EVIDENCE carries a provenance line,
//     and the structured result or _meta carries provenance;
//   - pending: while an update is part way, the metadata carries the pending
//     note (reply adds it to every answer; indexStateFor adds it and leads
//     INCOMPLETE);
//   - bad arguments: {} and wrong-typed arguments give a clear error or an
//     answer, never a crash or an empty failure;
//   - no index: with no committed run the answer is the no-index guidance,
//     not a failure;
//   - schema: the structured result validates against the tool's declared
//     output schema.
//
// The tool list is read from the server (tools/list on servers built with
// every optional dependency) and the action list from frontdoorActions, so a
// tool or action added without a case here fails TestContractCoversEveryTool.

type contractCheck string

const (
	checkBounded    contractCheck = "bounded"
	checkProvenance contractCheck = "provenance"
	checkPending    contractCheck = "pending"
	checkBadArgs    contractCheck = "bad-args"
	checkNoIndex    contractCheck = "no-index"
	checkSchema     contractCheck = "schema"
)

// contractCase is how a tool or action is exercised: args are valid and chosen
// to produce a large answer; exempt names checks the tool is deliberately not
// held to, with the reason.
type contractCase struct {
	args   map[string]any
	exempt map[contractCheck]string
}

// contractDiff is a unified diff touching every caller file, long enough that
// an answer listing what it touches overflows the limit.
func contractDiff() string {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		p := fmt.Sprintf("pkg/caller%02d.go", i)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -2,3 +2,3 @@\n", p, p, p, p)
		for l := 0; l < 10; l++ {
			fmt.Fprintf(&b, "-\tService{}.handle(%q, %d)\n+\tService{}.handleV2(%q, %d)\n", p, l, p, l)
		}
	}
	return b.String()
}

// contractTrace is a stack trace through every caller.
func contractTrace() string {
	var b strings.Builder
	b.WriteString("panic: boom\n\ngoroutine 1 [running]:\n")
	for r := 0; r < 10; r++ {
		for i := 0; i < 60; i++ {
			fmt.Fprintf(&b, "pkg.Caller%02d()\n\t/repo/pkg/caller%02d.go:%d +0x1d\n", i, i, 3+(i+r)%30)
		}
	}
	return b.String()
}

// contractWideQuery returns two hundred wide rows.
const contractWideQuery = "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 200) " +
	"SELECT x, printf('%.*c', 10000, 'a') AS wide FROM c"

const exemptHook = "hook_pre_tool answers Claude Code's PreToolUse hook with the hook's own JSON decision " +
	"(or nothing, to let the call through); it is registered raw, not through reply, and is not an answer " +
	"from the index (hooktool.go)"

const exemptHookBadArgs = "hook_pre_tool answers an empty text on purpose when it lets the call through; " +
	"the hook passes every field as a string substitution and ignores what it cannot read"

const exemptDependencyNoIndex = "dependency answers from deps.db, the package-signature store, and reads the " +
	"project index only to stamp the revision when there is one (dependency.go)"

const exemptPrecheckIndex = "precheck parses the proposed text in memory and reads nothing from the index " +
	"(precheck.go), so neither a pending update nor a missing index changes its answer"

const exemptStatsNoIndex = "stats reports this session's own tool calls, which exist with or without an index (usage.go)"

const exemptJobIndex = "index and status answer about the server's own index job, not from the index"

const exemptCompareSnapshots = "compare reads two committed snapshot indexes from the shared store, not the live index " +
	"(compare.go), so neither a pending update nor a missing live index changes its answer"

var jobExempt = map[contractCheck]string{checkPending: exemptJobIndex, checkNoIndex: exemptJobIndex}

const exemptDescribeIndex = "describe answers from the front door's own action table, not from the index"

var describeExempt = map[contractCheck]string{checkPending: exemptDescribeIndex, checkNoIndex: exemptDescribeIndex}

const exemptEstateIndex = "estate answers from the estate members' own indexes through the estate service, " +
	"not from this project's index (estate.go)"

const exemptProjectsIndex = "projects lists the global project registry, not anything in this project's index"

const exemptSkeletonNoIndex = "skeleton reads the file from the working tree, not from the index, and says so in " +
	"its provenance (skeleton.go), so it answers without an index"

const exemptSandboxNoIndex = "sandbox_query reads outputs kept under .graphlume/tee, not the index, and says so in its provenance (sandbox.go)"

const exemptReportNoIndex = "a report tool runs a CLI command through the report runner, which opens the index " +
	"itself and prints its own no-index message; the tool frames whatever the command printed"

func contractToolCases() map[string]contractCase {
	big := strings.Repeat("Service{}.handle(\"x\", 1) // padding line for size\n", 200)
	reportNoIndex := map[contractCheck]string{checkNoIndex: exemptReportNoIndex}
	return map[string]contractCase{
		"overview":      {args: map[string]any{}},
		"search":        {args: map[string]any{"query": "handle", "limit": 500}},
		"symbol":        {args: map[string]any{"name": "Caller"}},
		"definition":    {args: map[string]any{"name": "Service"}},
		"explore":       {args: map[string]any{"name": "Service", "limit": 500}},
		"references":    {args: map[string]any{"name": "Service", "limit": 500}},
		"callers":       {args: map[string]any{"name": "Service", "limit": 500}},
		"callees":       {args: map[string]any{"name": "Caller00", "limit": 500}},
		"rename":        {args: map[string]any{"name": "Service", "new_name": "Svc", "limit": 500}},
		"endpoints":     {args: map[string]any{"limit": 500}},
		"tables":        {args: map[string]any{"limit": 500}},
		"config":        {args: map[string]any{"limit": 500}},
		"coverage":      {args: map[string]any{}},
		"outline":       {args: map[string]any{"path": "pkg/service.go"}},
		"diff":          {args: map[string]any{"diff": contractDiff()}},
		"compress_diff": {args: map[string]any{"diff": contractDiff()}},
		"context":       {args: map[string]any{"task": "change how Service handles a call"}},
		"prompt":        {args: map[string]any{"task": "change how Service handles a call"}},
		"handoff":       {args: map[string]any{"goal": "rename Service"}},
		"taint":         {args: map[string]any{}},
		"skeleton": {args: map[string]any{"path": contractBigFile},
			exempt: map[contractCheck]string{checkNoIndex: exemptSkeletonNoIndex}},
		"precheck": {args: map[string]any{"file_path": "pkg/service.go", "proposed_content": "package pkg\n" + big},
			exempt: map[contractCheck]string{checkPending: exemptPrecheckIndex, checkNoIndex: exemptPrecheckIndex}},
		"dependency": {args: map[string]any{"package": "fmt"},
			exempt: map[contractCheck]string{checkNoIndex: exemptDependencyNoIndex}},
		"scope":           {args: map[string]any{"task": "change how Service handles a call", "max_files": 50}},
		"stacktrace":      {args: map[string]any{"trace": contractTrace()}},
		"impact":          {args: map[string]any{"symbol": "Service", "limit": 500, "enumerate": true}},
		"tests":           {args: map[string]any{"symbol": "Service", "limit": 500}},
		"plan":            {args: map[string]any{"symbol": "Service", "limit": 500}},
		"blindspots":      {args: map[string]any{"limit": 500}},
		"implementations": {args: map[string]any{"name": "Service", "limit": 500}},
		"trace":           {args: map[string]any{"from": "Caller00", "to": "Service"}},
		"deadcode":        {args: map[string]any{"include_exported": true, "limit": 500}},
		"deprecated":      {args: map[string]any{"limit": 500}},
		"hotspots":        {args: map[string]any{"limit": 500}},
		"structure":       {args: map[string]any{"limit": 500}},
		"changes":         {args: map[string]any{"base": "HEAD~1", "limit": 500}},
		"patch":           {args: map[string]any{"path": "pkg/service.go", "content": "package pkg\n" + big}},
		"preview_edit":    {args: map[string]any{"path": "pkg/service.go", "content": "package pkg\n" + big}},
		"owners":          {args: map[string]any{"symbol": "Service", "limit": 500}},
		"busfactor":       {args: map[string]any{"limit": 500}},
		"communities":     {args: map[string]any{"limit": 500, "members": 500}},
		"stats":           {args: map[string]any{}, exempt: map[contractCheck]string{checkNoIndex: exemptStatsNoIndex}},
		"graph":           {args: map[string]any{"query": contractWideQuery, "limit": 200}},
		"estate": {args: map[string]any{"action": "links", "limit": 500},
			exempt: map[contractCheck]string{checkPending: exemptEstateIndex, checkNoIndex: exemptEstateIndex}},
		"policy":   {args: map[string]any{}, exempt: reportNoIndex},
		"arch":     {args: map[string]any{}, exempt: reportNoIndex},
		"deps":     {args: map[string]any{}, exempt: reportNoIndex},
		"licenses": {args: map[string]any{}, exempt: reportNoIndex},
		"vulns":    {args: map[string]any{}, exempt: reportNoIndex},
		"sbom":     {args: map[string]any{}, exempt: reportNoIndex},
		"tour":     {args: map[string]any{}, exempt: reportNoIndex},
		"adr":      {args: map[string]any{"query": "storage"}, exempt: reportNoIndex},
		"lessons":  {args: map[string]any{}, exempt: reportNoIndex},
		"events":   {args: map[string]any{}, exempt: reportNoIndex},
		"upkeep":   {args: map[string]any{}, exempt: reportNoIndex},
		"rundiff":  {args: map[string]any{"from": "1"}, exempt: reportNoIndex},
		hookToolName: {args: map[string]any{"tool_name": "Read", "file_path": "pkg/service.go"}, exempt: map[contractCheck]string{
			checkBounded: exemptHook, checkProvenance: exemptHook, checkPending: exemptHook,
			checkNoIndex: exemptHook, checkSchema: exemptHook, checkBadArgs: exemptHookBadArgs,
		}},
	}
}

func contractActionCases() map[string]contractCase {
	big := strings.Repeat("Service{}.handle(\"x\", 1) // padding line for size\n", 200)
	a := func(action string, more map[string]any, exempt ...map[contractCheck]string) contractCase {
		args := map[string]any{"action": action}
		for k, v := range more {
			args[k] = v
		}
		c := contractCase{args: args}
		if len(exempt) > 0 {
			c.exempt = exempt[0]
		}
		return c
	}
	return map[string]contractCase{
		"explore":       a("explore", map[string]any{"name": "Service", "limit": 500}),
		"context":       a("context", map[string]any{"query": "change how Service handles a call"}),
		"search":        a("search", map[string]any{"query": "handle", "limit": 500}),
		"symbol":        a("symbol", map[string]any{"name": "Caller"}),
		"callers":       a("callers", map[string]any{"name": "Service", "limit": 500}),
		"writers":       a("writers", map[string]any{"name": "Service", "limit": 500}),
		"callees":       a("callees", map[string]any{"name": "Caller00", "limit": 500}),
		"references":    a("references", map[string]any{"name": "Service", "limit": 500}),
		"impact":        a("impact", map[string]any{"name": "Service", "limit": 500}),
		"tests":         a("tests", map[string]any{"name": "Service", "limit": 500}),
		"diff":          a("diff", map[string]any{"diff": contractDiff()}),
		"compress_diff": a("compress_diff", map[string]any{"diff": contractDiff()}),
		"changes":       a("changes", map[string]any{"name": "HEAD~1", "limit": 500}),
		"compare": a("compare", map[string]any{"name": "aaaaaaa", "query": "bbbbbbb"},
			map[contractCheck]string{checkPending: exemptCompareSnapshots, checkNoIndex: exemptCompareSnapshots}),
		"compat": a("compat", map[string]any{"name": "aaaaaaa", "query": "bbbbbbb"},
			map[contractCheck]string{checkPending: exemptCompareSnapshots, checkNoIndex: exemptCompareSnapshots}),
		"implementations": a("implementations", map[string]any{"name": "Service", "limit": 500}),
		"overview":        a("overview", nil),
		"query":           a("query", map[string]any{"query": contractWideQuery, "limit": 200}),
		"outline":         a("outline", map[string]any{"path": "pkg/service.go"}),
		"skeleton": a("skeleton", map[string]any{"path": contractBigFile},
			map[contractCheck]string{checkNoIndex: exemptSkeletonNoIndex}),
		"read_symbol": a("read_symbol", map[string]any{"name": "Service"}),
		"sandbox_query": a("sandbox_query", nil,
			map[contractCheck]string{checkNoIndex: exemptSandboxNoIndex, checkPending: exemptSandboxNoIndex}),
		"memory_search": a("memory_search", map[string]any{"query": "service"}),
		"handoff":       a("handoff", map[string]any{"query": "rename Service"}),
		"pack":          a("pack", map[string]any{"query": "change how Service handles a call", "symbols": []string{"Service"}}),
		"endpoints":     a("endpoints", map[string]any{"limit": 500}),
		"outbound":      a("outbound", map[string]any{"limit": 500}),
		"tables":        a("tables", map[string]any{"limit": 500}),
		"blindspots":    a("blindspots", map[string]any{"limit": 500}),
		"plan":          a("plan", map[string]any{"name": "Service", "limit": 500}),
		"rename":        a("rename", map[string]any{"name": "Service", "new_name": "Svc", "limit": 500}),
		"config":        a("config", map[string]any{"limit": 500}),
		"patch":         a("patch", map[string]any{"path": "pkg/service.go", "content": "package pkg\n" + big, "dry_run": true}),
		"paths":         a("paths", map[string]any{"name": "Caller00", "query": "Service"}),
		"flow_verdict":  a("flow_verdict", map[string]any{"name": "Caller00", "query": "Service"}),
		"traceback":     a("traceback", map[string]any{"content": "panic: x\n\ngoroutine 1 [running]:\nexample.com/pkg.Service()\n\t/app/pkg/service.go:3 +0x1\n"}),
		"mentions":      a("mentions", map[string]any{"name": "Service", "limit": 500}),
		"history":       a("history", map[string]any{"name": "Service", "limit": 500}),
		"flows":         a("flows", map[string]any{"limit": 500}),
		"gates":         a("gates", map[string]any{"path": "pkg/service.go", "line": 2, "limit": 500}),
		"flows_to":      a("flows_to", map[string]any{"path": "pkg/service.go", "line": 2, "limit": 500}),
		"shape_check":   a("shape_check", map[string]any{"name": "GET /x", "limit": 500}),
		"api_impact":    a("api_impact", map[string]any{"name": "GET /x", "limit": 500}),
		"pattern":       a("pattern", map[string]any{"query": "Service($$$A)", "lang": "go", "limit": 500}),
		"projects": a("projects", nil,
			map[contractCheck]string{checkPending: exemptProjectsIndex, checkNoIndex: exemptProjectsIndex}),
		"index":    a("index", nil, jobExempt),
		"status":   a("status", nil, jobExempt),
		"describe": a("describe", map[string]any{"name": "search"}, describeExempt),
		"batch": a("batch", map[string]any{"items": []any{
			map[string]any{"action": "callers", "args": map[string]any{"name": "Service", "limit": 500}},
			map[string]any{"action": "search", "args": map[string]any{"query": "handle", "limit": 500}},
		}}),
		"estate": a("estate", map[string]any{"kind": "links", "limit": 500},
			map[contractCheck]string{checkPending: exemptEstateIndex, checkNoIndex: exemptEstateIndex}),
	}
}

// contractReports answers every report command with more JSON than a reply
// may carry.
type contractReports struct{}

func (contractReports) Run(_ context.Context, args ...string) (ReportOutput, error) {
	rows := make([]string, 400)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"name":"row%03d","detail":%q}`, i, strings.Repeat("x", 200))
	}
	list := `[` + strings.Join(rows, ",") + `]`
	if len(args) > 0 && args[0] == "events" {
		return ReportOutput{Stdout: []byte(list)}, nil
	}
	return ReportOutput{Stdout: []byte(`{"rows":` + list + `}`)}, nil
}

type contractIndex int

const (
	indexSeeded   contractIndex = iota // committed run, nothing pending
	indexPending                       // committed run, an update part way
	indexAbsent                        // no run at all
	indexBuilding                      // the first run begun, not committed
)

const contractService = "package pkg\ntype Service struct{}\n"

func seedContract(ctx context.Context, reg *registry.Registry, runID int64) {
	seedWideService(ctx, reg, runID)
	seedChain(ctx, reg, runID)
}

// writeContractRepo writes the files seedContract indexes, with the text it
// indexes, so tools that read the working tree find them.
func writeContractRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/service.go", contractService)
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("Caller%02d", i)
		var body strings.Builder
		body.WriteString("package pkg\nfunc " + name + "() {\n")
		for l := 0; l < 30; l++ {
			fmt.Fprintf(&body, "\tService{}.handle(%q, %d) // step %02d of %s\n", name, l, l, name)
		}
		body.WriteString("}\n")
		write(fmt.Sprintf("pkg/caller%02d.go", i), body.String())
	}
	var flow, store strings.Builder
	flow.WriteString("package svc\n")
	for l := 2; l <= 100; l++ {
		fmt.Fprintf(&flow, "// line %d\n", l)
	}
	store.WriteString("package svc\n")
	for l := 2; l <= 20; l++ {
		fmt.Fprintf(&store, "// line %d\n", l)
	}
	var big strings.Builder
	big.WriteString("package pkg\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&big, "func Generated%04d(alpha, beta, gamma string, delta int) (string, error) {\n\treturn alpha, nil\n}\n", i)
	}
	write(contractBigFile, big.String())
	write("svc/flow.go", flow.String())
	write("svc/store.go", store.String())
	return root
}

// contractBigFile is on disk and not indexed: three thousand signatures, more
// than any answer may carry.
const contractBigFile = "pkg/generated.go"

// contractServer builds a server with every optional dependency over an index
// in the given state.
func contractServer(t *testing.T, state contractIndex, profile config.MCPProfile, change ...func(*config.Config)) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	switch state {
	case indexSeeded, indexPending:
		run, err := reg.BeginRun(ctx, "fast", "")
		if err != nil {
			t.Fatal(err)
		}
		seedContract(ctx, reg, run.ID)
		// read_symbol serves only a file whose bytes are the ones indexed.
		if _, err := db.ExecContext(ctx, "UPDATE files SET content_hash = ? WHERE path = 'pkg/service.go'",
			afs.HashBytes([]byte(contractService))); err != nil {
			t.Fatal(err)
		}
		if state == indexPending {
			if err := reg.SetPendingChanges(ctx, run.ID, []registry.PendingChange{
				{Path: "other/x.go", Kind: "modified"}, {Path: contractPendingPath, Kind: "modified"},
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := reg.CommitRun(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
	case indexBuilding:
		if _, err := reg.BeginRun(ctx, "fast", ""); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	cfg.RepoRoot = writeContractRepo(t)
	cfg.MCPProfile = profile
	cfg.MCPStructuredContent = true // the contract checks read the envelope
	for _, f := range change {
		f(&cfg)
	}
	srv, err := New(Deps{
		Registry:    reg,
		Graph:       graph.New(db),
		Config:      cfg,
		Estate:      newFakeEstate(),
		Indexer:     func(context.Context, func(int, int)) error { return nil },
		Reports:     contractReports{},
		HookPreTool: func(context.Context, HookInput) []byte { return nil },
		KeepOutputs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "contract", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// listedTools is tools/list of a session, by name.
func listedTools(t *testing.T, sess *sdk.ClientSession) map[string]*sdk.Tool {
	t.Helper()
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*sdk.Tool{}
	for _, tl := range res.Tools {
		out[tl.Name] = tl
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// TestContractCoversEveryTool fails when a registered tool or a routed action
// has no case, or a case names one that no longer exists.
func TestContractCoversEveryTool(t *testing.T) {
	parallelTest(t)
	tools := listedTools(t, contractServer(t, indexSeeded, config.MCPFull))
	for name := range listedTools(t, contractServer(t, indexSeeded, config.MCPFrontdoor)) {
		tools[name] = nil
	}
	cases := contractToolCases()
	for _, name := range sortedKeys(tools) {
		if name == "graphlume" {
			continue // covered action by action below
		}
		if _, ok := cases[name]; !ok {
			t.Errorf("tool %q is registered but has no contract case in contractToolCases", name)
		}
	}
	for _, name := range sortedKeys(cases) {
		if _, ok := tools[name]; !ok {
			t.Errorf("contract case %q names no registered tool", name)
		}
	}
	if _, ok := tools["graphlume"]; !ok {
		t.Error("the front-door profile registers no graphlume tool")
	}
	actions := contractActionCases()
	for _, a := range frontdoorActions {
		if _, ok := actions[a]; !ok {
			t.Errorf("front-door action %q has no contract case in contractActionCases", a)
		}
	}
	for _, a := range sortedKeys(actions) {
		found := false
		for _, b := range frontdoorActions {
			found = found || a == b
		}
		if !found {
			t.Errorf("contract case %q names no front-door action", a)
		}
	}
	for _, c := range cases {
		for chk, why := range c.exempt {
			if strings.TrimSpace(why) == "" {
				t.Errorf("an exemption from %s has no reason", chk)
			}
		}
	}
}

// contractCall calls a tool, turning a protocol error into text so a case can
// judge it.
func contractCall(sess *sdk.ClientSession, name string, args map[string]any) (*sdk.CallToolResult, string, error) {
	res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, err.Error(), err
	}
	return res, resultText(res), nil
}

type contractTarget struct {
	label  string // tool name, or graphlume:action
	tool   string
	c      contractCase
	schema *sdk.Tool
}

// contractSessions are the servers one profile's cases run against.
type contractSessions struct {
	seeded, pending, absent, building *sdk.ClientSession
	listed                            map[string]*sdk.Tool
}

func newContractSessions(t *testing.T, profile config.MCPProfile) contractSessions {
	cs := contractSessions{
		seeded:   contractServer(t, indexSeeded, profile),
		pending:  contractServer(t, indexPending, profile),
		absent:   contractServer(t, indexAbsent, profile),
		building: contractServer(t, indexBuilding, profile),
	}
	cs.listed = listedTools(t, cs.seeded)
	return cs
}

func TestContractEveryTool(t *testing.T) {
	parallelTest(t)
	cs := newContractSessions(t, config.MCPFull)
	cases := contractToolCases()
	for _, name := range sortedKeys(cs.listed) {
		c, ok := cases[name]
		if !ok {
			continue // reported by TestContractCoversEveryTool
		}
		runContract(t, cs, contractTarget{label: name, tool: name, c: c, schema: cs.listed[name]})
	}
}

func TestContractEveryFrontdoorAction(t *testing.T) {
	parallelTest(t)
	cs := newContractSessions(t, config.MCPFrontdoor)
	cases := contractActionCases()
	for _, action := range frontdoorActions {
		c, ok := cases[action]
		if !ok {
			continue
		}
		runContract(t, cs, contractTarget{label: "graphlume:" + action, tool: "graphlume", c: c, schema: cs.listed["graphlume"]})
	}
}

func runContract(t *testing.T, cs contractSessions, tg contractTarget) {
	t.Run(tg.label, func(t *testing.T) {
		exempt := func(chk contractCheck) bool { _, ok := tg.c.exempt[chk]; return ok }

		res, text, err := contractCall(cs.seeded, tg.tool, tg.c.args)
		if err != nil {
			t.Fatalf("valid call was a protocol error: %v", err)
		}
		if res.IsError {
			t.Errorf("valid call failed:\n%s", clipRunes(text, 600))
		}
		if !exempt(checkBounded) {
			if limit := DefaultLimits().MaxTotalBytes; len(text) > limit {
				t.Errorf("[%s] answer is %d bytes, over the %d-byte reply limit", checkBounded, len(text), limit)
			}
		}
		if !exempt(checkProvenance) {
			if m := metadataOf(text); !strings.Contains(m, "freshness: ") && !strings.Contains(m, "provenance: ") {
				t.Errorf("[%s] no freshness or provenance line above the evidence:\n%s", checkProvenance, clipRunes(text, 600))
			}
			raw, _ := json.Marshal(res.StructuredContent)
			if !strings.Contains(string(raw), `"provenance"`) && res.Meta["provenance"] == nil {
				t.Errorf("[%s] neither the structured result nor _meta carries provenance: %s",
					checkProvenance, clipRunes(string(raw), 300))
			}
		}
		if !exempt(checkSchema) {
			checkOutputSchema(t, tg.schema, res)
		}

		if !exempt(checkPending) {
			pres, ptext, err := contractCall(cs.pending, tg.tool, tg.c.args)
			switch {
			case err != nil:
				t.Errorf("[%s] call while pending was a protocol error: %v", checkPending, err)
			case pres.IsError:
				t.Errorf("[%s] call while pending failed:\n%s", checkPending, clipRunes(ptext, 600))
			case !strings.Contains(metadataOf(ptext), "not applied yet"):
				t.Errorf("[%s] answer while an update is part way has no pending note above the evidence:\n%s",
					checkPending, clipRunes(ptext, 800))
			default:
				checkPendingLead(t, tg.schema, pres, ptext)
			}
		}

		if !exempt(checkNoIndex) {
			for _, s := range []struct {
				name string
				sess *sdk.ClientSession
			}{{"absent", cs.absent}, {"building", cs.building}} {
				nres, ntext, err := contractCall(s.sess, tg.tool, tg.c.args)
				switch {
				case err != nil:
					t.Errorf("[%s/%s] protocol error: %v", checkNoIndex, s.name, err)
				case nres.IsError:
					t.Errorf("[%s/%s] flagged isError:\n%s", checkNoIndex, s.name, clipRunes(ntext, 600))
				case !strings.Contains(ntext, "graphlume index"):
					t.Errorf("[%s/%s] answer is not the no-index guidance:\n%s", checkNoIndex, s.name, clipRunes(ntext, 600))
				}
			}
		}

		if !exempt(checkBadArgs) {
			bad := []map[string]any{{}}
			if tg.tool == "graphlume" {
				// The action alone, and the action with only a name: each
				// reaches the handler a front-door action delegates to.
				bad = append(bad, map[string]any{"action": tg.c.args["action"]},
					map[string]any{"action": tg.c.args["action"], "name": "Caller00"})
			}
			bad = append(bad, wrongTyped(tg.schema, tg.c.args), zeroRequired(tg.schema, tg.c.args))
			seen := map[string]bool{}
			for _, args := range bad {
				key, _ := json.Marshal(args)
				if seen[string(key)] {
					continue
				}
				seen[string(key)] = true
				bres, btext, err := contractCall(cs.seeded, tg.tool, args)
				if err != nil {
					if strings.TrimSpace(btext) == "" {
						t.Errorf("[%s] %v gave an empty protocol error", checkBadArgs, args)
					}
					continue
				}
				if strings.TrimSpace(btext) == "" {
					t.Errorf("[%s] %v gave an empty answer (isError=%v)", checkBadArgs, args, bres.IsError)
				}
				if strings.Contains(btext, "runtime error") || strings.Contains(btext, "panic") {
					t.Errorf("[%s] %v reads like a crash:\n%s", checkBadArgs, args, clipRunes(btext, 400))
				}
				if bres.IsError {
					checkErrorNamesArgs(t, tg.schema, args, btext)
				}
			}
		}
	})
}

// contractPendingPath is an indexed file the pending index has not applied
// yet; answers that name it must say so in their first line.
const contractPendingPath = "pkg/service.go"

// repliesThroughReply reports whether a tool answers through reply: its
// output schema is the Response envelope, which requires summary. The others
// (structure and the reports) frame their answer with indexStateFor.
func repliesThroughReply(tool *sdk.Tool) bool {
	raw, _ := json.Marshal(tool.OutputSchema)
	return strings.Contains(string(raw), `"required":["summary"]`)
}

// checkPendingLead holds the first line of an answer given while an update is
// part way to the contract of the path it came by: indexStateFor counts every
// file and always leads INCOMPLETE; reply leads with the pending clause when
// the answer's own rows sit in a file not applied yet.
func checkPendingLead(t *testing.T, tool *sdk.Tool, res *sdk.CallToolResult, text string) {
	t.Helper()
	first := firstLine(text)
	if !repliesThroughReply(tool) {
		if !strings.HasPrefix(first, leadIncomplete) {
			t.Errorf("[%s] a whole-index answer while an update is part way must lead %s; first line = %q",
				checkPending, leadIncomplete, first)
		}
		return
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var r struct {
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	_ = json.Unmarshal(raw, &r)
	for _, it := range r.Items {
		if it.Path == contractPendingPath {
			if !strings.Contains(first, "not yet applied") {
				t.Errorf("[%s] the answer names %s, which an update has not applied, but its first line does not say so: %q",
					checkPending, contractPendingPath, first)
			}
			return
		}
	}
}

// wrongTyped gives every property the input schema declares a value of the
// wrong type, keeping the front door's action so the call reaches the action.
func wrongTyped(tool *sdk.Tool, valid map[string]any) map[string]any {
	out := map[string]any{}
	raw, _ := json.Marshal(tool.InputSchema)
	var s struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
	}
	_ = json.Unmarshal(raw, &s)
	for name, p := range s.Properties {
		types := fmt.Sprint(p.Type)
		switch {
		case strings.Contains(types, "string"):
			out[name] = 12345
		case strings.Contains(types, "integer"), strings.Contains(types, "number"):
			out[name] = "not-a-number"
		case strings.Contains(types, "boolean"):
			out[name] = "not-a-bool"
		case strings.Contains(types, "array"):
			out[name] = "not-an-array"
		default:
			out[name] = []any{1}
		}
	}
	if a, ok := valid["action"]; ok {
		out["action"] = a
	}
	return out
}

var (
	// errSubject is the argument list an invalid_argument message opens with:
	// "name must not be empty", "from and to must both be non-empty".
	errSubject = regexp.MustCompile(`^([a-z_]+(?:(?:, | and | or )[a-z_]+)*) (?:must|is required|are required)`)
	// errPass is an argument a hint asks for by its quoted name.
	errPass = regexp.MustCompile(`Pass (?:both )?'([a-z_]+)'(?: and '([a-z_]+)')?`)
)

// checkErrorNamesArgs fails when an invalid_argument error asks for an
// argument the tool does not take: the caller cannot act on it.
func checkErrorNamesArgs(t *testing.T, tool *sdk.Tool, args map[string]any, text string) {
	t.Helper()
	if !strings.Contains(text, "error_code: invalid_argument") {
		return
	}
	raw, _ := json.Marshal(tool.InputSchema)
	var s struct {
		Properties map[string]any `json:"properties"`
	}
	_ = json.Unmarshal(raw, &s)
	var named []string
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "error_code: ") && i+1 < len(lines) {
			if m := errSubject.FindStringSubmatch(lines[i+1]); m != nil {
				named = append(named, regexp.MustCompile(`, | and | or `).Split(m[1], -1)...)
			}
		}
		if strings.HasPrefix(line, "hint: ") {
			for _, m := range errPass.FindAllStringSubmatch(line, -1) {
				named = append(named, m[1])
				if m[2] != "" {
					named = append(named, m[2])
				}
			}
		}
	}
	for _, n := range named {
		if _, ok := s.Properties[n]; !ok {
			t.Errorf("[%s] %v: the error asks for %q, which %s does not take:\n%s",
				checkBadArgs, args, n, tool.Name, clipRunes(text, 400))
		}
	}
}

// zeroRequired gives every required property its zero value, which passes the
// input schema and so reaches the handler, keeping the front door's action.
func zeroRequired(tool *sdk.Tool, valid map[string]any) map[string]any {
	out := map[string]any{}
	raw, _ := json.Marshal(tool.InputSchema)
	var s struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	_ = json.Unmarshal(raw, &s)
	for _, name := range s.Required {
		types := fmt.Sprint(s.Properties[name].Type)
		switch {
		case strings.Contains(types, "string"):
			out[name] = ""
		case strings.Contains(types, "integer"), strings.Contains(types, "number"):
			out[name] = 0
		case strings.Contains(types, "boolean"):
			out[name] = false
		case strings.Contains(types, "array"):
			out[name] = []any{}
		}
	}
	if a, ok := valid["action"]; ok {
		out["action"] = a
	}
	return out
}

// checkOutputSchema validates a result's structured content against the
// output schema the tool declares.
func checkOutputSchema(t *testing.T, tool *sdk.Tool, res *sdk.CallToolResult) {
	t.Helper()
	if tool == nil || tool.OutputSchema == nil {
		return
	}
	if res.StructuredContent == nil {
		t.Errorf("[%s] the tool declares an output schema but returned no structured content", checkSchema)
		return
	}
	raw, _ := json.Marshal(tool.OutputSchema)
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Errorf("[%s] output schema does not parse: %v", checkSchema, err)
		return
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Errorf("[%s] output schema does not resolve: %v", checkSchema, err)
		return
	}
	body, _ := json.Marshal(res.StructuredContent)
	var instance any
	_ = json.Unmarshal(body, &instance)
	if err := resolved.Validate(instance); err != nil {
		t.Errorf("[%s] structured content does not match the declared output schema: %v\n%s",
			checkSchema, err, clipRunes(string(body), 400))
	}
}
