package telemetry

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// SymbolSignal captures operational risk for a symbol.
type SymbolSignal struct {
	Symbol           string  `json:"symbol"`
	VolumeNorm       float64 `json:"volume_norm"` // [0,1]
	ErrorRateNorm    float64 `json:"error_norm"`  // [0,1]
	ChurnNorm        float64 `json:"churn_norm"`  // [0,1]
	RuntimeRiskScore float64 `json:"runtime_risk_score"`
	RiskTier         string  `json:"risk_tier"` // "normal" | "elevated" | "critical"
}

// ComputeRiskScore calculates R(s) = 0.45*V + 0.35*E + 0.20*C and assigns tier.
func ComputeRiskScore(volNorm, errNorm, churnNorm float64) (score float64, tier string) {
	clamp := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	score = 0.45*clamp(volNorm) + 0.35*clamp(errNorm) + 0.20*clamp(churnNorm)
	switch {
	case score >= 0.75:
		tier = "critical"
	case score >= 0.40:
		tier = "elevated"
	default:
		tier = "normal"
	}
	return score, tier
}

// IngestCSV parses symbol,volume_norm,error_norm,churn_norm rows.
func IngestCSV(r io.Reader) ([]SymbolSignal, error) {
	cr := csv.NewReader(r)
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	var out []SymbolSignal
	for i, row := range rows {
		if len(row) < 4 {
			continue
		}
		if i == 0 && strings.EqualFold(strings.TrimSpace(row[0]), "symbol") {
			continue
		}
		v, _ := strconv.ParseFloat(strings.TrimSpace(row[1]), 64)
		e, _ := strconv.ParseFloat(strings.TrimSpace(row[2]), 64)
		c, _ := strconv.ParseFloat(strings.TrimSpace(row[3]), 64)
		score, tier := ComputeRiskScore(v, e, c)
		out = append(out, SymbolSignal{
			Symbol:           strings.TrimSpace(row[0]),
			VolumeNorm:       v,
			ErrorRateNorm:    e,
			ChurnNorm:        c,
			RuntimeRiskScore: score,
			RiskTier:         tier,
		})
	}
	return out, nil
}
