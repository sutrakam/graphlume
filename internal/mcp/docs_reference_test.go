package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/config"
)

// toolReference is docs/reference/mcp-tools.md.
func toolReference(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "mcp-tools.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestToolReferenceMatchesTheServer holds the reference page to what the
// server registers: which tools exist, how many each profile exposes, which
// profile first exposes each, and every argument each takes.
//
// The page said "standard: All 18" and "full: All 18" while the full profile
// registered 25, listed seven tools in a table with no parameter descriptions,
// and gave impact a default its code does not have. Nothing failed,
// because nothing compared the two.
func TestToolReferenceMatchesTheServer(t *testing.T) {
	parallelTest(t)
	page := toolReference(t)

	type profile struct {
		id    config.MCPProfile
		label string
		tools map[string]map[string]bool // tool -> argument name -> required
	}
	profiles := []*profile{
		{id: config.MCPMinimal, label: "minimal"},
		{id: config.MCPStandard, label: "standard"},
		{id: config.MCPFull, label: "full"},
	}
	for _, p := range profiles {
		// With an estate and a report runner configured, so the page
		// documents every tool a profile can expose, estate and the report
		// tools included.
		fs := newFullServer(t, seedChain, withProfile(p.id), withEstate(newFakeEstate()), withReports(&fakeReports{}))
		res, err := fs.sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf("list tools on %s: %v", p.label, err)
		}
		p.tools = map[string]map[string]bool{}
		for _, tool := range res.Tools {
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
				Required   []string                   `json:"required"`
			}
			if err := json.Unmarshal(raw, &schema); err != nil {
				t.Fatal(err)
			}
			args := map[string]bool{}
			for name := range schema.Properties {
				args[name] = false
			}
			for _, name := range schema.Required {
				args[name] = true
			}
			p.tools[tool.Name] = args
		}

		// The count the page states for this profile.
		row := regexp.MustCompile("(?m)^\\| `" + p.label + "`[^|]*\\| (\\d+):").FindStringSubmatch(page)
		if row == nil {
			t.Errorf("the profile table has no row stating a tool count for %q", p.label)
			continue
		}
		if want := fmt.Sprintf("%d", len(p.tools)); row[1] != want {
			t.Errorf("the page says the %s profile exposes %s tools; the server registers %s",
				p.label, row[1], want)
		}
	}

	firstProfile := func(tool string) string {
		for _, p := range profiles {
			if _, ok := p.tools[tool]; ok {
				return p.label
			}
		}
		return ""
	}

	full := profiles[2].tools
	for tool, args := range full {
		// One row in the tools table, naming the profile that first exposes it.
		row := regexp.MustCompile("(?m)^\\| `" + tool + "` \\| ([a-z]+)[^|]*\\| ([^|]*) \\|").FindStringSubmatch(page)
		if row == nil {
			t.Errorf("tool %q is registered and has no row in the tools table", tool)
			continue
		}
		if want := firstProfile(tool); row[1] != want {
			t.Errorf("the page lists %q under profile %q; it is first exposed by %q", tool, row[1], want)
		}

		// One section, documenting exactly the arguments the schema has.
		heading := "### `" + tool + "`\n"
		start := strings.Index(page, heading)
		if start < 0 {
			t.Errorf("tool %q has no section under Parameters", tool)
			continue
		}
		section := page[start+len(heading):]
		if end := strings.Index(section, "\n### "); end >= 0 {
			section = section[:end]
		}
		if end := strings.Index(section, "\n## "); end >= 0 {
			section = section[:end]
		}
		documented := map[string]bool{} // argument -> documented as required
		for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| [a-z/]+ \\| (yes|no) \\|").FindAllStringSubmatch(section, -1) {
			documented[m[1]] = m[2] == "yes"
		}
		for arg, required := range args {
			req, ok := documented[arg]
			if !ok {
				t.Errorf("%s takes %q, which its section does not document", tool, arg)
			} else if req != required {
				t.Errorf("the page says %s argument %q is required=%v; the schema says required=%v", tool, arg, req, required)
			}
			if !strings.Contains(row[2], "`"+arg+"`") {
				t.Errorf("%s takes %q, which its row in the tools table does not list", tool, arg)
			}
		}
		for arg := range documented {
			if _, ok := args[arg]; !ok {
				t.Errorf("the page documents %s argument %q, which the tool does not take", tool, arg)
			}
		}
	}

	// And nothing documented that is not registered.
	for _, m := range regexp.MustCompile("(?m)^### `([a-z_]+)`$").FindAllStringSubmatch(page, -1) {
		if _, ok := full[m[1]]; !ok {
			t.Errorf("the page has a section for %q, which the server does not register", m[1])
		}
	}
}

