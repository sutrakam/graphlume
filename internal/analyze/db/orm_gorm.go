package db

import (
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// GORM (gorm.io/gorm).
//
// # The gate
//
// Two conditions, both required, before a single access is reported. The FILE
// must name GORM — the import path `gorm.io/gorm`, its predecessor
// `github.com/jinzhu/gorm`, or a `gorm:"..."` struct tag. And the CHAIN must
// either hang off a value declared as `*gorm.DB` or call a method that is
// GORM's own vocabulary (`Model`, `Table`, `Preload`, `Migrator`, ...).
//
// Neither is optional. `Delete`, `Save`, `Find` and `Count` are words that
// appear on caches, slices, wrappers and test doubles; a scan that reported
// them because the file also happens to import GORM would put a table behind
// every method call in the file.
//
// # What a table name is derived from
//
//  1. `Table("orders")` — stated outright.
//  2. `TableName() string { return "orders" }` on the entity — also stated.
//  3. `Model(&Order{})`, `Create(&Order{})`, `AutoMigrate(&Order{})` — the
//     entity type, mapped by GORM's default NamingStrategy: snake_case, then
//     pluralised. `OrderItem` -> `order_items`. Not certain: `SingularTable`
//     is a one-line configuration change.
//     A type whose TableName method is not in this file is staged as a
//     reference that carries this default (gormEntityRef): the method may be
//     in another file of the type's package, which only the whole run shows.
//  4. `Find(&orders)` — the variable's declared element type, when the file
//     declares it. Not certain, because the type map here is file-scoped
//     rather than block-scoped.
//
// A chain that resolves to none of these is dropped. `db.Find(&rows)` where
// `rows` is declared in another file names no table, and turning `rows` into
// one would be the fabrication the SQL side's whole false-positive gate exists
// to prevent.

// gormWrite are the operations that modify rows. `Save` is here rather than in
// read-write because GORM's Save is an upsert of the value it was handed, not a
// read-then-write of other rows.
var gormWrite = map[string]bool{
	"Create": true, "CreateInBatches": true, "Save": true, "Update": true,
	"Updates": true, "UpdateColumn": true, "UpdateColumns": true,
	"Delete": true,
}

var gormRead = map[string]bool{
	"First": true, "Last": true, "Take": true, "Find": true,
	"FindInBatches": true, "Scan": true, "Count": true, "Pluck": true,
	"Row": true, "Rows": true, "FirstOrInit": true,
}

// gormReadWrite is the one operation that provably does both in a single call:
// FirstOrCreate looks the row up and inserts it when it is missing.
var gormReadWrite = map[string]bool{"FirstOrCreate": true}

// gormDDL are Migrator operations and AutoMigrate, which change the schema
// rather than the data — the distinction migration impact turns on.
var gormDDL = map[string]bool{
	"AutoMigrate": true, "CreateTable": true, "DropTable": true,
	"RenameTable": true, "AddColumn": true, "DropColumn": true,
	"AlterColumn": true, "RenameColumn": true, "CreateIndex": true,
	"DropIndex": true, "CreateConstraint": true, "DropConstraint": true,
}

// gormVocabulary is the framework-spelling half of the gate. Every entry is a
// method GORM defines and ordinary Go code does not casually spell.
var gormVocabulary = map[string]bool{
	"Model": true, "Table": true, "Preload": true, "Joins": true,
	"Migrator": true, "AutoMigrate": true, "Unscoped": true, "Clauses": true,
	"Scopes": true, "Omit": true, "FirstOrCreate": true, "FirstOrInit": true,
	"WithContext": true, "Association": true, "Attrs": true, "Assign": true,
}

// gormTakesEntityArgs are the operations whose arguments name the entity
// directly, so an argument scan is reading a declaration rather than guessing.
var gormTakesEntityArgs = map[string]bool{
	"Model": true, "AutoMigrate": true, "CreateTable": true, "DropTable": true,
	"Create": true, "CreateInBatches": true, "Save": true, "Delete": true,
	"First": true, "Last": true, "Take": true, "Find": true,
	"FindInBatches": true, "Scan": true, "FirstOrCreate": true,
	"FirstOrInit": true, "Migrator": true, "Updates": true,
}

func gormStatements(src string) []ORMStatement {
	hasTableName := strings.Contains(src, "TableName()")
	toks := lexBraced(src)
	if !usesGORM(toks) {
		if !hasTableName {
			return nil
		}
		// A model file need not import GORM: its interface asks only for a
		// method. Only the method is read here, in its strictest shape.
		return goTableNameStatements(toks)
	}
	match := matchIndex(toks)

	overrides := gormTableNameMethods(toks, match)
	imports := goImportNames(toks)
	handles := gormHandles(toks)
	vars := goVarTypes(toks)

	var out []ORMStatement

	// An explicit TableName() states the table outright, which makes the
	// declaring file the table's home — the same reason a CREATE TABLE
	// declares the node rather than a query against it.
	structs := goStructBodies(toks, match)
	for _, d := range overrides.order {
		if st, ok := emit("gorm", "gorm.TableName", AccessDDL, overrides.line[d], true, overrides.table[d]); ok {
			if body, ok := structs[d]; ok {
				st.Defs = gormStructColumns(toks, body, structs)
				for _, c := range st.Defs {
					st.Columns = append(st.Columns, c.Name)
				}
			}
			out = append(out, st)
		}
	}

	for _, c := range chainsIn(toks, match) {
		if !gormChainQualifies(c, handles) {
			continue
		}
		out = append(out, gormJoins(c)...)
		op, access := gormOperation(c)
		if access == "" {
			continue
		}
		tables, certain := gormTables(c, overrides, vars, imports)
		if len(tables) == 0 {
			continue
		}
		if st, ok := emit("gorm", "gorm."+op, access, c.line, certain, tables...); ok {
			out = append(out, st)
		}
	}
	return out
}

// usesGORM is the file-level half of the gate.
func usesGORM(toks []token) bool {
	for _, t := range toks {
		if t.kind != tokString {
			continue
		}
		if t.text == "gorm.io/gorm" || strings.HasPrefix(t.text, "gorm.io/") ||
			strings.HasSuffix(t.text, "jinzhu/gorm") || strings.Contains(t.text, `gorm:"`) {
			return true
		}
	}
	return false
}

// gormChainQualifies is the chain-level half of the gate.
func gormChainQualifies(c chain, handles map[string]bool) bool {
	for _, s := range c.segs {
		if !s.called && handles[s.name] {
			return true
		}
	}
	return c.hasCall(gormVocabulary)
}

// gormHandles collects identifiers declared as `*gorm.DB`, wherever the
// declaration appears: a struct field, a parameter, a var, a return type.
//
// The scan is for the TYPE, not for a name. `db` is a bare name that means
// anything; `*gorm.DB` is GORM saying so.
func gormHandles(toks []token) map[string]bool {
	out := make(map[string]bool)
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != "gorm" {
			continue
		}
		if !isPunct(toks[i+1], ".") || toks[i+2].kind != tokIdent || toks[i+2].text != "DB" {
			continue
		}
		// Walk back over the pointer star and any `var`/`(`/`,` to the name.
		j := i - 1
		if j >= 0 && isPunct(toks[j], "*") {
			j--
		}
		if j >= 0 && toks[j].kind == tokIdent && toks[j].text != "var" && toks[j].text != "func" {
			out[toks[j].text] = true
		}
	}
	return out
}

