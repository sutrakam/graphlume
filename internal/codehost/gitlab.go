package codehost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// GitLabTokenEnv names the variable holding a GitLab token (a personal,
// project or CI job token). Reading a public project's artifact needs none;
// commenting and setting a status do.
const GitLabTokenEnv = "GRAPHLUME_GITLAB_TOKEN" //nolint:gosec // G101: the name of an environment variable, not a credential

// GitLab is a GitLab instance reached through its v4 REST API.
type GitLab struct {
	// BaseURL is the instance, e.g. "https://gitlab.com".
	BaseURL      string
	Restrictions security.Restrictions
	// Token overrides the environment's, for a test.
	Token string
}

// NewGitLab returns a client for the instance at baseURL.
func NewGitLab(baseURL string, rs security.Restrictions) *GitLab {
	return &GitLab{BaseURL: baseURL, Restrictions: rs}
}

func (g *GitLab) Name() string { return "GitLab" }

func (g *GitLab) token() string {
	if g.Token != "" {
		return g.Token
	}
	return strings.TrimSpace(os.Getenv(GitLabTokenEnv))
}

func (g *GitLab) api(project, rest string) string {
	return strings.TrimRight(g.BaseURL, "/") + "/api/v4/projects/" + url.PathEscape(project) + rest
}

func (g *GitLab) header() http.Header {
	h := http.Header{}
	if t := g.token(); t != "" {
		h.Set("PRIVATE-TOKEN", t)
	}
	return h
}

func (g *GitLab) post(ctx context.Context, u, what string, payload any) error {
	if g.token() == "" {
		return fmt.Errorf("%w: %s needs %s set to a GitLab token", ErrNoToken, what, GitLabTokenEnv)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	status, _, err := download.PostJSON(ctx, download.PostRequest{
		URL: u, Header: g.header(), Body: body, What: what, Restrictions: g.Restrictions,
	})
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return apiError(g.Name(), what, status)
	}
	return nil
}

// Comment adds a note to a merge request.
func (g *GitLab) Comment(ctx context.Context, c ChangeRef, body string) error {
	u := g.api(c.Project, fmt.Sprintf("/merge_requests/%d/notes", c.Number))
	return g.post(ctx, u, "comment on a GitLab merge request", map[string]string{"body": body})
}

// SetStatus records a commit status.
func (g *GitLab) SetStatus(ctx context.Context, project, sha string, st Status) error {
	u := g.api(project, "/statuses/"+url.PathEscape(sha))
	return g.post(ctx, u, "set a GitLab commit status", map[string]string{
		"state": string(st.State), "name": st.Name, "description": st.Description,
	})
}

// FetchArtifact downloads a job's artifact zip. The token, when set, is sent
// to the instance only, never to the storage a redirect leads to.
func (g *GitLab) FetchArtifact(ctx context.Context, a ArtifactRef, dest string) error {
	ref := a.Ref
	if ref == "" {
		ref = "HEAD"
	}
	u := g.api(a.Project, "/jobs/artifacts/"+url.PathEscape(ref)+"/download?job="+url.QueryEscape(a.Job))
	return download.Verified(ctx, download.Request{
		URL: u, SHA256: a.SHA256, Dest: dest, Mode: 0o600, What: "the index artifact",
		Restrictions: g.Restrictions, Header: g.header(),
	})
}
