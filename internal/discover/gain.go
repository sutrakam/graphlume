package discover

import (
	"sort"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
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
	// SearchedAnyway is the answers the same session followed with the text
	// search for the same name (Grep guard only). They are not Events and
	// nothing of theirs is in Raw: the search ran, so nothing was kept out.
	// What they showed is in Compressed.
	SearchedAnyway int64 `json:"searched_anyway,omitempty"`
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
	Days   int    `json:"days"`
	Since  string `json:"since"`
	Wrap   Line   `json:"wrapped_commands"`
	Failed int64  `json:"wrapped_failures"`
	Logs   int64  `json:"tee_logs"`
	Read   Line   `json:"read_guard"`
	Grep   Line   `json:"grep_guard"`
	// ReadBack is what sandbox_query returned of the wrapped commands' kept
	// logs: shown after all, so it counts against the total.
	ReadBack Line `json:"kept_output_read_back"`
	// Symbols is the definitions read_symbol returned in place of their
	// files. It is not part of the total: whether the file would have been
	// read whole is not known.
	Symbols Line `json:"symbol_reads"`
	// Repeats is shell output less the lines the agent already had.
	Repeats    Line   `json:"repeated_output"`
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
		Wrap:     Line{Basis: "measured: what the command printed, up to the 30,000 bytes Claude Code shows of one output, and what was shown"},
		Read:     Line{Basis: "upper bound: what the Read would have returned (at most its first 2,000 lines), less the lines read and the outline; the parts read afterwards are not subtracted"},
		Grep:     Line{Basis: "the answer is added to a search that runs, so it kept nothing out and its size counts as shown; a row from when the search was denied is an estimate of what it would have printed, and nothing when the search followed"},
		Estimate: "bytes / 4",
	}
	at := map[string]int{}
	day := func(t time.Time) *Day {
		d := t.Local().Format("2006-01-02")
		i, ok := at[d]
		if !ok {
			i = len(g.ByDay)
			at[d] = i
			g.ByDay = append(g.ByDay, Day{Date: d})
		}
		return &g.ByDay[i]
	}
	searched := searchedAnyway(rows)
	for i, r := range rows {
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
				if searched[i] {
					// Answered, and then searched: the answer was shown and
					// nothing was kept out.
					g.Grep.SearchedAnyway++
					g.Grep.Compressed += r.Compressed
					day(r.Time).Saved -= r.Compressed
					continue
				}
				l = &g.Grep
			case hookledger.RoutePassthrough:
				g.Passed++
			}
		}
		if l == nil {
			continue
		}
		raw, shown := r.Raw, r.Compressed
		switch l {
		case &g.Read:
			raw = readRaw(r)
		case &g.Wrap:
			// Either is cut by the client at the same place.
			raw, shown = hookledger.WrapReturn(raw), hookledger.WrapReturn(shown)
		}
		l.Events++
		l.Raw += raw
		l.Compressed += shown
		d := day(r.Time)
		d.Events++
		d.Saved += raw - shown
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

// searchedAnyway marks the rows of a Grep the guard answered whose session
// later ran a Grep for the same name that went through: the text search the
// answer names, or the same search narrowed (the router keeps both under the
// name's hash). A row with no session is linked to nothing.
func searchedAnyway(rows []hookledger.Row) map[int]bool {
	type key struct{ session, hash string }
	later := map[key]bool{}
	out := map[int]bool{}
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.ExitCode != nil || r.Tool != "Grep" || r.Session == "" {
			continue
		}
		k := key{r.Session, r.Hash}
		switch r.Route {
		case hookledger.RoutePassthrough:
			later[k] = true
		case hookledger.RouteGrep:
			if later[k] {
				out[i] = true
			}
		}
	}
	return out
}

// readRaw is what a Read guard row kept out, bounded by what one Read can
// return (hookledger.ReadMaxBytes): a row written before the router knew that
// bound holds the whole of a file of any size.
func readRaw(r hookledger.Row) int64 {
	return min(max(r.Raw, 0), hookledger.ReadMaxBytes)
}

