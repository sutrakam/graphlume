package observe

// Operator metrics for a shared server, served as Prometheus text on /metrics.
//
// This is not telemetry export. The OTel providers in telemetry.go send data
// off the machine to a collector the user picked and are held to "shape, never
// subject". /metrics is the opposite arrangement: the operator of a shared
// server scrapes their own process, behind the server's own token, and wants
// to know which repository, tool and token name a load or an error belongs to.
// Those labels are therefore allowed here, and only here. They are still
// bounded: a repo id and a token name are chosen by the operator, the tool is
// one of GraphLume's own (or "unregistered"), and the number of series is
// capped so a client cannot grow the process by inventing names.
//
// The exposition is written directly (text format 0.0.4) rather than through a
// client library: three families and a histogram do not justify a dependency.

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxMetricSeries bounds the distinct label sets of each family. A label set
// past the bound is counted under "other" instead of being stored.
const maxMetricSeries = 1000

const overflowLabel = "other"

type callKey struct{ repo, tool, token string }

type callStat struct {
	calls, errors uint64
	buckets       []uint64 // cumulative-free counts per latencyBuckets entry
	count         uint64
	sum           float64
}

type watchStat struct {
	updates uint64
	lag     float64 // seconds the most recent update took after its trigger
}

// ServeMetrics counts calls, latency and errors per repository, tool and token
// name, and watcher updates and lag per repository.
type ServeMetrics struct {
	mu    sync.Mutex
	calls map[callKey]*callStat
	watch map[string]*watchStat

	snap snapshotState
}

// NewServeMetrics returns an empty set.
func NewServeMetrics() *ServeMetrics {
	return &ServeMetrics{calls: map[callKey]*callStat{}, watch: map[string]*watchStat{}}
}

var serveMetrics = NewServeMetrics()

// Serve is the process-wide set that the MCP layer and the watcher record into
// and that /metrics exposes.
func Serve() *ServeMetrics { return serveMetrics }

// Call records one tool call. repo and token may be empty (a single-repo
// server, a server without named tokens).
func (m *ServeMetrics) Call(repo, tool, token string, d time.Duration, failed bool) {
	if m == nil {
		return
	}
	defer m.snapshotSoon()
	m.mu.Lock()
	defer m.mu.Unlock()
	k := callKey{repo, tool, token}
	st := m.calls[k]
	if st == nil {
		if len(m.calls) >= maxMetricSeries {
			k = callKey{overflowLabel, overflowLabel, overflowLabel}
			st = m.calls[k]
		}
		if st == nil {
			st = &callStat{buckets: make([]uint64, len(latencyBuckets))}
			m.calls[k] = st
		}
	}
	st.calls++
	if failed {
		st.errors++
	}
	s := secs(d)
	st.count++
	st.sum += s
	for i, ub := range latencyBuckets {
		if s <= ub {
			st.buckets[i]++
			break
		}
	}
}

// WatchUpdate records one applied index update and how long it took from the
// change that triggered it.
func (m *ServeMetrics) WatchUpdate(repo string, lag time.Duration) {
	if m == nil {
		return
	}
	defer m.snapshotSoon()
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.watch[repo]
	if st == nil {
		if len(m.watch) >= maxMetricSeries {
			repo = overflowLabel
			st = m.watch[repo]
		}
		if st == nil {
			st = &watchStat{}
			m.watch[repo] = st
		}
	}
	st.updates++
	st.lag = secs(lag)
}

// Handler serves the Prometheus text exposition. Authentication is the
// caller's: this handler assumes the request is already allowed.
func (m *ServeMetrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			return
		}
		m.write(w)
	})
}

func (m *ServeMetrics) write(w io.Writer) {
	m.mu.Lock()
	keys := make([]callKey, 0, len(m.calls))
	for k := range m.calls {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.repo != b.repo {
			return a.repo < b.repo
		}
		if a.tool != b.tool {
			return a.tool < b.tool
		}
		return a.token < b.token
	})
	calls := make([]callStat, len(keys))
	for i, k := range keys {
		c := *m.calls[k]
		c.buckets = append([]uint64(nil), c.buckets...)
		calls[i] = c
	}
	repos := make([]string, 0, len(m.watch))
	for r := range m.watch {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	watches := make([]watchStat, len(repos))
	for i, r := range repos {
		watches[i] = *m.watch[r]
	}
	m.mu.Unlock()

	lbl := func(k callKey) string {
		return fmt.Sprintf(`repo="%s",tool="%s",token="%s"`, promEscape(k.repo), promEscape(k.tool), promEscape(k.token))
	}
	var b strings.Builder
	b.WriteString("# HELP graphlume_calls_total Tool calls served.\n# TYPE graphlume_calls_total counter\n")
	for i, k := range keys {
		fmt.Fprintf(&b, "graphlume_calls_total{%s} %d\n", lbl(k), calls[i].calls)
	}
	b.WriteString("# HELP graphlume_call_errors_total Tool calls that failed.\n# TYPE graphlume_call_errors_total counter\n")
	for i, k := range keys {
		fmt.Fprintf(&b, "graphlume_call_errors_total{%s} %d\n", lbl(k), calls[i].errors)
	}
	b.WriteString("# HELP graphlume_call_duration_seconds Tool call latency.\n# TYPE graphlume_call_duration_seconds histogram\n")
	for i, k := range keys {
		var cum uint64
		for j, ub := range latencyBuckets {
			cum += calls[i].buckets[j]
			fmt.Fprintf(&b, "graphlume_call_duration_seconds_bucket{%s,le=\"%s\"} %d\n", lbl(k), strconv.FormatFloat(ub, 'g', -1, 64), cum)
		}
		fmt.Fprintf(&b, "graphlume_call_duration_seconds_bucket{%s,le=\"+Inf\"} %d\n", lbl(k), calls[i].count)
		fmt.Fprintf(&b, "graphlume_call_duration_seconds_sum{%s} %s\n", lbl(k), strconv.FormatFloat(calls[i].sum, 'g', -1, 64))
		fmt.Fprintf(&b, "graphlume_call_duration_seconds_count{%s} %d\n", lbl(k), calls[i].count)
	}
	b.WriteString("# HELP graphlume_watch_updates_total Index updates applied by the watcher.\n# TYPE graphlume_watch_updates_total counter\n")
	for i, r := range repos {
		fmt.Fprintf(&b, "graphlume_watch_updates_total{repo=\"%s\"} %d\n", promEscape(r), watches[i].updates)
	}
	b.WriteString("# HELP graphlume_watch_lag_seconds Seconds the latest update took from the change that triggered it.\n# TYPE graphlume_watch_lag_seconds gauge\n")
	for i, r := range repos {
		fmt.Fprintf(&b, "graphlume_watch_lag_seconds{repo=\"%s\"} %s\n", promEscape(r), strconv.FormatFloat(watches[i].lag, 'g', -1, 64))
	}
	_, _ = io.WriteString(w, b.String())
}

// promEscape escapes a label value as the text format requires.
func promEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(s)
}
