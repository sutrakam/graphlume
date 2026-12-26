package registry

import (
	"strings"
	"testing"
)

// TestDirtyFileFiguresReadTheNamedFilesOnly: a reader recounts the files an
// update left dirty on every answer that states the run's figures, so the
// scoped counts must start from the named files. They read every edge and
// every reference of the run and kept the named files' rows, which made
// each explore call on a 3,300-file index recount the whole run three times.
func TestDirtyFileFiguresReadTheNamedFilesOnly(t *testing.T) {
	defs := explain(t, scopedFileDefinitionsSQL(3), 1, 10, 11, 12)
	if !strings.Contains(defs, "SEARCH s USING INDEX idx_symbols_file_name (file_id=?)") {
		t.Errorf("the definition counts do not read the named files alone:\n%s", defs)
	}

	edges := explain(t, scopedFileEdgesSQL(3), 1, 10, 11, 12)
	first := strings.SplitN(edges, "\n", 2)[0]
	if !strings.Contains(first, "SEARCH s USING COVERING INDEX idx_symbols_file_name (file_id=?)") {
		t.Errorf("the edge counts do not start from the named files' symbols:\n%s", edges)
	}
	if !strings.Contains(edges, "SEARCH e USING COVERING INDEX edges_identity (index_run_id=? AND src_id=?)") {
		t.Errorf("the edge counts do not look the edges up by source:\n%s", edges)
	}

	refs := explain(t, scopedFileRefsSQL(3), 1, 10, 11, 12)
	if !strings.Contains(refs, "SEARCH symbol_references USING INDEX idx_refs_file_line (file_id=?)") {
		t.Errorf("the reference counts do not read the named files alone:\n%s", refs)
	}
}
