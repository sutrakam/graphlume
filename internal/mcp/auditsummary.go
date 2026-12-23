package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- audit summary
//
// WHAT AN AUDIT LOG ADDS UP TO.
//
// stats answers for one live session and forgets it. The audit log
// is the record that outlives sessions, so the questions a person asks about a
// week of agent work ("which tools are used, how often do they fail, which
// calls are slow") are answered by reading it back.
//
// The summary is built from the numbers in the log and nothing else. It never
// reads the arguments: they say what someone was working on, and a summary a
// person pastes into a ticket should not carry that with it.
//
// A log grows for as long as it is left on, so it is read as a stream and kept
// as aggregates. Every dimension is bounded, including the ones whose keys come
// from the file: a log is a file on disk, and a file on disk can hold anything.

const (
	// maxAuditLineBytes bounds one line. A real event is a few kilobytes at
	// most (arguments are cut at auditArgBytes before they are written); a
	// longer line is not one, and is skipped without being held in memory.
	maxAuditLineBytes = 1 << 20

	// The most distinct keys kept per dimension. Past it, further keys are
	// counted together under auditOtherKey.
	maxAuditTools      = 256
	maxAuditTransports = 32
	// Ten years of days. A log covering more is summarised with --since.
	maxAuditDays     = 3660
	maxAuditSessions = 128

	// maxLoopKeys bounds the (tool, argument hash) pairs the loop detector
	// remembers, and maxStreakSessions the sessions whose failure streak it
	// follows. Past either, the least recently seen is forgotten, so a long
	// log keeps detecting new loops instead of going blind after the first
	// few hundred distinct calls.
	maxLoopKeys       = 256
	maxStreakSessions = 128

	// auditOtherKey collects the keys past a dimension's bound.
	auditOtherKey = "(other)"

	// DefaultSlowestCalls is how many of the slowest calls a summary lists.
	DefaultSlowestCalls = 10
	// MaxSlowestCalls bounds that list.
	MaxSlowestCalls = 100
)

// AuditSummaryOptions narrows and shapes a summary.
type AuditSummaryOptions struct {
	// Since and Until bound the events counted, by their own timestamps:
	// Since is inclusive, Until exclusive. A zero value leaves that side open.
	Since, Until time.Time
	// Slowest is how many of the slowest calls to list. Zero means
	// DefaultSlowestCalls; it is capped at MaxSlowestCalls.
	Slowest int
	// Session filters events to a single session ID when non-empty.
	Session string
	// TokenSpikeThreshold flags calls whose estimated tokens >= threshold (default 8000).
	TokenSpikeThreshold int64
}

