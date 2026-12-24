package mcp

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// compactSchemaTokens is the compact profile's schema cost as `graphlume tool
// list --profile compact` measured it on GraphLume's own repository after
// skeleton and handoff joined the front door (868 before) and changes,
// implementations and compress_diff were named in its action list (980 before) and the batch action's items argument joined it (1026 before) and history joined it (1096 before) and writers joined it (1099 before) and outbound joined it (1102 before) and index, status, async and job joined it (1140 before) and flow_verdict and traceback joined its action list (1188 before) and gates and flows_to joined it (1223 before) and shape_check and api_impact joined it (1228 before) and compat joined its action list (1238 before) and pack joined it with its files and symbols arguments (1264 before) and its description gained one example call per action while the action argument stopped listing the actions (1362 before) and read_symbol and sandbox_query joined it with sandbox_id (1414 before). It is the bound,
// with no allowance: the front door exists to be small, and any growth is a
// decision to re-measure, write down here and in the docs, not drift.
const compactSchemaTokens = 1468

// TestProfileSchemaTokenBudget holds the compact profile to one tool and to
// its measured schema cost. Every exposed schema rides on every request an
// agent makes, so this is the figure the compact profile is chosen for.
func TestProfileSchemaTokenBudget(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	ctx := context.Background()
	inv, err := fs.srv.NewInvoker(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()
	tools, err := inv.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "graphlume" {
		t.Fatalf("compact exposes %d tools, want the front door alone", len(tools))
	}
	if got := tools[0].EstimatedTokens; got > compactSchemaTokens {
		t.Fatalf("the compact profile's schema costs %d tokens, over the measured %d; re-measure with "+
			"'graphlume tool list --profile compact' and update the figure here; TestCompactSchemaFigureInDocs holds the docs to it", got, compactSchemaTokens)
	}
	t.Logf("compact profile: %d tokens of schema", tools[0].EstimatedTokens)
}

// compactFigureDocs are the documents that state the compact profile's
// schema cost, from this package's directory.
var compactFigureDocs = []string{
	"../../README.md", "../../BENCHMARKS.md", "../../docs/CLI.md", "../../docs/reference/cli.md", // publish: private path
	"../../docs/ROADMAP.md", "../../docs/USER_GUIDE.md", "../../docs/reference/mcp-tools.md",
	"../../llms.txt", "../../llms-install.md", "../../llms-full.txt", // publish: private path
}

// compactFigureRes find the compact profile's token figure the ways the
// documents state it: "front-door tool of about 1,410 tokens", "router tool,
// about 1,410 tokens", and BENCHMARKS.md's "**1,410 tokens** (`compact`)" and
// its table row.
var compactFigureRes = []*regexp.Regexp{
	regexp.MustCompile(`(?:front-door|front door|router)[^|.]{0,60}?(?:about|~) ?([0-9][0-9,]*) tokens`),
	regexp.MustCompile(`\*\*~?([0-9][0-9,]*) tokens\*\* \(` + "`compact`" + `\)`),
	regexp.MustCompile("`compact` \\| 1 \\([^|]*\\| \\*\\*~?([0-9][0-9,]*) tokens"),
}

// TestCompactSchemaFigureInDocs holds every document's figure for the
// compact profile to the schema cost the server measures now, within 3%, so
// the figure is re-stated when the front door grows rather than left behind.
func TestCompactSchemaFigureInDocs(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	ctx := context.Background()
	inv, err := fs.srv.NewInvoker(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()
	tools, err := inv.Tools(ctx)
	if err != nil || len(tools) != 1 {
		t.Fatalf("compact tools: %v %v", tools, err)
	}
	measured := float64(tools[0].EstimatedTokens)
	for _, path := range compactFigureDocs {
		text, ok := readDoc(t, path)
		if !ok {
			continue
		}
		found := 0
		for _, re := range compactFigureRes {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				n, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
				if err != nil {
					continue
				}
				found++
				if d := float64(n)/measured - 1; d > 0.03 || d < -0.03 {
					t.Errorf("%s says the compact profile costs %d tokens; the server measures %.0f: %q",
						path, n, measured, m[0])
				}
			}
		}
		if found == 0 {
			t.Errorf("%s states no figure for the compact profile", path)
		}
	}
}

// profileCountDocs are the documents that state how many tools a profile
// exposes, from this package's directory.
var profileCountDocs = []string{
	"../../README.md", "../../BENCHMARKS.md", "../../docs/USER_GUIDE.md",
	"../../docs/guides/protocols.md", "../../llms-install.md", "../../llms.txt",
	"../../docs/CLI.md", "../../docs/reference/cli.md", "../../docs/brand/strings.md", // publish: private path
	"../../llms-full.txt", // publish: private path
}

// profileCountRes find a profile's tool count the ways the documents state
// it: a table row "| `full` | 55 |" (minimal's carries "(default ...)"),
// llms-install.md's "(`--profile full` (55 tools)", the CLI reference's
// "`full` (55 tools", strings.md's "55 (`full`" and "8 tools by default
// (`minimal`)", and a bare "full (55)". Each pattern names its profile and
// count groups, since the prose forms put the number first.
var profileCountRes = []*regexp.Regexp{
	regexp.MustCompile("`(?P<p>minimal|standard|full)`(?: \\(default[^)]*\\))? \\| (?P<n>[0-9]+)"),
	regexp.MustCompile(`--profile (?P<p>standard|full) \((?P<n>[0-9]+) tools`),
	regexp.MustCompile("`(?P<p>minimal|standard|full)` \\((?P<n>[0-9]+) tools"),
	regexp.MustCompile("(?:^|[^0-9,.])(?P<n>[0-9]+)(?: tools)?(?: by default)? \\(`(?P<p>minimal|standard|full)`"),
	regexp.MustCompile(`\b(?P<p>minimal|standard|full) \((?P<n>[0-9]+)[,)]`),
}

// profileCountMatches returns (profile, count) for every match of re.
func profileCountMatches(re *regexp.Regexp, text string) [][2]string {
	var out [][2]string
	pi, ni := re.SubexpIndex("p"), re.SubexpIndex("n")
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		out = append(out, [2]string{m[pi], m[ni]})
	}
	return out
}

