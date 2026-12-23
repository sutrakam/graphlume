package indexer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTSCommandUsesTheVueShadowStandIn(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{
		"package.json": `{}`, "tsconfig.json": `{"compilerOptions":{"strict":true}}`,
		VueShadowDir + "/" + VueShadowMarker: "", VueShadowDir + "/src/App.vue.ts": "export default {}",
	})
	out := t.TempDir()
	e := &Executor{RunnerKind: RunnerNative}
	p := Project{Language: LangTypeScript, Dir: ".", Markers: []string{"package.json", "tsconfig.json"}}
	cmd, err := e.command(Installed{Indexer: SCIPTypeScript, Path: "/bin/scip-typescript"}, p, "", root, root, out, filepath.Join(out, "ts.scip"))
	if err != nil {
		t.Fatal(err)
	}
	last := cmd.Args[len(cmd.Args)-1]
	if argAfter(cmd.Args, "--cwd") != root || !strings.HasSuffix(last, vueShadowDirSuffix) {
		t.Fatalf("args = %v", cmd.Args)
	}
	b, _ := os.ReadFile(filepath.Join(last, "tsconfig.json"))
	for _, want := range []string{`"extends"`, `"rootDirs"`, filepath.ToSlash(filepath.Join(root, VueShadowDir))} {
		if !strings.Contains(string(b), want) {
			t.Errorf("stand-in lacks %s: %s", want, b)
		}
	}
}
