# Prompt-cache status line, prefix guard, handoff nudge, `doctor --claude` — implementation plan

> **For agentic workers:** execute task by task (superpowers:executing-plans). The code below was run in a throwaway copy of 3258760: it compiles, passes its tests with `-race`, and golangci-lint reports 0 issues. Copy it; do not redesign it.

Date: 2026-11-30. Status: **awaiting the owner's approval.** Nothing is implemented in the repository.

**Goal:** `graphlume statusline` shows a Claude Code session's prompt cache and suggests a handoff before a cold rebuild; the MCP tool list no longer depends on whether an index exists; `doctor --claude` checks the set-up.

**Architecture:** `internal/cacheobs` (pure: JSON in, state and line out), `internal/claudeconfig` (byte-preserving edit of one settings key), thin commands in `internal/cli`. No database, no file written except by `statusline install|remove`, no network. Scope: phases 1, 2, 4 (nudge) and 5. Phase 3 (SQLite log, pricing, auditor, savings) is out.

**Rules:** branch `feat/prompt-cache-observability` from local `dev` (3258760) in its own worktree; never push, tag or release; commit as Satyendra Singh <hi@satyendra.dev> with no AI attribution; `docs/plans/` never committed; tests never touch the real `~/.claude`.

## Facts the design rests on (checked 2026-11-30)

| Fact | Source |
|---|---|
| `prompt_cache` needs Claude Code 2.1.251, miss causes 2.1.260; `expires_at`, `hit_ratio`, `recache_tokens_if_cold`, `last_miss_at` can be null | statusline docs |
| `last_miss_cause` is an object with a `causes` list; `miss_recache_tokens` is the **session total**, not the last miss | statusline docs |
| Figures exclude subagents; a status line stays blank until the folder is trusted, and for a non-zero exit | statusline docs |
| Claude Code re-runs the command when `expires_at` passes, and cancels one still running | statusline docs |
| Process start is about 28–30 ms (an empty Go program: 7 ms; package initialisation: 13 ms). The status line's own work is **12.5 µs** | measured, arm64, 80–100 runs |
| `statusline` end to end: median 28.5, p99 31.7 ms | measured on the prototype |
| `tools/list` is sorted by the SDK and identical across repositories; `full` lacks 10 tools when the session starts with no index | measured; failing test in Task 4 |
| No-index `instructions` carry the database path and project directory | `serve_noindex.go` |

## Where this differs from the spec, and why

1. **No SQLite and no telemetry** (phase 3 is out). "A new miss since the last run" is read from `last_miss_at`: shown for two minutes, nothing remembered. The `GRAPHLUME_TELEMETRY` opt-out, the WAL check and the 20-writer test have nothing to apply to.
2. **10 ms p99 is not reachable end to end** with a 28 ms process start. Gates: 1 ms for the work in process, 50 ms p99 for the process.
3. **`statusline install|remove` instead of `init --statusline [--remove]`**: `init` creates an index, returns early on a set-up project, and its `--force` deletes the index.
4. **`--scope local` writes `.claude/settings.local.json`**, not the committed `settings.json`, where it would fail for teammates without GraphLume.
5. **The settings file is edited in place, not decoded and re-encoded**, which would reorder keys and rewrite numbers. A symbolic link stays a link; a file another program changes meanwhile is not overwritten.
6. **Miss tokens are labelled as the session's total.** Text from the input is filtered, so it cannot carry terminal escapes.
7. **Hit ratio:** `floor(r*10000)/100` shows 0.57 as 56.99 (binary error); the code corrects for it and still never rounds 99.996 up.
8. **No runtime sorting in the prefix guard**: the SDK already sorts. The guard is a test plus the fix for what it catches.
9. **The nudge says "handoff", not `/handoff`**: no such Claude Code command is documented; GraphLume's is the MCP tool `handoff`.
10. **Commands live in `internal/cli`**; `cmd/graphlume` holds only `main.go`.

## Not verified

- Whether the Claude desktop app shows a custom status line (its docs do not mention one). Task 6 checks it by hand.
- That the three cache-pinging plugins exist under those names; `doctor --claude` matches them exactly and stays silent otherwise.
- Managed settings are not read by `doctor --claude`.
- The prototype ran on macOS only. Linux and Windows run in Task 6; on Windows, `Chmod` and the mode and symlink assertions in `TestEdit` need attention there.

## Owner decisions

- **Release:** merging this into `dev` before v1.1.0 invalidates the gates on 3258760. Recommended: merge after v1.1.0 is tagged.
- **Test cadence:** the spec asks for `go test -race ./...` after every phase; this plan runs targeted race tests per task and the full suite once at the end (Task 6), per the shared-testing instruction.

---

### Task 1: The state and the line (`internal/cacheobs`) — phases 1 and 4

- [ ] **Step 1: Write the tests.** `internal/cacheobs/cacheobs_test.go` (new):

````go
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
````

- [ ] **Step 2: Run them.** `go test ./internal/cacheobs` → fails to compile (`undefined: Read`).
- [ ] **Step 3: Implement.** `internal/cacheobs/types.go` (new):

````go
// Package cacheobs reads what Claude Code sends a status line command and
// says how the session's prompt cache is doing. It is pure: no file, process,
// network or database access, and nothing is stored.
package cacheobs

import (
	"encoding/json"
	"io"
	"time"
)

// MaxInput bounds what is read from Claude Code (the documented object is
// about 3 KB).
const MaxInput = 1 << 20

// Snapshot is the part of Claude Code's status line input GraphLume reads.
// Every field can be absent or null, so every scalar is a pointer.
type Snapshot struct {
	Model struct {
		ID string `json:"id"`
	} `json:"model"`
	PromptCache   *PromptCache `json:"prompt_cache"`
	ContextWindow struct {
		UsedPercentage *float64 `json:"used_percentage"`
	} `json:"context_window"`
	RateLimits struct {
		FiveHour *Window `json:"five_hour"`
	} `json:"rate_limits"`
}

// Window is one rate limit window.
type Window struct {
	UsedPercentage *float64 `json:"used_percentage"`
}

// PromptCache needs Claude Code 2.1.251; LastMissCause needs 2.1.260.
type PromptCache struct {
	Warm                *bool      `json:"warm"`
	CachingObserved     *bool      `json:"caching_observed"`
	TTL                 string     `json:"ttl"`
	ExpiresAt           *float64   `json:"expires_at"` // epoch seconds
	HitRatio            *float64   `json:"hit_ratio"`  // 0 to 1
	Requests            int64      `json:"requests"`
	Misses              int64      `json:"misses"`
	MissRecacheTokens   int64      `json:"miss_recache_tokens"` // all misses of the session
	LastMissAt          *float64   `json:"last_miss_at"`        // epoch seconds
	LastMissCause       *MissCause `json:"last_miss_cause"`
	RecacheTokensIfCold *int64     `json:"recache_tokens_if_cold"`
}

// MissCause is what Claude Code identified as the likely cause of a miss.
type MissCause struct {
	Causes []string `json:"causes"`
}

// Read decodes one Snapshot. It returns as soon as one complete JSON value
// has arrived, and gives up after limit: a status line command that blocks
// holds up every later update. ok is false when there was nothing usable.
func Read(r io.Reader, limit time.Duration) (Snapshot, bool) {
	type result struct {
		s  Snapshot
		ok bool
	}
	ch := make(chan result, 1)
	go func() {
		var res result
		res.ok = json.NewDecoder(io.LimitReader(r, MaxInput)).Decode(&res.s) == nil
		ch <- res
	}()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case res := <-ch:
		return res.s, res.ok
	case <-t.C:
		return Snapshot{}, false
	}
}
````