// AuditSummary is an audit log reduced to totals.
type AuditSummary struct {
	Calls    int64 `json:"calls"`
	Failures int64 `json:"failures"`
	// FailureRate is Failures / Calls, from 0 to 1. Zero when there are no
	// calls.
	FailureRate float64 `json:"failure_rate"`

	// First and Last are the earliest and latest counted call (RFC 3339, UTC).
	First string `json:"first,omitempty"`
	Last  string `json:"last,omitempty"`

	ResultBytes           int64 `json:"result_bytes"`
	EstimatedResultTokens int64 `json:"estimated_result_tokens"`
	StructuredBytes       int64 `json:"structured_bytes"`
	// DurationMS sums the whole milliseconds the log records per call, so a
	// call faster than a millisecond adds nothing to it.
	DurationMS int64 `json:"duration_ms"`

	Tools      []AuditGroup `json:"tools"`
	Transports []AuditGroup `json:"transports"`
	// Days are UTC calendar days, oldest first.
	Days    []AuditGroup `json:"days"`
	Slowest []AuditCall  `json:"slowest"`

	// CitedFiles sums the cited-file figures the log carries. See CitedFiles
	// for what it is and is not; summed across sessions, a file named in two
	// sessions is counted in both.
	CitedFiles *CitedFiles `json:"cited_files,omitempty"`

	// SkippedLines are lines that were not audit events. OutsideRange are
	// events excluded by Since or Until; FilteredSession those excluded by
	// Session.
	SkippedLines    int64 `json:"skipped_lines"`
	OutsideRange    int64 `json:"outside_range"`
	FilteredSession int64 `json:"filtered_session,omitempty"`

	TokenBasis    Basis  `json:"token_basis"`
	TokenEstimate string `json:"token_estimate"`

	// LegacyArgumentEvents counts events, anywhere in the file, written by a
	// version before 1.1.0 that kept the call's arguments as sent. Only the
	// count is reported; `graphlume stats --purge-args` removes them.
	LegacyArgumentEvents int64 `json:"legacy_argument_events,omitempty"`

	// UndeclaredNameEvents counts events, anywhere in the file, whose tool
	// name or an argument name GraphLume does not declare: written before
	// 1.1.0, when such names were kept. They are counted under (unknown)
	// here; `graphlume stats --purge-args` replaces them in the file.
	UndeclaredNameEvents int64 `json:"undeclared_name_events,omitempty"`

	// SessionCount is how many sessions the counted calls came from. On
	// stateless HTTP a call without a session is counted in its client's
	// group instead (AuditGroupKey), and ClientGroups says how many of
	// SessionCount are such groups: each may be several conversations, and
	// its loops and streaks are per client, not per conversation.
	SessionCount       int64    `json:"session_count,omitempty"`
	ClientGroups       int64    `json:"client_groups,omitempty"`
	LoopCount          int64    `json:"loop_count,omitempty"`
	FailureStreakCount int64    `json:"failure_streak_count,omitempty"`
	TokenSpikeCount    int64    `json:"token_spike_count,omitempty"`
	Recommendations    []string `json:"recommendations,omitempty"`
}

// AuditGroup is the calls sharing one tool, one transport or one day.
type AuditGroup struct {
	Name                  string  `json:"name"`
	Calls                 int64   `json:"calls"`
	ToolErrors            int64   `json:"tool_errors"`
	ProtocolErrors        int64   `json:"protocol_errors"`
	FailureRate           float64 `json:"failure_rate"`
	EmptyCount            int64   `json:"empty_count,omitempty"`
	EmptyRate             float64 `json:"empty_rate,omitempty"`
	ResultBytes           int64   `json:"result_bytes"`
	EstimatedResultTokens int64   `json:"estimated_result_tokens"`
	SharePct              float64 `json:"share_pct,omitempty"`
	AvgTokensPerCall      int64   `json:"avg_tokens_per_call,omitempty"`
	DurationMS            int64   `json:"duration_ms"`
	SlowestMS             int64   `json:"slowest_ms"`
	P50MS                 int64   `json:"p50_ms,omitempty"`
	P95MS                 int64   `json:"p95_ms,omitempty"`
	P99MS                 int64   `json:"p99_ms,omitempty"`
	CitedFiles            int64   `json:"cited_files,omitempty"`
	CitedFileBytes        int64   `json:"cited_file_bytes,omitempty"`
}

// AuditCall is one call in the slowest list. It carries no arguments.
type AuditCall struct {
	Time        string `json:"time"`
	Tool        string `json:"tool"`
	Transport   string `json:"transport"`
	Outcome     string `json:"outcome"`
	DurationMS  int64  `json:"duration_ms"`
	ResultBytes int64  `json:"result_bytes"`
}

// latencyBucketBounds are the upper bounds of the latency histogram, in
// milliseconds; the last bucket holds everything slower than 60 s. The 1 and
// 2 ms buckets exist because warm answers land there: with 5 ms as the first
// bound a 1 ms and a 5 ms answer were the same number.
var latencyBucketBounds = [latencyBuckets]int64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000, -1}

const latencyBuckets = 16

// LatencyOverflowMS is the percentile reported when it falls in the last
// bucket: more than 60 s, by how much the histogram cannot say. Text output
// prints it as ">60s".
const LatencyOverflowMS = 60001

