package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type searchGraphArgs struct {
	Query string `json:"query" jsonschema:"A read-only SQL query (SELECT or WITH) against the committed-run views: symbols_v, files_v, committed_edges_v (edges with kind, confidence, source and evidence_file by name), references_v, file_edges_v (edges summed per src_file_id, dst_file_id, kind, confidence; count n), file_symbols_v (definitions per file_id; count n). The bare tables also hold a run still being written; http_routes and data_access (routes and database access) have no view and are read as bare tables."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum rows to return (default: 50, maximum: 200)."`
}

// graphErrorHint names the tables and columns a graph query can use, so an agent
// that misspelled one corrects it without another round trip to find the schema.
const graphErrorHint = "Correct the query using the text under SOURCE EVIDENCE, then call graph again. " +
	"Tables and columns: symbols(id, file_id, kind, name, fqn, start_line, end_line, exported, confidence, source); " +
	"edges_v(src_id, dst_id, kind, confidence, source, evidence_file, evidence_line); " +
	"files(id, path, language, parse_status); file_edges(src_file_id, dst_file_id, kind, confidence, n); " +
	"file_symbols(file_id, n); symbol_references(file_id, name, kind, receiver, start_line, resolved_symbol_id, resolution); table_accesses(file_id, table_name, access, verb, src_symbol_id); client_calls(file_id, method, path, client, src_symbol_id, start_line)."

func (s *Server) registerSearchGraph(allowed map[string]bool) {
	if allowed != nil && !allowed["graph"] {
		return
	}
	descs := toolDescriptions()
	addTool(s, allowed, &sdk.Tool{
		Name:        "graph",
		Description: descs["graph"],
	}, s.searchGraph)
}

func (s *Server) searchGraph(ctx context.Context, req *sdk.CallToolRequest, args searchGraphArgs) (*sdk.CallToolResult, *Response, error) {
	if s.deps.Registry == nil {
		return failWith("unsupported", "No index database available. Run 'graphlume index' first.", "registry is nil")
	}

	q := strings.TrimSpace(args.Query)
	if q == "" {
		return failWith("invalid_argument", "query is required", "empty query")
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 50
	}

	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	res, err := s.deps.Registry.QueryGraph(ctx, q, limit)
	if err != nil {
		return failEcho("invalid_argument", graphErrorHint,
			"Query rejected or failed"+errEvidenceTail, err.Error())
	}

	// The rows are the index's record of the repository, and text columns such
	// as a symbol's doc and signature hold what the repository wrote, so the
	// table is the excerpt of one item and renders under SOURCE EVIDENCE.
	// reply bounds it to the answer's size limit, removes credentials and adds
	// provenance and the index notes, as for every other tool.
	var b strings.Builder
	fmt.Fprintf(&b, "Query returned %d row(s)", res.TotalRows)
	if res.Truncated {
		fmt.Fprintf(&b, " (capped at limit %d)", limit)
	}
	b.WriteString(":\n\n")
	b.WriteString("| ")
	b.WriteString(strings.Join(res.Columns, " | "))
	b.WriteString(" |\n|")
	for range res.Columns {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, row := range res.Rows {
		cells := make([]string, len(row))
		for i, val := range row {
			if val == nil {
				cells[i] = "NULL"
			} else {
				cells[i] = fmt.Sprintf("%v", val)
			}
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}

	resp := &Response{
		Summary:       fmt.Sprintf("%d row(s) returned by query", res.TotalRows),
		IndexRevision: runID,
		IndexStatus:   status,
		Items:         []Item{{Kind: "query_rows", Excerpt: b.String()}},
		Columns:       res.Columns,
		Rows:          res.Rows,
		Notes:         []string{"Query executed against index database: " + q},
		Truncated:     res.Truncated,
		wholeExcerpt:  true,
	}
	if res.Truncated {
		resp.TruncatedReason = fmt.Sprintf("the query returned more than %d row(s); raise limit (at most 200) or narrow the query", limit)
	}
	resp.captureReads = captureReadsOfSQL(q)
	return s.reply(ctx, req, resp)
}
