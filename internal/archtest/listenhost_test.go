package archtest

import (
	"go/ast"
	"go/constant"
	"go/types"
	"net"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 8: every server bind names its host.
//
// A listening socket whose address has no host (":8080"), or names the
// wildcard ("0.0.0.0", "::"), accepts connections on every interface; Studio
// once defaulted to that. The rule flags the calls and literals that bind:
//
//   - net.Listen and net.ListenPacket (the address argument), and the
//     Listen and ListenPacket methods of net.ListenConfig;
//   - http.ListenAndServe and http.ListenAndServeTLS (the address argument);
//   - net.ListenTCP and net.ListenUDP: a nil local address, or a
//     &net.TCPAddr{...}/&net.UDPAddr{...} literal without an IP, binds every
//     interface;
//   - an http.Server literal with an Addr field (ListenAndServe binds it).
//
// A constant address is judged on its own: it must split into host and port
// and its host must be neither empty nor a wildcard. An address that is not a
// constant cannot be judged statically and must be on the allow-list, whose
// reason says where the host comes from and what checks it (for Studio and the
// portal, a loopback check that turns an empty host into 127.0.0.1).
//
// Maintainer tools under scripts/ are not covered (see maintainerTool).

var listenHostAllow = allowList{
	"internal/cli.runStudio": "the address studioListenAddr returned: an empty host becomes 127.0.0.1 and a non-loopback host is refused",
	"internal/cli.runHub":    "host is the --host flag, defaulted to 127.0.0.1 and refused unless isLoopbackAddr holds (ui.go RunE)",
	"internal/cli.serveHTTP": "opts.Addr passed checkListenAddr just above: loopback, or --allow-remote said beyond this machine is intended",
	"internal/cli.probeHub":  "binds the hub address only to see whether it is free and closes it at once; the address is the loopback host ui resolved",
	"internal/cli.runView":   "the host is the constant 127.0.0.1; only the port (a validated 0..65535 flag) varies",
}

// listenAddrArg maps a binding function to the index of its address argument.
var listenAddrArg = map[string]map[string]int{
	"net":      {"Listen": 1, "ListenPacket": 1},
	"net/http": {"ListenAndServe": 0, "ListenAndServeTLS": 0},
}

// listenStructArg maps the functions that take a *net.TCPAddr or *net.UDPAddr
// to the index of that argument.
var listenStructArg = map[string]int{"ListenTCP": 1, "ListenUDP": 1}

func listenHostRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if maintainerTool(p) {
			return
		}
		info := p.TypesInfo
		add := func(n ast.Node, msg string) {
			out = append(out, finding{pos: p.Fset.Position(n.Pos()), key: placeKey(p, file, n.Pos()), msg: msg})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				f := calledFunc(info, x)
				if f == nil || f.Pkg() == nil {
					return true
				}
				what := f.Pkg().Name() + "." + f.Name()
				if i, ok := listenAddrArg[f.Pkg().Path()][f.Name()]; ok && isPkgFunc(f, f.Pkg().Path(), f.Name()) {
					if i < len(x.Args) {
						if msg := judgeAddr(info, x.Args[i]); msg != "" {
							add(x, what+" "+msg)
						}
					}
					return true
				}
				if i, ok := listenStructArg[f.Name()]; ok && isPkgFunc(f, "net", f.Name()) {
					if i < len(x.Args) {
						if msg := judgeAddrStruct(info, x.Args[i]); msg != "" {
							add(x, what+" "+msg)
						}
					}
					return true
				}
				if sig, ok := f.Type().(*types.Signature); ok && sig.Recv() != nil && isNamed(sig.Recv().Type(), "net", "ListenConfig") &&
					(f.Name() == "Listen" || f.Name() == "ListenPacket") && len(x.Args) == 3 {
					if msg := judgeAddr(info, x.Args[2]); msg != "" {
						add(x, "net.ListenConfig."+f.Name()+" "+msg)
					}
				}
			case *ast.CompositeLit:
				if !isNamed(info.TypeOf(x), "net/http", "Server") {
					return true
				}
				for _, el := range x.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Addr" {
						if msg := judgeAddr(info, kv.Value); msg != "" {
							add(x, "http.Server{Addr} "+msg)
						}
					}
				}
			}
			return true
		})
	})
	return out
}

// judgeAddr returns why addr may bind every interface, or "" when it is a
// constant host:port with an explicit, non-wildcard host.
func judgeAddr(info *types.Info, addr ast.Expr) string {
	tv := info.Types[addr]
	if tv.Value == nil || tv.Value.Kind() != constant.String {
		return "binds an address that is not a constant (" + exprText(addr) + "); name a loopback host, or add an allow-list entry saying where the host comes from and what checks it"
	}
	s := constant.StringVal(tv.Value)
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		return "binds " + quote(s) + ", which is not host:port"
	}
	if wildcardHost(host) {
		return "binds " + quote(s) + ": no host, or a wildcard one, means every interface; name the host (127.0.0.1)"
	}
	return ""
}

// judgeAddrStruct judges the local address of net.ListenTCP / ListenUDP.
func judgeAddrStruct(info *types.Info, addr ast.Expr) string {
	e := ast.Unparen(addr)
	if id, ok := e.(*ast.Ident); ok {
		if _, isNil := info.Uses[id].(*types.Nil); isNil {
			return "binds a nil address: every interface; name the host"
		}
	}
	if u, ok := e.(*ast.UnaryExpr); ok {
		if lit, ok := ast.Unparen(u.X).(*ast.CompositeLit); ok {
			for _, el := range lit.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "IP" {
						return "binds an IP that is not a constant (" + exprText(kv.Value) + "); add an allow-list entry saying what it is"
					}
				}
			}
			return "binds an address literal without an IP: every interface; name the host"
		}
	}
	return "binds an address that is not a constant (" + exprText(addr) + "); add an allow-list entry saying where the host comes from and what checks it"
}

func wildcardHost(host string) bool {
	switch strings.Trim(host, "[]") {
	case "", "0.0.0.0", "::", "0:0:0:0:0:0:0:0":
		return true
	}
	return false
}

func quote(s string) string { return "\"" + s + "\"" }

func TestServerBindsNameTheirHost(t *testing.T) {
	listenHostAllow.check(t, listenHostRule(loadModule(t)))
}

func TestListenHostRuleCatchesPlantedBinds(t *testing.T) {
	pkgs := loadFixture(t, "listenhost")
	wantFindings(t, pkgs, listenHostRule(pkgs))
}
