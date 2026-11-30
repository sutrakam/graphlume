package cacheobs

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

var now = time.Unix(1_738_425_600, 0)

func at(t *testing.T, doc string) State {
	t.Helper()
	s, ok := Read(strings.NewReader(doc), time.Second)
	if !ok {
		t.Fatalf("not read: %s", doc)
	}
	return NewState(s, now)
}

func cache(ttl string, left int, extra string) string {
	return fmt.Sprintf(`{"prompt_cache":{"warm":true,"caching_observed":true,"ttl":%q,"expires_at":%d%s},"context_window":{"used_percentage":62.9}}`,
		ttl, now.Unix()+int64(left), extra)
}

func TestTTLBoundaries(t *testing.T) {
	for _, c := range []struct {
		ttl   string
		left  int
		cache string
		level string
	}{
		{"5m", 300, "warm", "green"}, {"5m", 90, "warm", "green"}, {"5m", 89, "warm", "amber"},
		{"5m", 30, "warm", "amber"}, {"5m", 29, "warm", "red"}, {"5m", 1, "warm", "red"},
		{"5m", 0, "cold", "none"}, {"5m", -1, "cold", "none"},
		{"1h", 3600, "warm", "green"}, {"1h", 600, "warm", "green"}, {"1h", 599, "warm", "amber"},
		{"1h", 180, "warm", "amber"}, {"1h", 179, "warm", "red"}, {"1h", 0, "cold", "none"},
		{"2h", 5, "warm", "none"},
	} {
		st := at(t, cache(c.ttl, c.left, ""))
		if st.Cache != c.cache || st.Level != c.level {
			t.Errorf("%s with %ds left: %s/%s, want %s/%s", c.ttl, c.left, st.Cache, st.Level, c.cache, c.level)
		}
	}
}

func TestHitRatioIsCutNotRounded(t *testing.T) {
	for r, want := range map[string]string{
		"0.99996": "99.99", "0.999999": "99.99", "1": "100.00", "0.57": "57.00", "0.58": "58.00",
		"0.29": "29.00", "0.1": "10.00", "0": "0.00", "1.5": "100.00", "-1": "0.00", "0.91239": "91.23",
	} {
		if got := Render(at(t, cache("1h", 1800, `,"hit_ratio":`+r)), 0, false); !strings.Contains(got, "Hit "+want+"%") {
			t.Errorf("hit_ratio %s: %q, want Hit %s%%", r, got, want)
		}
	}
}

func TestRender(t *testing.T) {
	full := `{"model":{"id":"claude-opus-5-5"},"prompt_cache":{"warm":true,"caching_observed":true,"ttl":"5m","expires_at":` +
		fmt.Sprint(now.Unix()+45) + `,"hit_ratio":0.91,"misses":2,"miss_recache_tokens":310200,"last_miss_at":` + fmt.Sprint(now.Unix()-10) +
		`,"last_miss_cause":{"causes":["tools_changed"],"tools_added":2},"recache_tokens_if_cold":45000},` +
		`"context_window":{"used_percentage":62.9},"rate_limits":{"five_hour":{"used_percentage":23.5}}}`
	want := "TTL 45s | Hit 91.00% | Ctx 62% | 5h 23% | ⚠ Miss: tools_changed (session +310.2kt) | → handoff before cold rebuild (~45.0kt)"
	if got := Render(at(t, full), 0, false); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := Render(at(t, full), 60, false); len([]rune(got)) > 60 || !strings.Contains(got, "TTL 45s") || !strings.Contains(got, "handoff") {
		t.Errorf("60 columns: %q", got)
	}
	if got := Render(at(t, full), 1, false); got != "TTL 45s" {
		t.Errorf("too narrow for anything: %q", got)
	}
	if got := Render(at(t, full), 0, true); !strings.Contains(got, "\x1b[33mTTL 45s\x1b[0m") {
		t.Errorf("no colour: %q", got)
	}
	for doc, want := range map[string]string{
		`{}`:                    "TTL --",
		`{"prompt_cache":null}`: "TTL --",
		`{"prompt_cache":{"caching_observed":false,"warm":false}}`:                                                           "Cache off",
		`{"prompt_cache":{"caching_observed":true,"warm":false,"expires_at":null,"hit_ratio":null}}`:                         "TTL COLD",
		`{"prompt_cache":{"warm":true,"caching_observed":true,"ttl":"1h","expires_at":` + fmt.Sprint(now.Unix()+3600) + `}}`: "TTL 1h00m",
		`{"context_window":{"used_percentage":null,"current_usage":null},"rate_limits":{"five_hour":null}}`:                  "TTL --",
	} {
		if got := Render(at(t, doc), 0, false); got != want {
			t.Errorf("%s: %q, want %q", doc, got, want)
		}
	}
}

