package githubapp

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// DefaultAPI is GitHub's API root; GitHub Enterprise Server has its own.
const DefaultAPI = "https://api.github.com"

// Client talks to the GitHub API as one App. Every request goes through
// internal/download, so GRAPHLUME_OFFLINE, restrictions and the network
// ledger apply to it as to any other outbound request.
type Client struct {
	API          string // API root; DefaultAPI when empty
	AppID        string
	Key          *rsa.PrivateKey
	Restrictions security.Restrictions
	Now          func() time.Time
}

func (c *Client) post(ctx context.Context, path, bearer, what string, body any, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	api := c.API
	if api == "" {
		api = DefaultAPI
	}
	status, reply, err := download.PostJSON(ctx, download.PostRequest{
		URL: strings.TrimSuffix(api, "/") + path,
		Header: http.Header{
			"Authorization": {"Bearer " + bearer},
			"Accept":        {"application/vnd.github+json"},
		},
		Body:         b,
		What:         what,
		Restrictions: c.Restrictions,
	})
	if err != nil {
		return err
	}
	if status/100 != 2 {
		return fmt.Errorf("github %s: status %d: %s", what, status, strings.TrimSpace(string(reply)))
	}
	if out != nil {
		return json.Unmarshal(reply, out)
	}
	return nil
}

// InstallationToken exchanges the App's JWT for a token acting as one
// installation.
func (c *Client) InstallationToken(ctx context.Context, installationID int64) (string, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	jwt, err := AppJWT(c.AppID, c.Key, now())
	if err != nil {
		return "", err
	}
	var out struct {
		Token string `json:"token"`
	}
	path := "/app/installations/" + strconv.FormatInt(installationID, 10) + "/access_tokens"
	if err := c.post(ctx, path, jwt, "GitHub App installation token", struct{}{}, &out); err != nil {
		return "", err
	}
	return out.Token, nil
}

// CreateCheckRun posts a check run to owner/repo with an installation token.
func (c *Client) CreateCheckRun(ctx context.Context, token, ownerRepo string, run CheckRun) error {
	return c.post(ctx, "/repos/"+ownerRepo+"/check-runs", token, "GitHub check run", run, nil)
}
