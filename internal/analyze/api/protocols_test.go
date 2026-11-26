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

@query.field("ordersByUser")
def resolve_orders_by_user(obj, info, uid):
    return []
`, "QUERY /graphql/getUser -> get_user", "MUTATION /graphql/createUser -> resolve_create_user", "QUERY /graphql/ordersByUser -> resolve_orders_by_user")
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
