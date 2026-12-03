package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

func TestDoctorStagedCheckWarnsOnLeftovers(t *testing.T) {
	root := t.TempDir()
	cache := t.TempDir()
	t.Setenv(pipeline.SCIPCacheEnv, cache)
	if c := stagedFilesCheck(root); c.Status != "ok" {
		t.Fatalf("clean repo: %+v", c)
	}
	dir := cache
	_ = os.WriteFile(filepath.Join(dir, "staged-files.json"), []byte(`[{"path":"`+filepath.ToSlash(filepath.Join(root, "x.vue.ts"))+`","sha256":"00"}]`), 0o600)
	_ = os.WriteFile(filepath.Join(root, "x.vue.ts"), []byte("y"), 0o600)
	if c := stagedFilesCheck(root); c.Status != "warn" || c.Remedy == "" {
		t.Fatalf("leftover not reported: %+v", c)
	}
}
