package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
)

type frontdoorArgs struct {
	Action string `json:"action" jsonschema:"What to do: an action the description's examples show. 'estate': links, callers or impact in kind, member:symbol in name."`

	Query   string `json:"query,omitempty" jsonschema:"Search text, task, SQL, 'paths' target, 'handoff' goal or 'pattern' snippet."`
	Name    string `json:"name,omitempty" jsonschema:"Symbol, table, config key or git revision."`
	NewName string `json:"new_name,omitempty" jsonschema:"Replacement identifier for 'rename'."`

	PlanToken string `json:"plan_token,omitempty" jsonschema:"rename, pattern: token from a preview; applies it."`
	Path      string `json:"path,omitempty" jsonschema:"File path to scope or disambiguate."`
	Line      int    `json:"line,omitempty" jsonschema:"1-based line."`

	Diff         string `json:"diff,omitempty" jsonschema:"Unified git diff."`
	Content      string `json:"content,omitempty" jsonschema:"'patch': file content; 'traceback': stack trace; 'pattern': rewrite template."`
	Within       string `json:"within,omitempty" jsonschema:"Path filter, e.g. 'src/'."`
	ExcludeTests bool   `json:"exclude_tests,omitempty" jsonschema:"callers, references, impact: leave out test files."`
	Lang         string `json:"lang,omitempty" jsonschema:"'search', 'pattern': language."`
	Kind         string `json:"kind,omitempty" jsonschema:"Filter: symbol kind, HTTP method, blindspot category or estate sub-action."`
	Match        string `json:"match,omitempty" jsonschema:"For 'symbol': exact (default), prefix or fuzzy name matching."`
	Status       string `json:"status,omitempty" jsonschema:"Status filter for 'config' listing: undeclared, unread, or declared."`

	MinConfidence  string   `json:"min_confidence,omitempty" jsonschema:"Confidence floor: exact, high, medium, or low."`
	Limit          int      `json:"limit,omitempty" jsonschema:"Maximum items to return."`
	Offset         int      `json:"offset,omitempty" jsonschema:"Pagination offset."`
	Cursor         string   `json:"cursor,omitempty" jsonschema:"next_cursor from the previous answer, in place of offset."`
	MaxTokens      int      `json:"max_tokens,omitempty" jsonschema:"'context': tokens to gather (1000-64000, 2000)."`
	HubDegreeLimit int      `json:"hub_degree_limit,omitempty" jsonschema:"Graph walks do not expand through symbols with more edges than this (0 = off)."`
	DryRun         bool     `json:"dry_run,omitempty" jsonschema:"Preview without writing."`
	Via            string   `json:"via,omitempty" jsonschema:"Symbol 'paths' must pass."`
	Exclude        []string `json:"exclude,omitempty" jsonschema:"Symbols 'paths' avoids."`
	MaxDepth       int      `json:"max_depth,omitempty" jsonschema:"Maximum hops for 'paths' (default 6) 'tests' (1 to 8, default 4) or 'flows' (default 8)."`
	Fresh          bool     `json:"fresh,omitempty" jsonschema:"explore, context, symbol: serve all source in full, even lines already sent."`
	Expand         []string `json:"expand,omitempty" jsonschema:"For 'search' and 'context': up to 12 identifier names the code may use."`

	Async bool   `json:"async,omitempty" jsonschema:"'index': run in the background, answer with a job id."`
	Job   string `json:"job,omitempty" jsonschema:"'status': job id (default: latest)."`

	SandboxID string `json:"sandbox_id,omitempty" jsonschema:"'sandbox_query': id of a kept output (none: list them)."`

	Files   []string `json:"files,omitempty" jsonschema:"'pack': files to outline."`
	Symbols []string `json:"symbols,omitempty" jsonschema:"'pack': symbols to include."`

	Items []batchItem `json:"items,omitempty" jsonschema:"'batch': up to 8 read-only {action, args, as} items. An arg '$hits[0].name' is a field of a row the item named hits answered."`

	At string `json:"at,omitempty" jsonschema:"Lookups and graph walks: answer at this commit or tag."`

	Budget int `json:"budget,omitempty" jsonschema:"Most tokens the answer may use, for actions that read code."`

	View string `json:"view,omitempty" jsonschema:"'changes': review; context, pack: signatures (or outline) or bodies."`

	Fields []string       `json:"fields,omitempty" jsonschema:"List actions: project only these item fields (e.g. symbol, path, line, why, excerpt)."`
	Params map[string]any `json:"params,omitempty" jsonschema:"Optional action-specific parameters (use action='describe' to inspect)."`

	IfNoneMatch string `json:"if_none_match,omitempty" jsonschema:"Read actions: etag of an earlier answer; unchanged index and arguments reply not_modified."`
}

