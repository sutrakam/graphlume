// Package baseline measures an index and the runs that wrote it, so a later
// change can be compared with a number instead of a feeling. It reads; it
// never writes to an index.
package baseline

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Version is the baseline file's format.
const Version = 1

type Baseline struct {
	Version  int                `json:"version"`
	Taken    string             `json:"taken"`
	Label    string             `json:"label,omitempty"`
	Host     Host               `json:"host"`
	Disk     Disk               `json:"disk"`
	Rows     map[string]int64   `json:"rows,omitempty"`
	RSSBytes int64              `json:"rss_bytes,omitempty"`
	Tx       *TxStats           `json:"tx,omitempty"`
	Phases   map[string]float64 `json:"phases_ms,omitempty"`
	Enrich   *EnrichLog         `json:"enrich,omitempty"`
	Coverage *Coverage          `json:"coverage,omitempty"`
}

type Host struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	CPUs      int    `json:"cpus"`
	GoVersion string `json:"go_version"`
}

// NewBaseline is an empty baseline stamped with the time and this host.
func NewBaseline(label string) Baseline {
	return Baseline{Version: Version, Taken: time.Now().UTC().Format(time.RFC3339), Label: label,
		Host: Host{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), GoVersion: runtime.Version()}}
}

type Disk struct {
	DatabaseBytes int64            `json:"database_bytes"`
	WALBytes      int64            `json:"wal_bytes"`
	FreeBytes     int64            `json:"free_bytes"`
	PageSize      int64            `json:"page_size"`
	CheckpointSeq uint32           `json:"checkpoint_seq"`
	WALHeader     string           `json:"wal_header,omitempty"`
	Objects       map[string]int64 `json:"objects"`
}

// ReadDisk reads the database's size, free pages, every table's and index's
// bytes from dbstat, and the WAL's size and checkpoint sequence.
func ReadDisk(ctx context.Context, db *sql.DB, path string) (Disk, error) {
	var d Disk
	var pages, free int64
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&d.PageSize); err != nil {
		return d, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return d, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&free); err != nil {
		return d, err
	}
	d.DatabaseBytes, d.FreeBytes = pages*d.PageSize, free*d.PageSize
	d.Objects = map[string]int64{}
	rows, err := db.QueryContext(ctx, `SELECT name, SUM(pgsize) FROM dbstat GROUP BY name`)
	if err != nil {
		return d, fmt.Errorf("dbstat: %w", err)
	}
	for rows.Next() {
		var name string
		var n int64
		if err := rows.Scan(&name, &n); err != nil {
			_ = rows.Close()
			return d, err
		}
		d.Objects[name] = n
	}
	if err := rows.Close(); err != nil {
		return d, err
	}
	if path != "" {
		if fi, err := os.Stat(path + "-wal"); err == nil {
			d.WALBytes = fi.Size()
			d.CheckpointSeq, d.WALHeader = readWALHeader(path + "-wal")
		}
	}
	return d, nil
}

// readWALHeader returns the checkpoint sequence (bytes 12-15, big-endian) of
// a WAL whose magic is valid, and the magic it found.
func readWALHeader(path string) (uint32, string) {
	f, err := os.Open(path) //nolint:gosec // G304: the index's own WAL
	if err != nil {
		return 0, ""
	}
	defer func() { _ = f.Close() }()
	var h [32]byte
	if n, _ := f.Read(h[:]); n < 16 {
		return 0, "short"
	}
	magic := binary.BigEndian.Uint32(h[0:4])
	if magic != 0x377f0682 && magic != 0x377f0683 {
		return 0, fmt.Sprintf("%#x", magic)
	}
	return binary.BigEndian.Uint32(h[12:16]), fmt.Sprintf("%#x", magic)
}

// ReadRows counts every table's rows.
func ReadRows(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, n := range names {
		var c int64
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM "`+strings.ReplaceAll(n, `"`, `""`)+`"`).Scan(&c); err != nil { //nolint:gosec // G202: a name read from sqlite_schema, quoted
			continue // a virtual table whose module is not loaded
		}
		out[n] = c
	}
	return out, nil
}

// TxStats summarizes a GRAPHLUME_TXSTATS file.
type TxStats struct {
	Count        int                 `json:"count"`
	P50MS        float64             `json:"p50_ms"`
	P99MS        float64             `json:"p99_ms"`
	MaxMS        float64             `json:"max_ms"`
	WALPeakBytes int64               `json:"wal_peak_bytes"`
	BySite       map[string]SiteStat `json:"by_site,omitempty"`
}

type SiteStat struct {
	Count int     `json:"count"`
	P99MS float64 `json:"p99_ms"`
	MaxMS float64 `json:"max_ms"`
}

type txLine struct {
	Site     string  `json:"site"`
	Kind     string  `json:"kind"`
	MS       float64 `json:"ms"`
	WALBytes int64   `json:"wal_bytes"`
}

