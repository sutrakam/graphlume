package compat

import "fmt"

func routeChanges(base, head []Route) []Change {
	hb := map[string]Route{}
	for _, r := range head {
		hb[r.Key] = r
	}
	bb := map[string]Route{}
	for _, r := range base {
		bb[r.Key] = r
	}
	var out []Change
	for _, k := range sortedKeys(bb) {
		b := bb[k]
		h, ok := hb[k]
		switch {
		case !ok:
			out = append(out, Change{Rule: RuleRoute, Verdict: Breaking, Subject: "route " + k,
				Message: "route removed: its clients get 404 or 405", Path: b.File, Line: b.Line})
		case h.Handler != b.Handler:
			out = append(out, Change{Rule: RuleRoute, Verdict: Risky, Subject: "route " + k,
				Message: fmt.Sprintf("handler changed from %q to %q: behaviour behind the route may differ", b.Handler, h.Handler),
				Path:    h.File, Line: h.Line})
		}
	}
	for _, k := range sortedKeys(hb) {
		if _, ok := bb[k]; !ok {
			out = append(out, Change{Rule: RuleRoute, Verdict: Safe, Subject: "route " + k,
				Message: "route added", Path: hb[k].File, Line: hb[k].Line})
		}
	}
	return out
}
