package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A comparison that finds every file on disk matching the index makes the
// answer current, uncommitted edits included, even when the index was last
// stamped at an earlier commit: its files are HEAD's.
func TestApplyDiskMatchingIsCurrent(t *testing.T) {
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ built, head string }{{"aaaa1111", "aaaa1111"}, {"aaaa1111", "bbbb2222"}, {"", ""}} {
		p := ProvenanceFor(tc.built, tc.head, 0)
		applyDisk(p, DiskState{Compared: true, At: at})
		if p.Freshness != FreshnessCurrent || p.ChangedOnDisk != 0 {
			t.Errorf("%v: freshness %q, changed %d, want current", tc, p.Freshness, p.ChangedOnDisk)
		}
		if !strings.Contains(p.Caveat, "match the index for this answer, uncommitted edits included") ||
			strings.Contains(p.Caveat, "invisible") {
			t.Errorf("%v: caveat %q", tc, p.Caveat)
		}
		if tc.built != tc.head && !strings.Contains(p.Caveat, "last stamped at commit aaaa1111; HEAD is bbbb2222") {
			t.Errorf("%v: the commit difference is not stated: %q", tc, p.Caveat)
		}
	}
}

// Files that differ make it stale, with the count and the first ten named.
func TestApplyDiskDifferingIsStaleAndNamed(t *testing.T) {
	var files []string
	for i := 1; i <= 12; i++ {
		files = append(files, fmt.Sprintf("f%02d.go", i))
	}
	p := ProvenanceFor("aaaa1111", "aaaa1111", 0)
	applyDisk(p, DiskState{Compared: true, Changed: files, At: time.Now()})
	if p.Freshness != FreshnessStale || p.ChangedOnDisk != 12 || len(p.ChangedFiles) != 10 || p.ChangedFiles[9] != "f10.go" {
		t.Fatalf("freshness %q, changed %d, named %v", p.Freshness, p.ChangedOnDisk, p.ChangedFiles)
	}
	if !strings.Contains(p.Caveat, "12 files on disk differ from the index") || !strings.Contains(p.Caveat, "f10.go and 2 more") {
		t.Errorf("caveat %q", p.Caveat)
	}
	text := renderProvenance(p)
	if !strings.Contains(text, "freshness: stale\n") || !strings.Contains(text, "changed since index: 12 files: f01.go, ") ||
		!strings.Contains(text, "f10.go and 2 more\n") {
		t.Errorf("rendered:\n%s", text)
	}

	one := ProvenanceFor("aaaa1111", "bbbb2222", 0)
	applyDisk(one, DiskState{Compared: true, Changed: []string{"a.go"}, At: time.Now()})
	if one.Freshness != FreshnessStale || !strings.Contains(one.Caveat, "1 file on disk differs from the index") ||
		!strings.Contains(one.Caveat, ": a.go;") || !strings.Contains(renderProvenance(one), "changed since index: 1 file: a.go\n") {
		t.Errorf("one file: %q / %q", one.Freshness, one.Caveat)
	}
}

// No comparison: the answer cannot claim to match the files on disk.
func TestApplyDiskNotComparedIsNotCurrent(t *testing.T) {
	p := ProvenanceFor("aaaa1111", "aaaa1111", 0)
	applyDisk(p, DiskState{Why: "the comparison did not finish within 1.5s"})
	if p.Freshness != FreshnessUnknown || !strings.HasPrefix(p.Caveat, "The files on disk were not compared") ||
		!strings.Contains(p.Caveat, "1.5s") {
		t.Errorf("freshness %q, caveat %q", p.Freshness, p.Caveat)
	}
}

type fixedDisk struct {
	state DiskState
	walks *[]bool
}

func (f fixedDisk) DiskState(_ context.Context, walk bool) DiskState {
	if f.walks != nil {
		*f.walks = append(*f.walks, walk)
	}
	return f.state
}

// Every tool call asks the comparer, and an answer resting on a file that
// differs opens UNRELIABLE and names it; the provenance says stale.
func TestAnswersCarryTheDiskComparison(t *testing.T) {
	parallelTest(t)
	var walks []bool
	disk := fixedDisk{state: DiskState{Compared: true, Changed: []string{"svc/flow.go"}, At: time.Now()}, walks: &walks}
	fs := newFullServer(t, seedChain, func(d *Deps) { d.Disk = disk })
	res, err := fs.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "callers", Arguments: map[string]any{"name": "leaf"}})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "freshness: stale") || !strings.Contains(text, "changed since index: 1 file: svc/flow.go") {
		t.Errorf("the answer does not say stale and name the file:\n%s", text)
	}
	if !strings.Contains(text, "UNRELIABLE — 1 file(s) this answer uses changed on disk") {
		t.Errorf("an answer resting on the changed file must open UNRELIABLE:\n%s", text)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), `"changed_on_disk":1`) || !strings.Contains(string(raw), `"changed_files":["svc/flow.go"]`) {
		t.Errorf("structured provenance lacks the files: %s", raw)
	}
	if !strings.Contains(text, staleDiskSignal) {
		t.Errorf("the verdict must say the files differ:\n%s", text)
	}
	if len(walks) != 1 || !walks[0] {
		t.Errorf("comparer asked %v, want once with a walk allowed", walks)
	}
}
