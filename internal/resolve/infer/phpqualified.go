package infer

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// isPHPQualified reports whether a receiver is a PHP class name written with a
// namespace separator, as the parser records `new Http\Request()`,
// `Http\Utils::modify()` and `\App\Query::build()` (internal/parse,
// phpQualifiedShape).
func isPHPQualified(c call, receiver string) bool {
	return c.spec.Name == "php" && strings.Contains(receiver, `\`)
}

// phpQualifiedType identifies the class a PHP name written with a namespace
// denotes. PHP resolves such a name with no search at all:
//
//   - `\A\B\C` is fully qualified: the class C of the namespace A\B;
//   - `namespace\B\C` is relative to the file's own namespace;
//   - `B\C`, where a `use A\B;` (or `use X as B;`) names B, is A\B\C;
//   - any other `B\C` is the file's namespace followed by B\C.
//
// The class is then the type of that name in a file that declares that
// namespace, or, where no file does, in the file Composer's PSR-4 map puts the
// class in. found is false when neither holds; known is true when several
// files of that namespace declare it.
func (r *Resolver) phpQualifiedType(c call, written string) (t typeRef, found, known bool) {
	rooted := strings.HasPrefix(written, `\`)
	parts := strings.Split(strings.TrimPrefix(written, `\`), `\`)
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return typeRef{}, false, false
	}
	name := parts[len(parts)-1]
	var ns []string
	switch {
	case rooted:
		ns = parts[:len(parts)-1]
	case strings.EqualFold(parts[0], "namespace"):
		ns = append(phpFileNamespace(c), parts[1:len(parts)-1]...)
	default:
		if used, ok := phpUsed(c, parts[0]); ok {
			ns = append(used, parts[1:len(parts)-1]...)
		} else {
			ns = append(phpFileNamespace(c), parts[:len(parts)-1]...)
		}
	}
	if len(ns) == 0 {
		// A class of the global namespace. The index records a namespace for
		// a file, not its absence, so nothing here is known to be in it.
		return typeRef{}, false, false
	}
	lookup := func(n string) []registry.SymbolIndexEntry {
		if c.typesNamed != nil {
			return c.typesNamed(n)
		}
		return c.symbols[n]
	}
	nsName := strings.Join(ns, `\`)
	declares := map[int64]bool{}
	for _, s := range lookup(nsName) {
		if s.Kind == string(model.KindPackage) && s.Language == "php" {
			declares[s.FileID] = true
		}
	}
	var types []registry.SymbolIndexEntry
	for _, s := range lookup(name) {
		if isTypeKind(s.Kind) && isModuleLevel(s) && declares[s.FileID] {
			types = append(types, s)
		}
	}
	if len(types) == 0 {
		if targets := r.layout.PSR4Targets(c.fr.Path, strings.Join(append(ns[:len(ns):len(ns)], name), ".")); len(targets) > 0 {
			for _, s := range lookup(name) {
				if isTypeKind(s.Kind) && isModuleLevel(s) && psr4Has(targets, s.FilePath) {
					types = append(types, s)
				}
			}
		}
	}
	if len(types) == 0 {
		return typeRef{}, false, false
	}
	files := map[int64]bool{}
	for _, s := range types {
		files[s.FileID] = true
	}
	if len(files) > 1 {
		return typeRef{}, false, true
	}
	first := types[0]
	for _, s := range types[1:] {
		if declaredBefore(s, first) {
			first = s
		}
	}
	qual, _ := strings.CutPrefix(first.FQN, first.FilePath+":")
	return typeRef{name: name, fileID: first.FileID, filePath: first.FilePath, qual: qual, strong: true}, true, true
}

// phpFileNamespace is the namespace the file declares, split on its
// separator, or nil for a file in the global namespace. A file that declares
// several takes the one in force at the call.
func phpFileNamespace(c call) []string {
	var ns string
	for _, s := range c.fr.Symbols {
		if s.Kind != string(model.KindPackage) {
			continue
		}
		if s.StartLine > c.ref.Line && ns != "" {
			break
		}
		ns = s.Name
	}
	if ns == "" {
		return nil
	}
	return strings.Split(strings.Trim(ns, `\`), `\`)
}

// phpUsed returns the namespace path a `use` declaration binds to the first
// segment of a qualified name: `use GuzzleHttp\Psr7;` binds Psr7 to
// GuzzleHttp\Psr7, and `use App\Http as H;` binds H to App\Http.
func phpUsed(c call, head string) ([]string, bool) {
	for _, e := range c.imports.imports {
		bound := e.alias
		if bound == "" {
			bound = lastRawSegment(e.raw)
		}
		if strings.EqualFold(bound, head) && e.raw != "" {
			return strings.Split(e.raw, "."), true
		}
	}
	return nil, false
}

// callPHPQualified binds a call on a class written with its namespace:
// `Http\Utils::modify()` to the member, `new Http\Request()` to the class. A
// name that identifies no class here is left to the rule that read it before:
// a member of the call's name, at low, for a static call, and nothing for a
// construction.
func (r *Resolver) callPHPQualified(c call, stats *Stats) decision {
	t, found, known := r.phpQualifiedType(c, c.ref.Receiver)
	if isConstruction(c.ref.Kind) {
		if !found || t.name != c.ref.Name {
			if known {
				return ambiguousCall
			}
			return unresolvedCall
		}
		if d, ok := r.constructs(c, t); ok {
			return d
		}
		return unresolvedCall
	}
	if !found {
		if known {
			return ambiguousCall
		}
		return r.memberByName(c, model.ConfidenceLow, stats)
	}
	if d, ok := c.bindMember(t, ruleNamedType); ok {
		return d
	}
	return r.inherit(c, t, false, unresolvedCall, stats)
}

// deferNamedAncestor parks a PHP call whose receiver is named after a class
// that does not itself declare the member — `$request->getHeaderLine()`,
// where Request takes getHeaderLine from a trait it uses — for the ancestry
// pass to find the member on that class's supertypes or traits, and reports
// whether it did. The name is the same evidence the named-after-type rule
// reads; the pass binds a receiver token at medium for one level up and low
// beyond (inheritedConfidence), never at high.
//
// PHP only: its variables state no type, so a name is all the parser leaves,
// and the language's tests measured the named-after-type rule (calltraits.go).
func (r *Resolver) deferNamedAncestor(c call, hint string, stats *Stats) bool {
	if c.spec.Name != "php" || c.producerStatesType || r.ancestry == nil || len(r.deferred) >= MaxDeferred {
		return false
	}
	class := strings.ToUpper(hint[:1]) + hint[1:]
	if c.typesNamed != nil {
		// The file need not name the class anywhere: load it.
		c.typesNamed(class)
	}
	t, found, _ := r.typeNamed(c, class)
	if !found {
		return false
	}
	d := deferredRef{
		refID:    c.ref.ID,
		name:     c.ref.Name,
		kind:     c.ref.Kind,
		receiver: t.name,
		spec:     c.spec,
		filePath: c.fr.Path,
		line:     c.ref.Line,
		col:      c.ref.Col,
	}
	d.srcID, d.hasSrc = callerAt(c.fr, c.ref.Line, c.ref.Col)
	r.park(d)
	stats.Deferred++
	return true
}

// phpSelfConstruction binds what `new self()` and `new static()` build, and the
// calls on a variable assigned one: the class the call is written in. `static`
// is the class the method was called on, which is this one or a subclass of
// it; its members are this class's unless a subclass overrides them, which is
// what a call on `$this` assumes too.
func (r *Resolver) phpSelfConstruction(c call, stats *Stats) (decision, bool) {
	if c.spec.Name != "php" {
		return decision{}, false
	}
	switch {
	case isConstruction(c.ref.Kind) && (c.ref.Name == "self" || c.ref.Name == "static"):
		t, ok := c.enclosingType()
		if !ok {
			return unresolvedCall, true
		}
		if c.typesNamed != nil {
			c.typesNamed(t.name)
		}
		if d, ok := r.constructs(c, t); ok {
			return d, true
		}
		return unresolvedCall, true
	case c.ref.ReceiverKind == model.ReceiverType && (c.ref.Receiver == "self" || c.ref.Receiver == "static"):
		c.ref.ReceiverKind = model.ReceiverSelf
		return r.callSelf(c, stats), true
	}
	return decision{}, false
}
