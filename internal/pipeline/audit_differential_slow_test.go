//go:build slow

package pipeline

import "testing"

// TestDifferentialSteppedEntry runs every differential case through the MCP
// edit check's background path, one changed file per Incremental step, under
// both engines (audit 1). `go test -tags slow`.
func TestDifferentialSteppedEntry(t *testing.T) {
	for _, lang := range diffLangs {
		for _, c := range lang.cases {
			for _, engine := range []Engine{EngineV1, EngineV2} {
				t.Run(lang.name+"/"+c.name+"/"+string(engine), func(t *testing.T) {
					t.Parallel()
					runDiffCase(t, lang, c, entryStepped, engine)
				})
			}
		}
	}
}
