package indexer

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestRunRefusesABuildNobodyAgreedTo: the plan gates C++, C# and native Java
// on consent, but Run is the step that executes. It checks again, so a plan
// assembled by any other route (a test, a future caller, a stale plan) cannot
// run a repository's build.
func TestRunRefusesABuildNobodyAgreedTo(t *testing.T) {
	for _, lang := range []Language{LangCPP, LangCSharp, LangJava} {
		fr := newFakeRunner("scip-clang", "scip-dotnet", "scip-java", "mvn", "java")
		e := &Executor{Runner: fr, RunnerKind: RunnerNative}
		_, err := e.Run(context.Background(), Installed{Path: "/usr/bin/true"}, Project{Language: lang, Dir: "."}, t.TempDir(), t.TempDir())
		if !errors.Is(err, ErrRepoBuildNotAllowed) {
			t.Errorf("%s: err = %v, want ErrRepoBuildNotAllowed", lang, err)
		}
		if n := len(fr.calls()); n != 0 {
			t.Errorf("%s: %d command(s) ran without consent", lang, n)
		}
	}
}

func TestRunConsentIsPerLanguage(t *testing.T) {
	e := &Executor{BuildAllowedFor: func(l Language) bool { return l == LangJava }}
	if !e.buildAllowed(LangJava) {
		t.Error("Java consent was not honoured")
	}
	if e.buildAllowed(LangCPP) || e.buildAllowed(LangCSharp) || e.buildAllowed(LangRust) {
		t.Error("consent to Java's build was taken as consent to another language's")
	}
	e = &Executor{AllowRepoBuild: true}
	if !e.buildAllowed(LangCPP) {
		t.Error("--allow-repo-build no longer covers every language")
	}
}

func TestDockerJavaNeedsNoConsent(t *testing.T) {
	e := &Executor{RunnerKind: RunnerDocker}
	if needsBuildConsent(LangJava, e.kindFor(LangJava)) {
		t.Error("Java in a container runs no build on the host; it must not need consent")
	}
	if needsBuildConsent(LangGo, RunnerNative) || needsBuildConsent(LangRust, RunnerNative) {
		t.Error("Go and Rust (safe mode) run nothing the repository wrote")
	}
}

func TestPlanUsesEachLanguagesOwnConsent(t *testing.T) {
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.IndexerRepoBuilds = []config.RepoBuild{{Path: cfg.RepoRoot, Languages: []string{"java"}}}
	got := buildConsentFrom(cfg)
	if !got[LangJava] || got[LangCPP] || got[LangCSharp] || got[LangRust] {
		t.Fatalf("buildConsentFrom = %v, want java only", got)
	}
}

func TestCIProvedLanguageIsNotAskedAgain(t *testing.T) {
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.IndexerCIProved = []config.RepoBuild{{Path: cfg.RepoRoot, Languages: []string{"cpp"}}}
	got := ciProvedFrom(cfg)
	if !got[LangCPP] || got[LangJava] {
		t.Fatalf("ciProvedFrom = %v, want cpp only", got)
	}
}
