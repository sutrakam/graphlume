package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/security"
)

// Answering for another checkout from one server.
//
// A server built with Deps.RootRouter takes an optional `root` argument on
// every tool: the path of a registered repository, or of one of its linked
// worktrees (`git worktree add`). A call that names one is answered from that
// checkout's own index, so an agent working in a worktree sees the edits made
// there without a server of its own. The runtimes are kept in a
// multirepo.Pool, which closes the least recently used once their estimated
// size passes its budget. A call without `root`, or naming the server's own
// checkout, is answered here as before.
//
// A server answers `root` only for its own project unless the operator opted
// in (RootRouter.AllowAny: serve --allow-any-root, or serve.allow_any_root
// in user config). Its project is its root, any directory inside it (a
// workspace member checked out there), a linked worktree of the same git
// repository, and the folders its client opened. Paths compare by file
// identity once symlinks are resolved, so a symlink, a `..` or another
// spelling of a path (the case of a letter on macOS and Windows) reaches only
// the directory it names. An agent's arguments derive from what it read, so
// without the opt-in a server started for one repository never answers from
// another one's index.

// rootArg is the optional argument that names the checkout to answer for.
const rootArg = "root"

// ErrRootNotRegistered reports a `root` that is neither a registered
// repository nor a linked worktree of one.
var ErrRootNotRegistered = errors.New("not a registered repository or a linked worktree of one")

// ErrRootNotIndexed marks the pool's error for a checkout that has no index:
// the call is answered with how to build one, not as a failure.
var ErrRootNotIndexed = errors.New("that checkout has no index")

// AllowAnyRootFlag and AllowAnyRootKey are the opt-in that lets `root` name
// any registered repository: the serve flag and the user-config key.
const (
	AllowAnyRootFlag = "--allow-any-root"
	AllowAnyRootKey  = "serve.allow_any_root"
)

// RootCaller answers one tool call; the runtime a RootRouter's pool builds
// holds one (an *Invoker does).
type RootCaller interface {
	Call(ctx context.Context, tool string, args json.RawMessage) (CallResult, error)
}

// RootRouter routes the `root` argument.
type RootRouter struct {
	// Self is the root of the checkout this server answers for.
	Self string
	// Registered lists the registered repositories' roots, read on each
	// routed call so a repository registered after the server started is
	// reachable.
	Registered func() []string
	// Pool holds the runtimes of the other checkouts, keyed by their
	// canonical root (ResolveRoot); each runtime's Value is a RootCaller.
	Pool *multirepo.Pool
	// AllowAny lets `root` name any registered repository or linked worktree
	// of one. Off, a root outside this server's project (ConfineRoot) is
	// refused before the registry is read. Set by serve --allow-any-root or
	// serve.allow_any_root in user config.
	AllowAny bool
}

// argDescription is the `root` argument's description in tools/list.
func (r *RootRouter) argDescription() string {
	if r != nil && r.AllowAny {
		return rootArgDescription
	}
	return rootArgConfinedDescription
}

// ConfineRoot reports whether root lies within the project rooted at self:
// self itself, a directory inside it, or a linked worktree of the same git
// repository; or inside one of extra (folders the client opened). root is
// resolved first (multirepo.CanonicalPath: absolute, `..` cleaned, symlinks
// followed), and directories compare by file identity, so the case of a
// letter on a case-insensitive file system does not matter and a name that
// only starts with self's does not count. root need not exist.
func ConfineRoot(self string, extra []string, root string) bool {
	if self == "" || strings.TrimSpace(root) == "" {
		return false
	}
	want := multirepo.CanonicalPath(root)
	for _, base := range append([]string{self}, extra...) {
		if base != "" && inside(multirepo.CanonicalPath(base), want) {
			return true
		}
	}
	return sameDir(repoGitDir(self), repoGitDir(want))
}

