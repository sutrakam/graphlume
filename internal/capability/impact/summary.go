package impact

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
)

// SummaryFormat names the shape `impact --json` prints without --detail:
// changed symbols grouped by file, riskiest first, those that reach nothing
// counted rather than listed, and the list bounded by size. The flat `seeds`
// array the summary printed before (and --detail still prints) has no format
// field.
const SummaryFormat = "impact-summary/2"

// SummaryFile is one changed file in the summary: its path once, what git did
// to it, and the changed symbols in it that reach something.
type SummaryFile struct {
	// Path is the file's index-space path, Seed.FilePath.
	Path       string         `json:"path"`
	ChangeKind git.ChangeKind `json:"change_kind"`
	// IndexedPath is stated only when it differs from Path (a rename).
	IndexedPath string `json:"indexed_path,omitempty"`
	// Unreached counts the file's changed symbols that reach nothing.
	Unreached int           `json:"unreached"`
	Seeds     []SummarySeed `json:"seeds"`
}

// SummarySeed is one changed symbol in the summary.
type SummarySeed struct {
	ID int64 `json:"id"`
	// Name is the qualified name: the fqn without its "<path>:" prefix. When
	// the fqn does not start with the file's path it is kept whole in FQN and
	// Name is the symbol's own name.
	Name string `json:"name"`
	FQN  string `json:"fqn,omitempty"`
	Kind string `json:"kind"`
	// Exported is stated only when false, and only where the index's flag is
	// the language's own rule (capability.ExportedKnown).
	Exported  *bool  `json:"exported,omitempty"`
	Direct    int    `json:"direct"`
	Indirect  int    `json:"indirect"`
	RiskLevel string `json:"risk_level"`
	RiskScore int    `json:"risk_score"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Reaches reports whether a seed's blast radius holds anything.
func Reaches(sd Seed) bool { return len(sd.Report.Direct)+len(sd.Report.Indirect) > 0 }

// SummarySeedOf is sd as the summary prints it.
func SummarySeedOf(sd Seed) SummarySeed {
	s := SummarySeed{
		ID: sd.ID, Kind: sd.Kind,
		Direct: len(sd.Report.Direct), Indirect: len(sd.Report.Indirect),
		RiskLevel: sd.Report.Risk.Level, RiskScore: sd.Report.Risk.Score, Truncated: sd.Report.Truncated,
	}
	if q, ok := strings.CutPrefix(sd.FQN, sd.FilePath+":"); ok && sd.FilePath != "" {
		s.Name = q
	} else {
		s.Name, s.FQN = sd.Name, sd.FQN
	}
	if !sd.Exported && capability.ExportedKnown("", sd.FilePath) {
		no := false
		s.Exported = &no
	}
	return s
}

// SummaryFileOf is the file entry sd belongs to, with no seeds yet.
func SummaryFileOf(sd Seed) SummaryFile {
	f := SummaryFile{Path: sd.FilePath, ChangeKind: sd.ChangeKind, Seeds: []SummarySeed{}}
	if sd.IndexedPath != sd.FilePath {
		f.IndexedPath = sd.IndexedPath
	}
	return f
}

// RankSeeds returns the seeds riskiest first: risk score, then how many
// symbols each reaches, then qualified name. The input is not reordered.
func RankSeeds(seeds []Seed) []Seed {
	out := append([]Seed(nil), seeds...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Report.Risk.Score != b.Report.Risk.Score {
			return a.Report.Risk.Score > b.Report.Risk.Score
		}
		ra, rb := len(a.Report.Direct)+len(a.Report.Indirect), len(b.Report.Direct)+len(b.Report.Indirect)
		if ra != rb {
			return ra > rb
		}
		return a.FQN < b.FQN
	})
	return out
}

// DecodeInfo is what a decoded impact JSON says about its seeds beyond the
// seeds themselves.
type DecodeInfo struct {
	// Format is SummaryFormat for a summary/2 document, "" for the --detail
	// form and the flat summary printed before it.
	Format string
	// SeedsTotal is how many seeds were analysed; SeedsShown how many the
	// document lists; SeedsUnreached how many reach nothing. The flat forms
	// list every seed, so there SeedsTotal == SeedsShown.
	SeedsTotal, SeedsShown, SeedsUnreached int
	SeedsTruncated                         bool
	// Reach is each listed seed's direct and indirect counts, by symbol id.
	// The summary carries the counts but not the rows, so a decoded summary
	// seed has an empty Report.Direct; read its reach here.
	Reach map[int64][2]int
}

// DecodeDiffJSON reads what `impact --json` printed, in any of its forms:
// impact-summary/2 (seeds under files), --detail (each seed's full report)
// and the flat summary printed before summary/2. It rebuilds the report's
// Seeds: a summary seed's FQN is "<path>:<name>" unless the entry kept its
// own fqn, its Name is the qualified name, its IndexedPath is the path unless
// the file says otherwise, and its Report holds the risk and truncation only.
func DecodeDiffJSON(data []byte) (DiffReport, DecodeInfo, error) {
	type flatSeed struct {
		Seed
		Direct    *int   `json:"direct"`
		Indirect  *int   `json:"indirect"`
		RiskLevel string `json:"risk_level"`
		RiskScore int    `json:"risk_score"`
		Truncated bool   `json:"truncated"`
	}
	var doc struct {
		DiffReport
		Format         string        `json:"format"`
		Seeds          []flatSeed    `json:"seeds"`
		Files          []SummaryFile `json:"files"`
		SeedsTotal     int           `json:"seeds_total"`
		SeedsShown     int           `json:"seeds_shown"`
		SeedsUnreached int           `json:"seeds_unreached"`
		SeedsTruncated bool          `json:"seeds_truncated"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return DiffReport{}, DecodeInfo{}, err
	}
	rep := doc.DiffReport
	rep.Seeds = nil
	info := DecodeInfo{Format: doc.Format, Reach: map[int64][2]int{}}
	switch doc.Format {
	case SummaryFormat:
		for _, f := range doc.Files {
			indexed := f.IndexedPath
			if indexed == "" {
				indexed = f.Path
			}
			for _, s := range f.Seeds {
				fqn := s.FQN
				if fqn == "" {
					fqn = f.Path + ":" + s.Name
				}
				rep.Seeds = append(rep.Seeds, Seed{
					Symbol: capability.Symbol{
						ID: s.ID, Name: s.Name, FQN: fqn, Kind: s.Kind, FilePath: f.Path,
						Exported: s.Exported == nil || *s.Exported,
					},
					ChangeKind: f.ChangeKind, IndexedPath: indexed,
					Report: Report{Risk: Risk{Level: s.RiskLevel, Score: s.RiskScore}, Truncated: s.Truncated},
				})
				info.Reach[s.ID] = [2]int{s.Direct, s.Indirect}
			}
		}
		info.SeedsTotal, info.SeedsShown = doc.SeedsTotal, doc.SeedsShown
		info.SeedsUnreached, info.SeedsTruncated = doc.SeedsUnreached, doc.SeedsTruncated
	case "":
		for _, fs := range doc.Seeds {
			sd := fs.Seed
			reach := [2]int{len(sd.Report.Direct), len(sd.Report.Indirect)}
			if fs.Direct != nil || fs.Indirect != nil {
				// The flat summary: counts and risk beside the symbol.
				reach = [2]int{deref(fs.Direct), deref(fs.Indirect)}
				sd.Report.Risk = Risk{Level: fs.RiskLevel, Score: fs.RiskScore}
				sd.Report.Truncated = fs.Truncated
			}
			if reach == [2]int{} {
				info.SeedsUnreached++
			}
			info.Reach[sd.ID] = reach
			rep.Seeds = append(rep.Seeds, sd)
		}
		info.SeedsTotal, info.SeedsShown = len(rep.Seeds), len(rep.Seeds)
	default:
		return DiffReport{}, DecodeInfo{}, fmt.Errorf("impact JSON format %q is not one this version reads (it reads %s)", doc.Format, SummaryFormat)
	}
	return rep, info, nil
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
