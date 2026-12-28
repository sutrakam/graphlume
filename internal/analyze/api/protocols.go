package api

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// WebSocket endpoints and connections, and MCP (Model Context Protocol) tools
// and tool calls.
//
// A WebSocket endpoint is a route "WS /ws/orders" and a connection to it a call
// to the same path; the host of ws:// and wss:// URLs is dropped as an HTTP
// URL's is. An MCP tool a server registers is a route "TOOL /mcp/tools/<name>"
// whose handler is the function that implements it, and a client's call_tool
// with that name is a call to it — which is how an agent-facing tool and the
// code behind it become one path in the graph.

const (
	FrameworkWebSocket Framework = "websocket"
	FrameworkMCP       Framework = "mcp"
	ClientWebSocket    Client    = "websocket"
	ClientMCP          Client    = "mcp"
)

func mcpPath(tool string) string { return "/mcp/tools/" + tool }

var (
	// FastAPI / Starlette: @app.websocket("/ws/x"), @router.websocket_route("/x")
	wsPyRoute = relazy.New(`^\s*@(\w+)\.websocket(?:_route)?\s*\(`)
	// Spring: @ServerEndpoint("/ws/x"); registry.addHandler(handler, "/ws/x")
	wsJavaEndpoint = relazy.New(`@ServerEndpoint\s*\(\s*(?:value\s*=\s*)?"([^"]+)"`)
	wsJavaHandler  = relazy.New(`\.addHandler\s*\(\s*(\w+)[^,]*,\s*"([^"]+)"`)
	// NestJS: @WebSocketGateway({ path: '/ws' }) or @WebSocketGateway(81, { namespace: 'chat' })
	wsNestGateway = relazy.New(`@WebSocketGateway\s*\([^)]*\b(?:path|namespace)\s*:\s*['"]([^'"]+)['"]`)
	// ws: new WebSocketServer({ path: "/ws" }) / new WebSocket.Server({ ..., path: '/x' })
	wsNodeServer = relazy.New(`new\s+(?:WebSocketServer|WebSocket\.Server|WSServer)\s*\(\s*\{[^}]*\bpath\s*:\s*['"]([^'"]+)['"]`)
	// Go: a handler that upgrades: mux.HandleFunc("/ws", serveWS) where serveWS calls Upgrade —
	// read as the route the HTTP extractor already reports, so nothing extra here.

	// Connections.
	wsJSClient   = relazy.New(`new\s+WebSocket\s*\(\s*`)
	wsPyClient   = relazy.New(`\b(?:websockets|websocket|aiohttp_ws|ws)\s*\.\s*(?:connect|create_connection|ws_connect)\s*\(\s*`)
	wsPyClient2  = relazy.New(`\.ws_connect\s*\(\s*`)
	wsGoClient   = relazy.New(`\b(?:websocket\.(?:DefaultDialer|Dialer\{[^}]*\})|\w*[Dd]ialer)\s*\.\s*Dial(?:Context)?\s*\(\s*(?:ctx\s*,\s*)?`)
	wsJavaClient = relazy.New(`\.(?:execute|doHandshake|connectToServer)\s*\([^,]*,\s*`)
	wsCSClient   = relazy.New(`\.ConnectAsync\s*\(\s*new\s+Uri\s*\(\s*`)

	// MCP servers.
	// Python FastMCP / mcp SDK: @mcp.tool() / @server.tool(name="x") then def
	mcpPyTool = relazy.New(`^\s*@\w+\.tool\s*\((?:[^)]*\bname\s*=\s*["']([^"']+)["'])?`)
	// TypeScript SDK: server.tool("name", ...) / server.registerTool("name", ...)
	mcpJSTool = relazy.New(`\b\w+\s*\.\s*(?:tool|registerTool)\s*\(\s*['"]([^'"]+)['"]\s*,`)
	// Go SDKs: mcp.AddTool(server, &mcp.Tool{Name: "x"}, handler) / s.AddTool(mcp.NewTool("x", ...), handler)
	mcpGoTool = relazy.New(`AddTool\s*\(.*?(?:Name\s*:\s*"([^"]+)"|NewTool\s*\(\s*"([^"]+)")[^)]*\)?[^,]*,\s*(\w+)`)
	// Java SDK: new McpServerFeatures.SyncToolSpecification(new Tool("x", ...), handler)
	mcpJavaTool = relazy.New(`new\s+(?:McpSchema\.)?Tool\s*\(\s*"([^"]+)"`)

	// MCP clients: session.call_tool("x") / client.callTool({ name: "x" }) / session.CallTool(ctx, &mcp.CallToolParams{Name: "x"})
	mcpCall = relazy.New(`\.\s*(?:call_tool|callTool|CallTool)\s*\(\s*(?:ctx\s*,\s*)?(?:&?\w+\.CallToolParams\s*\{[^}]*?Name\s*:\s*|\{[^}]*?\bname\s*:\s*|(?:name\s*=\s*)?)["'` + "`" + `]([^"'` + "`" + `]+)["'` + "`" + `]`)
)

