package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnrichDoesNotTreatJavaConsentAsEveryLanguages: enrich passed
// cfg.RepoBuildAllowed("java") as the blanket AllowRepoBuild, so agreeing to
// Maven also ran compile_commands.json and MSBuild.
func TestEnrichDoesNotTreatJavaConsentAsEveryLanguages(t *testing.T) {
	parallelTest(t)
	src, err := os.ReadFile(filepath.Join("enrich.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), `RepoBuildAllowed("java")`) {
		t.Fatal(`enrich.go still passes RepoBuildAllowed("java") as consent for every language`)
	}
}
