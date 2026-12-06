package uihub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeEnricher struct {
	mu      sync.Mutex
	started []string // root|indexPath of each start
	already bool
	err     error
}

func (f *fakeEnricher) Start(root, indexPath string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	f.started = append(f.started, root+"|"+indexPath)
	return f.already, nil
}

func newEnrichHub(t *testing.T, e Enricher) *cleanHub {
	t.Helper()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	f.h = func(string) http.Handler { return http.NotFoundHandler() }
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	srv := httptest.NewServer(Handler(Options{Catalog: cat, Live: NewLive(cat, rts.Retire), Runtimes: rts,
		HomeProject: ids.indexed, Version: "test", Token: "t0k3n", Addr: func() string { return "127.0.0.1:0" }, Enricher: e}))
	t.Cleanup(srv.Close)
	return &cleanHub{hubFixture: &hubFixture{srv: srv, cat: cat, ids: ids, f: f, rts: rts, token: "t0k3n"}}
}

func healthEnrich(t *testing.T, h *cleanHub) any {
	t.Helper()
	_, body := h.do(t, http.MethodGet, "/api/v1/hub", nil)
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	return m["enrich"]
}

func TestEnrichRouteIsOffWithoutAnEnricher(t *testing.T) {
	h := newEnrichHub(t, nil)
	if code, _ := h.post(t, "/api/v1/hub/projects/alpha/enrich", nil, h.token); code != http.StatusNotFound {
		t.Errorf("enrich answered %d, want 404", code)
	}
	if v := healthEnrich(t, h); v != false {
		t.Errorf("health enrich = %v, want false", v)
	}
}

func TestEnrichNeedsTheToken(t *testing.T) {
	fe := &fakeEnricher{}
	h := newEnrichHub(t, fe)
	for _, tok := range []string{"", "wrong"} {
		if code, _ := h.post(t, "/api/v1/hub/projects/alpha/enrich", nil, tok); code != http.StatusForbidden {
			t.Errorf("token %q: %d, want 403", tok, code)
		}
	}
	if len(fe.started) != 0 {
		t.Error("enrichment started without the token")
	}
}

func TestEnrichStartsOnlyARegisteredIndexedProject(t *testing.T) {
	fe := &fakeEnricher{}
	h := newEnrichHub(t, fe)
	if v := healthEnrich(t, h); v != true {
		t.Errorf("health enrich = %v, want true", v)
	}
	code, body := h.post(t, "/api/v1/hub/projects/alpha/enrich", nil, h.token)
	if code != http.StatusAccepted || body["started"] != true || body["already_running"] != false || body["project"] != "alpha" {
		t.Fatalf("alpha: %d %v", code, body)
	}
	if len(fe.started) != 1 || !strings.Contains(fe.started[0], "alpha") || !strings.HasSuffix(fe.started[0], "index.db") {
		t.Fatalf("started %v, want alpha's root and index", fe.started)
	}
	for id, want := range map[string]int{"beta": http.StatusConflict, "gamma": http.StatusConflict, "no-such-project": http.StatusNotFound} {
		if code, _ := h.post(t, "/api/v1/hub/projects/"+id+"/enrich", nil, h.token); code != want {
			t.Errorf("%s: %d, want %d", id, code, want)
		}
	}
	if len(fe.started) != 1 {
		t.Errorf("started %v; only alpha may start", fe.started)
	}
}

func TestEnrichSaysWhenOneIsAlreadyRunning(t *testing.T) {
	h := newEnrichHub(t, &fakeEnricher{already: true})
	code, body := h.post(t, "/api/v1/hub/projects/alpha/enrich", nil, h.token)
	if code != http.StatusAccepted || body["started"] != false || body["already_running"] != true {
		t.Fatalf("%d %v", code, body)
	}
}

func TestEnrichReportsAStartFailure(t *testing.T) {
	h := newEnrichHub(t, &fakeEnricher{err: errors.New("no executable")})
	code, body := h.post(t, "/api/v1/hub/projects/alpha/enrich", nil, h.token)
	if code != http.StatusInternalServerError || !strings.Contains(body["error"].(string), "no executable") {
		t.Fatalf("%d %v", code, body)
	}
}
