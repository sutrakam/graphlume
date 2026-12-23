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
