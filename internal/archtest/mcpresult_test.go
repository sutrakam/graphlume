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
// for an error. The rule is a cheap static one: in internal/mcp, an
// mcp.CallToolResult literal is built only by the functions on the
// allow-list below. The answers' runtime shape is the MCP contract harness's
// to check; this rule only keeps new handlers from building results directly.

const mcpPkg = modulePath + "/internal/mcp"
const sdkPkg = "github.com/modelcontextprotocol/go-sdk/mcp"

var mcpResultAllow = allowList{
	"internal/mcp.Server.respond":          "the frame path: every reply ends here",
	"internal/mcp.failWith":                "the error frame path: every tool failure ends here",
	"internal/mcp.Server.runReport":        "report tools keep the command's own JSON as the structured result and frame the text with indexState.frame and meta",
	"internal/mcp.Server.reportADR":        "the no-match answer of the ADR report, framed with indexState.frame and meta as runReport's",
	"internal/mcp.Server.reportEvents":     "the events report, framed with indexState.frame and meta as runReport's",
	"internal/mcp.Server.folderStructure":  "renders its own table and adds indexStateFor's notes and provenance by hand; a candidate to move onto indexState.frame",
	"internal/mcp.Server.registerHookTool": "the internal PreToolUse hook tool answers Claude Code's hook, not an agent, with plain text",
	"internal/mcp.Server.usageMiddleware":  "the panic guard turns a handler's panic into an error result; there is no Response to frame",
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
