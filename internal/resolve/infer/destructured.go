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

// ruleProducerMember is the reason an edge bound by memberOfProducerFile
// carries.
const ruleProducerMember = "the member of that name the file of the call that assigned the receiver declares"

// producerMemberLanguages are the script languages memberOfProducerFile reads.
var producerMemberLanguages = map[string]bool{
	"javascript": true, "typescript": true, "tsx": true, "jsx": true, "vue": true, "svelte": true, "astro": true,
}

// memberOfProducerFile binds a call on a script value assigned once from a
// call whose definition states no return type (`const userStore =
// useUserStore(); userStore.updateUser(u)`, a Pinia store, a composable, a
// factory) to the one function or method of the call's name declared in the
// producer's own file: the store's action, the composable's inner function.
// It is the destructured rule above for the value kept whole, and as sure:
// medium at most, never more than the producer's own binding.
func (c call) memberOfProducerFile() (decision, bool) {
	if !producerMemberLanguages[c.spec.Name] || c.ref.ValueLine == 0 || c.produced == nil || c.typesNamed == nil {
		return decision{}, false
	}
	producer, ok := c.produced[[2]int{c.ref.ValueLine, c.ref.ValueCol}]
	if !ok || producer.entry.FilePath == "" || producer.entry.ReturnType != "" {
		return decision{}, false
	}
	var found registry.SymbolIndexEntry
	n := 0
	for _, s := range c.typesNamed(c.ref.Name) {
		if s.FilePath == producer.entry.FilePath && s.ID != producer.entry.ID &&
			(s.Kind == string(model.KindFunction) || s.Kind == string(model.KindMethod)) {
			found = s
			n++
		}
	}
	if n != 1 {
		return decision{}, false
	}
	return bound(candidate{entry: found, confidence: weaker(producer.confidence, model.ConfidenceMedium),
		reason: ruleProducerMember + ", " + producer.entry.Name}), true
}