// gormOperation picks the operation a chain performs and the access it implies.
//
// The LAST recognised operation wins, because a chain is read left to right and
// its terminal call is what runs — `db.Where(...).Delete(&Order{})` is a delete,
// and `Where` classifies nothing on its own. DDL outranks the rest so
// `db.Migrator().CreateTable(&Order{})` is not read as a create of rows.
func gormOperation(c chain) (string, Access) {
	op, access := "", Access("")
	for _, s := range c.segs {
		if !s.called {
			continue
		}
		switch {
		case gormDDL[s.name]:
			return s.name, AccessDDL
		case gormReadWrite[s.name]:
			op, access = s.name, AccessReadWrite
		case gormWrite[s.name]:
			op, access = s.name, AccessWrite
		case gormRead[s.name]:
			op, access = s.name, AccessRead
		}
	}
	return op, access
}

// gormTables resolves the table or tables a chain targets.
func gormTables(c chain, overrides gormOverrides, vars pyVars, imports map[string]string) ([]string, bool) {
	// 1. Stated outright. `Table("orders o")` carries an alias; the table is
	//    the first field, and nothing else in that string is a name.
	if seg, ok := c.call("Table"); ok {
		if name, ok := firstString(seg.args); ok {
			if f := strings.Fields(name); len(f) > 0 && isIdentifier(f[0]) {
				return []string{unqualify(f[0])}, true
			}
		}
	}

	// 2. The entity, from whichever argument list names one. Model first: when
	//    a chain has both, Model is the statement's subject and the terminal
	//    argument is only where the result lands.
	var types []string
	if seg, ok := c.call("Model"); ok {
		types = entityTypesIn(seg.args)
	}
	if len(types) == 0 {
		for _, s := range c.segs {
			if s.called && gormTakesEntityArgs[s.name] {
				if t := entityTypesIn(s.args); len(t) > 0 {
					types = append(types, t...)
				}
			}
		}
	}
	var tables []string
	for _, ty := range types {
		if m, ok := overrides.table[ty]; ok {
			tables = append(tables, m)
			continue
		}
		tables = append(tables, gormEntityRef(ty, imports))
	}
	if len(tables) > 0 {
		// A chain naming several entities (AutoMigrate) is certain only if
		// every one of them stated its table.
		return tables, allOverridden(types, overrides)
	}

	// 3. The destination variable's element type, when this file declares it.
	//    File-scoped rather than block-scoped, hence never certain.
	for _, s := range c.segs {
		if !s.called || !gormTakesEntityArgs[s.name] {
			continue
		}
		for k, t := range s.args {
			if t.kind != tokIdent {
				continue
			}
			// A whole argument, `dst` or `&dst`: not the `a` or the `ID` of
			// `Where(a.ID)`, which is a value and not where rows land, and
			// not the `db` of a declaration `func AutoMigrate(db *gorm.DB)`,
			// which is a parameter and no call at all.
			if k+1 < len(s.args) && !isPunct(s.args[k+1], ",") {
				continue
			}
			if k > 0 && !isPunct(s.args[k-1], ",") && !isPunct(s.args[k-1], "&") {
				continue
			}
			if k > 1 && isPunct(s.args[k-1], "&") && !isPunct(s.args[k-2], ",") {
				continue
			}
			if ty, ok := vars.at(t.text, c.line); ok {
				if ty == "DB" || strings.HasSuffix(ty, ".DB") {
					// The gorm handle itself (`d *gorm.DB` handed to an
					// application function called AutoMigrate): no entity.
					continue
				}
				if m, ok := overrides.table[ty]; ok {
					return []string{m}, false
				}
				return []string{gormEntityRef(ty, imports)}, false
			}
		}
	}
	return nil, false
}