`internal/cacheobs/format.go` (new):

````go
package cacheobs

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// SchemaVersion is the version of State's JSON form.
const SchemaVersion = 1

const (
	// missShownFor is how long after a miss the line names it. Claude Code
	// says when the last miss was, so nothing has to be remembered between
	// two runs to know that it is new.
	missShownFor = 2 * time.Minute
	// nudgeBefore and nudgeContext: a 5-minute cache about to go cold under a
	// context large enough that rebuilding it costs something.
	nudgeBefore  = time.Minute
	nudgeContext = 50.0
)

// State is a Snapshot read at one moment: what the line shows, and what
// --json prints.
type State struct {
	Schema         int      `json:"schema_version"`
	Status         string   `json:"status"` // ok | no_data
	Model          string   `json:"model_id,omitempty"`
	Cache          string   `json:"cache"` // warm | cold | unobserved | unknown
	Level          string   `json:"level"` // green | amber | red | none
	TTL            string   `json:"ttl,omitempty"`
	RemainingSecs  *int64   `json:"remaining_seconds,omitempty"`
	HitPercent     *float64 `json:"hit_percent,omitempty"`
	ContextPercent *float64 `json:"context_percent,omitempty"`
	FiveHour       *float64 `json:"five_hour_percent,omitempty"`
	Requests       int64    `json:"requests"`
	Misses         int64    `json:"misses"`
	MissTokens     int64    `json:"session_miss_recache_tokens"`
	RecentMiss     []string `json:"recent_miss_causes,omitempty"`
	RecacheIfCold  *int64   `json:"recache_tokens_if_cold,omitempty"`
	Handoff        bool     `json:"handoff_suggested"`
}

// NoData is the State when Claude Code sent nothing readable.
func NoData() State {
	return State{Schema: SchemaVersion, Status: "no_data", Cache: "unknown", Level: "none"}
}

// NewState reads s at now.
func NewState(s Snapshot, now time.Time) State {
	st := State{Schema: SchemaVersion, Status: "ok", Cache: "unknown", Level: "none", Model: clean(s.Model.ID)}
	st.ContextPercent = percent(s.ContextWindow.UsedPercentage)
	if w := s.RateLimits.FiveHour; w != nil {
		st.FiveHour = percent(w.UsedPercentage)
	}
	pc := s.PromptCache
	if pc == nil {
		return st
	}
	if pc.TTL == "5m" || pc.TTL == "1h" {
		st.TTL = pc.TTL
	}
	st.Requests, st.Misses, st.MissTokens = pc.Requests, pc.Misses, pc.MissRecacheTokens
	st.RecacheIfCold = pc.RecacheTokensIfCold
	if pc.HitRatio != nil {
		h := floorPercent(*pc.HitRatio)
		st.HitPercent = &h
	}
	setCache(&st, pc, now)
	if pc.LastMissAt != nil {
		if age := now.Sub(epoch(*pc.LastMissAt)); age >= 0 && age < missShownFor {
			st.RecentMiss = []string{"unknown"}
			if pc.LastMissCause != nil && len(pc.LastMissCause.Causes) > 0 {
				st.RecentMiss = st.RecentMiss[:0]
				for _, c := range pc.LastMissCause.Causes {
					st.RecentMiss = append(st.RecentMiss, clean(c))
				}
			}
		}
	}
	st.Handoff = st.Cache == "warm" && st.TTL == "5m" &&
		st.RemainingSecs != nil && *st.RemainingSecs < int64(nudgeBefore/time.Second) &&
		st.ContextPercent != nil && *st.ContextPercent >= nudgeContext
	return st
}

func setCache(st *State, pc *PromptCache, now time.Time) {
	if pc.CachingObserved != nil && !*pc.CachingObserved {
		st.Cache = "unobserved"
		return
	}
	if pc.Warm != nil && !*pc.Warm {
		st.Cache = "cold"
		return
	}
	if pc.ExpiresAt == nil {
		return
	}
	left := epoch(*pc.ExpiresAt).Sub(now)
	if left <= 0 {
		st.Cache = "cold"
		return
	}
	// Rounded up: a cache with half a second left is not shown as 0s.
	secs := int64(math.Ceil(left.Seconds()))
	st.Cache, st.RemainingSecs = "warm", &secs
	amber, red := 90*time.Second, 30*time.Second
	switch st.TTL {
	case "1h":
		amber, red = 10*time.Minute, 3*time.Minute
	case "":
		return
	}
	switch {
	case left < red:
		st.Level = "red"
	case left < amber:
		st.Level = "amber"
	default:
		st.Level = "green"
	}
}

func epoch(secs float64) time.Time {
	secs = min(max(secs, 0), 1<<40)
	return time.Unix(int64(secs), 0)
}

// floorPercent is r as a percentage cut, never rounded up, to two decimals:
// 0.99996 is 99.99. The added 1e-9 undoes binary error, without which 0.57
// reads 56.99.
func floorPercent(r float64) float64 {
	r = min(max(r, 0), 1)
	return math.Floor(r*10000+1e-9) / 100
}

func percent(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := max(*p, 0)
	return &v
}

// clean keeps the characters a model id or a cause name is made of, so text
// from the input can never carry a terminal escape into the line.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			return r
		}
		return -1
	}, s)
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" {
		return "unknown"
	}
	return s
}

// part is one piece of the line; a lower keep is dropped first when the line
// does not fit.
type part struct {
	text, color string
	keep        int
}

// Render is the line, without a newline. width is the columns available (0:
// no limit); color adds ANSI colours.
func Render(st State, width int, color bool) string {
	if st.Status != "ok" {
		return "GraphLume: no status data"
	}
	var parts []part
	switch st.Cache {
	case "warm":
		parts = append(parts, part{"TTL " + left(*st.RemainingSecs), st.Level, 9})
	case "cold":
		parts = append(parts, part{"TTL COLD", "red", 9})
	case "unobserved":
		parts = append(parts, part{"Cache off", "", 9})
	default:
		parts = append(parts, part{"TTL --", "", 9})
	}
	if st.HitPercent != nil {
		parts = append(parts, part{fmt.Sprintf("Hit %.2f%%", *st.HitPercent), "", 6})
	}
	if st.ContextPercent != nil {
		parts = append(parts, part{fmt.Sprintf("Ctx %.0f%%", math.Floor(*st.ContextPercent)), "", 7})
	}
	if st.FiveHour != nil {
		parts = append(parts, part{fmt.Sprintf("5h %.0f%%", math.Floor(*st.FiveHour)), "", 4})
	}
	if len(st.RecentMiss) > 0 {
		text := "⚠ Miss: " + strings.Join(st.RecentMiss, ",")
		if st.MissTokens > 0 {
			text += " (session +" + tokens(st.MissTokens) + "t)"
		}
		parts = append(parts, part{text, "amber", 5})
	}
	if st.Handoff {
		text := "→ handoff before cold rebuild"
		if st.RecacheIfCold != nil && *st.RecacheIfCold > 0 {
			text += " (~" + tokens(*st.RecacheIfCold) + "t)"
		}
		parts = append(parts, part{text, "amber", 8})
	}
	for width > 0 && len(parts) > 1 && columns(parts) > width {
		drop := 0
		for i, p := range parts {
			if p.keep < parts[drop].keep {
				drop = i
			}
		}
		parts = append(parts[:drop], parts[drop+1:]...)
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = paint(p, color)
	}
	return strings.Join(out, " | ")
}

