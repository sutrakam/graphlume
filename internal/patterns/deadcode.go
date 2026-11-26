package patterns

import (
	"context"
	"strings"
)

// Bitset represents a dense, memory-efficient set of integer symbol IDs.
// A 1,000,000 symbol repository requires less than 2MB of memory (1,000,000 / 64 * 8 bytes ≈ 125 KB).
type Bitset []uint64

// NewBitset initializes a bitset capable of holding up to maxID.
func NewBitset(maxID int64) Bitset {
	if maxID <= 0 {
		return make(Bitset, 1)
	}
	words := int((maxID / 64) + 1)
	return make(Bitset, words)
}

// Set marks the id as present in the bitset.
func (b *Bitset) Set(id int64) {
	if id < 0 {
		return
	}
	wordIdx := int(id / 64)
	bitIdx := uint(id % 64)
	if wordIdx >= len(*b) {
		newB := make(Bitset, wordIdx+1)
		copy(newB, *b)
		*b = newB
	}
	(*b)[wordIdx] |= (1 << bitIdx)
}

// Has checks if the id is present in the bitset.
func (b Bitset) Has(id int64) bool {
	if id < 0 {
		return false
	}
	wordIdx := int(id / 64)
	if wordIdx >= len(b) {
		return false
	}
	bitIdx := uint(id % 64)
	return (b[wordIdx] & (1 << bitIdx)) != 0
}

// SymbolMeta holds metadata for reachability and deprecation analysis.
type SymbolMeta struct {
	ID           int64
	Name         string
	FilePath     string
	Kind         string
	IsExported   bool
	IsRoot       bool // main, HTTP/gRPC handler, CLI command, test
	DocComment   string
	IsReachable  bool
	IsDeprecated bool
}

// CallEdge represents a directed call relationship from CallerID to CalleeID.
type CallEdge struct {
	CallerID int64
	CalleeID int64
}

// AnalyzeDeadCode performs a dense-bitset BFS reachability traversal from verified root symbols.
// It also checks for @deprecated or Deprecated: annotations in docstrings.
func AnalyzeDeadCode(ctx context.Context, symbols []SymbolMeta, edges []CallEdge) []SymbolMeta {
	if len(symbols) == 0 {
		return nil
	}

	var maxID int64
	symMap := make(map[int64]int, len(symbols))
	for i, s := range symbols {
		if s.ID > maxID {
			maxID = s.ID
		}
		symMap[s.ID] = i
	}

	// Build adjacency list for caller -> callee
	adj := make(map[int64][]int64)
	for _, e := range edges {
		adj[e.CallerID] = append(adj[e.CallerID], e.CalleeID)
	}

	visited := NewBitset(maxID)
	queue := make([]int64, 0, len(symbols)/4)

	// Enqueue all roots (entrypoints, exported library symbols, and tests)
	for _, s := range symbols {
		if s.IsRoot || s.IsExported || isRootHeuristic(s) {
			visited.Set(s.ID)
			queue = append(queue, s.ID)
		}
	}

	// BFS traversal
	head := 0
	for head < len(queue) {
		select {
		case <-ctx.Done():
			break
		default:
		}

		curr := queue[head]
		head++

		for _, next := range adj[curr] {
			if !visited.Has(next) {
				visited.Set(next)
				queue = append(queue, next)
			}
		}
	}

	// Construct results
	results := make([]SymbolMeta, len(symbols))
	for i, s := range symbols {
		s.IsReachable = visited.Has(s.ID)
		s.IsDeprecated = isDeprecatedDoc(s.DocComment)
		results[i] = s
	}

	return results
}

func isRootHeuristic(s SymbolMeta) bool {
	lowerName := strings.ToLower(s.Name)
	if lowerName == "main" || strings.HasPrefix(lowerName, "test") || strings.HasSuffix(lowerName, "handler") {
		return true
	}
	if strings.HasSuffix(s.FilePath, "_test.go") {
		return true
	}
	return false
}

func isDeprecatedDoc(doc string) bool {
	if doc == "" {
		return false
	}
	return strings.Contains(doc, "@deprecated") ||
		strings.Contains(doc, "Deprecated:") ||
		strings.Contains(doc, "DEPRECATED:")
}
