package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestConfigurationKeysSelectNoFilesToResolve: a changed configuration key
// is not a name any reference binds to, so it must not select the source
// files that happen to contain the word.
func TestConfigurationKeysSelectNoFilesToResolve(t *testing.T) {
	before := registry.FileSnapshot{Language: "json"}
	after := registry.FileSnapshot{Language: "json", Symbols: []registry.SymbolSignature{
		{Name: "mcpServers", Kind: string(model.KindConfiguration)},
		{Name: "mcpServers.graphlume", Kind: string(model.KindConfiguration)},
	}}
	if got := referenceableNames(before, after); len(got) != 0 {
		t.Errorf("configuration keys selected names: %v", got)
	}
}

// TestDefinitionsStillSelectFilesToResolve: the filter is for keys only.
func TestDefinitionsStillSelectFilesToResolve(t *testing.T) {
	before := registry.FileSnapshot{Language: "go"}
	after := registry.FileSnapshot{Language: "go", Symbols: []registry.SymbolSignature{
		{Name: "Open", Kind: string(model.KindFunction)},
		{Name: "limit", Kind: string(model.KindConfiguration)},
	}}
	got := referenceableNames(before, after)
	if len(got) != 1 || got[0].Name != "Open" {
		t.Errorf("got %v, want only Open", got)
	}
}

// TestLocaleFilesSelectNoFilesToResolve: no reference binds to a
// translation file's node, so adding one must not select the files that
// mention its name (en.yml).
func TestLocaleFilesSelectNoFilesToResolve(t *testing.T) {
	before := registry.FileSnapshot{Language: "yaml"}
	after := registry.FileSnapshot{Language: "yaml", Symbols: []registry.SymbolSignature{
		{Name: "en.yml", Kind: string(model.KindLocale)},
	}}
	if got := referenceableNames(before, after); len(got) != 0 {
		t.Errorf("a locale file selected names: %v", got)
	}
}
