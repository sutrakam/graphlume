package cli

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// The parse-status remedy told users to raise index.budget_seconds, a key
// .graphlume.yml never had. Every index.<key> a remedy names must be one.
func TestDataDumpRemedyNamesRealConfigKeys(t *testing.T) {
	parallelTest(t)
	idx, ok := reflect.TypeOf(config.RepoConfig{}).FieldByName("Index")
	if !ok {
		t.Fatal("config.RepoConfig has no Index")
	}
	keys := map[string]bool{}
	for i := range idx.Type.NumField() {
		tag, _, _ := strings.Cut(idx.Type.Field(i).Tag.Get("yaml"), ",")
		keys["index."+tag] = true
	}
	for _, k := range regexp.MustCompile(`index\.[a-z_]+`).FindAllString(dataDumpRemedy, -1) {
		if !keys[k] {
			t.Errorf("the parse-status remedy names %s, which .graphlume.yml has no key for", k)
		}
	}
}
