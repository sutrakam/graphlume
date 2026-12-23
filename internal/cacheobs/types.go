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
