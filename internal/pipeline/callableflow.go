package pipeline

import (
	"context"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/callableflow"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
)

// callableFlow returns the resolver hook that follows a file's named functions
// used as values to the calls made through them (resolve/callableflow), or nil
// with no root to read from. A file the analysis does not read, cannot read,
// or runs out of budget on gives no site.
func callableFlow(root string) func(fr registry.FileRefs) []infer.CallableSite {
	if root == "" {
		return nil
	}
	return func(fr registry.FileRefs) []infer.CallableSite {
		if !callableflow.Supported(fr.Language) {
			return nil
		}
		src, err := readRegular(root, filepath.FromSlash(fr.Path), callableflow.MaxSourceBytes)
		if err != nil {
			return nil
		}
		sites, err := callableflow.Analyze(context.Background(), fr.Language, src)
		if err != nil {
			return nil
		}
		out := make([]infer.CallableSite, 0, len(sites))
		for _, s := range sites {
			out = append(out, infer.CallableSite{Line: s.Line, Target: s.Target, TargetLine: s.TargetLine})
		}
		return out
	}
}
