package slice

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

const sampleGoCode = `package payment

import (
	"context"
	"fmt"
	"time"
)

// Service processes payments.
type Service struct {
	gateway string
	timeout time.Duration
}

// ProcessCharge authorizes and captures a credit card transaction.
func (s *Service) ProcessCharge(ctx context.Context, amount int64, currency string) (string, error) {
	if amount <= 0 {
		return "", fmt.Errorf("invalid amount: %d", amount)
	}
	if currency == "" {
		return "", fmt.Errorf("currency required")
	}
	// Simulate lengthy payment processing logic
	txID := fmt.Sprintf("tx_%d", time.Now().UnixNano())
	for i := 0; i < 10; i++ {
		fmt.Printf("step %d\n", i)
	}
	return txID, nil
}

// Refund reverses a previous charge.
func (s *Service) Refund(ctx context.Context, txID string) error {
	if txID == "" {
		return fmt.Errorf("empty txID")
	}
	return nil
}
`

func TestSkeletonReductionRatio(t *testing.T) {
	res, err := SkeletonFile("payment/service.go", []byte(sampleGoCode))
	if err != nil {
		t.Fatalf("SkeletonFile failed: %v", err)
	}

	if res.TruncatedBodies < 2 {
		t.Fatalf("expected at least 2 truncated bodies, got %d", res.TruncatedBodies)
	}

	// We expect significant token reduction
	if res.ReductionPct < 30.0 { // sample is small, but bodies are stripped
		t.Errorf("expected reduction > 30%% on small fixture, got %.2f%%", res.ReductionPct)
	}

	// Verify signatures and comments are preserved
	if !strings.Contains(res.Content, "ProcessCharge(ctx context.Context, amount int64, currency string)") {
		t.Errorf("ProcessCharge signature missing from skeleton:\n%s", res.Content)
	}
	if !strings.Contains(res.Content, "// Service processes payments.") {
		t.Errorf("doc comment missing from skeleton")
	}
	if strings.Contains(res.Content, "Simulate lengthy payment processing logic") {
		t.Errorf("implementation body comments/logic leaked into skeleton")
	}
}

func TestSkeletonPreservesValidSyntax(t *testing.T) {
	res, err := SkeletonFile("payment/service.go", []byte(sampleGoCode))
	if err != nil {
		t.Fatalf("SkeletonFile failed: %v", err)
	}

	if _, err := parser.ParseFile(token.NewFileSet(), res.FilePath, res.Content, parser.ParseComments); err != nil {
		t.Fatalf("skeleton output must parse as valid Go: %v\nContent:\n%s", err, res.Content)
	}
}

func BenchmarkSkeletonSlicing(b *testing.B) {
	data := []byte(sampleGoCode)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := SkeletonFile("service.go", data)
		if err != nil {
			b.Fatal(err)
		}
	}
}