func allOverridden(types []string, overrides gormOverrides) bool {
	for _, ty := range types {
		if _, ok := overrides.table[ty]; !ok {
			return false
		}
	}
	return len(types) > 0
}

// gormDefaultTable is GORM's documented default NamingStrategy: the struct name
// snake_cased and pluralised.
func gormDefaultTable(typeName string) string {
	return pluralise(snakeCase(typeName))
}

// gormEntityRef is a type whose table this file does not state: a reference
// to the type that carries GORM's default name for it, and the package the
// type is in, as `~<default>@<import path>` or `~<default>@.` for this
// file's own package. The binding pass (registry.ormModels) looks for the
// type's TableName method in that package and takes the default when there is
// none.
func gormEntityRef(ty string, imports map[string]string) string {
	pkg, name := ".", ty
	if i := strings.LastIndexByte(ty, '.'); i >= 0 {
		name = ty[i+1:]
		if pkg = imports[ty[:i]]; pkg == "" {
			// A qualifier no import explains names no package to look in.
			return gormDefaultTable(name)
		}
	}
	return model.ConventionRef(gormDefaultTable(name), pkg, name)
}

// goImportNames maps the name a Go file uses for each package it imports to
// the package's path: the alias, else the last segment of the path that is
// not a major version.
func goImportNames(toks []token) map[string]string {
	out := map[string]string{}
	add := func(i int) {
		p := toks[i].text
		if i > 0 && toks[i-1].kind == tokIdent && toks[i-1].text != "import" && toks[i-1].line == toks[i].line {
			out[toks[i-1].text] = p
			return
		}
		segs := strings.Split(p, "/")
		last := segs[len(segs)-1]
		if len(segs) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
			last = segs[len(segs)-2]
		}
		out[last] = p
	}
	for i := 0; i < len(toks); i++ {
		if toks[i].kind != tokIdent {
			continue
		}
		switch toks[i].text {
		case "func", "type":
			return out
		case "import":
			for j := i + 1; j < len(toks); j++ {
				if toks[j].kind == tokString {
					add(j)
					if !isPunct(toks[i+1], "(") {
						break
					}
				}
				if isPunct(toks[j], ")") {
					break
				}
			}
		}
	}
	return out
}

