package generated

import (
	"reflect"
	"testing"
)

func TestSqlcQueryToMethod(t *testing.T) {
	sql := "-- name: GetUser :one\nSELECT * FROM users WHERE id = $1;\n\n-- name: ListUsers :many\nSELECT * FROM users;\n\n-- name: Gone :exec\nDELETE FROM users;\n"
	gosrc := "package db\n\nfunc (q *Queries) GetUser(ctx context.Context, id int64) (User, error) {\n}\nfunc (q *Queries) ListUsers(ctx context.Context) ([]User, error) {\n}\n"
	got := SqlcLinks([]byte(sql), []byte(gosrc))
	want := []Link{
		{Kind: "GENERATED_FROM", Source: "GetUser", SourceKind: "sqlc_query", SourceLine: 1, Generated: "GetUser", GeneratedKind: "method"},
		{Kind: "GENERATED_FROM", Source: "ListUsers", SourceKind: "sqlc_query", SourceLine: 4, Generated: "ListUsers", GeneratedKind: "method"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestProtoMessageToType(t *testing.T) {
	proto := "syntax = \"proto3\";\nmessage User {\n  string id = 1;\n  message Address { string city = 1; }\n}\nservice UserService {\n  rpc GetUser(GetUserRequest) returns (User);\n  rpc Missing(User) returns (User);\n}\n"
	gosrc := "package userv1\n\ntype User struct {\n}\ntype User_Address struct {\n}\ntype UserServiceClient interface {\n\tGetUser(ctx context.Context, in *GetUserRequest) (*User, error)\n}\n"
	got := ProtoLinks([]byte(proto), []byte(gosrc))
	want := []Link{
		{Kind: "GENERATED_FROM", Source: "User", SourceKind: "proto_message", SourceLine: 2, Generated: "User", GeneratedKind: "type"},
		{Kind: "GENERATED_FROM", Source: "User.Address", SourceKind: "proto_message", SourceLine: 4, Generated: "User_Address", GeneratedKind: "type"},
		{Kind: "GENERATED_FROM", Source: "UserService.GetUser", SourceKind: "proto_rpc", SourceLine: 7, Generated: "GetUser", GeneratedKind: "method"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}
