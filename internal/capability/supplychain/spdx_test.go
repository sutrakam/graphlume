package supplychain

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

// TestSBOMSPDXValid checks the document against the SPDX 2.3 JSON schema's
// required fields and patterns for every part GraphLume writes.
func TestSBOMSPDXValid(t *testing.T) {
	comps := []Component{
		{Ecosystem: deps.EcosystemGo, Name: "example.com/a", Declared: "v1.0.0", Version: "v1.0.0", State: StatePinned,
			PURL: "pkg:golang/example.com/a@v1.0.0", Manifest: "go.mod", Line: 3,
			License: &ComponentLicense{Expression: "MIT"}},
		{Ecosystem: deps.EcosystemNPM, Name: "lodash", Declared: "^4", State: StateRange, PURL: "pkg:npm/lodash",
			Manifest: "package.json", Line: 5, License: &ComponentLicense{Expression: "unknown"}},
		{Ecosystem: deps.EcosystemNPM, Name: "dual", Declared: "1.0.0", Version: "1.0.0", State: StatePinned,
			PURL: "pkg:npm/dual@1.0.0", Manifest: "package.json", Line: 6,
			License: &ComponentLicense{Expression: "MIT OR Apache-2.0"}},
	}
	var buf bytes.Buffer
	if err := BuildSPDX(comps, SBOMOptions{Name: "shop"}).Encode(&buf); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	str := func(m map[string]any, k string) string {
		s, ok := m[k].(string)
		if !ok || s == "" {
			t.Fatalf("required string %q missing in %v", k, m)
		}
		return s
	}
	if str(doc, "spdxVersion") != "SPDX-2.3" || str(doc, "dataLicense") != "CC0-1.0" || str(doc, "SPDXID") != "SPDXRef-DOCUMENT" {
		t.Errorf("document header wrong: %v", doc)
	}
	str(doc, "name")
	if !strings.HasPrefix(str(doc, "documentNamespace"), "https://") {
		t.Error("documentNamespace must be a URI")
	}
	ci := doc["creationInfo"].(map[string]any)
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(str(ci, "created")) {
		t.Errorf("created must be RFC 3339 UTC seconds: %v", ci["created"])
	}
	if len(ci["creators"].([]any)) == 0 || !strings.HasPrefix(ci["creators"].([]any)[0].(string), "Tool: ") {
		t.Error("creators must name a Tool:")
	}
	idRe := regexp.MustCompile(`^SPDXRef-[A-Za-z0-9.\-]+$`)
	ids := map[string]bool{"SPDXRef-DOCUMENT": true}
	pkgs := doc["packages"].([]any)
	if len(pkgs) != 4 { // root plus three
		t.Fatalf("want 4 packages, got %d", len(pkgs))
	}
	for _, p := range pkgs {
		pm := p.(map[string]any)
		id := str(pm, "SPDXID")
		if !idRe.MatchString(id) || ids[id] {
			t.Errorf("bad or duplicate SPDXID %q", id)
		}
		ids[id] = true
		str(pm, "name")
		str(pm, "downloadLocation")
		for _, k := range []string{"licenseConcluded", "licenseDeclared", "copyrightText"} {
			str(pm, k)
		}
		if _, ok := pm["filesAnalyzed"].(bool); !ok {
			t.Error("filesAnalyzed is required")
		}
	}
	// A NOASSERTION licence for the unknown one; the expression kept for the dual one.
	byName := map[string]map[string]any{}
	for _, p := range pkgs {
		byName[p.(map[string]any)["name"].(string)] = p.(map[string]any)
	}
	if byName["lodash"]["licenseDeclared"] != "NOASSERTION" {
		t.Errorf("unknown licence must be NOASSERTION: %v", byName["lodash"]["licenseDeclared"])
	}
	if byName["dual"]["licenseDeclared"] != "MIT OR Apache-2.0" {
		t.Errorf("expression lost: %v", byName["dual"]["licenseDeclared"])
	}
	if refs := byName["example.com/a"]["externalRefs"].([]any); refs[0].(map[string]any)["referenceType"] != "purl" {
		t.Error("a purl external ref is expected")
	}
	rels := doc["relationships"].([]any)
	if len(rels) == 0 {
		t.Fatal("relationships missing")
	}
	for _, r := range rels {
		rm := r.(map[string]any)
		if !ids[str(rm, "spdxElementId")] || !ids[str(rm, "relatedSpdxElement")] || str(rm, "relationshipType") == "" {
			t.Errorf("dangling relationship %v", rm)
		}
	}
	// Reproducible.
	var again bytes.Buffer
	_ = BuildSPDX(comps, SBOMOptions{Name: "shop"}).Encode(&again)
	if !bytes.Equal(buf.Bytes(), again.Bytes()) {
		t.Error("output must be deterministic")
	}
}