// frontdoorActions are the actions the front door routes, by their primary
// names, in the order its refusals list them. The action argument's schema
// lists the same names; TestFrontdoorNamesEveryActionItRoutes holds the two
// together.
var frontdoorActions = []string{
	"explore", "context", "search", "symbol", "callers", "callees", "references", "writers", "impact", "tests",
	"diff", "compress_diff", "changes", "compare", "compat", "implementations", "overview", "query", "outline", "skeleton", "read_symbol", "sandbox_query", "handoff", "pack", "endpoints", "outbound", "tables", "blindspots",
	"plan", "rename", "config", "patch", "paths", "flow_verdict", "traceback",
	"mentions", "memory_search", "history", "projects", "estate", "pattern", "flows", "gates", "flows_to", "shape_check", "api_impact", "index", "status", "batch", "describe",
}

// frontdoorActionList is frontdoorActions as a refusal names them.
func frontdoorActionList() string {
	quoted := make([]string, len(frontdoorActions))
	for i, a := range frontdoorActions {
		quoted[i] = "'" + a + "'"
	}
	last := len(quoted) - 1
	return strings.Join(quoted[:last], ", ") + ", or " + quoted[last]
}

func (s *Server) registerFrontdoor(allowed map[string]bool) {
	if allowed == nil || !allowed["graphlume"] {
		return
	}
	descs := toolDescriptions()
	t := &sdk.Tool{
		Meta:        frontDoorMeta(),
		Name:        "graphlume",
		Description: descs["graphlume"],
	}
	addTool(s, allowed, t, s.graphlumeFrontdoor)
	// The write actions are a tool of their own, listed only when the server
	// may write: a read-only session never sees them in its tool list, and
	// --read-only wins over --allow-edits.
	if s.deps.Config.AllowEdits && !s.deps.Config.ReadOnly {
		addTool(s, allowed, &sdk.Tool{
			Name: "graphlume_edit",
			Description: "Change code by symbol: replace_body (swap a symbol's body), insert_after (add code after a symbol) " +
				"safe_delete (remove a symbol nothing depends on), edit_symbol (replace a body, refused if the result does not parse) " +
				"or batch_edit (several such edits, all or none). An edit that would leave the file unparseable, or that holds " +
				"a placeholder such as '... existing code ...', is refused. Writes to disk unless dry_run is true; the index " +
				"catches up with the edit before the next answer. annotate stores a summary or remark you wrote about a symbol " +
				"(content, kind, model); it changes no file, and the symbol answer shows it labelled llm, never as a proved fact. " +
				"note stores what you learned about a symbol, or with path alone about a file (content, at most 500 characters; type, tags), " +
				"for the next agent; answers about it say the note exists, and graphlume action='memory_search' finds it. " +
				"lock tells the agents in the repository's other worktrees what you are about to change (path, optional name, content: why): " +
				"advice that expires in 30 minutes.",
		}, s.graphlumeEdit)
	}
}

// frontdoorNeeds refuses a front-door call that lacks an argument its action
// needs, naming the argument as the front door takes it. The tool an action
// delegates to names its own argument (symbol, task, from, new_body), which a
// caller of the front door cannot pass.
func frontdoorNeeds(action, msg, hint string) (*sdk.CallToolResult, *Response, error) {
	return failWith("invalid_argument", fmt.Sprintf("%s, then call again with action='%s'.", hint, action), "%s", msg)
}

// frontDoorMeta is the front door's _meta. Empty unless
// GRAPHLUME_MCP_ALWAYS_LOAD=1: then Claude Code (v2.1.285 or later) loads
// the tool's schema at session start instead of deferring it behind tool
// search. It exists to compare profiles in a paired agent evaluation; the
// default is chosen from that result.
func frontDoorMeta() sdk.Meta {
	if os.Getenv("GRAPHLUME_MCP_ALWAYS_LOAD") != "1" {
		return nil
	}
	return sdk.Meta{"anthropic/alwaysLoad": true}
}

