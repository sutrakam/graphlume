package api

import (
	"sort"
	"strings"
	"testing"
)

func routeSigs(path, src string) []string {
	var out []string
	for _, r := range Extract(path, []byte(src)) {
		out = append(out, r.Signature()+" -> "+r.Handler)
	}
	sort.Strings(out)
	return out
}

func expectRoutes(t *testing.T, path, src string, want ...string) {
	t.Helper()
	got := routeSigs(path, src)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got %q\nwant %q", path, got, want)
	}
}

func TestGraphQLResolversAreRoutes(t *testing.T) {
	expectRoutes(t, "src/users/users.resolver.ts", `
@Resolver(() => User)
export class UsersResolver {
  @Query(() => User)
  async getUser(@Args('id') id: string) { return this.svc.find(id); }

  @Mutation(() => User, { name: 'createUser' })
  async create(@Args('input') input: CreateUserInput) {}
}
`, "QUERY /graphql/getUser -> getUser", "MUTATION /graphql/createUser -> create")
	expectRoutes(t, "src/resolvers.js", `
const resolvers = {
  Query: {
    orders: (parent, args, ctx) => ctx.db.orders(),
    order(parent, { id }) { return find(id); },
  },
  Mutation: {
    placeOrder: async (_, args) => place(args),
  },
};
`, "QUERY /graphql/orders -> orders", "QUERY /graphql/order -> order", "MUTATION /graphql/placeOrder -> placeOrder")
	// An arrow or function expression is the method the parser defines under
	// the field's name, owned by the root type: the handler is that method,
	// never a same-named definition of another type. One-line maps, maps
	// inline in the server's options, and entries naming their resolver are
	// read too.
	expectRoutes(t, "src/b2.js", "const resolvers = {\n  Query: { pong: () => 'x', pang: (_, {id}) => id },\n  Mutation: { pung: async function (_, {name}) { return name } },\n};\n",
		"QUERY /graphql/pong -> pong", "QUERY /graphql/pang -> pang", "MUTATION /graphql/pung -> pung")
	for _, r := range Extract("src/b2.js", []byte("const resolvers = {\n  Query: { pong: () => 'x', named: resolveNamed },\n};\n")) {
		if want := map[string]string{"pong": "Query", "resolveNamed": ""}[r.Handler]; r.HandlerRecv != want {
			t.Errorf("%s -> %s is a method of %q, want %q", r.Signature(), r.Handler, r.HandlerRecv, want)
		}
	}
	expectRoutes(t, "src/b3.js", "const server = new ApolloServer({ typeDefs, resolvers: { Query: { inl: () => 'x', named: resolveNamed } } })\n",
		"QUERY /graphql/inl -> inl", "QUERY /graphql/named -> resolveNamed")
	expectRoutes(t, "src/cats.resolver.ts", "@Resolver()\nexport class CatsResolver {\n  @Query(() => String) getCat() { return 'c'; }\n  @Query(() => [String])\n  listCats() { return []; }\n}\n",
		"QUERY /graphql/getCat -> getCat", "QUERY /graphql/listCats -> listCats")
	expectRoutes(t, "src/main/java/a/UserController.java", `
@Controller
class UserController {
  @QueryMapping
  public User userById(@Argument String id) { return repo.find(id); }
  @MutationMapping("addUser")
  public User add(@Argument UserInput input) { return repo.save(input); }
}
`, "QUERY /graphql/userById -> userById", "MUTATION /graphql/addUser -> add")
	expectRoutes(t, "graph/schema.resolvers.go", `package graph

func (r *queryResolver) GetUser(ctx context.Context, id string) (*model.User, error) { return nil, nil }
func (r *mutationResolver) CreateUser(ctx context.Context, in model.NewUser) (*model.User, error) { return nil, nil }
`, "QUERY /graphql/getUser -> GetUser", "MUTATION /graphql/createUser -> CreateUser")
	expectRoutes(t, "app/schema.py", `
import strawberry

@strawberry.type
class Query:
    @strawberry.field
    def get_user(self, id: str) -> User:
        return load(id)

class Mutation(graphene.ObjectType):
    def resolve_create_user(root, info, name):
        return make(name)

@strawberry.type
class ReportsMutation:
    @strawberry.mutation(
        description="Save a report definition.",
        permission_classes=[CanWrite],
    )
    async def save_report(self, info, input) -> Report:
        return await svc.save(input)

@query.field("ordersByUser")
def resolve_orders_by_user(obj, info, uid):
    return []
`, "QUERY /graphql/getUser -> get_user", "MUTATION /graphql/createUser -> resolve_create_user", "QUERY /graphql/ordersByUser -> resolve_orders_by_user", "MUTATION /graphql/saveReport -> save_report")
}

func TestGraphQLOperationsAreCalls(t *testing.T) {
	expectCalls(t, "web/src/queries.ts", "const GET_USER = gql`\n  query GetUser($id: ID!) {\n    getUser(id: $id) { id name orders { id } }\n    viewer { id }\n  }\n`;\nconst ADD = gql`mutation { createUser(input: $i) { id } }`;\n",
		"QUERY /graphql/getUser", "QUERY /graphql/viewer", "MUTATION /graphql/createUser")
	expectCalls(t, "web/src/ops/user.graphql", "query UserPage($id: ID!) {\n  getUser(id: $id) {\n    ...UserFields\n  }\n}\n", "QUERY /graphql/getUser")
}

