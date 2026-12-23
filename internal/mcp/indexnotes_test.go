package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// metadataOf is the part of an answer above SOURCE EVIDENCE: GraphLume's own
// statement about the answer.
func metadataOf(text string) string {
	meta, _, _ := strings.Cut(text, "=== "+sectionEvidence+" ===")
	return meta
}

// graph used to frame its table with no size limit: two hundred wide rows
// went to the agent whole. It now returns through reply, so the server's
// size limit holds.
func TestGraphAnswerIsBounded(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	q := "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 200) " +
		"SELECT x, printf('%.*c', 10000, 'a') AS wide FROM c"
	text, res := answer(t, fs.sess, "graph", map[string]any{"query": q, "limit": 200})
	if res.IsError {
		t.Fatalf("graph failed:\n%s", clipRunes(text, 400))
	}
	if limit := DefaultLimits().MaxTotalBytes; len(text) > limit {
		t.Errorf("graph answer is %d bytes, over the %d-byte limit", len(text), limit)
	}
	if !strings.Contains(text, "| x | wide |") {
		t.Errorf("graph answer lost its table header:\n%s", clipRunes(text, 600))
	}
}

// graph answers carry what every other answer carries: provenance in the text
// and the structured envelope.
func TestGraphAnswerCarriesProvenanceAndStructure(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	text, res := answer(t, fs.sess, "graph", map[string]any{"query": "SELECT name FROM symbols ORDER BY name"})
	if !strings.Contains(metadataOf(text), "provenance: ") {
		t.Errorf("graph answer has no provenance line:\n%s", text)
	}
	if res.StructuredContent == nil {
		t.Fatal("graph answer has no structured content")
	}
	raw, _ := json.Marshal(res.StructuredContent)
	for _, key := range []string{`"provenance"`, `"index_revision"`, `"summary"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("structured graph answer lacks %s: %s", key, clipRunes(string(raw), 400))
		}
	}
}

func TestGraphAnswerNotesAPendingUpdate(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChargeSitesPending("other/x.go"))
	text, _ := answer(t, fs.sess, "graph", map[string]any{"query": "SELECT count(*) AS n FROM symbols"})
	if !strings.Contains(text, "1 changed file(s) are not applied yet") {
		t.Errorf("graph answer does not note the pending update:\n%s", text)
	}
}

// structure counts every file, so a part-applied update makes the whole
// answer one that mixes old and new text: its first line says INCOMPLETE.
func TestStructureLeadsIncompleteWhilePending(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChargeSitesPending("other/x.go"))
	text, res := answer(t, fs.sess, "structure", map[string]any{"owners": false})
	if res.IsError {
		t.Fatalf("structure failed:\n%s", text)
	}
	if first := firstLine(text); !strings.HasPrefix(first, leadIncomplete) {
		t.Errorf("first line = %q, want it to start %s", first, leadIncomplete)
	}
	if !strings.Contains(metadataOf(text), "1 changed file(s) are not applied yet") {
		t.Errorf("structure does not note the pending update above the evidence:\n%s", text)
	}
	var rep folderReport
	raw, _ := json.Marshal(res.StructuredContent)
	_ = json.Unmarshal(raw, &rep)
	if !strings.Contains(strings.Join(rep.Notes, "\n"), "not applied yet") {
		t.Errorf("structured structure answer lacks the pending note: %v", rep.Notes)
	}
}

func TestStructureHasNoLeadWhenNothingIsPending(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChargeSites)
	text, _ := answer(t, fs.sess, "structure", map[string]any{"owners": false})
	if strings.HasPrefix(firstLine(text), leadIncomplete) || strings.Contains(text, "not applied yet") {
		t.Errorf("structure warns of a pending update with none:\n%s", text)
	}
}

// A report reads the same index; it says where that index stands, and that an
// update is part way, as every other answer does.
func TestReportCarriesProvenanceAndPendingNote(t *testing.T) {
	parallelTest(t)
	fake := &fakeReports{out: map[string]ReportOutput{}}
	fs := newFullServer(t, seedChargeSitesPending("other/x.go"), withReports(fake))
	text, res := answer(t, fs.sess, "deps", map[string]any{})
	if res.IsError {
		t.Fatalf("deps failed:\n%s", text)
	}
	if first := firstLine(text); !strings.HasPrefix(first, leadIncomplete) {
		t.Errorf("first line = %q, want it to start %s", first, leadIncomplete)
	}
	meta := metadataOf(text)
	if !strings.Contains(meta, "provenance: ") {
		t.Errorf("report has no provenance line above the evidence:\n%s", text)
	}
	if !strings.Contains(meta, "1 changed file(s) are not applied yet") {
		t.Errorf("report does not note the pending update above the evidence:\n%s", text)
	}
	if res.Meta["provenance"] == nil {
		t.Errorf("report result meta has no provenance: %v", res.Meta)
	}
}
