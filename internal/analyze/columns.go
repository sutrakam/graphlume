package analyze

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/db"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// CaveatMigrationsNotReplayed is attached to every column fact read from an
// incremental change. GraphLume reads each migration on its own and never
// replays the sequence, so a column one migration adds may be renamed or
// dropped by a later one, and the schema at HEAD is not established by it.
const CaveatMigrationsNotReplayed = "incremental_migrations_not_replayed"

// ColumnFact is one statement's claim about one column of one table.
type ColumnFact struct {
	Table  string
	Column string
	// Type is the declared type as written, lowercased; "" when not stated.
	Type      string
	Origin    db.SchemaOrigin
	Op        db.ColumnOp
	Framework string
	Line      int
	// Confidence is never exact: a parsed declaration is not compiler proof.
	Confidence model.Confidence
	Caveat     string
}

// columnConfidence decides how far a column fact can be trusted, and why
// not further.
//
// A snapshot, a Prisma model and an ORM entity state the schema as it is, so
// what they declare is high. A migration states one step: a column it
// creates or adds exists after that step, which is medium, and a column it
// alters, drops or renames away names a state that depends on the order the
// migrations ran, which is low; both carry the caveat. Any other SQL keeps
// the reading a CREATE TABLE has always had, high for what it declares, and
// an ALTER outside a migrations directory is still an incremental change.
func columnConfidence(origin db.SchemaOrigin, op db.ColumnOp) (model.Confidence, string) {
	switch origin {
	case db.OriginSnapshot, db.OriginPrisma, db.OriginORM:
		if op.States() || op == db.OpAlter {
			return model.ConfidenceHigh, ""
		}
		return model.ConfidenceLow, ""
	}
	if op == db.OpDeclare && origin != db.OriginMigration {
		return model.ConfidenceHigh, ""
	}
	if op.States() {
		return model.ConfidenceMedium, CaveatMigrationsNotReplayed
	}
	return model.ConfidenceLow, CaveatMigrationsNotReplayed
}

// statementOrigin is where a statement found in the file at path came from:
// an ORM extractor's declaration is an ORM (or Prisma) source wherever it
// sits, and SQL takes the file's own origin.
func statementOrigin(path string, framework string) db.SchemaOrigin {
	switch framework {
	case "":
		if strings.HasSuffix(strings.ToLower(path), ".sql") {
			return db.SchemaOriginOf(path)
		}
		return db.OriginSQL
	case "prisma":
		return db.OriginPrisma
	default:
		return db.OriginORM
	}
}

// columnFacts turns a statement's column definitions into facts.
func columnFacts(stmt located, origin db.SchemaOrigin) []ColumnFact {
	defs := stmt.ColumnDefs()
	if len(defs) == 0 || len(stmt.Tables) == 0 {
		return nil
	}
	out := make([]ColumnFact, 0, len(defs))
	for _, d := range defs {
		conf, caveat := columnConfidence(origin, d.Op)
		out = append(out, ColumnFact{
			Table: stmt.Tables[0], Column: d.Name, Type: d.Type,
			Origin: origin, Op: d.Op, Framework: stmt.Framework, Line: stmt.Line,
			Confidence: conf, Caveat: caveat,
		})
	}
	return out
}
