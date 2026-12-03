package main

import (
	"sort"
	"time"
)

// Latency is a distribution in milliseconds, nearest-rank percentiles, with
// microsecond resolution kept.
type Latency struct {
	N    int     `json:"n"`
	P50  float64 `json:"p50_ms"`
	P95  float64 `json:"p95_ms"`
	P99  float64 `json:"p99_ms"`
	Mean float64 `json:"mean_ms"`
	Max  float64 `json:"max_ms"`
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func percentiles(ds []time.Duration) Latency {
	if len(ds) == 0 {
		return Latency{}
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	rank := func(q float64) time.Duration {
		i := int(q*float64(len(s))+0.999999) - 1
		if i < 0 {
			i = 0
		}
		if i >= len(s) {
			i = len(s) - 1
		}
		return s[i]
	}
	var sum time.Duration
	for _, d := range s {
		sum += d
	}
	return Latency{N: len(s), P50: ms(rank(0.50)), P95: ms(rank(0.95)), P99: ms(rank(0.99)),
		Mean: ms(sum / time.Duration(len(s))), Max: ms(s[len(s)-1])}
}

// Machine is what the numbers were measured on.
type Machine struct {
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	CPUs    int    `json:"cpus"`
	LoadAvg string `json:"load_avg,omitempty"`
}

// ToolLatency is one tool's warm round trip: request written to response read,
// over stdio, on a server that already answered Warmup calls.
type ToolLatency struct {
	Tool    string  `json:"tool"`
	Errors  int     `json:"errors"`
	Latency Latency `json:"latency"`
}

// ColdRun is one CLI command run as a new process each time.
type ColdRun struct {
	Args    []string `json:"args"`
	Errors  int      `json:"errors"`
	Latency Latency  `json:"latency"`
}

// Report is the whole result. Every figure is measured on the run; none is
// fixed in this program.
type Report struct {
	Build   string        `json:"build"`
	Project string        `json:"project"`
	Machine Machine       `json:"machine"`
	Date    string        `json:"date"`
	Profile string        `json:"profile"`
	Warmup  int           `json:"warmup"`
	Calls   int           `json:"calls_per_tool"`
	Tools   []ToolLatency `json:"tools"`
	ColdCLI []ColdRun     `json:"cold_cli"`
}
