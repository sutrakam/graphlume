// Package analyze turns one parsed file into API and database facts.
//
// It sits between parse and the registry: parse says what symbols a file
// declares, and this says what those symbols EXPOSE and what data they TOUCH.
// The two extractors underneath (analyze/api, analyze/db) are pure functions
// over text; this package is where their output is attached to the symbol table
// so it can become graph nodes and edges.
//
// # Why attribution happens here
//
// A SQL statement is only useful if you know which function ran it. "The
// repository touches `transactions`" is nearly worthless; "TransactionRepository.save
// writes `transactions`" is the answer to a real question. The attribution is
// line containment against the file's own symbols — the innermost definition
// whose range covers the statement — which is the same rule internal/resolve
// uses for references, and for the same reason: it is the one relationship the
// source states directly rather than implying.
//
// # Endpoints and tables are symbols
//
// Not a side table. An endpoint is a node in the same graph as the handler it
// dispatches to, and a table is a node in the same graph as the method that
// writes it, because the questions worth asking cross those boundaries: "what
// does this endpoint eventually write?" is a traversal, and it is only a
// traversal if endpoints, functions and tables are all nodes.
package analyze

import (
	"github.com/sutrakam/graphlume/internal/capability"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	cfg "github.com/sutrakam/graphlume/internal/analyze/config"
	"github.com/sutrakam/graphlume/internal/analyze/db"
	"github.com/sutrakam/graphlume/internal/analyze/deps"
	"github.com/sutrakam/graphlume/internal/analyze/doclink"
	"github.com/sutrakam/graphlume/internal/analyze/events"
	"github.com/sutrakam/graphlume/internal/analyze/generated"
	"github.com/sutrakam/graphlume/internal/analyze/openapi"
	"github.com/sutrakam/graphlume/internal/arch/adr"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Result is everything one file contributed beyond its ordinary symbols.
type Result struct {
	// Symbols are the endpoint and table nodes this file declares. They carry
	// negative placeholder ids, matching the contract registry.ReplaceFile
	// defines for symbols that do not exist yet.
	Symbols []model.Symbol

	// Exposures are endpoint -> handler relationships. Both ends are in this
	// file, so they resolve without a second pass.
	Exposures []Exposure

	// Accesses are table reads and writes. The table may be declared anywhere,
	// so these are staged and bound later — see migration 0001.
	Accesses []Access

	// ConfigReads are configuration lookups in code. Bound to declared keys in
	// the same second pass, for the same reason — see migration 0001.
	ConfigReads []ConfigRead

	// EventBindings are discovered event bus publications and subscriptions.
	EventBindings []events.EventBinding

	// DocMentions are backticked symbol identifiers extracted from README/docs/ADR files.
	DocMentions []doclink.DocMention

	// Columns are the file's statements about table columns: what a
	// snapshot, an ORM entity or a CREATE TABLE declares, and what a
	// migration adds, alters, drops or renames, each with the confidence its
	// source earns. A column a statement leaves in place is also in Symbols.
	Columns []ColumnFact

	// Generated is the file's generated-code header: the marker, the tool
	// and the sources it names. The zero value for a hand-written file.
	Generated generated.Header
}

// ConfigRead is one place in code that reads a configuration key.
//
// There is no value here and there must never be one. See
// internal/analyze/config.
type ConfigRead struct {
	Key          string
	Mechanism    string
	SrcSymbolFQN string
	Line         int
}

// Exposure is an endpoint dispatching to a handler.
type Exposure struct {
	// EndpointFQN identifies the endpoint symbol in Result.Symbols.
	EndpointFQN string
	// HandlerName is the function or method the framework names. Empty when the
	// framework's syntax did not reveal one, which is reported rather than
	// guessed at.
	HandlerName string
	// HandlerRecv is the type the handler is a method of, when the route said
	// so plainly; HandlerSelector marks a handler written as `value.Method`
	// whose type the file does not show (see api.Route).
	HandlerRecv     string
	HandlerSelector bool
	Line            int
	Confidence      model.Confidence
	Detail          string
	Middlewares     []string
}

// Access is one statement's use of one table.
type Access struct {
	Table string
	Mode  db.Access
	Verb  string
	// SrcSymbolFQN is the definition whose body contained the statement, or ""
	// when the statement sits outside every definition.
	SrcSymbolFQN string
	Line         int
	Certain      bool
}

// tableFQN is how a table node is named.
//
// Prefixed rather than bare so a table called `user` cannot collide with a
// class called `user` in the symbol table, and stable across files so every
// access to `transactions` binds to one node no matter which migration
// declared it.
func tableFQN(name string) string { return "table:" + strings.ToLower(name) }

// TableName recovers a table name from its FQN, for callers rendering reports.
func TableName(fqn string) string { return strings.TrimPrefix(fqn, "table:") }

// IsTableFQN reports whether an FQN names a table node.
func IsTableFQN(fqn string) bool { return strings.HasPrefix(fqn, "table:") }

// endpointFQN is how an endpoint node is named: the route as a person would
// write it in a ticket, qualified by file so two services in one repository
// exposing the same path remain distinct nodes.
func endpointFQN(path, signature string) string { return path + "#" + signature }

// QualifiedEndpointFQN names an endpoint whose signature another endpoint of
// the same file already has: "GET / [sub_router]". The qualifier follows the
// signature after a space, which a route signature never contains past its
// method.
func QualifiedEndpointFQN(path, signature, qualifier string) string {
	return endpointFQN(path, signature) + " [" + qualifier + "]"
}

// DerivedEndpointFQN names an endpoint a whole-run pass derives from a route
// declared elsewhere: a router factory's route served at one call site, a
// table loop's route for one row of an imported table.
func DerivedEndpointFQN(path, signature, from string) string {
	return endpointFQN(path, signature) + " [via " + from + "]"
}

// DerivedEndpointMarker is what every derived endpoint's FQN contains.
const DerivedEndpointMarker = " [via "

// IsDerivedEndpointFQN reports whether an endpoint's FQN is a derived one.
func IsDerivedEndpointFQN(fqn string) bool { return strings.Contains(fqn, DerivedEndpointMarker) }

// EndpointSignature recovers the route signature ("GET /users/{id}") an
// endpoint's FQN was built from, without any qualifier.
func EndpointSignature(fqn, path string) (string, bool) {
	raw, ok := strings.CutPrefix(fqn, path+"#")
	if !ok {
		return "", false
	}
	method, rest, ok := strings.Cut(raw, " ")
	if !ok {
		return raw, true
	}
	if i := strings.Index(rest, " ["); i >= 0 {
		rest = rest[:i]
	}
	return method + " " + rest, true
}

// File analyses one parsed file.
//
// symbols are the file's ordinary symbols, used for line-containment
// attribution. They are not modified.
func File(path string, src []byte, symbols []model.Symbol) Result {
	var res Result
	res.Generated = generated.Parse(src)

	if doclink.IsDocFile(path) {
		res.DocMentions = doclink.ExtractMentions(path, src)
	}
	res.Symbols = append(res.Symbols, specAndDecisionNodes(path, src, len(res.Symbols))...)

	// Test code registers routes and reads configuration for its own fixtures.
	// Neither is served or deployed, so a route or setting that exists only in a
	// test file is not an endpoint or a requirement of this service.
	testCode := capability.IsTestPath(path)

	// Two routers in one file may each declare "GET /" and be mounted under
	// different prefixes: they are two endpoints, not one. The first keeps the
	// plain name, so adding a second router never renames the first; each
	// later router's route is qualified by its router. The same route declared
	// twice on one router is one endpoint, collapsed by FQN below.
	routerOf := map[string]string{}
	// Two routes whose paths were not read look alike ("GET /…") and are not
	// the same one: their handlers tell them apart, and after that their order.
	type unread struct {
		handler string
		line    int
	}
	unreadOf := map[string]unread{}
	// A handler written as a function literal gets a function symbol of its
	// own, once per literal: two routes may share one literal.
	inline := map[[2]int]string{}
	var inlineSymbols []model.Symbol
	for _, route := range api.Extract(path, src) {
		if testCode {
			break
		}
		if route.Handler == "" && route.InlineStart > 0 && route.InlineEnd >= route.InlineStart {
			span := [2]int{route.InlineStart, route.InlineEnd}
			name, seen := inline[span]
			if !seen {
				name = api.InlineHandlerName(route.InlineStart)
				for _, other := range inline {
					if other == name {
						name = api.InlineHandlerName(route.InlineStart) + " to " + strconv.Itoa(route.InlineEnd)
					}
				}
				inline[span] = name
				sym := model.Symbol{
					ID:   placeholderID(len(res.Symbols)),
					Kind: model.KindFunction,
					Name: name,
					FQN:  model.DefaultFQN(path, name),
					// With its columns the symbol is a written definition: the
					// compiler import narrows a call in the literal to it, as
					// the resolver does, so the two name one caller
					// (registry.NestedIn). A call in the route call around the
					// literal stays with the function that makes it.
					Range: model.Range{
						Start: model.Position{Line: route.InlineStart, Col: route.InlineStartCol},
						End:   model.Position{Line: route.InlineEnd, Col: route.InlineEndCol},
					},
					Confidence: route.Confidence,
					Source:     model.SourceSourceCode,
					Doc:        "A route handler written as a function literal in the route call; it has no name in the source.",
				}
				res.Symbols = append(res.Symbols, sym)
				inlineSymbols = append(inlineSymbols, sym)
			}
			route.Handler = name
		}
		sig := route.Signature()
		fqn := endpointFQN(path, sig)
		if first, seen := routerOf[sig]; !seen {
			routerOf[sig] = route.Router
		} else if route.Router != first && route.Router != "" {
			fqn = QualifiedEndpointFQN(path, sig, route.Router)
		}
		if route.Unresolved != "" && route.Handler != "" {
			this := unread{route.Handler, route.Line}
			if first, seen := unreadOf[fqn]; seen && first != this {
				by := strings.TrimSpace(route.Router + " " + route.Handler)
				if route.Handler != first.handler {
					fqn = QualifiedEndpointFQN(path, sig, by)
				}
				for n := 2; ; n++ {
					if at, taken := unreadOf[fqn]; !taken || at == this {
						break
					}
					fqn = QualifiedEndpointFQN(path, sig, by+" "+strconv.Itoa(n))
				}
			}
			unreadOf[fqn] = this
		}
		doc := route.Unresolved
		if route.Runtime {
			doc = api.RuntimeRouteDoc
		}
		res.Symbols = append(res.Symbols, model.Symbol{
			ID:   placeholderID(len(res.Symbols)),
			Kind: model.KindEndpoint,
			Name: sig,
			FQN:  fqn,
			Range: model.Range{
				Start: model.Position{Line: route.Line},
				End:   model.Position{Line: route.Line},
			},
			// An endpoint is the public face of a service; treating it as
			// unexported would hide it from every report that filters on
			// exported symbols, which is most of them.
			Exported:   true,
			Confidence: route.Confidence,
			Source:     model.SourceSourceCode,
			// The handler's name, kept so a pass that sees the whole run can
			// bind it when the handler lives in another file. Same-file
			// bindings are written at parse time and do not need it.
			Signature: handlerSignature(route),
			Doc:       doc,
		})
		res.Exposures = append(res.Exposures, Exposure{
			EndpointFQN:     fqn,
			HandlerName:     route.Handler,
			HandlerRecv:     route.HandlerRecv,
			HandlerSelector: route.HandlerSelector,
			Line:            route.Line,
			Confidence:      route.Confidence,
			Detail:          string(route.Framework) + " route",
			Middlewares:     route.Middlewares,
		})
	}

	// A GraphQL schema's fields, in SDL: each is a field of its type, joined
	// to the resolver of the same Type.field once the run is read (see
	// api.SchemaFields).
	if !testCode {
		for _, f := range api.SchemaFields(path, src) {
			at := model.Position{Line: f.Line}
			res.Symbols = append(res.Symbols, model.Symbol{
				ID:         placeholderID(len(res.Symbols)),
				Kind:       model.KindField,
				Name:       f.Field,
				FQN:        model.DefaultFQN(path, f.Type+"."+f.Field),
				Range:      model.Range{Start: at, End: at},
				Signature:  f.Returns,
				Exported:   true,
				Confidence: model.ConfidenceHigh,
				Source:     model.SourceSourceCode,
				Doc:        api.SchemaFieldDoc,
			})
		}
	}

	// Built after the routes are read: a statement inside an inline handler
	// is attributed to that handler, the narrowest definition holding it.
	enclosing := newEnclosureIndex(path, append(append([]model.Symbol(nil), symbols...), inlineSymbols...))

	for _, stmt := range statementsIn(path, src) {
		for i, table := range stmt.Tables {
			if stmt.Access == db.AccessDDL && !stmt.Existing {
				// A CREATE TABLE DECLARES the table, so this file is where the
				// node lives. Declaring it from a query instead would put the
				// table's canonical location in whichever file happened to be
				// parsed first. ALTER, DROP and CREATE INDEX work on a table
				// declared elsewhere: they are accesses (below), not
				// declarations.
				//
				// AutoMigrate(&models.Order{}) declares the table under GORM's
				// default name; the binding pass drops the node when Order's
				// own package names the table otherwise.
				//
				// A model on a base from another file declares nothing here:
				// the binding pass adds the node once it knows the base is a
				// model's.
				if _, ok := model.ParseInheritRef(table); ok {
				} else if _, def, _, ok := model.ParseConventionRef(table); ok {
					node := tableSymbol(def, stmt, len(res.Symbols))
					node.Signature, node.Confidence = model.ConventionTable, model.ConfidenceMedium
					res.Symbols = append(res.Symbols, node)
				} else {
					res.Symbols = append(res.Symbols, tableSymbol(table, stmt, len(res.Symbols)))
				}
			}
			src := enclosing.at(stmt.Line)
			if src == "" && stmt.Owner != "" && !strings.EqualFold(stmt.Owner, table) {
				src = tableFQN(stmt.Owner)
			}
			res.Accesses = append(res.Accesses, Access{
				Table:        table,
				Mode:         stmt.AccessOf(i),
				Verb:         stmt.Verb,
				SrcSymbolFQN: src,
				Line:         stmt.Line,
				Certain:      stmt.Certain,
			})
		}
		// A column a statement leaves in place is a node, at the confidence
		// its source earns; one it alters, drops or renames away is a fact
		// about that column and no declaration of it.
		for _, f := range columnFacts(stmt, statementOrigin(path, stmt.Framework)) {
			res.Columns = append(res.Columns, f)
			if f.Op.States() {
				res.Symbols = append(res.Symbols, columnSymbol(f, len(res.Symbols)))
			}
		}
	}

	// SQL kept in a module-level constant (`_FIND_SQL = text("SELECT ...")`)
	// runs where the constant is used, not where it is written. The statement
	// above is attributed to the constant; every function in this file that
	// names it is credited with the same access, so a route reaches the table
	// through the function that executes the query.
	res.Accesses = append(res.Accesses, constantUses(path, src, symbols, res.Accesses, enclosing)...)

	// Configuration keys a file DECLARES become nodes; reads become staged
	// usages. A .env declares and source reads; the one overlap is a
	// placeholder inside a configuration value (`${other.key}`), a read of
	// another key from the file that declares this one.
	// A Python settings module declares in code: its upper-case constants are
	// what `settings.NAME` and Flask's `app.config["NAME"]` read.
	//
	// A translation or locale file is neither: it is one node, and no key or
	// placeholder in it is configuration (see config/locale.go).
	locale := cfg.IsLocaleFile(path)
	var decls []cfg.Key
	if locale {
		res.Symbols = append(res.Symbols, localeSymbol(path, src, len(res.Symbols)))
	} else {
		decls = cfg.Declarations(path, src)
		decls = append(decls, cfg.CodeDeclarations(path, src)...)
	}
	for _, key := range decls {
		res.Symbols = append(res.Symbols, model.Symbol{
			ID:   placeholderID(len(res.Symbols)),
			Kind: model.KindConfiguration,
			Name: key.Name,
			FQN:  ConfigFQN(key.Name),
			Range: model.Range{
				Start: model.Position{Line: key.Line},
				End:   model.Position{Line: key.Line},
			},
			Exported:   true,
			Confidence: model.ConfidenceHigh,
			Source:     model.SourceSourceCode,
		})
	}
	for _, use := range cfg.Usages(path, src) {
		if testCode || locale {
			break
		}
		mechanism := use.Mechanism
		if use.Derived {
			// The key was not written out at the read; the binder rates the
			// edge below one whose key is a literal (registry.ConfigReadConfidence).
			mechanism += " derived"
		}
		res.ConfigReads = append(res.ConfigReads, ConfigRead{
			Key:          use.Name,
			Mechanism:    mechanism,
			SrcSymbolFQN: enclosing.at(use.Line),
			Line:         use.Line,
		})
	}

	// A dependency manifest declares nodes but no relationships. Usage is
	// answered at query time by joining against file_imports, which the
	// indexer already records — building a second copy of that data here would
	// be a cache with nothing to gain.
	if m, ok := deps.Parse(path, src); ok {
		for _, d := range m.Dependencies {
			if d.Local {
				// Read from a directory on disk, usually the repository's own
				// module: not code from outside.
				continue
			}
			res.Symbols = append(res.Symbols, model.Symbol{
				ID:   placeholderID(len(res.Symbols)),
				Kind: model.KindDependency,
				Name: d.Name,
				FQN:  DependencyFQN(d.Name),
				Range: model.Range{
					Start: model.Position{Line: d.Line},
					End:   model.Position{Line: d.Line},
				},
				// The declared version, carried on the symbol so a report can
				// state it without re-reading the manifest. Signature is the
				// field that already means "how this thing is declared".
				Signature:  string(d.Ecosystem) + " " + d.Version,
				Doc:        string(d.Scope),
				Exported:   !d.Indirect,
				Confidence: model.ConfidenceHigh,
				Source:     model.SourceSourceCode,
			})
		}
	}

	// An R package's DESCRIPTION names the package, which is what `pkg::f()`
	// in the package's own code and tests is qualified by. The resolver reads
	// the node to tell the repository's own package from every other.
	if name, line, ok := rPackageName(path, src); ok {
		res.Symbols = append(res.Symbols, model.Symbol{
			ID:   placeholderID(len(res.Symbols)),
			Kind: model.KindPackage,
			Name: name,
			FQN:  RPackageFQN(name),
			Range: model.Range{
				Start: model.Position{Line: line},
				End:   model.Position{Line: line},
			},
			Exported:   true,
			Confidence: model.ConfidenceHigh,
			Source:     model.SourceSourceCode,
		})
	}

	topLevel := false
	for _, b := range events.Extract(path, src) {
		if testCode && !events.InProcess(b.Broker) {
			// As with routes: a topic only a test publishes is not one this
			// service has. An in-process dispatch is kept, because it is a
			// call: a test that runs a job is a caller of it.
			continue
		}
		if b.SrcSymbolFQN == "" {
			b.SrcSymbolFQN = enclosing.at(b.Line)
		}
		if b.Function == "" && b.SrcSymbolFQN == "" {
			// Published or subscribed at the top level of the file (a
			// module-level KafkaConsumer, an mqtt.js script): the file's
			// own code is the producer or consumer, so the topic is not left
			// with none. The synthetic caller resolve creates for top-level
			// calls is the same symbol.
			b.SrcSymbolFQN = fileCallerFQN(path)
			if !topLevel {
				topLevel = true
				res.Symbols = append(res.Symbols, model.Symbol{
					ID:         placeholderID(len(res.Symbols)),
					Kind:       model.KindFile,
					Name:       fileCallerName(path),
					FQN:        fileCallerFQN(path),
					Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 1}},
					Confidence: model.ConfidenceHigh,
					Source:     model.SourceSourceCode,
				})
			}
		}
		res.EventBindings = append(res.EventBindings, b)
		res.Symbols = append(res.Symbols, model.Symbol{
			ID:   placeholderID(len(res.Symbols)),
			Kind: model.KindEvent,
			Name: b.Topic,
			FQN:  EventFQN(b.Broker, b.Topic),
			Range: model.Range{
				Start: model.Position{Line: b.Line},
				End:   model.Position{Line: b.Line},
			},
			Signature:  string(b.Broker) + " " + string(b.Direction),
			Doc:        string(b.Broker) + " " + string(b.Direction) + " " + b.Topic,
			Exported:   true,
			Confidence: b.Confidence,
			Source:     model.SourceSourceCode,
		})
	}

	res.Symbols = dedupeSymbols(res.Symbols)
	return res
}

