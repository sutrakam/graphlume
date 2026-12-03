package cli

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

func TestBuildQuestionAcceptsCIOnly(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	var installed []indexer.Install
	prev := setupProvision
	setupProvision = func(_ context.Context, _ indexer.Plan, ins []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		installed = append(installed, ins...)
		return nil, nil
	}
	t.Cleanup(func() { setupProvision = prev })

	pin, _ := indexer.PinFor(indexer.LangJava)
	it := indexer.SetupItem{
		Key: "build:java:.", Kind: indexer.SetupBuildConsent, Language: "Java", Question: "Index Java?",
		Install: &indexer.Install{Indexer: pin.Indexer, Language: indexer.LangJava, Pin: pin},
	}
	var out lockedBuffer
	g := &Global{cfg: config.Config{RepoRoot: root}}
	s := &guidedSetup{ctx: context.Background(), g: g, cfg: g.cfg, out: &out, configPath: cfgPath,
		in: bufio.NewReader(strings.NewReader("c\n")), interactive: true,
		declined: map[string]bool{}, present: map[string]bool{}}
	s.offer(it)

	if len(installed) != 0 {
		t.Fatalf("a CI-only answer installed %+v locally", installed)
	}
	if g.cfg.RepoBuildAllowed("java") {
		t.Fatal("a CI-only answer was recorded as consent to build here")
	}
	if !g.cfg.CIProved("java") {
		t.Fatal("this run's configuration does not carry the CI-only answer")
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(b), "ci_proved") {
		t.Fatalf("the answer is not in the user config (%v):\n%s", err, b)
	}
	for _, want := range []string{"[y/N/c]", "upload-scip: true", "graphlume scip pull"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}