// goTableNameStatements reads the table names a Go file that never mentions
// GORM states through `func (T) TableName() string { return "..." }`. Every
// other shape of the method is left alone: without GORM in the file, the
// literal is the only thing that says this is a table's name.
func goTableNameStatements(toks []token) []ORMStatement {
	match := matchIndex(toks)
	ov := gormTableNameMethods(toks, match)
	var out []ORMStatement
	for _, d := range ov.order {
		if !ov.plain[d] {
			continue
		}
		if st, ok := emit("gorm", goTableNameVerb, AccessDDL, ov.line[d], true, ov.table[d]); ok {
			out = append(out, st)
		}
	}
	return out
}

// goTableNameVerb is a TableName method in a file that does not name GORM.
const goTableNameVerb = "gorm.TableName()"

// entityTypesIn finds composite-literal type names in an argument list:
// `&Order{}`, `Order{}`, `[]Order{}`, `&[]Order{}`, `&pkg.Order{}`.
//
// The literal's brace is what makes this structural rather than a guess — an
// identifier followed by `{` in an argument position is a composite literal and
// nothing else.
func entityTypesIn(args []token) []string {
	var out []string
	for i := 0; i+1 < len(args); i++ {
		if args[i].kind != tokIdent || !isPunct(args[i+1], "{") {
			continue
		}
		if !isTypeName(args[i].text) {
			continue
		}
		out = append(out, goQualified(args, i))
	}
	return out
}

// goQualified is the type name at i with the package qualifier before it.
func goQualified(toks []token, i int) string {
	if i > 1 && isPunct(toks[i-1], ".") && toks[i-2].kind == tokIdent {
		return toks[i-2].text + "." + toks[i].text
	}
	return toks[i].text
}

// gormOverrides is the entity-to-table map a file states through TableName
// methods, kept in declaration order so output does not depend on map
// iteration.
type gormOverrides struct {
	order []string
	table map[string]string
	line  map[string]int
	// plain marks a method that returns string and does nothing but return
	// one literal, or one constant of the file.
	plain map[string]bool
}

// gormTableNameMethods reads `func (o Order) TableName() string { return "..." }`.
//
// Matched on the method's full shape — receiver, the name TableName, an empty
// parameter list — rather than on the word, so a field or a local called
// TableName is not mistaken for the declaration.
func gormTableNameMethods(toks []token, match []int) gormOverrides {
	ov := gormOverrides{table: map[string]string{}, line: map[string]int{}, plain: map[string]bool{}}
	for i := 0; i+3 < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != "TableName" {
			continue
		}
		if !isPunct(toks[i+1], "(") || !isPunct(toks[i+2], ")") {
			continue
		}
		if i == 0 || !isPunct(toks[i-1], ")") {
			continue
		}
		open := match[i-1]
		if open < 0 || open+1 >= i-1 {
			continue
		}
		// The receiver type is the last identifier in `(o *Order)`.
		recv := ""
		for j := open + 1; j < i-1; j++ {
			if toks[j].kind == tokIdent {
				recv = toks[j].text
			}
		}
		if !isTypeName(recv) {
			continue
		}
		// The returned literal, within the method body.
		body := i + 3
		for ; body < len(toks) && !isPunct(toks[body], "{"); body++ {
		}
		end := len(toks)
		if body < len(toks) && match[body] >= 0 {
			end = match[body]
		}
		state := func(name string, plain bool) {
			name = strings.TrimSpace(name)
			if name == "" || !isIdentifier(name) {
				return
			}
			if _, dup := ov.table[recv]; !dup {
				ov.order = append(ov.order, recv)
			}
			ov.table[recv] = unqualify(name)
			ov.line[recv] = toks[i].line
			ov.plain[recv] = plain
		}
		// `{ return X }`: X is the name, a literal or a constant of this file
		// (what gorm/gen writes).
		if body+3 < len(toks) && end == body+3 && toks[body+1].text == "return" {
			plain := body == i+4 && toks[i+3].text == "string"
			switch v := toks[body+2]; v.kind {
			case tokString:
				state(v.text, plain)
			case tokIdent:
				state(goStringConst(toks, v.text), plain)
			}
			continue
		}
		for j := body; j < end; j++ {
			if toks[j].kind != tokString {
				continue
			}
			if isPunct(toks[j-1], "+") || j+1 < end && isPunct(toks[j+1], "+") {
				// A piece of a name built at run time is not the name.
				break
			}
			state(toks[j].text, false)
			break
		}
	}
	return ov
}