// ConfigFQN and DependencyFQN namespace their nodes so a configuration key
// called `server` cannot collide with a class of the same name.
func ConfigFQN(name string) string     { return "config:" + name }
func DependencyFQN(name string) string { return "dep:" + name }

// LocaleFQN names a translation or locale file's node. One per file.
func LocaleFQN(path string) string { return "locale:" + path }

// localeSymbol is the one node a translation or locale file becomes, in
// place of a configuration key per entry: named by its path below the locale
// directory, spanning the file, its signature the language tag and how many
// keys it holds. The keys themselves are counted, never kept.
func localeSymbol(path string, src []byte, ordinal int) model.Symbol {
	name, tag, _ := cfg.LocaleOf(path)
	sig := "locale file"
	if tag != "" {
		sig += " (" + tag + ")"
	}
	if n := cfg.LocaleKeys(path, src); n > 0 {
		sig += ": " + strconv.Itoa(n) + " keys"
	}
	lines := strings.Count(strings.TrimRight(string(src), "\n"), "\n") + 1
	return model.Symbol{
		ID:   placeholderID(ordinal),
		Kind: model.KindLocale,
		Name: name,
		FQN:  LocaleFQN(path),
		Range: model.Range{
			Start: model.Position{Line: 1},
			End:   model.Position{Line: lines},
		},
		Signature:  sig,
		Doc:        "Its keys are not symbols; search finds each key by its words.",
		Exported:   true,
		Confidence: model.ConfidenceHigh,
		Source:     model.SourceSourceCode,
	}
}

