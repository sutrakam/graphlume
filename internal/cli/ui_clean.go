package cli

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// hubCleaner is what the portal's Indexes page cleans with: the engine
// `graphlume clean` runs, over the projects of the global registry.
type hubCleaner struct{ home string }

var _ uihub.Cleaner = hubCleaner{}

func (c hubCleaner) Inventory() ([]uihub.CleanRow, error) {
	targets, err := registryTargets(c.home)
	if err != nil {
		return nil, err
	}
	var rows []uihub.CleanRow
	for _, r := range cleanInventory(c.home, targets) {
		rows = append(rows, uihub.CleanRow{
			ID: r.ID, Name: r.Name, Path: r.Root, Missing: r.Missing,
			Present: append([]string{}, r.Present...), IndexBytes: r.IndexBytes, Refused: r.Refused,
		})
	}
	return rows, nil
}

// Run plans or applies the parts on the projects with these registry IDs.
// Each project is cleaned independently; one that fails is reported and the
// rest go on.
func (c hubCleaner) Run(ids, parts []string, dryRun bool) ([]uihub.CleanProject, error) {
	set, err := parseParts(strings.Join(parts, ","))
	if err != nil {
		return nil, err
	}
	all, err := registryTargets(c.home)
	if err != nil {
		return nil, err
	}
	byID := map[string]cleanTarget{}
	for _, t := range all {
		byID[t.ID] = t
	}
	var out []uihub.CleanProject
	for _, id := range ids {
		t, ok := byID[id]
		if !ok {
			return out, fmt.Errorf("no registered project %s", id)
		}
		res := runProject(t, c.home, set, dryRun)
		p := uihub.CleanProject{ID: t.ID, Name: t.Name, Path: t.Root, Missing: t.Missing, Skipped: res.Skipped, Error: res.Error, Actions: []uihub.CleanItem{}}
		for _, a := range res.Actions {
			p.Actions = append(p.Actions, uihub.CleanItem{Part: string(a.Part), Text: a.Text})
		}
		out = append(out, p)
	}
	return out, nil
}
