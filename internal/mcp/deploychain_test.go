package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A compose service, the Dockerfile stage that builds it, the file that stage
// runs, and a CI job that runs a script: the edges pipeline.bindDeployChain
// writes.
func seedDeployChain(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	file := func(p, lang string) int64 {
		f := model.File{Path: p, Language: lang, ContentHash: p, ParseStatus: "ok", SizeBytes: 100}
		id, _ := w.AddFile(ctx, &f)
		return id
	}
	unit := func(fid int64, p, name string, line int) int64 {
		s := model.Symbol{FileID: fid, Kind: deploymentUnitKind, Name: name, FQN: "unit:" + p + "#" + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line}},
			Confidence: model.ConfidenceHigh, Source: model.SourceConfig}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	compose := file("docker-compose.yml", "yaml")
	df := file("vote/Dockerfile", "dockerfile")
	app := file("vote/app.py", "python")
	wf := file(".github/workflows/ci.yml", "yaml")
	script := file("scripts/generate-client.sh", "bash")
	svc := unit(compose, "docker-compose.yml", "vote", 2)
	stage := unit(df, "vote/Dockerfile", "dev", 3)
	job := unit(wf, ".github/workflows/ci.yml", "ci/test", 4)
	_ = w.Flush(ctx)
	_ = w.Close()
	appTop, _ := reg.FileCaller(ctx, runID, app, "vote/app.py")
	scriptTop, _ := reg.FileCaller(ctx, runID, script, "scripts/generate-client.sh")
	edge := func(src, dst int64, kind model.EdgeKind, ev string, line int, detail string) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: kind, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: ev, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceConfig, Detail: detail}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge(stage, svc, model.EdgeBuilds, "docker-compose.yml", 2, "compose build vote/Dockerfile target dev"),
		edge(stage, appTop, model.EdgeCalls, "vote/Dockerfile", 3, "ENTRYPOINT/CMD python"),
		edge(job, scriptTop, model.EdgeCalls, ".github/workflows/ci.yml", 9, "run: scripts/generate-client.sh"),
	})
}

func TestSymbolShowsTheDeployChain(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDeployChain)
	text := resultText(callTool(t, fs.sess, "symbol", map[string]any{"name": "vote"}))
	if !strings.Contains(text, "built by vote/Dockerfile stage dev, which runs vote/app.py") {
		t.Errorf("symbol vote does not show the stage and the file it runs:\n%s", text)
	}
	text = resultText(callTool(t, fs.sess, "symbol", map[string]any{"name": "dev"}))
	if !strings.Contains(text, "builds service vote (docker-compose.yml)") || !strings.Contains(text, "runs vote/app.py") {
		t.Errorf("symbol dev does not show what it builds and runs:\n%s", text)
	}
}

// A file name selects the file's top-level node: who runs this script.
func TestAFileNameSelectsTheFile(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDeployChain)
	for _, name := range []string{"generate-client.sh", "scripts/generate-client.sh"} {
		text := resultText(callTool(t, fs.sess, "references", map[string]any{"name": name}))
		if !strings.Contains(text, "ci/test") || !strings.Contains(text, ".github/workflows/ci.yml") {
			t.Errorf("references %s does not list the CI job that runs it:\n%s", name, text)
		}
	}
	text := resultText(callTool(t, fs.sess, "references", map[string]any{"name": "missing.sh"}))
	if !strings.Contains(text, `No symbol named "missing.sh"`) {
		t.Errorf("a file with no node is not found:\n%s", text)
	}
}