// EventFQN produces a namespaced FQN for an event bus topic.
func EventFQN(broker events.Broker, topic string) string {
	return "event:" + string(broker) + ":" + strings.ToLower(topic)
}

// IsEventFQN reports whether an FQN names an event topic.
func IsEventFQN(fqn string) bool {
	return strings.HasPrefix(fqn, "event:")
}

func tableSymbol(name string, stmt located, ordinal int) model.Symbol {
	return model.Symbol{
		ID:   placeholderID(ordinal),
		Kind: model.KindTable,
		Name: strings.ToLower(name),
		FQN:  tableFQN(name),
		Range: model.Range{
			Start: model.Position{Line: stmt.Line},
			End:   model.Position{Line: stmt.Line},
		},
		Exported:   true,
		Confidence: model.ConfidenceHigh,
		Source:     model.SourceSourceCode,
	}
}

// ColumnFQN is how a column node is named: its table's FQN, a dot, the
// column, so every declaration of users.email is one name.
func ColumnFQN(table, column string) string {
	return tableFQN(table) + "." + strings.ToLower(column)
}

func columnSymbol(f ColumnFact, ordinal int) model.Symbol {
	return model.Symbol{
		ID:   placeholderID(ordinal),
		Kind: model.KindColumn,
		Name: strings.ToLower(f.Column),
		FQN:  ColumnFQN(f.Table, f.Column),
		Range: model.Range{
			Start: model.Position{Line: f.Line},
			End:   model.Position{Line: f.Line},
		},
		Signature:  f.Type,
		Exported:   true,
		Confidence: f.Confidence,
		Source:     model.SourceSourceCode,
	}
}

