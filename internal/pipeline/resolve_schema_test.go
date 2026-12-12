package pipeline

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestProtoCrossFileTypes checks that `import "x.proto"` binds the message and
// enum types a message field, an rpc request or an rpc reply names to the file
// the import names: of two files that declare a message of the same name, the
// imported one is the target, and a file that is only in the same directory is
// not.
func TestProtoCrossFileTypes(t *testing.T) {
	got := langEdges(t, map[string]string{
		"api/common/money.proto": `syntax = "proto3";
package common;

message Money {
  string currency = 1;
  int64 units = 2;
}

enum Status {
  UNKNOWN = 0;
}
`,
		"api/legacy/money.proto": `syntax = "proto3";
package legacy;

message Money {
  int64 cents = 1;
}
`,
		"api/shop/order.proto": `syntax = "proto3";
package shop;

import "api/common/money.proto";

message Order {
  common.Money total = 1;
  common.Status status = 2;
  repeated Line lines = 3;
  map<string, Line> by_sku = 4;
}

message Line {
  int32 qty = 1;
}
`,
		"api/shop/service.proto": `syntax = "proto3";
package shop;

import "api/common/money.proto";
import public "api/shop/order.proto";

service Shop {
  rpc Place(Order) returns (Receipt);
  rpc Price(Line) returns (stream common.Money);
}

message Receipt {
  Order order = 1;
}
`,
		"api/shop/sibling.proto": `syntax = "proto3";
package shop;

message Money {
  int32 other = 1;
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"api/shop/order.proto:Order", "api/common/money.proto:Money", high},
		{"api/shop/order.proto:Order", "api/common/money.proto:Status", high},
		{"api/shop/order.proto:Order", "api/shop/order.proto:Line", high},
		{"api/shop/service.proto#RPC /Shop/Place", "api/shop/order.proto:Order", high},
		{"api/shop/service.proto#RPC /Shop/Place", "api/shop/service.proto:Receipt", high},
		{"api/shop/service.proto#RPC /Shop/Price", "api/shop/order.proto:Line", high},
		{"api/shop/service.proto:Receipt", "api/shop/order.proto:Order", high},
		{"api/shop/service.proto#RPC /Shop/Price", "api/common/money.proto:Money", high},
	}
	forbid := []want{
		{Src: "api/shop/order.proto", Dst: "api/legacy/money.proto"},
		{Src: "api/shop/order.proto", Dst: "api/shop/sibling.proto"},
		{Src: "api/shop/service.proto", Dst: "api/shop/sibling.proto"},
	}
	scoreEdges(t, got, wants, forbid, nil)
}

// TestGraphQLCrossFileTypes checks that a type named by a field, an argument,
// a union member, an `implements` clause or a variable is bound to its
// declaration in another .graphql file of the schema, and that a type the
// schema does not declare (a built-in scalar) binds to nothing.
func TestGraphQLCrossFileTypes(t *testing.T) {
	got := langEdges(t, map[string]string{
		"schema/user.graphql": `interface Node {
  id: ID!
}

type User implements Node {
  id: ID!
  name: String
  posts(filter: PostFilter): [Post!]!
}

enum Role {
  ADMIN
}
`,
		"schema/post.graphql": `type Post {
  id: ID!
  author: User!
  role: Role
}

input PostFilter {
  author: ID
}

union SearchResult = User | Post
`,
		"schema/query.graphql": `type Query {
  search(text: String): [SearchResult!]!
  user(id: ID!): User
}
`,
		"web/queries.graphql": `query Feed($filter: PostFilter) {
  user(id: "1") {
    name
  }
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"schema/user.graphql:User", "schema/user.graphql:Node", high},
		{"schema/user.graphql:User", "schema/post.graphql:Post", high},
		{"schema/user.graphql:User", "schema/post.graphql:PostFilter", high},
		{"schema/post.graphql:Post", "schema/user.graphql:User", high},
		{"schema/post.graphql:Post", "schema/user.graphql:Role", high},
		{"schema/post.graphql:SearchResult", "schema/user.graphql:User", high},
		{"schema/post.graphql:SearchResult", "schema/post.graphql:Post", high},
		{"schema/query.graphql:Query", "schema/post.graphql:SearchResult", high},
		{"schema/query.graphql:Query", "schema/user.graphql:User", high},
		{"web/queries.graphql:Feed", "schema/post.graphql:PostFilter", high},
	}
	scoreEdges(t, got, wants, nil, nil)
}
