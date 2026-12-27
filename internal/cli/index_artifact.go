package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/proofsource"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
)

// An index artifact is a committed index as CI built it, packed so a developer
// or an agent can download it instead of indexing locally. It is two files:
// index.db, a consistent snapshot of the database, and manifest.json, which
// says what the snapshot is and carries its SHA-256.
//
// Transport is a GitHub Actions artifact named after the commit
// (graphlume-index-<full sha>), fetched with the caller's own `gh` login.
// There is no registry and no object store: whoever can read the repository's
// Actions artifacts can read the index, which is the access the index's
// contents (a structural map of the same source) already warrant.
const (
	indexArtifactFormat = "graphlume-index-artifact/v1"
	indexArtifactDB     = "index.db"
	indexArtifactMani   = "manifest.json"
	indexArtifactPrefix = "graphlume-index-"

	// defaultPullLookback bounds how many first-parent commits `index pull`
	// walks back looking for an artifact when the requested commit has none.
	defaultPullLookback = 50
)

// Size caps on what a downloaded artifact may contain. They are variables so
// the tests can lower them instead of building a multi-gigabyte zip.
//
// 4 GiB for the database is far above a real index (the largest measured is
// a few hundred megabytes) and far below what would fill a laptop disk from a
// hostile download. The manifest is a page of JSON, so 1 MiB is generous.
var (
	maxArtifactDBBytes       int64 = 4 << 30
	maxArtifactManifestBytes int64 = 1 << 20
)

// jsonView is the manifest as a --json document: the manifest file keeps its
// "schema_version" key (the index database version, an on-disk format), and the
// document renames it "index_schema_version" so that "schema_version" is the
// version of the document alone (see JSONSchemaVersion).
func (m *indexManifest) jsonView() map[string]any {
	b, _ := json.Marshal(m)
	var doc map[string]any
	_ = json.Unmarshal(b, &doc)
	doc["index_schema_version"] = doc["schema_version"]
	delete(doc, "schema_version")
	return doc
}

// indexManifest is manifest.json. The field order is the declaration order, so
// two exports of the same snapshot differ only in created_at.
type indexManifest struct {
	Format           string `json:"format"`
	SchemaVersion    int    `json:"schema_version"`
	Commit           string `json:"commit"`
	Dirty            bool   `json:"dirty,omitempty"`
	CommittedRunID   int64  `json:"committed_run_id"`
	RegistryDigest   string `json:"registry_digest"`
	GraphlumeVersion string `json:"graphlume_version"`
	CreatedAt        string `json:"created_at"`
	Files            int64  `json:"files"`
	Symbols          int64  `json:"symbols"`
	Edges            int64  `json:"edges"`
	SHA256           string `json:"sha256"`
	Size             int64  `json:"size"`
}

// ---------------------------------------------------------------- export

func newIndexExportCmd(g *Global) *cobra.Command {
	var (
		out        string
		allowDirty bool
	)
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a shareable snapshot of the index (index.db and manifest.json)",
		Long: `Writes DIR/index.db, a consistent snapshot of the committed index, and
DIR/manifest.json, which names the commit it describes, the schema version, the
row counts and the SHA-256 of index.db. CI uploads that directory as a GitHub
Actions artifact named graphlume-index-<commit sha>; 'graphlume index pull'
downloads it.

The snapshot is taken with SQLite's VACUUM INTO, which reads one transaction's
view of the database. A concurrent indexer cannot tear it, and the live -wal
file is never copied.

The commit recorded is git HEAD. The export refuses a working tree with
uncommitted changes, and an index that was last built at a different commit,
because an artifact keyed by a commit that its contents do not match is worse
than no artifact. --allow-dirty overrides both and records "dirty": true.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out == "" {
				return fmt.Errorf("%w: --out DIR is required", errInvalidArgument)
			}
			stopExport := busy(cmd.OutOrStdout(), g, "Exporting the index")
			m, err := exportIndexArtifact(cmd.Context(), g, out, allowDirty)
			stopExport()
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), m.jsonView())
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), donePrefix(cmd.OutOrStdout())+
				"Exported the index at %s to %s (%d files, %d symbols, %d edges, %s, sha256 %s)\n",
				shortSHA(m.Commit), out, m.Files, m.Symbols, m.Edges, humanBytes(m.Size), m.SHA256[:12])
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "directory to write index.db and manifest.json into (required)")
	cmd.Flags().BoolVar(&allowDirty, "allow-dirty", false,
		"export even when the working tree has uncommitted changes or the index was built at another commit (recorded as dirty)")
	return cmd
}

func exportIndexArtifact(ctx context.Context, g *Global, outDir string, allowDirty bool) (*indexManifest, error) {
	root := g.Config().RepoRoot
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil, classed(errNotIndexed, fmt.Errorf("no index at %s — run 'graphlume index' first", dbPath))
	}

	head := headRevision(ctx, root)
	if head == "" {
		return nil, errors.New("index export needs a git checkout with at least one commit: the artifact is named after the commit it describes")
	}
	dirty, err := worktreeDirty(ctx, root)
	if err != nil {
		return nil, err
	}
	if dirty && !allowDirty {
		return nil, errors.New("the working tree has uncommitted changes, so the index does not describe " + shortSHA(head) +
			"; commit or stash them, or pass --allow-dirty to export anyway (the manifest will say dirty)")
	}

	src, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()

	if err := os.MkdirAll(outDir, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", outDir, err)
	}
	tmpDB := filepath.Join(outDir, ".index.db.tmp")
	_ = os.Remove(tmpDB)
	_ = os.Remove(tmpDB + "-wal")
	_ = os.Remove(tmpDB + "-shm")
	defer func() {
		_ = os.Remove(tmpDB)
		_ = os.Remove(tmpDB + "-wal")
		_ = os.Remove(tmpDB + "-shm")
	}()

	// VACUUM INTO reads a single consistent snapshot and writes a fresh,
	// compacted file. Copying index.db instead would race a writer and miss
	// whatever still sits in the -wal file.
	if _, err := src.ExecContext(ctx, `VACUUM INTO ?`, tmpDB); err != nil {
		return nil, fmt.Errorf("snapshot the index: %w", err)
	}
	_ = src.Close()
	// The stamp is this machine's; a copy that leaves it carries none.
	if err := clearIndexStamp(ctx, tmpDB); err != nil {
		return nil, fmt.Errorf("snapshot the index: %w", err)
	}

	// Everything the manifest states is read back from the snapshot, not from
	// the live database, so the counts cannot disagree with the file they
	// describe if an indexer committed in between.
	snap, err := openReadOnly(ctx, tmpDB)
	if err != nil {
		return nil, fmt.Errorf("read back the snapshot: %w", err)
	}
	reg := registry.New(snap)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		_ = snap.Close()
		return nil, fmt.Errorf("the index has no committed run (run 'graphlume index' to finish building it): %w", err)
	}
	counts, err := reg.Counts(ctx, run.ID)
	if err != nil {
		_ = snap.Close()
		return nil, err
	}
	schema, err := store.SchemaVersion(ctx, snap.DB)
	_ = snap.Close()
	if err != nil {
		return nil, err
	}
	_ = os.Remove(tmpDB + "-wal")
	_ = os.Remove(tmpDB + "-shm")

	stale := run.GitRevision != head
	if stale && !allowDirty {
		return nil, fmt.Errorf("the index was built at %s but HEAD is %s; run 'graphlume index' to bring it up to date, "+
			"or pass --allow-dirty to export it anyway", orNone(shortSHA(run.GitRevision)), shortSHA(head))
	}

	sum, size, err := hashFile(tmpDB)
	if err != nil {
		return nil, err
	}
	m := &indexManifest{
		Format:           indexArtifactFormat,
		SchemaVersion:    schema,
		Commit:           head,
		Dirty:            dirty || stale,
		CommittedRunID:   run.ID,
		RegistryDigest:   run.RegistryDigest,
		GraphlumeVersion: Version,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		Files:            counts.Files,
		Symbols:          counts.Symbols,
		Edges:            counts.Edges,
		SHA256:           sum,
		Size:             size,
	}

	if err := os.Chmod(tmpDB, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpDB, filepath.Join(outDir, indexArtifactDB)); err != nil {
		return nil, fmt.Errorf("place index.db: %w", err)
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(filepath.Join(outDir, indexArtifactMani), append(body, '\n')); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}
	return m, nil
}

func hashFile(path string) (sum string, size int64, err error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// worktreeDirty reports uncommitted changes to tracked files or untracked,
// non-ignored files. The index directory is excluded: it is ignored by its own
// .gitignore, but a project that never ran init has none, and an export must
// not call a tree dirty because of the index it is exporting.
func worktreeDirty(ctx context.Context, root string) (bool, error) {
	out, err := gitOutput(ctx, root, "status", "--porcelain", "--untracked-files=normal", "--", ".", ":(exclude)"+IndexDir)
	if err != nil {
		return false, fmt.Errorf("check the working tree: %w", err)
	}
	return strings.TrimSpace(out) != "", nil
}

func gitOutput(ctx context.Context, root string, args ...string) (string, error) {
	cmd := gitexec.Command(ctx, root, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func orNone(s string) string {
	if s == "" {
		return "no recorded commit"
	}
	return s
}

// ------------------------------------------------------------------ pull

type pullReport struct {
	Commit          string `json:"commit"`
	Requested       string `json:"requested"`
	CommitsBehind   int    `json:"commits_behind"`
	ArtifactID      int64  `json:"artifact_id"`
	IndexPath       string `json:"index_path"`
	SchemaVersion   int    `json:"index_schema_version"`
	Files           int64  `json:"files"`
	Symbols         int64  `json:"symbols"`
	Edges           int64  `json:"edges"`
	ReplacedExisted bool   `json:"replaced_existing"`
	Updated         bool   `json:"updated"`
	// Run is the CI run the artifact came from, as GitHub records it.
	Run *pulledRun `json:"run,omitempty"`
	// Refused lists artifacts that were found and refused by the floor check.
	Refused []string `json:"refused,omitempty"`
	// Attested reports that the artifact's build-provenance attestation
	// verified; AttestationNote says why it did not, when it did not.
	Attested        bool   `json:"attested"`
	AttestationNote string `json:"attestation_note,omitempty"`
}

func newIndexPullCmd(g *Global) *cobra.Command {
	var (
		commit   string
		repo     string
		force    bool
		update   bool
		lookback int
		workflow string

		attestation string
		from        string
		digest      string
		job         string
	)
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Download the CI-built index for a commit instead of indexing locally",
		Long: `Downloads the index CI built for a commit (the Actions artifact
graphlume-index-<sha>), verifies it and installs it as this project's index.

It uses your own GitHub CLI login: run 'gh auth login' once. Nothing is sent
anywhere but GitHub, and no token is read or printed by graphlume.

The download is treated as untrusted. Before anything is installed it must
(1) contain only index.db and manifest.json, within the size caps (index.db at
most 4 GiB, the manifest 1 MiB); (2) match the SHA-256 and size in its manifest;
(3) name the commit that was asked for; (4) open read-only at exactly this
build's schema version, with no tables, triggers or views this build does not
create; (5) pass PRAGMA integrity_check; and (6) pass the graph invariants
'doctor --verify-index' runs. Before any of that, the run that uploaded it must
be a successful push, schedule or workflow_dispatch run of this repository's
default branch, for exactly the commit asked about, and the downloaded zip must
match the digest GitHub recorded; --workflow (or pull.workflow in user config)
also pins the workflow file. (7) When gh 2.67+ and GitHub can attest (public
repositories, GitHub Enterprise Cloud), the artifact's attestation must name
this repository's workflow run (--attestation, default auto; required refuses
an unattested artifact). Only then is it moved into place, atomically.

