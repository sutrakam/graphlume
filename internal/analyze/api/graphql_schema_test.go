package api

import (
	"fmt"
	"slices"
	"testing"
)

func TestSchemaFields(t *testing.T) {
	js := "const { gql } = require('apollo-server');\n\n" +
		"const typeDefs = gql`\n" + // line 3
		"  type Query {\n" +
		"    launches( # paging\n" +
		"      pageSize: Int\n" +
		"    ): LaunchConnection!\n" + // line 7
		"    launch(id: ID!): Launch\n" +
		"  }\n" +
		"  \"\"\"\n  A launch { not a field }\n  \"\"\"\n" +
		"  type Launch @key(fields: \"id\") {\n" + // line 13
		"    id: ID!\n" +
		"    isBooked: Boolean! @deprecated(reason: \"x\")\n" +
		"    mission: Mission { size: Int }\n" +
		"  }\n" +
		"  extend type Mutation { bookTrips(launchIds: [ID]!): TripUpdateResponse! }\n" +
		"  input Filter { year: Int, site: String }\n" +
		"  enum Size { SMALL LARGE }\n" +
		"`;\n" +
		"const GET = gql`\n  query Get($id: ID!) { launch(id: $id) { id } }\n`;\n"
	var got []string
	for _, f := range SchemaFields("server/src/schema.js", []byte(js)) {
		got = append(got, fmt.Sprintf("%s.%s: %s @%d", f.Type, f.Field, f.Returns, f.Line))
	}
	want := []string{
		"Query.launches: LaunchConnection! @5",
		"Query.launch: Launch @8",
		"Launch.id: ID! @14",
		"Launch.isBooked: Boolean! @15",
		"Launch.mission: Mission @16",
		"Mutation.bookTrips: TripUpdateResponse! @18",
		"Filter.year: Int @19",
		"Filter.site: String @19",
	}
	if !slices.Equal(got, want) {
		t.Errorf("schema fields\n got %q\nwant %q", got, want)
	}
	if f := SchemaFields("schema.graphql", []byte("type User {\n  trips: [Launch]!\n}\n")); len(f) != 0 {
		t.Errorf("a .graphql file is the GraphQL parser's, and has no field symbols: %+v", f)
	}
	if f := SchemaFields("src/util.js", []byte("const s = `type Query { a: Int }`\n")); len(f) != 0 {
		t.Errorf("an untagged template is not SDL: %+v", f)
	}
}
