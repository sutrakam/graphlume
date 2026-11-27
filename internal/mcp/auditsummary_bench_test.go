package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeSyntheticAuditLog writes lines audit events to a file and returns its
// path. The mix is what a busy server records: twenty tools, four
// transports, mostly fast successful calls with a long tail, one failure in
// twenty. distinctSessions puts every line in its own session, the worst
// case for the per-session state a summary keeps; otherwise 41 sessions
// share the log.
func writeSyntheticAuditLog(tb testing.TB, lines int, distinctSessions bool) string {
	tb.Helper()
	tools := []string{"context", "callers", "callees", "symbol", "search", "impact", "tests", "prompt", "handoff",
		"skeleton", "taint", "explore", "references", "path", "why", "api", "db", "outline", "scope", "stats"}
	transports := []string{"mcp", "rest", "cli", "portal"}
	rng := rand.New(rand.NewSource(42))
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	path := filepath.Join(tb.TempDir(), "audit.jsonl")
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	w := bufio.NewWriter(f)
	for i := 0; i < lines; i++ {
		session := fmt.Sprintf("s%02d", rng.Intn(41))
		if distinctSessions {
			session = fmt.Sprintf("s%08x", i)
		}
		outcome := "ok"
		switch n := rng.Intn(100); {
		case n < 4:
			outcome = "tool_error"
		case n < 5:
			outcome = "protocol_error"
		}
		ev := AuditEvent{
			Time:            start.Add(time.Duration(i*300+rng.Intn(300)) * time.Second).Format(time.RFC3339),
			Session:         session,
			Transport:       transports[rng.Intn(len(transports))],
			Tool:            tools[rng.Intn(len(tools))],
			ArgShape:        []AuditArg{{Name: "name", Type: "string", Bytes: int64(3 + rng.Intn(38))}},
			ArgBytes:        int64(10 + rng.Intn(391)),
			DurationMS:      int64(rng.ExpFloat64() * 80),
			Outcome:         outcome,
			ResultBytes:     int64(50 + rng.Intn(39951)),
			StructuredBytes: int64(rng.Intn(20001)),
			CitedFiles:      int64(rng.Intn(13)),
			CitedFileBytes:  int64(rng.Intn(400001)),
			Empty:           rng.Intn(100) < 8,
			ArgHash:         fmt.Sprintf("%08x", rng.Uint32()),
		}
		b, err := json.Marshal(ev)
		if err != nil {
			tb.Fatal(err)
		}
		_, _ = w.Write(b)
		_ = w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		tb.Fatal(err)
	}
	if err := f.Close(); err != nil {
		tb.Fatal(err)
	}
	return path
}

// BenchmarkStatsSummary100kLines is `graphlume stats` on a 100,000-line audit
// log, read from a file the way the command reads it. The budget (PLAN §6.4)
// is 1 s per 100k lines with memory that does not grow with the log; the
// distinct_sessions case is the worst one for the per-session state.
func BenchmarkStatsSummary100kLines(b *testing.B) {
	for _, tc := range []struct {
		name     string
		distinct bool
	}{{"shared_sessions", false}, {"distinct_sessions", true}} {
		b.Run(tc.name, func(b *testing.B) {
			path := writeSyntheticAuditLog(b, 100_000, tc.distinct)
			if st, err := os.Stat(path); err == nil {
				b.SetBytes(st.Size())
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f, err := os.Open(path)
				if err != nil {
					b.Fatal(err)
				}
				sum, err := SummarizeAudit(f, AuditSummaryOptions{})
				_ = f.Close()
				if err != nil {
					b.Fatal(err)
				}
				if sum.Calls != 100_000 {
					b.Fatalf("summarised %d calls, want 100000", sum.Calls)
				}
			}
		})
	}
}
