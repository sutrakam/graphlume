package pipeline

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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