func columns(parts []part) int {
	n := 3 * (len(parts) - 1)
	for _, p := range parts {
		n += len([]rune(p.text))
	}
	return n
}

func paint(p part, color bool) string {
	code := map[string]string{"green": "32", "amber": "33", "red": "31"}[p.color]
	if !color || code == "" {
		return p.text
	}
	return "\x1b[" + code + "m" + p.text + "\x1b[0m"
}

func left(secs int64) string {
	if secs >= 3600 {
		return fmt.Sprintf("%dh%02dm", secs/3600, secs%3600/60)
	}
	if secs >= 60 {
		return fmt.Sprintf("%dm%02ds", secs/60, secs%60)
	}
	return fmt.Sprintf("%ds", secs)
}

func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", math.Floor(float64(n)/100_000)/10)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", math.Floor(float64(n)/100)/10)
	}
	return fmt.Sprint(n)
}
````

- [ ] **Step 4: Verify.** `go test -race -count=1 ./internal/cacheobs` → ok. `go test -run xxx -fuzz FuzzState -fuzztime 30s ./internal/cacheobs` → PASS. `go test -run xxx -bench Statusline -benchmem ./internal/cacheobs` → well under 1 ms/op (12.5 µs, 45 allocs on the prototype).
- [ ] **Step 5: Keep it pure.** In `tests/architecture/layering_test.go` add:

````go
// The status line runs every few seconds inside another program's interface:
// the package behind it must not reach a file, process, network or database.
func TestCacheObservationIsPure(t *testing.T) {
	allowed := map[string]bool{"encoding/json": true, "fmt": true, "io": true, "math": true, "strings": true, "time": true}
	for _, imp := range imports(t, "github.com/satyendrakumarsingh/graphlume/internal/cacheobs") {
		if !allowed[imp] {
			t.Errorf("internal/cacheobs imports %q", imp)
		}
	}
}
````

  Run: `go test -run TestCacheObservationIsPure ./tests/architecture` → ok.
- [ ] **Step 6: Commit.**

```bash
git add internal/cacheobs tests/architecture/layering_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "cacheobs: read Claude Code status line input and say how the prompt cache is doing"
```

### Task 2: The settings edit (`internal/claudeconfig`) — phase 1

- [ ] **Step 1: Write the tests.** `internal/claudeconfig/settings_test.go` (new):

````go
package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func replace(b []byte) ([]byte, error) { return Set(b, false) }

// Adding and removing gives back the very bytes the file had.
func TestSetThenRemoveRestoresEveryByte(t *testing.T) {
	for _, doc := range []string{
		"{\n  \"zeta\": 1,\n  \"alpha\": {\"hooks\": [1e2, 12345678901234567890]},\n  \"html\": \"<a>&\"\n}\n",
		"{\"a\":1}", "{\n\t\"a\": [],\n\t\"b\": \"}{,\\\"statusLine\\\":\"\n}", "{\"nested\":{\"statusLine\":{\"command\":\"x\"}}}",
		"{\r\n  \"a\": true\r\n}\r\n",
	} {
		set, err := Set([]byte(doc), false)
		if err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		s, ok, err := Read(set)
		if err != nil || !ok || !s.Ours() || s.Type != "command" || s.RefreshInterval != RefreshSeconds || !json.Valid(set) {
			t.Fatalf("%s -> %s: %+v %v", doc, set, s, err)
		}
		again, err := Set(set, false)
		if err != nil || !bytes.Equal(again, set) {
			t.Errorf("a second set changed the file: %s %v", again, err)
		}
		back, err := Remove(set)
		if err != nil || string(back) != doc {
			t.Errorf("after remove: %q %v, want %q", back, err, doc)
		}
	}
	for _, doc := range []string{"", " \n", "{}", "{ }"} {
		set, err := Set([]byte(doc), false)
		if _, ok, rerr := Read(set); err != nil || rerr != nil || !ok {
			t.Errorf("%q -> %q: %v %v", doc, set, err, rerr)
		}
	}
}

func TestRemoveWhereverTheKeyIs(t *testing.T) {
	const sl = `"statusLine": {"type":"command","command":"/usr/local/bin/graphlume statusline"}`
	for doc, want := range map[string]string{
		`{` + sl + `, "a": 1}`:            `{"a": 1}`,
		`{"a": 1, ` + sl + `, "b": 2}`:    `{"a": 1, "b": 2}`,
		`{"a": 1, ` + sl + `}`:            `{"a": 1}`,
		`{` + sl + `}`:                    `{}`,
		`{"a": 1}`:                        `{"a": 1}`,
		`{"statusLine": {"command":"x"}}`: `{"statusLine": {"command":"x"}}`,
	} {
		if got, err := Remove([]byte(doc)); err != nil || string(got) != want {
			t.Errorf("%s: %s %v, want %s", doc, got, err, want)
		}
	}
}

func TestAnotherStatusLineIsKept(t *testing.T) {
	doc := []byte(`{"statusLine": {"type":"command","command":"~/.claude/mine.sh"}, "a": 1}`)
	if _, err := Set(doc, false); !errors.Is(err, ErrOther) {
		t.Fatalf("err = %v, want ErrOther", err)
	}
	got, err := Set(doc, true)
	if s, ok, _ := Read(got); err != nil || !ok || !s.Ours() || !bytes.Contains(got, []byte(`"a": 1`)) {
		t.Fatalf("replace: %s %v", got, err)
	}
	for cmd, ours := range map[string]bool{
		"graphlume statusline": true, "/opt/x/graphlume statusline --json": true, `C:/x/graphlume.exe statusline`: true,
		"graphlume status": false, "mygraphlume statusline": false, "echo graphlume statusline": false, "": false,
	} {
		if (StatusLine{Command: cmd}).Ours() != ours {
			t.Errorf("Ours(%q) = %v", cmd, !ours)
		}
	}
}

func TestUnreadableFilesAreRefused(t *testing.T) {
	for _, doc := range []string{"[]", "{", "// c\n{}", "{\"a\":1,}", "{\"a\":1} x", "\xef\xbb\xbf{}", `{"statusLine":{},"statusLine":{}}`, "null"} {
		if out, err := Set([]byte(doc), true); err == nil {
			t.Errorf("%q was rewritten to %q", doc, out)
		}
	}
}

func TestEdit(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "settings.json")
	doc := []byte("{\n  \"a\": 1\n}\n")
	if err := os.WriteFile(target, doc, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if changed, err := Edit(link, replace); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", fi.Mode().Perm())
	}
	if bak, _ := os.ReadFile(target + ".graphlume.bak"); !bytes.Equal(bak, doc) {
		t.Errorf("backup %q", bak)
	}
	if changed, err := Edit(link, replace); err != nil || changed {
		t.Errorf("second edit: %v %v", changed, err)
	}
	if changed, err := Edit(filepath.Join(dir, "new", ".claude", "settings.json"), replace); err != nil || !changed {
		t.Errorf("new file: %v %v", changed, err)
	}

	// Another program writes while we edit: its version wins.
	other := []byte(`{"b": 2}`)
	_, err := Edit(target, func(b []byte) ([]byte, error) {
		if err := os.WriteFile(target, other, 0o600); err != nil {
			t.Fatal(err)
		}
		return append(append([]byte{}, b...), ' '), nil
	})
	if got, _ := os.ReadFile(target); !errors.Is(err, ErrChanged) || !bytes.Equal(got, other) {
		t.Errorf("err %v, file %s", err, got)
	}

	// A change that fails or breaks the JSON leaves the file alone.
	for _, bad := range []func([]byte) ([]byte, error){
		func([]byte) ([]byte, error) { return nil, errors.New("no") },
		func([]byte) ([]byte, error) { return []byte("{"), nil },
	} {
		if _, err := Edit(target, bad); err == nil {
			t.Error("a bad edit was accepted")
		}
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, other) {
		t.Errorf("file changed by a failed edit: %s", got)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".*tmp-*"))
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
````

