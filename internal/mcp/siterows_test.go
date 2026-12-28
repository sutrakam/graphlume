package mcp

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func siteItem(name, path string, line int, why string) Item {
	return Item{Kind: "calls", Name: name, Path: path, Line: line, Confidence: "high", Source: "source_code", Why: why}
}

// rowsSection is the text between the INFERRED banner and the next section.
func rowsSection(text string) string {
	_, after, ok := strings.Cut(text, "=== "+sectionInferred+" ===\n")
	if !ok {
		return ""
	}
	rows, _, _ := strings.Cut(after, "\n=== ")
	return rows
}

// A callers answer names a file once for the rows in it, writes one row for a
// caller's several lines, and says "(top level)" for code outside a function
// in a row that names the file. Nothing is dropped: every line of every item
// is in the text.
func TestSiteRowsNameAFileOnceAndListLines(t *testing.T) {
	why := "imported by name from the module that defines it"
	top := registry.FileCallerName("pkg/client_test.ts")
	r := &Response{Summary: "s", groupSites: true, Items: []Item{
		siteItem("main", "examples/a/client.ts", 15, why),
		siteItem("main", "examples/a/client.ts", 60, why),
		siteItem("update", "fastapi/routing.py", 376, why),
		siteItem("serialize", "fastapi/routing.py", 574, "defined in the same file"),
		siteItem("serialize", "fastapi/routing.py", 597, "defined in the same file"),
		siteItem(top, "pkg/client_test.ts", 69, why),
		siteItem(top, "pkg/client_test.ts", 94, why),
		siteItem("solo", "pkg/solo.ts", 3, why),
	}}
	got := rowsSection(r.RenderText())
	want := "all 8 sites: [confidence=high source=source_code]\n" +
		"(*) = " + why + "\n" +
		"- calls main  examples/a/client.ts:15,60  (*)\n" +
		"fastapi/routing.py:\n" +
		"  - calls update  :376  (*)\n" +
		"  - calls serialize  :574,597  (defined in the same file)\n" +
		"- calls (top level)  pkg/client_test.ts:69,94  (*)\n" +
		"- calls solo  pkg/solo.ts:3  (*)\n"
	if got != want {
		t.Errorf("rows:\n%s\nwant:\n%s", got, want)
	}
	if n := rowCount(r.RenderText()); n != len(r.Items) {
		t.Errorf("the text stands for %d sites, the answer has %d", n, len(r.Items))
	}

	// Rows are merged with their neighbours only: the ranking's order holds,
	// so two sites of one caller that are not adjacent stay two rows.
	apart := &Response{Summary: "s", groupSites: true, Items: []Item{
		siteItem("f", "a/one.go", 1, ""), siteItem("g", "b/two.go", 2, ""), siteItem("f", "a/one.go", 9, ""),
	}}
	rows := rowsSection(apart.RenderText())
	if strings.Contains(rows, "1,9") || strings.Count(rows, "a/one.go") != 2 {
		t.Errorf("rows that are not neighbours were merged:\n%s", rows)
	}

	// The same items without the flag render one row each, as every other
	// tool's answer does.
	r.groupSites = false
	if plain := rowsSection(r.RenderText()); strings.Count(plain, "\n- calls ") != 8 || strings.Contains(plain, "(*)") {
		t.Errorf("an ungrouped answer changed:\n%s", plain)
	}
}

// The size model that bounds an answer charges one full row per item
// (inferredLineLen). The grouped text must never be longer than that, or a
// bounded answer could exceed its limit: checked over shapes built to make
// grouping as unprofitable as it gets (short paths, short reasons, pairs).
func TestSiteRowsNeverExceedTheSizeModel(t *testing.T) {
	paths := []string{"a", "b.go", "x/y.go", "internal/pkg/very/long/path/file_test.go"}
	whys := []string{"", "x", "abcd", "imported by name from the module that defines it"}
	names := []string{"f", "caller", ""}
	for seed := 0; seed < 400; seed++ {
		n := 1 + seed%13
		items := make([]Item, 0, n)
		for i := 0; i < n; i++ {
			p := paths[(seed/3+i/(1+seed%3))%len(paths)]
			name := names[(seed+i/2)%len(names)]
			if name == "" {
				name = registry.FileCallerName(p)
			}
			it := siteItem(name, p, 1+i*(1+seed%4), whys[(seed/7+i/(1+seed%5))%len(whys)])
			if seed%11 == 0 && i%2 == 0 {
				it.Confidence = "exact" // a mixed answer tags each row
			}
			items = append(items, it)
		}
		r := &Response{Summary: "s", groupSites: true, Items: items}
		model := 0
		for _, it := range items {
			model += inferredLineLen(it) + 1
		}
		rows := rowsSection(r.RenderText())
		if len(rows) > model {
			t.Fatalf("seed %d: grouped rows are %d bytes, the size model allows %d:\n%s", seed, len(rows), model, rows)
		}
		if got := rowCount(r.RenderText()); got != n {
			t.Fatalf("seed %d: the text stands for %d sites, want %d:\n%s", seed, got, n, rows)
		}
	}
}

