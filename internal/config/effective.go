package config

import (
	"os"
	"reflect"
	"strconv"
	"strings"
)

// Layer names say which layer decided an effective value.
const (
	LayerDefault = "default"
	LayerUser    = "user"
	LayerRepo    = "repo"
)

// EffectiveValue is one setting as it stands after every layer, and the
// layer that decided it.
type EffectiveValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Layer string `json:"layer"`
}

// EffectiveSettings is what the settings page shows: the settings both the
// user config and .graphlume.yml can set, each with its deciding layer, and
// the warnings raised where the repository layer was held back.
type EffectiveSettings struct {
	Values   []EffectiveValue `json:"values"`
	Warnings []string         `json:"warnings"`
}

// Effective loads the configuration for repoRoot and reports, for each
// setting the repository layer can touch, the value in force and which layer
// set it. A value is "repo" when the repository's layer changed it after
// clamping, "user" when the user config did, and "default" otherwise. It
// reads the same files Load does and changes nothing.
func Effective(repoRoot string, opts LoadOptions) (EffectiveSettings, error) {
	full, err := LoadWith(repoRoot, opts)
	if err != nil {
		return EffectiveSettings{}, err
	}
	// The user layer alone: the same load over a directory with no
	// .graphlume.yml.
	empty, err := os.MkdirTemp("", "graphlume-effective-")
	if err != nil {
		return EffectiveSettings{}, err
	}
	defer func() { _ = os.RemoveAll(empty) }()
	user, err := LoadWith(empty, opts)
	if err != nil {
		return EffectiveSettings{}, err
	}
	def := Defaults()

	type setting struct {
		key string
		get func(Config) any
	}
	settings := []setting{
		{"context.max_files", func(c Config) any { return c.MaxFiles }},
		{"context.max_symbols", func(c Config) any { return c.MaxSymbols }},
		{"context.max_lines", func(c Config) any { return c.MaxLines }},
		{"context.max_graph_depth", func(c Config) any { return c.MaxGraphDepth }},
		{"mcp.profile", func(c Config) any { return string(c.MCPProfile) }},
		{"capabilities", func(c Config) any { return c.Capabilities }},
		{"engine.gotypes_scope", func(c Config) any { return c.GoTypesScope }},
		{"index.incremental_engine", func(c Config) any { return c.IncrementalEngine }},
		{"index.location", func(c Config) any { return c.IndexLocation }},
	}
	out := EffectiveSettings{Values: []EffectiveValue{}, Warnings: append([]string{}, full.Warnings...)}
	for _, s := range settings {
		layer := LayerDefault
		switch {
		case !reflect.DeepEqual(s.get(full), s.get(user)):
			layer = LayerRepo
		case !reflect.DeepEqual(s.get(user), s.get(def)):
			layer = LayerUser
		}
		out.Values = append(out.Values, EffectiveValue{Key: s.key, Value: render(s.get(full)), Layer: layer})
	}
	return out, nil
}

func render(v any) string {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x)
	case string:
		return x
	case []string:
		return "[" + strings.Join(x, ", ") + "]"
	}
	return ""
}