// SumNet is Sum with the Read guard's figure made net: from each file it
// answered for, it subtracts what the same session then read of that file
// (the PostToolUse recorder's rows). With no read rows it is Sum.
//
// Two bounds keep the figure inside what the guard can have done. The Read
// the hook narrowed is itself recorded when it runs, and its lines are
// already out of the row's Raw, so it is not a follow-up. And the follow-ups
// of one file subtract at most what the guard kept out of that file: reading
// a part twice costs what it costs with or without the guard. So a file's
// net saving is never more than the Read would have returned, and never less
// than the outline it was shown.
//
// A Read of the file after it changed is not a follow-up: the text is new, and
// would have been read with or without the guard. A Read whose file hash was
// not recorded is taken to be of the same text.
func SumNet(rows []hookledger.Row, reads []hookledger.ReadRow, days int, since time.Time) Gain {
	g := Sum(rows, days, since)
	if len(reads) == 0 {
		return g
	}
	type key struct{ session, hash string }
	first := map[key]time.Time{}
	left := map[key]int64{} // what follow-ups can still subtract
	for _, r := range rows {
		if r.ExitCode != nil || r.Route != hookledger.RouteRead {
			continue
		}
		k := key{r.Session, r.Hash}
		if t, ok := first[k]; !ok || r.Time.Before(t) {
			first[k] = r.Time
		}
		left[k] += readRaw(r)
	}
	byDay := map[string]int{}
	for i, d := range g.ByDay {
		byDay[d.Date] = i
	}
	narrowed := map[key]bool{}            // the hook narrowed a Read that has not been seen to run
	answered := map[key]map[string]bool{} // the file hashes the guard answered for
	for _, rd := range reads {
		k := key{rd.Session, rd.Hash}
		if rd.Rewritten {
			// The hook's own note of a narrowing (ranged), or of a Write it
			// denied (not ranged).
			if rd.Ranged {
				narrowed[k] = true
			}
			continue
		}
		t, ok := first[k]
		if !ok || rd.Time.Before(t) {
			continue
		}
		if narrowed[k] {
			narrowed[k] = false
			if rd.Ranged { // the narrowed Read itself
				if answered[k] == nil {
					answered[k] = map[string]bool{}
				}
				answered[k][rd.FileHash] = true
				continue
			}
		}
		if of := answered[k]; rd.FileHash != "" && len(of) > 0 && !of[""] && !of[rd.FileHash] {
			continue // the file has changed since
		}
		n := min(rd.Bytes, left[k])
		if n <= 0 {
			continue
		}
		left[k] -= n
		g.Read.FollowUp += n
		if i, ok := byDay[rd.Time.Local().Format("2006-01-02")]; ok {
			g.ByDay[i].Saved -= n / 4
		}
	}
	g.Read.Saved = (g.Read.Raw - g.Read.Compressed - g.Read.FollowUp) / 4
	g.Read.Basis = "net: what the Read would have returned (at most its first 2,000 lines), less the lines read and the outline, less what the session read of that file afterwards while it was unchanged"
	g.TotalShown += g.Read.FollowUp
	g.TotalSaved = (g.TotalRaw - g.TotalShown) / 4
	return g
}

// AddEvents puts the ledger's MCP events in the report. A kept log read back
// was shown, so it comes off the total. Lines left out of a wrapped command's
// output come off what the wrapper is counted to have shown: the bytes it
// printed are in the total once. A definition read by symbol is listed
// and not added, against its file counted once a day: an agent that reads five
// definitions of one file would have read that file once.
func (g *Gain) AddEvents(events []hookledger.Event) {
	g.ReadBack.Basis = "cost: what sandbox_query returned of wrapped commands' kept output"
	g.Repeats.Basis = "measured: what the commands printed, less the lines the same agent already had; what was shown again when a command was repeated comes off"
	g.Symbols.Basis = "upper bound, not added: each file read whole once a day in place of its definitions"
	byDay := map[string]int{}
	for i, d := range g.ByDay {
		byDay[d.Date] = i
	}
	seen := map[string]bool{}
	var twice int64 // bytes of wrapped output that both rows would count
	for _, e := range events {
		day := e.Time.Local().Format("2006-01-02")
		switch e.Source {
		case hookledger.SourceSandboxQuery:
			g.ReadBack.Events++
			g.ReadBack.Compressed += e.Shown
			if i, ok := byDay[day]; ok {
				g.ByDay[i].Saved -= e.Shown / 4
			}
		case hookledger.SourceRepeat:
			if e.Raw > 0 {
				g.Repeats.Events++
			}
			g.Repeats.Raw += e.Raw
			g.Repeats.Compressed += e.Shown
			if e.Wrapped {
				twice += max(e.Raw, e.Shown)
			}
			i, ok := byDay[day]
			if !ok {
				i = len(g.ByDay)
				byDay[day] = i
				g.ByDay = append(g.ByDay, Day{Date: day})
			}
			g.ByDay[i].Events++
			g.ByDay[i].Saved += (e.Raw - e.Shown) / 4
		case hookledger.SourceReadSymbol:
			g.Symbols.Compressed += e.Shown
			if e.PathKey == "" {
				continue // the rest of an answer already counted
			}
			g.Symbols.Events++
			if k := day + e.PathKey; !seen[k] {
				seen[k] = true
				g.Symbols.Raw += e.Raw
			}
		}
	}
	g.ReadBack.Saved = -g.ReadBack.Compressed / 4
	g.Symbols.Saved = (g.Symbols.Raw - g.Symbols.Compressed) / 4
	sort.Slice(g.ByDay, func(i, j int) bool { return g.ByDay[i].Date < g.ByDay[j].Date })
	g.Repeats.Saved = (g.Repeats.Raw - g.Repeats.Compressed) / 4
	g.TotalRaw += g.Repeats.Raw - twice
	g.TotalShown += g.ReadBack.Compressed + g.Repeats.Compressed - twice
	g.TotalSaved = (g.TotalRaw - g.TotalShown) / 4
}
