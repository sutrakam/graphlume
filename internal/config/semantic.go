package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultSemanticMaxSymbols is semantic.max_symbols when the user config sets
// none: how many symbols are embedded before the cap applies.
const DefaultSemanticMaxSymbols = 300000

// SemanticConsent is the user config's semantic: block, the record that the
// owner of this machine agreed to download and use one exact model asset:
//
//	semantic:
//	  enabled: true
//	  model: blink-code-16m-int8
//	  consented_sha256: <the pinned asset's SHA-256>
//	  max_symbols: 300000
//
// USER CONFIG ONLY. Semantic search downloads a model, so like indexer
// provisioning it is a decision about this machine: a repository's
// .graphlume.yml can neither switch it on nor off (its semantic: key is
// ignored with a warning). The consent names the asset's SHA-256, so a
// GraphLume release that pins a different asset asks again.
type SemanticConsent struct {
	Enabled         bool   `yaml:"enabled"`
	Model           string `yaml:"model,omitempty"`
	ConsentedSHA256 string `yaml:"consented_sha256,omitempty"`
	MaxSymbols      int    `yaml:"max_symbols,omitempty"`
	// ExperimentalContext lets context packs and prompt grounding seed from
	// semantic hits. Off by default: the recall gate (plan §8) passed for the
	// search tool and failed for the context pack, so that use stays
	// experimental until a tuned variant passes on held-out queries.
	ExperimentalContext bool `yaml:"experimental_context,omitempty"`
	// DeclinedSHA256 is the pinned asset a person said no to at init's
	// terminal question. init does not ask about that asset again (as a
	// declined indexer is not offered again); `graphlume semantic enable`
	// and `init --semantic` still turn it on, and a release that pins a
	// different asset asks again.
	DeclinedSHA256 string `yaml:"declined_sha256,omitempty"`

	// maxSymbolsSet records that the user config names max_symbols at all,
	// so an explicit 0 is told apart from an omitted key (the default).
	maxSymbolsSet bool
}

// UnmarshalYAML decodes the semantic: block and notes whether max_symbols
// is present, so withDefaultCap can give an omitted cap the default and
// leave an explicit 0 to be refused.
func (c *SemanticConsent) UnmarshalYAML(n *yaml.Node) error {
	type plain SemanticConsent
	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}
	*c = SemanticConsent(p)
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "max_symbols" {
				c.maxSymbolsSet = true
			}
		}
	}
	return nil
}

// withDefaultCap gives a consent whose user config omits max_symbols the
// default cap. A value the user wrote is kept as written, so CapProblem can
// name it.
func (c SemanticConsent) withDefaultCap() SemanticConsent {
	if !c.maxSymbolsSet && c.MaxSymbols == 0 {
		c.MaxSymbols = DefaultSemanticMaxSymbols
	}
	return c
}

// CapProblem says what is wrong with semantic.max_symbols, or "" when it is
// usable. The cap must be a positive number: 0 and negative numbers are
// refused alike (to embed nothing, turn semantic search off with `graphlume
// semantic disable`).
//
// It is not a config error. The setting matters to semantic search only, so
// a bad value turns semantic search off with one diagnostic (it FAILS OPEN,
// plan §2) and every other command, lexical search included, carries on.
func (c SemanticConsent) CapProblem() string {
	if c.MaxSymbols > 0 {
		return ""
	}
	return fmt.Sprintf("semantic.max_symbols is %d in your user config; it must be a positive number "+
		"(omit it for the default, %d; `graphlume semantic disable` turns semantic search off)", c.MaxSymbols, DefaultSemanticMaxSymbols)
}

// Covers reports whether this consent is for exactly the pinned asset
// (modelID, sha256): enabled, the same model, and the same digest.
func (c SemanticConsent) Covers(modelID, sha256 string) bool {
	return c.Enabled && modelID != "" && c.Model == modelID &&
		strings.TrimSpace(sha256) != "" && strings.EqualFold(strings.TrimSpace(c.ConsentedSHA256), strings.TrimSpace(sha256))
}

// semanticKey is the user config's top-level semantic: key.
const semanticKey = "semantic"

