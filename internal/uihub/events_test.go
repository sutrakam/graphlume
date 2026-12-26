package uihub

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/pagekey"
)

// TestSSERevisionEvent: the events stream sends the current revision when it
// opens and another event when the index file moves, with no runtime built.
func TestSSERevisionEvent(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.srv.URL+"/p/"+h.ids.indexed+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(h.session())
	req.Header.Set(pagekey.Header, pageKeyOf(h.token))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(res.Body)
	next := func() string {
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				return d
			}
		}
		t.Fatalf("stream ended: %v", sc.Err())
		return ""
	}
	first := next()
	if !strings.Contains(first, `"revision"`) {
		t.Fatalf("first event: %s", first)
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
	if second := next(); second == first {
		t.Fatalf("event did not change after the index moved: %s", second)
	}
	if built, _ := h.f.counts(h.ids.indexed); built != 0 {
		t.Fatalf("the stream built %d runtimes; want none", built)
	}
}

func TestSSEUnknownProject(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	if code, _ := h.do(t, http.MethodGet, "/p/nope/api/v1/events", nil); code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", code)
	}
}