// placeholderID returns the negative id the registry expects for a symbol that
// does not exist yet. Offset well below the ordinary range so a collision with
// a caller's own placeholders is impossible.
func placeholderID(ordinal int) int64 { return -int64(ordinal) - 1000 }

// located is a statement with the line it was found on.
type located struct {
	db.Statement
	Line int
	// Framework is the ORM that declared it ("gorm", "prisma"), or "" for SQL.
	Framework string
	// Owner is the table whose definition this statement is part of, when the
	// file holds no code symbol to attribute it to: a dbt model's reads belong
	// to the model, which is itself a table node of the same file.
	Owner string
}

// enclosureIndex answers "which definition contains this line".
type enclosureIndex struct {
	// spans are sorted by start line, then by descending end line, so scanning
	// forward and keeping the last match yields the INNERMOST enclosing symbol.
	// A statement inside a method inside a class belongs to the method: the
	// class is true but useless, and "TransactionService writes transactions"
	// hides which of its six methods does.
	spans []span
}

type span struct {
	fqn        string
	start, end int
}

func newEnclosureIndex(path string, symbols []model.Symbol) *enclosureIndex {
	idx := &enclosureIndex{}
	for _, s := range symbols {
		if s.Range.Start.Line == 0 {
			continue
		}
		// A parser leaves FQN empty and the sink fills it in on write, so the
		// name to attribute against is the one the sink WILL assign, not the
		// empty one visible here. Sharing model.DefaultFQN is what keeps the
		// two ends agreeing; when they did not, every access resolved to no
		// symbol and no edge was ever written.
		fqn := s.FQN
		if fqn == "" {
			fqn = model.DefaultFQN(path, s.Name)
		}
		end := s.Range.End.Line
		if end < s.Range.Start.Line {
			end = s.Range.Start.Line
		}
		idx.spans = append(idx.spans, span{fqn: fqn, start: s.Range.Start.Line, end: end})
	}
	sort.Slice(idx.spans, func(i, j int) bool {
		if idx.spans[i].start != idx.spans[j].start {
			return idx.spans[i].start < idx.spans[j].start
		}
		return idx.spans[i].end > idx.spans[j].end
	})
	return idx
}

