package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/slice"
)

// ---------------------------------------------------------------- resources
//
// Two MCP resources: the deny list and the active policy rules. They are
// documents a client may read once and keep beside the conversation, not
// questions, so they are resources and not tools, and they cost no schema in
// the tool list any profile pays for on every request.
//
// A client without resource support reads the same documents through a tool:
// overview carries both in its structured result (rules), built by the same
// functions, and names them in its notes. overview is on every profile, and
// on compact it is the front door's action: overview.
//
// Conventions are not offered: the miner behind them was removed as unwired,
// and a resource with nothing real behind it would be a promise.

const (
	resourceDenyList = "graphlume://deny-list"
	resourcePolicy   = "graphlume://policy"
	// resourceStatus is the project overview: index state and freshness.
	resourceStatus = "graphlume://status"

	// The two templates read through the symbol and outline handlers, so a
	// resource answer is the tool's answer, framed the same way.
	resourceSymbolTemplate  = "graphlume://symbol/{name}"
	resourceOutlineTemplate = "graphlume://outline/{+path}"
	resourceSymbolPrefix    = "graphlume://symbol/"
	resourceOutlinePrefix   = "graphlume://outline/"

	// policyResourceTTLMs is how long a client may keep the policy document.
	// The policy: block is read when the server starts and does not change
	// while it runs; a restart is what a change to .graphlume.yml needs.
	policyResourceTTLMs = 5 * 60 * 1000

	// resourceCacheScope: both documents describe one private repository,
	// so only the requesting user's client may keep them.
	resourceCacheScope = "private"
)

// DenyList is the graphlume://deny-list document: what GraphLume never
// offers, and what it tells an agent not to read in full.
type DenyList struct {
	// SecretBearing are the rules of the files GraphLume never lists,
	// excerpts or serves (internal/security).
	SecretBearing security.DenyRules `json:"secret_bearing"`
	// DoNotRead are the files not to open in full: generated, vendored,
	// lock or oversized (the generated-file classifier, internal/slice).
	DoNotRead DenyListDoNotRead `json:"do_not_read"`
	// IndexRevision is the index run the files were read from; 0 when none.
	IndexRevision int64 `json:"index_revision"`
}

// DenyListDoNotRead is the do_not_read part of the deny list.
type DenyListDoNotRead struct {
	Rules slice.DoNotReadRuleSet `json:"rules"`
	// Files are the index's files the rules match, by path and size, each
	// with why: the list context's stable block carries, sorted by path and
	// bounded the same way. FilesTotal counts all of them.
	Files      []string `json:"files"`
	FilesTotal int      `json:"files_total"`
	// Unresolved says why Files could not be read. Files is then null: an
	// unresolved list is not an empty one.
	Unresolved string `json:"unresolved,omitempty"`
}

// PolicyRules is the graphlume://policy document: the policy: block of
// .graphlume.yml this server runs with.
type PolicyRules struct {
	Source string `json:"source"`
	// Rules are the configured rule types in catalogue order, each with its
	// SARIF id. Empty when no rule is configured.
	Rules []PolicyRule `json:"rules"`
	// Policy is the block as configured.
	Policy policy.Policy `json:"policy"`
	Note   string        `json:"note,omitempty"`
}

// PolicyRule is one configured rule type.
type PolicyRule struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Summary string `json:"summary"`
}

// RuleDocuments carries the two resource documents on overview's answer.
type RuleDocuments struct {
	DenyList *DenyList    `json:"deny_list"`
	Policy   *PolicyRules `json:"policy"`
}