// percentile is the nearest-rank percentile of sorted values.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func ReadTxStats(path string) (*TxStats, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a file the developer names
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var all []float64
	bySite := map[string][]float64{}
	s := &TxStats{BySite: map[string]SiteStat{}}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l txLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		all = append(all, l.MS)
		bySite[l.Site] = append(bySite[l.Site], l.MS)
		s.WALPeakBytes = max(s.WALPeakBytes, l.WALBytes)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Float64s(all)
	s.Count = len(all)
	s.P50MS, s.P99MS = percentile(all, 0.50), percentile(all, 0.99)
	if len(all) > 0 {
		s.MaxMS = all[len(all)-1]
	}
	for site, v := range bySite {
		sort.Float64s(v)
		s.BySite[site] = SiteStat{Count: len(v), P99MS: percentile(v, 0.99), MaxMS: v[len(v)-1]}
	}
	return s, nil
}

// ReadTrace sums the duration of every phase in a --trace-file trace, by
// name, in milliseconds.
func ReadTrace(path string) (map[string]float64, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file the developer names
	if err != nil {
		return nil, err
	}
	var tr struct {
		TraceEvents []struct {
			Name string `json:"name"`
			Ph   string `json:"ph"`
			Dur  int64  `json:"dur"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(b, &tr); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]float64{}
	for _, e := range tr.TraceEvents {
		if e.Ph == "X" {
			out[e.Name] += float64(e.Dur) / 1000
		}
	}
	return out, nil
}

// EnrichLog counts what the enricher's log says about contention.
type EnrichLog struct {
	Lines      int   `json:"lines"`
	Busy       int   `json:"busy"`
	LockWaits  int   `json:"lock_waits"`
	LockWaitMS int64 `json:"lock_wait_ms"`
	GaveUp     int   `json:"gave_up"`
}

var lockWaitRe = regexp.MustCompile(`^graphlume-lock-wait attempt=(\d+) wait_ms=(\d+) outcome=(\S+)`)

func ReadEnrichLog(path string) (*EnrichLog, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the index's own log
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	e := &EnrichLog{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		e.Lines++
		if strings.HasPrefix(line, "busy:") || strings.Contains(line, " busy: ") {
			e.Busy++
		}
		if m := lockWaitRe.FindStringSubmatch(line); m != nil {
			e.LockWaits++
			ms, _ := strconv.ParseInt(m[2], 10, 64)
			e.LockWaitMS += ms
			if m[3] == "gave-up" {
				e.GaveUp++
			}
		}
	}
	return e, sc.Err()
}

// ReadRSS is a process's resident memory, from ps.
func ReadRSS(pid int) (int64, error) {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // G204: a pid
	if err != nil {
		return 0, err
	}
	kb, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, err
	}
	return kb * 1024, nil
}

func Load(path string) (Baseline, error) {
	var b Baseline
	data, err := os.ReadFile(path) //nolint:gosec // G304: a file the developer names
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}

func Write(path string, b Baseline) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// Regression is one measurement that grew past its tolerance.
type Regression struct {
	Metric  string  `json:"metric"`
	Base    float64 `json:"base"`
	Current float64 `json:"current"`
	Limit   float64 `json:"limit"`
}

// floors are the smallest growth that counts, per metric family, so noise on
// a small number is never a regression.
var floors = map[string]float64{
	"disk.":       1 << 20,
	"rss_bytes":   16 << 20,
	"tx.wal_peak": 1 << 20,
	"tx.p99_ms":   5,
	"phases.":     50,
}

func floorFor(metric string) float64 {
	for prefix, f := range floors {
		if strings.HasPrefix(metric, prefix) {
			return f
		}
	}
	return 0
}

func metrics(b Baseline) map[string]float64 {
	m := map[string]float64{
		"disk.database_bytes": float64(b.Disk.DatabaseBytes),
		"disk.wal_bytes":      float64(b.Disk.WALBytes),
	}
	if b.RSSBytes > 0 {
		m["rss_bytes"] = float64(b.RSSBytes)
	}
	if b.Tx != nil {
		m["tx.p99_ms"] = b.Tx.P99MS
		m["tx.wal_peak_bytes"] = float64(b.Tx.WALPeakBytes)
	}
	for name, ms := range b.Phases {
		m["phases."+name] = ms
	}
	return m
}

func median(v []float64) float64 {
	sort.Float64s(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

// Compare returns the metrics whose median over currents exceeds base by
// more than tol (0.10 is ten per cent) and by more than the metric's floor,
// sorted by name. A metric missing from base or from every current is not
// compared.
func Compare(base Baseline, currents []Baseline, tol float64) []Regression {
	bm := metrics(base)
	values := map[string][]float64{}
	for _, c := range currents {
		for k, v := range metrics(c) {
			values[k] = append(values[k], v)
		}
	}
	var out []Regression
	for k, b := range bm {
		v, ok := values[k]
		if !ok {
			continue
		}
		cur := median(v)
		limit := b * (1 + tol)
		if cur > limit && cur-b > floorFor(k) {
			out = append(out, Regression{Metric: k, Base: b, Current: cur, Limit: math.Max(limit, b+floorFor(k))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metric < out[j].Metric })
	return out
}
