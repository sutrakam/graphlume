package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A gRPC endpoint read from a .proto file was bound, in its own file, to the
// rpc's declaration: the contract, not the code that serves it. The
// implementation is the method of the server the Go package registers with
// RegisterRouteGuideServer.
func TestGRPCEndpointBindsToRegisteredImplementation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"routeguide/route_guide.proto": `syntax = "proto3";
package routeguide;

service RouteGuide {
  rpc ListFeatures(Rectangle) returns (stream Feature) {}
}

message Rectangle { int32 lo = 1; }
message Feature { string name = 1; }
`,
		"server/server.go": `package main

import pb "example.com/routeguide"

type routeGuideServer struct{}

func (s *routeGuideServer) ListFeatures(rect *pb.Rectangle, stream pb.RouteGuide_ListFeaturesServer) error {
	return nil
}

func main() {
	pb.RegisterRouteGuideServer(grpcServer, &routeGuideServer{})
}
`,
		"mock/mock.go": `package mock

type fakeGuide struct{}

func (f *fakeGuide) ListFeatures() error { return nil }
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn := map[int64]string{}
	for _, s := range syms {
		fqn[s.ID] = s.FQN
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range edges {
		if e.Kind == model.EdgeExposes && fqn[e.SrcID] == "routeguide/route_guide.proto#RPC /RouteGuide/ListFeatures" {
			got = append(got, fqn[e.DstID])
		}
	}
	if len(got) != 1 || got[0] != "server/server.go:routeGuideServer.ListFeatures" {
		t.Fatalf("endpoint handlers = %v, want [server/server.go:routeGuideServer.ListFeatures]", got)
	}
}
