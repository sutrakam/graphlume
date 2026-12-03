// Package calibration is the per-release table that sets the confidence tier
// of each (language, resolution rule) the resolver emits, measured offline
// against compiler truth by scripts/bench/calibrate.
//
// It is never computed at run time: the same code gets the same tiers on every
// machine. The table changes only with a release, and every change is listed
// in CHANGELOG (RenderChangelog).
package calibration

// Tiers, as the store's CHECK constraint spells them. A heuristic edge is
// never exact.
const (
	TierHigh   = "high"
	TierMedium = "medium"
	TierLow    = "low"
)

// Status of a row.
const (
	// Calibrated: enough evidence; the tier follows the lower bound.
	Calibrated = "calibrated"
	// Held: not enough evidence (repositories, edges or coverage); the tier
	// stays what it was.
	Held = "held"
	// Uncalibrated: the language has no compiler oracle in the corpus; the
	// tier is capped at medium and never borrowed from another language.
	Uncalibrated = "uncalibrated"
)

// Row is one (language, reason) cell of the shipped table.
type Row struct {
	Language  string
	Reason    string // edges.detail, the typed ResolutionReason (W3 C5)
	Tier      string
	Status    string
	N         int     // adjudicated edges (correct + wrong)
	Repos     int     // repositories with at least one adjudicated edge
	Coverage  float64 // adjudicated / every heuristic edge of the cell
	Precision float64 // pooled correct / adjudicated
	LB        float64 // cluster-bootstrap one-sided 95% lower bound
	WilsonLB  float64 // naive Wilson bound, a cross-check that ignores clustering
}

// RepoCount is one repository's evidence for a cell.
type RepoCount struct {
	Repo          string
	Correct       int
	Wrong         int
	Unadjudicable int
}

// Cell is the evidence for one (language, reason).
type Cell struct {
	Language string
	Reason   string
	Observed string // the tier the resolver emitted for most of the cell's edges
	Oracle   bool   // the language has a compiler oracle in the corpus
	Repos    []RepoCount
}

// Override is what the resolver applies: one cell's tier.
type Override struct{ Language, Reason, Tier string }

// Table is the compiled-in table, a copy.
func Table() []Row { return append([]Row(nil), table...) }

// Overrides are the rows that set a tier: calibrated and uncalibrated (capped)
// rows. A held row keeps the resolver's own tier, so it is not an override.
func Overrides() []Override {
	var out []Override
	for _, r := range table {
		// "unknown" lumps every reason text no rule recognises; a tier measured
		// on that mixture says nothing about any one of them.
		if r.Reason == "unknown" {
			continue
		}
		if r.Status == Calibrated || r.Status == Uncalibrated {
			out = append(out, Override{Language: r.Language, Reason: r.Reason, Tier: r.Tier})
		}
	}
	return out
}
