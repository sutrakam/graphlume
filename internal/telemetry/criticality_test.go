package telemetry

import (
	"strings"
	"testing"
)

func TestCriticalityIngestionAndTiers(t *testing.T) {
	csvData := `symbol,volume_norm,error_norm,churn_norm
ProcessPayment,0.9,0.9,0.8
ValidateInput,0.5,0.4,0.5
FormatDate,0.1,0.0,0.1
`
	sigs, err := IngestCSV(strings.NewReader(csvData))
	if err != nil {
		t.Fatalf("IngestCSV: %v", err)
	}
	if len(sigs) != 3 {
		t.Fatalf("expected 3 signals, got %d", len(sigs))
	}
	if sigs[0].RiskTier != "critical" {
		t.Fatalf("expected ProcessPayment critical, got %+v", sigs[0])
	}
	if sigs[1].RiskTier != "elevated" {
		t.Fatalf("expected ValidateInput elevated, got %+v", sigs[1])
	}
	if sigs[2].RiskTier != "normal" {
		t.Fatalf("expected FormatDate normal, got %+v", sigs[2])
	}
}