- [ ] **Step 2: Run them.** `go test ./internal/claudeconfig` → fails to compile.
- [ ] **Step 3: Implement.** `internal/claudeconfig/settings.go` (new):

````go
// Package claudeconfig edits the statusLine key of a Claude Code settings
// file. The file is the user's: every byte outside that key is kept as it is
// (key order, number forms and spacing, which decoding into a map and
// encoding again would lose), and a file that is not plain JSON is refused.
package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const key = "statusLine"

// Command and RefreshSeconds are what GraphLume writes.
const (
	Command        = "graphlume statusline"
	RefreshSeconds = 10
)

// ErrOther means the file has a status line GraphLume did not write.
var ErrOther = errors.New("another status line is configured")

// ErrChanged means the file changed between reading and replacing it.
var ErrChanged = errors.New("the settings file changed while it was being edited; nothing was written")

// StatusLine is the statusLine setting.
type StatusLine struct {
	Type            string `json:"type"`
	Command         string `json:"command"`
	RefreshInterval int    `json:"refreshInterval,omitempty"`
}

// Ours reports whether s runs GraphLume's status line: as written here, or by
// the binary's full path.
func (s StatusLine) Ours() bool {
	f := strings.Fields(s.Command)
	if len(f) < 2 || f[1] != "statusline" {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(strings.Trim(f[0], `"'`)), ".exe")
	return base == "graphlume"
}

type member struct {
	name       string
	start, end int // the key's first byte to the value's last
	value      int // the value's first byte
}

// members locates the top-level members of a JSON object.
func members(data []byte) ([]member, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
	}
	if tok != json.Delim('{') {
		return nil, 0, errors.New("not a JSON object")
	}
	open := int(dec.InputOffset())
	var out []member
	prev := open
	for dec.More() {
		start := prev + len(data[prev:]) - len(bytes.TrimLeft(data[prev:], " \t\r\n,"))
		tok, err := dec.Token()
		if err != nil {
			return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
		}
		name, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
		}
		end := int(dec.InputOffset())
		out = append(out, member{name: name, start: start, end: end, value: end - len(raw)})
		prev = end
	}
	if _, err := dec.Token(); err != nil {
		return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
	}
	if rest := bytes.TrimSpace(data[dec.InputOffset():]); len(rest) > 0 {
		return nil, 0, errors.New("text after the JSON object")
	}
	return out, open, nil
}

func find(ms []member) (int, error) {
	at := -1
	for i, m := range ms {
		if m.name == key {
			if at >= 0 {
				return 0, fmt.Errorf("%q appears twice", key)
			}
			at = i
		}
	}
	return at, nil
}

// Read is the file's statusLine; ok is false when it has none.
func Read(data []byte) (s StatusLine, ok bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return s, false, nil
	}
	ms, _, err := members(data)
	if err != nil {
		return s, false, err
	}
	i, err := find(ms)
	if err != nil || i < 0 {
		return s, false, err
	}
	if err := json.Unmarshal(data[ms[i].value:ms[i].end], &s); err != nil {
		return s, true, fmt.Errorf("%q: %w", key, err)
	}
	return s, true, nil
}

// Set returns data with GraphLume's status line. One GraphLume did not write
// is replaced only when replace is set.
func Set(data []byte, replace bool) ([]byte, error) {
	want := fmt.Sprintf(`{"type": "command", "command": %q, "refreshInterval": %d}`, Command, RefreshSeconds)
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n  \"" + key + "\": " + want + "\n}\n"), nil
	}
	ms, open, err := members(data)
	if err != nil {
		return nil, err
	}
	i, err := find(ms)
	if err != nil {
		return nil, err
	}
	if i >= 0 {
		var have StatusLine
		err := json.Unmarshal(data[ms[i].value:ms[i].end], &have)
		if err == nil && have.Ours() {
			return data, nil // already there; the user's own options are kept
		}
		if !replace {
			return nil, ErrOther
		}
		return splice(data, ms[i].value, ms[i].end, want), nil
	}
	entry := "\"" + key + "\": " + want
	if len(ms) == 0 {
		return splice(data, open, open, "\n  "+entry), nil
	}
	// As the first member is set apart from the brace, so is this one from
	// the member before it.
	sep := string(data[open:ms[0].start])
	last := ms[len(ms)-1].end
	return splice(data, last, last, ","+sep+entry), nil
}

// Remove returns data without GraphLume's status line. Any other is left.
func Remove(data []byte) ([]byte, error) {
	s, ok, err := Read(data)
	if err != nil || !ok || !s.Ours() {
		return data, err
	}
	ms, open, err := members(data)
	if err != nil {
		return nil, err
	}
	i, err := find(ms)
	if err != nil {
		return nil, err
	}
	switch {
	case len(ms) == 1:
		return splice(data, open, ms[0].end, ""), nil
	case i == 0:
		return splice(data, ms[0].start, ms[1].start, ""), nil
	default:
		return splice(data, ms[i-1].end, ms[i].end, ""), nil
	}
}

func splice(data []byte, from, to int, with string) []byte {
	out := make([]byte, 0, len(data)+len(with))
	out = append(out, data[:from]...)
	out = append(out, with...)
	return append(out, data[to:]...)
}

