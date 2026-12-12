package db

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
)

// Mongoose. A collection is the model()'s third argument when given;
// otherwise Mongoose lowercases and pluralises the model name, which is
// overridable and so never certain. Collections are reported as tables.

var mongooseModel = relazy.New(`(\w+)\s*=\s*(?:mongoose\.)?model\(\s*["'](\w+)["']\s*,\s*[^,()]+(?:,\s*["']([^"']+)["'])?`)

var mongooseMethods = ormMethods{
	read: methodSet("find", "findOne", "findById", "countDocuments", "estimatedDocumentCount", "aggregate", "exists", "distinct"),
	write: methodSet("create", "insertMany", "updateOne", "updateMany", "deleteOne", "deleteMany", "findOneAndUpdate",
		"findByIdAndUpdate", "findByIdAndDelete", "findOneAndDelete", "findOneAndReplace", "replaceOne", "bulkWrite"),
}

func mongooseStatements(src string) []ORMStatement {
	if !strings.Contains(src, "mongoose") {
		return nil
	}
	lines := strings.Split(src, "\n")
	var ents []ormEntity
	for i, l := range lines {
		m := mongooseModel.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		e := ormEntity{receiver: m[1], line: i + 1, table: pluralise(strings.ToLower(m[2])), verb: "mongoose.model"}
		if m[3] != "" {
			e.table, e.certain = m[3], true
		}
		ents = append(ents, e)
	}
	return append(ormDeclarations("mongoose", ents), ormSites("mongoose", lines, ents, mongooseMethods)...)
}
