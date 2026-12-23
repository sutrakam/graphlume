package security

import (
	"slices"
	"sort"
)

// DenyRules is what IsSecretBearingPath refuses, as data: the classifier's
// own tables, copied and sorted, so the MCP deny-list resource shows a client
// exactly what GraphLume never offers. Matching is on the lower-cased path.
type DenyRules struct {
	// Names are base names whose whole content is a credential.
	Names []string `json:"names"`
	// Extensions carry key material, also when another suffix follows
	// (server.key.sample).
	Extensions []string `json:"extensions"`
	// Directories are path components under which every file is refused.
	Directories []string `json:"directories"`
	// Families are base-name globs refused whatever their suffix.
	Families []string `json:"families"`
	// PublicSuffixes are never refused: public keys and certificates.
	PublicSuffixes []string `json:"public_suffixes"`
	// TemplateSuffixes mark a placeholder twin (.npmrc.example): Names and
	// Directories do not refuse one on their own, while a family or an
	// extension still does. An environment file's name that says example,
	// sample or template counts too, and is still refused as a family.
	TemplateSuffixes []string `json:"template_suffixes"`
}

// SecretBearingRules returns the rules IsSecretBearingPath applies.
func SecretBearingRules() DenyRules {
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	sorted := func(in []string) []string {
		out := slices.Clone(in)
		sort.Strings(out)
		return out
	}
	return DenyRules{
		Names:            keys(sensitiveNames),
		Extensions:       sorted(sensitiveExts),
		Directories:      keys(sensitiveDirs),
		Families:         sorted(secretBearingFamilies),
		PublicSuffixes:   sorted(publicSuffixes),
		TemplateSuffixes: sorted(envExampleSuffixes),
	}
}
