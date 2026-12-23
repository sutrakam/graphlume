package pipeline

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/callableflow"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
)

// callableFlowBytes bounds the source being analysed by callableFlow at once,
// across the flowAhead workers and the resolver itself.
//
// Each analysis holds a syntax tree of its file, with node views made as it
// walks, and the workers run in the resolve phase, after the parse workers and
// on top of the graph the resolver holds: they made that phase the peak of an
// index run. Four of them on prometheus's large files held 100 MB of the
// 205 MB live heap at the peak, and the collector let the heap grow to twice
// that. A byte budget lets small files run four at once and a file near
// callableflow.MaxSourceBytes (256 KiB) run beside at most one more.
//
// MEASURED, a cold index of prometheus: Go heap at its peak 525 MB with four
// workers unbudgeted, 435 MB with two, 354 MB with one.
var callableFlowBytes = newMemBudget(callableFlowInFlightBytes)

// callableFlowInFlightBytes is callableFlowBytes's budget.
const callableFlowInFlightBytes = 2 * callableflow.MaxSourceBytes

// analyzeWithinBudget runs callableflow.Analyze on src holding its size from
// callableFlowBytes. The weight is returned however Analyze ends: flowAhead
// recovers a panic in it, and a weight kept by one would stall every later
// analysis.
func analyzeWithinBudget(lang string, src []byte) ([]callableflow.Site, error) {
	w, _ := callableFlowBytes.acquire(context.Background(), int64(len(src)))
	defer callableFlowBytes.release(w)
	return callableflow.Analyze(context.Background(), lang, src)
}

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
		sites, err := analyzeWithinBudget(fr.Language, src)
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

// returnedFunction returns the resolver hook that says which nested function a
// JavaScript or TypeScript definition returns (callableflow.ReturnedFunctions),
// or nil with no root to read from. Each file is read once per hook, however
// many calls ask about its definitions; a file the analysis cannot read, or
// runs out of budget on, answers nothing.
func returnedFunction(root string) func(language, path, def string, defLine int) (string, int, bool) {
	if root == "" {
		return nil
	}
	type key struct {
		def  string
		line int
	}
	var mu sync.Mutex
	files := map[string]map[key]callableflow.Returned{}
	return func(language, path, def string, defLine int) (string, int, bool) {
		switch language {
		case "javascript", "jsx", "typescript", "tsx":
		default:
			return "", 0, false
		}
		mu.Lock()
		byDef, seen := files[path]
		mu.Unlock()
		if !seen {
			byDef = map[key]callableflow.Returned{}
			if src, err := readRegular(root, filepath.FromSlash(path), callableflow.MaxSourceBytes); err == nil {
				if rs, err := callableflow.ReturnedFunctions(context.Background(), language, src); err == nil {
					for _, r := range rs {
						byDef[key{r.Def, r.DefLine}] = r
					}
				}
			}
			mu.Lock()
			files[path] = byDef
			mu.Unlock()
		}
		r, ok := byDef[key{def, defLine}]
		return r.Name, r.Line, ok
	}
}