// goStringConst is the value of `name = "..."` in a const or var declaration
// of the file, "" when it is not declared as one literal.
func goStringConst(toks []token, name string) string {
	for i := 1; i+2 < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != name || isPunct(toks[i-1], ".") {
			continue
		}
		j := i + 1
		if toks[j].kind == tokIdent && toks[j].text == "string" {
			j++
		}
		if j+1 >= len(toks) || !isPunct(toks[j], "=") || toks[j+1].kind != tokString {
			continue
		}
		if j+2 < len(toks) && isPunct(toks[j+2], "+") {
			return ""
		}
		return toks[j+1].text
	}
	return ""
}

// goVarTypes maps a variable to the entity type it holds, for the declaration
// forms that state a type outright.
//
// Only those forms. `u := repo.Load()` states no type and is not guessed at;
// treating `Load` as an entity would put a table called `loads` in the graph.
func goVarTypes(toks []token) pyVars {
	out := pyVars{}
	for i := 1; i+1 < len(toks); i++ {
		name, at := "", -1
		switch {
		case toks[i].kind == tokIdent && toks[i].text == "var" && toks[i+1].kind == tokIdent:
			// var orders []Order
			name, at = toks[i+1].text, i+2
		case toks[i].kind == tokIdent && i+2 < len(toks) &&
			isPunct(toks[i+1], ":") && isPunct(toks[i+2], "="):
			// orders := []Order{}
			name, at = toks[i].text, i+3
		case toks[i].kind == tokIdent && (isPunct(toks[i-1], "(") || isPunct(toks[i-1], ",")) &&
			!isPunct(toks[i+1], "."):
			// A parameter or a struct field: `func f(o *Order)`. The type is
			// stated at the declaration, which is the whole reason `repo.Save(o)`
			// can be attributed to a table at all. An argument that selects a
			// field (`Where(a.ID)`) declares nothing: read as one, it retyped
			// `a` as `ID` and the next `Find(&a)` wrote table `ids`.
			name, at = toks[i].text, i+1
		}
		if name == "" || at >= len(toks) || isTypeName(name) {
			continue
		}
		if ty := goDeclaredType(toks, at); ty != "" {
			out.add(name, toks[i].line, ty)
		}
	}
	return out
}

// goDeclaredType reads a type expression, and returns the type it names.
//
// A type expression is pointers, slices, qualification and identifiers, and
// nothing else. The scan stops at the end of the line and at the first token
// that cannot appear in one, so `x := repo.Load()` yields nothing: `(` means a
// call, and a call states no type. That refusal is the point — treating `Load`
// as an entity would put a table called `loads` in the graph.
func goDeclaredType(toks []token, i int) string {
	limit := i + 10
	if limit > len(toks) {
		limit = len(toks)
	}
	line := toks[i].line
	last, at := "", 0
	makeOrNew := false
	for j := i; j < limit && toks[j].line == line; j++ {
		t := toks[j]
		switch {
		case isPunct(t, "&"), isPunct(t, "*"), isPunct(t, "["), isPunct(t, "]"), isPunct(t, "."):
			continue
		case t.kind == tokIdent && last == "" && (t.text == "make" || t.text == "new"):
			makeOrNew = true
			continue
		case isPunct(t, "(") && makeOrNew:
			continue
		case t.kind == tokIdent:
			last, at = t.text, j
			continue
		case isPunct(t, "("):
			// `Load(` — a call, not a type.
			return ""
		}
		break
	}
	if isTypeName(last) {
		return goQualified(toks, at)
	}
	return ""
}

// structBody is the token range of a struct type's braces, exclusive.
type structBody struct{ open, close int }