// auditGroups aggregates one dimension under a bound on its distinct keys.
type auditGroups struct {
	max     int
	byKey   map[string]*AuditGroup
	buckets map[string]*[latencyBuckets]int64
}

func newAuditGroups(limit int) *auditGroups {
	return &auditGroups{
		max:     limit,
		byKey:   make(map[string]*AuditGroup),
		buckets: make(map[string]*[latencyBuckets]int64),
	}
}

func (g *auditGroups) add(key string, ev *AuditEvent, tokens int64) {
	row, ok := g.byKey[key]
	if !ok {
		// The two collecting rows are fixed keys, so they do not count
		// against the bound they exist to enforce.
		if len(g.byKey) >= g.max && key != auditUnknownTool && key != auditOtherKey {
			key = auditOtherKey
			row = g.byKey[key]
		}
		if row == nil {
			row = &AuditGroup{Name: key}
			g.byKey[key] = row
			g.buckets[key] = &[latencyBuckets]int64{}
		}
	}
	row.Calls++
	if ev.Empty {
		row.EmptyCount++
	}
	switch ev.Outcome {
	case outcomeToolError:
		row.ToolErrors++
	case outcomeProtocolError:
		row.ProtocolErrors++
	}
	row.ResultBytes += ev.ResultBytes
	row.EstimatedResultTokens += tokens
	row.DurationMS += ev.DurationMS
	row.SlowestMS = max(row.SlowestMS, ev.DurationMS)
	row.CitedFiles += ev.CitedFiles
	row.CitedFileBytes += ev.CitedFileBytes

	g.buckets[key][latencyBucket(ev.DurationMS)]++
}

// latencyBucket is the histogram bucket a duration falls in.
func latencyBucket(ms int64) int {
	for i, bound := range latencyBucketBounds {
		if bound < 0 || ms <= bound {
			return i
		}
	}
	return latencyBuckets - 1
}

// percentileFromBuckets is the upper bound of the bucket holding the q-th
// quantile, or LatencyOverflowMS when that is the last bucket.
func percentileFromBuckets(b *[latencyBuckets]int64, total int64, q float64) int64 {
	if total <= 0 || b == nil {
		return 0
	}
	target := int64(float64(total)*q + 0.999999)
	if target < 1 {
		target = 1
	}
	var acc int64
	for i, count := range b {
		acc += count
		if acc >= target {
			if latencyBucketBounds[i] > 0 {
				return latencyBucketBounds[i]
			}
			return LatencyOverflowMS
		}
	}
	return LatencyOverflowMS
}

// lruCounter remembers a bounded number of keys, forgetting the least
// recently touched one when a new key arrives at the bound. The scan for the
// oldest is linear, and the bound is a few hundred.
type lruCounter[V any] struct {
	max     int
	seq     int64
	entries map[string]*lruEntry[V]
}

type lruEntry[V any] struct {
	value V
	seen  int64
}

func newLRU[V any](limit int) *lruCounter[V] {
	return &lruCounter[V]{max: limit, entries: make(map[string]*lruEntry[V], limit)}
}

// get returns the key's value, creating it (and evicting the least recently
// touched key if the bound is reached), and marks it touched.
func (l *lruCounter[V]) get(key string) *V {
	l.seq++
	if e, ok := l.entries[key]; ok {
		e.seen = l.seq
		return &e.value
	}
	if len(l.entries) >= l.max {
		// chosen, not oldest == "", says whether a key was picked: "" is a
		// real key (every stdio event's session).
		oldest, at, chosen := "", int64(0), false
		for k, e := range l.entries {
			if !chosen || e.seen < at || (e.seen == at && k < oldest) {
				oldest, at, chosen = k, e.seen, true
			}
		}
		delete(l.entries, oldest)
	}
	e := &lruEntry[V]{seen: l.seq}
	l.entries[key] = e
	return &e.value
}