// fileCallerName and fileCallerFQN spell the synthetic caller of a file's top
// level exactly as registry.FileCallerName and registry.FileCallerFQN do
// (analyze cannot import the registry). Both packages pin the spelling in a
// test (TestFileCallerSpelling), so they cannot drift apart.
func fileCallerName(path string) string { return "(top level of " + path + ")" }
func fileCallerFQN(path string) string  { return path + ":" + fileCallerName(path) }

func (e *enclosureIndex) at(line int) string {
	best := ""
	bestWidth := 1 << 30
	for _, s := range e.spans {
		if s.start > line {
			break
		}
		if line > s.end {
			continue
		}
		if w := s.end - s.start; w < bestWidth {
			best, bestWidth = s.fqn, w
		}
	}
	return best
}

// dedupeSymbols collapses repeats by FQN, keeping the first.
//
// A migration that creates a table and then indexes it names the table twice,
// and a repository with six queries against `transactions` would otherwise
// declare six identical nodes.
func dedupeSymbols(in []model.Symbol) []model.Symbol {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]struct{}, len(in))
	out := in[:0]
	for _, s := range in {
		if _, ok := seen[s.FQN]; ok {
			continue
		}
		seen[s.FQN] = struct{}{}
		out = append(out, s)
	}
	return out
}

