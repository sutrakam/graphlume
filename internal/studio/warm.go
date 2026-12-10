package studio

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// seedCalls are the questions the screens ask when they open, in the order a
// person is likely to need them: the shell first (every page asks overview
// and policy), then Overview, Health, the tour and the rest. The warm-up asks
// them in the background as soon as the server is listening, so that the
// first visit to each screen is answered from the cache.
//
// A screen that changes what it asks is not broken by this list: its call is
// simply not warm, and the cache keeps its answer from the first visit on.
// Calls are canonical JSON (sorted keys), as the cache keys them.
var seedCalls = []warmCall{
	{"overview", `{}`},
	{"policy", `{}`},
	{"coverage", `{}`},
	{"blindspots", `{}`},
	{"hotspots", `{"limit":10}`},
	{"deadcode", `{"limit":10,"min_certainty":"possible"}`},
	{"hotspots", `{"limit":50}`},
	{"structure", `{"depth":2,"owners":false}`},
	{"graph", `{"query":"SELECT language, files, definitions, relationships FROM run_language_stats WHERE files > 0 ORDER BY files DESC"}`},
	{"graph", `{"query":"SELECT confidence, COUNT(*) AS n FROM committed_edges_v GROUP BY confidence"}`},
	{"busfactor", `{}`},
	{"vulns", `{}`},
	{"tour", `{}`},
	{"adr", `{}`},
	{"structure", `{"depth":1,"include_subfolders":true,"limit":500,"path":""}`},
	{"structure", `{"depth":1,"include_subfolders":true,"limit":200,"path":""}`},
	{"endpoints", `{"limit":200}`},
	{"endpoints", `{}`},
	{"tables", `{"limit":1}`},
	{"config", `{"limit":1}`},
	{"events", `{}`},
	{"arch", `{}`},
	{"deps", `{}`},
	{"licenses", `{}`},
	{"busfactor", `{"commits":200,"limit":50}`},
	{"busfactor", `{"limit":50,"months":12,"offset":0}`},
	{"graph", `{"limit":12,"query":"SELECT s.name AS name, s.fqn AS fqn, f.path AS path, s.start_line AS line, s.kind AS kind, COUNT(DISTINCT e.src_id) AS callers\nFROM symbols s JOIN files f ON f.id = s.file_id JOIN edges_v e ON e.dst_id = s.id AND e.kind = 'CALLS'\nWHERE s.kind IN ('function', 'method') AND NOT (f.path LIKE '%\\_test.%' ESCAPE '\\' OR f.path LIKE '%.test.%' OR f.path LIKE '%.spec.%' OR f.path LIKE '%/tests/%' OR f.path LIKE '%/test/%' OR f.path LIKE '%/__tests__/%' OR f.path LIKE 'test/%' OR f.path LIKE 'tests/%')\nGROUP BY s.id ORDER BY callers DESC, s.name LIMIT 12"}`},
	{"graph", `{"query":"SELECT s.name AS name, s.fqn AS fqn, f.path AS path, s.start_line AS line, COUNT(*) AS n FROM committed_edges_v e JOIN symbols s ON s.id = e.dst_id JOIN files f ON f.id = s.file_id WHERE e.kind = 'CALLS' GROUP BY s.id ORDER BY n DESC, s.name LIMIT 1"}`},
	{"lessons", `{"top":100}`},
}

// warmWorkers is how many warm-up calls run at once. Two keeps the machine
// free for the person's own first page, which joins any call already running.
const warmWorkers = 2

// revisionPoll is how often the watcher reads the revision to notice a
// re-index made by another process.
const revisionPoll = 2 * time.Second

// startWarm runs the warm-up and then watches for a new revision, until ctx
// ends. before, when set, runs first, beside the warm-up (it loads what many
// tools share, such as the symbol index). done, when set, is told how long the
// warm-up took and how many calls it asked.
func (c *answerCache) startWarm(ctx context.Context, before func(context.Context), done func(time.Duration, int)) {
	go func() {
		start := time.Now()
		calls := make([]warmCall, 0, len(c.seeds))
		for _, s := range c.seeds {
			// Spelled as the cache keys a person's call, whatever the
			// spelling above.
			if args, ok := canonicalArgs([]byte(s.Args)); ok && cacheableTools[s.Tool] {
				calls = append(calls, warmCall{Tool: s.Tool, Args: args})
			}
		}
		finished := make(chan struct{})
		if before != nil {
			go func() {
				defer close(finished)
				before(ctx)
			}()
		} else {
			close(finished)
		}
		c.warm(ctx, calls, warmWorkers)
		// The tour's steps each open on their source: warm those too.
		if follow := c.tourFollowUps(); len(follow) > 0 {
			c.warm(ctx, follow, warmWorkers)
			calls = append(calls, follow...)
		}
		<-finished
		if done != nil && ctx.Err() == nil {
			done(time.Since(start), len(calls))
		}
		c.watch(ctx, revisionPoll)
	}()
}

// maxTourFollowUps bounds the source excerpts the warm-up asks for the tour.
const maxTourFollowUps = 12

// tourFollowUps are the definition calls the tour screen makes for its steps,
// read from the cached tour answer: {name: entry, path, line} where the stop's
// "where" is path:line (see screens/tour/parse.js, splitWhere).
func (c *answerCache) tourFollowUps() []warmCall {
	c.mu.Lock()
	e, ok := c.entries[anonymous+"\x00tour\x00{}"]
	c.mu.Unlock()
	if !ok {
		return nil
	}
	var body struct {
		Result struct {
			Stops []struct {
				Entry string `json:"entry"`
				Where string `json:"where"`
			} `json:"stops"`
		} `json:"result"`
	}
	if json.Unmarshal(e.body, &body) != nil {
		return nil
	}
	var out []warmCall
	for _, st := range body.Result.Stops {
		if st.Entry == "" || len(out) >= maxTourFollowUps {
			continue
		}
		args := map[string]any{"name": st.Entry, "path": st.Where}
		if i := strings.LastIndexByte(st.Where, ':'); i > 0 {
			if n, err := strconv.Atoi(st.Where[i+1:]); err == nil {
				args["path"], args["line"] = st.Where[:i], n
			}
		}
		raw, err := json.Marshal(args)
		if err != nil {
			continue
		}
		out = append(out, warmCall{Tool: "definition", Args: string(raw)})
	}
	return out
}