// In an answer grouped by file, an evidence block in the same file, at the
// same content hash, as the block above it does not repeat the path and hash.
// Every other answer keeps the full heading on each block.
func TestEvidenceHeadingSaysSameFile(t *testing.T) {
	ex := func(path string, line int, hash string) Item {
		return Item{Kind: "candidate", Name: "f", Path: path, Line: line, ContentHash: hash, Excerpt: fmt.Sprintf("line %d", line)}
	}
	r := &Response{Summary: "s", groupSites: true, Items: []Item{
		ex("gen/a.pb.go", 985, "aaaaaaaaaaaaaaaa"), ex("gen/a.pb.go", 996, "aaaaaaaaaaaaaaaa"),
		ex("gen/b.pb.go", 7, "bbbbbbbbbbbbbbbb"), ex("gen/b.pb.go", 9, "cccccccccccccccc"),
		{Kind: "candidate", Name: "g", Path: "gen/b.pb.go", Line: 11}, // no excerpt
		ex("gen/b.pb.go", 12, "cccccccccccccccc"),
	}}
	text := r.RenderText()
	for _, want := range []string{
		"--- gen/a.pb.go:985 [content_hash=aaaaaaaaaaaaaaaa] ---\nline 985\n",
		"--- (same file):996 ---\nline 996\n",
		"--- gen/b.pb.go:7 [content_hash=bbbbbbbbbbbbbbbb] ---\n",
		// Another version of the file is named in full.
		"--- gen/b.pb.go:9 [content_hash=cccccccccccccccc] ---\n",
		"--- (same file):12 ---\nline 12\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if !strings.Contains(text, untrustedPreamble) {
		t.Error("the evidence lost its preamble")
	}
	r.groupSites = false
	if plain := r.RenderText(); strings.Contains(plain, sameFileHeading) ||
		strings.Count(plain, "--- gen/a.pb.go:") != 2 || strings.Count(plain, "[content_hash=") != 5 {
		t.Errorf("an ungrouped answer's headings changed:\n%s", plain)
	}
	r.groupSites = true
	// Never longer than a full heading per block, which is what the size
	// model charges.
	model := 0
	for _, it := range r.Items {
		model += evidenceBlockLen(it)
	}
	_, ev, _ := strings.Cut(text, untrustedPreamble+"\n")
	if len(ev) > model {
		t.Errorf("evidence is %d bytes, the size model allows %d", len(ev), model)
	}
}

// siteFan gives one function 60 call sites: 20 callers in 20 files, three
// sites each, so the default page ends inside a caller's sites.
func siteFan(b *indexBuilder) {
	b.file("ui/cn.go", "go", 20, fn("cn", 5, 10))
	target := symKey("ui/cn.go", "cn", 5)
	for i := 0; i < 20; i++ {
		path := fmt.Sprintf("ui/c%02d.go", i)
		name := fmt.Sprintf("Component%02d", i)
		b.file(path, "go", 20, fn(name, 3, 14))
		for _, line := range []int{6, 8, 11} {
			b.call(symKey(path, name, 3), target, "cn", "", path, line, model.ConfidenceHigh)
		}
	}
}

var nextCursorRE = regexp.MustCompile(`(?m)^next_cursor: (\S+)`)

