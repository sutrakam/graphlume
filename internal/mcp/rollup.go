package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The rollup is the same structure tool asked for the children of one folder
// as a screen draws them: the folders and the files directly inside it, the
// heaviest few by definitions, and one "others" row that counts the rest. It
// exists so a level of a very wide directory is a bounded answer from the
// server and not a query the page writes.

const (
	// maxRollupTop bounds a request for more.
	maxRollupTop = 200
)

// rollupChild is one folder or file directly inside the folder asked about.
// Folders end in "/", as the index spells directories.
type rollupChild struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // "dir" or "file"
	Files   int64  `json:"files"`
	Symbols int64  `json:"symbols"`
}

// rollupOthers counts the children that did not make the top.
type rollupOthers struct {
	Children int   `json:"children"`
	Files    int64 `json:"files"`
	Symbols  int64 `json:"symbols"`
}

// rollupChildren groups the files under base by their first path segment below
// it, orders the groups by definitions then files then path, keeps the top n
// and folds the rest into others (nil when everything fits). total is the
// number of children before the cut.
func rollupChildren(files []registry.FolderFile, base string, n int) (top []rollupChild, others *rollupOthers, total int) {
	prefix := prefixOf(base)
	groups := map[string]*rollupChild{}
	for _, f := range files {
		rest, ok := strings.CutPrefix(f.Path, prefix)
		if !ok || rest == "" {
			continue
		}
		key, name, kind := f.Path, rest, "file"
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			name = rest[:i]
			key = prefix + name + "/"
			kind = "dir"
		}
		g := groups[key]
		if g == nil {
			g = &rollupChild{Path: key, Name: name, Kind: kind}
			groups[key] = g
		}
		g.Files++
		g.Symbols += f.Symbols
	}
	all := make([]rollupChild, 0, len(groups))
	for _, g := range groups {
		all = append(all, *g)
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Symbols != b.Symbols {
			return a.Symbols > b.Symbols
		}
		if a.Files != b.Files {
			return a.Files > b.Files
		}
		return a.Path < b.Path
	})
	total = len(all)
	if total <= n {
		return all, nil, total
	}
	o := &rollupOthers{Children: total - n}
	for _, c := range all[n:] {
		o.Files += c.Files
		o.Symbols += c.Symbols
	}
	return all[:n], o, total
}

// rollupAnswer is the structure answer when top is asked for. Only the
// children are filled; the relationships between them stay with the caller's
// own reads, so the cost is one walk over the file list kept for the run.
func (s *Server) rollupAnswer(ctx context.Context, files []registry.FolderFile, base string, top int, floor model.Confidence, runID int64, status string) (*sdk.CallToolResult, *folderReport, error) {
	top = min(top, maxRollupTop)
	children, others, total := rollupChildren(files, base, top)
	rep := &folderReport{
		Root:          rootOr(base),
		Folders:       []folderRow{},
		Edges:         []folderEdge{},
		Children:      children,
		Others:        others,
		TotalChildren: total,
		Truncated:     others != nil,
		MinConfidence: string(floor),
		IndexRevision: runID,
		IndexStatus:   status,
	}
	if children == nil {
		rep.Children = []rollupChild{}
	}
	if total == 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Nothing is indexed under %q. Absence here is not proof the folder is empty: generated, oversized and excluded files are not indexed.", rootOr(base)))
	}
	if others != nil {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Only the %d children with most definitions are listed; %d smaller ones (%d files, %d definitions) are counted in others.", top, others.Children, others.Files, others.Symbols))
	}
	rep.state = s.indexStateFor(ctx, runID)
	rep.Provenance = rep.state.prov
	rep.Notes = append(rep.Notes, rep.state.notes...)

	var body strings.Builder
	body.WriteString("| child | kind | files | definitions |\n|---|---|---|---|\n")
	for i, c := range children {
		if i == structureTextRows {
			fmt.Fprintf(&body, "(%d more in the structured answer)\n", len(children)-i)
			break
		}
		fmt.Fprintf(&body, "| %s | %s | %d | %d |\n", c.Path, c.Kind, c.Files, c.Symbols)
	}
	if others != nil {
		fmt.Fprintf(&body, "| others (%d) | | %d | %d |\n", others.Children, others.Files, others.Symbols)
	}
	summary := fmt.Sprintf("%d children of %s", total, rep.Root)
	return rep.state.result(summary, rep.IndexRevision, status, body.String()), rep, nil
}