// Edit applies change to the file at path. Nothing is written when change
// returns the same bytes. A symbolic link is followed, so a settings file
// kept with dotfiles stays a link; the mode is kept; the previous contents
// are kept beside it as <name>.graphlume.bak; the file is replaced whole or
// not at all.
func Edit(path string, change func([]byte) ([]byte, error)) (changed bool, err error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if _, lerr := os.Lstat(path); lerr == nil {
		return false, fmt.Errorf("%s is a link to a file that does not exist", path)
	}
	before, err := os.ReadFile(filepath.Clean(path))
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	after, err := change(before)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if bytes.Equal(before, after) {
		return false, nil
	}
	if !json.Valid(after) {
		return false, fmt.Errorf("%s: the edit did not produce valid JSON; nothing was written", path)
	}
	mode := fs.FileMode(0o600)
	if exists {
		fi, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		mode = fi.Mode().Perm()
		if err := replaceFile(path+".graphlume.bak", before, mode); err != nil {
			return false, fmt.Errorf("back up %s: %w", path, err)
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	if cur, err := os.ReadFile(filepath.Clean(path)); (err == nil) != exists || (exists && !bytes.Equal(cur, before)) {
		return false, ErrChanged
	}
	return true, replaceFile(path, after, mode)
}

func replaceFile(path string, data []byte, mode fs.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
````

- [ ] **Step 4: Verify.** `go test -race -count=1 ./internal/claudeconfig` → ok.
- [ ] **Step 5: Commit.**

```bash
git add internal/claudeconfig
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "claudeconfig: set and remove the statusLine key, keeping every other byte"
```

### Task 3: `graphlume statusline`, `install`, `remove` — phases 1 and 4

- [ ] **Step 1: Write the tests.** `internal/cli/statusline_test.go` (new):

````go
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func statusline(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	root := NewRoot()
	var out strings.Builder
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"statusline"}, args...))
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

// The status line reads nothing but its input: it works, and leaves nothing,
// in a project whose configuration every other command refuses.
func TestStatuslineTouchesNothing(t *testing.T) {
	home, dir := isolateHome(t), t.TempDir()
	t.Chdir(dir)
	t.Setenv("NO_COLOR", "1")
	if err := os.WriteFile(filepath.Join(dir, ".graphlume.yml"), []byte("{ not yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := statusline(t, `{"context_window":{"used_percentage":8}}`); got != "TTL -- | Ctx 8%\n" {
		t.Errorf("%q", got)
	}
	for _, bad := range []string{"", "{", "[]", "\x00"} {
		if got := statusline(t, bad); got != "GraphLume: no status data\n" {
			t.Errorf("%q: %q", bad, got)
		}
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(statusline(t, "{}", "--json")), &st); err != nil || st["schema_version"] != 1.0 || st["status"] != "ok" {
		t.Errorf("--json: %v %v", st, err)
	}
	for _, d := range []string{home, dir} {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if e.Name() != ".graphlume.yml" {
				t.Errorf("statusline left %s", filepath.Join(d, e.Name()))
			}
		}
	}
}

func TestStatuslineInstallAndRemove(t *testing.T) {
	home := isolateHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := "{\n  \"hooks\": {},\n  \"b\": 1\n}\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	statusline(t, "", "install")
	if got := readText(t, path); !strings.Contains(got, `"command": "graphlume statusline"`) || !strings.Contains(got, `"hooks": {}`) {
		t.Errorf("installed: %s", got)
	}
	if got := statusline(t, "", "install"); !strings.Contains(got, "Already") {
		t.Errorf("second install: %s", got)
	}
	statusline(t, "", "remove")
	if got := readText(t, path); got != doc {
		t.Errorf("after remove: %q, want %q", got, doc)
	}
	root := NewRoot()
	root.SetArgs([]string{"statusline", "install", "--scope", "project"})
	if err := root.Execute(); !errors.Is(err, errInvalidArgument) {
		t.Errorf("unknown scope: %v", err)
	}
}

func TestDoctorClaude(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	g := &Global{Project: root, Quiet: true}
	g.cfg.RepoRoot = root
	onPath := func(string) (string, error) { return "/bin/graphlume", nil }
	status := func(name string) string {
		for _, c := range claudeChecks(context.Background(), g, home, onPath) {
			if c.Name == name {
				return c.Status + ": " + c.Detail
			}
		}
		return "none"
	}
	write := func(rel, text string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name, prefix string) {
		t.Helper()
		if got := status(name); !strings.HasPrefix(got, prefix) {
			t.Errorf("%s = %q, want %s...", name, got, prefix)
		}
	}
	expect("status line", "warn: not set up")
	expect("MCP registration", "warn")
	expect("tool list", "ok: 1 tools")
	expect("cache plugins", "none")

	write(".claude/settings.json", `{"statusLine":{"command":"graphlume statusline"},"enabledPlugins":{"cache-maxxer@m":true}}`)
	expect("status line", "warn: set in")
	expect("cache plugins", "none")
	write(".claude/plugins/installed_plugins.json", `{"version":2,"plugins":{"cache-maxxer@m":[{}],"other@m":[{}]}}`)
	expect("cache plugins", "warn: enabled: cache-maxxer@m")
	write(".claude/settings.json", `{"statusLine":{"command":"graphlume statusline","refreshInterval":10},"enabledPlugins":{"cache-maxxer@m":false}}`)
	expect("status line", "ok: set in")
	expect("cache plugins", "none")
	write(".claude.json", `{"projects":{"`+root+`":{"mcpServers":{"graphlume":{}}}}}`)
	expect("MCP registration", "ok")
	onPath = func(string) (string, error) { return "", os.ErrNotExist }
	expect("status line", "warn: set in")
	write(".claude/settings.json", `{"statusLine":{"command":"mine.sh"}}`)
	expect("status line", "ok: another")
	write(".claude/settings.json", `{`)
	expect("status line", "warn")
	expect("cache plugins", "warn: not checked")
}
````

  `TestDoctorClaude` belongs to Task 5; leave it out of this commit, with the imports it alone uses.
- [ ] **Step 2: Implement.** `internal/cli/statusline.go` (new):

````go
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/cacheobs"
	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
)

// statuslineReadLimit is how long the status line waits for Claude Code's
// input, which is written before the command starts.
const statuslineReadLimit = 50 * time.Millisecond

// statuslineMargin is the spacing Claude Code adds around the line.
const statuslineMargin = 4

func newStatuslineCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "statusline",
		Short: "Show the session's prompt cache in Claude Code's status line",
		Long: `Prints one line for Claude Code's status line from the JSON Claude Code sends on
standard input: how long the prompt cache stays warm, its hit ratio, how full
the context is, and the 5-hour limit when there is one. For two minutes after a
cache miss it names the cause. When a 5-minute cache is about to go cold under
a context at least half full, it suggests a handoff.

  graphlume statusline install            set it up in ~/.claude/settings.json
  graphlume statusline install --scope local
  graphlume statusline remove

It reads standard input and writes standard output: no file, index, database or
network, and nothing is stored. It always exits 0, because Claude Code shows
nothing for a command that fails. The cache figures need Claude Code 2.1.251 or
later, miss causes 2.1.260. They cover the main conversation, not subagents.`,
		Args: cobra.NoArgs,
		// In place of the root's: that reads the project's configuration and
		// opens the request ledger, and this runs every few seconds.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, _ []string) error {
			st := cacheobs.NoData()
			if s, ok := cacheobs.Read(cmd.InOrStdin(), statuslineReadLimit); ok {
				st = cacheobs.NewState(s, time.Now())
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), st)
			}
			width := 0
			if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > statuslineMargin {
				width = n - statuslineMargin
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), cacheobs.Render(st, width, os.Getenv("NO_COLOR") == ""))
			return err
		},
	}
	cmd.AddCommand(newStatuslineInstallCmd(), newStatuslineRemoveCmd())
	return cmd
}

// statuslineSettings is the settings file a scope names.
func statuslineSettings(scope string) (string, error) {
	switch scope {
	case "user":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".claude", "settings.json"), nil
	case "local":
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(wd, ".claude", "settings.local.json"), nil
	}
	return "", fmt.Errorf("%w: --scope %q: want user or local", errInvalidArgument, scope)
}

const scopeHelp = "user (~/.claude/settings.json) or local (.claude/settings.local.json here: you only, this project)"

