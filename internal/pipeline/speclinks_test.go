package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/specdrift"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// specLinksTree is a service in two languages with an OpenAPI spec and two
// ADRs: Go serves GET /users/{id} (and an undocumented GET /all), Flask
// serves POST /orders and GET /orders/<int:order_id>, and the spec declares
// those three plus GET /health, which nothing serves.
func specLinksTree() map[string]string {
	return map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"api/openapi.yaml": `openapi: 3.0.0
info: {title: shop, version: "1"}
paths:
  /users/{id}:
    get:
      operationId: getUser
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/User'
  /orders:
    post:
      operationId: createOrder
      requestBody:
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/Order'
  /orders/{orderId}:
    get:
      operationId: getOrder
  /health:
    get:
      operationId: health
components:
  schemas:
    User: {type: object}
    Order: {type: object}
`,
		"server/users.go": `package server

import "net/http"

type User struct{ ID string }

func GetUser(w http.ResponseWriter, r *http.Request) {}

func ListAll(w http.ResponseWriter, r *http.Request) {}

func save_all() {}

func Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /users/{id}", GetUser)
	mux.HandleFunc("GET /all", ListAll)
}
`,
		"py/app.py": `from flask import Flask
app = Flask(__name__)


class Order:
    pass


def save_all():
    pass


@app.route("/orders", methods=["POST"])
def create_order():
    return ""


@app.route("/orders/<int:order_id>", methods=["GET"])
def get_order(order_id):
    return ""
`,
		"docs/adr/0001-use-flask.md": "# 1. Use Flask for orders\n\nDate: 2024-01-02\n\n## Status\n\nAccepted\n\n## Context\n\n" +
			"The handler `create_order` in `py/app.py` serves orders; `GetUser` serves users.\n\nEvery service calls `save_all`.\n",
		"docs/adr/0002-drop-thing.md": "# 2. Drop the thing\n\nStatus: superseded\n\nMentions `NoSuchThing` only.\n",
	}
}

type docLink struct {
	from, to   string
	confidence model.Confidence
}

func docLinks(t *testing.T, reg *registry.Registry, runID int64) []docLink {
	t.Helper()
	ctx := context.Background()
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	names := map[int64]string{}
	syms, err := reg.DocNodes(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		names[s.ID] = s.Name
	}
	var out []docLink
	for _, e := range edges {
		from, ok := names[e.SrcID]
		if !ok || e.Kind != model.EdgeDocuments {
			continue
		}
		if e.Evidence.Source != model.SourceDocumentation {
			t.Errorf("a document's link claims source %q, want %q: %+v", e.Evidence.Source, model.SourceDocumentation, e)
		}
		dst, found, err := reg.SymbolByID(ctx, runID, e.DstID)
		if err != nil || !found {
			t.Fatalf("edge to a missing symbol: %+v %v", e, err)
		}
		to := dst.Name
		if dst.Kind == string(model.KindFunction) || dst.Kind == string(model.KindClass) {
			to += "@" + filepath.Dir(dst.FilePath)
		}
		out = append(out, docLink{from, to, e.Confidence})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].from != out[j].from {
			return out[i].from < out[j].from
		}
		return out[i].to < out[j].to
	})
	return out
}

