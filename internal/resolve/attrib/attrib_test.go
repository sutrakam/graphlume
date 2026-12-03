package attrib

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestOnlyADirectHitIsExact(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	cases := []struct {
		m    Match
		want model.Confidence
	}{
		{ByLineAndName, model.ConfidenceExact},
		{BySymbol, model.ConfidenceExact},
		{ByLine, model.ConfidenceHigh},
		{ByName, model.ConfidenceHigh},
		{ByEnclosing, model.ConfidenceHigh},
		{ByFileAnchor, model.ConfidenceHigh},
	}
	for _, c := range cases {
		if got := Confidence(model.ConfidenceExact, c.m); got != c.want {
			t.Errorf("%s: %s, want %s", c.m, got, c.want)
		}
	}
	if got := Confidence(model.ConfidenceMedium, ByEnclosing); got != model.ConfidenceMedium {
		t.Errorf("a weaker confidence was raised: %s", got)
	}
}

func TestMappingIsExactWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	if got := Confidence(model.ConfidenceExact, ByEnclosing); got != model.ConfidenceExact {
		t.Fatalf("%s, want exact: the switch is off", got)
	}
}
