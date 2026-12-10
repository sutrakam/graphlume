// Package library is a set of ready-made policy rules. Each rule is a small
// YAML file that compiles to the policy block's own rule types, so a rule
// from the library is checked by exactly the code that checks a hand-written
// one. Nothing here runs at check time: compiling is string substitution.
package library

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

//go:embed rules/*.yml
var rulesFS embed.FS

// Rule is one library rule as written in its YAML file.
type Rule struct {
	Name    string `yaml:"name"`
	Summary string `yaml:"summary"`
	// Params are the placeholders the rule's globs use, with their defaults.
	// A caller overrides one by name.
	Params                 map[string]string              `yaml:"params"`
	ForbidEdge             []policy.ForbidEdge            `yaml:"forbid_edge"`
	AcyclicPackages        *policy.AcyclicPackages        `yaml:"acyclic_packages"`
	NoNewDeprecatedCallers *policy.NoNewDeprecatedCallers `yaml:"no_new_deprecated_callers"`
}

var placeholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

// All returns every library rule, sorted by name.
func All() ([]Rule, error) {
	files, err := fs.Glob(rulesFS, "rules/*.yml")
	if err != nil {
		return nil, err
	}
	var out []Rule
	for _, f := range files {
		b, err := rulesFS.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var r Rule
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err := dec.Decode(&r); err != nil {
			return nil, fmt.Errorf("library rule %s: %w", f, err)
		}
		if r.Name == "" {
			return nil, fmt.Errorf("library rule %s: no name", f)
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Names lists the rule names, sorted.
func Names() ([]string, error) {
	all, err := All()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(all))
	for i, r := range all {
		names[i] = r.Name
	}
	return names, nil
}

// Compile turns the named rule into a policy block. params overrides the
// rule's defaults; a name the rule does not declare is an error, so a typo
// never leaves a rule silently checking the default paths.
func Compile(name string, params map[string]string) (policy.Policy, error) {
	all, err := All()
	if err != nil {
		return policy.Policy{}, err
	}
	for _, r := range all {
		if r.Name != name {
			continue
		}
		return r.compile(params)
	}
	names, _ := Names()
	return policy.Policy{}, fmt.Errorf("no library rule %q; known rules: %s", name, strings.Join(names, ", "))
}

func (r Rule) compile(overrides map[string]string) (policy.Policy, error) {
	vals := map[string]string{}
	for k, v := range r.Params {
		vals[k] = v
	}
	for k, v := range overrides {
		if _, ok := r.Params[k]; !ok {
			return policy.Policy{}, fmt.Errorf("library rule %s has no parameter %q", r.Name, k)
		}
		if strings.TrimSpace(v) == "" {
			return policy.Policy{}, fmt.Errorf("library rule %s: parameter %q is empty", r.Name, k)
		}
		vals[k] = v
	}
	var missing []string
	sub := func(s string) string {
		return placeholder.ReplaceAllStringFunc(s, func(m string) string {
			k := placeholder.FindStringSubmatch(m)[1]
			v, ok := vals[k]
			if !ok {
				missing = append(missing, k)
			}
			return v
		})
	}
	var p policy.Policy
	for _, fe := range r.ForbidEdge {
		fe.From, fe.To, fe.ExceptFrom = sub(fe.From), sub(fe.To), sub(fe.ExceptFrom)
		p.ForbidEdge = append(p.ForbidEdge, fe)
	}
	if a := r.AcyclicPackages; a != nil {
		c := *a
		c.Scope = sub(c.Scope)
		p.Acyclic = &c
	}
	if d := r.NoNewDeprecatedCallers; d != nil {
		c := *d
		c.Scope = sub(c.Scope)
		p.NoNewDeprecatedCallers = &c
	}
	if len(missing) > 0 {
		return policy.Policy{}, fmt.Errorf("library rule %s uses undeclared parameter %q", r.Name, missing[0])
	}
	if err := p.Validate(); err != nil {
		return policy.Policy{}, fmt.Errorf("library rule %s: %w", r.Name, err)
	}
	return p, nil
}
