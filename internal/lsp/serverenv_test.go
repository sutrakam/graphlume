package lsp

import (
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// TestServerEnvKeepsTheRepositoryFromChoosingDownloads: a go.mod or a
// rust-toolchain file must not make a language server download a toolchain.
func TestServerEnvKeepsTheRepositoryFromChoosingDownloads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lang indexer.Language
		want []string
	}{
		{indexer.LangGo, []string{"GOTOOLCHAIN=local", "GOPROXY=off"}},
		{indexer.LangRust, []string{"RUSTUP_AUTO_INSTALL=0", "CARGO_NET_OFFLINE=true"}},
	} {
		env := serverEnv(tc.lang)
		for _, kv := range tc.want {
			if !slices.Contains(env, kv) {
				t.Errorf("%s: env %v lacks %s", tc.lang, env, kv)
			}
		}
	}
}
