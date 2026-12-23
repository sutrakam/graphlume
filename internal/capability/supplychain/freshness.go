package supplychain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrMissingDB marks a load that found no usable advisory data where the
// user named some: a path that is not there, a named file that is not OSV, a
// directory with nothing to read. It is the missing_db status as an error.
var ErrMissingDB = errors.New("missing_db")

// DataStatus says whether the advisories read can support a clean result.
type DataStatus string

const (
	DataOK DataStatus = "ok"
	// DataMissing: a source named holds no usable record and no query answer.
	DataMissing DataStatus = "missing_db"
	// DataStale: a source's newest timestamp is older than the maximum age,
	// lies in the future, or does not exist.
	DataStale DataStatus = "stale_db"
	// DataIncomplete: some advisory file could not be read.
	DataIncomplete DataStatus = "incomplete_db"
)

// DefaultMaxAge is how old a source's newest advisory may be.
const DefaultMaxAge = 7 * 24 * time.Hour

// clockSkew is how far in the future a timestamp may lie before it is
// distrusted.
const clockSkew = 24 * time.Hour

// AdvisorySource is one path the user named, and what it held.
type AdvisorySource struct {
	Path string
	// Records counts records read, withdrawn ones included: a withdrawn
	// record still shows when the database was last written.
	Records int
	// Usable counts records that are not withdrawn.
	Usable int
	// QueryResults counts osv-scanner reports and OSV API responses: answers
	// to a query, which may rightly hold no record.
	QueryResults int
	// NewestModified is the latest OSV `modified` read; zero when none was.
	NewestModified time.Time
	// QueryResultTime is the latest modification time of a query-answer file.
	QueryResultTime time.Time
}

// SourceFreshness is one source as the report states it.
type SourceFreshness struct {
	Path    string     `json:"path"`
	Records int        `json:"records"`
	AsOf    string     `json:"as_of,omitempty"`
	Basis   string     `json:"basis"`
	Age     string     `json:"age,omitempty"`
	Status  DataStatus `json:"status"`
}

// DataProblem is one reason the data cannot support a clean result.
type DataProblem struct {
	Status DataStatus `json:"status"`
	Detail string     `json:"detail"`
}

// AdvisoryData is the machine-readable account of the advisory data.
type AdvisoryData struct {
	// Status is the most serious problem: missing_db, then stale_db, then
	// incomplete_db; ok when there is none.
	Status   DataStatus        `json:"status"`
	Problems []DataProblem     `json:"problems"`
	MaxAge   string            `json:"max_age"`
	Sources  []SourceFreshness `json:"sources"`
}

// MissingData is the account for advisory data that could not be read at all.
func MissingData(detail string) AdvisoryData {
	return AdvisoryData{
		Status:   DataMissing,
		Problems: []DataProblem{{Status: DataMissing, Detail: detail}},
		Sources:  []SourceFreshness{},
	}
}

// EvaluateAdvisoryData decides whether the loaded advisories can support a
// clean result at now. Each source is judged on its own: one fresh dump does
// not vouch for a stale one named beside it.
func EvaluateAdvisoryData(set AdvisorySet, now time.Time, maxAge time.Duration) AdvisoryData {
	if maxAge <= 0 {
		maxAge = DefaultMaxAge
	}
	out := AdvisoryData{Problems: []DataProblem{}, MaxAge: maxAge.String(), Sources: []SourceFreshness{}}
	add := func(s DataStatus, format string, args ...any) {
		out.Problems = append(out.Problems, DataProblem{Status: s, Detail: fmt.Sprintf(format, args...)})
	}
	if len(set.Sources) == 0 {
		add(DataMissing, "no advisory source was read")
	}
	for _, src := range set.Sources {
		sf := SourceFreshness{Path: src.Path, Records: src.Usable, Basis: "unknown", Status: DataOK}
		asOf := src.NewestModified
		if !asOf.IsZero() {
			sf.Basis = "newest_modified"
		}
		if src.QueryResultTime.After(asOf) {
			asOf, sf.Basis = src.QueryResultTime, "query_result_file_time"
		}
		if !asOf.IsZero() {
			sf.AsOf = asOf.UTC().Format(time.RFC3339)
		}
		switch {
		case src.Usable == 0 && src.QueryResults == 0:
			sf.Status = DataMissing
			add(DataMissing, "%s holds no usable OSV record", src.Path)
		case asOf.IsZero():
			sf.Status = DataStale
			add(DataStale, "%s: no record carries a `modified` time, so its age is unknown", src.Path)
		case asOf.After(now.Add(clockSkew)):
			sf.Status = DataStale
			add(DataStale, "%s: its newest timestamp %s is in the future; the clock or the data is wrong", src.Path, sf.AsOf)
		default:
			age := now.Sub(asOf).Round(time.Minute)
			if age < 0 {
				age = 0
			}
			sf.Age = age.String()
			if age > maxAge {
				sf.Status = DataStale
				add(DataStale, "%s is %s old (newest %s), older than the maximum age %s", src.Path, sf.Age, sf.AsOf, out.MaxAge)
			}
		}
		out.Sources = append(out.Sources, sf)
	}
	if n := len(set.Unreadable); n > 0 {
		add(DataIncomplete, "%d advisory file(s) could not be read", n)
	}
	out.Status = DataOK
	for _, s := range []DataStatus{DataIncomplete, DataStale, DataMissing} {
		for _, p := range out.Problems {
			if p.Status == s {
				out.Status = s
			}
		}
	}
	return out
}

// parseModified reads an OSV timestamp (RFC 3339, UTC by the schema).
func parseModified(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}
