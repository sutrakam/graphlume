package slice

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/prune"
)

// SkeletonResult holds the outcome of an adaptive skeleton body-stripping slice.
type SkeletonResult struct {
	FilePath        string  `json:"file_path"`
	OriginalBytes   int     `json:"original_bytes"`
	SkeletonBytes   int     `json:"skeleton_bytes"`
	ReductionPct    float64 `json:"reduction_pct"`
	Content         string  `json:"content"`
	TruncatedBodies int     `json:"truncated_bodies"`
}

// SkeletonFile creates a signature-only, body-stripped skeleton of the file at path.
// It preserves imports, types, structs, interfaces, signatures, and docstrings
// while pruning implementation bodies to achieve a 70% to 90% token reduction.
func SkeletonFile(path string, src []byte) (*SkeletonResult, error) {
	origLen := len(src)
	if origLen == 0 {
		return &SkeletonResult{
			FilePath: path,
		}, nil
	}

	opts := prune.Options{
		KeepDocstrings: true,
		Placeholder:    "/* ... omitted */",
	}

	pruned, err := prune.PruneFileWithOptions(path, src, opts)
	if err != nil {
		return nil, fmt.Errorf("prune %s: %w", path, err)
	}

	// Count number of truncated bodies
	placeholderBytes := []byte(opts.Placeholder)
	count := bytes.Count(pruned, placeholderBytes)

	skeletonLen := len(pruned)
	var reduction float64
	if origLen > 0 {
		reduction = (1.0 - float64(skeletonLen)/float64(origLen)) * 100.0
		if reduction < 0 {
			reduction = 0
		}
	}

	return &SkeletonResult{
		FilePath:        path,
		OriginalBytes:   origLen,
		SkeletonBytes:   skeletonLen,
		ReductionPct:    reduction,
		Content:         string(pruned),
		TruncatedBodies: count,
	}, nil
}

// ValidateSyntax validates whether the skeletonized content is structurally sound.
// For Go files, it checks AST parseability.
func ValidateSyntax(path string, content string) error {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".go" {
		fset := token.NewFileSet()
		// If placeholder is within braces, Go expects valid statements or comments.
		// /* ... omitted */ inside func bodies is a comment; inside empty block func() { /* ... */ } is valid Go!
		_, err := parser.ParseFile(fset, path, content, parser.ParseComments)
		return err
	}
	return nil
}