func (s *Server) registerResources() {
	s.sdk.AddResource(&sdk.Resource{
		URI:      resourceDenyList,
		Name:     "deny-list",
		Title:    "Files GraphLume will not offer, and files not to read",
		MIMEType: "application/json",
		Description: s.describedFor("The secret-bearing file rules (never listed, excerpted or served) and the " +
			"do_not_read rules (generated, vendored, lock or oversized), with this index's files " +
			"that match them. The same document is on overview's structured result under rules."),
	}, s.readDenyListResource)
	s.sdk.AddResource(&sdk.Resource{
		URI:      resourcePolicy,
		Name:     "policy",
		Title:    "Active policy rules",
		MIMEType: "application/json",
		Description: s.describedFor("The policy: block of .graphlume.yml this server runs with: each configured " +
			"rule type, its SARIF id and its settings. The same document is on overview's " +
			"structured result under rules."),
	}, s.readPolicyResource)
	s.sdk.AddResource(&sdk.Resource{
		URI:         resourceStatus,
		Name:        "status",
		Title:       "Index status",
		MIMEType:    "application/json",
		Description: "The project overview: what the index holds, how fresh it is and what it could not see. Subscribe to be told when a refresh re-indexed files.",
	}, s.readStatusResource)
	s.sdk.AddResourceTemplate(&sdk.ResourceTemplate{
		URITemplate: resourceSymbolTemplate,
		Name:        "symbol",
		Title:       "A symbol's definition",
		MIMEType:    "application/json",
		Description: "The symbol action's answer for a name: graphlume://symbol/{name}.",
	}, s.readSymbolResource)
	s.sdk.AddResourceTemplate(&sdk.ResourceTemplate{
		URITemplate: resourceOutlineTemplate,
		Name:        "outline",
		Title:       "A file's outline",
		MIMEType:    "application/json",
		Description: "The outline action's answer for a repository path: graphlume://outline/{path}. Subscribe to be told when a refresh re-indexed the file.",
	}, s.readOutlineResource)
}

// toolResource serves a tool handler's structured answer as a resource. The
// answer was framed and bounded by the handler's own reply, so the resource
// carries nothing the tool would not.
func toolResource(uri string, res *sdk.CallToolResult, out *Response, err error) (*sdk.ReadResourceResult, error) {
	if err != nil {
		return nil, err
	}
	if out == nil {
		text := ""
		if res != nil && len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*sdk.TextContent); ok {
				text = tc.Text
			}
		}
		return nil, fmt.Errorf("%s: %s", uri, text)
	}
	return resourceResult(uri, out, 0)
}

func (s *Server) readStatusResource(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	res, out, err := s.getProjectOverview(ctx, nil, emptyArgs{})
	return toolResource(resourceStatus, res, out, err)
}

func (s *Server) readSymbolResource(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	uri := req.Params.URI
	name, err := url.PathUnescape(strings.TrimPrefix(uri, resourceSymbolPrefix))
	if err != nil || name == "" {
		return nil, sdk.ResourceNotFoundError(uri)
	}
	res, out, err := s.findSymbol(ctx, nil, symbolArgs{Name: name})
	return toolResource(uri, res, out, err)
}

func (s *Server) readOutlineResource(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	uri := req.Params.URI
	path, err := url.PathUnescape(strings.TrimPrefix(uri, resourceOutlinePrefix))
	if err != nil || path == "" {
		return nil, sdk.ResourceNotFoundError(uri)
	}
	res, out, err := s.getFileOutline(ctx, nil, fileOutlineArgs{Path: path})
	return toolResource(uri, res, out, err)
}

// notifyRefreshed tells subscribers that a refresh re-indexed files: status
// always, and each file's outline. Sent only to sessions that subscribed.
func (s *Server) notifyRefreshed(ctx context.Context, files []string) {
	if len(files) == 0 {
		return
	}
	_ = s.sdk.ResourceUpdated(ctx, &sdk.ResourceUpdatedNotificationParams{URI: resourceStatus})
	for _, f := range files {
		_ = s.sdk.ResourceUpdated(ctx, &sdk.ResourceUpdatedNotificationParams{
			URI: resourceOutlinePrefix + (&url.URL{Path: f}).EscapedPath(),
		})
	}
}

