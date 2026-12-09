package cli

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// defaultGitLabURL is the GitLab instance 'gitlab:' sources resolve against.
// A variable so a test can point it at a loopback server.
var defaultGitLabURL = "https://gitlab.com"

// defaultGitLabJob is the CI job whose artifacts hold the index.
const defaultGitLabJob = "graphlume-index"

// pullProvider fetches the zip of an index artifact from somewhere other
// than GitHub. Fetch verifies the zip against the digest before it returns, so
// what lands at dest is what was pinned. Every request goes through
// internal/download, which writes the network-ledger line.
type pullProvider interface {
	// Name is what the source is called in messages.
	Name() string
	// Fetch downloads the artifact zip to dest.
	Fetch(ctx context.Context, dest string, restrictions security.Restrictions) error
	// Label is the source with credentials removed, for the proof record.
	Label() string
}

// pullSourceOptions are the flags that shape how a source is read.
type pullSourceOptions struct {
	Digest string // "sha256:<hex>" or bare hex
	Job    string // GitLab job name
}

// parsePullSource turns the --from value into a provider: an https:// (or
// loopback http://) URL, a presigned S3 URL, or gitlab:GROUP/PROJECT[@REF].
func parsePullSource(from string, opt pullSourceOptions) (pullProvider, error) {
	from = strings.TrimSpace(from)
	switch {
	case strings.HasPrefix(from, "s3://"):
		return nil, fmt.Errorf("%w: --from %s: S3 is read through a presigned URL only (no AWS SDK is built in); "+
			"create one with 'aws s3 presign %s' and pass that https:// URL, with --digest", errInvalidArgument, from, from)
	case strings.HasPrefix(from, "gitlab:"):
		return parseGitLabSource(strings.TrimPrefix(from, "gitlab:"), opt)
	case strings.HasPrefix(from, "https://"), strings.HasPrefix(from, "http://"):
		if !download.AllowedURL(from) {
			return nil, fmt.Errorf("%w: --from %s: %v", errInvalidArgument, download.Redact(from), download.ErrInsecureURL)
		}
		sum, err := pullDigest(opt.Digest)
		if err != nil {
			return nil, err
		}
		return &urlProvider{url: from, sha256: sum}, nil
	}
	return nil, fmt.Errorf("%w: --from %q: want an https:// URL (a presigned S3 URL works), or gitlab:GROUP/PROJECT[@REF]",
		errInvalidArgument, from)
}

// pullDigest accepts "sha256:<hex>" or bare hex and returns the hex. A source
// that is not GitHub records no digest of its own, so the caller must pin one.
func pullDigest(d string) (string, error) {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) != 64 || strings.Trim(d, "0123456789abcdef") != "" {
		return "", fmt.Errorf("%w: --from needs --digest sha256:<64 hex digits> of the artifact zip; "+
			"this source records no digest of its own, and an unpinned download is not installed", errInvalidArgument)
	}
	return d, nil
}

// pullRecordDigest is the digest a pulled index's proof record carries: the
// same normalised hex the download was verified against, as "sha256:<hex>".
// parsePullSource has already refused a digest that does not parse.
func pullRecordDigest(d string) string {
	hex, err := pullDigest(d)
	if err != nil {
		return ""
	}
	return "sha256:" + hex
}

type urlProvider struct {
	url    string
	sha256 string
}

func (p *urlProvider) Name() string  { return "the URL " + download.Redact(p.url) }
func (p *urlProvider) Label() string { return download.Redact(p.url) }
func (p *urlProvider) Fetch(ctx context.Context, dest string, r security.Restrictions) error {
	return download.Verified(ctx, download.Request{
		URL: p.url, SHA256: p.sha256, Dest: dest, Mode: 0o600, What: "the index artifact", Restrictions: r,
	})
}

// gitlabProvider reads a job artifact of a public GitLab project through the
// jobs/artifacts API. It sends no token.
type gitlabProvider struct {
	project, ref, job, sha256 string
}

func parseGitLabSource(spec string, opt pullSourceOptions) (pullProvider, error) {
	project, ref, _ := strings.Cut(spec, "@")
	if ref == "" {
		ref = "HEAD"
	}
	if strings.Count(project, "/") < 1 || strings.HasPrefix(project, "/") || strings.HasSuffix(project, "/") {
		return nil, fmt.Errorf("%w: --from gitlab:%s: want gitlab:GROUP/PROJECT[@REF]", errInvalidArgument, spec)
	}
	sum, err := pullDigest(opt.Digest)
	if err != nil {
		return nil, err
	}
	job := opt.Job
	if job == "" {
		job = defaultGitLabJob
	}
	return &gitlabProvider{project: project, ref: ref, job: job, sha256: sum}, nil
}

