package context

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A word that only a file without definitions holds is not proof enough for a
// pack, and the answer must still say where it is: "nothing exists" would be
// false.
func TestAnEmptyPackNamesTheFilesThatHoldTheWords(t *testing.T) {
	root := t.TempDir()
	for rel, body := range map[string]string{
		"main.go":           "package main\n\nfunc main() {}\n",
		"ops/onto.ttl":      "@prefix ex: <http://ex.org/> .\nex:zqledgerterm a ex:Class .\n",
		"ops/notes.txt":     "The zqledgerterm class is described here.\n",
		"secrets/notes.txt": "zqledgerterm\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg, g, runID := indexFixture(t, root)
	assemble := func(task string) Pack {
		t.Helper()
		pack, err := NewAssembler().Assemble(context.Background(), reg, g, runID, Request{Task: task})
		if err != nil {
			t.Fatal(err)
		}
		return pack
	}

	pack := assemble("zqledgerterm")
	notes := strings.Join(pack.Notes, "\n")
	if len(pack.Items) != 0 || len(pack.TextMatches) != 2 {
		t.Fatalf("items %d, text matches %v; want none and the two files that hold the word", len(pack.Items), pack.TextMatches)
	}
	for _, want := range []string{"ops/onto.ttl", "ops/notes.txt"} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes do not name %s:\n%s", want, notes)
		}
	}
	for _, bad := range []string{"does not exist", "no file matched", "secrets/"} {
		if strings.Contains(notes, bad) {
			t.Errorf("the notes say %q:\n%s", bad, notes)
		}
	}

	pack = assemble("zqabsentterm")
	if notes = strings.Join(pack.Notes, "\n"); len(pack.TextMatches) != 0 || !strings.Contains(notes, "Nothing in this index matched") {
		t.Errorf("a word no file holds: text matches %v, notes:\n%s", pack.TextMatches, notes)
	}
}
