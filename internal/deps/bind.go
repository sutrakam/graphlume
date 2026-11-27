package deps

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Call is one call in repository source that did not bind inside the
// repository, with the imports of its file: the evidence for which
// dependency's symbol it names.
type Call struct {
	Language     string
	File         string
	Line         int
	Name         string
	Receiver     string
	ReceiverKind string
	Imports      []ImportBinding
}

// ImportBinding is one import of a file as the index records it: the path as
// written and the alias, which is "" for a plain import, a local name for a
// renamed or namespace import, ".Name" for a name imported from the module
// and ".Local=Name" for one imported under another name.
type ImportBinding struct {
	Path  string
	Alias string
}

// Binding is the dependency symbol a call names, read off its receiver and
// its file's imports. It is a lexical reading: the receiver is the name an
// import binds, which is not a compiler's proof that the call reaches the
// symbol.
type Binding struct {
	Key PackageKey
	// Symbol is the name to look up: Name, or Container.Name for a method
	// called on a type the source states.
	Symbol string
}

// Bind reads which dependency symbol a call names, if its receiver (or, for
// a bare call, its name) is bound by one of its file's imports.
func Bind(c Call) (Binding, bool) {
	eco := EcosystemOfLanguage(c.Language)
	if eco == "" {
		return Binding{}, false
	}
	for _, imp := range c.Imports {
		pkg := PackageOf(eco, imp.Path)
		if pkg == "" {
			continue
		}
		key := PackageKey{eco, pkg}
		if sym, ok := bindOne(eco, c, imp); ok {
			return Binding{Key: key, Symbol: sym}, true
		}
	}
	return Binding{}, false
}

// bindOne reads the symbol a call names through one import.
func bindOne(eco string, c Call, imp ImportBinding) (string, bool) {
	local, imported, named := strings.Cut(strings.TrimPrefix(imp.Alias, "."), "=")
	if strings.HasPrefix(imp.Alias, ".") {
		// A name imported from the module: `from m import X as L`,
		// `import { X as L } from "m"`.
		if !named {
			imported = local
		}
		switch {
		case c.ReceiverKind == "bare" && c.Name == local:
			return imported, true
		case c.ReceiverKind == "name" && c.Receiver == local:
			return imported + "." + c.Name, true
		}
		return "", false
	}
	binding := imp.Alias
	if binding == "" {
		switch eco {
		case EcosystemGo:
			binding = goPackageName(imp.Path)
		case EcosystemPyPI:
			binding = imp.Path
		default:
			return "", false // `import "x"` binds no name
		}
	}
	if eco == EcosystemGo && (binding == "_" || binding == ".") {
		return "", false // a blank or dot import binds no qualifier
	}
	switch c.ReceiverKind {
	case "name", "path", "scope":
		if c.Receiver == binding {
			return c.Name, true
		}
	case "type":
		if typ, ok := strings.CutPrefix(c.Receiver, binding+"."); ok && !strings.Contains(typ, ".") {
			return typ + "." + c.Name, true
		}
	}
	return "", false
}

var goMajorSuffix = regexp.MustCompile(`^v[0-9]+$`)

// goPackageName is the name a Go import binds when it is not renamed: the
// last path element, skipping a /vN major version suffix and dropping a
// gopkg.in ".vN". A package whose clause differs from its directory
// (go-yaml's "yaml") binds another name, which a lookup by this one misses.
func goPackageName(p string) string {
	base := path.Base(p)
	if goMajorSuffix.MatchString(base) && path.Dir(p) != "." {
		base = path.Base(path.Dir(p))
	}
	if i := strings.Index(base, ".v"); i > 0 && goMajorSuffix.MatchString(base[i+1:]) {
		base = base[:i]
	}
	return strings.TrimPrefix(base, "go-")
}

// CitedSignature is a dependency signature for calls a context pack cites.
type CitedSignature struct {
	Ecosystem string
	Package   string
	Version   string
	Symbol    Symbol
	// Sites are the cited calls that name it, as "file:line", sorted.
	Sites []string
}

// Signatures looks up the dependency symbols that calls name. It reads
// deps.db and, with LazyFill, queues a background fill of the packages it
// found nothing for; notes say what is incomplete. At most limit signatures
// are returned, in (ecosystem, package, symbol) order.
func (s *Service) Signatures(ctx context.Context, calls []Call, limit int) ([]CitedSignature, []string, error) {
	type want struct {
		b     Binding
		sites map[string]bool
	}
	wants := map[Binding]*want{}
	for _, c := range calls {
		b, ok := Bind(c)
		if !ok {
			continue
		}
		w := wants[b]
		if w == nil {
			w = &want{b: b, sites: map[string]bool{}}
			wants[b] = w
		}
		w.sites[fmt.Sprintf("%s:%d", c.File, c.Line)] = true
	}
	order := make([]Binding, 0, len(wants))
	for b := range wants {
		order = append(order, b)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if a.Key != b.Key {
			return lessKey(a.Key.Ecosystem, a.Key.ImportPath, b.Key.Ecosystem, b.Key.ImportPath)
		}
		return a.Symbol < b.Symbol
	})

	var out []CitedSignature
	var notes []string
	unfilled := map[PackageKey]bool{}
	absent := 0
	for _, b := range order {
		ans, err := s.Lookup(ctx, Request{Ecosystem: b.Key.Ecosystem, Package: b.Key.ImportPath, Symbol: b.Symbol, Limit: 3})
		if err != nil {
			return nil, nil, err
		}
		if ans.Result.Status != StatusFound {
			unfilled[b.Key] = true
			continue
		}
		if len(ans.Result.Symbols) == 0 {
			absent++
			continue
		}
		sites := make([]string, 0, len(wants[b].sites))
		for site := range wants[b].sites {
			sites = append(sites, site)
		}
		sort.Strings(sites)
		for _, sym := range ans.Result.Symbols {
			if len(out) >= limit {
				notes = append(notes, fmt.Sprintf("More dependency signatures were cited than the %d attached; ask the dependency tool for the rest.", limit))
				return out, notes, nil
			}
			sym.Confidence = model.ConfidenceHigh
			out = append(out, CitedSignature{Ecosystem: b.Key.Ecosystem, Package: b.Key.ImportPath,
				Version: ans.Result.Package.Version, Symbol: sym, Sites: sites})
		}
	}
	if len(unfilled) > 0 {
		names := make([]string, 0, len(unfilled))
		for _, k := range sortedPackageKeys(unfilled) {
			names = append(names, k.ImportPath)
		}
		note := fmt.Sprintf("INCOMPLETE: the cited calls into %s have no signatures here: deps.db has not filled %s at the pinned version.",
			strings.Join(names, ", "), plural(len(names), "that package", "those packages"))
		if s.opts.LazyFill {
			note += " A fill is running in the background; ask again for them."
		} else {
			note += " Run 'graphlume deps warm' to fill it."
		}
		notes = append(notes, note)
	}
	if absent > 0 {
		notes = append(notes, fmt.Sprintf("%d cited call(s) name a symbol the stored package does not declare under that name; "+
			"the receiver may be a type the source does not state, so this is not proof the call is wrong.", absent))
	}
	return out, notes, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
