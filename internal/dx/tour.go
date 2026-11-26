package dx

import (
	"context"
	"sort"
	"strings"
)

// TourStep represents a single step in a guided architectural tour.
type TourStep struct {
	Order      int    `json:"order"`
	Layer      string `json:"layer"` // "entrypoint" | "middleware" | "service" | "repository"
	Symbol     string `json:"symbol"`
	File       string `json:"file"`
	Line       int    `json:"line"`
	Signature  string `json:"signature"`
	Confidence string `json:"confidence"`
}

// TourNode describes an input node for the tour generator.
type TourNode struct {
	Symbol     string
	File       string
	Line       int
	Signature  string
	Confidence string
	Callees    []string
}

// GenerateTour produces a cycle-safe, dependency-ordered guided tour starting
// from the specified entrypoint across architectural layers.
func GenerateTour(ctx context.Context, entrypoint string, nodes map[string]TourNode) []TourStep {
	if len(nodes) == 0 {
		return nil
	}

	visited := make(map[string]bool)
	var steps []TourStep

	// Queue for BFS layer traversal
	queue := []string{entrypoint}
	if _, exists := nodes[entrypoint]; !exists {
		// Fall back to first node if specific entrypoint not found
		for k := range nodes {
			queue = []string{k}
			break
		}
	}

	for len(queue) > 0 {
		select {
		case <-ctx.Done():
			return steps
		default:
		}

		currKey := queue[0]
		queue = queue[1:]

		if visited[currKey] {
			continue
		}
		visited[currKey] = true

		node, ok := nodes[currKey]
		if !ok {
			continue
		}

		layer := classifyLayer(node.Symbol, node.File)
		steps = append(steps, TourStep{
			Order:      len(steps) + 1,
			Layer:      layer,
			Symbol:     node.Symbol,
			File:       node.File,
			Line:       node.Line,
			Signature:  node.Signature,
			Confidence: node.Confidence,
		})

		// Sort callees for determinism
		callees := append([]string(nil), node.Callees...)
		sort.Strings(callees)

		for _, callee := range callees {
			if !visited[callee] {
				queue = append(queue, callee)
			}
		}
	}

	// Layer order weight: entrypoint (0) -> middleware (1) -> service (2) -> repository (3)
	sort.SliceStable(steps, func(i, j int) bool {
		wI := layerWeight(steps[i].Layer)
		wJ := layerWeight(steps[j].Layer)
		if wI != wJ {
			return wI < wJ
		}
		return steps[i].Order < steps[j].Order
	})

	// Re-assign 1-based order after layer sorting
	for i := range steps {
		steps[i].Order = i + 1
	}

	return steps
}

func classifyLayer(sym, path string) string {
	lower := strings.ToLower(sym + " " + path)
	switch {
	case strings.Contains(lower, "main") || strings.Contains(lower, "handler") || strings.Contains(lower, "controller") || strings.Contains(lower, "cmd/"):
		return "entrypoint"
	case strings.Contains(lower, "middleware") || strings.Contains(lower, "auth") || strings.Contains(lower, "intercept"):
		return "middleware"
	case strings.Contains(lower, "repo") || strings.Contains(lower, "store") || strings.Contains(lower, "db") || strings.Contains(lower, "dao"):
		return "repository"
	default:
		return "service"
	}
}

func layerWeight(layer string) int {
	switch layer {
	case "entrypoint":
		return 0
	case "middleware":
		return 1
	case "service":
		return 2
	case "repository":
		return 3
	default:
		return 4
	}
}