// goStructBodies finds every `type Name struct { ... }` in the file.
func goStructBodies(toks []token, match []int) map[string]structBody {
	out := map[string]structBody{}
	for i := 0; i+3 < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != "type" || toks[i+1].kind != tokIdent ||
			toks[i+2].text != "struct" || !isPunct(toks[i+3], "{") {
			continue
		}
		if c := match[i+3]; c > i+3 {
			out[toks[i+1].text] = structBody{open: i + 3, close: c}
		}
	}
	return out
}

// gormModelColumns are what embedding gorm.Model adds to a struct.
var gormModelColumns = []ColumnDef{
	{Name: "id", Type: "uint", Op: OpDeclare},
	{Name: "created_at", Type: "time.time", Op: OpDeclare},
	{Name: "updated_at", Type: "time.time", Op: OpDeclare},
	{Name: "deleted_at", Type: "gorm.deletedat", Op: OpDeclare},
}

// gormStructColumns reads the columns a GORM entity struct declares.
//
// GORM maps every exported field to a column named by its `column:` tag, or
// by the NamingStrategy's snake_case of the field name (`UserID` ->
// `user_id`). A field tagged `gorm:"-"` is not mapped. A field holding
// another struct of this file, a slice of anything but bytes, or a tag that
// declares a relation (foreignKey, references, many2many, polymorphic) is an
// association and its columns belong to the other table. An embedded
// gorm.Model adds id, created_at, updated_at and deleted_at; another
// embedded struct is not followed.
func gormStructColumns(toks []token, body structBody, structs map[string]structBody) []ColumnDef {
	var out []ColumnDef
	for i := body.open + 1; i < body.close; {
		// One line of the struct body.
		j := i
		for j < body.close && toks[j].line == toks[i].line {
			j++
		}
		out = append(out, gormFieldLine(toks[i:j], structs)...)
		i = j
	}
	return out
}

func gormFieldLine(line []token, structs map[string]structBody) []ColumnDef {
	var tag string
	if n := len(line); n > 0 && line[n-1].kind == tokString {
		tag = gormTag(line[n-1].text)
		line = line[:n-1]
	}
	if len(line) == 0 || line[0].kind != tokIdent {
		return nil
	}
	if tag == "-" || strings.HasPrefix(tag, "-:") {
		return nil
	}
	// Embedded: `gorm.Model`, `Base`, `*Base`.
	if len(line) == 3 && line[0].text == "gorm" && isPunct(line[1], ".") && line[2].text == "Model" {
		return append([]ColumnDef(nil), gormModelColumns...)
	}
	if len(line) == 1 {
		return nil
	}
	// Names: `A, B int`.
	var names []string
	k := 0
	for k < len(line) && line[k].kind == tokIdent {
		names = append(names, line[k].text)
		k++
		if k < len(line) && isPunct(line[k], ",") {
			k++
			continue
		}
		break
	}
	if k >= len(line) {
		return nil
	}
	var typ strings.Builder
	for _, t := range line[k:] {
		typ.WriteString(t.text)
	}
	ty := typ.String()
	bare := strings.TrimLeft(ty, "*")
	if _, assoc := structs[bare]; assoc {
		return nil
	}
	if strings.HasPrefix(bare, "[]") && bare != "[]byte" && bare != "[]uint8" {
		return nil
	}
	settings := gormSettings(tag)
	for _, rel := range []string{"foreignkey", "references", "many2many", "polymorphic", "embedded"} {
		if _, ok := settings[rel]; ok {
			return nil
		}
	}
	var out []ColumnDef
	for _, n := range names {
		if !isTypeName(n) {
			continue // unexported: GORM does not map it
		}
		col := snakeCase(n)
		if c := settings["column"]; c != "" && len(names) == 1 {
			col = strings.ToLower(c)
		}
		out = append(out, ColumnDef{Name: col, Type: strings.ToLower(ty), Op: OpDeclare})
	}
	return out
}

// gormTag returns the value of the gorm key in a struct tag
// (`json:"id" gorm:"column:user_id;not null"` -> `column:user_id;not null`).
func gormTag(tag string) string {
	const key = `gorm:"`
	i := strings.Index(tag, key)
	if i < 0 {
		return ""
	}
	rest := tag[i+len(key):]
	if j := strings.IndexByte(rest, '"'); j >= 0 {
		return strings.TrimSpace(rest[:j])
	}
	return ""
}

// gormSettings splits a gorm tag value into its settings, keys lowercased.
func gormSettings(tag string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(tag, ";") {
		k, v, _ := strings.Cut(part, ":")
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}
