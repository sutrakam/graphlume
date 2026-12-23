package indexer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFixesForSeparatesSafeFromPrinted(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(ToolchainDirEnv, t.TempDir())
	ts, _ := PinFor(LangTypeScript)
	java, _ := PinFor(LangJava)
	plan := Plan{Steps: []Step{
		{Project: Project{Language: LangTypeScript}, Indexer: SCIPTypeScript, Pin: ts, NeedsProvision: true},
		{Project: Project{Language: LangJava}, Indexer: SCIPJava, Pin: java, Blocked: true, NeedsBuildConsent: true, Reason: "runs the build"},
		{Project: Project{Language: LangPython}, Indexer: SCIPPython, MissingTools: []Tool{ToolNode}},
	}}
	fixes := FixesFor(plan)
	var safe, printed int
	for _, f := range fixes {
		if f.Safe {
			safe++
			if f.Kind != FixInstallPin || f.Indexer != SCIPTypeScript {
				t.Errorf("unexpected safe fix %+v", f)
			}
		} else {
			printed++
		}
	}
	if safe != 1 || printed < 2 {
		t.Fatalf("fixes = %+v", fixes)
	}
}

func TestStalePartialToolchainsAreFound(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(ToolchainDirEnv, dir)
	_ = os.MkdirAll(filepath.Join(dir, "scip-typescript@0.3.14.partial-123"), 0o750)
	_ = os.MkdirAll(filepath.Join(dir, "scip-typescript@0.3.14"), 0o750)
	got := stalePartials()
	if len(got) != 1 || filepath.Base(got[0]) != "scip-typescript@0.3.14.partial-123" {
		t.Fatalf("partials = %v", got)
	}
}