// semanticRepoWarning is the one line a repository config's semantic: key
// earns.
func semanticRepoWarning(file string) string {
	return file + " sets semantic:, which is ignored: semantic search downloads a model, so only " +
		"your user config can enable it (run `graphlume semantic enable`)"
}

// ReadSemanticConsent returns the semantic: block of the user config at
// path, with the default cap. A missing file is no consent, not an error.
func ReadSemanticConsent(path string) (SemanticConsent, error) {
	uc, err := readUserConfigFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return SemanticConsent{MaxSymbols: DefaultSemanticMaxSymbols}, nil
	}
	if err != nil {
		return SemanticConsent{}, fmt.Errorf("user config %s: %w", path, err)
	}
	return uc.Semantic.withDefaultCap(), nil
}

// RecordSemanticConsent writes semantic.enabled: true with the model id and
// the SHA-256 consented to into the user config at path, creating the file
// and keys as needed. Like RememberDeclined it edits the YAML node tree, so
// comments, other keys and semantic.max_symbols survive.
func RecordSemanticConsent(path, modelID, sha256 string) error {
	if strings.TrimSpace(modelID) == "" || strings.TrimSpace(sha256) == "" {
		return errors.New("semantic consent needs a model id and its SHA-256")
	}
	unlock, err := lockUserConfig(path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := readUserDoc(path)
	if err != nil {
		return err
	}
	m := ensureMap(doc, semanticKey)
	setScalar(m, "enabled", "!!bool", "true")
	setScalar(m, "model", "!!str", modelID)
	setScalar(m, "consented_sha256", "!!str", strings.ToLower(strings.TrimSpace(sha256)))
	deleteKey(m, "declined_sha256")
	return writeUserDoc(path, doc)
}

// Declined reports whether this config remembers a no to exactly the pinned
// asset sha256.
func (c SemanticConsent) Declined(sha256 string) bool {
	return strings.TrimSpace(sha256) != "" && strings.EqualFold(strings.TrimSpace(c.DeclinedSHA256), strings.TrimSpace(sha256))
}

// RememberSemanticDeclined records in the user config at path that the
// person declined the pinned asset sha256, so init does not ask again. Like
// RecordSemanticConsent it edits the YAML node tree, so comments and other
// keys survive. RecordSemanticConsent forgets it.
func RememberSemanticDeclined(path, sha256 string) error {
	if strings.TrimSpace(sha256) == "" {
		return errors.New("a declined semantic model needs its SHA-256")
	}
	unlock, err := lockUserConfig(path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := readUserDoc(path)
	if err != nil {
		return err
	}
	m := ensureMap(doc, semanticKey)
	setScalar(m, "declined_sha256", "!!str", strings.ToLower(strings.TrimSpace(sha256)))
	return writeUserDoc(path, doc)
}

// ClearSemanticConsent sets semantic.enabled: false and removes the
// consented model and digest from the user config at path. A missing file or
// block is already clear.
func ClearSemanticConsent(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	unlock, err := lockUserConfig(path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := readUserDoc(path)
	if err != nil {
		return err
	}
	m := lookupMap(doc, []string{semanticKey})
	if m == nil {
		return nil
	}
	setScalar(m, "enabled", "!!bool", strconv.FormatBool(false))
	deleteKey(m, "model")
	deleteKey(m, "consented_sha256")
	deleteKey(m, "declined_sha256")
	return writeUserDoc(path, doc)
}

// ensureMap returns the top-level mapping at key, creating it or replacing a
// non-mapping value (such as an empty `semantic:`).
func ensureMap(doc *yaml.Node, key string) *yaml.Node {
	root := doc.Content[0]
	if v := mapValue(root, key); v != nil {
		if v.Kind != yaml.MappingNode {
			*v = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		return v
	}
	v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
	return v
}

// setScalar sets key in mapping m to a scalar, keeping the key's position
// and any comment on it.
func setScalar(m *yaml.Node, key, tag, value string) {
	if v := mapValue(m, key); v != nil {
		v.Kind, v.Tag, v.Value, v.Style, v.Content = yaml.ScalarNode, tag, value, 0, nil
		return
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value})
}

func deleteKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}