func (p *gitlabProvider) endpoint() string {
	return fmt.Sprintf("%s/api/v4/projects/%s/jobs/artifacts/%s/download?job=%s",
		strings.TrimRight(defaultGitLabURL, "/"), url.PathEscape(p.project), url.PathEscape(p.ref), url.QueryEscape(p.job))
}

func (p *gitlabProvider) Name() string  { return "GitLab project " + p.project }
func (p *gitlabProvider) Label() string { return "gitlab:" + p.project + "@" + p.ref }
func (p *gitlabProvider) Fetch(ctx context.Context, dest string, r security.Restrictions) error {
	return download.Verified(ctx, download.Request{
		URL: p.endpoint(), SHA256: p.sha256, Dest: dest, Mode: 0o600, What: "the index artifact", Restrictions: r,
	})
}

// pullFromSource is 'index pull --from': the same staging, extraction and
// admission as the GitHub path, with the zip fetched by a provider and pinned
// to the digest the caller gave.
func pullFromSource(cmd *cobra.Command, g *Global, opt pullOptions) (*pullReport, error) {
	ctx := cmd.Context()
	root := g.Config().RepoRoot
	dbPath := projectIndexPath(root)

	prov, err := parsePullSource(opt.From, pullSourceOptions{Digest: opt.Digest, Job: opt.Job})
	if err != nil {
		return nil, err
	}
	if by := indexer.DownloadsForbiddenBy(g.Config().Restrictions); by != "" {
		return nil, classed(errRefused, fmt.Errorf("graphlume index pull --from downloads from %s, and downloads are forbidden by %s; "+
			"build locally with 'graphlume index', or install a file you already have with 'graphlume snapshot pull --from FILE'",
			prov.Name(), by))
	}
	var want string
	if opt.Commit != "" {
		want, _, err = resolvePullCommit(ctx, root, opt.Commit, 0)
		if err != nil {
			return nil, err
		}
	}

	steps := newBusySteps(cmd.OutOrStdout(), g)
	defer steps.stop()
	stageParent := filepath.Dir(dbPath)
	if err := os.MkdirAll(stageParent, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", stageParent, err)
	}
	if err := writeIfAbsent(filepath.Join(stageParent, ".gitignore"), "*\n"); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(stageParent, ".pull-")
	if err != nil {
		return nil, fmt.Errorf("create a staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	zipPath := filepath.Join(stage, "artifact.zip")
	steps.step("Downloading the index from " + prov.Name())
	if err := prov.Fetch(ctx, zipPath, g.Config().Restrictions); err != nil {
		return nil, err
	}
	extractDir := filepath.Join(stage, "x")
	if err := os.Mkdir(extractDir, 0o700); err != nil {
		return nil, err
	}
	steps.step("Unpacking and verifying the index")
	m, err := extractIndexArtifact(zipPath, extractDir)
	if err != nil {
		return nil, err
	}
	if want != "" && m.Commit != want {
		return nil, fmt.Errorf("refusing the download: its manifest says it describes %s but %s was asked for",
			shortSHA(m.Commit), shortSHA(want))
	}
	candidate := filepath.Join(extractDir, indexArtifactDB)
	counts, err := admitIndexCandidate(cmd, candidate, m)
	if err != nil {
		return nil, err
	}
	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer unlock()
	replaced := fileExists(dbPath)
	if replaced && !opt.Force {
		return nil, fmt.Errorf("an index appeared at %s while downloading; pass --force to replace it", dbPath)
	}
	steps.step("Installing the index")
	if err := installIndex(ctx, candidate, dbPath); err != nil {
		return nil, err
	}
	if err := proofsource.Save(stageParent, proofsource.Record{
		Origin: proofsource.OriginIndexPull, Repo: prov.Label(), Commit: m.Commit,
		Digest: pullRecordDigest(opt.Digest), Attested: false,
		AttestNote: "pulled from " + prov.Label() + ", which carries no build attestation", PulledUnix: time.Now().Unix(),
	}); err != nil {
		return nil, fmt.Errorf("the index is installed, but where its proof came from could not be recorded: %w", err)
	}
	steps.stop()
	return &pullReport{
		Commit: m.Commit, Requested: m.Commit, IndexPath: dbPath, SchemaVersion: m.SchemaVersion,
		Files: counts.Files, Symbols: counts.Symbols, Edges: counts.Edges, ReplacedExisted: replaced,
		Attested: false, AttestationNote: "pulled from " + prov.Label() + ", which carries no build attestation",
	}, nil
}
