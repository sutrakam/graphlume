package config

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// WorkspaceDef names a sparse workspace of a monorepo: the directories a
// person works in. `graphlume index --workspace <name>` indexes those roots
// and the members they depend on, and excludes every sibling member (see
// internal/acquire/monorepo).
//
// SAFE IN UNTRUSTED CONFIG because a workspace can only NARROW the index: it
// is applied as extra index.exclude entries, which the walker adds to the
// defaults and never lets remove one. The worst a hostile definition can do
// is leave files out of an index the user asked to narrow by name. Its roots
// are held to repository-relative paths that stay inside the repository.
type WorkspaceDef struct {
	Name  string   `yaml:"name"`
	Roots []string `yaml:"roots"`
}

// UserWorkspaceDef is a workspace in user config. Repo, when set, limits it
// to the repository at that path (absolute, or relative to the config file);
// unset, it applies to any repository that has its roots.
type UserWorkspaceDef struct {
	WorkspaceDef `yaml:",inline"`
	Repo         string `yaml:"repo"`
}

// Workspace returns the definition named name: user config's first, since
// it is the user's own, then the repository's.
func (c Config) Workspace(name string) (WorkspaceDef, bool) {
	for _, w := range c.Workspaces {
		if w.Name == name {
			return w, true
		}
	}
	return WorkspaceDef{}, false
}

// userWorkspaces keeps the user config's definitions that apply to repoRoot.
func userWorkspaces(defs []UserWorkspaceDef, userPath, repoRoot string) []WorkspaceDef {
	var out []WorkspaceDef
	for _, d := range defs {
		if r := strings.TrimSpace(d.Repo); r != "" {
			if !filepath.IsAbs(r) {
				r = filepath.Join(filepath.Dir(userPath), r)
			}
			if canonicalDir(r) != canonicalDir(repoRoot) {
				continue
			}
		}
		out = append(out, d.WorkspaceDef)
	}
	return out
}

// mergeWorkspaces appends the repository's definitions to the user's,
// dropping a repository definition whose name the user already defines.
func mergeWorkspaces(user, repo []WorkspaceDef) []WorkspaceDef {
	out := append([]WorkspaceDef(nil), user...)
	for _, r := range repo {
		taken := false
		for _, u := range user {
			if u.Name == r.Name {
				taken = true
				break
			}
		}
		if !taken {
			out = append(out, r)
		}
	}
	return out
}

// validateWorkspaces refuses a definition with no name or roots, two with one
// name from the same source, and a root that is not a repository-relative
// path inside the repository.
func validateWorkspaces(defs []WorkspaceDef) error {
	seen := map[string]bool{}
	for _, d := range defs {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			return fmt.Errorf("workspaces: a workspace has no name")
		}
		if seen[name] {
			return fmt.Errorf("workspaces: %q is defined twice", name)
		}
		seen[name] = true
		if len(d.Roots) == 0 {
			return fmt.Errorf("workspaces %q: roots is empty", name)
		}
		for _, r := range d.Roots {
			if msg := WorkspaceRootProblem(r); msg != "" {
				return fmt.Errorf("workspaces %q: root %q: %s", name, r, msg)
			}
		}
	}
	return nil
}

// WorkspaceRootProblem says why r cannot be a workspace root, or "" when it
// can: a repository-relative directory that stays inside the repository.
func WorkspaceRootProblem(r string) string {
	p := strings.ReplaceAll(strings.TrimSpace(r), `\`, "/")
	switch {
	case p == "":
		return "empty"
	case strings.HasPrefix(p, "/") || (len(p) >= 2 && p[1] == ':'):
		return "must be relative to the repository root"
	}
	if c := path.Clean(p); c == ".." || strings.HasPrefix(c, "../") {
		return "must stay inside the repository"
	}
	return ""
}
