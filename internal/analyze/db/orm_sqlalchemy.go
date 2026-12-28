package db

import (
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// SQLAlchemy (and Flask-SQLAlchemy).
//
// # Why the fallback is narrower here than for GORM and JPA
//
// SQLAlchemy's declarative mapping has NO default table name. `__tablename__`
// is required, and a declarative class without it raises InvalidRequestError at
// import time. There is therefore nothing to fall back to, and an entity this
// file does not declare — a model imported from `models.py` and queried here —
// names a table this extractor cannot know. Those accesses are dropped rather
// than guessed: snake-casing the class name would be inventing a convention
// SQLAlchemy does not have.
//
// The one exception is Flask-SQLAlchemy, which DOES define a default for
// `db.Model` subclasses: the class name camel-case-to-snake-case, without
// pluralisation, so `OrderItem` -> `order_item`. That fallback is taken only
// when the class names `db.Model` as a base in this file, which is the
// framework stating the convention applies.
//
// # What is read
//
//   - `class Order(Base): __tablename__ = "orders"` and `__table__ = Table(...)`
//     declare the table, and the mapped attributes declare its columns.
//   - `orders = Table("orders", metadata, Column("id", Integer))` — the Core
//     spelling of the same declaration.
//   - `session.query(Order)`, `select(Order)`, `session.get(Order, id)` read.
//   - `session.add(order)`, `session.delete(order)`, `insert(Order)`,
//     `.query(Order).delete()` write.

// pyRead and pyWrite are the session operations, split by what they do. `query`
// reads; a `delete()` or `update()` terminating that same chain turns it into a
// write, which is why the chain is classified as a whole rather than per call.
var pyRead = map[string]bool{
	"query": true, "get": true, "scalars": true, "scalar": true,
}

var pyWrite = map[string]bool{
	"add": true, "add_all": true, "merge": true, "delete": true, "update": true,
	"insert": true, "bulk_save_objects": true, "bulk_insert_mappings": true,
	"bulk_update_mappings": true,
}

// pyJoins name an entity a statement reads besides its first argument.
var pyJoins = map[string]bool{"select_from": true, "join": true, "outerjoin": true, "join_from": true}

// pyConstructors are the SQLAlchemy Core statement constructors, which name
// their target table as their first argument.
var pyConstructors = map[string]Access{
	"select": AccessRead,
	"insert": AccessWrite,
	"update": AccessWrite,
	"delete": AccessWrite,
}

// pySessionFactories are the calls that produce a Session, used to recognise a
// session handle by what made it rather than by what it is called.
// pySessionTypes are the annotations that say a parameter is a Session.
var pySessionTypes = map[string]bool{"Session": true, "AsyncSession": true, "scoped_session": true}

var pySessionFactories = map[string]bool{
	"Session": true, "sessionmaker": true, "scoped_session": true,
	"create_session": true, "async_sessionmaker": true, "AsyncSession": true,
}

func sqlAlchemyStatements(src string) []ORMStatement {
	toks := lexIndented(src)
	if !usesSQLAlchemy(toks) && !usesSQLAlchemyReexport(toks) {
		return nil
	}
	match := matchIndex(toks)

	ents := pyEntities(toks, match)
	ents.imported = pyImports(toks)
	vars := pyVarTypes(toks)
	handles := pySessionHandles(toks)

	var out []ORMStatement

	// Declarations. Every table name here was stated in the source — either as
	// `__tablename__` or as Table's first argument — so these are certain, and
	// a conventional Flask-SQLAlchemy name is not allowed to declare a node.
	for _, name := range ents.order {
		m := ents.table[name]
		if !m.certain {
			continue
		}
		st, ok := emit("sqlalchemy", "sqlalchemy.__tablename__", AccessDDL, ents.line[name], true, m.table)
		if !ok {
			continue
		}
		st.Columns = ents.columns[name]
		out = append(out, st)
	}

	for _, c := range chainsIn(toks, match) {
		st, ok := pyChainAccess(c, ents, vars, handles)
		if ok {
			out = append(out, st)
			out = append(out, pyChainJoins(c, ents, vars, st)...)
		}
	}
	return out
}

// usesSQLAlchemyReexport reports a file that reaches SQLAlchemy through
// names another module of the application re-exports, which is the usual
// Flask layout: `from app.database import db, Model, Column` in a models
// file, and `Tags.query.all()` on an imported model class in a view. The
// evidence is an import, as it is for usesSQLAlchemy: a class that merely
// has a `__tablename__` attribute, or a `query` method, is not enough. A
// SQLModel file has its own reader.
func usesSQLAlchemyReexport(toks []token) bool {
	imports := pyImports(toks)
	if len(imports) == 0 {
		return false
	}
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].kind == tokIdent && (toks[i].text == "import" || toks[i].text == "from") &&
			toks[i+1].text == "sqlmodel" {
			return false
		}
	}
	for _, handle := range []string{"db", "Model", "Base"} {
		if _, ok := imports[handle]; ok {
			return true
		}
	}
	for i := 2; i < len(toks); i++ {
		if toks[i].kind == tokIdent && toks[i].text == "query" && isPunct(toks[i-1], ".") &&
			toks[i-2].kind == tokIdent && isTypeName(toks[i-2].text) {
			if _, ok := imports[toks[i-2].text]; ok {
				return true
			}
		}
	}
	return false
}

