package observe

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// scrape fetches the handler's output and parses it into "name{labels}" ->
// value, rejecting any line that is neither a comment nor a sample.
func scrape(t *testing.T, h http.Handler) map[string]float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("content type %q", ct)
	}
	out := map[string]float64{}
	sc := bufio.NewScanner(rec.Body)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "# HELP ") || strings.HasPrefix(line, "# TYPE ") {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		if i < 0 {
			t.Fatalf("malformed line %q", line)
		}
		v, err := strconv.ParseFloat(line[i+1:], 64)
		if err != nil {
			t.Fatalf("malformed value in %q: %v", line, err)
		}
		out[line[:i]] = v
	}
	return out
}

func TestMetricsExposed(t *testing.T) {
	m := NewServeMetrics()
	m.Call("app", "search", "ci", 30*time.Millisecond, false)
	m.Call("app", "search", "ci", 2*time.Second, true)
	m.Call("app", "context", "", 10*time.Millisecond, false)
	m.WatchUpdate("app", 150*time.Millisecond)
	m.WatchUpdate("app", 50*time.Millisecond)

	got := scrape(t, m.Handler())
	want := map[string]float64{
		`graphlume_calls_total{repo="app",tool="search",token="ci"}`:                            2,
		`graphlume_call_errors_total{repo="app",tool="search",token="ci"}`:                      1,
		`graphlume_calls_total{repo="app",tool="context",token=""}`:                             1,
		`graphlume_call_duration_seconds_count{repo="app",tool="search",token="ci"}`:            2,
		`graphlume_call_duration_seconds_bucket{repo="app",tool="search",token="ci",le="0.05"}`: 1,
		`graphlume_call_duration_seconds_bucket{repo="app",tool="search",token="ci",le="+Inf"}`: 2,
		`graphlume_watch_updates_total{repo="app"}`:                                             2,
		`graphlume_watch_lag_seconds{repo="app"}`:                                               0.05,
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s = %v (present %v), want %v", k, g, ok, v)
		}
	}
	if sum := got[`graphlume_call_duration_seconds_sum{repo="app",tool="search",token="ci"}`]; sum < 2.02 || sum > 2.04 {
		t.Errorf("duration sum = %v", sum)
	}
}

func TestMetricsEscapeAndBoundLabels(t *testing.T) {
	m := NewServeMetrics()
	m.Call("a\"b\nc\\", "t", "x", time.Millisecond, false)
	body := httptest.NewRecorder()
	m.Handler().ServeHTTP(body, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(body.Body.String(), `repo="a\"b\nc\\"`) {
		t.Fatalf("label not escaped:\n%s", body.Body.String())
	}
	for i := 0; i < maxMetricSeries+50; i++ {
		m.Call("r", "t", "tok"+strconv.Itoa(i), time.Millisecond, false)
	}
	n := strings.Count(scrapeBody(m), "graphlume_calls_total{")
	if n > maxMetricSeries+1 {
		t.Fatalf("%d call series, want at most %d", n, maxMetricSeries+1)
	}
}

func scrapeBody(m *ServeMetrics) string {
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}
