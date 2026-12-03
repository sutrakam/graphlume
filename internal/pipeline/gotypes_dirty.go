package pipeline

import (
	"context"
	"path"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// changedGoMethods is the method names the Go files of this pass added or
// removed: what could make another package's type implement an interface it
// did not, or stop. A body-only edit adds and removes none. Only meaningful
// when the plan read the files' old definitions (v1, or v2 for a file whose
// summary changed; a v2 cutoff file declares the same names as before).
func (p *reresolvePlan) changedGoMethods() map[string]bool {
	out := map[string]bool{}
	for rel := range p.kinds {
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		if p.cutoff[rel] {
			continue
		}
		for _, s := range changedNames(p.before[rel], p.after[rel]) {
			if s.Kind == "method" {
				out[s.Name] = true
			}
		}
	}
	return out
}

// scopedGoTypesFiles is the Files limit for the type check this pass owes, or
// nil to check every Go file. It is nil when the scope is not enabled, when an
// earlier pass left the check owed (its dirty files are not kept), when a
// go.mod or go.work changed (module roots decide every package), or when
// ScopedGoFiles cannot narrow it.
func scopedGoTypesFiles(ctx context.Context, reg *registry.Registry, runID int64, root, scope string,
	plan *reresolvePlan, changes []FileChange, resolved []string, owedBefore bool) []string {
	if owedBefore || plan == nil {
		return nil
	}
	dirty := map[string]bool{}
	for _, ch := range changes {
		if ch.Kind == ChangeSame {
			continue
		}
		switch base := path.Base(ch.Path); {
		case base == "go.mod" || base == "go.work":
			return nil
		case strings.HasSuffix(ch.Path, ".go"):
			dirty[ch.Path] = true
		}
	}
	// Files whose calls were bound again are judged too, changed or not.
	for _, p := range resolved {
		if strings.HasSuffix(p, ".go") {
			dirty[p] = true
		}
	}
	list := make([]string, 0, len(dirty))
	for p := range dirty {
		list = append(list, p)
	}
	return ScopedGoFiles(ctx, reg, runID, root, scope, list, plan.changedGoMethods())
}

// keptOutside is the kept compiler edges the type check did not judge: those
// evidenced in a file outside goFiles. With goFiles nil the check read every
// Go file and none is outside.
func keptOutside(ctx context.Context, reg *registry.Registry, runID int64, kept []int64, goFiles []string) ([]int64, error) {
	if goFiles == nil || len(kept) == 0 {
		return nil, nil
	}
	judged, err := reg.KeptEdgesIn(ctx, runID, kept, goFiles)
	if err != nil {
		return nil, err
	}
	in := make(map[int64]bool, len(judged))
	for _, id := range judged {
		in[id] = true
	}
	var out []int64
	for _, id := range kept {
		if !in[id] {
			out = append(out, id)
		}
	}
	return out, nil
}
