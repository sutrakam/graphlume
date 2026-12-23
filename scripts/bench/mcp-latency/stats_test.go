package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPercentilesNearestRank(t *testing.T) {
	var ds []time.Duration
	for i := 1; i <= 100; i++ {
		ds = append(ds, time.Duration(i)*time.Millisecond)
	}
	p := percentiles(ds)
	if p.P50 != 50 || p.P95 != 95 || p.P99 != 99 || p.N != 100 {
		t.Fatalf("got %+v", p)
	}
	if p := percentiles(nil); p.N != 0 || p.P50 != 0 {
		t.Fatalf("empty: %+v", p)
	}
}

func TestPercentilesKeepMicroseconds(t *testing.T) {
	p := percentiles([]time.Duration{1500 * time.Microsecond})
	if p.P50 != 1.5 {
		t.Fatalf("p50 = %v ms, want 1.5", p.P50)
	}
}

// The report's field names are what docs and graphlume-bench read.
func TestReportShape(t *testing.T) {
	r := Report{Build: "v", Project: "p", Calls: 1, Tools: []ToolLatency{{Tool: "explore", Latency: percentiles([]time.Duration{time.Millisecond})}},
		ColdCLI: []ColdRun{{Args: []string{"callers", "X"}, Latency: percentiles([]time.Duration{time.Second})}}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"build"`, `"project"`, `"machine"`, `"date"`, `"calls_per_tool"`, `"tools"`, `"tool"`, `"p50_ms"`, `"p95_ms"`, `"p99_ms"`, `"n"`, `"errors"`, `"cold_cli"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("report lacks %s: %s", k, b)
		}
	}
}