// rows returns the groups ordered by less, with failure rates, shares, and
// latency percentiles filled in.
func (g *auditGroups) rows(less func(a, b AuditGroup) bool) []AuditGroup {
	var totalTokens int64
	for _, row := range g.byKey {
		totalTokens += row.EstimatedResultTokens
	}
	out := make([]AuditGroup, 0, len(g.byKey))
	for k, row := range g.byKey {
		r := *row
		r.FailureRate = rate(r.ToolErrors+r.ProtocolErrors, r.Calls)
		r.EmptyRate = rate(r.EmptyCount, r.Calls)
		if r.Calls > 0 {
			r.AvgTokensPerCall = r.EstimatedResultTokens / r.Calls
		}
		if totalTokens > 0 {
			r.SharePct = float64(r.EstimatedResultTokens) * 100.0 / float64(totalTokens)
		}
		b := g.buckets[k]
		r.P50MS = percentileFromBuckets(b, r.Calls, 0.50)
		r.P95MS = percentileFromBuckets(b, r.Calls, 0.95)
		r.P99MS = percentileFromBuckets(b, r.Calls, 0.99)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

func rate(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return float64(part) / float64(whole)
}

func byCallsThenName(a, b AuditGroup) bool {
	if a.Calls != b.Calls {
		return a.Calls > b.Calls
	}
	return a.Name < b.Name
}

func byName(a, b AuditGroup) bool { return a.Name < b.Name }

// validTransport reports whether s is a front-end name as the server writes
// them: a short lower-case word.
func validTransport(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// SummarizeAudit reads an audit log and reduces it to totals per tool, per
// transport and per day, the slowest calls, and the failure rate.
//
// Lines that are not audit events are counted and skipped, never fatal: a log
// that was cut off mid-write, or that someone appended a note to, still has
// every other line in it.
func SummarizeAudit(r io.Reader, opts AuditSummaryOptions) (AuditSummary, error) {
	return summarizeAudit(r, opts, declaredVocabulary())
}

// summarizeAudit is SummarizeAudit against a given vocabulary.
func summarizeAudit(r io.Reader, opts AuditSummaryOptions, vocab auditVocabulary) (AuditSummary, error) {
	keep := opts.Slowest
	if keep <= 0 {
		keep = DefaultSlowestCalls
	}
	keep = min(keep, MaxSlowestCalls)
	spikeThresh := opts.TokenSpikeThreshold
	if spikeThresh <= 0 {
		spikeThresh = 8000
	}

	sum := AuditSummary{TokenBasis: BasisTokenCount, TokenEstimate: EstimateMethod}
	tools := newAuditGroups(maxAuditTools)
	transports := newAuditGroups(maxAuditTransports)
	days := newAuditGroups(maxAuditDays)
	sessions := make(map[string]bool)
	loops := newLRU[[]time.Time](maxLoopKeys)
	streaks := newLRU[int64](maxStreakSessions)
	var (
		first, last time.Time
		slowest     []AuditCall
		citedFiles  int64
		citedBytes  int64
	)

	readErr := decodeAuditLines(r, vocab, func(p parsedAuditLine) {
		if p.tooLong {
			sum.SkippedLines++
			return
		}
		if p.blank {
			return
		}
		ev, when, ok := p.ev, p.when, p.ok
		if !ok {
			sum.SkippedLines++
			return
		}
		if len(ev.LegacyArguments) > 0 || ev.LegacyArgsCut {
			sum.LegacyArgumentEvents++
		}
		if p.undeclared {
			sum.UndeclaredNameEvents++
		}
		if (!opts.Since.IsZero() && when.Before(opts.Since)) || (!opts.Until.IsZero() && !when.Before(opts.Until)) {
			sum.OutsideRange++
			return
		}
		if opts.Session != "" && ev.Session != opts.Session {
			sum.FilteredSession++
			return
		}
		group := AuditGroupKey(ev)
		if group != "" && len(sessions) < maxAuditSessions {
			sessions[group] = true
		}

		tokens := EstimateTokens(ev.ResultBytes)
		if tokens >= spikeThresh {
			sum.TokenSpikeCount++
		}
		// A streak is three failed or empty answers in a row within one
		// session: interleaved sessions are separate agents, and one's
		// failure says nothing about the other's. A stateless call with no
		// session counts in its client's group.
		streak := streaks.get(group)
		if ev.Outcome != outcomeOK || ev.Empty {
			*streak++
			if *streak == 3 {
				sum.FailureStreakCount++
			}
		} else {
			*streak = 0
		}
		if ev.ArgHash != "" {
			// A loop is the same call (tool and argument hash) three times
			// within five minutes, in one session or client group: two
			// agents asking the same thing are not one agent going round.
			window := loops.get(group + "\x00" + ev.Tool + ":" + ev.ArgHash)
			cutoff := when.Add(-5 * time.Minute)
			kept := (*window)[:0]
			for _, pt := range *window {
				if !pt.Before(cutoff) {
					kept = append(kept, pt)
				}
			}
			kept = append(kept, when)
			// Four times are enough to tell "reached three" from "already
			// past it", so a burst of thousands holds four, not thousands.
			if len(kept) > 4 {
				kept = append(kept[:0], kept[len(kept)-4:]...)
			}
			*window = kept
			if len(kept) == 3 {
				sum.LoopCount++
			}
		}
		sum.Calls++
		if ev.Outcome != outcomeOK {
			sum.Failures++
		}
		sum.ResultBytes += ev.ResultBytes
		sum.EstimatedResultTokens += tokens
		sum.StructuredBytes += ev.StructuredBytes
		sum.DurationMS += ev.DurationMS
		citedFiles += ev.CitedFiles
		citedBytes += ev.CitedFileBytes
		if first.IsZero() || when.Before(first) {
			first = when
		}
		if when.After(last) {
			last = when
		}

		tools.add(ev.Tool, &ev, tokens)
		transports.add(ev.Transport, &ev, tokens)
		days.add(when.Format("2006-01-02"), &ev, tokens)
		slowest = keepSlowest(slowest, keep, AuditCall{
			Time:        when.Format(time.RFC3339),
			Tool:        ev.Tool,
			Transport:   ev.Transport,
			Outcome:     ev.Outcome,
			DurationMS:  ev.DurationMS,
			ResultBytes: ev.ResultBytes,
		})
	})
	if readErr != nil {
		return AuditSummary{}, fmt.Errorf("read audit log: %w", readErr)
	}

	sum.FailureRate = rate(sum.Failures, sum.Calls)
	sum.SessionCount = int64(len(sessions))
	for g := range sessions {
		if strings.HasPrefix(g, UnknownSession+" ") {
			sum.ClientGroups++
		}
	}
	sum.Tools = tools.rows(byCallsThenName)
	for _, tg := range sum.Tools {
		if tg.Name == "search" && tg.SharePct > 35 && tg.EmptyRate > 0.30 {
			sum.Recommendations = append(sum.Recommendations, "Use 'symbol' or 'context' before 'search' to cut discovery tokens.")
		}
		if tg.Name == "explore" && tg.Calls > 0 && tg.ResultBytes/tg.Calls > 12*1024 {
			sum.Recommendations = append(sum.Recommendations, "Prefer 'outline' for structural overview before reading full 'explore' excerpts.")
		}
	}
	if sum.LoopCount > 0 {
		sum.Recommendations = append(sum.Recommendations, fmt.Sprintf("Detected %d repeated-call loop(s); inspect agent retry behavior.", sum.LoopCount))
	}
	if !first.IsZero() {
		sum.First, sum.Last = first.Format(time.RFC3339), last.Format(time.RFC3339)
	}
	sum.Transports = transports.rows(byCallsThenName)
	sum.Days = days.rows(byName)
	sum.Slowest = slowest
	if sum.Slowest == nil {
		sum.Slowest = []AuditCall{}
	}
	if citedFiles > 0 {
		sum.CitedFiles = &CitedFiles{
			Files:           citedFiles,
			Bytes:           citedBytes,
			EstimatedTokens: EstimateTokens(citedBytes),
			Meaning:         citedFilesSummedMeaning,
		}
	}
	return sum, nil
}

// parsedAuditLine is one line of the log, read and decoded.
type parsedAuditLine struct {
	ev         AuditEvent
	when       time.Time
	ok         bool
	tooLong    bool
	blank      bool
	undeclared bool // the tool or an argument name is not GraphLume's own
}

// auditBatchLines is how many lines are decoded as one unit of work.
const auditBatchLines = 512

type auditBatch struct {
	raw    [][]byte
	parsed []parsedAuditLine
	done   chan struct{}
}

// decodeAuditLines reads the log and hands every line to consume, decoded and
// in file order. JSON decoding, most of the cost, runs on several cores: the
// reader cuts the log into batches, workers decode them, and consume sees
// each batch whole and in order. At most a few batches are in flight, so
// memory stays bounded however long the log is. The error is the read's,
// nil at the end of the log.
func decodeAuditLines(r io.Reader, vocab auditVocabulary, consume func(parsedAuditLine)) error {
	workers := min(max(runtime.GOMAXPROCS(0)-1, 1), 8)
	work := make(chan *auditBatch, workers)
	ordered := make(chan *auditBatch, 2*workers)
	var readErr error
	go func() {
		defer close(work)
		defer close(ordered)
		br := bufio.NewReaderSize(r, 256<<10)
		for {
			b := &auditBatch{done: make(chan struct{})}
			for len(b.raw) < auditBatchLines {
				line, tooLong, err := readAuditLine(br)
				if err != nil {
					if !errors.Is(err, io.EOF) {
						readErr = err
					}
					break
				}
				if tooLong {
					line = nil
				}
				b.raw = append(b.raw, line)
				if tooLong {
					b.raw[len(b.raw)-1] = tooLongMarker
				}
			}
			n := len(b.raw) // read before the batch is handed over
			if n == 0 {
				return
			}
			ordered <- b
			work <- b
			if n < auditBatchLines {
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range work {
				b.parsed = make([]parsedAuditLine, len(b.raw))
				for i, line := range b.raw {
					switch {
					case len(line) > 0 && &line[0] == &tooLongMarker[0]:
						b.parsed[i].tooLong = true
					case len(bytes.TrimSpace(line)) == 0:
						b.parsed[i].blank = true
					default:
						b.parsed[i] = parseAuditLine(line, vocab)
					}
				}
				b.raw = nil
				close(b.done)
			}
		}()
	}
	for b := range ordered {
		<-b.done
		for _, p := range b.parsed {
			consume(p)
		}
	}
	wg.Wait()
	return readErr
}

// tooLongMarker stands in a batch for a line over maxAuditLineBytes; it is
// recognised by identity, never by content.
var tooLongMarker = []byte{0}

// parseAuditLine decodes one line and normalises what will be used as a key.
// ok is false for anything that is not an audit event this build understands.
// A tool GraphLume does not declare is counted as auditUnknownTool, so no
// name a client chose is printed.
func parseAuditLine(line []byte, vocab auditVocabulary) parsedAuditLine {
	var p parsedAuditLine
	if err := json.Unmarshal(line, &p.ev); err != nil {
		return p
	}
	// A configuration change line is part of the log but not a tool call: it
	// is neither counted nor reported as damage.
	var kind struct {
		Event string `json:"event"`
	}
	if json.Unmarshal(line, &kind) == nil && kind.Event == ConfigChangeKind {
		p.blank = true
		return p
	}
	when, err := time.Parse(time.RFC3339, p.ev.Time)
	if err != nil || p.ev.Tool == "" {
		return p
	}
	switch p.ev.Outcome {
	case outcomeOK, outcomeToolError, outcomeProtocolError:
	default:
		return p
	}
	if p.ev.Tool != auditUnknownTool {
		declared, ok := vocab[p.ev.Tool]
		if !ok {
			p.ev.Tool, p.undeclared = auditUnknownTool, true
		}
		for _, a := range p.ev.ArgShape {
			if _, ok := declared[a.Name]; !ok && a.Name != "" && a.Name != auditMoreArgs {
				p.undeclared = true
				break
			}
		}
	}
	if !validTransport(p.ev.Transport) {
		p.ev.Transport = auditOtherKey
	}
	// Sizes and durations are added up; a negative one is a damaged line and
	// must not be able to subtract from the totals.
	p.ev.ResultBytes = max(p.ev.ResultBytes, 0)
	p.ev.StructuredBytes = max(p.ev.StructuredBytes, 0)
	p.ev.DurationMS = max(p.ev.DurationMS, 0)
	p.ev.CitedFiles = max(p.ev.CitedFiles, 0)
	p.ev.CitedFileBytes = max(p.ev.CitedFileBytes, 0)
	p.when, p.ok = when.UTC(), true
	return p
}

// keepSlowest inserts c into a list held slowest-first and at most keep long.
// Among equally slow calls the earlier one is listed first.
func keepSlowest(list []AuditCall, keep int, c AuditCall) []AuditCall {
	at := sort.Search(len(list), func(i int) bool {
		if list[i].DurationMS != c.DurationMS {
			return list[i].DurationMS < c.DurationMS
		}
		return list[i].Time > c.Time
	})
	if at >= keep {
		return list
	}
	list = append(list, AuditCall{})
	copy(list[at+1:], list[at:])
	list[at] = c
	if len(list) > keep {
		list = list[:keep]
	}
	return list
}

// readAuditLine reads one line of any length while holding at most
// maxAuditLineBytes of it. tooLong reports a line that was over the bound and
// has been discarded. The error is io.EOF once there is nothing left to read.
func readAuditLine(br *bufio.Reader) (line []byte, tooLong bool, err error) {
	read := false
	for {
		chunk, isPrefix, rerr := br.ReadLine()
		if rerr != nil {
			if errors.Is(rerr, io.EOF) && read {
				return line, tooLong, nil
			}
			return nil, false, rerr
		}
		read = true
		if !tooLong {
			if len(line)+len(chunk) > maxAuditLineBytes {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if !isPrefix {
			return line, tooLong, nil
		}
	}
}

// AuditPurgeReport says what PurgeAuditArguments did.
type AuditPurgeReport struct {
	// Lines is every line read. Purged is the events whose arguments were
	// removed. Dropped is the lines that were not audit events, or too long to
	// read, and were left out because what they hold cannot be checked.
	Lines    int64 `json:"lines"`
	Purged   int64 `json:"purged"`
	Scrubbed int64 `json:"scrubbed"`
	Dropped  int64 `json:"dropped"`
}

// PurgeAuditArguments copies an audit log from r to w without the arguments
// older versions recorded, and replaces any undeclared tool or argument names
// with declared equivalents and hashes.
func PurgeAuditArguments(r io.Reader, w io.Writer, salt []byte) (AuditPurgeReport, error) {
	return purgeAuditLog(r, w, salt, declaredVocabulary())
}

func purgeAuditLog(r io.Reader, w io.Writer, salt []byte, vocab auditVocabulary) (AuditPurgeReport, error) {
	var rep AuditPurgeReport
	br := bufio.NewReaderSize(r, 64<<10)
	bw := bufio.NewWriterSize(w, 64<<10)
	for {
		line, tooLong, err := readAuditLine(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return rep, fmt.Errorf("read audit log: %w", err)
		}
		rep.Lines++
		if len(bytes.TrimSpace(line)) == 0 && !tooLong {
			continue
		}
		var fields map[string]json.RawMessage
		if tooLong || json.Unmarshal(line, &fields) != nil || fields == nil {
			rep.Dropped++
			continue
		}
		scrubbed := dropMisspelledKeys(fields)
		args, had := fields["arguments"]
		_, hadCut := fields["arguments_truncated"]
		if had || hadCut {
			rep.Purged++
			if _, ok := fields["arg_shape"]; !ok && had {
				legacyShape(fields, args, salt, vocab)
			}
			delete(fields, "arguments")
			delete(fields, "arguments_truncated")
		}
		if scrubEventNames(fields, salt, vocab) || scrubbed {
			rep.Scrubbed++
		}
		out, err := json.Marshal(fields)
		if err != nil {
			rep.Dropped++
			continue
		}
		if _, err := bw.Write(append(out, '\n')); err != nil {
			return rep, err
		}
	}
	return rep, bw.Flush()
}

// auditEventKeys are the JSON keys an AuditEvent can have.
var auditEventKeys = func() []string {
	var keys []string
	rt := reflect.TypeFor[AuditEvent]()
	for i := range rt.NumField() {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}()

// dropMisspelledKeys removes every key that equals a known one only when case
// is ignored. encoding/json reads "TOOL" into Tool, so such a key would reach
// the summary as the tool while escaping every check on "tool".
func dropMisspelledKeys(fields map[string]json.RawMessage) bool {
	changed := false
	for k := range fields {
		for _, known := range auditEventKeys {
			if k != known && strings.EqualFold(k, known) {
				delete(fields, k)
				changed = true
				break
			}
		}
	}
	return changed
}

// legacyShape gives an event from before 1.1.0 the shape its arguments would
// be recorded with now.
func legacyShape(fields map[string]json.RawMessage, args json.RawMessage, salt []byte, vocab auditVocabulary) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		// Cut arguments were stored as a string; their shape is unknown, only
		// their size.
		fields["arg_shape"] = rawJSON([]AuditArg{{Type: "truncated", Bytes: int64(len(trimmed))}})
		return
	}
	var tool string
	_ = json.Unmarshal(fields["tool"], &tool)
	shape, unknown := argShape(args, vocab[tool])
	if len(shape) > 0 {
		fields["arg_shape"] = rawJSON(shape)
	}
	if len(unknown) > 0 {
		fields["unknown_args"] = rawJSON(len(unknown))
		fields["unknown_arg_hash"] = rawJSON(auditNameHash(salt, "args", unknown...))
	}
}

// scrubEventNames replaces, in one decoded event, every name GraphLume does
// not declare: the tool by auditUnknownTool and tool_hash, and argument names
// by unknown_args and unknown_arg_hash. It reports whether it changed anything.
func scrubEventNames(fields map[string]json.RawMessage, salt []byte, vocab auditVocabulary) bool {
	changed := false
	rawTool, present := fields["tool"]
	var tool string
	if present && json.Unmarshal(rawTool, &tool) != nil {
		tool = string(rawTool)
	}
	declared, known := vocab[tool]
	if present && tool != auditUnknownTool && !known {
		fields["tool"] = rawJSON(auditUnknownTool)
		fields["tool_hash"] = rawJSON(auditNameHash(salt, "tool", tool))
		changed = true
	}
	rawShape, ok := fields["arg_shape"]
	if !ok {
		return changed
	}
	var shape []AuditArg
	if json.Unmarshal(rawShape, &shape) != nil {
		delete(fields, "arg_shape")
		return true
	}
	kept := make([]AuditArg, 0, len(shape))
	var dropped []string
	for _, a := range shape {
		if _, ok := declared[a.Name]; ok || a.Name == "" || a.Name == auditMoreArgs {
			kept = append(kept, a)
			continue
		}
		dropped = append(dropped, a.Name)
	}
	if len(dropped) == 0 {
		return changed
	}
	sort.Strings(dropped)
	var prior int
	_ = json.Unmarshal(fields["unknown_args"], &prior)
	fields["unknown_args"] = rawJSON(max(prior, 0) + len(dropped))
	fields["unknown_arg_hash"] = rawJSON(auditNameHash(salt, "args", dropped...))
	if len(kept) > 0 {
		fields["arg_shape"] = rawJSON(kept)
	} else {
		delete(fields, "arg_shape")
	}
	return true
}

// rawJSON encodes a value of a type that always encodes.
func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
