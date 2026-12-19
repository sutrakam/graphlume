package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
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

// The rpcs of one proto bind to their implementations in Node (the
// addService map), Java (a lower-camel method of a class extending the
// qualified <Svc>ImplBase) and Python (a class reaching <Svc>Servicer
// through a base class of its own), never to the client or the stub.
func TestGRPCEndpointsBindAcrossLanguages(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"protos/demo.proto": `syntax = "proto3";
package hipstershop;

service PaymentService {
  rpc Charge(ChargeRequest) returns (ChargeResponse) {}
}
service AdService {
  rpc GetAds(AdRequest) returns (AdResponse) {}
}
service EmailService {
  rpc SendOrderConfirmation(Req) returns (Resp) {}
}
message ChargeRequest {}
message ChargeResponse {}
message AdRequest {}
message AdResponse {}
message Req {}
message Resp {}
`,
		"paymentservice/server.js": `const grpc = require('@grpc/grpc-js');
class HipsterShopServer {
  static ChargeServiceHandler(call, callback) {
    callback(null, charge(call.request));
  }
  loadAllProtos() {
    this.server.addService(
      pkg.PaymentService.service,
      { charge: HipsterShopServer.ChargeServiceHandler.bind(this) }
    );
  }
}
`,
		"paymentservice/charge.js": "module.exports = function charge (request) {\n  return {};\n};\n",
		"adservice/AdService.java": `package hipstershop;

public final class AdService {
  private static class AdServiceImpl extends hipstershop.AdServiceGrpc.AdServiceImplBase {
    @Override
    public void getAds(AdRequest req, StreamObserver<AdResponse> responseObserver) {
    }
  }
}
`,
		"adservice/AdServiceClient.java": `package hipstershop;

public class AdServiceClient {
  public void getAds(String contextKey) {
  }
}
`,
		"emailservice/email_server.py": `import demo_pb2_grpc

class BaseEmailService(demo_pb2_grpc.EmailServiceServicer):
    def Check(self, request, context):
        return None

class EmailService(BaseEmailService):
    def SendOrderConfirmation(self, request, context):
        return None

class DummyEmailService(BaseEmailService):
    def SendOrderConfirmation(self, request, context):
        return None
`,
		"emailservice/demo_pb2_grpc.py": `class EmailServiceServicer(object):
    def SendOrderConfirmation(self, request, context):
        raise NotImplementedError()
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
	got := map[string][]string{}
	for _, e := range edges {
		if e.Kind == model.EdgeExposes {
			got[fqn[e.SrcID]] = append(got[fqn[e.SrcID]], fqn[e.DstID])
		}
	}
	for ep, want := range map[string][]string{
		"protos/demo.proto#RPC /PaymentService/Charge": {"paymentservice/server.js:HipsterShopServer.ChargeServiceHandler"},
		"protos/demo.proto#RPC /AdService/GetAds":      {"adservice/AdService.java:AdService.AdServiceImpl.getAds"},
		"protos/demo.proto#RPC /EmailService/SendOrderConfirmation": {
			"emailservice/email_server.py:DummyEmailService.SendOrderConfirmation",
			"emailservice/email_server.py:EmailService.SendOrderConfirmation",
		},
	} {
		g := got[ep]
		sort.Strings(g)
		if strings.Join(g, ",") != strings.Join(want, ",") {
			t.Errorf("%s handlers = %v, want %v", ep, g, want)
		}
	}
}
