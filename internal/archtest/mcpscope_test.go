package archtest

import (
	"go/ast"
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 9: MCP tools are registered only through the scope allow-list.
//
// internal/mcp exposes a tool only when the profile and the operator's tool
// allow-list (Deps.AllowTools, which Server.ScopedAs sets for a team scope)
// both admit it. toolFilter intersects the two into an `allowed` set, and the
// generic addTool is the gate: it drops any tool `allowed` does not name
// before it calls the SDK. A tool registered any other way reaches a caller
// the operator scoped away from it. The rule has two parts:
//
//   - a call that registers a tool with the SDK directly, the package-level
//     mcp.AddTool or the (*mcp.Server).AddTool method of
//     github.com/modelcontextprotocol/go-sdk/mcp, anywhere in the module, is
//     flagged unless its function is on the allow-list (the gate itself, and
//     registerHookTool, which applies AllowTools on its own);
//   - a call to the gate (a package-level function named addTool) whose
//     `allowed` argument (the second) is not a variable that is either a
//     parameter of the calling function or was assigned from a toolFilter
//     call in it is flagged: nil or a map literal passes every tool, or a
//     hand-made set, through the gate.
//
// The second part does not follow a variable that is reassigned after its
// definition; the register* functions take `allowed` as a parameter from
// NewServer, which computed it with toolFilter.

var mcpScopeAllow = allowList{
	"internal/mcp.addTool":                 "the gate: returns before sdk.AddTool unless toolFilter's allowed set names the tool",
	"internal/mcp.Server.registerHookTool": "the PreToolUse hook tool: registered raw, but returns first unless AllowTools is empty or names hook_pre_tool",
}

// mcpGate is the name of the gate function.
const mcpGate = "addTool"

func mcpScopeRule(pkgs []*packages.Package, sdk string) []finding {
	var out []finding
	eachFunc(pkgs, func(p *packages.Package, file *ast.File, decl *ast.FuncDecl) {
		if maintainerTool(p) {
			return
		}
		info := p.TypesInfo
		ast.Inspect(decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(info, call)
			if f == nil || f.Pkg() == nil {
				return true
			}
			switch {
			case f.Pkg().Path() == sdk && f.Name() == "AddTool":
				out = append(out, finding{
					pos: p.Fset.Position(call.Pos()),
					key: placeKey(p, file, call.Pos()),
					msg: "registers an MCP tool with the SDK directly; go through addTool, which applies the profile and the AllowTools scope",
				})
			case f.Name() == mcpGate && f.Pkg() == p.Types && isPkgFunc(f, p.PkgPath, mcpGate) && len(call.Args) >= 2:
				if !scopedAllowed(info, decl, call.Args[1]) {
					out = append(out, finding{
						pos: p.Fset.Position(call.Pos()),
						key: placeKey(p, file, call.Pos()),
						msg: "calls addTool with " + types.ExprString(call.Args[1]) + " as the allowed set, not the toolFilter result; the tool would bypass the scope",
					})
				}
			}
			return true
		})
	})
	return out
}

// scopedAllowed reports whether arg is a variable that decl takes as a
// parameter, or defines from a call to toolFilter.
func scopedAllowed(info *types.Info, decl *ast.FuncDecl, arg ast.Expr) bool {
	id, ok := ast.Unparen(arg).(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := info.Uses[id].(*types.Var)
	if !ok {
		return false
	}
	for _, field := range decl.Type.Params.List {
		for _, name := range field.Names {
			if info.Defs[name] == v {
				return true
			}
		}
	}
	found := false
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return !found
		}
		for i, l := range as.Lhs {
			lid, ok := l.(*ast.Ident)
			if !ok || (info.Defs[lid] != v && info.Uses[lid] != v) {
				continue
			}
			if c, ok := ast.Unparen(as.Rhs[i]).(*ast.CallExpr); ok {
				if f := calledFunc(info, c); f != nil && f.Name() == "toolFilter" {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

func TestMCPToolsRegisterThroughTheScope(t *testing.T) {
	mcpScopeAllow.check(t, mcpScopeRule(loadModule(t), sdkPkg))
}

func TestMCPScopeRuleCatchesPlantedRegistrations(t *testing.T) {
	pkgs := loadFixture(t, "mcpscope")
	wantFindings(t, pkgs, mcpScopeRule(pkgs, sdkPkg))
}
