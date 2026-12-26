package api

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"strings"
	"sync"
	"unicode"

	"github.com/sutrakam/graphlume/pkg/model"
)

// gRPC.
//
// A .proto service is a route table: `service UserService { rpc GetUser(...)
// returns (...); }` declares the method /UserService/GetUser, which a server
// implements in a method of the same name and a client reaches through a
// generated stub. Each rpc is reported as a route "RPC /UserService/GetUser"
// whose handler is the method name (bound across files by
// registry.BindEndpointHandlers, refused when the name is ambiguous), and each
// stub call as an outbound call to the same path, which BindClientCalls joins
// to it like any HTTP call. The package is left out of the path on both sides:
// a stub names its service without it.

const (
	FrameworkGRPC Framework = "grpc"
	ClientGRPC    Client    = "grpc"
)

var (
	protoService = relazy.New(`^\s*service\s+(\w+)\s*\{`)
	protoRPC     = relazy.New(`^\s*rpc\s+(\w+)\s*\(`)
)

func extractProto(lines []string) []Route {
	var out []Route
	service, depth := "", 0
	for i, line := range lines {
		code := line
		if j := strings.Index(code, "//"); j >= 0 {
			code = code[:j]
		}
		if service == "" {
			if m := protoService.FindStringSubmatch(code); m != nil {
				service, depth = m[1], 0
			}
		}
		if service != "" {
			if m := protoRPC.FindStringSubmatch(code); m != nil {
				out = append(out, Route{
					Method: "RPC", Path: "/" + service + "/" + m[1], Handler: m[1],
					Framework: FrameworkGRPC, Line: i + 1, Confidence: model.ConfidenceHigh,
				})
			}
			depth += strings.Count(code, "{") - strings.Count(code, "}")
			if depth <= 0 && strings.Contains(code, "}") {
				service = ""
			}
		}
	}
	return out
}

var (
	// stub := pb.NewUserServiceClient(conn) / s.users = ... / &Svc{users: userpb.NewUserServiceClient(cc)}
	grpcGoStub = relazy.New(`([A-Za-z_][\w.]*)\s*(?::?=|:)\s*(?:\w+\.)?New(\w+)Client\s*\(`)
	// stub = user_pb2_grpc.UserServiceStub(channel)
	grpcPyStub = relazy.New(`([A-Za-z_][\w.]*)\s*(?::\s*[\w.\[\]]+\s*)?=\s*(?:\w+\.)*(\w+)Stub\s*\(`)
	// stub = UserServiceGrpc.newBlockingStub(channel)
	grpcJavaStub = relazy.New(`(\w+)\s*=\s*(\w+)Grpc\s*\.\s*new(?:Blocking|Future)?Stub\s*\(`)
	// var client = new UserService.UserServiceClient(channel)
	grpcCSStub = relazy.New(`(\w+)\s*=\s*new\s+(?:[\w.]+\.)?(\w+)Client\s*\(`)
	// recv.Method(
	grpcCall = relazy.New(`([A-Za-z_][\w.]*)\s*\.\s*(\w+)\s*\(`)
)

// notGRPCClient are the service names a stub pattern reads off client types
// that are not gRPC stubs, even in a file that uses gRPC too.
var notGRPCClient = map[string]bool{
	"Http": true, "HTTP": true, "Web": true, "Tcp": true, "Udp": true, "Smtp": true,
	"Rest": true, "Redis": true, "Mongo": true, "S3": true, "Storage": true, "Grpc": true,
	"Sql": true, "Ftp": true, "Ldap": true, "Kafka": true, "Pubsub": true, "PubSub": true,
}

// mentionsGRPC reports whether a file names gRPC at all: an import of the
// grpc package or a generated *_grpc module, a GrpcChannel, a Grpc.* namespace.
func mentionsGRPC(lines []string) bool {
	for _, l := range lines {
		if strings.Contains(strings.ToLower(l), "grpc") {
			return true
		}
	}
	return false
}

// extractGRPCCalls reads stub calls in one file: the stubs it creates, then
// each call of a method on one of them.
func extractGRPCCalls(lang string, lines []string) []Call {
	var stubRe *relazy.Regexp
	switch lang {
	case "go":
		stubRe = grpcGoStub
	case "python":
		stubRe = grpcPyStub
	case "java":
		stubRe = grpcJavaStub
	case "csharp":
		stubRe = grpcCSStub
	default:
		return nil
	}
	// The stub patterns are generic (`new XClient(`, `NewXClient(`,
	// `XStub(`): every C# `new HttpClient()` read as a gRPC stub, and each
	// call on it as an RPC. A generated stub is only taken where gRPC is
	// named in the file (its package, a channel, a *_grpc module), or, in
	// C#, in the generated spelling Service.ServiceClient. The file is read
	// for that name only once a line looks like a stub: most have none.
	grpcFile := sync.OnceValue(func() bool { return mentionsGRPC(lines) })
	stubs := map[string]string{} // receiver's last identifier -> service
	for _, line := range lines {
		for _, m := range stubRe.FindAllStringSubmatch(line, -1) {
			if notGRPCClient[m[2]] {
				continue
			}
			if !grpcFile() && (lang != "csharp" || !strings.Contains(m[0], m[2]+"."+m[2]+"Client")) {
				continue
			}
			stubs[lastIdent(m[1])] = m[2]
		}
	}
	if len(stubs) == 0 {
		return nil
	}
	var out []Call
	for i, line := range lines {
		if isComment(line) || isHashComment(lang, line) || stubRe.MatchString(line) {
			continue
		}
		for _, m := range grpcCall.FindAllStringSubmatchIndex(line, -1) {
			if inString(line, m[0]) {
				continue
			}
			svc, ok := stubs[lastIdent(line[m[2]:m[3]])]
			if !ok {
				continue
			}
			method := line[m[4]:m[5]]
			if lang == "csharp" {
				method = strings.TrimSuffix(method, "Async")
			}
			if lang == "java" {
				r := []rune(method)
				r[0] = unicode.ToUpper(r[0])
				method = string(r)
			}
			if method == "" || !unicode.IsUpper([]rune(method)[0]) || method == "Close" || method == "WithCallOptions" {
				continue
			}
			out = append(out, newCall("RPC", "/"+svc+"/"+method, false, ClientGRPC, i+1))
		}
	}
	return out
}
