package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// `index pull --force` and `snapshot pull` rename a new index.db over the one
// a running server opened. The next answer must come from the new file.
func TestAnswersComeFromAnIndexInstalledWhileServing(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root, inv := editSession(t, false)
	if _, p := ask(t, inv, "symbol", `{"name":"Alpha"}`); len(p.Items) == 0 {
		t.Fatal("Alpha not found in the index the server opened")
	}

	other := indexedRepo(t) // defines Save and Create
	art := exportTo(t, other)
	raw, err := os.ReadFile(filepath.Join(art, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	candidate := filepath.Join(root, ".graphlume", "candidate.db")
	if err := os.WriteFile(candidate, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installIndex(context.Background(), candidate, dbPath); err != nil {
		t.Fatalf("install: %v", err)
	}

	if _, p := ask(t, inv, "symbol", `{"name":"Save"}`); len(p.Items) == 0 {
		t.Fatal("the answer still comes from the index that was replaced")
	}
	if _, p := ask(t, inv, "symbol", `{"name":"Alpha"}`); len(p.Items) != 0 {
		t.Fatalf("Alpha, only in the old index, is still answered: %+v", p.Items)
	}
}
