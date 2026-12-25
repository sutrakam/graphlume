package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sutrakam/graphlume/internal/indexer"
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

// A repository can carry a link where the shadow or its marker goes; nothing
// outside the repository is created or emptied through it.
func TestStageVueShadowDoesNotWriteThroughALink(t *testing.T) {
	for _, at := range []string{".graphlume", ".graphlume/shadow", ".graphlume/shadow/" + indexer.VueShadowMarker} {
		root, outside := t.TempDir(), t.TempDir()
		_ = os.WriteFile(filepath.Join(root, "App.vue"), []byte("<script setup lang=\"ts\">\nconst a = 1\n</script>\n"), 0o600)
		target := outside
		if filepath.Base(at) == indexer.VueShadowMarker {
			target = filepath.Join(outside, "mine")
			_ = os.WriteFile(target, []byte("mine"), 0o600)
		}
		link := filepath.Join(root, filepath.FromSlash(at))
		_ = os.MkdirAll(filepath.Dir(link), 0o750)
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		stageVueShadow(root, []indexer.Project{{Language: indexer.LangTypeScript, Dir: "."}})
		entries, err := os.ReadDir(outside)
		if err != nil {
			t.Fatal(err)
		}
		if target == outside {
			if len(entries) != 0 {
				t.Errorf("link at %s: %d entries were written outside the repository", at, len(entries))
			}
		} else if b, _ := os.ReadFile(target); string(b) != "mine" {
			t.Errorf("link at %s: the file outside holds %q", at, b)
		}
	}
}
