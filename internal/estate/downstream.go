package estate

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/codeowners"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// Contract kinds a downstream repository can depend on.
const (
	ContractRoute = "route"
	ContractTable = "table"
)

// BrokenContract is one contract of the changed repository that a PR touches
// and a downstream repository depends on.
type BrokenContract struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Uses are the places in the downstream repository that depend on it
	// ("file:line"); empty for a table, which the system report counts rather
	// than locates.
	Uses []string `json:"uses,omitempty"`
	// Heuristic is true when the PR only touches the contract's neighbourhood
	// (a schema or migration file), not its declaration.
	Heuristic bool `json:"heuristic,omitempty"`
}

// DownstreamRepo is one repository that depends on a touched contract.
type DownstreamRepo struct {
	Repo      string           `json:"repo"`
	Contracts []BrokenContract `json:"contracts"`
	// Owners come from the repository's CODEOWNERS for the files that depend
	// on the contract. Empty when the checkout is unknown or has no CODEOWNERS.
	Owners []string `json:"owners,omitempty"`
}

// DownstreamRepos lists the repositories of the estate whose contracts with
// `member` (a route they call, a table they share) sit in files a PR changed.
// roots maps a member name to its checkout, for CODEOWNERS.
//
// Protobuf contracts are not indexed in the system report, so none are listed;
// a result is a floor, never the complete set.
func DownstreamRepos(rep *multirepo.Report, member string, changed []string, roots map[string]string) []DownstreamRepo {
	if rep == nil {
		return nil
	}
	touched := map[string]bool{}
	schemaTouched := false
	for _, c := range changed {
		c = path.Clean(strings.ReplaceAll(c, "\\", "/"))
		touched[c] = true
		l := strings.ToLower(c)
		if strings.HasSuffix(l, ".sql") || strings.Contains(l, "migrat") || strings.Contains(l, "schema") {
			schemaTouched = true
		}
	}
	byRepo := map[string]*DownstreamRepo{}
	files := map[string][]string{}
	get := func(r string) *DownstreamRepo {
		d := byRepo[r]
		if d == nil {
			d = &DownstreamRepo{Repo: r}
			byRepo[r] = d
		}
		return d
	}
	routeIdx := map[string]int{}
	for _, e := range rep.Edges {
		if e.ToMember != member || e.FromMember == member {
			continue
		}
		if !touched[path.Clean(e.ToEndpointFile)] && (e.ToHandlerFile == "" || !touched[path.Clean(e.ToHandlerFile)]) {
			continue
		}
		d := get(e.FromMember)
		key := e.FromMember + "\x00" + e.ToEndpoint
		i, ok := routeIdx[key]
		if !ok {
			d.Contracts = append(d.Contracts, BrokenContract{Kind: ContractRoute, Name: e.ToEndpoint})
			i = len(d.Contracts) - 1
			routeIdx[key] = i
		}
		d.Contracts[i].Uses = append(d.Contracts[i].Uses, fmt.Sprintf("%s:%d", e.FromFile, e.FromLine))
		files[e.FromMember] = append(files[e.FromMember], e.FromFile)
	}
	if schemaTouched {
		for _, t := range rep.SharedTables {
			declares := false
			for _, p := range t.Participants {
				if p.Member == member && p.Declared {
					declares = true
				}
			}
			if !declares {
				continue
			}
			for _, p := range t.Participants {
				if p.Member == member {
					continue
				}
				d := get(p.Member)
				d.Contracts = append(d.Contracts, BrokenContract{Kind: ContractTable, Name: t.Table, Heuristic: true})
			}
		}
	}
	out := make([]DownstreamRepo, 0, len(byRepo))
	for name, d := range byRepo {
		sort.Slice(d.Contracts, func(i, j int) bool {
			a, b := d.Contracts[i], d.Contracts[j]
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
			return a.Name < b.Name
		})
		if root := roots[name]; root != "" {
			if f := codeowners.Load(root); f != nil {
				d.Owners = f.Union(files[name]).Owners
			}
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Repo < out[j].Repo })
	return out
}
