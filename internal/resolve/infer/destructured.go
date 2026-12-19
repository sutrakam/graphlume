package infer

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A call of a name destructured from a call's result
//
// `const { updateUser } = useUserStore(); updateUser(u)` calls the member
// updateUser of what useUserStore returns: a Pinia setup store, a Vue or
// React composable, a factory returning its inner functions. The call names
// a module-local const, so a module's bare-name rule (shaped.go, bareByName)
// rightly binds it to no other module's function, and the parser marks it
// (parse.DestructuredCallSuffix) with the call that made the value.
//
// Where this pass bound that call, the member is the one function of that
// name declared in the producer's own file. The edge is medium at most: the
// file declaring it is evidence, but that the producer returns it under that
// name is the convention, not read.

// destructuredCallSuffix is parse.DestructuredCallSuffix followed by the
// indirect suffix the parser always writes after it.
const destructuredCallSuffix = ".destructured" + indirectCallSuffix

// ruleDestructuredMember is the reason an edge bound this way carries.
const ruleDestructuredMember = "the member destructured, under its own name, from the result of the call that made it"

// callOfDestructuredMember binds a call of a destructured name to the one
// function of that name the producer's file declares.
func (r *Resolver) callOfDestructuredMember(ref registry.Reference, produced producedBy, typesNamed func(string) []registry.SymbolIndexEntry) (candidate, bool) {
	if !strings.HasSuffix(ref.Kind, destructuredCallSuffix) || ref.ValueLine == 0 || produced == nil {
		return candidate{}, false
	}
	producer, ok := produced[[2]int{ref.ValueLine, ref.ValueCol}]
	if !ok || producer.entry.FilePath == "" {
		return candidate{}, false
	}
	var found registry.SymbolIndexEntry
	n := 0
	for _, c := range typesNamed(ref.Name) {
		if c.FilePath == producer.entry.FilePath && (c.Kind == string(model.KindFunction) || c.Kind == string(model.KindMethod)) {
			found = c
			n++
		}
	}
	if n != 1 {
		return candidate{}, false
	}
	return candidate{entry: found, confidence: weaker(producer.confidence, model.ConfidenceMedium),
		reason: ruleDestructuredMember + ", " + producer.entry.Name}, true
}
