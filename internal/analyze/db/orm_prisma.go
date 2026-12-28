package db

import "strings"

// Prisma ORM (prisma.io).
//
// # Two declarations: Schema and Client
//
// Prisma splits persistence across two representations:
//   - `schema.prisma`: `model User { id Int @id @@map("users") }` declares
//     the schema, table mappings, and columns.
//   - TypeScript / JavaScript client: `prisma.user.findMany()` or
//     `prisma.order.create()` performs typed queries and mutations against models.
//
// # The gate
//
// For TypeScript / JavaScript, the file must reference `@prisma/client`,
// `PrismaClient`, or a known Prisma handle (`prisma`, `prismaClient`).
// Plain calls to methods named `findMany` or `create` on arbitrary objects
// are ignored to avoid false positives.

var prismaRead = map[string]bool{
	"findUnique":        true,
	"findUniqueOrThrow": true,
	"findFirst":         true,
	"findFirstOrThrow":  true,
	"findMany":          true,
	"count":             true,
	"aggregate":         true,
	"groupBy":           true,
	"$queryRaw":         true,
	"$queryRawUnsafe":   true,
}

var prismaWrite = map[string]bool{
	"create":              true,
	"createMany":          true,
	"createManyAndReturn": true,
	"update":              true,
	"updateMany":          true,
	"delete":              true,
	"deleteMany":          true,
	"upsert":              true,
	"$executeRaw":         true,
	"$executeRawUnsafe":   true,
}

// prismaSchemaStatements extracts table declarations and their columns from
// schema.prisma.
//
// A model's columns are its scalar fields: one per line, `name Type`, with
// the column named by the field unless `@map("column")` renames it. A field
// whose type is another model, or that carries `@relation`, is a relation:
// the foreign key lives in the scalar field its `fields: [...]` names, which
// is a column of its own, and the relation field is no column at all. An
// enum-typed field is a column.
func prismaSchemaStatements(src string) []ORMStatement {
	toks := lexBraced(src)
	models := prismaBlockNames(toks)
	var out []ORMStatement

	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tokIdent || t.text != "model" {
			continue
		}
		// Expect: model <Name> { ... }
		if i+2 >= len(toks) || toks[i+1].kind != tokIdent || toks[i+2].text != "{" {
			continue
		}
		modelName := toks[i+1].text
		modelLine := t.line

		// Scan inside block until matching }
		depth := 0
		tableName := snakeCase(modelName)
		mapped := false
		var defs []ColumnDef

		j := i + 2
		for ; j < len(toks); j++ {
			tok := toks[j]
			if tok.text == "{" {
				depth++
				continue
			}
			if tok.text == "}" {
				depth--
				if depth == 0 {
					break
				}
				continue
			}
			if depth != 1 {
				continue
			}
			// @@map("custom_table_name")
			if tok.text == "@" && j+4 < len(toks) && toks[j+1].text == "@" && toks[j+2].text == "map" &&
				toks[j+3].text == "(" && toks[j+4].kind == tokString && prismaName(toks[j+4].text) {
				tableName = strings.ToLower(toks[j+4].text)
				mapped = true
			}
			// @@map(name: "custom_table_name"), the named-argument spelling.
			if tok.text == "@" && j+6 < len(toks) && toks[j+1].text == "@" && toks[j+2].text == "map" &&
				toks[j+3].text == "(" && toks[j+4].text == "name" && toks[j+5].text == ":" &&
				toks[j+6].kind == tokString && prismaName(toks[j+6].text) {
				tableName = strings.ToLower(toks[j+6].text)
				mapped = true
			}
			// A field: the first token of its line, then its type on the same line.
			if tok.kind != tokIdent || (j > 0 && toks[j-1].line == tok.line) {
				continue
			}
			if j+1 >= len(toks) || toks[j+1].kind != tokIdent || toks[j+1].line != tok.line {
				continue
			}
			if d, ok := prismaField(toks, j, models); ok {
				defs = append(defs, d)
			}
		}
		i = j

		stmt, ok := emit("prisma", "prisma.model", AccessDDL, modelLine, mapped || !isCompound(modelName), tableName)
		if !ok {
			continue
		}
		stmt.Defs = defs
		for _, d := range defs {
			stmt.Columns = append(stmt.Columns, d.Name)
		}
		out = append(out, stmt)
	}
	return out
}

