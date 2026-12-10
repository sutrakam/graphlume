package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSwapStagingRefusesUnfinishedBuild(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	if err := os.WriteFile(dbPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SwapStaging(dbPath); err == nil {
		t.Fatal("swapped with no staging index")
	}
	staging, err := PrepareStaging(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging+"-wal", []byte("pages"), 0o600); err != nil {
		t.Fatal(err)
	}
	gen := CurrentGeneration(dbPath)
	if err := SwapStaging(dbPath); err == nil {
		t.Fatal("swapped a staging index whose log still holds pages")
	}
	if gen.Replaced() {
		t.Fatal("a refused swap replaced the index")
	}

	// A fresh build clears the leftovers; the old index's log goes with the swap.
	if staging, err = PrepareStaging(dbPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staging + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("PrepareStaging left the old staging log: %v", err)
	}
	if err := os.WriteFile(staging, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", []byte("old log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SwapStaging(dbPath); err != nil {
		t.Fatal(err)
	}
	if !gen.Replaced() {
		t.Fatal("the swap did not register as a new generation")
	}
	if got, _ := os.ReadFile(dbPath); string(got) != "new" { //nolint:gosec // test file
		t.Fatalf("index holds %q after the swap", got)
	}
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("the old index's log survived the swap: %v", err)
	}
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Fatalf("the staging file survived the swap: %v", err)
	}
}
