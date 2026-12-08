//go:build embedmodel

package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// A release binary carries the model: init --all turns semantic search on
// with no terminal and no --yes, makes no request, and status says the model
// is built in.
func TestInitAllTurnsOnTheBuiltinModel(t *testing.T) {
	f := newSemFixture(t, false)
	lookupSemanticPin, semanticDefaultName = semantic.LookupPin, semantic.DefaultModelID
	pin, _ := semantic.LookupPin(semantic.DefaultModelID)
	root := f.project()

	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	if n := f.requestCount(); n != 0 {
		t.Fatalf("init --all made %d request(s) with the model built in", n)
	}
	if c := f.consent(); !c.Covers(pin.ModelID, pin.SHA256) {
		t.Fatalf("init --all did not turn semantic search on: %+v\n%s", c, out)
	}
	if !strings.Contains(out, "built into GraphLume") {
		t.Errorf("init --all does not say the model is built in:\n%s", out)
	}

	js, errOut, err := runHook(t, root, strings.NewReader(""), "--json", "semantic", "status")
	if err != nil {
		t.Fatalf("semantic status: %v\n%s", err, errOut)
	}
	var st semanticStatus
	if err := json.Unmarshal([]byte(js), &st); err != nil {
		t.Fatalf("%v\n%s", err, js)
	}
	if !st.BuiltIn || !st.Active || st.ModelFile != "" || st.Embedded == 0 {
		t.Fatalf("status with a built-in model: %+v", st)
	}

	doc, errOut, _ := runHook(t, root, strings.NewReader(""), "doctor")
	if !strings.Contains(doc, "built into this binary") || strings.Contains(doc, "not in the cache") {
		t.Fatalf("doctor with a built-in model:\n%s%s", doc, errOut)
	}
}
