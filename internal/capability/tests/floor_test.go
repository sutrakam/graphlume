package tests

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestTestsFloorIsMediumByDefault(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	if got := (Options{}).withDefaults().MinConfidence; got != model.ConfidenceMedium {
		t.Fatalf("default MinConfidence = %q, want medium", got)
	}
	if got := (Options{MinConfidence: model.ConfidenceLow}).withDefaults().MinConfidence; got != model.ConfidenceLow {
		t.Fatalf("an explicit low was overridden: %q", got)
	}
	engine.SetEdgeCorrectness(false)
	if got := (Options{}).withDefaults().MinConfidence; got != "" {
		t.Fatalf("switch off: default MinConfidence = %q, want unset", got)
	}
}