// Wants reports whether a file is worth reading for analysis even when no
// tree-sitter grammar claims it.
//
// This exists because of a real gap. The indexer returns early for a file with
// no grammar — sensible, since there are no symbols to extract — and that early
// return skipped the source read entirely. But the files that carry
// configuration and dependency declarations are exactly the ones no grammar
// claims: .env, .properties, most YAML. The result was a `config` report that
// found nine keys read by code and zero declared, on a repository with a .env
// sitting in its root.
//
// Analysis here needs TEXT, not a syntax tree. So the pipeline asks this before
// giving up, and reads the file when the answer is yes.
func Wants(path string) bool {
	return cfg.IsConfigFile(path) || cfg.IsLocaleFile(path) || deps.IsManifest(path) || isRDescription(path) || doclink.IsDocFile(path) ||
		openapi.IsSpecFile(path) || adr.IsADRPath(path) || db.IsMyBatisMapperPath(path) ||
		api.IsPlayRoutesFile(path) || dbtSeedName(path) != ""
}

// AttributeCalls names the definition containing each outbound call from the
// file's parsed symbols — the same innermost-span rule SQL statements use —
// so a call in a Python function, a Java method or a C# lambda is attributed
// without each client scan having to understand the language's scopes.
func AttributeCalls(path string, calls []api.Call, symbols []model.Symbol) []api.Call {
	if len(calls) == 0 {
		return calls
	}
	enclosing := newEnclosureIndex(path, symbols)
	for i := range calls {
		calls[i].CallerFQN = enclosing.at(calls[i].Line)
	}
	return calls
}

