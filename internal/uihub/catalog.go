// Package uihub serves every attached GraphLume index from one local portal,
// the hub. Its parts are separate on purpose:
//
//   - Catalog joins the global registry (what exists) with hub.json (what is
//     attached). Live is the same view cached on file stamps, for the hot path.
//   - Runtimes builds one project's API on first use and closes it when idle,
//     when the cap is reached, or when the project is detached.
//   - Handler routes /p/<id>/… to the page and that project's API, and serves
//     the hub's own routes under /api/v1/hub.
package uihub

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// Status is whether a registered project can be served.
type Status string

const (
	// StatusIndexed: the root exists and has an index.
	StatusIndexed Status = "indexed"
	// StatusNotIndexed: the root exists, but has no index yet.
	StatusNotIndexed Status = "not indexed"
	// StatusPathMissing: the root is gone, or the ID is no longer registered.
	StatusPathMissing Status = "path missing"
)

// Project is one registered project as the hub sees it.
type Project struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Path          string   `json:"path"`
	Status        Status   `json:"status"`
	Attached      bool     `json:"attached"`
	LastIndexedAt string   `json:"last_indexed_at,omitempty"`
	Languages     []string `json:"languages,omitempty"`
}

// Catalog reads the registry and the hub state under Home. IndexPath maps a
// project root to its index file.
type Catalog struct {
	Home      string
	IndexPath func(root string) string
}

// Load returns every registered project in registry (ID) order, then any
// attached ID the registry no longer has, as path missing. A hub state that
// does not parse reads as empty, the rule MutateHubState applies too, so a
// reader and the next writer agree.
func (c Catalog) Load() ([]Project, error) {
	reg, err := multirepo.LoadGlobalRegistry(c.Home)
	if err != nil {
		return nil, err
	}
	st, err := multirepo.LoadHubState(c.Home)
	if errors.Is(err, multirepo.ErrHubStateNewer) {
		return nil, err
	}
	if err != nil {
		st = &multirepo.HubState{}
	}
	seen := make(map[string]bool, len(reg.Projects))
	out := make([]Project, 0, len(reg.Projects))
	for _, e := range reg.Projects {
		seen[e.ID] = true
		out = append(out, Project{
			ID:            e.ID,
			Name:          cmp.Or(e.Name, e.ID),
			Path:          e.RootPath,
			Status:        c.status(e.RootPath),
			Attached:      st.IsAttached(e.ID),
			LastIndexedAt: e.LastIndexedAt,
			Languages:     e.Languages,
		})
	}
	for _, id := range st.Attached {
		if !seen[id] {
			out = append(out, Project{ID: id, Name: id, Status: StatusPathMissing, Attached: true})
		}
	}
	return out, nil
}

func (c Catalog) status(root string) Status {
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return StatusPathMissing
	}
	if _, err := os.Stat(c.IndexPath(root)); err != nil {
		return StatusNotIndexed
	}
	return StatusIndexed
}

// ResolveError says why an argument named no single project.
type ResolveError struct {
	Arg        string
	Ambiguous  bool
	Candidates []string
}

func (e *ResolveError) Error() string {
	if e.Ambiguous {
		return fmt.Sprintf("%q names more than one project (%s); use the ID", e.Arg, strings.Join(e.Candidates, ", "))
	}
	if len(e.Candidates) > 0 {
		return fmt.Sprintf("no project %q; did you mean %s? ('graphlume ui projects' lists them)",
			e.Arg, strings.Join(e.Candidates, ", "))
	}
	return fmt.Sprintf("no project %q ('graphlume ui projects' lists them)", e.Arg)
}

// Resolve finds the project arg names: an exact ID first, then a path, then a
// name. A name is repository content (.graphlume.yml), so one shared by two
// projects is refused rather than guessed.
func Resolve(ps []Project, arg string) (Project, error) {
	for _, p := range ps {
		if p.ID == arg {
			return p, nil
		}
	}
	want := multirepo.CanonicalPath(arg)
	for _, p := range ps {
		if p.Path != "" && multirepo.CanonicalPath(p.Path) == want {
			return p, nil
		}
	}
	var named []Project
	for _, p := range ps {
		if p.Name == arg {
			named = append(named, p)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		var near []string
		low := strings.ToLower(arg)
		for _, p := range ps {
			if strings.Contains(strings.ToLower(p.ID), low) || strings.Contains(strings.ToLower(p.Name), low) {
				near = append(near, p.ID)
			}
		}
		return Project{}, &ResolveError{Arg: arg, Candidates: near}
	default:
		ids := make([]string, len(named))
		for i, p := range named {
			ids[i] = p.ID
		}
		return Project{}, &ResolveError{Arg: arg, Ambiguous: true, Candidates: ids}
	}
}
