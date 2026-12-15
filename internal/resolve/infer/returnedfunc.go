package infer

import (
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A call through a local holding the function a factory returns
//
// `const useStore = defineStore('main', {...}); useStore()` calls the function
// defineStore returns. The call names a local, so the parser marks it
// indirect and nothing binds it by name. Where the parser also recorded the
// call that initialised the local (JavaScript and TypeScript, see
// returnedCallLanguages in internal/parse), and this pass bound that call,
// the producer's own source says what it returns when every return of its
// body is one function it declares (`function useStore() {...}; return
// useStore`): see resolve/callableflow.ReturnedFunctions. The call is bound
// to that nested function.
//
// THE EDGE RESTS ON the producer's binding and on a syntactic fact about the
// producer's body, which is not weaker than a name match; it is as confident
// as the producer's binding, and never exact.

// ruleReturnedFunction is the reason an edge bound this way carries.
const ruleReturnedFunction = "the function the call that assigned this local returns"

// callOfReturnedFunction binds an indirect call through a local to the
// nested function its producer returns. ok is false when anything is unknown.
func (r *Resolver) callOfReturnedFunction(ref registry.Reference, produced producedBy, typesNamed func(string) []registry.SymbolIndexEntry) (candidate, bool) {
	if r.opts.ReturnedFunction == nil || ref.ValueLine == 0 || produced == nil {
		return candidate{}, false
	}
	producer, ok := produced[[2]int{ref.ValueLine, ref.ValueCol}]
	if !ok || producer.entry.FilePath == "" {
		return candidate{}, false
	}
	def := producer.entry
	name, line, ok := r.opts.ReturnedFunction(def.Language, def.FilePath, def.Name, def.Line)
	if !ok {
		return candidate{}, false
	}
	var found registry.SymbolIndexEntry
	n := 0
	for _, c := range typesNamed(name) {
		if c.FilePath == def.FilePath && c.Line == line && c.Kind == string(model.KindFunction) {
			found = c
			n++
		}
	}
	if n != 1 {
		return candidate{}, false
	}
	conf := weaker(producer.confidence, model.ConfidenceHigh)
	return candidate{entry: found, confidence: conf, reason: ruleReturnedFunction + ", from " + def.Name}, true
}
