package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// defaultListLimit is how many rows api, db and config return unless --limit
// says otherwise: the page the MCP endpoints and tables tools return. On a
// 2,795-endpoint repository the unbounded answer was 1.09 MB (audit C-4).
const defaultListLimit = 50

// listPage is where a list answer sits in the whole result, in the field
// names mcp.Page uses, so an agent reads CLI and MCP pages the same way.
type listPage struct {
	Offset     int  `json:"offset"`
	Limit      int  `json:"limit"`
	Total      int  `json:"total"`
	Returned   int  `json:"returned"`
	NextOffset int  `json:"next_offset,omitempty"`
	Truncated  bool `json:"truncated"`
}

// limitZeroMeansAll is the command annotation that lets --limit 0 past
// checkLimitFlags: on a paged list it asks for every row.
const limitZeroMeansAll = "graphlume/limit-zero-means-all"

func addListPageFlags(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[limitZeroMeansAll] = "true"
	cmd.Flags().IntP("limit", "n", defaultListLimit, "rows to return; 0 returns every row")
	cmd.Flags().Int("offset", 0, "rows to skip; the output names the next page's offset")
}

func listPageArgs(cmd *cobra.Command) (offset, limit int, err error) {
	offset, limit = mustInt(cmd, "offset"), mustInt(cmd, "limit")
	if offset < 0 || limit < 0 {
		return 0, 0, errors.New("--limit and --offset must not be negative")
	}
	return offset, limit, nil
}

// pageRows cuts rows[offset:offset+limit]; limit 0 means every row. The
// slice is never nil, so JSON says [] rather than null.
func pageRows[T any](rows []T, offset, limit int) ([]T, listPage) {
	total := len(rows)
	p := listPage{Offset: offset, Limit: limit, Total: total}
	start := min(offset, total)
	end := total
	if limit > 0 && start+limit < total {
		end = start + limit
	}
	out := append([]T{}, rows[start:end]...)
	p.Returned = len(out)
	if end < total {
		p.NextOffset, p.Truncated = end, true
	}
	return out, p
}

// writePageFooter says which rows a table showed. Silent for a complete
// first page, which is every small repository.
func writePageFooter(w io.Writer, p listPage, noun string) {
	switch {
	case p.Offset == 0 && !p.Truncated:
		return
	case p.Returned == 0:
		fmt.Fprintf(w, "No %s at offset %d; there are %d.\n", noun, p.Offset, p.Total)
		return
	}
	fmt.Fprintf(w, "Showing %s %d-%d of %d.", noun, p.Offset+1, p.Offset+p.Returned, p.Total)
	if p.Truncated {
		fmt.Fprintf(w, " Next page: --offset %d (--limit 0 for every row).", p.NextOffset)
	}
	fmt.Fprintln(w)
}