func TestSpecOperationsAndDecisionsLinkToCode(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, specLinksTree())
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))

	got := docLinks(t, reg, runID)
	want := []docLink{
		{"GET /orders/{orderId}", "get_order@py", model.ConfidenceMedium},
		{"GET /users/{id}", "GetUser@server", model.ConfidenceHigh},
		{"GET /users/{id}", "User@server", model.ConfidenceHigh},
		{"POST /orders", "Order@py", model.ConfidenceHigh},
		{"POST /orders", "create_order@py", model.ConfidenceHigh},
		{"Use Flask for orders", "(top level of py/app.py)", model.ConfidenceHigh},
		{"Use Flask for orders", "GetUser@server", model.ConfidenceHigh},
		{"Use Flask for orders", "create_order@py", model.ConfidenceHigh},
		{"Use Flask for orders", "save_all@py", model.ConfidenceLow},
		{"Use Flask for orders", "save_all@server", model.ConfidenceLow},
	}
	if len(got) != len(want) {
		t.Fatalf("links:\n%s\nwant:\n%s", fmtLinks(got), fmtLinks(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("link %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// A second resolve with nothing changed keeps the very same rows: it
	// neither adds to the links nor deletes and rewrites them.
	linkIDs := func() map[int64]bool {
		nodes, err := reg.DocNodes(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, 0, len(nodes))
		for _, n := range nodes {
			ids = append(ids, n.ID)
		}
		links, err := reg.DocLinks(context.Background(), runID, ids)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64]bool{}
		for _, l := range links {
			out[l.ID] = true
		}
		return out
	}
	before := linkIDs()
	if _, err := Resolve(context.Background(), reg, runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if after := linkIDs(); len(after) != len(before) {
		t.Errorf("links before %d, after %d", len(before), len(after))
	} else {
		for id := range before {
			if !after[id] {
				t.Errorf("an unchanged resolve rewrote link %d", id)
			}
		}
	}
	if again := docLinks(t, reg, runID); len(again) != len(want) {
		t.Errorf("a second resolve left %d links, want %d:\n%s", len(again), len(want), fmtLinks(again))
	}

	decisions, err := docNodesOfKind(reg, runID, model.KindDecision)
	if err != nil || len(decisions) != 2 {
		t.Fatalf("decisions: %v %+v", err, decisions)
	}
	if d := decisions[1]; d.Name != "Drop the thing" || d.Signature != "superseded" {
		t.Errorf("second ADR node = %+v", d)
	}
}

func fmtLinks(ls []docLink) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString("  " + l.from + " -> " + l.to + " [" + string(l.confidence) + "]\n")
	}
	return b.String()
}

// TestSpecAndDecisionLinksFollowAnIncrementalEdit: editing an ADR and the
// spec in place changes their links on the next incremental pass.
func TestSpecAndDecisionLinksFollowAnIncrementalEdit(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, specLinksTree())
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	h.write("docs/adr/0001-use-flask.md", "# 1. Use Flask for orders\n\nStatus: accepted\n\nOnly `get_order` now.\n")
	h.write("api/openapi.yaml", "openapi: 3.0.0\npaths:\n  /all:\n    get:\n      operationId: listAll\n")
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true}); err != nil {
		t.Fatal(err)
	}
	got := docLinks(t, h.reg, h.runID)
	want := []docLink{
		{"GET /all", "ListAll@server", model.ConfidenceHigh},
		{"Use Flask for orders", "get_order@py", model.ConfidenceHigh},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("links after the edit:\n%s\nwant:\n%s", fmtLinks(got), fmtLinks(want))
	}
}

// TestEachSpecJudgesOnlyItsOwnService: in a two-service repository each spec
// is matched against the routes of its own service directory. Both services
// serve GET /health; only the users spec declares it, so the users handler is
// linked and the orders route is undocumented, never served by the users spec.
func TestEachSpecJudgesOnlyItsOwnService(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module example.com/mono\n\ngo 1.22\n",
		"services/users/openapi.yaml": "openapi: 3.0.0\npaths:\n  /health:\n    get:\n      operationId: usersHealth\n" +
			"  /users/{id}:\n    get:\n      operationId: getUser\n",
		"services/users/server.go": "package users\n\nimport \"net/http\"\n\nfunc Health(w http.ResponseWriter, r *http.Request) {}\n\n" +
			"func GetUser(w http.ResponseWriter, r *http.Request) {}\n\nfunc Routes(mux *http.ServeMux) {\n" +
			"\tmux.HandleFunc(\"GET /health\", Health)\n\tmux.HandleFunc(\"GET /users/{id}\", GetUser)\n}\n",
		"services/orders/api/openapi.yaml": "openapi: 3.0.0\npaths:\n  /orders:\n    post:\n      operationId: createOrder\n",
		"services/orders/app.py": "from flask import Flask\napp = Flask(__name__)\n\n\n" +
			"@app.route(\"/orders\", methods=[\"POST\"])\ndef create_order():\n    return \"\"\n\n\n" +
			"@app.route(\"/health\", methods=[\"GET\"])\ndef orders_health():\n    return \"\"\n",
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	got := docLinks(t, reg, runID)
	want := []docLink{
		{"GET /health", "Health@services/users", model.ConfidenceHigh},
		{"GET /users/{id}", "GetUser@services/users", model.ConfidenceHigh},
		{"POST /orders", "create_order@services/orders", model.ConfidenceHigh},
	}
	if len(got) != len(want) {
		t.Fatalf("links:\n%s\nwant:\n%s", fmtLinks(got), fmtLinks(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("link %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	ctx := context.Background()
	ops, err := docNodesOfKind(reg, runID, model.KindOperation)
	if err != nil {
		t.Fatal(err)
	}
	endpoints, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	_, drift := specdrift.Analyse(ops, endpoints)
	if len(drift.SpecOnly) != 0 {
		t.Errorf("spec only = %+v", drift.SpecOnly)
	}
	var undocumented []string
	for _, e := range endpoints {
		if drift.Undocumented[e.SymbolID] {
			undocumented = append(undocumented, e.Signature+" "+e.FilePath)
		}
	}
	if len(undocumented) != 1 || undocumented[0] != "GET /health services/orders/app.py" {
		t.Errorf("undocumented = %q, want the orders service's /health only", undocumented)
	}
}

func docNodesOfKind(reg *registry.Registry, runID int64, kind model.EntityKind) ([]registry.SymbolHit, error) {
	nodes, err := reg.DocNodes(context.Background(), runID)
	var out []registry.SymbolHit
	for _, n := range nodes {
		if n.Kind == string(kind) {
			out = append(out, n)
		}
	}
	return out, err
}
