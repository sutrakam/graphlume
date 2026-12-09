package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// Serving every root a client opened.
//
// A client that opens several folders (a workspace of several repositories)
// names them all. The first indexed one answers a call that names no project,
// as before; any tool takes `project` (a root's path or its folder name) to
// ask another, and the estate tool's action 'roots' lists them. A root with no
// index is named in the answer along with the command that builds one.

// rootsView is how the tool server reads the roots the layer in front of it
// has learned. Nil is a server that lists none.
type rootsView struct {
	mu sync.Mutex
	fn func() []devmcp.RootInfo
}

func (v *rootsView) set(fn func() []devmcp.RootInfo) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.fn = fn
	v.mu.Unlock()
}

// depsFunc is the value for mcp.Deps.Roots: nil when there is no view.
func (v *rootsView) depsFunc() func() []devmcp.RootInfo {
	if v == nil {
		return nil
	}
	return func() []devmcp.RootInfo {
		v.mu.Lock()
		fn := v.fn
		v.mu.Unlock()
		if fn == nil {
			return nil
		}
		return fn()
	}
}

// liveRoot is the real server for a root other than the current one.
type liveRoot struct {
	inv  *devmcp.Invoker
	stop func()
	err  error
}

// setRoots remembers every usable folder the client opened.
func (p *pendingServer) setRoots(uris []string) {
	var dirs []string
	seen := map[string]bool{}
	for _, uri := range uris {
		dir := parseFileRootURI(uri)
		if dir == "" || refuseBroadRoot(dir) != nil || seen[dir] {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	p.mu.Lock()
	p.roots = dirs
	p.mu.Unlock()
}

// allRoots is the opened folders plus the one answering now.
func (p *pendingServer) allRoots() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := append([]string(nil), p.roots...)
	for _, r := range out {
		if r == p.root {
			return out
		}
	}
	if p.root != "" && refuseBroadRoot(p.root) == nil {
		out = append(out, p.root)
	}
	return out
}

// rootInfos is what the estate tool lists.
func (p *pendingServer) rootInfos() []devmcp.RootInfo {
	current, _ := p.location()
	var out []devmcp.RootInfo
	for _, r := range p.allRoots() {
		_, err := os.Stat(projectIndexPath(r))
		out = append(out, devmcp.RootInfo{Path: r, Name: filepath.Base(r), Indexed: err == nil, Current: r == current})
	}
	return out
}

// projectTarget reads the `project` argument of a call. It returns the root
// to answer for when that is not the current one, or an answer when the name
// matches no root or more than one. Both empty means the current root.
func (p *pendingServer) projectTarget(args json.RawMessage) (string, *sdk.CallToolResult) {
	if len(args) == 0 {
		return "", nil
	}
	var a struct {
		Project string `json:"project"`
	}
	if json.Unmarshal(args, &a) != nil || strings.TrimSpace(a.Project) == "" {
		return "", nil
	}
	want := strings.TrimSpace(a.Project)
	roots := p.allRoots()
	var hits []string
	for _, r := range roots {
		if samePath(r, want) {
			hits = []string{r}
			break
		}
		if filepath.Base(r) == want {
			hits = append(hits, r)
		}
	}
	switch len(hits) {
	case 1:
		if current, _ := p.location(); hits[0] == current {
			return "", nil
		}
		return hits[0], nil
	case 0:
		return "", p.projectAnswer("No open project is named "+want+".", p.rootLines(roots, "Open projects:"))
	default:
		return "", p.projectAnswer(want+" names more than one open project; pass the full path.", append([]string{"Candidates:"}, hits...))
	}
}

func samePath(a, b string) bool {
	if !filepath.IsAbs(b) {
		return false
	}
	ea, errA := filepath.EvalSymlinks(a)
	eb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return filepath.Clean(ea) == filepath.Clean(eb)
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func (p *pendingServer) rootLines(roots []string, head string) []string {
	notes := []string{head}
	sorted := append([]string(nil), roots...)
	sort.Strings(sorted)
	for _, r := range sorted {
		line := "  " + filepath.Base(r) + ": " + r
		if _, err := os.Stat(projectIndexPath(r)); err != nil {
			line += " (no index; run 'graphlume init --all')"
		}
		notes = append(notes, line)
	}
	return notes
}

// projectAnswer is an ordinary answer, not a tool failure: naming a project
// that is not open is a state the agent fixes by asking again.
func (p *pendingServer) projectAnswer(summary string, notes []string) *sdk.CallToolResult {
	text := summary + "\n\n" + strings.Join(notes, "\n") + "\n"
	structured, _ := json.Marshal(devmcp.Response{Summary: summary, IndexStatus: "absent", Notes: notes})
	return &sdk.CallToolResult{
		Content:           []sdk.Content{&sdk.TextContent{Text: text}},
		StructuredContent: json.RawMessage(structured),
	}
}

// routeTo answers a call for a root other than the current one, opening its
// server on first use.
func (p *pendingServer) routeTo(ctx context.Context, root string, call *sdk.CallToolRequest) *sdk.CallToolResult {
	if _, err := os.Stat(projectIndexPath(root)); err != nil {
		return p.projectAnswer(
			fmt.Sprintf("%s has no index, so no tool can answer for it.", filepath.Base(root)),
			[]string{
				"Root: " + root,
				"Run 'graphlume init --all' to index every project, or 'graphlume init' in this one (cd " + cdTarget(root) + ").",
				"GraphLume does not start indexing on its own.",
			})
	}
	lr := p.otherLive(root)
	if lr.inv == nil {
		return p.projectAnswer(fmt.Sprintf("The index of %s could not be opened: %v", filepath.Base(root), lr.err),
			[]string{"Root: " + root, "Run 'graphlume doctor' in it."})
	}
	res, err := lr.inv.Call(ctx, call.Params.Name, withoutProject(call.Params.Arguments))
	if err != nil {
		return p.projectAnswer(fmt.Sprintf("%s: %v", call.Params.Name, err), []string{"Root: " + root})
	}
	out := &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: res.Text}}, IsError: res.IsError}
	if len(res.Structured) > 0 {
		out.StructuredContent = res.Structured
	}
	return out
}

// otherLive opens (once) the server for a root that is not the current one.
func (p *pendingServer) otherLive(root string) *liveRoot {
	p.mu.Lock()
	defer p.mu.Unlock()
	if lr := p.others[root]; lr != nil && lr.inv != nil {
		return lr
	}
	lr := &liveRoot{}
	cfg, err := config.Load(root)
	if err != nil {
		lr.err = err
		return lr
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = filepath.Base(root)
	}
	g := p.g.cloneForBackground(0, false)
	g.background = false
	g.Project, g.cfg = root, cfg
	opts := p.opts
	opts.RootsView = nil
	srv, stop, err := openAgentServer(p.ctx, g, opts)
	if err != nil {
		lr.err = err
		return lr
	}
	inv, err := srv.NewInvoker(p.ctx, "stdio")
	if err != nil {
		stop()
		lr.err = err
		return lr
	}
	lr.inv, lr.stop = inv, stop
	if p.others == nil {
		p.others = map[string]*liveRoot{}
	}
	p.others[root] = lr
	return lr
}

// withoutProject drops `project`, which that server's schema does not have.
func withoutProject(args json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return args
	}
	delete(m, "project")
	out, err := json.Marshal(m)
	if err != nil {
		return args
	}
	return out
}
