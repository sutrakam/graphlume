package indexer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readTsconfig(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Same decision as scip-typescript's --infer-tsconfig (inferTsconfig.js in
// 0.3.14): TypeScript sources mean the defaults; JavaScript only means
// allowJs. Written outside the project, so the project is never touched.
func TestWriteInferredTsconfigMatchesUpstreamDecision(t *testing.T) {
	ts := writeFiles(t, t.TempDir(), map[string]string{"src/a.ts": "export const a = 1"})
	out := filepath.Join(t.TempDir(), "web-inferred")
	if err := writeInferredTsconfig(out, ts, ts); err != nil {
		t.Fatal(err)
	}
	m := readTsconfig(t, out)
	if co, _ := m["compilerOptions"].(map[string]any); co["allowJs"] == true {
		t.Fatalf("allowJs set for a TypeScript project: %v", m)
	}
	inc, _ := m["include"].([]any)
	if len(inc) != 1 || inc[0] != filepath.ToSlash(ts)+"/**/*" {
		t.Fatalf("include = %v", inc)
	}
	if _, err := os.Stat(filepath.Join(ts, "tsconfig.json")); !os.IsNotExist(err) {
		t.Fatal("a tsconfig.json was written into the project")
	}

	js := writeFiles(t, t.TempDir(), map[string]string{"index.js": "module.exports = 1"})
	out2 := filepath.Join(t.TempDir(), "js-inferred")
	if err := writeInferredTsconfig(out2, js, js); err != nil {
		t.Fatal(err)
	}
	if co, _ := readTsconfig(t, out2)["compilerOptions"].(map[string]any); co["allowJs"] != true {
		t.Fatal("JavaScript-only project not given allowJs")
	}
}

func TestInferredScanSkipsNodeModules(t *testing.T) {
	js := writeFiles(t, t.TempDir(), map[string]string{"index.js": "1", "node_modules/x/index.d.ts": "export {}"})
	out := filepath.Join(t.TempDir(), "i")
	if err := writeInferredTsconfig(out, js, js); err != nil {
		t.Fatal(err)
	}
	if co, _ := readTsconfig(t, out)["compilerOptions"].(map[string]any); co["allowJs"] != true {
		t.Fatal("a .d.ts under node_modules made a JavaScript project look like TypeScript")
	}
}

func TestNativeTSCommandUsesOutOfTreeInferredConfig(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{"package.json": `{}`, "a.ts": "export {}"})
	out := t.TempDir()
	e := &Executor{RunnerKind: RunnerNative}
	p := Project{Language: LangTypeScript, Dir: ".", Markers: []string{"package.json"}}
	cmd, err := e.command(Installed{Indexer: SCIPTypeScript, Path: "/bin/scip-typescript"}, p, "", root, root, out, filepath.Join(out, "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if hasArg(cmd.Args, "--infer-tsconfig") || argAfter(cmd.Args, "--cwd") != root || !strings.HasSuffix(cmd.Args[len(cmd.Args)-1], inferredDirSuffix) {
		t.Fatalf("args = %v", cmd.Args)
	}
}

func TestDockerTSCommandUsesContainerPaths(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{"frontend/package.json": `{}`, "frontend/a.ts": "export {}"})
	out := t.TempDir()
	e := &Executor{Runner: newFakeRunner("docker"), RunnerKind: RunnerDocker}
	p := Project{Language: LangTypeScript, Dir: "frontend", Markers: []string{"package.json"}}
	cmd, err := e.dockerNodeCommand(Installed{Indexer: SCIPTypeScript, Image: "img@sha256:x"}, p, "frontend", root, out, filepath.Join(out, "ts.scip"))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd.Args, " ")
	if strings.Contains(joined, "--infer-tsconfig") || !strings.Contains(joined, "--cwd /work/frontend") {
		t.Fatalf("args = %s", joined)
	}
	b, _ := os.ReadFile(filepath.Join(out, slugFor(p)+inferredDirSuffix, "tsconfig.json"))
	if !strings.Contains(string(b), `"/work/frontend/**/*"`) {
		t.Fatalf("tsconfig = %s", b)
	}
}

// The docker runner mounts the checkout read-only, so scip-typescript's own
// --infer-tsconfig, which writes tsconfig.json into the project, cannot run
// there. When the inferred tsconfig cannot be written to the output mount,
// the command is refused rather than built to fail inside the container.
func TestDockerTSCommandWithoutInferredTsconfigIsRefused(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{"frontend/package.json": `{}`, "frontend/a.ts": "export {}"})
	out := t.TempDir()
	p := Project{Language: LangTypeScript, Dir: "frontend", Markers: []string{"package.json"}}
	// A file where the inferred tsconfig's directory goes makes the write fail.
	if err := os.WriteFile(filepath.Join(out, slugFor(p)+inferredDirSuffix), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &Executor{Runner: newFakeRunner("docker"), RunnerKind: RunnerDocker}
	cmd, err := e.dockerNodeCommand(Installed{Indexer: SCIPTypeScript, Image: "img@sha256:x"}, p, "frontend", root, out, filepath.Join(out, "ts.scip"))
	if err == nil {
		t.Fatalf("command built against a read-only checkout: %s", strings.Join(cmd.Args, " "))
	}
	if hasArg(cmd.Args, "--infer-tsconfig") {
		t.Fatalf("args = %v", cmd.Args)
	}
}
