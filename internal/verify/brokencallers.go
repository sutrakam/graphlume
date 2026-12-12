package verify

import (
	"context"
	"errors"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// BrokenCaller is one call into a definition whose signature changed or that
// was removed, from a file other than the one that changed.
type BrokenCaller struct {
	// Callee is the changed definition's name, and CalleeLine its line in the
	// before version.
	Callee     string
	CalleeLine int
	// Removed says the definition is gone from the after version.
	Removed bool
	// Reason is "removed" or what about the signature changed.
	Reason string
	Caller Caller
}

// noReader stands in for the reader BrokenCallers does not need: its caller
// has read both versions already.
type noReader struct{}

func (noReader) Read(context.Context, string, []byte) (SourceFacts, error) {
	return SourceFacts{}, errors.New("verify: no reader")
}

// BrokenCallers is check A (broken_callers) for one modified file whose two
// versions the caller has already read into facts: each call, at or above
// floor (never below medium), into a definition of path whose signature
// changed between before and after or that after no longer has. Callers in
// path itself are left out, as check A leaves out callers in a changed file.
// Either side not Parsed answers nothing.
func BrokenCallers(ctx context.Context, path string, before, after SourceFacts, graph IndexGraph, floor model.Confidence) ([]BrokenCaller, error) {
	var out []BrokenCaller
	v := &Verifier{reader: noReader{}, graph: graph, minConfidence: floor,
		onBroken: func(b BrokenCaller) { out = append(out, b) }}
	p := normalisePath(path)
	s := sides{change: FileChange{Path: p, Status: ChangeModified},
		before: before, after: after, beforeOK: true, afterOK: true}
	if _, err := v.checkBrokenCallers(ctx, []sides{s}, map[string]struct{}{p: {}}, &Report{}); err != nil {
		return nil, err
	}
	return out, nil
}