func (s *Server) frontdoorDispatch(ctx context.Context, req *sdk.CallToolRequest, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if action == "" {
		return failWith("invalid_argument",
			"Specify an action: "+frontdoorActionList()+".",
			"action is required")
	}

	if s.deps.Config.ReadOnly && isFrontdoorWriteAction(action) {
		return failWith("permission_denied",
			"This server was started with --read-only, so it has no edit actions. Make the change in the editor, then call graphlume again.",
			"action %q is not available: the server is read-only", action)
	}

	if strings.TrimSpace(args.At) != "" {
		return s.answerAt(ctx, req, action, args)
	}

	switch action {
	case "explore", "inspect":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.exploreSymbol(ctx, req, exploreArgs{
			Name:             name,
			Path:             args.Path,
			Line:             args.Line,
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
			Limit:            args.Limit,
			freshArg:         freshArg{Fresh: args.Fresh},
		})

	case "context", "task", "task_context":
		if s.deps.Graph == nil {
			return s.guide(ctx, req, 0, "unresolved",
				"The project graph is not resolved, so context cannot be answered yet.",
				"Resolve the project graph first with 'graphlume resolve' to enable task context.")
		}
		task := args.Query
		if task == "" {
			task = args.Name
		}
		if strings.TrimSpace(task) == "" {
			return frontdoorNeeds(action, "query must not be empty — describe the change you intend to make",
				"Pass query: the change you intend to make")
		}
		return s.getTaskContext(ctx, req, taskContextArgs{
			Task:                      task,
			MaxFiles:                  args.Limit,
			MaxTokens:                 args.MaxTokens,
			Within:                    args.Within,
			pageArg:                   pageArg{Cursor: args.Cursor},
			precisionMinConfidenceArg: precisionMinConfidenceArg{MinConfidence: args.MinConfidence},
			hubDegreeLimitArg:         hubDegreeLimitArg{HubDegreeLimit: args.HubDegreeLimit},
			freshArg:                  freshArg{Fresh: args.Fresh},
			expandArg:                 expandArg{Expand: args.Expand},
			View:                      args.View,
		})

	case "search":
		q := args.Query
		if q == "" {
			q = args.Name
		}
		return s.searchCode(ctx, req, searchArgs{
			Query:     q,
			Limit:     args.Limit,
			Within:    args.Within,
			Lang:      args.Lang,
			Offset:    args.Offset,
			expandArg: expandArg{Expand: args.Expand},
		})

	case "symbol", "definition":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		if args.Path != "" || args.Line > 0 {
			return s.getSymbol(ctx, req, symbolRefArgs{
				Name:             name,
				Path:             args.Path,
				lineArg:          lineArg{Line: args.Line},
				minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
				freshArg:         freshArg{Fresh: args.Fresh},
			})
		}
		return s.findSymbol(ctx, req, symbolArgs{
			Name:             name,
			Kind:             args.Kind,
			Within:           args.Within,
			Offset:           args.Offset,
			Match:            args.Match,
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
		})

	case "callers":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.findCallers(ctx, req, siteArgs{
			relationArgs: relationArgs{
				Name:             name,
				Path:             args.Path,
				lineArg:          lineArg{Line: args.Line},
				minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
				pageArg:          pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
			},
			Within:       args.Within,
			ExcludeTests: args.ExcludeTests,
		})

	case "writers":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.findWriters(ctx, req, siteArgs{
			relationArgs: relationArgs{
				Name:             name,
				Path:             args.Path,
				lineArg:          lineArg{Line: args.Line},
				minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
				pageArg:          pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
			},
			Within: args.Within,
		})

	case "callees":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.findCallees(ctx, req, relationArgs{
			Name:             name,
			Path:             args.Path,
			lineArg:          lineArg{Line: args.Line},
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
			pageArg:          pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "implementations":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.findImplementations(ctx, req, implementationArgs{relationArgs: relationArgs{
			Name:             name,
			Path:             args.Path,
			lineArg:          lineArg{Line: args.Line},
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
			pageArg:          pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		}})

	case "references", "refs":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.findReferences(ctx, req, siteArgs{
			relationArgs: relationArgs{
				Name:             name,
				Path:             args.Path,
				lineArg:          lineArg{Line: args.Line},
				minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
				pageArg:          pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
			},
			Within:       args.Within,
			ExcludeTests: args.ExcludeTests,
		})

	case "impact":
		if s.deps.Graph == nil {
			return s.guide(ctx, req, 0, "unresolved",
				"The project graph is not resolved, so impact cannot be answered yet.",
				"Resolve the project graph first with 'graphlume resolve' to enable impact analysis.")
		}
		name := args.Name
		if name == "" {
			name = args.Query
		}
		if strings.TrimSpace(args.Diff) != "" {
			plannedFiles := diffFilePaths(args.Diff)
			var plannedSymbols []string
			if strings.TrimSpace(name) != "" {
				plannedSymbols = []string{strings.TrimSpace(name)}
			}
			if len(plannedFiles) == 0 && len(plannedSymbols) == 0 {
				return frontdoorNeeds(action, "diff contained no file paths and name is empty", "Pass name or a unified diff with file headers")
			}
			return s.impactAnalysis(ctx, req, impactArgs{
				Mode:              impactModeDryRun,
				PlannedFiles:      plannedFiles,
				PlannedSymbols:    plannedSymbols,
				MinConfidence:     args.MinConfidence,
				hubDegreeLimitArg: hubDegreeLimitArg{HubDegreeLimit: args.HubDegreeLimit},
				pageArg:           pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
			})
		}
		if strings.TrimSpace(name) == "" {
			return frontdoorNeeds(action, "name must not be empty", "Pass name: the symbol whose impact to analyse")
		}
		return s.impactAnalysis(ctx, req, impactArgs{
			Symbol:            name,
			Path:              args.Path,
			ExcludeTests:      args.ExcludeTests,
			lineArg:           lineArg{Line: args.Line},
			MinConfidence:     args.MinConfidence,
			hubDegreeLimitArg: hubDegreeLimitArg{HubDegreeLimit: args.HubDegreeLimit},
			pageArg:           pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "tests":
		if s.deps.Graph == nil {
			return s.guide(ctx, req, 0, "unresolved",
				"The project graph is not resolved, so tests cannot be answered yet.",
				"Resolve the project graph first with 'graphlume resolve' to enable test discovery.")
		}
		name := args.Name
		if name == "" {
			name = args.Query
		}
		if strings.TrimSpace(name) == "" {
			return frontdoorNeeds(action, "name must not be empty", "Pass name: the symbol whose tests to find")
		}
		return s.findTests(ctx, req, testsArgs{
			Symbol:            name,
			Path:              args.Path,
			lineArg:           lineArg{Line: args.Line},
			minConfidenceArg:  minConfidenceArg{MinConfidence: args.MinConfidence},
			hubDegreeLimitArg: hubDegreeLimitArg{HubDegreeLimit: args.HubDegreeLimit},
			pageArg:           pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
			MaxDepth:          args.MaxDepth,
		})

	case "changes":
		// name is the base revision and query the head, the way handoff takes
		// its base in name.
		// view=review is the review view, as on the changes tool: name may
		// then be omitted (the merge-base with the default branch). budget
		// bounds either view. kind stays the list filter it is on the changes tool.
		view := strings.ToLower(strings.TrimSpace(args.View))
		if strings.EqualFold(strings.TrimSpace(args.Kind), "review") {
			return frontdoorNeeds(action, "kind=review is not a list of changes; the review view is view=review",
				"Pass view='review' in place of kind")
		}
		if strings.TrimSpace(args.Name) == "" && view == "" {
			return frontdoorNeeds(action, "name must not be empty", "Pass name: the revision the change starts from, e.g. 'main'; query is the revision it ends at (default HEAD, or WORKTREE or STAGED)")
		}
		return s.analyzeChange(ctx, req, changeArgs{
			Base:          args.Name,
			Head:          args.Query,
			MinConfidence: args.MinConfidence,
			View:          view,
			Budget:        args.Budget,
			Kind:          args.Kind,
			pageArg:       pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "compare":
		// name is the base commit and query the head, like 'changes'.
		return s.compareAnswer(ctx, req, args.Name, args.Query)

	case "compat":
		return s.compatAnswer(ctx, req, args.Name, args.Query)

	case "diff", "compress_diff":
		return s.minimizeDiff(ctx, req, minimizeDiffArgs{
			Diff: args.Diff,
		})

	case "overview", "project_overview":
		return s.getProjectOverview(ctx, req, emptyArgs{})

	case "query", "sql", "graph_query", "query_graph", "graph":
		q := args.Query
		if q == "" {
			q = args.Name
		}
		return s.searchGraph(ctx, req, searchGraphArgs{
			Query: q,
			Limit: args.Limit,
		})

	case "outline":
		return s.getFileOutline(ctx, req, fileOutlineArgs{
			Path: args.Path,
		})

	case "skeleton": // the old name of outline
		return s.runSkeleton(ctx, req, skeletonArgs{
			Path: args.Path,
		})

	case "read_symbol":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		if strings.TrimSpace(name) == "" {
			return frontdoorNeeds(action, "name must not be empty", "Pass name: the symbol to read whole")
		}
		return s.readSymbol(ctx, req, readSymbolArgs{Tool: action, Name: name, Path: args.Path, Line: args.Line})

	case "sandbox_query":
		return s.sandboxQuery(ctx, req, sandboxArgs{ID: args.SandboxID, Mode: args.Kind, Pattern: args.Query,
			Line: args.Line, Limit: args.Limit})

	case "pack":
		return s.packAction(ctx, req, packArgs{Task: args.Query, Files: args.Files, Symbols: args.Symbols, Budget: answerBudget(args),
			MinConfidence: args.MinConfidence, View: args.View})

	case "handoff":
		if s.deps.Graph == nil {
			return s.guide(ctx, req, 0, "unresolved",
				"The project graph is not resolved, so handoff cannot be answered yet.",
				"Resolve the project graph first with 'graphlume resolve' to enable the handoff capsule.")
		}
		return s.buildHandoff(ctx, req, handoffArgs{
			Base:   args.Name,
			Budget: answerBudget(args),
			Goal:   args.Query,
		})

	case "endpoints", "api_endpoints":
		return s.findAPIEndpoints(ctx, req, apiEndpointArgs{
			Method:  args.Kind, // can pass method e.g. GET
			Query:   args.Query,
			Within:  args.Within,
			pageArg: pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "outbound", "client_calls":
		return s.findOutboundCalls(ctx, req, outboundArgs{
			Kind:    args.Kind, // an HTTP verb, or the client: grpc, graphql, fetch, ...
			Query:   args.Query,
			Within:  args.Within,
			pageArg: pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "tables", "db_tables", "database":
		return s.findDBAccess(ctx, req, dbAccessArgs{
			Table:   args.Name,
			Query:   args.Query,
			Within:  args.Within,
			pageArg: pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "estate":
		if s.deps.Estate == nil {
			return failWith("unsupported",
				"Start the server with 'graphlume serve --estate <file>', or set estate: in your user config.",
				"no estate is configured for this server")
		}
		sub := strings.ToLower(strings.TrimSpace(args.Kind))
		if sub == "" {
			sub = estateLinks
		}
		symbol := args.Name
		if symbol == "" {
			symbol = args.Query
		}
		return s.estateTool(ctx, req, estateArgs{
			Action:        sub,
			Symbol:        symbol,
			Path:          args.Path,
			Depth:         args.MaxDepth,
			MinConfidence: args.MinConfidence,
			pageArg:       pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "projects", "list_projects":
		return s.listProjects(ctx, req, listProjectsArgs{
			Query: args.Query,
		})

	case "blindspots", "untested":
		return s.detectBlindspots(ctx, req, blindspotArgs{
			Kind:    args.Kind,
			pageArg: pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "plan", "change_plan":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		if strings.TrimSpace(name) == "" {
			return frontdoorNeeds(action, "name must not be empty", "Pass name: the symbol you plan to change")
		}
		return s.planChange(ctx, req, planArgs{
			Symbol:                  name,
			Path:                    args.Path,
			lineArg:                 lineArg{Line: args.Line},
			contextMinConfidenceArg: contextMinConfidenceArg{MinConfidence: args.MinConfidence},
			hubDegreeLimitArg:       hubDegreeLimitArg{HubDegreeLimit: args.HubDegreeLimit},
			pageArg:                 pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "rename":
		newName := args.NewName
		if newName == "" {
			newName = args.Query
		}
		return s.planRename(ctx, req, renameArgs{
			Name:             args.Name,
			NewName:          newName,
			PlanToken:        args.PlanToken,
			Path:             args.Path,
			lineArg:          lineArg{Line: args.Line},
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
			pageArg:          pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "config", "config_key":
		status := args.Status
		if status == "" {
			status = args.Kind
		}
		return s.getConfigKey(ctx, req, configKeyArgs{
			Key:     args.Name,
			Query:   args.Query,
			Status:  status,
			pageArg: pageArg{Limit: args.Limit, Offset: args.Offset, Cursor: args.Cursor},
		})

	case "patch", "dryrun":
		content := args.Content
		if content == "" {
			content = args.Diff
		}
		return s.analyzePatch(ctx, req, patchAnalysisArgs{
			Path:    args.Path,
			Content: content,
		})

	case "paths", "find_paths", "trace", "find_paths_matching":
		from := args.Name
		to := args.Query
		if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
			return frontdoorNeeds(action, "name and query must both be non-empty",
				"Pass name (the symbol the path starts from) and query (the symbol it ends at)")
		}
		depth := args.MaxDepth
		if depth <= 0 && args.Limit > 0 {
			depth = args.Limit
		}
		var kinds []string
		if args.Kind != "" {
			kinds = []string{args.Kind}
		}
		return s.traceCallPath(ctx, req, pathArgs{
			From:             from,
			To:               to,
			FromPath:         args.Path,
			FromLine:         args.Line,
			MaxDepth:         depth,
			Via:              args.Via,
			Exclude:          args.Exclude,
			Kinds:            kinds,
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
		})

	case "flow_verdict":
		from := args.Name
		to := args.Query
		if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
			return frontdoorNeeds(action, "name and query must both be non-empty",
				"Pass name (the symbol the flow starts from) and query (the symbol it ends at)")
		}
		depth := args.MaxDepth
		if depth <= 0 && args.Limit > 0 {
			depth = args.Limit
		}
		var kinds []string
		if args.Kind != "" {
			kinds = []string{args.Kind}
		}
		return s.traceCallPath(ctx, req, pathArgs{
			From:             from,
			To:               to,
			FromPath:         args.Path,
			FromLine:         args.Line,
			MaxDepth:         depth,
			Via:              args.Via,
			Exclude:          args.Exclude,
			Kinds:            kinds,
			minConfidenceArg: minConfidenceArg{MinConfidence: args.MinConfidence},
			verdict:          true,
		})

	case "traceback", "explain_traceback", "rank_root_causes":
		trace := args.Content
		if strings.TrimSpace(trace) == "" {
			trace = args.Query
		}
		if strings.TrimSpace(trace) == "" {
			return frontdoorNeeds(action, "content must not be empty", "Pass content: the stack trace as the runtime printed it")
		}
		return s.runStackTrace(ctx, req, stacktraceArgs{Trace: trace, ranked: true})

	case "pattern", "structural_search":
		within := args.Within
		if within == "" {
			within = args.Path
		}
		return s.patternAction(ctx, req, patternArgs{
			Snippet:   args.Query,
			Lang:      args.Lang,
			Within:    within,
			Limit:     args.Limit,
			Rewrite:   args.Content,
			PlanToken: args.PlanToken,
		})

	case "index":
		return s.indexAction(ctx, req, args)

	case "status":
		return s.statusAction(ctx, req, args)

	case "batch":
		return s.runBatch(ctx, req, args)

	case "mentions", "find_mentions", "doc_mentions":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.findMentions(ctx, req, findMentionsArgs{
			Name:  name,
			Path:  args.Path,
			Line:  args.Line,
			Limit: args.Limit,
		})

	case "flows":
		within := args.Within
		if within == "" {
			within = args.Path
		}
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.flowsAction(ctx, req, flowsArgs{Name: name, Path: within, Depth: args.MaxDepth, Limit: args.Limit})

	case "gates":
		return s.gatesAction(ctx, req, pdgArgs{Path: args.Path, Line: args.Line, Limit: args.Limit})

	case "flows_to", "flows-to":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.flowsToAction(ctx, req, pdgArgs{Path: args.Path, Line: args.Line, Name: name, Limit: args.Limit})

	case "shape_check", "shape-check", "api_impact", "api-impact":
		route := args.Name
		if route == "" {
			route = args.Query
		}
		a := apiShapeArgs{Route: route, Limit: args.Limit}
		if strings.HasPrefix(action, "shape") {
			return s.shapeCheckAction(ctx, req, a)
		}
		return s.apiImpactAction(ctx, req, a)

	case "memory_search":
		within := args.Within
		if within == "" {
			within = args.Path
		}
		return s.memorySearch(ctx, req, memoryArgs{ID: args.Name, Query: args.Query, Within: within, Type: args.Kind, Limit: args.Limit})

	case "history", "symbol_history", "git_history":
		name := args.Name
		if name == "" {
			name = args.Query
		}
		return s.symbolHistoryAnswer(ctx, req, symbolHistoryArgs{Name: name, Path: args.Path, Line: args.Line, Limit: args.Limit})

	case "describe":
		return s.describeFrontdoorAction(ctx, req, args.Name)

	default:
		if editActionName(action) != "" {
			return failWith("unsupported",
				"'"+action+"' writes to the repository, so it is not a front-door action. The graphlume_edit tool "+
					"has it and is listed only when the server runs with --allow-edits (or allow_edits: true in user config).",
				"action %q is not routed by the read-only front door", action)
		}
		// The front door routes a chosen subset of the tools; the rest are
		// left out to keep its schema small. An action naming one of them is
		// told which profile has the tool, not that no such thing exists.
		if p := profileWithTool(action); p != "" {
			return failWith("unsupported",
				fmt.Sprintf("'%s' is a tool of the '%s' profile, which the front door does not route. "+
					"Serve with --profile %s (or mcp.profile: %s) to call it. Front-door actions: %s.",
					action, p, p, p, frontdoorActionList()),
				"action %q is not routed by the front door", action)
		}
		return failWith("invalid_argument",
			fmt.Sprintf("Unknown action %q. Supported actions: %s.", action, frontdoorActionList()),
			"unknown action: %s", action)
	}
}

// profileWithTool names the smallest profile that exposes the tool name, or
// "" when no profile does.
func profileWithTool(name string) config.MCPProfile {
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPStandard, config.MCPFull} {
		if slices.Contains(ToolsOf(p), name) {
			return p
		}
	}
	return ""
}

// mergeParams overlays any action-specific keys supplied in args.Params onto
// args without overwriting top-level fields already set by the caller.
func mergeParams(args *frontdoorArgs) error {
	if len(args.Params) == 0 {
		return nil
	}
	raw, err := json.Marshal(args.Params)
	if err != nil {
		return fmt.Errorf("encode params: %w", err)
	}
	var overlay frontdoorArgs
	if err := json.Unmarshal(raw, &overlay); err != nil {
		return fmt.Errorf("decode params: %w", err)
	}
	if args.Query == "" {
		args.Query = overlay.Query
	}
	if args.Name == "" {
		args.Name = overlay.Name
	}
	if args.NewName == "" {
		args.NewName = overlay.NewName
	}
	if args.PlanToken == "" {
		args.PlanToken = overlay.PlanToken
	}
	if args.Path == "" {
		args.Path = overlay.Path
	}
	if args.Line == 0 {
		args.Line = overlay.Line
	}
	if args.Diff == "" {
		args.Diff = overlay.Diff
	}
	if args.Content == "" {
		args.Content = overlay.Content
	}
	if args.Within == "" {
		args.Within = overlay.Within
	}
	if !args.ExcludeTests {
		args.ExcludeTests = overlay.ExcludeTests
	}
	if args.Lang == "" {
		args.Lang = overlay.Lang
	}
	if args.Kind == "" {
		args.Kind = overlay.Kind
	}
	if args.Match == "" {
		args.Match = overlay.Match
	}
	if args.Status == "" {
		args.Status = overlay.Status
	}
	if args.MinConfidence == "" {
		args.MinConfidence = overlay.MinConfidence
	}
	if args.Limit == 0 {
		args.Limit = overlay.Limit
	}
	if args.Offset == 0 {
		args.Offset = overlay.Offset
	}
	if args.Cursor == "" {
		args.Cursor = overlay.Cursor
	}
	if args.MaxTokens == 0 {
		args.MaxTokens = overlay.MaxTokens
	}
	if args.HubDegreeLimit == 0 {
		args.HubDegreeLimit = overlay.HubDegreeLimit
	}
	if !args.DryRun {
		args.DryRun = overlay.DryRun
	}
	if args.Via == "" {
		args.Via = overlay.Via
	}
	if len(args.Exclude) == 0 {
		args.Exclude = overlay.Exclude
	}
	if args.MaxDepth == 0 {
		args.MaxDepth = overlay.MaxDepth
	}
	if !args.Fresh {
		args.Fresh = overlay.Fresh
	}
	if len(args.Expand) == 0 {
		args.Expand = overlay.Expand
	}
	if !args.Async {
		args.Async = overlay.Async
	}
	if args.Job == "" {
		args.Job = overlay.Job
	}
	if args.SandboxID == "" {
		args.SandboxID = overlay.SandboxID
	}
	if len(args.Files) == 0 {
		args.Files = overlay.Files
	}
	if len(args.Symbols) == 0 {
		args.Symbols = overlay.Symbols
	}
	if len(args.Items) == 0 {
		args.Items = overlay.Items
	}
	if args.At == "" {
		args.At = overlay.At
	}
	if args.Budget == 0 {
		args.Budget = overlay.Budget
	}
	if args.View == "" {
		args.View = overlay.View
	}
	if len(args.Fields) == 0 {
		args.Fields = overlay.Fields
	}
	if args.IfNoneMatch == "" {
		args.IfNoneMatch = overlay.IfNoneMatch
	}
	return nil
}

func (s *Server) describeFrontdoorAction(ctx context.Context, req *sdk.CallToolRequest, target string) (*sdk.CallToolResult, *Response, error) {
	target = strings.ToLower(strings.TrimSpace(target))
	descs := toolDescriptions()
	if target == "" {
		items := make([]Item, 0, len(frontdoorActions))
		for _, a := range frontdoorActions {
			items = append(items, Item{
				Kind: "action",
				Name: a,
				Why:  s.describedFor(descs[a]),
			})
		}
		return s.reply(ctx, req, &Response{
			Summary: fmt.Sprintf("%d front-door action(s) available; pass name=<action> to inspect one.", len(items)),
			Items:   items,
		})
	}
	var exArgs map[string]any
	found := slices.Contains(frontdoorActions, target)
	for _, ex := range frontdoorExamples {
		if ex.Action == target {
			exArgs = ex.Args
			found = true
			break
		}
	}
	if !found {
		return failWith("invalid_argument",
			fmt.Sprintf("Unknown action %q. Supported actions: %s.", target, frontdoorActionList()),
			"unknown action: %s", target)
	}
	exJSON, _ := json.Marshal(exArgs)
	return s.reply(ctx, req, &Response{
		Summary: fmt.Sprintf("Action %q: %s", target, s.describedFor(descs[target])),
		Items: []Item{{
			Kind:    "action",
			Name:    target,
			Why:     fmt.Sprintf("example args: %s", string(exJSON)),
			Excerpt: s.describedFor(descs[target]),
		}},
		wholeExcerpt: true,
	})
}

func diffFilePaths(diff string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		p = strings.TrimPrefix(p, "a/")
		p = strings.TrimPrefix(p, "b/")
		p = strings.TrimPrefix(p, "./")
		if p == "" || p == "/dev/null" || p == "dev/null" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, line := range strings.Split(diff, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "+++ "):
			add(strings.TrimPrefix(line, "+++ "))
		case strings.HasPrefix(line, "--- "):
			add(strings.TrimPrefix(line, "--- "))
		}
	}
	return out
}

type editArgs struct {
	Action  string          `json:"action" jsonschema:"'replace_body', 'insert_after', 'safe_delete', 'edit_symbol', 'batch_edit', 'annotate', 'note' or 'lock'."`
	Name    string          `json:"name,omitempty" jsonschema:"The symbol to edit."`
	Query   string          `json:"query,omitempty" jsonschema:"Alias of name."`
	Path    string          `json:"path,omitempty" jsonschema:"File path to disambiguate the symbol."`
	Line    int             `json:"line,omitempty" jsonschema:"1-based line number for precise symbol selection."`
	Content string          `json:"content,omitempty" jsonschema:"The new body for 'replace_body', or the code to insert for 'insert_after'."`
	Edits   []batchEditItem `json:"edits,omitempty" jsonschema:"For 'batch_edit': the symbols to change, each {name, path, line, content}. Applied together or not at all."`
	Hash    string          `json:"symbol_hash,omitempty" jsonschema:"symbol_hash from read_symbol: refuse the edit if the symbol changed since."`
	DryRun  bool            `json:"dry_run,omitempty" jsonschema:"If true, returns the diff without modifying files on disk."`
	Kind    string          `json:"kind,omitempty" jsonschema:"'annotate': 'summary' (default) or 'remark'. 'note': 'confirm' re-confirms the symbol's notes against its code now; 'list' shows the notes in path with their state (current, stale, orphaned, unverified). 'lock': 'release' or 'list'."`
	Type    string          `json:"type,omitempty" jsonschema:"'note': what it records: note (default), gotcha, decision, bugfix or pattern."`
	Tags    []string        `json:"tags,omitempty" jsonschema:"'note': up to 8 single words to find it by."`
	Model   string          `json:"model,omitempty" jsonschema:"'annotate': the name of the model that wrote the content."`
	LockID  string          `json:"lock_id,omitempty" jsonschema:"'lock': the id it answered with, to extend, add to or release that lock."`
}

// editActionName returns the primary name of a write action, or "".
func editActionName(action string) string {
	switch action {
	case "replace_body", "replace_symbol_body":
		return "replace_body"
	case "insert_after", "insert_after_symbol":
		return "insert_after"
	case "safe_delete", "safe_delete_symbol":
		return "safe_delete"
	case "edit_symbol":
		return "edit_symbol"
	case "batch_edit":
		return "batch_edit"
	case "annotate":
		return "annotate"
	case "note":
		return "note"
	case "lock":
		return "lock"
	}
	return ""
}

// graphlumeEdit routes the write actions. dry_run passes through as the
// caller gave it: the tool an action delegates to refuses a write when edits
// are off, and that refusal must reach the caller.
func (s *Server) graphlumeEdit(ctx context.Context, req *sdk.CallToolRequest, args editArgs) (*sdk.CallToolResult, *Response, error) {
	action := strings.ToLower(strings.TrimSpace(args.Action))
	name := args.Name
	if name == "" {
		name = args.Query
	}
	switch editActionName(action) {
	case "replace_body":
		if strings.TrimSpace(name) != "" && strings.TrimSpace(args.Content) == "" {
			return frontdoorNeeds(action, "content must not be empty", "Pass content: the symbol's new body")
		}
		return s.replaceSymbolBody(ctx, req, replaceSymbolBodyArgs{Name: name, Path: args.Path, Line: args.Line, NewBody: args.Content, DryRun: args.DryRun, symbolHash: args.Hash})
	case "insert_after":
		if strings.TrimSpace(name) != "" && strings.TrimSpace(args.Content) == "" {
			return frontdoorNeeds(action, "content must not be empty", "Pass content: the code to insert")
		}
		return s.insertAfterSymbol(ctx, req, insertAfterSymbolArgs{Name: name, Path: args.Path, Line: args.Line, Code: args.Content, DryRun: args.DryRun, symbolHash: args.Hash})
	case "safe_delete":
		return s.safeDeleteSymbol(ctx, req, safeDeleteSymbolArgs{Name: name, Path: args.Path, Line: args.Line, DryRun: args.DryRun, symbolHash: args.Hash})
	case "edit_symbol":
		return s.editSymbol(ctx, req, batchEditItem{Name: name, Path: args.Path, Line: args.Line, Content: args.Content, Hash: args.Hash}, args.DryRun)
	case "batch_edit":
		return s.batchEdit(ctx, req, args.Edits, args.DryRun)
	case "annotate":
		return s.annotateSymbol(ctx, req, annotateArgs{Name: name, Path: args.Path, Line: args.Line, Text: args.Content, Kind: args.Kind, Model: args.Model})
	case "note":
		return s.noteSymbol(ctx, req, noteArgs{Name: name, Path: args.Path, Line: args.Line, Text: args.Content, Kind: args.Kind, Type: args.Type, Tags: args.Tags})
	case "lock":
		return s.lockCode(ctx, req, lockArgs{Path: args.Path, Name: name, Note: args.Content, Kind: args.Kind, LockID: args.LockID})
	}
	return failWith("invalid_argument", "Pass action: 'replace_body', 'insert_after', 'safe_delete', 'edit_symbol', 'batch_edit', 'annotate', 'note' or 'lock'.", "unknown action: %s", action)
}