func (s *Server) readDenyListResource(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	return resourceResult(resourceDenyList, s.denyList(ctx), 0)
}

func (s *Server) readPolicyResource(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	return resourceResult(resourcePolicy, s.policyRules(), policyResourceTTLMs)
}

func resourceResult(uri string, doc any, ttlMs int) (*sdk.ReadResourceResult, error) {
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", uri, err)
	}
	return &sdk.ReadResourceResult{
		Cacheable: sdk.Cacheable{TTLMs: ttlMs, CacheScope: resourceCacheScope},
		Contents:  []*sdk.ResourceContents{{URI: uri, MIMEType: "application/json", Text: string(b)}},
	}, nil
}

// denyList builds the deny-list document against the current index.
func (s *Server) denyList(ctx context.Context) *DenyList {
	d := &DenyList{
		SecretBearing: security.SecretBearingRules(),
		DoNotRead:     DenyListDoNotRead{Rules: slice.DoNotReadRules()},
	}
	runID, _, err := s.currentRun(ctx)
	if err != nil {
		d.DoNotRead.Unresolved = err.Error()
		return d
	}
	d.IndexRevision = runID
	shown, total, err := s.doNotRead(ctx, runID, nil)
	if err != nil {
		d.DoNotRead.Unresolved = err.Error()
		return d
	}
	d.DoNotRead.Files = make([]string, 0, len(shown))
	for _, c := range shown {
		d.DoNotRead.Files = append(d.DoNotRead.Files, c.String())
	}
	d.DoNotRead.FilesTotal = total
	return d
}

// policyRules builds the policy document from the configuration the server
// was started with.
func (s *Server) policyRules() *PolicyRules {
	p := s.deps.Config.Policy
	doc := &PolicyRules{
		Source: ".graphlume.yml policy: block, as read when the server started",
		Rules:  []PolicyRule{},
		Policy: p,
	}
	configured := map[string]bool{}
	for _, name := range p.Configured() {
		configured[name] = true
	}
	for _, r := range policy.Catalogue() {
		if configured[r.Name] {
			doc.Rules = append(doc.Rules, PolicyRule{Name: r.Name, ID: r.ID, Summary: r.Summary})
		}
	}
	if len(doc.Rules) == 0 {
		doc.Note = "The repository has no policy: block in .graphlume.yml, so no policy rule is checked."
	}
	return doc
}

// ruleNotes are overview's two lines naming the documents.
func (s *Server) ruleNotes(docs *RuleDocuments) []string {
	full := func(field, uri string) string {
		if s.textOnly() {
			return "Full document: resource " + uri + "."
		}
		return "Full document: " + field + " in this answer, or resource " + uri + "."
	}
	deny := docs.DenyList
	files := fmt.Sprintf("%d indexed file(s) not to read (generated, vendored, lock or oversized)", deny.DoNotRead.FilesTotal)
	if deny.DoNotRead.Unresolved != "" {
		files = "the indexed files not to read are unresolved: " + deny.DoNotRead.Unresolved
	}
	denyNote := fmt.Sprintf("Deny list: %s, and %d file name(s), %d extension(s), %d directory name(s) and %d "+
		"name pattern(s) GraphLume never offers. %s",
		files, len(deny.SecretBearing.Names), len(deny.SecretBearing.Extensions),
		len(deny.SecretBearing.Directories), len(deny.SecretBearing.Families), full("rules.deny_list", resourceDenyList))

	pol := docs.Policy
	policyNote := "Policy: no policy: block in .graphlume.yml, so no rule is checked."
	if len(pol.Rules) > 0 {
		names := make([]string, 0, len(pol.Rules))
		for _, r := range pol.Rules {
			names = append(names, r.Name)
		}
		policyNote = "Policy: rules configured in .graphlume.yml: " + strings.Join(names, ", ") + "."
	}
	policyNote += " " + full("rules.policy", resourcePolicy)
	return []string{denyNote, policyNote}
}
