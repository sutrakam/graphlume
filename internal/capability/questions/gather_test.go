package questions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// gatherSource is an index reduced to what Gather reads. Each read can be made
// to fail on its own.
type gatherSource struct {
	files     []model.File
	links     []registry.FileLink
	ambiguous []registry.AmbiguousName
	isolated  []registry.IsolatedSymbol

	ambiguousErr, isolatedErr, filesErr error
}

func (g *gatherSource) Files(context.Context, int64) ([]model.File, error) {
	return g.files, g.filesErr
}

func (g *gatherSource) EachFileLink(_ context.Context, _ int64, fn func(registry.FileLink) error) error {
	for _, l := range g.links {
		if err := fn(l); err != nil {
			return err
		}
	}
	return nil
}

func (g *gatherSource) ResolutionStats(context.Context, int64) (registry.ResolutionStats, error) {
	return registry.ResolutionStats{}, nil
}

func (g *gatherSource) AmbiguousNames(context.Context, int64, int) ([]registry.AmbiguousName, error) {
	return g.ambiguous, g.ambiguousErr
}

func (g *gatherSource) IsolatedSymbols(context.Context, int64, int) ([]registry.IsolatedSymbol, error) {
	return g.isolated, g.isolatedErr
}

// newGatherSource holds a small file graph (three files calling one hub), one
// ambiguous name and one isolated definition.
func newGatherSource() *gatherSource {
	g := &gatherSource{
		ambiguous: []registry.AmbiguousName{{Name: "Run", References: 3}},
		isolated:  []registry.IsolatedSymbol{{Name: "orphan", Kind: "function", Path: "x.go", Line: 4}},
	}
	for i, p := range []string{"hub.go", "a.go", "b.go", "c.go", "x.go"} {
		g.files = append(g.files, model.File{ID: int64(i + 1), Path: p, Language: "go"})
	}
	for _, src := range []int64{2, 3, 4} {
		g.links = append(g.links, registry.FileLink{SrcFileID: src, DstFileID: 1, Confidence: model.ConfidenceExact, Relationships: 2})
	}
	return g
}

func kinds(qs []Question) map[Kind]int {
	out := map[Kind]int{}
	for _, q := range qs {
		out[q.Kind]++
	}
	return out
}

// A failed read leaves its type out and says so in the notes; the other
// signals still produce questions.
func TestGatherOneFailedReadKeepsTheOthers(t *testing.T) {
	ctx := context.Background()

	t.Run("ambiguous read fails", func(t *testing.T) {
		src := newGatherSource()
		src.ambiguousErr = errors.New("disk gone")
		sig, notes := Gather(ctx, src, 1)
		got := kinds(Compose(sig, 0))
		if got[KindAmbiguous] != 0 {
			t.Errorf("ambiguous questions after a failed read: %v", got)
		}
		if got[KindIsolated] != 1 || got[KindBridge] == 0 {
			t.Errorf("the other signals must still give questions, got %v", got)
		}
		if len(notes) != 1 || !strings.Contains(notes[0], "ambiguous references could not be read") || !strings.Contains(notes[0], "disk gone") {
			t.Errorf("notes = %q, want one naming the failed ambiguous read", notes)
		}
	})

	t.Run("isolated read fails", func(t *testing.T) {
		src := newGatherSource()
		src.isolatedErr = errors.New("locked")
		sig, notes := Gather(ctx, src, 1)
		got := kinds(Compose(sig, 0))
		if got[KindIsolated] != 0 || got[KindAmbiguous] != 1 || got[KindBridge] == 0 {
			t.Errorf("got %v, want no isolated and the others kept", got)
		}
		if len(notes) != 1 || !strings.Contains(notes[0], "isolated symbols could not be read") {
			t.Errorf("notes = %q", notes)
		}
	})

	t.Run("communities fail", func(t *testing.T) {
		src := newGatherSource()
		src.filesErr = errors.New("no files table")
		sig, notes := Gather(ctx, src, 1)
		got := kinds(Compose(sig, 0))
		if got[KindBridge] != 0 || got[KindLowCohesion] != 0 {
			t.Errorf("bridge or cohesion questions without communities: %v", got)
		}
		if got[KindAmbiguous] != 1 || got[KindIsolated] != 1 {
			t.Errorf("ambiguous and isolated must survive, got %v", got)
		}
		if len(notes) != 1 || !strings.Contains(notes[0], "communities could not be computed") {
			t.Errorf("notes = %q", notes)
		}
	})

	t.Run("nothing fails", func(t *testing.T) {
		sig, notes := Gather(ctx, newGatherSource(), 1)
		if len(notes) != 0 {
			t.Errorf("notes = %q, want none", notes)
		}
		if got := kinds(Compose(sig, 0)); got[KindAmbiguous] != 1 || got[KindIsolated] != 1 || got[KindBridge] == 0 {
			t.Errorf("got %v", got)
		}
	})
}
