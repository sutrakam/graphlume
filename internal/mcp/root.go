package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// rootArg is the optional argument that names the checkout to answer for.
const rootArg = "root"

// ErrRootNotRegistered reports a `root` that is neither a registered
// repository nor a linked worktree of one.
var ErrRootNotRegistered = errors.New("not a registered repository or a linked worktree of one")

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
}

// ResolveRoot maps root to the checkout it names: a registered repository,
// or a linked worktree of one, by its canonical path. Anything else is
// ErrRootNotRegistered.
func ResolveRoot(registered []string, root string) (string, error) {
	want := multirepo.CanonicalPath(root)
	for _, r := range registered {
		if multirepo.CanonicalPath(r) == want {
			return want, nil
		}
	}
	if common := linkedWorktreeGitDir(want); common != "" {
		for _, r := range registered {
			if multirepo.CanonicalPath(filepath.Join(r, ".git")) == common {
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
		var registered []string
		if r.Registered != nil {
			registered = r.Registered()
		}
		target, err := ResolveRoot(append([]string{r.Self}, registered...), want)
		if err != nil {
			res, body, gerr := s.guide(ctx, call, 0, "unknown_root",
				fmt.Sprintf("UNKNOWN — %s is not a registered repository or a linked worktree of one, so this server has nothing to answer from for it.", want),
				"Register a repository with 'graphlume init' in it; its linked worktrees are then reachable too.",
				"Omit root to ask the repository this server answers for.")
			// This answer bypasses the tool's typed handler, which is what
			// fills structuredContent; without it a non-error result breaks
			// the outputSchema every tool advertises.
			if res != nil && body != nil && res.StructuredContent == nil && !s.textOnly() {
				if raw, err := json.Marshal(body); err == nil {
					res.StructuredContent = json.RawMessage(raw)
				}
			}
			return res, gerr
		}
		if target == multirepo.CanonicalPath(r.Self) {
			return next(ctx, method, req)
		}
		start := s.now()
		rt, release, err := r.Pool.Acquire(ctx, target)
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
func addRootArg[In any](t *sdk.Tool) {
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
		Description: rootArgDescription,
	}
}