// constantUses credits each function that names a module-level SQL constant
// with that constant's table accesses.
func constantUses(path string, src []byte, symbols []model.Symbol, accesses []Access, enclosing *enclosureIndex) []Access {
	type decl struct {
		name       string
		start, end int
	}
	kind := map[string]model.EntityKind{}
	consts := map[string]decl{}
	for _, s := range symbols {
		fqn := s.FQN
		if fqn == "" {
			fqn = model.DefaultFQN(path, s.Name)
		}
		kind[fqn] = s.Kind
		if s.Kind == model.KindConstant || s.Kind == model.KindVariable {
			consts[fqn] = decl{name: s.Name, start: s.Range.Start.Line, end: s.Range.End.Line}
		}
	}
	byConst := map[string][]Access{}
	for _, a := range accesses {
		if _, ok := consts[a.SrcSymbolFQN]; ok {
			byConst[a.SrcSymbolFQN] = append(byConst[a.SrcSymbolFQN], a)
		}
	}
	if len(byConst) == 0 {
		return nil
	}
	// A function is credited once per table and kind of access, from the
	// first line that names one of the constants, and on that line from the
	// constant declared first. Lines in source order and constants in
	// declaration order, never in map order: two constants writing one table
	// in one function (an INSERT and an UPDATE) were credited in whichever
	// order the map gave, and the edge cited the one or the other from run to
	// run.
	cfqns := make([]string, 0, len(byConst))
	for cfqn := range byConst {
		if len(consts[cfqn].name) >= 3 { // shorter is not told from an ordinary word
			cfqns = append(cfqns, cfqn)
		}
	}
	sort.Slice(cfqns, func(i, j int) bool {
		if a, b := consts[cfqns[i]], consts[cfqns[j]]; a.start != b.start {
			return a.start < b.start
		}
		return cfqns[i] < cfqns[j]
	})
	lines := strings.Split(string(src), "\n")
	var out []Access
	seen := map[string]bool{}
	for i, line := range lines {
		ln := i + 1
		for _, cfqn := range cfqns {
			d := consts[cfqn]
			if ln >= d.start && ln <= max(d.end, d.start) {
				continue
			}
			if !containsWord(line, d.name) {
				continue
			}
			user := enclosing.at(ln)
			if user == "" || user == cfqn {
				continue
			}
			if k := kind[user]; k == model.KindConstant || k == model.KindVariable {
				continue
			}
			for _, a := range byConst[cfqn] {
				key := user + "|" + a.Table + "|" + string(a.Mode)
				if seen[key] {
					continue
				}
				seen[key] = true
				b := a
				b.SrcSymbolFQN = user
				b.Line = ln
				b.Verb = a.Verb + " via " + d.name
				out = append(out, b)
			}
		}
	}
	return out
}

// containsWord reports whether w occurs in s as a whole identifier.
func containsWord(s, w string) bool {
	for from := 0; ; {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return false
		}
		i += from
		before := i == 0 || !isIdentByte(s[i-1])
		after := i+len(w) >= len(s) || !isIdentByte(s[i+len(w)])
		if before && after {
			return true
		}
		from = i + len(w)
	}
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// handlerSignature is what an endpoint records of its handler for the pass
// that binds it across files: `Type.Method` when the route names the type,
// else the bare name.
func handlerSignature(route api.Route) string {
	if route.HandlerRecv != "" && route.Handler != "" {
		return route.HandlerRecv + "." + route.Handler
	}
	return route.Handler
}
