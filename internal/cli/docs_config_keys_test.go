package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestConfigKeyListsMatchTheStructs: the user manual has a section per
// config file headed "every key that exists". The repository example carried
// a storage: block, which RepoConfig refuses, and the user example lacked a
// dozen keys (allow_edits, prompt_grounding, freshness, npm_install, ...).
// Both examples are compared with the yaml tags of the structs that read the
// files.
func TestConfigKeyListsMatchTheStructs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "user-manual.md"))
	if err != nil {
		t.Fatal(err)
	}
	manual := string(raw)

	for _, tc := range []struct {
		heading string
		typ     reflect.Type
		// opaque keys are sections documented elsewhere, or maps whose keys
		// are the user's own: the example names the key, not what is under it.
		opaque []string
	}{
		{
			heading: "### `.graphlume.yml` — every key that exists",
			typ:     reflect.TypeOf(config.RepoConfig{}),
			opaque:  []string{"index.language_overrides", "architecture", "policy", "semantic"},
		},
		{
			heading: "### `~/.config/graphlume/config.yml` — every key that exists",
			typ:     reflect.TypeOf(config.UserConfig{}),
		},
	} {
		block := firstYAMLBlockAfter(t, manual, tc.heading)
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(block), &doc); err != nil {
			t.Fatalf("%s: the example does not parse: %v", tc.heading, err)
		}
		documented := map[string]bool{}
		flattenYAMLKeys("", doc, tc.opaque, documented)
		real := map[string]bool{}
		structKeys("", tc.typ, tc.opaque, real)

		for _, k := range sortedSet(documented) {
			if !real[k] {
				t.Errorf("%s lists %q, which the config struct does not read", tc.heading, k)
			}
		}
		for _, k := range sortedSet(real) {
			if !documented[k] {
				t.Errorf("%s does not list %q", tc.heading, k)
			}
		}
	}
}

func firstYAMLBlockAfter(t *testing.T, text, heading string) string {
	t.Helper()
	i := strings.Index(text, heading)
	if i < 0 {
		t.Fatalf("docs/user-manual.md has no heading %q", heading)
	}
	rest := text[i:]
	start := strings.Index(rest, "```yaml\n")
	if start < 0 {
		t.Fatalf("no ```yaml block after %q", heading)
	}
	rest = rest[start+len("```yaml\n"):]
	end := strings.Index(rest, "```")
	if end < 0 {
		t.Fatalf("unterminated yaml block after %q", heading)
	}
	return rest[:end]
}

func isOpaque(path string, opaque []string) bool {
	for _, o := range opaque {
		if path == o {
			return true
		}
	}
	return false
}

func flattenYAMLKeys(prefix string, v any, opaque []string, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, sub := range x {
			path := strings.TrimPrefix(prefix+"."+k, ".")
			out[path] = true
			if isOpaque(path, opaque) {
				continue
			}
			flattenYAMLKeys(path, sub, opaque, out)
		}
	case []any:
		for _, el := range x {
			flattenYAMLKeys(prefix, el, opaque, out)
		}
	}
}

func structKeys(prefix string, typ reflect.Type, opaque []string, out map[string]bool) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		tag := f.Tag.Get("yaml")
		name, opts, _ := strings.Cut(tag, ",")
		if name == "-" || (!f.IsExported() && !f.Anonymous) {
			continue
		}
		if strings.Contains(opts, "inline") || (f.Anonymous && name == "") {
			structKeys(prefix, f.Type, opaque, out)
			continue
		}
		if name == "" {
			continue // not read from YAML under a name of its own
		}
		path := strings.TrimPrefix(prefix+"."+name, ".")
		out[path] = true
		if isOpaque(path, opaque) || f.Type == reflect.TypeOf(yaml.Node{}) {
			continue
		}
		structKeys(path, f.Type, opaque, out)
	}
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
