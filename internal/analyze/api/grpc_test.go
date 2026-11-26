package api

import "testing"

func TestProtoServicesAreRoutes(t *testing.T) {
	src := `syntax = "proto3";
package users.v1;

service UserService {
  rpc GetUser(GetUserRequest) returns (User);
  // rpc Old(X) returns (Y);
  rpc CreateUser (CreateUserRequest) returns (User) {}
}

message User { string id = 1; }
`
	routes := Extract("proto/users/v1/users.proto", []byte(src))
	got := map[string]string{}
	for _, r := range routes {
		got[r.Signature()] = r.Handler
	}
	if len(got) != 2 || got["RPC /UserService/GetUser"] != "GetUser" || got["RPC /UserService/CreateUser"] != "CreateUser" {
		t.Errorf("routes %v", got)
	}
}

func TestGRPCStubCallsInFourLanguages(t *testing.T) {
	expectCalls(t, "internal/orders/client.go", `package orders

func New(conn *grpc.ClientConn) *Svc {
	return &Svc{users: userpb.NewUserServiceClient(conn)}
}

func (s *Svc) owner(ctx context.Context, id string) {
	u, err := s.users.GetUser(ctx, &userpb.GetUserRequest{Id: id})
	_ = u
}
`, "RPC /UserService/GetUser")
	expectCalls(t, "app/orders/client.py", `
stub = users_pb2_grpc.UserServiceStub(channel)
def owner(i):
    return stub.GetUser(users_pb2.GetUserRequest(id=i))
`, "RPC /UserService/GetUser")
	expectCalls(t, "src/main/java/o/Client.java", `
UserServiceGrpc.UserServiceBlockingStub stub;
void init() { stub = UserServiceGrpc.newBlockingStub(channel); }
User owner(String id) { return stub.getUser(GetUserRequest.newBuilder().setId(id).build()); }
`, "RPC /UserService/GetUser")
	expectCalls(t, "Orders/Client.cs", `
var client = new UserService.UserServiceClient(channel);
var u = await client.GetUserAsync(new GetUserRequest { Id = id });
`, "RPC /UserService/GetUser")
}