// inside reports whether dir is base or under it: dir or one of its
// ancestors is the same directory as base. dir is canonical, so its lexical
// ancestors are its real ones.
func inside(base, dir string) bool {
	bfi, err := os.Stat(base)
	if err != nil {
		return false
	}
	for d := dir; ; {
		if d == base {
			return true
		}
		if dfi, err := os.Stat(d); err == nil && os.SameFile(bfi, dfi) {
			return true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}

// sameDir reports whether a and b, both non-empty, are one directory.
func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	afi, aerr := os.Stat(a)
	bfi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(afi, bfi)
}

// repoGitDir is the canonical git directory of the repository dir is a
// checkout of: its own .git directory, or for a linked worktree the
// repository's. "" when dir is neither.
func repoGitDir(dir string) string {
	if dir == "" {
		return ""
	}
	if common := linkedWorktreeGitDir(dir); common != "" {
		return common
	}
	gd := filepath.Join(dir, ".git")
	if fi, err := os.Stat(gd); err == nil && fi.IsDir() {
		return multirepo.CanonicalPath(gd)
	}
	return ""
}

// ResolveRoot maps root to the checkout it names: a registered repository,
// or a linked worktree of one, by its canonical path. Anything else is
// ErrRootNotRegistered.
func ResolveRoot(registered []string, root string) (string, error) {
	want := multirepo.CanonicalPath(root)
	for _, r := range registered {
		if c := multirepo.CanonicalPath(r); sameDir(c, want) {
			// The registered spelling, so one checkout is one pool entry
			// however a call spells it.
			return c, nil
		}
	}
	if common := linkedWorktreeGitDir(want); common != "" {
		for _, r := range registered {
			if sameDir(multirepo.CanonicalPath(filepath.Join(r, ".git")), common) {
				return want, nil
			}
		}
	}
	return "", fmt.Errorf("%s: %w", root, ErrRootNotRegistered)
}

// maxGitPointerBytes bounds the read of a worktree's .git file and of its
// record's gitdir file; both hold one path.
const maxGitPointerBytes = 4096

// linkedWorktreeGitDir is the canonical git directory of the repository dir
// is a linked worktree of, or "" when it is not one. git records a linked
// worktree twice: the checkout's .git file names its record under the
// repository's .git/worktrees, and the record's gitdir file names the
// checkout's .git back. Both must agree, so a checkout cannot claim another
// repository by writing a .git file alone.
func linkedWorktreeGitDir(dir string) string {
	raw, err := security.ReadRegularFile(filepath.Join(dir, ".git"), maxGitPointerBytes)
	if err != nil {
		return ""
	}
	line, ok := strings.CutPrefix(string(bytes.TrimSpace(raw)), "gitdir:")
	if !ok {
		return ""
	}
	record := strings.TrimSpace(line)
	if !filepath.IsAbs(record) {
		record = filepath.Join(dir, record)
	}
	record = multirepo.CanonicalPath(record)
	if filepath.Base(filepath.Dir(record)) != "worktrees" {
		return ""
	}
	back, err := security.ReadRegularFile(filepath.Join(record, "gitdir"), maxGitPointerBytes)
	if err != nil {
		return ""
	}
	if multirepo.CanonicalPath(strings.TrimSpace(string(back))) != multirepo.CanonicalPath(filepath.Join(dir, ".git")) {
		return ""
	}
	return filepath.Dir(filepath.Dir(record))
}

// rootMiddleware answers a call that names another checkout with that
// checkout's runtime. It sits outside the argument checks, so `root` never
// reaches a tool's schema.
func (s *Server) rootMiddleware(next sdk.MethodHandler) sdk.MethodHandler {
	r := s.deps.RootRouter
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		call, ok := req.(*sdk.CallToolRequest)
		if method != methodCallTool || !ok || call.Params == nil {
			return next(ctx, method, req)
		}
		want := stringArg(call.Params.Arguments, rootArg)
		if want == "" {
			return next(ctx, method, req)
		}
		call.Params.Arguments = withoutArg(call.Params.Arguments, rootArg)
		if !r.AllowAny && !ConfineRoot(r.Self, s.clientRootPaths(), want) {
			return s.rootOutsideProject(ctx, call, want)
		}
		var registered []string
		if r.Registered != nil {
			registered = r.Registered()
		}
		target, err := ResolveRoot(append([]string{r.Self}, registered...), want)
		if err != nil {
			return s.rootGuide(ctx, call, "unknown_root",
				fmt.Sprintf("UNKNOWN — %s is not a registered repository or a linked worktree of one, so this server has nothing to answer from for it.", want),
				"Register a repository with 'graphlume init' in it; its linked worktrees are then reachable too.",
				"Omit root to ask the repository this server answers for.")
		}
		if sameDir(target, multirepo.CanonicalPath(r.Self)) {
			return next(ctx, method, req)
		}
		start := s.now()
		rt, release, err := r.Pool.Acquire(ctx, target)
		if errors.Is(err, ErrRootNotIndexed) {
			// A state to fix, not a failure: see errNotIndexed.
			return s.rootGuide(ctx, call, "absent",
				fmt.Sprintf("UNKNOWN — %s has no index yet, and there was none of this repository to start it from, so there is nothing to answer from.", target),
				"Run 'graphlume init --index' in that directory, then ask again. This is not a tool failure.",
				"Until then, search the files there: without root the answer is about another checkout's code.")
		}
		if err != nil {
			res, _, ferr := failFrom(err, "%s could not be opened to answer %s: %v", target, call.Params.Name, err)
			s.recordRouted(call, target, start, res)
			return res, ferr
		}
		defer release()
		caller, ok := rt.Value.(RootCaller)
		if !ok {
			return nil, fmt.Errorf("the runtime of %s cannot answer tool calls", target)
		}
		out, err := caller.Call(ctx, call.Params.Name, call.Params.Arguments)
		if err != nil {
			res, _, ferr := failFrom(err, "%s could not answer %s: %v", target, call.Params.Name, err)
			s.recordRouted(call, target, start, res)
			return res, ferr
		}
		res := routedResult(out)
		s.recordRouted(call, target, start, res)
		return res, nil
	}
}