// The default page of callers is 25 sites, and following next_cursor reads
// every site exactly once: a row that stands for several sites counts as each
// of them, and a page that ends inside a caller's sites resumes there.
func TestCallersDefaultPageAndCursorReachEverySite(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, siteFan)
	seen := map[string]int{}
	args := map[string]any{"name": "cn"}
	rowRE := regexp.MustCompile(`(?m)^- calls (\S+)  (\S+?):([\d,]+)`)
	for page := 0; ; page++ {
		text, res := answer(t, fs.sess, "callers", args)
		if res.IsError {
			t.Fatal(text)
		}
		if page == 0 {
			if n := rowCount(text); n != siteListDefaultRows {
				t.Fatalf("default page stands for %d sites, want %d:\n%s", n, siteListDefaultRows, text)
			}
			for _, want := range []string{"rows 1-25 of 60", "20 caller(s) of cn", "at 60 call sites", "verdict: incomplete", "all 25 sites: [confidence=high"} {
				if !strings.Contains(text, want) {
					t.Errorf("first page does not say %q:\n%s", want, text)
				}
			}
			if !strings.HasPrefix(firstLine(text), "Rows 1-25 of 60 are shown. ") {
				t.Errorf("a cut page does not lead with the rows it shows: %q", firstLine(text))
			}
		}
		for _, m := range rowRE.FindAllStringSubmatch(text, -1) {
			for _, line := range strings.Split(m[3], ",") {
				seen[m[2]+":"+line]++
			}
		}
		next := nextCursorRE.FindStringSubmatch(text)
		if next == nil {
			break
		}
		if page > 10 {
			t.Fatal("the cursor does not end")
		}
		args = map[string]any{"name": "cn", "cursor": next[1]}
	}
	if len(seen) != 60 {
		t.Errorf("paging reached %d of 60 sites", len(seen))
	}
	for site, n := range seen {
		if n != 1 {
			t.Errorf("site %s was returned %d times", site, n)
		}
	}
	// references pages the same way; limit still reads more at once.
	all, _ := answer(t, fs.sess, "callers", map[string]any{"name": "cn", "limit": 200})
	if n := rowCount(all); n != 60 {
		t.Errorf("limit=200 stands for %d sites, want 60", n)
	}
	refs, _ := answer(t, fs.sess, "references", map[string]any{"name": "cn"})
	if n := rowCount(refs); n != siteListDefaultRows {
		t.Errorf("references' default page stands for %d sites, want %d", n, siteListDefaultRows)
	}
}

// namesakes gives one name four definitions, each longer than the lines a
// namesake is shown by.
func namesakes(b *indexBuilder) {
	for _, dir := range []string{"a", "b", "c", "d"} {
		b.file(dir+"/apply.go", "go", 40, fn("Apply", 3, 30))
	}
	b.file("solo/only.go", "go", 40, fn("Only", 3, 30))
}

// One definition is shown with its body up to the excerpt limit; several
// namesakes are each shown by their opening lines, marked as cut.
func TestDefinitionShowsNamesakesByTheirOpeningLines(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, namesakes)
	blocks := func(text string) []string {
		_, ev, _ := strings.Cut(text, untrustedPreamble+"\n")
		return strings.Split(strings.TrimPrefix(ev, "\n"), "\n\n--- ")
	}
	one, _ := answer(t, fs.sess, "definition", map[string]any{"name": "Only"})
	if b := blocks(one); len(b) != 1 || strings.Count(b[0], "\n") < DefaultLimits().MaxExcerptLines {
		t.Errorf("a single definition is not shown to the excerpt limit:\n%s", one)
	}
	many, _ := answer(t, fs.sess, "definition", map[string]any{"name": "Apply"})
	bs := blocks(many)
	if len(bs) != 4 {
		t.Fatalf("%d evidence blocks, want 4:\n%s", len(bs), many)
	}
	for _, b := range bs {
		lines := strings.Split(strings.TrimRight(b, "\n"), "\n")
		// heading, namesakeExcerptLines of source, the truncation mark
		if len(lines) != namesakeExcerptLines+2 || lines[len(lines)-1] != "… (truncated)" {
			t.Errorf("a namesake is shown by %d lines, want %d and the truncation mark:\n%s", len(lines)-2, namesakeExcerptLines, b)
		}
	}
	if !strings.Contains(firstLine(many), "Pass path and line to see one") {
		t.Errorf("first line does not say how to see one: %q", firstLine(many))
	}
	picked, _ := answer(t, fs.sess, "definition", map[string]any{"name": "Apply", "path": "b/apply.go"})
	if b := blocks(picked); len(b) != 1 || strings.Count(b[0], "\n") < DefaultLimits().MaxExcerptLines {
		t.Errorf("the one picked by path is not shown to the excerpt limit:\n%s", picked)
	}
}
