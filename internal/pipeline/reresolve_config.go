package pipeline

import (
	"context"
	"encoding/json"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// Rule 7: a change to a file the resolver reads for its layout.
//
// A full resolve given the repository root reads the import aliases of every
// tsconfig/jsconfig and workspace package (indexer.ScriptAliases) and the
// Composer PSR-4 maps (indexer.PSR4Mappings). An edit to one of those files
// changes no definition and no import line, so rules 1 to 6 choose nothing,
// yet every file that imports through an alias or a namespace map can bind
// elsewhere. Those files are re-resolved whole, by language.
//
// The bound on cost: a package.json or composer.json edit that leaves the
// fields the resolver reads alone (a dependency bump, a script) chooses
// nothing. The fields are compared between the text the index held before the
// pass (read at plan time) and the text it holds after.

// scriptAliasLanguages are the languages whose bare import specifiers are
// traced through tsconfig paths and workspace package names.
var scriptAliasLanguages = []string{"javascript", "typescript", "tsx", "vue", "svelte", "astro"}

// layoutConfigLanguages reports the languages a change to rel can rebind, or
// nil when rel is not a file the resolver reads for its layout.
func layoutConfigLanguages(rel string) []string {
	base := path.Base(rel)
	switch {
	case base == "package.json", base == "pnpm-workspace.yaml",
		strings.HasSuffix(base, ".json") && (strings.HasPrefix(base, "tsconfig") || strings.HasPrefix(base, "jsconfig")):
		return scriptAliasLanguages
	case base == "composer.json":
		return []string{"php"}
	}
	return nil
}

// layoutConfigFields is the part of a layout config file the resolver reads,
// in a canonical form: two texts with the same fields bind the same. A text
// that does not parse is its own fields, so any edit to it counts.
func layoutConfigFields(rel, text string) string {
	var fields any
	switch path.Base(rel) {
	case "package.json":
		var doc struct {
			Name       string          `json:"name"`
			Main       string          `json:"main"`
			Module     string          `json:"module"`
			Types      string          `json:"types"`
			Typings    string          `json:"typings"`
			Exports    json.RawMessage `json:"exports"`
			Workspaces json.RawMessage `json:"workspaces"`
		}
		if json.Unmarshal([]byte(text), &doc) != nil {
			return text
		}
		fields = doc
	case "composer.json":
		var doc struct {
			Autoload    json.RawMessage `json:"autoload"`
			AutoloadDev json.RawMessage `json:"autoload-dev"`
		}
		if json.Unmarshal([]byte(text), &doc) != nil {
			return text
		}
		fields = doc
	default:
		// tsconfig and jsconfig files may hold comments and trailing commas,
		// and pnpm-workspace.yaml is YAML: compared whole.
		return text
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return text
	}
	return string(b)
}

// noteLayoutConfigBefore records, at plan time, the fields of a modified
// layout config file as the index holds them before the pass replaces it.
func (p *reresolvePlan) noteLayoutConfigBefore(ctx context.Context, reg *registry.Registry, runID int64, rel string) error {
	if layoutConfigLanguages(rel) == nil {
		return nil
	}
	text, ok, err := reg.FileText(ctx, runID, rel)
	if err != nil || !ok {
		return err
	}
	if p.configBefore == nil {
		p.configBefore = map[string]string{}
	}
	p.configBefore[rel] = layoutConfigFields(rel, text)
	return nil
}

// layoutConfigClasses adds to classes the languages the layout config files
// among changed can rebind. It runs after the pass replaced the files, so the
// index holds their new text.
func layoutConfigClasses(ctx context.Context, reg *registry.Registry, runID int64, p *reresolvePlan, changed []string, classes map[string]struct{}) error {
	for _, rel := range changed {
		langs := layoutConfigLanguages(rel)
		if langs == nil {
			continue
		}
		if p.kinds[rel] == ChangeModified {
			if before, ok := p.configBefore[rel]; ok {
				text, found, err := reg.FileText(ctx, runID, rel)
				if err != nil {
					return err
				}
				if found && layoutConfigFields(rel, text) == before {
					continue
				}
			}
		}
		for _, l := range langs {
			classes[l] = struct{}{}
		}
	}
	return nil
}
