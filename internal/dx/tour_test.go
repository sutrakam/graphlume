package dx

import (
	"context"
	"testing"
)

func TestTourExecutionOrderAndCycles(t *testing.T) {
	// Setup graph with cycle: Main -> AuthMW -> UserService -> UserRepo -> UserService (cycle)
	nodes := map[string]TourNode{
		"Main": {
			Symbol:     "main",
			File:       "cmd/server/main.go",
			Line:       15,
			Signature:  "func main()",
			Confidence: "exact",
			Callees:    []string{"AuthMW"},
		},
		"AuthMW": {
			Symbol:     "AuthMiddleware",
			File:       "internal/mw/auth.go",
			Line:       22,
			Signature:  "func AuthMiddleware(next http.Handler) http.Handler",
			Confidence: "exact",
			Callees:    []string{"UserService"},
		},
		"UserService": {
			Symbol:     "CreateUser",
			File:       "internal/user/service.go",
			Line:       40,
			Signature:  "func (s *Service) CreateUser(u User) error",
			Confidence: "exact",
			Callees:    []string{"UserRepo"},
		},
		"UserRepo": {
			Symbol:     "SaveUser",
			File:       "internal/user/repo.go",
			Line:       80,
			Signature:  "func (r *Repo) SaveUser(u User) error",
			Confidence: "exact",
			Callees:    []string{"UserService"}, // Intentional cycle back
		},
	}

	steps := GenerateTour(context.Background(), "Main", nodes)
	if len(steps) != 4 {
		t.Fatalf("expected 4 steps without cycle blowup, got %d", len(steps))
	}

	// Verify layer sequence: entrypoint -> middleware -> service -> repository
	expectedLayers := []string{"entrypoint", "middleware", "service", "repository"}
	for i, step := range steps {
		if step.Layer != expectedLayers[i] {
			t.Errorf("step %d: expected layer %s, got %s (symbol: %s)", i, expectedLayers[i], step.Layer, step.Symbol)
		}
	}
}
