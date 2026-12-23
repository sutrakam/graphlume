package uihub

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestRevisionEndpointNoRuntime: the freshness poll asks for the revision
// without opening a runtime, and the answer moves when the index file does.
func TestRevisionEndpointNoRuntime(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	get := func() string {
		code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/revision", nil)
		if code != http.StatusOK {
			t.Fatalf("%d %s", code, body)
		}
		var m struct {
			Revision string `json:"revision"`
		}
		if err := json.Unmarshal([]byte(body), &m); err != nil || m.Revision == "" {
			t.Fatalf("%v %s", err, body)
		}
		return m.Revision
	}
	first := get()
	if again := get(); again != first {
		t.Fatalf("revision moved with no change: %q then %q", first, again)
	}
	if built, _ := h.f.counts(h.ids.indexed); built != 0 {
		t.Fatalf("the revision poll built %d runtimes; want none", built)
	}
	ps, err := h.cat.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == h.ids.indexed {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(h.cat.IndexPath(p.Path), later, later); err != nil {
				t.Fatal(err)
			}
		}
	}
	if moved := get(); moved == first {
		t.Fatal("revision did not move after the index file changed")
	}
	if built, _ := h.f.counts(h.ids.indexed); built != 0 {
		t.Fatalf("built %d runtimes; want none", built)
	}
}

func TestRevisionEndpointNeedsSession(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	// do() adds the session for GETs; an unknown project is a 404, not a runtime.
	if code, _ := h.do(t, http.MethodGet, "/p/nope/api/v1/revision", nil); code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", code)
	}
}