func newStatuslineInstallCmd() *cobra.Command {
	var scope string
	var replace bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Make this Claude Code's status line",
		Long: `Adds statusLine to a Claude Code settings file and changes nothing else in it.
The previous file is kept beside it as <name>.graphlume.bak. A status line
GraphLume did not write is left alone unless --replace is given.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := statuslineSettings(scope)
			if err != nil {
				return err
			}
			changed, err := claudeconfig.Edit(path, func(b []byte) ([]byte, error) { return claudeconfig.Set(b, replace) })
			if errors.Is(err, claudeconfig.ErrOther) {
				return fmt.Errorf("%w; run 'graphlume statusline install --replace' to replace it", err)
			}
			return statuslineSaid(cmd.OutOrStdout(), err, changed, "Added the status line to "+path+". Restart Claude Code to see it.", "Already in "+path+".")
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "user", scopeHelp)
	cmd.Flags().BoolVar(&replace, "replace", false, "replace a status line GraphLume did not write")
	return cmd
}

func newStatuslineRemoveCmd() *cobra.Command {
	var scope string
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Take GraphLume's status line out of Claude Code's settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := statuslineSettings(scope)
			if err != nil {
				return err
			}
			changed, err := claudeconfig.Edit(path, claudeconfig.Remove)
			return statuslineSaid(cmd.OutOrStdout(), err, changed, "Removed the status line from "+path+".", "GraphLume's status line is not in "+path+".")
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "user", scopeHelp)
	return cmd
}

func statuslineSaid(out io.Writer, err error, changed bool, did, didNot string) error {
	if err != nil {
		return err
	}
	if !changed {
		did = didNot
	}
	_, err = fmt.Fprintln(out, did)
	return err
}
````

`internal/cli/root.go`:

````diff
--- a/internal/cli/root.go
+++ b/internal/cli/root.go
@@ -149,6 +149,7 @@
 
 	root.AddCommand(
 		newInitCmd(g),
+		newStatuslineCmd(g),
 		newIndexCmd(g),
 		newIndexersCmd(g),
 		newSemanticCmd(g),
````

`internal/cli/groups.go`:

````diff
--- a/internal/cli/groups.go
+++ b/internal/cli/groups.go
@@ -52,7 +52,7 @@
 		"init": groupSetup, "setup": groupSetup, "index": groupSetup, "resolve": groupSetup, "migrate": groupSetup,
 		"scip": groupSetup, "indexers": groupSetup, "semantic": groupSetup, "enrich": groupSetup, "logs": groupSetup, "install": groupSetup,
 		"agent": groupSetup, "brief": groupSetup, "hooks": groupSetup, "watch": groupSetup, "clean": groupSetup, "uninstall": groupSetup,
-		"snapshot": groupSetup,
+		"snapshot": groupSetup, "statusline": groupSetup,
 
 		// Ask the graph.
 		"context": groupAsk, "search": groupAsk, "symbol": groupAsk, "explore": groupAsk,
````

- [ ] **Step 3: Document it.** In `docs/CLI.md`, before the ``### `snapshot` `` section, insert:

`````markdown
### `statusline`

Shows the session's prompt cache in Claude Code's status line. Claude Code runs
it and sends a JSON object on standard input; it prints one line:

```text
TTL 41s | Hit 91.00% | Ctx 62% | 5h 23% | ⚠ Miss: tools_changed (session +310.2kt) | → handoff before cold rebuild (~45.0kt)
```

| Part | Meaning |
|---|---|
| `TTL` | how long the cached prefix stays warm; `COLD` once it is not, `--` when Claude Code has not said, `Cache off` when no response reported cache tokens. Amber under 90 s and red under 30 s for a 5-minute cache, under 10 and 3 minutes for a 1-hour one |
| `Hit` | cache-read tokens as a share of all input tokens this session, cut to two decimals, never rounded up |
| `Ctx`, `5h` | context window used; the 5-hour limit used, when the account has one |
| `⚠ Miss` | for two minutes after a cache miss, its likely cause. The token count is the session's total for all misses |
| `→ handoff` | a 5-minute cache has under 60 s left and the context is at least half full: the `handoff` tool (or `/compact`) carries the work over for less than rebuilding the cache |

| Command | What it does |
|---|---|
| `statusline install [--scope user\|local] [--replace]` | Adds `statusLine` to `~/.claude/settings.json`, or to this project's `.claude/settings.local.json` with `--scope local`. Every other byte of the file is kept, and the previous file is kept as `<name>.graphlume.bak`. Another status line is left alone unless `--replace` is given |
| `statusline remove [--scope user\|local]` | Takes it out again; a status line GraphLume did not write is left |
| `statusline --json` | Prints the state as JSON (`schema_version` 1) instead of the line |

It reads standard input only, stores nothing and sends nothing. Cache figures
need Claude Code 2.1.251 or later (miss causes 2.1.260), cover the main
conversation and not its subagents, and appear once the folder is trusted.
`graphlume doctor --claude` checks the set-up.
`````

  Then regenerate the copies: `sh scripts/sync-cli-reference.sh && sh scripts/gen-llms-full.sh`.
- [ ] **Step 4: Verify.** `go test -race -count=1 -run 'Statusline|EveryCommand|CommandNames|CLIReference|Docs' ./internal/cli` → ok.
- [ ] **Step 5: Commit.**

```bash
git add internal/cli/statusline.go internal/cli/statusline_test.go internal/cli/root.go internal/cli/groups.go docs/CLI.md docs/reference/cli.md llms-full.txt
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "cli: statusline shows the prompt cache in Claude Code, with a handoff nudge before a cold rebuild"
```

### Task 4: Prefix guard — phase 2

- [ ] **Step 1: Write the test.** `internal/cli/prefix_stability_test.go` (new):

````go
package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

func listing(t *testing.T, srv *devmcp.Server) string {
	t.Helper()
	inv, err := srv.NewInvoker(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()
	tools, err := inv.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// What an agent is sent before its first question is the same whatever the
// repository holds, and whether or not it has an index yet.
func TestToolListDoesNotDependOnTheIndex(t *testing.T) {
	isolateHome(t)
	for _, p := range []config.MCPProfile{config.MCPCompact, config.MCPMinimal, config.MCPStandard, config.MCPFull} {
		var want string
		for _, kind := range []string{"go", "python", "no index"} {
			root := isolate(t)
			file, body := "main.go", "package main\n\nfunc main() {}\n"
			if kind == "python" {
				file, body = "app.py", "def handler():\n    return 1\n"
			}
			if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			open := openPendingAgentServer
			if kind != "no index" {
				for _, args := range [][]string{{"init"}, {"index"}} {
					if out, err := run(t, root, args...); err != nil {
						t.Fatalf("%v: %v\n%s", args, err, out)
					}
				}
				open = openAgentServer
			}
			g := &Global{Project: root, Quiet: true}
			cfg, err := config.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			g.cfg = cfg
			srv, stop, err := open(context.Background(), g, agentServerOptions{Profile: p})
			if err != nil {
				t.Fatalf("%s, %s: %v", p, kind, err)
			}
			got := listing(t, srv)
			stop()
			if want == "" {
				want = got
			} else if got != want {
				t.Errorf("%s: the tool list of the %s project differs (%d bytes, want %d)", p, kind, len(got), len(want))
			}
		}
	}
}
````

- [ ] **Step 2: Run it.** `go test -count=1 -run TestToolListDoesNotDependOnTheIndex ./internal/cli` → FAIL: `full: the tool list of the no index project differs (62074 bytes, want 70690)`.
- [ ] **Step 3: Fix.** The placeholder server gets the two dependencies the tool set depends on, and its instructions stop naming paths. An estate file that cannot be read now fails `serve` before the index exists too, as it already does after. `internal/cli/serve_noindex.go`:

````diff
--- a/internal/cli/serve_noindex.go
+++ b/internal/cli/serve_noindex.go
@@ -108,18 +108,33 @@
 		return nil, nil, fmt.Errorf("prepare a placeholder schema: %w", err)
 	}
 
-	srv, err := devmcp.New(devmcp.Deps{
+	// The tools a server has depend on these two being there, and a client
+	// keeps the list it is sent first: without them a session that began
+	// before the index existed never saw the report tools. Neither runs here;
+	// the middleware answers every call.
+	deps := devmcp.Deps{
 		Registry:    registry.New(db),
 		Graph:       graph.New(db, graph.WithCSR()),
 		Config:      cfg,
 		Judgeable:   bindsReferences,
 		SessionMode: opts.SessionMode,
-	})
+		Reports:     newReportRunner(cfg.RepoRoot),
+	}
+	estate, err := openServeEstate(cfg, opts.Estate)
 	if err != nil {
 		_ = db.Close()
 		_ = os.RemoveAll(tmp)
 		return nil, nil, err
 	}
+	if estate != nil {
+		deps.Estate = estate
+	}
+	srv, err := devmcp.New(deps)
+	if err != nil {
+		_ = db.Close()
+		_ = os.RemoveAll(tmp)
+		return nil, nil, err
+	}
 
 	root := cfg.RepoRoot
 	if abs, err := filepath.Abs(root); err == nil {
@@ -168,6 +183,11 @@
 	return `"` + path + `"`
 }
 
+// noIndexInstructions is the same text in every project.
+const noIndexInstructions = "STATE AT START-UP: this project had no index, so every tool answers with the commands that " +
+	"build one until it exists (graphlume init, graphlume index, graphlume resolve). Once it exists the tools answer " +
+	"normally without a restart.\n\n"
+
 const noIndexSummary = "GraphLume is running, but this project has no index yet, so no tool can answer."
 
 // absent is the answer to a tool call while there is no index: what is wrong,
@@ -364,9 +384,10 @@
 		if method == "initialize" {
 			res, err := next(ctx, method, req)
 			if init, ok := res.(*sdk.InitializeResult); ok && init != nil && err == nil {
-				init.Instructions = "STATE AT START-UP: this project had no index (" + p.db + " did not exist), so " +
-					"tools answer with how to build one until it exists: " + strings.Join(p.steps(), " && ") +
-					". Once it exists the tools answer normally without a restart.\n\n" + init.Instructions
+				// No path: instructions are part of what an agent is sent
+				// before its first question, and the answer to any tool call
+				// names the project and the commands.
+				init.Instructions = noIndexInstructions + init.Instructions
 			}
 			return res, err
 		}
````

- [ ] **Step 4: Verify.** `go test -race -count=1 -run 'ToolListDoes|NoIndex|Pending|Workspace|Serve' ./internal/cli` → ok.
- [ ] **Step 5: Commit.**

```bash
git add internal/cli/prefix_stability_test.go internal/cli/serve_noindex.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "serve: the same tools and start-up text before and after the index exists"
```

### Task 5: `graphlume doctor --claude` — phase 5

- [ ] **Step 1: Add `TestDoctorClaude`** (Task 3's file above) to `internal/cli/statusline_test.go`. Run it: fails to compile (`undefined: claudeChecks`).
- [ ] **Step 2: Implement.** `internal/cli/doctor_claude.go` (new):

````go
package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// cachePingers are plugins whose purpose is to send requests that keep the
// prompt cache warm.
var cachePingers = map[string]bool{"cache-maxxer": true, "claude-code-cache-warmer": true, "claude-code-cache-keep-warm": true}

// claudeChecks examines how Claude Code on this machine is set up to use
// GraphLume. It reads files only.
func claudeChecks(ctx context.Context, g *Global, home string, lookPath func(string) (string, error)) []check {
	root := g.Config().RepoRoot
	checks := []check{
		claudeStatusLineCheck(home, root, lookPath),
		claudeMCPCheck(home, root),
		claudeToolListCheck(ctx, g),
	}
	return append(checks, claudePluginChecks(home)...)
}

// claudeStatusLineCheck reads the settings files weakest first: the last one
// with a status line is the one in force (managed settings are not read).
func claudeStatusLineCheck(home, root string, lookPath func(string) (string, error)) check {
	c := check{Name: "status line", Status: "warn", Detail: "not set up", Remedy: "run 'graphlume statusline install'"}
	for _, path := range []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.local.json"),
	} {
		data, err := os.ReadFile(filepath.Clean(path))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var s claudeconfig.StatusLine
		var ok bool
		if err == nil {
			s, ok, err = claudeconfig.Read(data)
		}
		switch {
		case err != nil:
			return check{Name: "status line", Status: "warn", Detail: path + ": " + err.Error(), Remedy: "fix that file, then run 'graphlume doctor --claude' again"}
		case !ok:
		case !s.Ours():
			c = check{Name: "status line", Status: "ok", Detail: "another one is set in " + path}
		case s.RefreshInterval < 1:
			c = check{Name: "status line", Status: "warn", Detail: "set in " + path + " without refreshInterval",
				Impact: "the time the cache has left stands still while the session is idle",
				Remedy: "add \"refreshInterval\": 10 to statusLine in that file"}
		default:
			c = check{Name: "status line", Status: "ok", Detail: "set in " + path}
			if strings.HasPrefix(s.Command, "graphlume ") {
				if _, err := lookPath("graphlume"); err != nil {
					c.Status, c.Detail = "warn", c.Detail+", but graphlume is not on PATH"
					c.Remedy = "put graphlume on PATH, or write its full path in statusLine.command"
				}
			}
		}
	}
	return c
}

func claudeMCPCheck(home, root string) check {
	type servers struct {
		MCP map[string]json.RawMessage `json:"mcpServers"`
	}
	var user struct {
		servers
		Projects map[string]servers `json:"projects"`
	}
	for _, path := range []string{filepath.Join(home, ".claude.json"), filepath.Join(root, ".mcp.json")} {
		data, err := os.ReadFile(filepath.Clean(path))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = json.Unmarshal(data, &user)
		}
		if err != nil {
			return check{Name: "MCP registration", Status: "warn", Detail: path + ": " + err.Error(), Remedy: "fix that file"}
		}
		_, here := user.MCP[agentMCPName]
		if _, inProject := user.Projects[root].MCP[agentMCPName]; here || inProject {
			return check{Name: "MCP registration", Status: "ok", Detail: path}
		}
	}
	return check{Name: "MCP registration", Status: "warn", Detail: "GraphLume is not registered with Claude Code", Remedy: "run 'graphlume install'"}
}

// claudeToolListCheck lists the tools as a session would be sent them, twice,
// and prints their digest: the same build and profile give the same digest on
// every repository and machine.
func claudeToolListCheck(ctx context.Context, g *Global) check {
	a, n, err := toolListDigest(ctx, g)
	if err == nil {
		var b string
		if b, _, err = toolListDigest(ctx, g); err == nil && a != b {
			err = errors.New("two servers listed different tools")
		}
	}
	if err != nil {
		return check{Name: "tool list", Status: "fail", Detail: err.Error(), Impact: "a changing tool list makes the agent's prompt cache miss"}
	}
	return check{Name: "tool list", Status: "ok", Detail: fmt.Sprintf("%d tools, compact profile, sha256 %s", n, a[:16])}
}

func toolListDigest(ctx context.Context, g *Global) (digest string, tools int, err error) {
	srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{Profile: config.MCPCompact})
	if err != nil {
		return "", 0, err
	}
	defer stop()
	inv, err := srv.NewInvoker(ctx, "doctor")
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = inv.Close() }()
	list, err := inv.Tools(ctx)
	if err != nil {
		return "", 0, err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), len(list), nil
}

// claudePluginChecks warns of an enabled plugin that keeps the cache warm.
func claudePluginChecks(home string) []check {
	dir := filepath.Join(home, ".claude")
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	var settings struct {
		Enabled map[string]bool `json:"enabledPlugins"`
	}
	for name, into := range map[string]any{filepath.Join("plugins", "installed_plugins.json"): &installed, "settings.json": &settings} {
		data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, name)))
		if err == nil {
			err = json.Unmarshal(data, into)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return []check{{Name: "cache plugins", Status: "warn", Detail: "not checked: " + filepath.Join(dir, name) + " could not be read"}}
		}
	}
	var on []string
	for id := range installed.Plugins {
		name, _, _ := strings.Cut(id, "@")
		if cachePingers[name] && settings.Enabled[id] {
			on = append(on, id)
		}
	}
	if len(on) == 0 {
		return nil
	}
	sort.Strings(on)
	return []check{{Name: "cache plugins", Status: "warn", Detail: "enabled: " + strings.Join(on, ", "),
		Impact: "they send requests to keep the cache warm, so the time left GraphLume shows can be extended by a request you did not make",
		Remedy: "disable the plugin if you did not mean to pay for those requests"}}
}
````

`internal/cli/commands.go`:

````diff
--- a/internal/cli/commands.go
+++ b/internal/cli/commands.go
@@ -8,6 +8,7 @@
 	"fmt"
 	"io"
 	"os"
+	"os/exec"
 	"path/filepath"
 	"runtime"
 	"slices"
@@ -908,6 +909,7 @@
 	var vacuum bool
 	var size bool
 	var locks bool
+	var claude bool
 	var bundle bool
 	var bundleOut string
 	cmd := &cobra.Command{
@@ -952,6 +954,13 @@
 		RunE: func(cmd *cobra.Command, _ []string) error {
 			if bundle {
 				return runGenerateBundle(cmd, g, bundleOut)
+			}
+			if claude {
+				home, err := os.UserHomeDir()
+				if err != nil {
+					return err
+				}
+				return renderDoctor(cmd, g, claudeChecks(cmd.Context(), g, home, exec.LookPath), nil)
 			}
 			if locks {
 				r := inspectLocks(g.DBPath())
@@ -1138,6 +1147,7 @@
 		"measure the heuristic resolver against imported compiler facts")
 	cmd.Flags().BoolVar(&vacuum, "vacuum", false, "reclaim freelist pages and defragment index database")
 	cmd.Flags().BoolVar(&locks, "locks", false, "report who holds the index and enrichment locks, and the write-ahead log's size: the first thing to look at when something seems stuck")
+	cmd.Flags().BoolVar(&claude, "claude", false, "check only how Claude Code is set up to use GraphLume: status line, MCP registration, tool list and cache plugins; reads files, sends nothing")
 	cmd.Flags().BoolVar(&size, "size", false, "report where the space under .graphlume goes: each table with its indexes, the write-ahead log, free pages and compiler indexes")
 	cmd.Flags().BoolVarP(&bundle, "bundle", "b", false, "export a complete, sanitized issue diagnostic bundle (JSON) for reporting bugs")
 	cmd.Flags().StringVar(&bundleOut, "bundle-out", "", "output file path for --bundle")
````

- [ ] **Step 3: Document the flag** in `docs/CLI.md`'s `doctor` section: "`--claude` checks only how Claude Code is set up to use GraphLume: the status line, the MCP registration, the tool list's digest, and enabled plugins that keep the cache warm. It reads files and sends nothing." Regenerate the copies as in Task 3.
- [ ] **Step 4: Verify.** `go test -race -count=1 -run 'Doctor|Docs|CLIReference' ./internal/cli` → ok.
- [ ] **Step 5: Commit.**

```bash
git add internal/cli/doctor_claude.go internal/cli/commands.go internal/cli/statusline_test.go docs/CLI.md docs/reference/cli.md llms-full.txt
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "doctor: --claude checks the status line, MCP registration, tool list and cache plugins"
```

### Task 6: Full verification, once

- [ ] `golangci-lint run ./... && GOOS=windows golangci-lint run ./...` → 0 issues; `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/graphlume`.
- [ ] `go test -race ./...` → every package ok.
- [ ] Linux: the container gate (`run-gates.sh . 1.1.0 linux`).
- [ ] Process time, arm64 build, 100 runs with input on a pipe: p99 under 50 ms.
- [ ] No network: `scripts/verify-zero-egress.sh` with a `statusline` step added.
- [ ] By hand, with a **throwaway HOME**: `statusline install`, `doctor --claude`, `statusline remove`; the settings file is byte-identical afterwards.
- [ ] By hand, with the owner's go-ahead only (it edits the real `~/.claude/settings.json`): whether the desktop app and the terminal show the line.
- [ ] CHANGELOG entry under the release the owner chooses.

---

# Appendix: the test-running and hooks proposal (assessed, not planned)

GraphLume today reports which tests to run and the exact command (`tests`, `pr-impact`), ties a stack trace to the index with the owning definition and its tests (`trace-lookup`), detects repeated calls and failure streaks (the escalation advisory), and imports coverage. **It runs no tests**; the CLI reference says so.

| Point | Verdict | Reason |
|---|---|---|
| C. Failure slice from a trace | **Build** | `trace-lookup` does most of it, read-only. Add Go test, pytest and Vitest failure formats and a size budget. Under 400 tokens cannot be promised: a test body alone can exceed it |
| A. Affected tests (selection only) | **Build** | Selection exists per symbol; add a diff-scoped command. It must list what it could not see, and cannot replace a full run before merging: an unresolved reference is a missed test, and recall has not been measured |
| Coverage gap pairing | **Build** | `tests --gaps` exists; add the diff scope |
| 1. Running tests from the CLI | **Owner decision** | It would execute the repository's code, which GraphLume does nowhere without consent. Possible as an explicit command; not as an MCP tool by default |
| 2. Rewriting Bash commands in `PreToolUse` | **Do not build** | Omitting `permissionDecision`, as proposed, lets auto mode deny the rewritten command (documented). It also changes a command the person did not ask to change |
| 4. Blocking broad test runs | **Opt-in only** | `PreToolUse` exit 2 does block. But a blocked `go test ./...` also blocks the final check this kind of selection depends on |
| 6. Two-strike breaker | **Partly** | `PostToolUse` cannot block (exit 2 only shows stderr); the block would be a later `PreToolUse` on Edit. Keep it advisory: two failures are normal in test-first work |
| 6/D. `.claudeignore` | **Do not build** | Claude Code documents that the file has no effect; `Read` deny rules are the mechanism |
| D. `init --claude` scaffolding, Haiku subagent | **Small, opt-in** | `model: haiku` frontmatter is supported. Writing hooks into a committed `settings.json` runs commands for every teammate |
| Playwright runs, pass/fail history | **Do not build** | Outside a code graph's job; needs a writable store the index does not have |

Suggested order if wanted: failure slice, diff-scoped selection with a measured recall on real repositories, then a decision on running tests. `graphlume hook` would sit next to the existing `graphlume hooks` (git hooks); another name is needed.