func TestWebSocketRoutesAndConnections(t *testing.T) {
	expectRoutes(t, "app/ws.py", `
@router.websocket("/ws/tasks/{task_id}")
async def task_updates(websocket: WebSocket, task_id: int):
    await websocket.accept()
`, "WS /ws/tasks/{task_id} -> task_updates")
	expectRoutes(t, "src/main/java/a/WsConfig.java", `
@ServerEndpoint("/ws/chat")
public class Chat {}
class Cfg { void reg(WebSocketHandlerRegistry registry) { registry.addHandler(ordersHandler, "/ws/orders"); } }
`, "WS /ws/chat -> ", "WS /ws/orders -> ordersHandler")
	expectCalls(t, "web/src/live.ts", "const ws = new WebSocket(`${WS_BASE}/ws/tasks/${id}`);\n", "WS /ws/tasks/{p}")
	expectCalls(t, "worker/live.py", "async with websockets.connect(f\"{BASE_WS}/ws/orders\") as ws:\n    pass\n", "WS /ws/orders")
}

func TestMCPToolsAndCalls(t *testing.T) {
	expectRoutes(t, "server/tools.py", `
mcp = FastMCP("ops")

@mcp.tool()
def restart_service(name: str) -> str:
    return do_restart(name)

@mcp.tool(name="list-tasks")
async def tasks() -> list:
    return []
`, "TOOL /mcp/tools/restart_service -> restart_service", "TOOL /mcp/tools/list-tasks -> tasks")
	expectRoutes(t, "server/index.ts", `server.tool("search_docs", { q: z.string() }, async ({ q }) => search(q));
server.registerTool("get_weather", spec, handler);
`, "TOOL /mcp/tools/search_docs -> ", "TOOL /mcp/tools/get_weather -> ")
	expectRoutes(t, "server/main.go", `package main
func main() {
	mcp.AddTool(server, &mcp.Tool{Name: "greet", Description: "x"}, SayHi)
}
`, "TOOL /mcp/tools/greet -> SayHi")
	expectCalls(t, "agent/run.py", `
async def go(session):
    r = await session.call_tool("restart_service", {"name": "api"})
`, "TOOL /mcp/tools/restart_service")
	expectCalls(t, "agent/run.ts", `const r = await client.callTool({ name: "search_docs", arguments: { q } });
`, "TOOL /mcp/tools/search_docs")
}

// TestARouteShownInADocstringIsNotARoute: usage notes are not routes.
func TestARouteShownInADocstringIsNotARoute(t *testing.T) {
	expectRoutes(t, "shared/observability/job_metrics.py", `"""Job telemetry.

Use on an internal job route::

    @router.post("/ageing-sweep")
    async def trigger_ageing_sweep(...): ...
"""
from fastapi import APIRouter
router = APIRouter()

@router.get("/jobs", description="""Lists jobs.
    Example: @router.post("/not-a-route")
""")
async def jobs():
    return []
`, "GET /jobs -> jobs")
}

// TestTwoMountFunctionsDeclaringTheSameRoutesKeepBoth: MountWhatsApp and
// MountEmail each declare GET /; both survive as endpoints.
func TestTwoMountFunctionsDeclaringTheSameRoutesKeepBoth(t *testing.T) {
	src := `package routes

func (h *H) MountWhatsApp(r chi.Router) {
	r.Get("/", h.ListWhatsApp)
}

func (h *H) MountEmail(r chi.Router) {
	r.Get("/", h.ListEmail)
}
`
	routes := Extract("internal/api/routes/admin_templates.go", []byte(src))
	if len(routes) != 2 || routes[0].Router == routes[1].Router {
		t.Fatalf("routes %+v", routes)
	}
	res := map[string]bool{}
	for _, r := range routes {
		res[r.Handler+"@"+r.Router] = true
	}
	if !res["ListWhatsApp@MountWhatsApp"] || !res["ListEmail@MountEmail"] {
		t.Errorf("routers %v", res)
	}
}

// TestBlankingADocstringKeepsIndentation: Python's block structure is read
// from indentation, so a blanked docstring must not move a line to the left
// margin — a router factory once lost every route after its first docstring.
func TestBlankingADocstringKeepsIndentation(t *testing.T) {
	lines := []string{
		"def build_router(prefix):",
		`    """Builds the router.`,
		`    Use @router.get("/x") like this."""`,
		"    router = APIRouter(prefix=prefix)",
		`    @router.get("/items")`,
		"    async def items(): ...",
	}
	code := pyCodeLines(lines)
	for i, l := range code {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if indent := len(l) - len(strings.TrimLeft(l, " \t")); i > 0 && indent < 4 {
			t.Errorf("line %d moved to column %d: %q", i+1, indent, l)
		}
	}
	if strings.Contains(code[2], "/x") {
		t.Errorf("docstring text survived: %q", code[2])
	}
	if !strings.Contains(code[4], `"/items"`) {
		t.Errorf("real route lost: %q", code[4])
	}
}