The default commit is HEAD, and the repository is the origin remote. When that
commit has no artifact (CI has not finished, or the artifact expired), the
newest artifact among the previous commits on the first-parent line is used
(up to --lookback commits), and the command says how far behind it is.
'graphlume index' then catches the rest up incrementally, or pass --update to
run it right away.

An existing index is never replaced without --force. With --force it is kept as
index.db.bak until the new one is in place.

--from takes the artifact from somewhere other than GitHub: an https:// URL, a
presigned S3 URL (s3:// itself is not read; no SDK is built in), or
gitlab:GROUP/PROJECT[@REF] (a public project's job artifact). Such a source
records no digest, so --digest sha256:<hex> is required and the zip must match
it. The result is not attested, and the request is written to the network
ledger like every other download.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if lookback < 0 {
				return fmt.Errorf("%w: --lookback must not be negative", errInvalidArgument)
			}
			mode, err := parseAttestMode(attestation)
			if err != nil {
				return err
			}
			rep, err := pullIndexArtifact(cmd, g, pullOptions{
				Commit: commit, Repo: repo, Force: force, Lookback: lookback, Workflow: workflow, Attestation: mode,
				From: from, Digest: digest, Job: job,
			})
			if err != nil {
				return err
			}
			if update {
				if err := runIncrementalAfterPull(cmd, g); err != nil {
					return err
				}
				rep.Updated = true
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "%sInstalled the CI-built index for %s at %s (%d files, %d symbols, %d edges)\n",
				donePrefix(w), shortSHA(rep.Commit), rep.IndexPath, rep.Files, rep.Symbols, rep.Edges)
			if rep.Run != nil {
				_, _ = fmt.Fprintf(w, "From run %d of %s (%s on %s).\n", rep.Run.RunID, rep.Run.Workflow, rep.Run.Event, rep.Run.Branch)
			}
			if rep.Attested && rep.Run != nil {
				_, _ = fmt.Fprintf(w, "Attested: the artifact's build provenance names this repository's workflow run %d.\n", rep.Run.RunID)
			} else if rep.AttestationNote != "" {
				_, _ = fmt.Fprintf(w, "Not attested: %s.\n", rep.AttestationNote)
			}
			for _, r := range rep.Refused {
				_, _ = fmt.Fprintf(w, "Refused %s\n", r)
			}
			if rep.CommitsBehind > 0 && colorSupported(w) {
				_, _ = fmt.Fprintf(w, "No artifact exists for %s; this one is %d %s behind it.\n",
					shortSHA(rep.Requested), rep.CommitsBehind, plural(rep.CommitsBehind, "commit", "commits"))
				nextStepLine(w, "Catch up:", "graphlume index")
			} else if rep.CommitsBehind > 0 {
				_, _ = fmt.Fprintf(w, "No artifact exists for %s; this one is %d %s behind it. "+
					"Run 'graphlume index' to catch up incrementally (or use --update).\n",
					shortSHA(rep.Requested), rep.CommitsBehind, plural(rep.CommitsBehind, "commit", "commits"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&commit, "commit", "", "commit to fetch the index for (default: HEAD)")
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repository as OWNER/NAME (default: the origin remote)")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing index (kept as index.db.bak until the new one is installed)")
	cmd.Flags().BoolVar(&update, "update", false, "after installing, run an incremental 'graphlume index' to catch up with the working tree")
	cmd.Flags().IntVar(&lookback, "lookback", defaultPullLookback, "how many earlier first-parent commits to search when the commit has no artifact")
	cmd.Flags().StringVar(&attestation, "attestation", "auto", "check the artifact's build-provenance attestation: auto (when gh 2.67+ and GitHub support it), required, or off")
	cmd.Flags().StringVar(&from, "from", "", "fetch the index zip from another source instead of GitHub: an https:// URL (a presigned S3 URL works) or gitlab:GROUP/PROJECT[@REF]; needs --digest")
	cmd.Flags().StringVar(&digest, "digest", "", "with --from: the SHA-256 of the artifact zip, as sha256:<hex>; the download is refused if it differs")
	cmd.Flags().StringVar(&job, "job", "", "with --from gitlab:...: the CI job that uploaded the index (default "+defaultGitLabJob+")")
	cmd.Flags().StringVar(&workflow, "workflow", "", "accept only artifacts uploaded by this workflow file, e.g. .github/workflows/graphlume.yml (default: pull.workflow in user config, else any workflow on the default branch)")
	return cmd
}

type pullOptions struct {
	Commit   string
	Repo     string
	Force    bool
	Lookback int
	Workflow string
	// Attestation is how strictly the artifact's attestation is checked.
	Attestation attestMode
	// From is a non-GitHub source (URL or gitlab:), with Digest pinning the zip.
	From, Digest, Job string
}

// ghArtifact is the part of a GitHub artifact listing entry we use.
type ghArtifact struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Expired     bool   `json:"expired"`
	SizeInBytes int64  `json:"size_in_bytes"`
	CreatedAt   string `json:"created_at"`
	// Digest is "sha256:<hex>" of the artifact zip, recorded by GitHub at
	// upload (actions/upload-artifact v4 and later).
	Digest      string        `json:"digest"`
	WorkflowRun ghArtifactRun `json:"workflow_run"`
}

// ghArtifactRun is the run summary the artifact listing carries.
type ghArtifactRun struct {
	ID               int64  `json:"id"`
	RepositoryID     int64  `json:"repository_id"`
	HeadRepositoryID int64  `json:"head_repository_id"`
	HeadBranch       string `json:"head_branch"`
	HeadSHA          string `json:"head_sha"`
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// refuseIfDownloadsForbidden stops a command that downloads from GitHub when
// a restriction forbids downloads (GRAPHLUME_OFFLINE=1, a user or repository
// restrictions: block, or the machine policy), before gh is run.
func refuseIfDownloadsForbidden(g *Global, what string) error {
	if by := indexer.DownloadsForbiddenBy(g.Config().Restrictions); by != "" {
		return classed(errRefused, fmt.Errorf("%s downloads from GitHub, and downloads are forbidden by %s; "+
			"build locally with 'graphlume index', or install a file you already have with 'graphlume snapshot pull --from FILE'",
			what, by))
	}
	return nil
}

func pullIndexArtifact(cmd *cobra.Command, g *Global, opt pullOptions) (*pullReport, error) {
	ctx := cmd.Context()
	root := g.Config().RepoRoot
	dbPath := projectIndexPath(root)

	// Refuse before any network traffic: nobody should wait for a download
	// only to be told the index they already have is in the way.
	if fileExists(dbPath) && !opt.Force {
		return nil, fmt.Errorf("an index already exists at %s; pass --force to replace it "+
			"(the current one is kept as %s until the new one is installed)", dbPath, filepath.Base(dbPath)+".bak")
	}

	if opt.From != "" {
		return pullFromSource(cmd, g, opt)
	}
	if err := refuseIfDownloadsForbidden(g, "graphlume index pull"); err != nil {
		return nil, err
	}

	steps := newBusySteps(cmd.OutOrStdout(), g)
	defer steps.stop()
	steps.step("Checking the GitHub CLI sign-in")
	gh, err := newGHClient(ctx)
	if err != nil {
		return nil, err
	}

	repo := opt.Repo
	if repo == "" {
		repo, gh.host, err = originRepo(ctx, root)
		if err != nil {
			return nil, err
		}
	} else if !regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`).MatchString(repo) {
		return nil, fmt.Errorf("%w: --repo %q: want OWNER/NAME", errInvalidArgument, repo)
	}

	want, history, err := resolvePullCommit(ctx, root, opt.Commit, opt.Lookback)
	if err != nil {
		return nil, err
	}

	workflow := opt.Workflow
	if workflow == "" {
		workflow = g.Config().PullWorkflow
	}
	floor, err := gh.floorFor(ctx, repo, workflow)
	if err != nil {
		return nil, err
	}
	steps.step("Finding CI's index for " + shortSHA(want) + " in " + repo)
	match, err := findArtifact(ctx, gh, repo, indexArtifactPrefix, want, history, floor)
	if err != nil {
		return nil, err
	}
	if !match.Found {
		if len(match.Refused) > 0 {
			return nil, fmt.Errorf("refusing every index artifact found in %s: %s — run 'graphlume index' to build locally",
				repo, strings.Join(match.Refused, "; "))
		}
		if match.Expired {
			return nil, fmt.Errorf("the index artifact for %s has expired (GitHub deletes artifacts after their retention period); "+
				"re-run the CI index job for that commit, or run 'graphlume index' to build locally", shortSHA(want))
		}
		return nil, fmt.Errorf("no index artifact %s%s found in %s, nor for the %d earlier first-parent commits; "+
			"CI has not uploaded one (see the upload-index input of the GraphLume action) — run 'graphlume index' to build locally",
			indexArtifactPrefix, shortSHA(want), repo, len(history))
	}
	art, behind := match.Art, match.Behind
	artCommit := want
	if behind > 0 {
		artCommit = history[behind-1]
	}

	stageParent := filepath.Dir(dbPath)
	if err := os.MkdirAll(stageParent, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", stageParent, err)
	}
	if err := writeIfAbsent(filepath.Join(stageParent, ".gitignore"), "*\n"); err != nil {
		return nil, err
	}
	// Staged inside the index directory so the final rename never crosses a
	// filesystem, which would turn the atomic install into a copy.
	stage, err := os.MkdirTemp(stageParent, ".pull-")
	if err != nil {
		return nil, fmt.Errorf("create a staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	zipPath := filepath.Join(stage, "artifact.zip")
	steps.step("Downloading the index for " + shortSHA(artCommit))
	if err := gh.download(ctx, repo, art.ID, zipPath); err != nil {
		return nil, err
	}
	if err := checkZipDigest(zipPath, art.Digest); err != nil {
		return nil, err
	}
	steps.step("Checking the artifact's attestation")
	att, err := verifyAttestation(ctx, gh.runner(), attestInput{
		Mode: opt.Attestation, File: zipPath, Repo: repo,
		WorkflowPath: match.Run.Workflow, Branch: match.Run.Branch, Commit: artCommit,
	})
	if err != nil {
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
	if m.Commit != artCommit {
		return nil, fmt.Errorf("refusing the download: its manifest says it describes %s but the artifact was looked up for %s",
			shortSHA(m.Commit), shortSHA(artCommit))
	}
	candidate := filepath.Join(extractDir, indexArtifactDB)
	counts, err := admitIndexCandidate(cmd, g.Config().RepoRoot, candidate, m)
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
	digest := art.Digest
	if digest == "" {
		digest = "unavailable"
	}
	if err := proofsource.Save(stageParent, proofsource.Record{
		Origin: proofsource.OriginIndexPull, Repo: repo, Commit: artCommit, ArtifactID: art.ID,
		RunID: match.Run.RunID, RunPath: match.Run.Workflow, Event: match.Run.Event, Branch: match.Run.Branch,
		Digest: digest, Attested: att.Attested, AttestNote: att.Note, GHVersion: att.GHVersion, PulledUnix: time.Now().Unix(),
	}); err != nil {
		return nil, fmt.Errorf("the index is installed, but where its proof came from could not be recorded: %w", err)
	}
	steps.stop()
	return &pullReport{
		Commit: artCommit, Requested: want, CommitsBehind: behind, ArtifactID: art.ID,
		IndexPath: dbPath, SchemaVersion: m.SchemaVersion,
		Files: counts.Files, Symbols: counts.Symbols, Edges: counts.Edges,
		ReplacedExisted: replaced,
		Run:             &match.Run, Refused: match.Refused,
		Attested: att.Attested, AttestationNote: att.Note,
	}, nil
}

// ---------------------------------------------------------------- import

type importReport struct {
	Dir             string `json:"dir"`
	Commit          string `json:"commit"`
	Head            string `json:"head,omitempty"`
	IndexPath       string `json:"index_path"`
	SchemaVersion   int    `json:"index_schema_version"`
	Files           int64  `json:"files"`
	Symbols         int64  `json:"symbols"`
	Edges           int64  `json:"edges"`
	ReplacedExisted bool   `json:"replaced_existing"`
	Updated         bool   `json:"updated"`
}

func newIndexImportCmd(g *Global) *cobra.Command {
	var (
		force  bool
		update bool
	)
	cmd := &cobra.Command{
		Use:   "import DIR",
		Short: "Install a directory written by 'index export' as this project's index",
		Long: `Installs DIR/index.db and DIR/manifest.json, as written by 'graphlume index
export', as this project's index. Nothing is downloaded.

The directory is untrusted. It may hold only those two regular files, within the
size caps; index.db must match the SHA-256 and size in the manifest; and it must
pass the same checks as 'index pull' (this build's schema version exactly,
nothing this build does not create, PRAGMA integrity_check, the graph
invariants 'doctor --verify-index' runs) before anything is swapped in under
the index lock. Invariants written here are carried into the imported index.

An existing index is replaced only with --force; it is kept as index.db.bak
until the new one is in place. --update then runs an incremental 'graphlume
index' to catch up with the working tree.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rep, err := importIndexDir(cmd, g, args[0], force)
			if err != nil {
				return err
			}
			if update {
				if err := runIncrementalAfterPull(cmd, g); err != nil {
					return err
				}
				rep.Updated = true
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "%sInstalled the index for %s from %s at %s (%d files, %d symbols, %d edges)\n",
				donePrefix(w), shortSHA(rep.Commit), rep.Dir, rep.IndexPath, rep.Files, rep.Symbols, rep.Edges)
			if !rep.Updated && rep.Head != "" && rep.Head != rep.Commit {
				_, _ = fmt.Fprintf(w, "HEAD is %s; run 'graphlume index' to catch up incrementally (or use --update).\n", shortSHA(rep.Head))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing index (kept as index.db.bak until the new one is installed)")
	cmd.Flags().BoolVar(&update, "update", false, "after installing, run an incremental 'graphlume index' to catch up with the working tree")
	return cmd
}

func importIndexDir(cmd *cobra.Command, g *Global, dir string, force bool) (*importReport, error) {
	ctx := cmd.Context()
	dbPath := g.DBPath()
	if fileExists(dbPath) && !force {
		return nil, fmt.Errorf("an index already exists at %s; pass --force to replace it "+
			"(the current one is kept as %s until the new one is installed)", dbPath, filepath.Base(dbPath)+".bak")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.Name() != indexArtifactDB && e.Name() != indexArtifactMani {
			return nil, fmt.Errorf("refusing the directory: unexpected entry %q (only %s and %s are allowed)",
				e.Name(), indexArtifactDB, indexArtifactMani)
		}
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("refusing the directory: %q is not a regular file", e.Name())
		}
	}
	stageParent := filepath.Dir(dbPath)
	if err := os.MkdirAll(stageParent, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", stageParent, err)
	}
	if err := writeIfAbsent(filepath.Join(stageParent, ".gitignore"), "*\n"); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(stageParent, ".import-")
	if err != nil {
		return nil, fmt.Errorf("create a staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	steps := newBusySteps(cmd.OutOrStdout(), g)
	defer steps.stop()
	steps.step("Copying and verifying the index")
	// Verified on a private copy, so the files cannot change between the
	// check and the use.
	for name, limit := range map[string]int64{indexArtifactDB: maxArtifactDBBytes, indexArtifactMani: maxArtifactManifestBytes} {
		if err := copyCapped(filepath.Join(dir, name), filepath.Join(stage, name), limit); err != nil {
			return nil, fmt.Errorf("refusing the directory: %s: %w", name, err)
		}
	}
	m, err := checkExtractedArtifact(stage)
	if err != nil {
		return nil, err
	}
	candidate := filepath.Join(stage, indexArtifactDB)
	counts, err := admitIndexCandidate(cmd, g.Config().RepoRoot, candidate, m)
	if err != nil {
		return nil, err
	}
	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer unlock()
	replaced := fileExists(dbPath)
	if replaced && !force {
		return nil, fmt.Errorf("an index appeared at %s while the directory was checked; pass --force to replace it", dbPath)
	}
	steps.step("Installing the index")
	if err := installIndex(ctx, candidate, dbPath); err != nil {
		return nil, err
	}
	if err := proofsource.Save(stageParent, proofsource.Record{
		Origin: proofsource.OriginSnapshot, Commit: m.Commit, PulledUnix: time.Now().Unix(),
	}); err != nil {
		return nil, fmt.Errorf("the index is installed, but its provenance could not be recorded: %w", err)
	}
	steps.stop()
	return &importReport{
		Dir: dir, Commit: m.Commit, Head: headRevision(ctx, g.Config().RepoRoot), IndexPath: dbPath,
		SchemaVersion: m.SchemaVersion, Files: counts.Files, Symbols: counts.Symbols, Edges: counts.Edges,
		ReplacedExisted: replaced,
	}, nil
}

// runIncrementalAfterPull is `graphlume index` run in-process on the freshly
// installed database, for --update.
func runIncrementalAfterPull(cmd *cobra.Command, g *Global) error {
	idx := newIndexCmd(g)
	idx.SetContext(cmd.Context())
	idx.SetOut(cmd.OutOrStdout())
	idx.SetErr(cmd.ErrOrStderr())
	if err := idx.RunE(idx, nil); err != nil {
		return fmt.Errorf("the index was installed, but updating it failed: %w", err)
	}
	return nil
}

// resolvePullCommit returns the full SHA to fetch and the first-parent commits
// before it (nearest first, at most lookback of them). The history is empty
// when the commit is not in the local repository, so only an exact match works.
func resolvePullCommit(ctx context.Context, root, requested string, lookback int) (string, []string, error) {
	rev := requested
	if rev == "" {
		rev = "HEAD"
	}
	out, err := gitOutput(ctx, root, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	sha := strings.TrimSpace(out)
	if err != nil || sha == "" {
		if fullSHA.MatchString(strings.ToLower(requested)) {
			return strings.ToLower(requested), nil, nil
		}
		if requested == "" {
			return "", nil, errors.New("pull needs a git checkout with a commit, or an explicit --commit <full sha>")
		}
		return "", nil, fmt.Errorf("--commit %q is not a commit in this repository; give a full 40-character SHA to fetch one that is not checked out", requested)
	}
	var history []string
	if lookback > 0 {
		list, err := gitOutput(ctx, root, "rev-list", "--first-parent", fmt.Sprintf("--max-count=%d", lookback+1), sha)
		if err == nil {
			for _, l := range strings.Fields(list) {
				if l != sha {
					history = append(history, l)
				}
			}
		}
	}
	return sha, history, nil
}

// artifactMatch is the outcome of findArtifact.
type artifactMatch struct {
	Art     ghArtifact
	Run     pulledRun
	Behind  int // 0 for an exact match, else the 1-based position in history
	Found   bool
	Expired bool // an artifact for some candidate commit existed but had expired
	// Refused names each artifact found and refused by the floor check.
	Refused []string
}

// findArtifact looks for a trusted artifact of want, then of each earlier
// commit in order. An artifact that fails the floor (pullproof.go) is
// refused, recorded and skipped.
func findArtifact(ctx context.Context, gh *ghClient, repo, prefix, want string, history []string, f pullFloor) (artifactMatch, error) {
	var m artifactMatch
	candidates := append([]string{want}, history...)
	for i, sha := range candidates {
		a, run, ok, expired, refused, err := gh.lookup(ctx, repo, prefix, sha, f)
		if err != nil {
			return artifactMatch{}, err
		}
		m.Expired = m.Expired || expired
		m.Refused = append(m.Refused, refused...)
		if ok {
			m.Art, m.Run, m.Behind, m.Found = a, run, i, true
			return m, nil
		}
	}
	return m, nil
}

// ------------------------------------------------------------- gh access

type ghClient struct {
	path string
	host string
}

// newGHClient finds gh and checks it is logged in. Both failures name the one
// command that fixes them, because "gh: exit status 1" sends nobody anywhere.
func newGHClient(ctx context.Context) (*ghClient, error) {
	p, err := exec.LookPath("gh")
	if err != nil {
		return nil, errors.New("the GitHub CLI (gh) is not installed or not on PATH; install it from https://cli.github.com, " +
			"then run 'gh auth login' — or run 'graphlume index' to build the index locally")
	}
	c := &ghClient{path: p}
	if _, _, err := c.run(ctx, "", "auth", "status"); err != nil {
		return nil, errors.New("the GitHub CLI is not logged in; run 'gh auth login', then try again " +
			"(graphlume uses your gh login and never reads or prints the token)")
	}
	return c, nil
}

func (c *ghClient) run(ctx context.Context, outFile string, args ...string) (stdout, stderr string, err error) {
	// gh reaches GitHub itself, not through GraphLume's dialer, so the
	// network ledger gets its line here, before gh starts.
	if err := download.RecordSubprocess("gh", c.fetchHost(), ghPurpose(args)); err != nil {
		return "", "", err
	}
	cmd := exec.CommandContext(ctx, c.path, args...) //nolint:gosec // gh is the user's own CLI; args are fixed API paths
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	if c.host != "" && c.host != "github.com" {
		cmd.Env = append(cmd.Env, "GH_HOST="+c.host)
	}
	var so, se bytes.Buffer
	cmd.Stderr = &se
	if outFile != "" {
		f, ferr := os.OpenFile(filepath.Clean(outFile), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if ferr != nil {
			return "", "", ferr
		}
		defer func() { _ = f.Close() }()
		// The cap applies while writing, not after: a hostile or runaway
		// response must not fill the disk before anyone looks at its size.
		cmd.Stdout = &capWriter{w: f, remaining: maxArtifactDBBytes + maxArtifactManifestBytes + (1 << 20)}
	} else {
		cmd.Stdout = &so
	}
	err = cmd.Run()
	return so.String(), se.String(), err
}

// fetchHost is the GitHub host gh talks to.
func (c *ghClient) fetchHost() string {
	if c.host != "" {
		return c.host
	}
	return "github.com"
}

// ghPurpose names a gh command for the ledger by its subcommand, e.g.
// "gh api" or "gh auth status", without the paths or flags after it.
func ghPurpose(args []string) string {
	words := []string{"gh"}
	for _, a := range args {
		if strings.HasPrefix(a, "-") || strings.Contains(a, "/") || len(words) == 3 {
			break
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

type capWriter struct {
	w         io.Writer
	remaining int64
}

var errCapExceeded = errors.New("download is larger than the size cap")

func (c *capWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.remaining {
		return 0, errCapExceeded
	}
	c.remaining -= int64(len(p))
	return c.w.Write(p)
}

// lookup finds the newest unexpired artifact for sha that clears the floor.
// expired reports that artifacts for sha exist but all have expired; refused
// names each artifact for sha the floor turned away, and why.
func (c *ghClient) lookup(ctx context.Context, repo, prefix, sha string, f pullFloor) (a ghArtifact, run pulledRun, ok, expired bool, refused []string, err error) {
	name := prefix + sha
	stdout, stderr, err := c.run(ctx, "", "api", fmt.Sprintf("repos/%s/actions/artifacts?name=%s&per_page=100", repo, name))
	if err != nil {
		return ghArtifact{}, pulledRun{}, false, false, nil, ghAPIError(repo, stderr, err)
	}
	var resp struct {
		Artifacts []ghArtifact `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		return ghArtifact{}, pulledRun{}, false, false, nil, fmt.Errorf("could not read GitHub's artifact listing: %w", err)
	}
	var cands []ghArtifact
	for _, x := range resp.Artifacts {
		if x.Name != name {
			continue
		}
		if x.Expired {
			if strings.EqualFold(x.WorkflowRun.HeadSHA, sha) {
				expired = true
			}
			continue
		}
		// The name is chosen by the uploader; what GitHub records about the
		// run is what is trusted. See pullproof.go.
		if why := artifactFloor(x, sha, f); why != "" {
			refused = append(refused, fmt.Sprintf("artifact %d for %s: %s", x.ID, shortSHA(sha), why))
			continue
		}
		cands = append(cands, x)
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].CreatedAt > cands[j].CreatedAt })
	for _, x := range cands {
		r, err := c.workflowRun(ctx, repo, x.WorkflowRun.ID)
		if err != nil {
			return ghArtifact{}, pulledRun{}, false, expired, refused, err
		}
		if why := runFloor(r, x, f); why != "" {
			refused = append(refused, fmt.Sprintf("artifact %d for %s: %s", x.ID, shortSHA(sha), why))
			continue
		}
		return x, describeRun(r, x), true, expired, refused, nil
	}
	return ghArtifact{}, pulledRun{}, false, expired, refused, nil
}

// workflowRun reads the run an artifact names.
func (c *ghClient) workflowRun(ctx context.Context, repo string, id int64) (ghRun, error) {
	stdout, stderr, err := c.run(ctx, "", "api", fmt.Sprintf("repos/%s/actions/runs/%d", repo, id))
	if err != nil {
		return ghRun{}, ghAPIError(repo, stderr, err)
	}
	var r ghRun
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		return ghRun{}, fmt.Errorf("could not read GitHub's record of run %d: %w", id, err)
	}
	return r, nil
}

// floorFor reads the repository's id and default branch, which every
// artifact's run is checked against, and adds the pinned workflow.
func (c *ghClient) floorFor(ctx context.Context, repo, workflow string) (pullFloor, error) {
	stdout, stderr, err := c.run(ctx, "", "api", "repos/"+repo)
	if err != nil {
		return pullFloor{}, ghAPIError(repo, stderr, err)
	}
	var r struct {
		ID            int64  `json:"id"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		return pullFloor{}, fmt.Errorf("could not read GitHub's record of %s: %w", repo, err)
	}
	if r.ID == 0 || r.DefaultBranch == "" {
		return pullFloor{}, fmt.Errorf("GitHub did not state the id and default branch of %s", repo)
	}
	return pullFloor{RepoID: r.ID, DefaultBranch: r.DefaultBranch, Workflow: strings.TrimSpace(workflow)}, nil
}

func (c *ghClient) download(ctx context.Context, repo string, id int64, dst string) error {
	_, stderr, err := c.run(ctx, dst, "api", fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", repo, id))
	if err != nil {
		if errors.Is(err, errCapExceeded) || strings.Contains(err.Error(), errCapExceeded.Error()) {
			return fmt.Errorf("refusing the download: it is larger than the %s cap", humanBytes(maxArtifactDBBytes))
		}
		if strings.Contains(stderr, "410") || strings.Contains(strings.ToLower(stderr), "expired") {
			return errors.New("the index artifact has expired; re-run the CI index job, or run 'graphlume index' to build locally")
		}
		return ghAPIError(repo, stderr, err)
	}
	return nil
}

// ghAPIError turns a failed gh call into advice. Only the first line of gh's
// stderr is shown: it carries the HTTP status and message, never a credential.
func ghAPIError(repo, stderr string, err error) error {
	first := strings.TrimSpace(strings.SplitN(strings.TrimSpace(stderr), "\n", 2)[0])
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "gh auth login") || strings.Contains(lower, "http 401"):
		return errors.New("the GitHub CLI is not authorised; run 'gh auth login' (or 'gh auth refresh') and try again")
	case strings.Contains(lower, "http 404"):
		return fmt.Errorf("GitHub says %s was not found, or your gh login cannot read its Actions artifacts "+
			"(needs repo access and the 'repo' scope for private repositories): %s", repo, first)
	}
	if first == "" {
		first = err.Error()
	}
	return fmt.Errorf("gh api failed: %s", first)
}

var remoteRepo = regexp.MustCompile(`^(?:https?://(?:[^@/]+@)?|ssh://(?:[^@/]+@)?|[^@/\s]+@)([^/:]+)[:/](?:\d+/)?([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

// originRepo reads OWNER/NAME and the host from the origin remote.
func originRepo(ctx context.Context, root string) (repo, host string, err error) {
	out, err := gitOutput(ctx, root, "remote", "get-url", "origin")
	if err != nil {
		return "", "", errors.New("could not read the origin remote; pass --repo OWNER/NAME")
	}
	m := remoteRepo.FindStringSubmatch(strings.TrimSpace(out))
	if m == nil {
		return "", "", fmt.Errorf("could not read OWNER/NAME from the origin remote %q; pass --repo OWNER/NAME", strings.TrimSpace(out))
	}
	return m[2] + "/" + m[3], m[1], nil
}

// ------------------------------------------------------------ extraction

// extractIndexArtifact unpacks the downloaded zip into dir and returns its
// manifest after checking the database against it.
//
// The zip is hostile input. Only the two expected names are accepted, so a
// path with "..", an absolute path, a subdirectory, a symlink or any extra
// entry is refused rather than sanitised: nothing legitimate produces them.
// File contents are written to names this function chooses, never to a name
// taken from the archive, and the size caps are enforced on the bytes actually
// read, since the sizes a zip declares are the attacker's to state.
func extractIndexArtifact(zipPath, dir string) (*indexManifest, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("the downloaded artifact is not a valid zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	seen := map[string]bool{}
	for _, f := range zr.File {
		name := f.Name
		if name != indexArtifactDB && name != indexArtifactMani {
			return nil, fmt.Errorf("refusing the artifact: unexpected entry %q (only %s and %s are allowed)",
				name, indexArtifactDB, indexArtifactMani)
		}
		if seen[name] {
			return nil, fmt.Errorf("refusing the artifact: %q appears twice", name)
		}
		seen[name] = true
		if f.Mode()&os.ModeType != 0 || f.FileInfo().IsDir() {
			return nil, fmt.Errorf("refusing the artifact: %q is not a regular file", name)
		}
		limit := maxArtifactDBBytes
		if name == indexArtifactMani {
			limit = maxArtifactManifestBytes
		}
		if f.UncompressedSize64 > uint64(limit) { //nolint:gosec // limit is positive
			return nil, fmt.Errorf("refusing the artifact: %s declares a size over the %s cap", name, humanBytes(limit))
		}
		// name is one of two fixed file names (checked above), so it cannot leave dir.
		if err := extractEntry(f, filepath.Join(dir, name), limit); err != nil { //nolint:gosec // G305: see above
			return nil, err
		}
	}
	if !seen[indexArtifactDB] || !seen[indexArtifactMani] {
		return nil, fmt.Errorf("refusing the artifact: it must contain both %s and %s", indexArtifactDB, indexArtifactMani)
	}
	return checkExtractedArtifact(dir)
}

// checkExtractedArtifact reads the manifest of an unpacked artifact and checks
// index.db against the size and SHA-256 it states. It is shared by every way
// an artifact arrives: a downloaded zip and a snapshot archive.
func checkExtractedArtifact(dir string) (*indexManifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, indexArtifactMani)) //nolint:gosec // G304: a fixed name in the extraction directory
	if err != nil {
		return nil, err
	}
	var m indexManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("refusing the artifact: manifest.json is not valid: %w", err)
	}
	if m.Format != indexArtifactFormat {
		return nil, fmt.Errorf("refusing the artifact: its format is %q, this build reads %q — upgrade graphlume", m.Format, indexArtifactFormat)
	}
	if !fullSHA.MatchString(m.Commit) {
		return nil, errors.New("refusing the artifact: the manifest names no valid commit")
	}
	sum, size, err := hashFile(filepath.Join(dir, indexArtifactDB))
	if err != nil {
		return nil, err
	}
	if size != m.Size {
		return nil, fmt.Errorf("refusing the artifact: index.db is %d bytes but the manifest says %d", size, m.Size)
	}
	if !strings.EqualFold(sum, m.SHA256) {
		return nil, fmt.Errorf("refusing the artifact: SHA-256 mismatch (index.db is %s, the manifest says %s); the download is corrupt or was altered",
			shortSHA(sum), shortSHA(m.SHA256))
	}
	return &m, nil
}

func extractEntry(f *zip.File, dst string, limit int64) (err error) {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("read %s from the artifact: %w", f.Name, err)
	}
	defer func() { _ = rc.Close() }()
	out, err := os.OpenFile(filepath.Clean(dst), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	n, err := io.Copy(out, io.LimitReader(rc, limit+1))
	if err != nil {
		return fmt.Errorf("unpack %s: %w", f.Name, err)
	}
	if n > limit {
		return fmt.Errorf("refusing the artifact: %s expands past the %s cap", f.Name, humanBytes(limit))
	}
	return nil
}

// ---------------------------------------------------------- verification

// schemaMismatchError carries the typed store error so callers can still
// errors.As it, with advice worded for a download rather than a local index.
type schemaMismatchError struct {
	msg   string
	cause error
}

func (e *schemaMismatchError) Error() string { return e.msg }
func (e *schemaMismatchError) Unwrap() error { return e.cause }

// verifyIndexCandidate decides whether a downloaded database may be installed.
// The file is opened read-only throughout, and nothing here writes to it.
func verifyIndexCandidate(cmd *cobra.Command, path string, m *indexManifest) (registry.Counts, error) {
	ctx := cmd.Context()
	var zero registry.Counts

	db, err := openReadOnly(ctx, path)
	if err != nil {
		var newer *store.ErrSchemaNewer
		var older *store.ErrSchemaOutdated
		switch {
		case errors.As(err, &newer):
			return zero, &schemaMismatchError{cause: err, msg: fmt.Sprintf(
				"the downloaded index uses schema v%d, newer than this build's v%d: upgrade graphlume, "+
					"or run 'graphlume index' to build locally", newer.Found, newer.Latest)}
		case errors.As(err, &older):
			return zero, &schemaMismatchError{cause: err, msg: fmt.Sprintf(
				"the downloaded index uses schema v%d, older than this build's v%d: CI ran an older graphlume — "+
					"re-run it with this version, or run 'graphlume index' to build locally", older.Found, older.Wanted)}
		}
		return zero, fmt.Errorf("the downloaded index cannot be opened: %w", err)
	}
	defer func() { _ = db.Close() }()

	found, err := store.SchemaVersion(ctx, db.DB)
	if err != nil {
		return zero, err
	}
	if found != m.SchemaVersion {
		return zero, fmt.Errorf("refusing the artifact: the manifest says schema v%d but the database is v%d", m.SchemaVersion, found)
	}
	if err := checkSchemaObjects(ctx, db); err != nil {
		return zero, err
	}

	// integrity_check, not quick_check: this runs once per download, and it is
	// the one step that looks at index content for structural damage a
	// matching checksum cannot reveal (the checksum comes from the same zip).
	var verdict string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&verdict); err != nil {
		return zero, fmt.Errorf("the downloaded index failed its integrity check: %w", err)
	}
	if verdict != "ok" {
		return zero, fmt.Errorf("the downloaded index failed its integrity check: %s", verdict)
	}

	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return zero, fmt.Errorf("the downloaded index has no committed run: %w", err)
	}
	counts, err := reg.Counts(ctx, run.ID)
	if err != nil {
		return zero, err
	}
	// The manifest's checksum covers index.db only, so its commit is a claim
	// the database itself must back: an edited commit installed another
	// revision's index under a name it does not hold.
	if run.GitRevision != "" && m.Commit != "" && !sameCommit(run.GitRevision, m.Commit) {
		return zero, fmt.Errorf("refusing the artifact: the manifest says commit %s but the index was built at %s",
			shortSHA(m.Commit), shortSHA(run.GitRevision))
	}
	if counts.Files != m.Files || counts.Symbols != m.Symbols || counts.Edges != m.Edges {
		return zero, fmt.Errorf("refusing the artifact: the manifest says %d files, %d symbols, %d edges but the database holds %d, %d, %d",
			m.Files, m.Symbols, m.Edges, counts.Files, counts.Symbols, counts.Edges)
	}
	if err := checkStoredPaths(ctx, db); err != nil {
		return zero, err
	}
	_ = db.Close()

	// The same invariant gate as 'doctor --verify-index'.
	var bad []string
	for _, c := range verifyGraph(cmd, path) {
		if c.Status == "fail" {
			bad = append(bad, c.Name+": "+c.Detail)
		}
	}
	if len(bad) > 0 {
		return zero, fmt.Errorf("the downloaded index failed the graph invariants (%s); it was not installed — "+
			"run 'graphlume index' to build locally", strings.Join(bad, "; "))
	}
	return counts, nil
}

// admitIndexCandidate is the one gate a downloaded or unpacked index passes
// before installIndex: verifyIndexCandidate (read-only), then the symbol text
// and the stored file text redacted as every local write redacts them.
// Nothing is installed when any step fails, and the current index is not
// touched.
func admitIndexCandidate(cmd *cobra.Command, root, path string, m *indexManifest) (registry.Counts, error) {
	counts, err := verifyIndexCandidate(cmd, path, m)
	if err != nil {
		return counts, err
	}
	if err := checkArtifactCommitHere(cmd.Context(), root, m.Commit); err != nil {
		return registry.Counts{}, err
	}
	if err := redactCandidateSymbolText(cmd.Context(), path); err != nil {
		return registry.Counts{}, fmt.Errorf("the downloaded index could not be redacted, so it was not installed: %w", err)
	}
	if err := redactCandidateFileText(cmd.Context(), path); err != nil {
		return registry.Counts{}, fmt.Errorf("the downloaded index could not be redacted, so it was not installed: %w", err)
	}
	return counts, nil
}

// checkArtifactCommitHere refuses an index whose commit this repository
// does not hold. Every check before it is about the file; this one is about
// the checkout: another repository's snapshot passed them all, was installed
// as READY, and answered 'symbol' with that repository's code. A project
// that is not a git repository has nothing to check against.
func checkArtifactCommitHere(ctx context.Context, root, commit string) error {
	if commit == "" {
		return nil
	}
	repo, err := acquiregit.Open(root)
	if err != nil || !repo.IsRepo() {
		return nil //nolint:nilerr // not a git repository: nothing to check against
	}
	if _, err := repo.ResolveRevision(ctx, commit); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("refusing the artifact: it describes commit %s, which this repository does not hold. "+
			"It is another repository's index, or one built at a commit not fetched here yet "+
			"(fetch it, then try again); run 'graphlume index' to build locally", shortSHA(commit))
	}
	return nil
}

// sameCommit compares two commit ids, either of which may be abbreviated.
func sameCommit(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= 7 && strings.HasPrefix(b, a)
}

// maxStoredPathExamples bounds how many offending paths a refusal quotes.
const maxStoredPathExamples = 3

// checkStoredPaths refuses a candidate whose files.path is not a clean,
// relative, slash-separated path inside the repository. Every tool that reads
// an indexed file joins this value onto the checkout's root, so a pulled
// index naming "/etc/passwd" or "../../.ssh/id_rsa" would otherwise point
// those reads outside it. The indexer only ever writes the clean form, so a
// path in any other form did not come from it.
func checkStoredPaths(ctx context.Context, db *store.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT path FROM files`)
	if err != nil {
		return fmt.Errorf("the downloaded index's files cannot be read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var bad []string
	total := 0
	for rows.Next() {
		var p sql.NullString
		if err := rows.Scan(&p); err != nil {
			return fmt.Errorf("the downloaded index's files cannot be read: %w", err)
		}
		why := "NULL"
		if p.Valid {
			why = storedPathProblem(p.String)
		}
		if why == "" {
			continue
		}
		total++
		if len(bad) < maxStoredPathExamples {
			bad = append(bad, fmt.Sprintf("%q (%s)", p.String, why))
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("the downloaded index's files cannot be read: %w", err)
	}
	if total == 0 {
		return nil
	}
	return fmt.Errorf("refusing the artifact: %d files.path value(s) are not clean repository-relative paths, e.g. %s; "+
		"an index stores each file relative to the repository root with forward slashes, so this one was not written by graphlume "+
		"and was not installed — run 'graphlume index' to build locally", total, strings.Join(bad, ", "))
}

// storedPathProblem says what is wrong with an index path, or "" when it is a
// clean relative path inside the repository. Both separators are judged, so a
// path that is harmless on the machine that built it cannot climb out on the
// machine that pulls it (a backslash is a separator on Windows).
func storedPathProblem(p string) string {
	switch {
	case p == "" || p == ".":
		return "empty"
	case strings.ContainsRune(p, 0):
		return "NUL byte"
	case strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || filepath.IsAbs(p) || filepath.VolumeName(p) != "":
		return "absolute"
	case len(p) >= 2 && p[1] == ':' && ((p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z'):
		return "drive path"
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "climbs out with .."
		}
	}
	if path.Clean(p) != p {
		return "not clean"
	}
	return ""
}

// redactCandidateSymbolText rewrites symbols.signature and symbols.doc
// through security.RedactSymbolText, as every local write path does
// (registry write path; migration 0010's data step). A pulled index was
// written by another process, possibly an older or modified one, and is not
// trusted to have redacted. The scan is read-only; the candidate is opened
// for writing only when a row needs to change, and its log is checkpointed
// into the file before it is closed, since installIndex renames the file
// alone.
func redactCandidateSymbolText(ctx context.Context, path string) error {
	type change struct {
		id       int64
		sig, doc string
	}
	var changes []change
	err := func() error {
		db, err := openReadOnly(ctx, path)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		rows, err := db.QueryContext(ctx,
			`SELECT id, COALESCE(signature, ''), COALESCE(doc, '') FROM symbols
			  WHERE signature IS NOT NULL OR doc IS NOT NULL`)
		if err != nil {
			return fmt.Errorf("read symbol text: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c change
			var sig, doc string
			if err := rows.Scan(&c.id, &sig, &doc); err != nil {
				return fmt.Errorf("scan symbol text: %w", err)
			}
			c.sig, c.doc = security.RedactSymbolText(sig), security.RedactSymbolText(doc)
			if c.sig != sig || c.doc != doc {
				changes = append(changes, c)
			}
		}
		return rows.Err()
	}()
	if err != nil || len(changes) == 0 {
		return err
	}

	db, err := openWritableCurrent(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	w := db.Writer()
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx,
		`UPDATE symbols SET signature = NULLIF(?, ''), doc = NULLIF(?, '') WHERE id = ?`)
	if err != nil {
		return fmt.Errorf("prepare symbol text rewrite: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, c := range changes {
		if _, err := stmt.ExecContext(ctx, c.sig, c.doc, c.id); err != nil {
			return fmt.Errorf("rewrite symbol %d: %w", c.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return checkpointRedactedCandidate(ctx, db)
}

// checkpointRedactedCandidate folds the candidate's log into its file:
// installIndex renames the file alone.
func checkpointRedactedCandidate(ctx context.Context, db *store.DB) error {
	var busy, logFrames, checkpointed int
	if err := db.ScanWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`, nil, &busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpoint the redacted index: %w", err)
	}
	if busy != 0 {
		return errors.New("checkpoint the redacted index: the database was busy")
	}
	return nil
}

// redactCandidateFileText redacts every file's stored searchable text as the
// local indexer does before it stores it (pipeline newSearchText):
// security.RedactFile on files.path and the text, which suppresses a
// secret-bearing file such as .env whole and masks credentials line by line
// elsewhere, with the expanded identifiers recomputed from the result. The
// text is read from file_blobs and checked against its recorded SHA-256.
// files_fts and defs_fts are contentless, so a candidate's index could have
// been built from text other than what file_blobs serves (a credential a
// MATCH would still find); both are rebuilt from the redacted text of every
// file (registry.RebuildStoredFileText), not only of the files whose text
// changed.
func redactCandidateFileText(ctx context.Context, path string) error {
	var texts []registry.StoredFileText
	err := func() error {
		db, err := openReadOnly(ctx, path)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		texts, err = registry.New(db).StoredFileTexts(ctx, redactStoredFileText)
		return err
	}()
	if err != nil {
		return err
	}

	db, err := openWritableCurrent(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := registry.New(db).RebuildStoredFileText(ctx, texts); err != nil {
		return err
	}
	return checkpointRedactedCandidate(ctx, db)
}

// redactStoredFileText is the text the local indexer would have stored for a
// file whose stored text is text. A secret-bearing file is stored as
// security.SuppressedNotice of its content; that notice is kept as it is,
// since suppressing it again would describe the notice instead of the file.
func redactStoredFileText(path, text string) string {
	if security.IsSensitivePath(path) && isSuppressedNotice(path, text) {
		return text
	}
	out, _ := security.RedactFile(path, text)
	return out
}

// isSuppressedNotice reports whether text is exactly security.SuppressedNotice
// of path for some content: the notice varies only in its line and byte
// counts, so anything else in it fails the comparison.
func isSuppressedNotice(path, text string) bool {
	const counts = "0 lines, 0 bytes"
	tmpl := security.SuppressedNotice(path, "")
	i := strings.LastIndex(tmpl, counts)
	if i < 0 {
		return false
	}
	prefix, suffix := tmpl[:i], tmpl[i+len(counts):]
	if len(text) < len(prefix)+len(suffix) || !strings.HasPrefix(text, prefix) || !strings.HasSuffix(text, suffix) {
		return false
	}
	mid := text[len(prefix) : len(text)-len(suffix)]
	var lines, size int
	if _, err := fmt.Sscanf(mid, "%d lines, %d bytes", &lines, &size); err != nil {
		return false
	}
	return lines >= 0 && size >= 0 && fmt.Sprintf("%d lines, %d bytes", lines, size) == mid
}

// checkSchemaObjects refuses a database that carries schema objects this build
// does not create. The installed file is later opened for writing, and a
// trigger or view planted in it would run then, with this process's rights, so
// a read-only open during verification is not enough on its own.
//
// Tables and indexes only need to be known by name (an index set aside by an
// interrupted first index is reported by doctor, not refused here); triggers,
// views and virtual tables are executable and must match this build's text.
func checkSchemaObjects(ctx context.Context, db *store.DB) error {
	fresh, err := openMigratedMemory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = fresh.Close() }()
	want, err := schemaObjects(ctx, fresh)
	if err != nil {
		return err
	}
	have, err := schemaObjects(ctx, db)
	if err != nil {
		return err
	}
	for key, sqlText := range have {
		wantSQL, known := want[key]
		if !known {
			return fmt.Errorf("refusing the artifact: it contains %s, which this build does not create", key)
		}
		executable := strings.HasPrefix(key, "trigger ") || strings.HasPrefix(key, "view ") ||
			strings.Contains(strings.ToUpper(sqlText), "VIRTUAL")
		if executable && normSQL(sqlText) != normSQL(wantSQL) {
			return fmt.Errorf("refusing the artifact: %s differs from this build's definition", key)
		}
	}
	return nil
}

func normSQL(s string) string { return strings.Join(strings.Fields(s), " ") }

func schemaObjects(ctx context.Context, db *store.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT type, name, COALESCE(sql, '') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, fmt.Errorf("read the schema: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var typ, name, sqlText string
		if err := rows.Scan(&typ, &name, &sqlText); err != nil {
			return nil, err
		}
		out[typ+" "+name] = sqlText
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- install

// installingSuffix names the marker installIndex keeps beside the index while
// it swaps the files. Only with it present does index.db.bak mean an install
// was cut off; without it, .bak is a finished install's recovery copy.
const installingSuffix = ".installing"

// installIndex moves a verified database into place. The invariants and
// notes the new one arrived with are dropped, and the old index's are carried
// into it first. The old index, if any, is
// kept as index.db.bak, put back if the rename fails, and otherwise kept
// until the next successful index as a recovery copy, so a failed pull never
// leaves the project without an index. The project is without index.db only
// between two renames, and only then is index.db.installing present; a
// process killed there leaves the marker and index.db.bak, and the next
// command puts the backup back (restoreInterruptedInstall). A .bak without the
// marker is a finished install's recovery copy and is never put back.
func installIndex(ctx context.Context, candidate, dbPath string) error {
	bak := dbPath + ".bak"
	marker := dbPath + installingSuffix
	// Checked by the caller; stamped as this machine's before the old index
	// is moved, so the stamp's SQLite open and write are not inside the
	// window without an index, and a failure leaves the current one untouched.
	if err := stampIndexFile(ctx, candidate); err != nil {
		return fmt.Errorf("stamp the index: %w", err)
	}
	// Invariants and notes in a pulled index were written on another machine
	// (VACUUM INTO exports every table): they are dropped, and only this
	// machine's are carried in.
	if err := clearCandidateHumanRows(ctx, candidate); err != nil {
		return err
	}
	hadOld := fileExists(dbPath)
	if hadOld {
		// Invariants and notes are written by people and their agents and no
		// rebuild recreates them: they go into the candidate before it
		// replaces the old one.
		if _, err := carryIntoCandidate(ctx, dbPath, candidate); err != nil {
			return err
		}
		// Fold the old index's -wal into it first so the backup is the whole
		// index. Best effort: a damaged old index is being replaced anyway.
		checkpointForBackup(ctx, dbPath)
		_ = os.Remove(bak)
		// The marker goes down before the old index moves, so a kill between
		// the two renames is recognisable as one.
		if err := safefile.WriteNoFollow(marker, nil, 0o600); err != nil {
			return fmt.Errorf("mark the install: %w", err)
		}
		if err := os.Rename(dbPath, bak); err != nil {
			_ = os.Remove(marker)
			if fileInUse(err) {
				return fmt.Errorf("set the existing index aside: another process has %s open; "+
					"close running graphlume processes (serve, watch, the UI) and try again: %w", dbPath, err)
			}
			return fmt.Errorf("set the existing index aside: %w", err)
		}
	}
	// A -wal or -shm left from the old index must not be paired with the new
	// file: SQLite would replay the old log into it.
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.Rename(candidate, dbPath); err != nil {
		if hadOld {
			if os.Rename(bak, dbPath) == nil {
				_ = os.Remove(marker)
			}
		}
		return fmt.Errorf("install the index: %w", err)
	}
	// Installed: from here index.db.bak is a recovery copy, not an
	// interrupted install.
	_ = os.Remove(marker)
	_ = os.Remove(candidate + "-wal")
	_ = os.Remove(candidate + "-shm")
	// index.db.bak stays until the next successful index (dropRecoveryCopies),
	// so a pulled index that turns out wrong can still be undone.
	if err := forgetLegacyIndex(ctx, dbPath); err != nil {
		return fmt.Errorf("installed the index, but could not record that it is stamped: %w", err)
	}
	return nil
}

// restoreInterruptedInstall puts index.db.bak back as the index when an
// install was cut off between its two renames (a kill, a crash): the
// index.db.installing marker is there, index.db is missing and the backup is
// there. Without it every command would report no index while the old one sat
// beside it. Without the marker a .bak is a finished install's recovery copy
// and is left alone, so an index.db removed later (by hand, or by a failed
// init --force) never brings back the pre-pull index. reindex.lock is taken
// without waiting, so an install still under way, which holds it, is left
// alone; a marker found with no install running and nothing to put back is
// stale and removed.
func restoreInterruptedInstall(dbPath string) error {
	bak := dbPath + ".bak"
	marker := dbPath + installingSuffix
	if !fileExists(marker) {
		return nil
	}
	dir := filepath.Dir(dbPath)
	if refuseLinkedIndexDir(dir) != nil || refuseTrackedIndexDirAt(dir) != nil {
		return nil // refused by the command that uses the index
	}
	lock, err := lockfile.TryLock(filepath.Join(dir, "reindex.lock"))
	if err != nil {
		return nil //nolint:nilerr // held: an install or another writer is under way
	}
	defer func() { _ = lock.Unlock() }()
	if !fileExists(marker) {
		return nil
	}
	if fileExists(dbPath) || !fileExists(bak) {
		// No install holds the lock, so the marker is left from one that
		// finished its renames or never started them.
		_ = os.Remove(marker)
		return nil
	}
	if err := os.Rename(bak, dbPath); err != nil {
		if fileInUse(err) {
			return fmt.Errorf("put back the index an interrupted install left as %s: another process has it open; "+
				"close running graphlume processes and try again: %w", bak, err)
		}
		return fmt.Errorf("put back the index an interrupted install left as %s: %w", bak, err)
	}
	_ = os.Remove(marker)
	return nil
}

// fileInUse reports a rename Windows refused because another process holds
// the file open (ERROR_SHARING_VIOLATION, or ERROR_ACCESS_DENIED for a file
// opened without FILE_SHARE_DELETE, as SQLite opens its database).
func fileInUse(err error) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 32 || errno == 5)
}
