package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedDispatchSpelling is the aspnet Conduit shape: two features each declare
// Add.Command, and both controllers dispatch `new Add.Command(...)`. The
// extractor names the dispatch node by that spelling, so one node holds both
// controllers whichever Add each meant. withTypes false leaves the records out.
func seedDispatchSpelling(withTypes bool) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		defer w.Close()
		file := func(p string) int64 {
			f := model.File{Path: p, Language: "csharp", ContentHash: p, ParseStatus: "ok"}
			id, _ := w.AddFile(ctx, &f)
			return id
		}
		sym := func(fid int64, kind model.EntityKind, name, fqn string, line int) int64 {
			s := model.Symbol{FileID: fid, Kind: kind, Name: name, FQN: fqn, Exported: true,
				Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 5}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			id, _ := w.AddSymbol(ctx, &s)
			return id
		}
		favCtl := file("src/Features/Favorites/FavoritesController.cs")
		folCtl := file("src/Features/Followers/FollowersController.cs")
		favAdd := sym(favCtl, model.KindMethod, "FavoriteAdd", "src/Features/Favorites/FavoritesController.cs:FavoritesController.FavoriteAdd", 18)
		follow := sym(folCtl, model.KindMethod, "Follow", "src/Features/Followers/FollowersController.cs:FollowersController.Follow", 18)
		ev := sym(favCtl, model.KindEvent, "Add.Command", "event:mediatr:add.command", 19)
		if withTypes {
			favFile := file("src/Features/Favorites/Add.cs")
			folFile := file("src/Features/Followers/Add.cs")
			sym(favFile, model.KindClass, "Add", "src/Features/Favorites/Add.cs:Add", 14)
			sym(favFile, model.KindClass, "Command", "src/Features/Favorites/Add.cs:Add.Command", 16)
			sym(folFile, model.KindClass, "Add", "src/Features/Followers/Add.cs:Add", 14)
			sym(folFile, model.KindClass, "Command", "src/Features/Followers/Add.cs:Add.Command", 16)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		pub := func(src int64, path string) model.Edge {
			return model.Edge{SrcID: src, DstID: ev, Kind: model.EdgePublishes, Confidence: model.ConfidenceMedium,
				Evidence: model.Evidence{FilePath: path, Range: model.Range{Start: model.Position{Line: 19}},
					Source: model.SourceSourceCode, Detail: "mediatr publish"}}
		}
		if _, err := reg.AddResolvedEdges(ctx, runID, []model.Edge{
			pub(favAdd, "src/Features/Favorites/FavoritesController.cs"),
			pub(follow, "src/Features/Followers/FollowersController.cs"),
		}); err != nil {
			panic(err)
		}
	}
}

// A type name that only a dispatch node carries as its own name selects the
// types it spells, not the node: references(Add.Command) does not answer with
// the node's publishers, which mix two features' commands.
func TestDispatchSpellingSelectsTheTypes(t *testing.T) {
	sess := newTestServer(t, seedDispatchSpelling(true))
	text := resultText(callTool(t, sess, "references", map[string]any{"name": "Add.Command"}))
	if strings.Contains(text, "FollowersController.Follow") {
		t.Errorf("references(Add.Command) lists the Followers publisher through the shared dispatch node:\n%s", text)
	}
	for _, want := range []string{"AMBIGUOUS", "src/Features/Favorites/Add.cs", "src/Features/Followers/Add.cs"} {
		if !strings.Contains(text, want) {
			t.Errorf("answer lacks %q; the two Add.Command records are the candidates:\n%s", want, text)
		}
	}
	// With a path, one record is answered for.
	text = resultText(callTool(t, sess, "references", map[string]any{"name": "Add.Command", "path": "src/Features/Favorites/Add.cs"}))
	if strings.Contains(text, "AMBIGUOUS") || strings.Contains(text, "FollowersController.Follow") {
		t.Errorf("path-selected references(Add.Command) is not the Favorites record alone:\n%s", text)
	}
}

// When no type has the spelling, the dispatch node still answers: it is the
// only thing the index knows by that name.
func TestDispatchSpellingWithoutTypesKeepsTheNode(t *testing.T) {
	sess := newTestServer(t, seedDispatchSpelling(false))
	text := resultText(callTool(t, sess, "references", map[string]any{"name": "Add.Command"}))
	for _, want := range []string{"FavoritesController.FavoriteAdd", "FollowersController.Follow"} {
		if !strings.Contains(text, want) {
			t.Errorf("answer lacks publisher %q of the only definition named Add.Command:\n%s", want, text)
		}
	}
}