func extractWebSocketRoutes(lang string, lines []string) []Route {
	var out []Route
	add := func(path, handler string, line int) {
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		out = append(out, Route{Method: "WS", Path: path, Handler: handler, Framework: FrameworkWebSocket, Line: line, Confidence: model.ConfidenceHigh})
	}
	var pyPrefixes, pyNames map[string]string
	for i, line := range lines {
		if isComment(line) {
			continue
		}
		switch lang {
		case "python":
			if m := wsPyRoute.FindStringSubmatch(line); m != nil {
				name := ""
				for j := i + 1; j < len(lines) && j <= i+4; j++ {
					if d := pyDefLine.FindStringSubmatch(lines[j]); d != nil {
						name = d[1]
						break
					}
				}
				if pyPrefixes == nil {
					code := pyCodeLines(lines)
					pyPrefixes, pyNames = pyRouterPrefixes(code), pyStringConsts(code)
				}
				dec, _ := readBalancedParen(lines, i, 10)
				expr, ok := pyPathExpr(pyCallArgs(dec))
				if !ok {
					continue
				}
				p := pyReadPath(expr, pyNames)
				add(joinRoutePath(pyPrefixes[m[1]], p.val), name, i+1)
				out[len(out)-1].Router = m[1]
				out[len(out)-1].Unresolved = unreadNote(readPath{full: true}, p, readPath{full: true})
			}
		case "java":
			if m := wsJavaEndpoint.FindStringSubmatch(line); m != nil {
				add(m[1], "", i+1)
			}
			if m := wsJavaHandler.FindStringSubmatch(line); m != nil {
				add(m[2], m[1], i+1)
			}
		case "js":
			if m := wsNestGateway.FindStringSubmatch(line); m != nil {
				add(m[1], "", i+1)
			}
			if m := wsNodeServer.FindStringSubmatch(line); m != nil {
				add(m[1], "", i+1)
			}
		}
	}
	return out
}

func extractMCPTools(lang string, lines []string) []Route {
	var out []Route
	add := func(name, handler string, line int) {
		if name == "" {
			return
		}
		out = append(out, Route{Method: "TOOL", Path: mcpPath(name), Handler: handler, Framework: FrameworkMCP, Line: line, Confidence: model.ConfidenceHigh})
	}
	for i, line := range lines {
		if isComment(line) {
			continue
		}
		switch lang {
		case "python":
			if m := mcpPyTool.FindStringSubmatch(line); m != nil {
				for j := i + 1; j < len(lines) && j <= i+4; j++ {
					if d := pyDefLine.FindStringSubmatch(lines[j]); d != nil {
						add(firstNonEmpty(m[1], d[1]), d[1], j+1)
						break
					}
				}
			}
		case "js":
			if m := mcpJSTool.FindStringSubmatch(line); m != nil && !inString(line, strings.Index(line, m[0])) {
				add(m[1], "", i+1)
			}
		case "go":
			if m := mcpGoTool.FindStringSubmatch(line); m != nil {
				add(firstNonEmpty(m[1], m[2]), m[3], i+1)
			}
		case "java":
			if m := mcpJavaTool.FindStringSubmatch(line); m != nil {
				add(m[1], "", i+1)
			}
		}
	}
	return out
}

// extractProtocolCalls reads GraphQL operations, WebSocket connections and MCP
// tool calls in one file.
func extractProtocolCalls(lang, src string, lines []string) []Call {
	out := extractGraphQLOperations(lang, src)
	var wsRe []*relazy.Regexp
	switch lang {
	case "js":
		wsRe = []*relazy.Regexp{wsJSClient}
	case "python":
		wsRe = []*relazy.Regexp{wsPyClient, wsPyClient2}
	case "go":
		wsRe = []*relazy.Regexp{wsGoClient}
	case "java":
		wsRe = []*relazy.Regexp{wsJavaClient}
	case "csharp":
		wsRe = []*relazy.Regexp{wsCSClient}
	}
	for i, line := range lines {
		if isComment(line) || isHashComment(lang, line) {
			continue
		}
		for _, re := range wsRe {
			loc := re.FindStringIndex(line)
			if loc == nil || inString(line, loc[0]) {
				continue
			}
			args := splitArgs(line[loc[1]:] + ")")
			if len(args) == 0 {
				continue
			}
			a := strings.TrimSpace(args[0])
			if !strings.Contains(a, "ws://") && !strings.Contains(a, "wss://") && !isURLish(a) && !strings.Contains(a, "/ws") {
				continue // a WebSocket call names a ws URL or a variable that holds one
			}
			path, dyn, ok := templateURL(a)
			if !ok {
				continue
			}
			out = append(out, newCall("WS", path, dyn, ClientWebSocket, i+1))
			break
		}
		if m := mcpCall.FindStringSubmatchIndex(line); m != nil && !inString(line, m[0]) {
			out = append(out, newCall("TOOL", mcpPath(line[m[2]:m[3]]), false, ClientMCP, i+1))
		}
	}
	return out
}