// rootGuide answers a `root` the router will not route as guidance, not a
// tool failure.
func (s *Server) rootGuide(ctx context.Context, call *sdk.CallToolRequest, status, summary string, notes ...string) (sdk.Result, error) {
	res, body, err := s.guide(ctx, call, 0, status, summary, notes...)
	// This answer bypasses the tool's typed handler, which is what fills
	// structuredContent; without it a non-error result breaks the
	// outputSchema every tool advertises.
	if res != nil && body != nil && res.StructuredContent == nil && !s.textOnly() {
		if raw, err := json.Marshal(body); err == nil {
			res.StructuredContent = json.RawMessage(raw)
		}
	}
	return res, err
}

// rootOutsideProject refuses a `root` outside this server's project. Over
// stdio the caller is this machine's user and is told the allowed roots by
// path; over HTTP they are described, so a token holder does not learn where
// the server keeps its checkout.
func (s *Server) rootOutsideProject(ctx context.Context, call *sdk.CallToolRequest, want string) (sdk.Result, error) {
	allowed := "this server's own repository"
	if s.deps.SessionMode == SessionModeStdio {
		allowed = s.deps.RootRouter.Self
		if folders := s.clientRootPaths(); len(folders) > 0 {
			allowed += ", " + strings.Join(folders, ", ")
		}
	}
	return s.rootGuide(ctx, call, "root_outside_project",
		fmt.Sprintf("UNKNOWN — %s is outside the project this server answers for, so it was not opened.", want),
		"Allowed roots: "+allowed+", any directory inside them, and linked worktrees of the same repository.",
		"To let root name any registered repository, start the server with 'graphlume serve "+AllowAnyRootFlag+"' or set "+AllowAnyRootKey+": true in your user config.",
		"Omit root to ask the repository this server answers for.")
}

// clientRootPaths are the folders the client opened, when the server follows
// its roots.
func (s *Server) clientRootPaths() []string {
	if s.deps.Roots == nil {
		return nil
	}
	var out []string
	for _, r := range s.deps.Roots() {
		if r.Path != "" {
			out = append(out, r.Path)
		}
	}
	return out
}

// stringArg is a call's string argument name, trimmed; empty when absent.
func stringArg(args json.RawMessage, name string) string {
	var m map[string]json.RawMessage
	if len(args) == 0 || json.Unmarshal(args, &m) != nil {
		return ""
	}
	var v string
	if json.Unmarshal(m[name], &v) != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// addRootArg adds the optional `root` argument to t's input schema, derived
// as the SDK would derive it when t has none yet. A hand-written schema is
// left alone, as addProjectArg leaves it.
func addRootArg[In any](t *sdk.Tool, description string) {
	if t.InputSchema == nil {
		rt := reflect.TypeFor[In]()
		if rt.Kind() == reflect.Pointer {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct {
			return
		}
		schema, err := jsonschema.ForType(rt, &jsonschema.ForOptions{})
		if err != nil || schema == nil {
			return
		}
		t.InputSchema = schema
	}
	schema, ok := t.InputSchema.(*jsonschema.Schema)
	if !ok || schema == nil || schema.Type != "object" {
		return
	}
	if _, has := schema.Properties[rootArg]; has {
		return
	}
	if schema.Properties == nil {
		schema.Properties = map[string]*jsonschema.Schema{}
	}
	schema.Properties[rootArg] = &jsonschema.Schema{
		Type:        "string",
		Description: description,
	}
}
