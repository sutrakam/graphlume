package accuracy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Kinds scored. INHERITS covers the store's EXTENDS and IMPLEMENTS edges.
var Kinds = []string{"CALLS", "IMPORTS", "INHERITS"}

// Tiers in the order a reader should trust them.
var Tiers = []string{"exact", "high", "medium", "low"}

// Truth is one corpus's ground truth. It is written by hand or taken from a
// compiler run; it is never produced by GraphLume, so scoring GraphLume
// against it is not circular.
type Truth struct {
	Language   string      `json:"language"`
	Provenance string      `json:"provenance"`
	Edges      []TruthEdge `json:"edges"`
}

// TruthEdge is one relationship that exists in the corpus. From and To are
// "path:name" relative to the corpus root.
type TruthEdge struct {
	Kind string `json:"kind"`
	From string `json:"from"`
	To   string `json:"to"`
}

var compilerProvenance = regexp.MustCompile(`^compiler:[A-Za-z0-9_.-]+@[A-Za-z0-9_.+-]+$`)

// ValidProvenance accepts "hand" and "compiler:<tool>@<version>" only. Anything
// that names GraphLume or its SCIP import as the source is rejected, because
// the harness must not grade the index against itself.
func ValidProvenance(p string) error {
	if p == "hand" || compilerProvenance.MatchString(p) {
		low := strings.ToLower(p)
		if strings.Contains(low, "graphlume") {
			return fmt.Errorf("provenance %q names graphlume as the source of truth", p)
		}
		return nil
	}
	return fmt.Errorf("provenance %q must be \"hand\" or \"compiler:<tool>@<version>\"", p)
}

// LoadTruth reads and validates dir/truth.json.
func LoadTruth(dir string) (Truth, error) {
	var t Truth
	b, err := os.ReadFile(filepath.Join(dir, "truth.json")) //nolint:gosec // G304: the corpus directory the accuracy suite names
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return t, fmt.Errorf("%s: %w", dir, err)
	}
	if err := ValidProvenance(t.Provenance); err != nil {
		return t, fmt.Errorf("%s: %w", dir, err)
	}
	for _, e := range t.Edges {
		if !contains(Kinds, e.Kind) {
			return t, fmt.Errorf("%s: unknown kind %q", dir, e.Kind)
		}
	}
	return t, nil
}

// Corpora lists the corpus directories under root, sorted.
func Corpora(root string) ([]string, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