func usesSQLAlchemy(toks []token) bool {
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].kind != tokIdent {
			continue
		}
		if toks[i].text != "import" && toks[i].text != "from" {
			continue
		}
		switch toks[i+1].text {
		case "sqlalchemy", "flask_sqlalchemy", "sqlalchemy_utils":
			return true
		}
	}
	return false
}

// pyEntityIndex is the file's declared tables, in source order.
type pyEntityIndex struct {
	order   []string
	table   map[string]mapping
	line    map[string]int
	columns map[string][]string
	// imported maps a name this file imports (`from app.models import User`)
	// to where it comes from. A model declared in another file is staged as
	// a reference to that module and class, and the whole-run binding pass
	// resolves it to the table its own file declares (see EntityRef).
	imported map[string]pyImport
}

type pyImport struct{ module, name string }

func (e pyEntityIndex) lookup(name string) (mapping, bool) {
	if m, ok := e.table[name]; ok {
		return m, true
	}
	// Declared elsewhere: only a capitalised name this file imports, which is
	// how a model class reaches the file that queries it. Anything else (a
	// local variable, a function) is not a model and names no table.
	if imp, ok := e.imported[name]; ok && isTypeName(imp.name) {
		return mapping{table: EntityRef(imp.module, imp.name), certain: true}, true
	}
	return mapping{}, false
}

// EntityRef and ParseEntityRef are model.EntityRef and model.ParseEntityRef:
// the format lives in the domain so the registry can read it without depending
// on this package.
func EntityRef(module, class string) string { return model.EntityRef(module, class) }

// ParseEntityRef splits an EntityRef; ok is false for an ordinary table name.
func ParseEntityRef(s string) (module, class string, ok bool) { return model.ParseEntityRef(s) }

// pyImports reads `from a.b import C, D as E` (parenthesised or not, relative
// or absolute) into local name -> (module, original name).
func pyImports(toks []token) map[string]pyImport {
	out := map[string]pyImport{}
	for i := 0; i < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != "from" || (i > 0 && toks[i-1].line == toks[i].line) {
			continue
		}
		j := i + 1
		var mod strings.Builder
		for ; j < len(toks); j++ {
			t := toks[j]
			if t.kind == tokIdent && t.text == "import" {
				break
			}
			if (t.kind == tokIdent) || isPunct(t, ".") {
				mod.WriteString(t.text)
				continue
			}
			break
		}
		if j >= len(toks) || toks[j].text != "import" || mod.Len() == 0 {
			continue
		}
		j++
		paren := j < len(toks) && isPunct(toks[j], "(")
		if paren {
			j++
		}
		line := toks[i].line
		for ; j < len(toks); j++ {
			t := toks[j]
			if paren && isPunct(t, ")") {
				break
			}
			if !paren && t.line != line {
				break
			}
			if t.kind != tokIdent {
				continue
			}
			local := t.text
			if j+2 < len(toks) && toks[j+1].kind == tokIdent && toks[j+1].text == "as" && toks[j+2].kind == tokIdent {
				local = toks[j+2].text
				j += 2
			}
			out[local] = pyImport{module: mod.String(), name: t.text}
		}
		// j is the first token past this import; the loop's i++ must land on
		// it, or a `from` that starts the very next line is skipped.
		i = j - 1
	}
	return out
}

