package indexer

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPSR4MappingsRead(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("composer.json", `{"autoload":{"psr-4":{"App\\":"src/","Lib\\":["lib/","vendor-src/"],"Esc\\":"../outside/"}},
		"autoload-dev":{"psr-4":{"Tests\\":"tests/"}}}`)
	write("services/billing/composer.json", `{"autoload":{"psr-4":{"Billing\\":"./lib"}}}`)
	write("vendor/x/composer.json", `{"autoload":{"psr-4":{"X\\":"src/"}}}`)
	write("broken/composer.json", `{`)

	got := PSR4Mappings(root, []string{"composer.json", "services/billing/composer.json", "vendor/x/composer.json", "broken/composer.json"})
	want := []PSR4Mapping{
		{Namespace: "App", Dirs: []string{"src"}},
		{Namespace: "Lib", Dirs: []string{"lib", "vendor-src"}},
		{Namespace: "Tests", Dirs: []string{"tests"}},
		{Project: "services/billing", Namespace: "Billing", Dirs: []string{"services/billing/lib"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}
