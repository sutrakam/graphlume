package config

import "strings"

// CIProved reports whether the user answered "CI only" for lang's build in
// this repository (accuracy.indexers.ci_proved).
func (c Config) CIProved(lang string) bool {
	root := canonicalDir(c.RepoRoot)
	if root == "" {
		return false
	}
	for _, rb := range c.IndexerCIProved {
		if canonicalDir(rb.Path) != root {
			continue
		}
		for _, l := range rb.Languages {
			if strings.EqualFold(strings.TrimSpace(l), lang) {
				return true
			}
		}
	}
	return false
}

// RecordCIProved records in the user config at path that lang's build for the
// repository at root is proved in CI, not here. Recording it twice is a no-op.
func RecordCIProved(path, root, lang string) error {
	if uc, err := readUserConfigFile(path); err == nil {
		if (Config{RepoRoot: root, IndexerCIProved: uc.Accuracy.Indexers.CIProved}).CIProved(lang) {
			return nil
		}
	}
	return appendRepoLanguage(path, []string{"accuracy", "indexers", "ci_proved"}, root, lang, nil)
}