// pyEntities reads declarative classes and Core Table() constructions.
func pyEntities(toks []token, match []int) pyEntityIndex {
	idx := pyEntityIndex{
		table:   map[string]mapping{},
		line:    map[string]int{},
		columns: map[string][]string{},
	}
	record := func(name string, m mapping, line int, cols []string) {
		if name == "" || m.table == "" {
			return
		}
		if _, dup := idx.table[name]; !dup {
			idx.order = append(idx.order, name)
		}
		idx.table[name] = m
		idx.line[name] = line
		idx.columns[name] = dedupeLower(cols)
	}

	for i := 0; i+1 < len(toks); i++ {
		t := toks[i]

		// Flask-SQLAlchemy Core: `tag_assoc = db.Table("tag_assoc", …)`.
		if t.kind == tokIdent && i+5 < len(toks) && isPunct(toks[i+1], "=") &&
			toks[i+2].kind == tokIdent && isPunct(toks[i+3], ".") &&
			toks[i+4].kind == tokIdent && toks[i+4].text == "Table" &&
			isPunct(toks[i+5], "(") && match[i+5] > 0 {
			args := toks[i+6 : match[i+5]]
			if name, ok := firstString(args); ok && isIdentifier(name) {
				record(t.text, mapping{table: unqualify(name), certain: true}, t.line,
					pyColumnArgs(toks, match, i+6, match[i+5]))
			}
			continue
		}

		// Core: `orders = Table("orders", metadata, Column("id", Integer))`.
		if t.kind == tokIdent && i+3 < len(toks) && isPunct(toks[i+1], "=") &&
			toks[i+2].kind == tokIdent && toks[i+2].text == "Table" &&
			isPunct(toks[i+3], "(") && match[i+3] > 0 {
			args := toks[i+4 : match[i+3]]
			if name, ok := firstString(args); ok && isIdentifier(name) {
				record(t.text, mapping{table: unqualify(name), certain: true}, t.line,
					pyColumnArgs(toks, match, i+4, match[i+3]))
			}
			continue
		}

		// Declarative: `class Order(Base):`.
		if t.kind != tokIdent || t.text != "class" || toks[i+1].kind != tokIdent {
			continue
		}
		name := toks[i+1].text
		bodyStart := i + 2
		flask := false
		if bodyStart < len(toks) && isPunct(toks[bodyStart], "(") && match[bodyStart] > 0 {
			bases := toks[bodyStart+1 : match[bodyStart]]
			flask = pyNamesFlaskModel(bases)
			bodyStart = match[bodyStart] + 1
		}
		end := pySuiteEnd(toks, bodyStart, t.line, t.col)

		m := mapping{}
		if s := pyClassString(toks, bodyStart, end, "__tablename__"); s != "" && isIdentifier(s) {
			m = mapping{table: unqualify(s), certain: true}
		} else if s := pyDunderTable(toks, match, bodyStart, end); s != "" && isIdentifier(s) {
			m = mapping{table: unqualify(s), certain: true}
		} else if flask {
			// Flask-SQLAlchemy's documented default for db.Model subclasses.
			m = mapping{table: snakeCase(name), certain: false}
		}
		record(name, m, t.line, pyMappedColumns(toks, match, bodyStart, end))
	}
	return idx
}

func pyNamesFlaskModel(bases []token) bool {
	for i := range bases {
		if bases[i].kind == tokIdent && bases[i].text == "Model" {
			return true
		}
	}
	return false
}

// pySuiteEnd returns the end of a block opened on the given line at the given
// column: the first token on a later line that is not indented past it. This is
// Python's block structure read directly, which is why the lexer carries a
// column at all.
func pySuiteEnd(toks []token, from, line, col int) int {
	for i := from; i < len(toks); i++ {
		if toks[i].line > line && toks[i].col <= col {
			return i
		}
	}
	return len(toks)
}

// pyClassString reads `NAME = "value"` from a class body.
func pyClassString(toks []token, from, to int, name string) string {
	for i := from; i+2 < to && i+2 < len(toks); i++ {
		if toks[i].kind == tokIdent && toks[i].text == name &&
			isPunct(toks[i+1], "=") && toks[i+2].kind == tokString {
			return strings.TrimSpace(toks[i+2].text)
		}
	}
	return ""
}

