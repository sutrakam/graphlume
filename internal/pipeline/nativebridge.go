package pipeline

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/bridges"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
)

// maxBridgeBytes bounds one source file read for native-module links.
const maxBridgeBytes = 2 << 20

// nativeBridge returns the resolver hook that links JS/TS native-module calls
// to the native methods that serve them, or nil when the run holds no native
// export (nothing to link) or no root to read from. Native files are read once,
// on the first JS/TS file asked about.
func nativeBridge(root string, paths []string) func(fr registry.FileRefs) []infer.NativeLink {
	if root == "" {
		return nil
	}
	var native []string
	for _, p := range paths {
		switch strings.ToLower(path.Ext(p)) {
		case ".m", ".mm", ".h", ".swift", ".kt", ".kts", ".java":
			native = append(native, p)
		}
	}
	if len(native) == 0 {
		return nil
	}
	var exports []bridges.Export
	loaded := false
	return func(fr registry.FileRefs) []infer.NativeLink {
		if !loaded {
			loaded = true
			for _, p := range native {
				if src, err := readRegular(root, filepath.FromSlash(p), maxBridgeBytes); err == nil {
					exports = append(exports, bridges.Exports(p, src)...)
				}
			}
		}
		if len(exports) == 0 {
			return nil
		}
		src, err := readRegular(root, filepath.FromSlash(fr.Path), maxBridgeBytes)
		if err != nil {
			return nil
		}
		var out []infer.NativeLink
		for _, e := range bridges.Link(bridges.Calls(fr.Path, src), exports) {
			out = append(out, infer.NativeLink{Line: e.From.Line, Path: e.To.File, Method: e.To.Method})
		}
		return out
	}
}
