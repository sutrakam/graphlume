package parse

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestEveryRecoverCountsThePanic: a recovered panic that is not counted is a
// file whose facts are missing with nothing saying so.
func TestEveryRecoverCountsThePanic(t *testing.T) {
	recoverAt := regexp.MustCompile(`recover\(\)`)
	files := []string{"generic.go", "backend_cgo.go", "parse.go", "shape.go", "private.go", "pyscope.go", "returns.go", "lang_javascript.go"}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if !recoverAt.MatchString(l) {
				continue
			}
			end := i + 8
			if end > len(lines) {
				end = len(lines)
			}
			if !strings.Contains(strings.Join(lines[i:end], "\n"), "RecoveredPanics.Add(1)") {
				t.Errorf("%s:%d recovers a panic without counting it", f, i+1)
			}
		}
	}
}
