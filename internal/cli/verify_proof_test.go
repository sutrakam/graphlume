package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
)

// --local-proof-only refuses an index whose compiler proof was pulled, so a
// gate can insist that exact means "proved on this runner".
func TestVerifyLocalProofOnlyRefusesPulledProof(t *testing.T) {
	parallelTest(t)
	root := indexedRepo(t)
	if out, err := run(t, root, "verify", "--local-proof-only", "--changed", "shop.go"); err != nil && strings.Contains(err.Error(), "local-proof-only") {
		t.Fatalf("a local index was refused: %v\n%s", err, out)
	}
	if err := proofsource.Save(filepath.Join(root, IndexDir), proofsource.Record{Origin: proofsource.OriginIndexPull, RunID: 5}); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, root, "verify", "--local-proof-only", "--changed", "shop.go")
	if err == nil || !strings.Contains(err.Error(), "run 5") || !strings.Contains(err.Error(), proofsource.Path(filepath.Join(root, IndexDir))) {
		t.Fatalf("want a refusal naming the run and the record, got %v", err)
	}
}