// prismaBlockNames collects the names of the schema's models and composite
// types: a field of one of those types is a relation or an embedded
// document, not a column.
func prismaBlockNames(toks []token) map[string]bool {
	out := map[string]bool{}
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].kind == tokIdent && (toks[i].text == "model" || toks[i].text == "type") &&
			toks[i+1].kind == tokIdent && toks[i+2].text == "{" {
			out[toks[i+1].text] = true
		}
	}
	return out
}

// prismaField reads the field whose name is toks[at]: its column name and
// type, or false when it is a relation and declares no column.
func prismaField(toks []token, at int, models map[string]bool) (ColumnDef, bool) {
	name, typ := toks[at].text, toks[at+1].text
	if models[typ] {
		return ColumnDef{}, false
	}
	column := name
	suffix := ""
	line := toks[at].line
	for k := at + 2; k < len(toks) && toks[k].line == line; k++ {
		switch {
		case k == at+2 && toks[k].text == "?":
			suffix = "?"
		case k == at+2 && toks[k].text == "[" && k+1 < len(toks) && toks[k+1].text == "]":
			suffix = "[]"
		case toks[k].text == "@" && k+1 < len(toks) && toks[k+1].text == "relation":
			return ColumnDef{}, false
		case toks[k].text == "@" && k+4 < len(toks) && toks[k+1].text == "map" &&
			toks[k+2].text == "(" && toks[k+3].kind == tokString && toks[k-1].text != "@" && prismaName(toks[k+3].text):
			column = toks[k+3].text
		}
	}
	return ColumnDef{Name: strings.ToLower(column), Type: strings.ToLower(typ) + suffix, Op: OpDeclare}, true
}

// prismaClientStatements extracts Prisma Client operations in TypeScript/JavaScript.
func prismaClientStatements(src string) []ORMStatement {
	toks := lexBraced(src)
	// A client another module creates and this file imports, under whatever
	// name (`import { db } from "@/lib/db"`): the file shows no Prisma
	// import, so each `db.post.delete(…)` is staged as a reference to the
	// model with the module the client came from, and is a table access only
	// if the schema declares that model (internal/registry).
	var imported map[string]pyImport
	if !usesPrisma(toks) {
		imported = map[string]pyImport{}
		for name, imp := range jsLocalImports(src) {
			l := strings.ToLower(name)
			if l == "db" || l == "database" || l == "client" || strings.Contains(l, "prisma") {
				imported[name] = imp
			}
		}
		if len(imported) == 0 {
			return nil
		}
	}

	txs := prismaTxScopes(toks, func(i int) (pyImport, bool) {
		if imported != nil {
			imp, ok := imported[toks[i].text]
			return imp, ok && (i == 0 || toks[i-1].text != ".")
		}
		return pyImport{}, prismaHandle(toks[i].text)
	})

	var out []ORMStatement
	for i := 0; i < len(toks); i++ {
		// Look for pattern: <receiver> . <model> . <op> (
		// Examples:
		//   prisma.user.findMany(
		//   this.prisma.order.create(
		//   ctx.prisma.payment.delete(
		//   prismaClient.account.update(
		if toks[i].kind != tokIdent {
			continue
		}
		name := toks[i].text
		imp, isImported := imported[name]
		if tx, ok := prismaTxAt(txs, name, i); ok && (i == 0 || toks[i-1].text != ".") {
			imp, isImported = tx.client, imported != nil
		} else if imported != nil && !isImported || imported == nil && !prismaHandle(name) {
			continue
		}
		if i > 0 && toks[i-1].text == "." && imported != nil {
			continue
		}

		if i+4 >= len(toks) {
			continue
		}
		if toks[i+1].text != "." || toks[i+2].kind != tokIdent || toks[i+3].text != "." || toks[i+4].kind != tokIdent {
			continue
		}

		modelName := toks[i+2].text
		op := toks[i+4].text
		opLine := toks[i+4].line

		var access Access
		switch {
		case prismaRead[op]:
			access = AccessRead
		case prismaWrite[op]:
			access = AccessWrite
		default:
			continue
		}

		table := snakeCase(modelName)
		if isImported {
			table = EntityRef(imp.module, modelName)
		}
		if st, ok := emit("prisma", "prisma."+op, access, opLine, false, table); ok {
			out = append(out, st)
		}
	}

	return out
}

