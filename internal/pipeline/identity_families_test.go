package pipeline

import (
	"context"
	"sort"
	"testing"
)

// bindState is every staged table access and configuration read with what it
// is bound to, so two indexes can be compared past the edges.
func (h *harness) bindState() []string {
	h.t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'table ' || f.path || ' ' || t.table_name || ' ' || t.binding || ' ' || COALESCE(s.fqn, '')
		   FROM table_accesses t JOIN files f ON f.id = t.file_id
		   LEFT JOIN symbols s ON s.id = t.bound_symbol_id WHERE t.index_run_id = ?`,
		`SELECT 'config ' || f.path || ' ' || c.key_name || ' ' || c.binding || ' ' || COALESCE(s.fqn, '')
		   FROM config_usages c JOIN files f ON f.id = c.file_id
		   LEFT JOIN symbols s ON s.id = c.bound_symbol_id WHERE c.index_run_id = ?`,
		`SELECT 'call ' || f.path || ' ' || c.method || ' ' || c.path || ' ' || c.binding || ' ' || COALESCE(s.fqn, '')
		   FROM client_calls c JOIN files f ON f.id = c.file_id
		   LEFT JOIN symbols s ON s.id = c.bound_symbol_id WHERE c.index_run_id = ?`,
	} {
		rows, err := h.db.QueryContext(context.Background(), q, h.runID)
		if err != nil {
			h.t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				h.t.Fatal(err)
			}
			out = append(out, s)
		}
		_ = rows.Close()
	}
	sort.Strings(out)
	return out
}

// familyCases change what a binder family reads, on the use side or the
// declaration side.
var familyCases = []struct {
	name       string
	tree       map[string]string
	ops        []equivOp
	scoped     int // binders v2 runs over the changed files only
	configOnly bool
}{
	{
		name: "a new table access in a changed file",
		tree: map[string]string{
			"schema.sql": "CREATE TABLE users (id INT PRIMARY KEY);\n",
			"repo.go":    "package p\n\nfunc List() string { return \"SELECT id FROM users\" }\n",
			"other.go":   "package p\n\nfunc Other() string { return \"SELECT id FROM users\" }\n",
		},
		ops: []equivOp{writeOp("repo.go",
			"package p\n\nfunc List() string { return \"SELECT id FROM users\" }\n\nfunc Count() string { return \"SELECT count(*) FROM users\" }\n")},
		scoped: 1,
	},
	{
		name: "a table is renamed",
		tree: map[string]string{
			"schema.sql": "CREATE TABLE users (id INT PRIMARY KEY);\n",
			"repo.go":    "package p\n\nfunc List() string { return \"SELECT id FROM users\" }\n",
		},
		ops: []equivOp{writeOp("schema.sql", "CREATE TABLE accounts (id INT PRIMARY KEY);\n")},
	},
	{
		name: "a table is removed",
		tree: map[string]string{
			"schema.sql": "CREATE TABLE users (id INT PRIMARY KEY);\n",
			"repo.go":    "package p\n\nfunc List() string { return \"SELECT id FROM users\" }\n",
		},
		ops: []equivOp{removeOp("schema.sql")},
	},
	{
		// The client's query is bound through the model's @@map, so a schema
		// edit re-binds a file the edit did not touch.
		name: "a Prisma model is mapped to another table",
		tree: map[string]string{
			"prisma/schema.prisma": prismaMappedSchema,
			"src/users.ts":         prismaMappedClient,
		},
		ops: []equivOp{writeOp("prisma/schema.prisma",
			"model UserProfile {\n  id Int @id\n  @@map(\"user_profiles\")\n}\n")},
	},
	{
		name: "a config key is removed",
		tree: map[string]string{
			".env":    "DATABASE_URL=x\nPORT=1\n",
			"conf.go": "package p\n\nimport \"os\"\n\nfunc URL() string { return os.Getenv(\"DATABASE_URL\") }\n",
		},
		ops: []equivOp{writeOp(".env", "PORT=1\n")},
	},
	{
		name: "a new config read in a changed file",
		tree: map[string]string{
			".env":    "DATABASE_URL=x\nPORT=1\n",
			"conf.go": "package p\n\nimport \"os\"\n\nfunc URL() string { return os.Getenv(\"DATABASE_URL\") }\n",
		},
		ops: []equivOp{writeOp("conf.go",
			"package p\n\nimport \"os\"\n\nfunc URL() string { return os.Getenv(\"DATABASE_URL\") }\n\nfunc Port() string { return os.Getenv(\"PORT\") }\n")},
		scoped: 1,
	},
}

// TestFamilyEquivalence: under both engines, an edit to the use side or the
// declaration side of a binder family leaves the edges and the bindings a full
// index leaves; under v2 a use-side edit binds the changed files only.
func TestFamilyEquivalence(t *testing.T) {
	for _, engine := range []Engine{EngineV1, EngineV2} {
		for _, tc := range familyCases {
			t.Run(string(engine)+"/"+tc.name, func(t *testing.T) {
				full := newHarness(t, applyOps(tc.tree, tc.ops))
				full.fullResolve(false)

				inc := newHarness(t, tc.tree)
				inc.fullResolve(false)
				inc.apply(tc.ops)
				stats := inc.syncWith(engine)
				diffEdges(t, string(engine)+" incremental index", inc.edgeSet(), full.edgeSet())
				diffEdges(t, string(engine)+" bindings", inc.bindState(), full.bindState())
				want := 0
				if engine.V2() {
					want = tc.scoped
				}
				if stats.ScopedBinders != want {
					t.Errorf("%d scoped binders, want %d", stats.ScopedBinders, want)
				}
			})
		}
	}
}

var callCases = []struct {
	name   string
	ops    []equivOp
	scoped int // client-call binds v2 runs over the changed files only
}{
	{
		name:   "a new client call in a changed file",
		ops:    []equivOp{writeOp("web/orders.ts", consumesTree()["web/orders.ts"]+"\nexport async function more() { return fetch(\"/api/payments\"); }\n")},
		scoped: 1,
	},
	{
		name: "an endpoint is removed",
		ops:  []equivOp{writeOp("server/orders.go", "package server\n\nimport \"net/http\"\n\nfunc Register(mux *http.ServeMux) {\n\tmux.HandleFunc(\"/api/orders\", ListOrders)\n}\n\nfunc ListOrders(w http.ResponseWriter, r *http.Request) {}\n")},
	},
}

// TestScopedClientCallsMatchRunWide: under both engines an edit leaves the
// client-call bindings a full index leaves; under v2 a use-side edit binds the
// changed files only, and a moved endpoint binds run-wide.
func TestScopedClientCallsMatchRunWide(t *testing.T) {
	for _, engine := range []Engine{EngineV1, EngineV2} {
		for _, tc := range callCases {
			t.Run(string(engine)+"/"+tc.name, func(t *testing.T) {
				full := newHarness(t, applyOps(consumesTree(), tc.ops))
				full.fullResolve(false)
				inc := newHarness(t, consumesTree())
				inc.fullResolve(false)
				inc.apply(tc.ops)
				stats := inc.syncWith(engine)
				diffEdges(t, string(engine)+" edges", inc.edgeSet(), full.edgeSet())
				diffEdges(t, string(engine)+" bindings", inc.bindState(), full.bindState())
				want := 0
				if engine.V2() {
					want = tc.scoped
				}
				if stats.ScopedClientCalls != want {
					t.Errorf("%d scoped client-call binds, want %d", stats.ScopedClientCalls, want)
				}
			})
		}
	}
}