// pyDunderTable reads `__table__ = Table("orders", ...)`.
func pyDunderTable(toks []token, match []int, from, to int) string {
	for i := from; i+3 < to && i+3 < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != "__table__" {
			continue
		}
		if !isPunct(toks[i+1], "=") || toks[i+2].kind != tokIdent || toks[i+2].text != "Table" {
			continue
		}
		if !isPunct(toks[i+3], "(") || match[i+3] < 0 {
			continue
		}
		if s, ok := firstString(toks[i+4 : match[i+3]]); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// pyMappedColumns reads a declarative class's mapped attributes:
// `id = Column(...)`, `id: Mapped[int] = mapped_column(...)`, and the explicit
// `Column("db_name", ...)` spelling where the attribute and the column differ.
func pyMappedColumns(toks []token, match []int, from, to int) []string {
	var cols []string
	for i := from; i+2 < to && i+2 < len(toks); i++ {
		if toks[i].kind != tokIdent || !isPunct(toks[i+1], "=") {
			continue
		}
		j := i + 2
		if toks[j].kind != tokIdent || (toks[j].text != "Column" && toks[j].text != "mapped_column") {
			continue
		}
		if j+1 >= len(toks) || !isPunct(toks[j+1], "(") || match[j+1] < 0 {
			continue
		}
		args := toks[j+2 : match[j+1]]
		if s, ok := firstString(args); ok && isIdentifier(s) && len(args) > 0 && args[0].kind == tokString {
			cols = append(cols, unqualify(s))
			continue
		}
		if isIdentifier(toks[i].text) {
			cols = append(cols, unqualify(toks[i].text))
		}
	}
	return cols
}

// pyColumnArgs reads `Column("name", ...)` out of a Table() argument list.
//
// Absolute token indices throughout. Taking a subslice and an
// offset, and computing one bound from the other, fails on the input the fuzzer found
// where they disagree, which is the argument for not carrying two coordinate
// systems at once.
func pyColumnArgs(toks []token, match []int, from, to int) []string {
	var cols []string
	for i := from; i+1 < to && i+1 < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != "Column" || !isPunct(toks[i+1], "(") {
			continue
		}
		end := match[i+1]
		if end < 0 || end > to {
			continue
		}
		if s, ok := firstString(toks[i+2 : end]); ok && isIdentifier(s) {
			cols = append(cols, unqualify(s))
		}
		i = end
	}
	return cols
}

// pyVarTypes maps an identifier to the class it was constructed from.
//
// Python states no types, so this reads the one form that carries one anyway: a
// constructor call, `order = Order(total=10)`. `order = fetch()` states nothing
// and is not guessed at. The annotated form `order: Order = ...` is read too,
// because an annotation is a statement of type rather than an inference from
// one.
//
// Every binding is kept with its line, and a use reads the nearest one before
// it: `row` is bound to a different model in each of a dozen functions in one
// file, and a single file-wide answer put `db.add(row)` against the wrong
// table.
func pyVarTypes(toks []token) pyVars {
	out := pyVars{}
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].kind != tokIdent || isTypeName(toks[i].text) {
			continue
		}
		switch {
		case isPunct(toks[i+1], "=") && toks[i+2].kind == tokIdent &&
			isTypeName(toks[i+2].text) && i+3 < len(toks) && isPunct(toks[i+3], "("):
			out[toks[i].text] = append(out[toks[i].text], varAt{line: toks[i].line, ty: toks[i+2].text})
		case isPunct(toks[i+1], ":") && toks[i+2].kind == tokIdent && isTypeName(toks[i+2].text):
			out[toks[i].text] = append(out[toks[i].text], varAt{line: toks[i].line, ty: toks[i+2].text})
		}
	}
	return out
}

type varAt struct {
	line int
	ty   string
}

// pyVars maps a variable to its typed bindings in source order.
type pyVars map[string][]varAt

// at is the type of name's nearest binding at or before line, or, when it is
// bound only below (a Go struct field, a Java field declared after the method
// that uses it), its first binding.
func (v pyVars) at(name string, line int) (string, bool) {
	list := v[name]
	if len(list) == 0 {
		return "", false
	}
	ty := list[0].ty
	for _, b := range list {
		if b.line > line {
			break
		}
		ty = b.ty
	}
	return ty, true
}

// add records a typed binding.
func (v pyVars) add(name string, line int, ty string) {
	v[name] = append(v[name], varAt{line: line, ty: ty})
}

// pySessionHandles collects identifiers bound to a Session.
//
// `session` itself is accepted as a handle name because it is SQLAlchemy's own
// documented spelling for the object and `db.session` is Flask-SQLAlchemy's —
// but only inside a file that already imports SQLAlchemy, which is what keeps
// an unrelated `session.get(...)` on an HTTP client out of the graph.
func pySessionHandles(toks []token) map[string]bool {
	out := map[string]bool{"session": true, "Session": true, "db_session": true}
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].kind != tokIdent {
			continue
		}
		// `db = sessionmaker(...)`.
		if isPunct(toks[i+1], "=") && toks[i+2].kind == tokIdent && pySessionFactories[toks[i+2].text] {
			out[toks[i].text] = true
			continue
		}
		// `db: AsyncSession` and `db: Optional[Session]`: the annotation states
		// what the parameter is, which is the commonest spelling in FastAPI
		// (`db: AsyncSession = Depends(get_db)`).
		if isPunct(toks[i+1], ":") {
			for k := i + 2; k < len(toks) && k <= i+6; k++ {
				if toks[k].kind == tokIdent && pySessionTypes[toks[k].text] {
					out[toks[i].text] = true
					break
				}
				if toks[k].kind != tokIdent && !isPunct(toks[k], "[") && !isPunct(toks[k], ".") {
					break
				}
			}
			continue
		}
		// `async with SessionLocal() as s:` / `with self.session_factory() as s:`.
		if toks[i].text == "as" && i > 0 && isPunct(toks[i-1], ")") && toks[i+1].kind == tokIdent {
			depth := 0
			for k := i - 1; k >= 0 && k >= i-40; k-- {
				if isPunct(toks[k], ")") {
					depth++
				} else if isPunct(toks[k], "(") {
					depth--
					if depth == 0 {
						if k > 0 && toks[k-1].kind == tokIdent && strings.Contains(strings.ToLower(toks[k-1].text), "session") {
							out[toks[i+1].text] = true
						}
						break
					}
				}
			}
		}
	}
	return out
}