func TestMissIsShownForTwoMinutes(t *testing.T) {
	for age, shown := range map[int64]bool{0: true, 119: true, 120: false, -5: false} {
		st := at(t, cache("1h", 1800, fmt.Sprintf(`,"last_miss_at":%d`, now.Unix()-age)))
		if (len(st.RecentMiss) > 0) != shown {
			t.Errorf("miss %ds ago shown=%v, want %v", age, !shown, shown)
		}
	}
}

func TestHandoffNudge(t *testing.T) {
	for _, c := range []struct {
		name, doc string
		want      bool
	}{
		{"5m, 59s left", cache("5m", 59, ""), true},
		{"5m, 60s left", cache("5m", 60, ""), false},
		{"5m, cold", cache("5m", 0, ""), false},
		{"1h", cache("1h", 30, ""), false},
		{"context below half", strings.Replace(cache("5m", 30, ""), "62.9", "49.9", 1), false},
		{"context at half", strings.Replace(cache("5m", 30, ""), "62.9", "50", 1), true},
		{"context unknown", strings.Replace(cache("5m", 30, ""), "62.9", "null", 1), false},
	} {
		if got := at(t, c.doc).Handoff; got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// Unknown rebuild size: the nudge still shows, without a number.
	if got := Render(at(t, cache("5m", 30, `,"recache_tokens_if_cold":null`)), 0, false); !strings.HasSuffix(got, "→ handoff before cold rebuild") {
		t.Errorf("%q", got)
	}
}

func TestInputTextCannotCarryEscapes(t *testing.T) {
	st := at(t, cache("1h", 1800, fmt.Sprintf(`,"last_miss_at":%d,"last_miss_cause":{"causes":["\u001b]0;x\u0007\u001b[31mtools\nchanged"]}`, now.Unix())))
	if got := Render(st, 0, false); strings.ContainsAny(got, "\x1b\x07\n") {
		t.Errorf("control characters reached the line: %q", got)
	}
}

type blocked struct{}

func (blocked) Read([]byte) (int, error) { select {} }

func TestReadNeverBlocksOrPanics(t *testing.T) {
	for _, doc := range []string{"", " ", "{", "[]", "null x", `"x"`, `{"prompt_cache":[]}`, `{"prompt_cache":{"expires_at":"soon"}}`, "\x00\xff"} {
		if s, ok := Read(strings.NewReader(doc), time.Second); ok {
			_ = Render(NewState(s, now), 0, true)
		}
	}
	if _, ok := Read(blocked{}, 5*time.Millisecond); ok {
		t.Error("a reader that never answers was read")
	}
	// A complete value is enough: the writer need not close the pipe.
	r, w := io.Pipe()
	go func() { _, _ = io.WriteString(w, cache("5m", 100, "")) }()
	if _, ok := Read(r, 5*time.Second); !ok {
		t.Error("waited for end of input after a complete value")
	}
	if got := Render(NoData(), 0, true); got != "GraphLume: no status data" {
		t.Errorf("%q", got)
	}
}

func FuzzState(f *testing.F) {
	f.Add(cache("5m", 30, `,"hit_ratio":0.5,"last_miss_at":1738425590`))
	f.Add(`{"prompt_cache":{"warm":true,"ttl":"5m","expires_at":1e300,"hit_ratio":-1e300}}`)
	f.Fuzz(func(t *testing.T, doc string) {
		s, ok := Read(strings.NewReader(doc), 5*time.Second)
		if !ok {
			return
		}
		st := NewState(s, now)
		if strings.ContainsAny(Render(st, 40, false), "\x1b\n") {
			t.Fatal("control characters in the line")
		}
		if _, err := json.Marshal(st); err != nil {
			t.Fatal(err)
		}
	})
}

func BenchmarkStatusline(b *testing.B) {
	doc := cache("5m", 45, `,"hit_ratio":0.91,"recache_tokens_if_cold":45000`)
	b.ReportAllocs()
	for b.Loop() {
		s, _ := Read(strings.NewReader(doc), time.Second)
		_ = Render(NewState(s, now), 100, true)
	}
}