// readDoc reads a document named from this package's directory. The public
// export leaves out the generated full-text llms file and the reference copy
// of the CLI guide (the publish exclude list), so a missing one is skipped.
func readDoc(t *testing.T, path string) (string, bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) && (strings.HasSuffix(path, "llms-full.txt") || strings.HasSuffix(path, "reference/cli.md")) { // publish: private path
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(raw)), " "), true
}

// TestProfileToolCountsInDocs holds every document's tool count for the
// minimal, standard and full profiles to what the server registers, so a
// tool added to a profile cannot leave 52, 55 and 56 side by side. The full
// profile gains `estate` when an estate is configured; both counts are
// accepted, and the unqualified "N tools in all" is held to the full count.
func TestProfileToolCountsInDocs(t *testing.T) {
	parallelTest(t)
	count := func(id config.MCPProfile, opts ...fullOption) int {
		fs := newFullServer(t, seedChain, append([]fullOption{withProfile(id), withReports(&fakeReports{})}, opts...)...)
		res, err := fs.sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Tools)
	}
	base := map[string]int{
		"minimal":  count(config.MCPMinimal),
		"standard": count(config.MCPStandard),
		"full":     count(config.MCPFull),
	}
	withEst := count(config.MCPFull, withEstate(newFakeEstate()))
	allRe := regexp.MustCompile(`(?:There are|exposes) ([0-9]+) tools in (?:all|four profiles)|([0-9]+) tools in four profiles`)
	for _, path := range profileCountDocs {
		text, ok := readDoc(t, path)
		if !ok {
			continue
		}
		for _, re := range profileCountRes {
			for _, m := range profileCountMatches(re, text) {
				n, _ := strconv.Atoi(m[1])
				if n != base[m[0]] && (m[0] != "full" || n != withEst) {
					t.Errorf("%s says the %s profile has %d tools; the server registers %d (%d with an estate)",
						path, m[0], n, base[m[0]], withEst)
				}
			}
		}
		for _, m := range allRe.FindAllStringSubmatch(text, -1) {
			s := m[1] + m[2]
			if n, _ := strconv.Atoi(s); n != base["full"] {
				t.Errorf("%s says %d tools in all; the full profile registers %d: %q", path, n, base["full"], m[0])
			}
		}
	}
}

// profileSchemaDocs state the schema cost of the minimal, standard and full
// profiles: BENCHMARKS.md's table ("| `full` | 55 (56 over stdio or with an estate) |
// ~19,240 tokens |") and its at-a-glance line ("to 19,240 (`full`)"), and
// the CLI reference's "`full` (55 tools, 56 over stdio or with an estate, ~19.2k tokens)".
var profileSchemaDocs = []string{
	"../../BENCHMARKS.md", "../../docs/CLI.md", "../../docs/reference/cli.md", // publish: private path
}

var profileSchemaRes = []*regexp.Regexp{
	regexp.MustCompile("\\| `(?P<p>minimal|standard|full)`[^|]*\\| [^|]*\\| ~?(?P<n>[0-9][0-9,]*) tokens"),
	regexp.MustCompile("(?P<n>[0-9][0-9,]*) \\(`(?P<p>minimal|standard|full)`\\)"),
	regexp.MustCompile("`(?P<p>minimal|standard|full)` \\([0-9]+ tools[^)~]*~(?P<k>[0-9.]+)k tokens"),
}

