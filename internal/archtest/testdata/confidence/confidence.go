// Package confidence plants high bindings of one of several candidates.
package confidence

import "github.com/satyendrakumarsingh/graphlume/pkg/model"

type entry struct{ name string }

type candidate struct {
	entry      entry
	confidence model.Confidence
	reason     string
}

func planted(group []entry, conf model.Confidence) []candidate {
	var out []candidate
	out = append(out, candidate{group[0], model.ConfidenceHigh, "first of several"}) // want
	if len(group) > 1 {
		out = append(out, candidate{group[1], model.ConfidenceHigh, "second"}) // want
	}
	out = append(out, candidate{entry: group[0], confidence: conf}) // want
	if len(out) == 1 {
		out = append(out, candidate{group[0], model.ConfidenceHigh, "guard on another group"}) // want
	}
	if len(group) != 1 && len(out) > 0 {
		return out
	}
	out = append(out, candidate{group[0], model.ConfidenceHigh, "guard is a conjunction"}) // want
	if len(group) != 1 {
		out = nil
	}
	out = append(out, candidate{group[0], model.ConfidenceHigh, "guard does not return"}) // want
	return out
}

func early(group []entry) candidate {
	if len(group) != 1 || group[0].name == "" {
		return candidate{}
	}
	return candidate{group[0], model.ConfidenceHigh, "the only one"}
}

func clean(group []entry, conf model.Confidence) []candidate {
	var out []candidate
	if len(group) == 1 {
		out = append(out, candidate{group[0], model.ConfidenceHigh, "the only one"})
	}
	if ok := true; ok && len(group) == 1 {
		out = append(out, candidate{group[0], conf, "the only one"})
	}
	switch len(group) {
	case 1:
		out = append(out, candidate{group[0], model.ConfidenceHigh, "the only one"})
	default:
		out = append(out, candidate{group[0], model.ConfidenceMedium, "several"})
	}
	out = append(out, candidate{group[0], model.ConfidenceLow, "several"})
	var chosen entry
	out = append(out, candidate{chosen, model.ConfidenceHigh, "chosen by a helper"})
	return out
}