// TestExportedTableIsDocumented keeps the page's copy of the one table that
// says where the index's exported flag can be trusted in step with the table.
func TestExportedTableIsDocumented(t *testing.T) {
	parallelTest(t)
	page := toolReference(t)
	start := strings.Index(page, "| Language | Why the flag is trusted |")
	if start < 0 {
		t.Fatal("docs/reference/mcp-tools.md has no table of languages whose exported flag is trusted")
	}
	table := page[start:]
	if end := strings.Index(table, "\n\n"); end >= 0 {
		table = table[:end]
	}
	var documented []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_0-9]+)` \\|").FindAllStringSubmatch(table, -1) {
		documented = append(documented, m[1])
	}
	want := capability.ExportedFlagTrustedLanguages()
	if strings.Join(documented, ",") != strings.Join(want, ",") {
		t.Errorf("the page lists %v as languages whose exported flag is trusted; the table in "+
			"internal/capability/exported.go is %v", documented, want)
	}
	for _, lang := range want {
		if !capability.ExportedKnown(lang, "") {
			t.Errorf("%s is in the table and ExportedKnown denies it", lang)
		}
	}
	for _, lang := range []string{"java", "typescript", "tsx", "javascript", "python", "kotlin", "c_sharp", "rust", ""} {
		if capability.ExportedKnown(lang, "a/b.x") {
			t.Errorf("ExportedKnown(%q) is true; the index derives that flag from the first letter of the name", lang)
		}
	}
	if !capability.ExportedKnown("", "pkg/a.go") {
		t.Error("a Go file with no recorded language should still be recognised by its extension")
	}
}

// TestSkeletonClaimsOnlyMeasuredReductions: the description shipped to agents
// and the reference page promised "70-90% token reduction". Measured on this
// repository it ranges from 0% (Markdown and YAML pass through unchanged) to
// about 80% (a Go file that is mostly bodies). Every answer reports its own
// measured reduction; the description must not promise a range.
func TestSkeletonClaimsOnlyMeasuredReductions(t *testing.T) {
	parallelTest(t)
	desc := toolDescriptions()["skeleton"]
	page := toolReference(t)
	start := strings.Index(page, "### `skeleton`\n")
	if start < 0 {
		t.Fatal("docs/reference/mcp-tools.md has no skeleton section")
	}
	section := page[start:]
	if end := strings.Index(section[1:], "\n### "); end >= 0 {
		section = section[:end+1]
	}
	row := regexp.MustCompile("(?m)^\\| `skeleton` \\|.*$").FindString(page)
	promise := regexp.MustCompile(`\d+\s*[-–]\s*\d+\s*%|achieve`)
	for where, text := range map[string]string{"tool description": desc, "reference section": section, "reference row": row} {
		if promise.MatchString(text) {
			t.Errorf("the skeleton %s promises a reduction it does not measure: %q", where, promise.FindString(text))
		}
	}
	for where, text := range map[string]string{"tool description": desc, "reference section": section} {
		if !strings.Contains(text, "unchanged") {
			t.Errorf("the skeleton %s must say formats it cannot prune pass through unchanged", where)
		}
	}
}

// TestReadmeAndGuideStateTheToolCounts: README.md and the user guide said 42
// tools and "full | 42" after the full profile had grown to 48 (prompt,
// handoff, taint, skeleton, precheck and scope). Their per-profile rows and
// the totals they state are held to what the server registers as the CLI
// serves it (report tools on, no estate).
func TestReadmeAndGuideStateTheToolCounts(t *testing.T) {
	parallelTest(t)
	count := map[string]int{}
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPStandard, config.MCPFull} {
		fs := newFullServer(t, seedChain, withProfile(p), withReports(&fakeReports{}))
		res, err := fs.sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		count[string(p)] = len(res.Tools)
	}
	full := count[string(config.MCPFull)]
	for _, rel := range []string{"README.md", filepath.Join("docs", "USER_GUIDE.md")} {
		raw, err := os.ReadFile(filepath.Join("..", "..", rel))
		if err != nil {
			t.Fatal(err)
		}
		page := string(raw)
		for profile, n := range count {
			row := regexp.MustCompile("(?m)^\\| `" + profile + "` \\| (\\d+) \\|").FindStringSubmatch(page)
			if row == nil {
				t.Errorf("%s has no profile row for %s", rel, profile)
				continue
			}
			if row[1] != fmt.Sprint(n) {
				t.Errorf("%s says the %s profile has %s tools; the server registers %d", rel, profile, row[1], n)
			}
		}
		for _, m := range regexp.MustCompile(`(\d+) tools in (?:four profiles|all)`).FindAllStringSubmatch(page, -1) {
			if m[1] != fmt.Sprint(full) {
				t.Errorf("%s says %q; the full profile registers %d", rel, m[0], full)
			}
		}
		// The README's badge and its evidence table state the count too; the
		// badge said 49 after the full profile reached 50.
		for _, m := range regexp.MustCompile(`badge/MCP-(\d+)_tools|\x60full\x60 (\d+),`).FindAllStringSubmatch(page, -1) {
			if got := m[1] + m[2]; got != fmt.Sprint(full) {
				t.Errorf("%s says %q; the full profile registers %d", rel, m[0], full)
			}
		}
	}
}
