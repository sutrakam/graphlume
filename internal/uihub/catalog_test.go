package uihub

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

func TestCatalogLoadJoinsRegistryAndHubState(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Project{}
	for _, p := range ps {
		got[p.ID] = p
	}
	if p := got[ids.indexed]; p.Status != StatusIndexed || !p.Attached || p.Name != "alpha" {
		t.Errorf("indexed: %+v", p)
	}
	if p := got[ids.unindexed]; p.Status != StatusNotIndexed || p.Attached {
		t.Errorf("unindexed: %+v", p)
	}
	if p := got[ids.gone]; p.Status != StatusPathMissing {
		t.Errorf("gone: %+v", p)
	}
}

// An attached ID the registry dropped still shows, so the person can detach it.
func TestCatalogKeepsAnAttachedIDTheRegistryLost(t *testing.T) {
	t.Parallel()
	c, _ := fixture(t)
	if err := multirepo.MutateHubState(context.Background(), c.Home, func(s *multirepo.HubState) error {
		s.Attach("orphan")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ps, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ps, func(p Project) bool { return p.ID == "orphan" })
	if i < 0 || ps[i].Status != StatusPathMissing || !ps[i].Attached {
		t.Fatalf("orphan: %+v", ps)
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	ps := []Project{
		{ID: "api", Name: "svc", Path: "/w/api"},
		{ID: "api-1a2b3c4d", Name: "svc", Path: "/x/api"},
		{ID: "web", Name: "web-app", Path: "/w/web"},
	}
	for arg, want := range map[string]string{"api": "api", "/w/web": "web", "web-app": "web", "api-1a2b3c4d": "api-1a2b3c4d"} {
		p, err := Resolve(ps, arg)
		if err != nil || p.ID != want {
			t.Errorf("Resolve(%q) = %q, %v; want %s", arg, p.ID, err, want)
		}
	}
	var re *ResolveError
	if _, err := Resolve(ps, "svc"); !errors.As(err, &re) || !re.Ambiguous || len(re.Candidates) != 2 {
		t.Errorf("ambiguous name: %v", err)
	}
	if _, err := Resolve(ps, "we"); !errors.As(err, &re) || re.Ambiguous || !slices.Contains(re.Candidates, "web") {
		t.Errorf("unknown with suggestion: %v", err)
	}
}

func TestLiveSeesHubStateChanges(t *testing.T) {
	t.Parallel()
	c, ids := fixture(t)
	var detached []string
	l := NewLive(c, func(id string) { detached = append(detached, id) })
	if p, ok := l.Lookup(ids.indexed); !ok || !p.Attached {
		t.Fatalf("lookup before: %+v %v", p, ok)
	}
	if _, ok := l.Lookup(ids.unindexed); ok {
		t.Fatal("an unattached project was looked up as attached")
	}
	time.Sleep(10 * time.Millisecond)
	if err := multirepo.MutateHubState(context.Background(), c.Home, func(s *multirepo.HubState) error {
		s.Detach(ids.indexed)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Lookup(ids.indexed); ok {
		t.Fatal("a detached project is still attached")
	}
	if !slices.Contains(detached, ids.indexed) {
		t.Errorf("onDetach not called: %v", detached)
	}
}
