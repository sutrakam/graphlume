package archtest

import (
	"go/ast"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 5: MCP tool answers are framed in one place.
//
// A tool handler returns through Server.reply (respond), which bounds the
// answer, frames untrusted text and attaches provenance, or through failWith
// (failEcho, failFrom) for an error, all of which frame in failEvidence. The rule is a cheap static one: in internal/mcp, an
// mcp.CallToolResult literal is built only by the functions on the
// allow-list below. The answers' runtime shape is the MCP contract harness's
// to check; this rule only keeps new handlers from building results directly.

const mcpPkg = modulePath + "/internal/mcp"
const sdkPkg = "github.com/modelcontextprotocol/go-sdk/mcp"

var mcpResultAllow = allowList{
	"internal/mcp.Server.respond":          "the frame path: every reply ends here",
	"internal/mcp.failEvidence":            "the error frame path: failWith, failEcho and failFrom all end here",
	"internal/mcp.indexState.result":       "tools whose structured result is not the Response envelope (the reports, structure) frame their text with indexState.frame and carry its provenance and notes in meta",
	"internal/mcp.Server.registerHookTool": "the internal PreToolUse hook tool answers Claude Code's hook, not an agent, with plain text",
	"internal/mcp.Server.usageMiddleware":  "the panic guard turns a handler's panic into an error result; there is no Response to frame",
	"internal/mcp.routedResult":            "a call routed to another served repository carries that repository's answer, which its own server already framed",
}

func mcpResultRule(pkgs []*packages.Package, pkgPath string) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath != pkgPath {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if ok && isNamed(p.TypesInfo.TypeOf(lit), sdkPkg, "CallToolResult") {
				out = append(out, finding{
					pos: p.Fset.Position(lit.Pos()),
					key: placeKey(p, file, lit.Pos()),
					msg: "builds an mcp.CallToolResult; return through s.reply (or failWith for an error)",
				})
			}
			return true
		})
	})
	return out
}

func TestMCPResultsAreFramedInOnePlace(t *testing.T) {
	mcpResultAllow.check(t, mcpResultRule(loadModule(t), mcpPkg))
}

func TestMCPResultRuleCatchesPlantedResults(t *testing.T) {
	pkgs := loadFixture(t, "mcpresult")
	wantFindings(t, pkgs, mcpResultRule(pkgs, pkgs[0].PkgPath))
}
