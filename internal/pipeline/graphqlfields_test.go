package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// A schema field is implemented by the resolver of its Type.field, and a
// root field's route is handled by it.
func TestBindGraphQLFields(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"server/src/schema.js":    "const { gql } = require('apollo-server');\nconst typeDefs = gql`\n  type Query {\n    launch(id: ID!): Launch\n  }\n  type Launch {\n    id: ID!\n    isBooked: Boolean!\n  }\n`;\nmodule.exports = typeDefs;\n",
		"server/src/resolvers.js": "module.exports = {\n  Query: {\n    launch: (_, { id }, { dataSources }) =>\n      dataSources.launchAPI.getLaunchById({ launchId: id }),\n  },\n  Launch: {\n    isBooked: async (launch, _, { dataSources }) =>\n      dataSources.userAPI.isBookedOnLaunch({ launchId: launch.id }),\n  },\n};\n",
	})
	dbPath := filepath.Join(t.TempDir(), "index.db")
	_, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), `
		SELECT e.kind || ' ' || a.fqn || ' -> ' || b.fqn || ' ' || e.confidence
		  FROM edges_v e JOIN symbols a ON a.id = e.src_id JOIN symbols b ON b.id = e.dst_id
		 WHERE e.index_run_id = ? AND (e.kind = 'IMPLEMENTS' OR (e.kind = 'EXPOSES' AND a.kind = 'endpoint'))`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	slices.Sort(got)
	want := []string{
		"EXPOSES server/src/resolvers.js#QUERY /graphql/launch -> server/src/resolvers.js:Query.launch high",
		"IMPLEMENTS server/src/resolvers.js:Launch.isBooked -> server/src/schema.js:Launch.isBooked high",
		"IMPLEMENTS server/src/resolvers.js:Query.launch -> server/src/schema.js:Query.launch high",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("edges\n got %q\nwant %q", got, want)
	}
}
