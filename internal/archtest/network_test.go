package archtest

import (
	"go/ast"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 3: every outbound connection goes through internal/download.
//
// internal/download builds the one HTTP client that fetches anything
// (ledgered, verified, offline-aware). Elsewhere the rule flags what makes a
// client or a connection of its own:
//
//   - net/http's package-level Get, Head, Post and PostForm, and any use of
//     http.DefaultClient or http.DefaultTransport;
//   - an http.Client, http.Transport or net.Dialer built as a literal, with
//     new, or declared as a variable;
//   - net.Dial and its variants, and crypto/tls.Dial.
//
// Servers (http.Server, net.Listen) accept connections and are not flagged.
// Maintainer tools under scripts/ are not covered (see maintainerTool).

const downloadPkg = modulePath + "/internal/download"

var networkAllow = allowList{
	"internal/cli.<ui_hub.go>":           "hubClient asks a loopback address whether a GraphLume hub already holds the port; nothing leaves the machine",
	"internal/auditfile.NewOTLPSink":     "the OTLP log exporter posts audit lines to the collector the operator named in audit.otlp_endpoint; off unless set, refused under GRAPHLUME_OFFLINE, and it sends the audit line fields only, never source",
	"internal/auditfile.SyslogSink.send": "the syslog exporter sends audit lines to the collector the operator named in audit.syslog; off unless set, udp:// and tcp:// refused under GRAPHLUME_OFFLINE (unix:// is a local socket)",
	"internal/resolve/lspattach.dial":    "connects to a language server the user named by socket path or loopback port; nothing leaves the machine and no server is started",
	"internal/cli.dialShared":            "connects to the user's own shared server on a Unix socket under ~/.graphlume/run; nothing leaves the machine",
}

var dialFuncs = map[string][]string{
	"net/http":   {"Get", "Head", "Post", "PostForm"},
	"net":        {"Dial", "DialTimeout", "DialTCP", "DialUDP", "DialIP", "DialUnix"},
	"crypto/tls": {"Dial", "DialWithDialer"},
}

// clientTypes are the types whose construction makes a client of its own.
var clientTypes = [][2]string{{"net/http", "Client"}, {"net/http", "Transport"}, {"net", "Dialer"}}

func isClientType(t types.Type) (string, bool) {
	for _, ct := range clientTypes {
		if isNamed(t, ct[0], ct[1]) {
			return ct[0][strings.LastIndex(ct[0], "/")+1:] + "." + ct[1], true
		}
	}
	return "", false
}

func networkRule(pkgs []*packages.Package, exempt string) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath == exempt || strings.HasPrefix(p.PkgPath, exempt+"/") || maintainerTool(p) {
			return
		}
		info := p.TypesInfo
		add := func(n ast.Node, msg string) {
			out = append(out, finding{pos: p.Fset.Position(n.Pos()), key: placeKey(p, file, n.Pos()), msg: msg + "; outbound requests go through internal/download"})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				f := calledFunc(info, x)
				for pkg, names := range dialFuncs {
					if isPkgFunc(f, pkg, names...) {
						add(x, "calls "+f.Pkg().Name()+"."+f.Name())
					}
				}
				if id, ok := ast.Unparen(x.Fun).(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 {
					if _, isBuiltin := info.Uses[id].(*types.Builtin); isBuiltin {
						if name, ok := isClientType(info.TypeOf(x.Args[0])); ok {
							add(x, "makes a "+name+" with new")
						}
					}
				}
			case *ast.CompositeLit:
				if name, ok := isClientType(info.TypeOf(x)); ok {
					add(x, "builds a "+name)
				}
			case *ast.SelectorExpr:
				if v, ok := info.Uses[x.Sel].(*types.Var); ok && v.Pkg() != nil && v.Pkg().Path() == "net/http" &&
					(v.Name() == "DefaultClient" || v.Name() == "DefaultTransport") {
					add(x, "uses http."+v.Name())
				}
			case *ast.ValueSpec:
				for _, id := range x.Names {
					if v, ok := info.Defs[id].(*types.Var); ok {
						if _, isPtr := v.Type().(*types.Pointer); isPtr {
							continue
						}
						if name, ok := isClientType(v.Type()); ok && len(x.Values) == 0 {
							add(id, "declares a "+name)
						}
					}
				}
			}
			return true
		})
	})
	return out
}

func TestOutboundRequestsGoThroughDownload(t *testing.T) {
	networkAllow.check(t, networkRule(loadModule(t), downloadPkg))
}

func TestNetworkRuleCatchesPlantedClients(t *testing.T) {
	pkgs := loadFixture(t, "network/...")
	wantFindings(t, pkgs, networkRule(pkgs, pkgs[0].PkgPath[:strings.Index(pkgs[0].PkgPath, "/testdata/network")]+"/testdata/network/download"))
}
