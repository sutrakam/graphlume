package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

type grpcFixtureType struct {
	path, name string
	start, end int
	// extends is the base the type names in its header, "" for none.
	extends string
	// extendsLine is the line of that reference.
	extendsLine int
}

type grpcFixtureMethod struct {
	path, fqn string
	line      int
	generated bool
}

// TestGRPCBindsWithCommittedStubs: a service's generated stub (committed to
// the repository, with or without a generated header) is not the handler; the
// type that embeds Unimplemented<Svc>Server (Go), extends <Svc>ImplBase (Java)
// or subclasses <Svc>Servicer (Python) is, so the endpoint binds with high
// confidence instead of being refused as ambiguous.
func TestGRPCBindsWithCommittedStubs(t *testing.T) {
	cases := []struct {
		name    string
		lang    string
		types   []grpcFixtureType
		methods []grpcFixtureMethod
		// registers are files that call Register<Svc>Server.
		registers []string
		want      string // fqn of the handler
	}{
		{
			// The rpc's own declaration in the .proto file is the contract,
			// not the handler; with no embedding to go on, the method in
			// the package that calls RegisterGreeterServer is the one the
			// server serves.
			name: "go-registered",
			lang: "go",
			methods: []grpcFixtureMethod{
				{path: "proto/greeter.proto", fqn: "proto/greeter.proto:Greeter.SayHello", line: 4},
				{path: "server/impl.go", fqn: "server/impl.go:server.SayHello", line: 10},
				{path: "client/fake.go", fqn: "client/fake.go:fakeGreeter.SayHello", line: 7},
			},
			registers: []string{"server/main.go"},
			want:      "server/impl.go:server.SayHello",
		},
		{
			name: "go",
			lang: "go",
			types: []grpcFixtureType{
				{path: "gen/greeter.pb.go", name: "UnimplementedGreeterServer", start: 10, end: 11},
				{path: "gen/greeter.pb.go", name: "greeterClient", start: 20, end: 22},
				{path: "server/impl.go", name: "server", start: 5, end: 8, extends: "UnimplementedGreeterServer", extendsLine: 6},
			},
			methods: []grpcFixtureMethod{
				{path: "gen/greeter.pb.go", fqn: "gen/greeter.pb.go:UnimplementedGreeterServer.SayHello", line: 12, generated: true},
				{path: "gen/greeter.pb.go", fqn: "gen/greeter.pb.go:greeterClient.SayHello", line: 24, generated: true},
				{path: "server/impl.go", fqn: "server/impl.go:server.SayHello", line: 10},
			},
			want: "server/impl.go:server.SayHello",
		},
		{
			name: "java",
			lang: "java",
			types: []grpcFixtureType{
				{path: "gen/GreeterGrpc.java", name: "GreeterImplBase", start: 3, end: 9},
				{path: "src/GreeterService.java", name: "GreeterService", start: 3, end: 12, extends: "GreeterImplBase", extendsLine: 3},
			},
			methods: []grpcFixtureMethod{
				{path: "gen/GreeterGrpc.java", fqn: "gen/GreeterGrpc.java:GreeterImplBase.SayHello", line: 5},
				{path: "src/GreeterService.java", fqn: "src/GreeterService.java:GreeterService.SayHello", line: 6},
			},
			want: "src/GreeterService.java:GreeterService.SayHello",
		},
		{
			name: "python",
			lang: "python",
			types: []grpcFixtureType{
				{path: "gen/greeter_pb2_grpc.py", name: "GreeterServicer", start: 3, end: 9},
				{path: "app/server.py", name: "Greeter", start: 3, end: 12, extends: "GreeterServicer", extendsLine: 3},
			},
			methods: []grpcFixtureMethod{
				{path: "gen/greeter_pb2_grpc.py", fqn: "gen/greeter_pb2_grpc.py:GreeterServicer.SayHello", line: 5, generated: true},
				{path: "app/server.py", fqn: "app/server.py:Greeter.SayHello", line: 6},
			},
			want: "app/server.py:Greeter.SayHello",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r, _ := newTestRegistry(t)
			run, err := r.BeginRun(ctx, "fast", "")
			if err != nil {
				t.Fatal(err)
			}
			w, err := r.NewWriter(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			fileIDs := map[string]int64{}
			file := func(p, lang string) int64 {
				if id, ok := fileIDs[p]; ok {
					return id
				}
				id, err := w.AddFile(ctx, &model.File{Path: p, Language: lang, ContentHash: p})
				if err != nil {
					t.Fatal(err)
				}
				fileIDs[p] = id
				return id
			}
			sym := func(s model.Symbol) int64 {
				s.Confidence, s.Source = model.ConfidenceHigh, model.SourceSourceCode
				id, err := w.AddSymbol(ctx, &s)
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			epID := sym(model.Symbol{
				Kind: model.KindEndpoint, Name: "RPC /Greeter/SayHello", FQN: "proto/greeter.proto#RPC /Greeter/SayHello",
				FileID: file("proto/greeter.proto", "protobuf"), Signature: "SayHello",
				Range: model.Range{Start: model.Position{Line: 4}, End: model.Position{Line: 4}}, Exported: true,
			})
			for _, ty := range tc.types {
				fid := file(ty.path, tc.lang)
				sym(model.Symbol{
					Kind: model.KindClass, Name: ty.name, FQN: ty.path + ":" + ty.name, FileID: fid,
					Range: model.Range{Start: model.Position{Line: ty.start}, End: model.Position{Line: ty.end}},
				})
				if ty.extends != "" {
					if err := w.AddReference(ctx, fid, Reference{Name: ty.extends, Kind: "reference.extends", Line: ty.extendsLine}); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, p := range tc.registers {
				if err := w.AddReference(ctx, file(p, tc.lang), Reference{Name: "RegisterGreeterServer", Kind: "reference.call", Line: 20}); err != nil {
					t.Fatal(err)
				}
			}
			want := int64(0)
			for _, m := range tc.methods {
				fid := file(m.path, tc.lang)
				id := sym(model.Symbol{
					Kind: model.KindMethod, Name: "SayHello", FQN: m.fqn, FileID: fid,
					Range: model.Range{Start: model.Position{Line: m.line}, End: model.Position{Line: m.line + 1}},
				})
				if m.fqn == tc.want {
					want = id
				}
				if m.generated {
					if err := w.AddGeneratedFrom(ctx, fid, []GeneratedFrom{{Generator: "protoc", SourcePath: "greeter.proto", MarkerLine: 1}}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := w.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}

			st, err := r.BindEndpointHandlers(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if st.Bound != 1 || st.Ambiguous != 0 {
				t.Fatalf("stats = %+v, want one bound and none ambiguous", st)
			}
			edges, err := r.Edges(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, e := range edges {
				if e.Kind == model.EdgeExposes && e.SrcID == epID {
					found = true
					if e.DstID != want {
						t.Fatalf("endpoint bound to symbol %d, want %d (%s)", e.DstID, want, tc.want)
					}
				}
			}
			if !found {
				t.Fatal("no EXPOSES edge written")
			}
		})
	}
}
