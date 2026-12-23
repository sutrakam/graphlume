package indexer

import (
	"path/filepath"
	"testing"
)

// TestIndexerCommandEnvStripsTokens: every native indexer run gets
// childenv's allow-list, so a token in GraphLume's environment never reaches
// the repository's build, while a pass_env opt-in does.
func TestIndexerCommandEnvStripsTokens(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "x")
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	t.Setenv("CORP_MIRROR", "https://mirror")
	repo := writeRepo(t, map[string]string{"go.mod": "module x\n\ngo 1.21\n"})
	e := &Executor{Runner: newFakeRunner("go"), RunnerKind: RunnerNative, PassEnv: []string{"CORP_MIRROR"}}
	for _, c := range []struct {
		ix   Indexer
		lang Language
	}{
		{SCIPGo, LangGo}, {SCIPClang, LangCPP}, {SCIPRustAnalyzer, LangRust},
		{SCIPDotnet, LangCSharp}, {SCIPRuby, LangRuby}, {SCIPTypeScript, LangTypeScript}, {SCIPPython, LangPython},
	} {
		out := t.TempDir()
		cmd, err := e.command(Installed{Indexer: c.ix, Path: fakeBin(string(c.ix))},
			Project{Language: c.lang, Dir: "."}, "", repo, repo, out, filepath.Join(out, "x.scip"))
		if err != nil {
			t.Fatalf("%s: %v", c.ix, err)
		}
		for _, k := range []string{"GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "GRAPHLUME_CONFIG_HOME"} {
			if envValue(cmd.Env, k) != "" {
				t.Errorf("%s: %s reached the indexer", c.ix, k)
			}
		}
		if envValue(cmd.Env, "CORP_MIRROR") != "https://mirror" {
			t.Errorf("%s: pass_env CORP_MIRROR missing", c.ix)
		}
		if envValue(cmd.Env, "PATH") == "" {
			t.Errorf("%s: PATH missing", c.ix)
		}
	}
}