// pyChainAccess classifies one chain.
func pyChainAccess(c chain, ents pyEntityIndex, vars pyVars, handles map[string]bool) (ORMStatement, bool) {
	// A Core constructor: `select(Order)`, `insert(orders)`. Recognised on its
	// own, because it is a statement in its own right and is usually handed to
	// `session.execute(...)` where the outer chain names no entity.
	if len(c.segs) >= 1 && c.segs[0].called {
		if access, ok := pyConstructors[c.segs[0].name]; ok {
			if m, ok := pyEntityFrom(c.segs[0].args, ents, vars, c.line); ok {
				return mustEmit("sqlalchemy", "sqlalchemy."+c.segs[0].name, pyTerminalOverride(c, access), c.line, m)
			}
		}
	}

	// The entity a statement reads can be named after the constructor:
	// select(func.count()).select_from(Order), select(Order.id).join(Item).
	if len(c.segs) >= 1 && c.segs[0].called && pyConstructors[c.segs[0].name] != "" {
		for _, sg := range c.segs[1:] {
			if sg.called && pyJoins[sg.name] {
				if m, ok := pyEntityFrom(sg.args, ents, vars, c.line); ok {
					return mustEmit("sqlalchemy", "sqlalchemy."+sg.name, pyTerminalOverride(c, pyConstructors[c.segs[0].name]), c.line, m)
				}
			}
		}
	}

	onSession := false
	for _, s := range c.segs {
		if !s.called && handles[s.name] {
			onSession = true
		}
	}

	// `Order.query.filter_by(...).all()` — Flask-SQLAlchemy's spelling, where
	// the entity is the chain's own root.
	if len(c.segs) >= 2 && !c.segs[0].called && c.segs[1].name == "query" && !c.segs[1].called {
		if m, ok := ents.lookup(c.segs[0].name); ok {
			return mustEmit("sqlalchemy", "sqlalchemy.query", pyTerminalOverride(c, AccessRead), c.line, m)
		}
	}

	for _, s := range c.segs {
		if !s.called {
			continue
		}
		var access Access
		switch {
		case pyRead[s.name]:
			if !onSession {
				continue
			}
			access = AccessRead
		case pyWrite[s.name]:
			if !onSession {
				continue
			}
			access = AccessWrite
		default:
			continue
		}
		if m, ok := pyEntityFrom(s.args, ents, vars, c.line); ok {
			return mustEmit("sqlalchemy", "sqlalchemy."+s.name, pyTerminalOverride(c, access), c.line, m)
		}
	}
	return ORMStatement{}, false
}

// pyTerminalOverride upgrades a read to a write when the chain ends in one:
// `session.query(Order).filter(...).delete()` is a delete, and reporting it as
// a read would hide the only write in the file.
func pyTerminalOverride(c chain, base Access) Access {
	for _, s := range c.segs {
		if !s.called {
			continue
		}
		if s.name == "delete" || s.name == "update" {
			return AccessWrite
		}
	}
	return base
}

// pyEntityFrom resolves an argument list to a declared table.
func pyEntityFrom(args []token, ents pyEntityIndex, vars pyVars, line int) (mapping, bool) {
	for _, t := range args {
		if t.kind != tokIdent {
			continue
		}
		if m, ok := ents.lookup(t.text); ok {
			return m, true
		}
		if ty, ok := vars.at(t.text, line); ok {
			if m, ok := ents.lookup(ty); ok {
				return m, true
			}
		}
	}
	return mapping{}, false
}

func mustEmit(framework, verb string, access Access, line int, m mapping) (ORMStatement, bool) {
	return emit(framework, verb, access, line, m.certain, m.table)
}
