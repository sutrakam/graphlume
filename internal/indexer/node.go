package indexer

import (
	"fmt"
	"strconv"
	"strings"
)

// MinNodeMajor is the oldest Node that runs the pinned scip-typescript and
// scip-python: both use syntax and APIs Node 18 introduced.
const MinNodeMajor = 18

// testedNodeMajors are the Node release lines the pinned indexers are run on
// in CI. Another line at or above MinNodeMajor usually works and is reported,
// not refused.
var testedNodeMajors = map[int]bool{20: true, 22: true, 24: true, 26: true}

// ParseNodeMajor reads the major version from `node --version` output
// ("v24.22.3").
func ParseNodeMajor(banner string) (int, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(banner), "v")
	head, _, _ := strings.Cut(s, ".")
	n, err := strconv.Atoi(head)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// nodePreflight judges a `node --version` banner: a reason to block (too
// old to run the indexer), or an advisory (a line CI does not test). An
// empty banner (probe skipped or failed) says nothing either way.
func nodePreflight(banner string) (block, advisory string) {
	major, ok := ParseNodeMajor(banner)
	if !ok {
		return "", ""
	}
	if major < MinNodeMajor {
		return fmt.Sprintf("Node %s is too old for the TypeScript and Python indexers: install Node %d or newer (20, 22, 24 or 26 are tested)",
			strings.TrimSpace(banner), MinNodeMajor), ""
	}
	if !testedNodeMajors[major] {
		return "", fmt.Sprintf("Node %s is not a release line the indexers are tested on (20, 22, 24, 26); if indexing fails, try one of those",
			strings.TrimSpace(banner))
	}
	return "", ""
}

// applyNodePreflight blocks or annotates a native TypeScript or Python step
// by the Node the plan found.
func applyNodePreflight(plan *Plan, step *Step) {
	l := step.Project.Language
	if (l != LangTypeScript && l != LangPython) || plan.RunnerFor(l) != RunnerNative {
		return
	}
	block, adv := nodePreflight(plan.Toolchain.Tools[ToolNode].Version)
	if block != "" {
		step.Blocked = true
		step.Reason = block
		return
	}
	if adv != "" && step.Advisory == "" {
		step.Advisory = adv
	}
}
