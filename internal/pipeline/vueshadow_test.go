package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

func TestStageVueShadowWritesOnlyUnderTheShadow(t *testing.T) {
	root := t.TempDir()
	comp := filepath.Join(root, "web", "src", "App.vue")
	_ = os.MkdirAll(filepath.Dir(comp), 0o750)
	_ = os.WriteFile(comp, []byte("<script setup lang=\"ts\">\nconst a = 1\n</script>\n"), 0o600)
	written := stageVueShadow(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "web"}})
	shadow := filepath.Join(root, "web", indexer.VueShadowDir)
	want := filepath.Join(shadow, "src", "App.vue.ts")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("mirror missing: %v", err)
	}
	if _, err := os.Stat(comp + ".ts"); !os.IsNotExist(err) {
		t.Fatal("a mirror was written beside the component")
	}
	if _, err := os.Stat(filepath.Join(shadow, indexer.VueShadowMarker)); err != nil {
		t.Fatal("no marker")
	}
	for _, p := range written {
		_ = os.Remove(p)
	}
	pruneVueShadows(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "web"}})
	if _, err := os.Stat(filepath.Join(root, "web", ".graphlume")); !os.IsNotExist(err) {
		t.Fatal("empty shadow directories left in the project")
	}
}

func TestPruneVueShadowsKeepsAUserFile(t *testing.T) {
	root := t.TempDir()
	mine := filepath.Join(root, ".graphlume", "shadow", "notes.txt")
	_ = os.MkdirAll(filepath.Dir(mine), 0o750)
	_ = os.WriteFile(mine, []byte("x"), 0o600)
	pruneVueShadows(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "."}})
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("a file GraphLume did not write was removed")
	}
}
