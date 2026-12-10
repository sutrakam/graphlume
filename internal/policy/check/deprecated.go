package check

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/deprecated"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// deprecatedCallers implements no_new_deprecated_callers: a dependency, written
// in a file the change touches, on a definition marked deprecated.
func deprecatedCallers(ctx context.Context, env Env, r policy.NoNewDeprecatedCallers, d impact.DiffReport) ([]Violation, error) {
	changed := changedIndexFiles(d)
	if len(changed) == 0 {
		return nil, nil
	}
	floor := floorOf(r.MinConfidence, model.ConfidenceMedium)
	rep, err := deprecated.Find(ctx, env.Reg, env.RunID, deprecated.Options{Limit: math.MaxInt, MinConfidence: floor})
	if err != nil {
		return nil, err
	}
	return deprecatedViolations(rep, r, floor, changed), nil
}

// deprecatedViolations keeps the callers of rep that sit in a changed file
// within the rule's scope.
func deprecatedViolations(rep deprecated.Report, r policy.NoNewDeprecatedCallers, floor model.Confidence, changed map[string]bool) []Violation {
	id := policy.RuleID(policy.RuleNoNewDeprecatedCallers)
	var vs []Violation
	for _, en := range rep.Entries {
		for _, c := range en.Callers {
			if !changed[c.Path] || !policy.InScope(r.Scope, c.Path) {
				continue
			}
			vs = append(vs, Violation{
				Rule: policy.RuleNoNewDeprecatedCallers, RuleID: id, Severity: r.Severity.Or(),
				Path: c.Path, Line: c.Line, Confidence: c.Confidence,
				Message:  fmt.Sprintf("%s calls %s, which is deprecated (defined at %s:%d)", c.Name, en.Name, en.Path, en.Line),
				Evidence: []Evidence{{Path: en.Path, Line: en.Line, Detail: "deprecated definition"}},
			})
		}
	}
	sort.SliceStable(vs, func(i, j int) bool {
		if vs[i].Path != vs[j].Path {
			return vs[i].Path < vs[j].Path
		}
		return vs[i].Line < vs[j].Line
	})
	return vs
}