// prismaHandle reports a name a Prisma client is known by.
func prismaHandle(name string) bool {
	return name == "prisma" || name == "prismaClient" || name == "db"
}

// prismaTx is a transaction client: the name it has between two tokens, and
// the client it was opened on.
type prismaTx struct {
	name     string
	from, to int
	client   pyImport
}

// prismaTxScopes finds the clients an interactive transaction hands out:
// `prisma.$transaction(async (tx) => { ... })`, where tx is the client inside
// the callback and nowhere else, and a parameter typed
// Prisma.TransactionClient, inside its function. isClient says whether the
// token at i is a client.
func prismaTxScopes(toks []token, isClient func(i int) (pyImport, bool)) []prismaTx {
	var out []prismaTx
	var match []int
	closing := func(i int) int {
		if match == nil {
			match = matchIndex(toks)
		}
		return match[i]
	}
	for i := 0; i+4 < len(toks); i++ {
		if toks[i].kind != tokIdent {
			continue
		}
		if toks[i+1].text == "." && toks[i+2].text == "$transaction" && isPunct(toks[i+3], "(") {
			client, ok := isClient(i)
			end := closing(i + 3)
			if !ok || end < 0 {
				continue
			}
			j := i + 4
			if toks[j].text == "async" {
				j++
			}
			if j < end && toks[j].text == "function" {
				j++
			}
			if j < end && isPunct(toks[j], "(") {
				j++
			}
			if j < end && toks[j].kind == tokIdent {
				out = append(out, prismaTx{toks[j].text, j + 1, end, client})
			}
			continue
		}
		if isPunct(toks[i+1], ":") && toks[i+2].text == "Prisma" && isPunct(toks[i+3], ".") && toks[i+4].text == "TransactionClient" {
			// The body is the first block after the parameter list.
			for j := i + 5; j < len(toks) && !isPunct(toks[j], ";"); j++ {
				if isPunct(toks[j], "{") {
					if end := closing(j); end > 0 {
						out = append(out, prismaTx{name: toks[i].text, from: j, to: end})
					}
					break
				}
			}
		}
	}
	return out
}

func prismaTxAt(txs []prismaTx, name string, i int) (prismaTx, bool) {
	for _, t := range txs {
		if t.name == name && t.from <= i && i < t.to {
			return t, true
		}
	}
	return prismaTx{}, false
}

// usesPrisma checks whether the token stream contains evidence of Prisma Client usage.
func usesPrisma(toks []token) bool {
	for i, t := range toks {
		if t.kind == tokString && (strings.Contains(t.text, "@prisma/client") || strings.Contains(t.text, ".prisma/client")) {
			return true
		}
		if t.kind == tokIdent {
			if t.text == "PrismaClient" {
				return true
			}
			if (t.text == "prisma" || t.text == "prismaClient") && i+1 < len(toks) && toks[i+1].text == "." {
				return true
			}
		}
	}
	return false
}

// prismaName reports whether a @map or @@map argument is a name this index
// can carry: letters, digits, underscores and dollars. Anything else (an
// empty string, a name with a space) is not taken, and the model's own name
// stands, uncertain as a convention always is.
func prismaName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentPart(s[i]) || s[i] >= 0x80 {
			return false
		}
	}
	return true
}