// TestProfileSchemaFiguresInDocs holds every stated schema cost of the
// minimal, standard and full profiles to what the server measures, within
// 3%, as TestCompactSchemaFigureInDocs does for compact: BENCHMARKS.md once
// said 14,777 tokens for full on one line and 19,240 on another.
func TestProfileSchemaFiguresInDocs(t *testing.T) {
	parallelTest(t)
	measured := map[string]float64{}
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPStandard, config.MCPFull} {
		fs := newFullServer(t, seedChain, withProfile(p), withReports(&fakeReports{}))
		inv, err := fs.srv.NewInvoker(context.Background(), "cli")
		if err != nil {
			t.Fatal(err)
		}
		tools, err := inv.Tools(context.Background())
		inv.Close()
		if err != nil {
			t.Fatal(err)
		}
		sum := 0
		for _, tl := range tools {
			sum += tl.EstimatedTokens
		}
		measured[string(p)] = float64(sum)
	}
	for _, path := range profileSchemaDocs {
		text, ok := readDoc(t, path)
		if !ok {
			continue
		}
		found := 0
		for _, re := range profileSchemaRes {
			pi, ni, ki := re.SubexpIndex("p"), re.SubexpIndex("n"), re.SubexpIndex("k")
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				var n float64
				if ki >= 0 {
					k, err := strconv.ParseFloat(m[ki], 64)
					if err != nil {
						continue
					}
					n = k * 1000
				} else {
					v, err := strconv.Atoi(strings.ReplaceAll(m[ni], ",", ""))
					if err != nil {
						continue
					}
					n = float64(v)
				}
				found++
				want := measured[m[pi]]
				if d := n/want - 1; d > 0.03 || d < -0.03 {
					t.Errorf("%s says the %s profile's schema costs %.0f tokens; the server measures %.0f: %q", path, m[pi], n, want, m[0])
				}
			}
		}
		if found == 0 {
			t.Errorf("%s states no schema figure for minimal, standard or full", path)
		}
	}
}

// minimalWireBytes is the most the default profile's tools/list may weigh as
// a protocol client receives it from `graphlume serve`: 16,000 bytes, which
// is 4,000 tokens at four bytes a token. Measured at 15,968 against a real
// serve after the descriptions were shortened (18,809 before; 22,577 while
// the profile still advertised an output schema). It is the bound with no
// allowance, as compactSchemaTokens is: an argument or a sentence added to
// one of these eight tools is paid for by every request, so it is a decision
// to re-measure and write down, not drift.
const minimalWireBytes = 16000

// TestMinimalToolListWireBudget holds the default profile's tools/list to
// minimalWireBytes, built as serve builds it: with the project and root
// arguments on every tool, and listed over the protocol, not in process, so
// the figure is what a client's context is charged.
func TestMinimalToolListWireBudget(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPMinimal), textOnlyWire, func(d *Deps) {
		d.Roots = func() []RootInfo { return nil }
		d.RootRouter = &RootRouter{}
	})
	res, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 8 {
		t.Fatalf("minimal lists %d tools, want 8", len(res.Tools))
	}
	for _, tl := range res.Tools {
		raw, err := json.Marshal(tl.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for _, arg := range []string{projectArg, rootArg} {
			if _, ok := schema.Properties[arg]; !ok {
				t.Errorf("%s has no %s argument, so this is not the list serve sends", tl.Name, arg)
			}
		}
		for arg, p := range schema.Properties {
			if strings.TrimSpace(p.Description) == "" {
				t.Errorf("%s: argument %s has no description", tl.Name, arg)
			}
		}
		if tl.OutputSchema != nil {
			t.Errorf("%s advertises an output schema on a text-only profile", tl.Name)
		}
	}
	// What a client reads: each tool as the server encodes it, the commas
	// between them, and the JSON-RPC message around the list, which is 78
	// bytes from a real serve ({"jsonrpc":"2.0","id":2,"result":{"ttlMs":0,
	// "cacheScope":"public","tools":[ ... ]}} and a newline).
	const envelope = 78
	got := envelope + len(res.Tools) - 1
	for _, tl := range res.Tools {
		raw, err := json.Marshal(tl)
		if err != nil {
			t.Fatal(err)
		}
		got += len(raw)
	}
	if got > minimalWireBytes {
		t.Errorf("minimal tools/list is %d bytes on the wire (%d tokens), over %d (%d tokens); shorten a description or re-measure and restate the bound",
			got, got/4, minimalWireBytes, minimalWireBytes/4)
	} else {
		t.Logf("minimal tools/list: %d bytes, about %d tokens", got, got/4)
	}
}
