package discover

import (
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
)

// Line is one source of savings: what would have reached the agent, and what
// did.
type Line struct {
	Events     int64 `json:"events"`
	Raw        int64 `json:"raw_bytes"`
	Compressed int64 `json:"compressed_bytes"`
	// Saved is Raw - Compressed, in tokens. It is negative when what was
	// shown was longer, which a short failure with its code can be.
	Saved int64 `json:"tokens_saved"`
	// Basis says what Raw is.
	Basis string `json:"basis"`
	// FollowUp is what the same session read of the same file after the
	// guard answered (Read guard only; 0 when the recorder kept no reads).
	FollowUp int64 `json:"follow_up_read_bytes,omitempty"`
}

// Day is one local calendar day.
type Day struct {
	Date   string `json:"date"`
	Events int64  `json:"events"`
	Saved  int64  `json:"tokens_saved"`
}

// MCP is what the project's audit log says about GraphLume's MCP answers. It
// is not part of the total: what an agent would have read instead is not
// known, and NamedBytes is only the most it can have been.
type MCP struct {
	Calls       int64 `json:"calls"`
	ResultBytes int64 `json:"result_bytes"`
	NamedBytes  int64 `json:"named_file_bytes"`
	Skeletons   int64 `json:"skeleton_calls"`
}

// Gain is the savings ledger of a project.
type Gain struct {
	Days       int    `json:"days"`
	Since      string `json:"since"`
	Wrap       Line   `json:"wrapped_commands"`
	Failed     int64  `json:"wrapped_failures"`
	Logs       int64  `json:"tee_logs"`
	Read       Line   `json:"read_guard"`
	Grep       Line   `json:"grep_guard"`
	Decisions  int64  `json:"hook_decisions"`
	Passed     int64  `json:"passed_through"`
	TotalRaw   int64  `json:"total_raw_bytes"`
	TotalShown int64  `json:"total_compressed_bytes"`
	TotalSaved int64  `json:"total_tokens_saved"`
	ByDay      []Day  `json:"by_day"`
	MCP        *MCP   `json:"mcp,omitempty"`
	Estimate   string `json:"token_basis"`
}

// Sum adds up rows, the ledger's rows since the window began.
func Sum(rows []hookledger.Row, days int, since time.Time) Gain {
	g := Gain{
		Days: days, Since: since.UTC().Format(time.RFC3339), ByDay: []Day{},
		Wrap:     Line{Basis: "measured: what the command printed, and what was shown"},
		Read:     Line{Basis: "upper bound: the whole file, less the outline; the parts read afterwards are not subtracted"},
		Grep:     Line{Basis: "estimate: a line for each definition and caller, less the answer"},
		Estimate: "bytes / 4",
	}
	at := map[string]int{}
	for _, r := range rows {
		var l *Line
		switch {
		case r.ExitCode != nil:
			l = &g.Wrap
			if *r.ExitCode != 0 {
				g.Failed++
			}
			if r.TeePath != "" {
				g.Logs++
			}
		default:
			g.Decisions++
			switch r.Route {
			case hookledger.RouteRead:
				l = &g.Read
			case hookledger.RouteGrep:
				l = &g.Grep
			case hookledger.RoutePassthrough:
				g.Passed++
			}
		}
		if l == nil {
			continue
		}
		l.Events++
		l.Raw += r.Raw
		l.Compressed += r.Compressed
		day := r.Time.Local().Format("2006-01-02")
		i, ok := at[day]
		if !ok {
			i = len(g.ByDay)
			at[day] = i
			g.ByDay = append(g.ByDay, Day{Date: day})
		}
		g.ByDay[i].Events++
		g.ByDay[i].Saved += r.Raw - r.Compressed
	}
	for _, l := range []*Line{&g.Wrap, &g.Read, &g.Grep} {
		l.Saved = (l.Raw - l.Compressed) / 4
		g.TotalRaw += l.Raw
		g.TotalShown += l.Compressed
	}
	for i := range g.ByDay {
		g.ByDay[i].Saved /= 4
	}
	// From the bytes, so the total is not short by each line's rounding.
	g.TotalSaved = (g.TotalRaw - g.TotalShown) / 4
	return g
}

// SumNet is Sum with the Read guard's figure made net: from each file it
// answered for, it subtracts what the same session then read of that file
// (the PostToolUse recorder's rows). With no read rows it is Sum.
func SumNet(rows []hookledger.Row, reads []hookledger.ReadRow, days int, since time.Time) Gain {
	g := Sum(rows, days, since)
	if len(reads) == 0 {
		return g
	}
	type key struct{ session, hash string }
	first := map[key]time.Time{}
	for _, r := range rows {
		if r.ExitCode != nil || r.Route != hookledger.RouteRead {
			continue
		}
		k := key{r.Session, r.Hash}
		if t, ok := first[k]; !ok || r.Time.Before(t) {
			first[k] = r.Time
		}
	}
	byDay := map[string]int{}
	for i, d := range g.ByDay {
		byDay[d.Date] = i
	}
	for _, rd := range reads {
		t, ok := first[key{rd.Session, rd.Hash}]
		if rd.Rewritten || !ok || rd.Time.Before(t) {
			continue
		}
		g.Read.FollowUp += rd.Bytes
		if i, ok := byDay[rd.Time.Local().Format("2006-01-02")]; ok {
			g.ByDay[i].Saved -= rd.Bytes / 4
		}
	}
	g.Read.Saved = (g.Read.Raw - g.Read.Compressed - g.Read.FollowUp) / 4
	g.Read.Basis = "net: the whole file, less the outline, less what the session read of that file afterwards"
	g.TotalShown += g.Read.FollowUp
	g.TotalSaved = (g.TotalRaw - g.TotalShown) / 4
	return g
}
