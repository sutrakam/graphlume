package cli

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/spf13/cobra"
)

// scipArtifactPrefix names the artifact the Action's upload-scip input
// uploads: graphlume-scip-<commit sha>.
const scipArtifactPrefix = "graphlume-scip-"

// scipArtifactEntry is the only shape an entry of a pulled artifact may have:
// a flat file name ending in .scip or .key.
var scipArtifactEntry = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.(scip|key)$`)

// maxSCIPArtifactBytes caps a pulled artifact's unpacked size, all entries
// together; a variable so the tests can lower it.
var maxSCIPArtifactBytes int64 = 4 << 30

type scipPullReport struct {
	Commit string `json:"commit,omitempty"`
	// CommitsBehind is how many first-parent commits behind HEAD the pulled
	// artifact's commit is: 0 for HEAD itself. Absent when it is unknown, for
	// an artifact imported --from a directory.
	CommitsBehind *int                    `json:"commits_behind,omitempty"`
	ArtifactID    int64                   `json:"artifact_id,omitempty"`
	Run           *pulledRun              `json:"run,omitempty"`
	Refused       []string                `json:"refused,omitempty"`
	Indexes       []pipeline.PulledImport `json:"indexes"`
	// Attested reports that the artifact's attestation verified;
	// AttestationNote says why it did not.
	Attested        bool   `json:"attested"`
	AttestationNote string `json:"attestation_note,omitempty"`
}

// matched records the artifact found for commit, behind commits back from
// HEAD.
func (r *scipPullReport) matched(commit string, behind int, artifactID int64) {
	r.Commit, r.ArtifactID = commit, artifactID
	r.CommitsBehind = &behind
}

func newSCIPPullCmd(g *Global) *cobra.Command {
	var (
		commit   string
		repo     string
		from     string
		lookback int
		workflow string

		attestation string
	)
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Import the compiler indexes CI built, for the files that have not changed",
		Long: `Downloads the compiler indexes CI built for a commit (the Actions artifact
graphlume-scip-<sha>, uploaded by the GraphLume Action's upload-scip input) and
imports them as compiler-proven relationships, without running an indexer here.

Nothing is taken on trust. Beside each index CI records the content hash of
every source file the indexer read. A document is imported only when the file
in this index has that hash now; the others are left out, so an edited file is
never described by CI's positions. An index none of whose files is unchanged is
not read, and reports stale_artifact. When every source file of a project is
unchanged and the indexer version is the one this machine would run, the next
'graphlume resolve' uses CI's index instead of running the indexer. The artifact
is used only when the run that uploaded it clears the same check as 'index pull'
(a successful push, schedule or workflow_dispatch run of the default branch, for
that commit, with a matching digest), and, when gh 2.67+ and GitHub can attest
(public repositories, GitHub Enterprise Cloud), the artifact's attestation must
name that run (--attestation, default auto; required refuses an unattested one).

It uses your own GitHub CLI login ('gh auth login' once); graphlume never reads
or prints the token. The default commit is HEAD, then up to --lookback earlier
first-parent commits. --from imports an artifact you already downloaded and
unpacked, with no network at all.

  graphlume scip pull
  graphlume scip pull --from ./graphlume-scip`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			mode, err := parseAttestMode(attestation)
			if err != nil {
				return err
			}
			if from != "" && mode == attestRequired {
				return fmt.Errorf("%w: --from imports a local directory, which has no attestation to check; use --attestation auto or off", errInvalidArgument)
			}
			root := g.Config().RepoRoot
			dbPath := g.DBPath()
			if !fileExists(dbPath) {
				return classed(errNotIndexed, fmt.Errorf("no index at %s — run 'graphlume index' first: a pulled index is matched against it", dbPath))
			}
			rep := &scipPullReport{}
			var (
				repoName string
				pr       pulledRun
				att      attestResult
			)
			stage, err := os.MkdirTemp(filepath.Dir(dbPath), ".scip-pull-")
			if err != nil {
				return err
			}
			defer func() { _ = os.RemoveAll(stage) }()
			files := filepath.Join(stage, "x")
			if err := os.Mkdir(files, 0o700); err != nil {
				return err
			}

			if from != "" {
				if err := copySCIPArtifactDir(from, files); err != nil {
					return err
				}
			} else {
				if lookback < 0 {
					return fmt.Errorf("%w: --lookback must not be negative", errInvalidArgument)
				}
				if err := refuseIfDownloadsForbidden(g, "graphlume scip pull"); err != nil {
					return err
				}
				steps := newBusySteps(cmd.OutOrStdout(), g)
				defer steps.stop()
				steps.step("Checking the GitHub CLI sign-in")
				gh, err := newGHClient(ctx)
				if err != nil {
					return err
				}
				r := repo
				if r == "" {
					if r, gh.host, err = originRepo(ctx, root); err != nil {
						return err
					}
				} else if !regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`).MatchString(r) {
					return fmt.Errorf("%w: --repo %q: want OWNER/NAME", errInvalidArgument, r)
				}
				want, history, err := resolvePullCommit(ctx, root, commit, lookback)
				if err != nil {
					return err
				}
				wf := workflow
				if wf == "" {
					wf = g.Config().PullWorkflow
				}
				floor, err := gh.floorFor(ctx, r, wf)
				if err != nil {
					return err
				}
				steps.step("Finding CI's compiler indexes for " + shortSHA(want) + " in " + r)
				match, err := findArtifact(ctx, gh, r, scipArtifactPrefix, want, history, floor)
				if err != nil {
					return err
				}
				if !match.Found {
					if len(match.Refused) > 0 {
						return fmt.Errorf("refusing every compiler index artifact found in %s: %s; 'graphlume resolve' builds them here",
							r, strings.Join(match.Refused, "; "))
					}
					why := "CI has not uploaded one (see the upload-scip input of the GraphLume action)"
					if match.Expired {
						why = "it has expired"
					}
					return fmt.Errorf("no compiler index artifact %s%s in %s, nor for the %d earlier first-parent commits: %s; "+
						"'graphlume resolve' builds them here", scipArtifactPrefix, shortSHA(want), r, len(history), why)
				}
				repoName = r
				rep.matched(want, match.Behind, match.Art.ID)
				rep.Run, rep.Refused = &match.Run, match.Refused
				if match.Behind > 0 {
					rep.Commit = history[match.Behind-1]
				}
				zipPath := filepath.Join(stage, "artifact.zip")
				steps.step("Downloading the compiler indexes")
				if err := gh.download(ctx, r, match.Art.ID, zipPath); err != nil {
					return err
				}
				if err := checkZipDigest(zipPath, match.Art.Digest); err != nil {
					return err
				}
				steps.step("Checking the artifact's attestation")
				att, err = verifyAttestation(ctx, gh.runner(), attestInput{
					Mode: mode, File: zipPath, Repo: r,
					WorkflowPath: match.Run.Workflow, Branch: match.Run.Branch, Commit: rep.Commit,
				})
				if err != nil {
					return err
				}
				pr = match.Run
				rep.Attested, rep.AttestationNote = att.Attested, att.Note
				if err := extractSCIPArtifact(zipPath, files); err != nil {
					return err
				}
				steps.stop()
			}

			unlock, err := lockIndex(ctx, dbPath)
			if err != nil {
				return err
			}
			defer unlock()
			pulled, err := pipeline.PulledCacheDir(root)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(pulled), 0o700); err != nil {
				return err
			}
			if err := os.RemoveAll(pulled); err != nil {
				return err
			}
			if err := os.Rename(files, pulled); err != nil {
				return fmt.Errorf("place the pulled indexes: %w", err)
			}

			db, err := openWritable(ctx, g, dbPath)
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			run, err := reg.CurrentRun(ctx)
			if err != nil {
				return err
			}
			// The import writes the committed run's edges in place; moving its
			// mutation sequence when it ends, failed or not, makes a running
			// serve reload its CSR snapshot and hub limits.
			defer reg.MarkMutated(ctx, run.ID)
			if err := reg.MarkFileRollupStale(ctx, run.ID); err != nil {
				return err
			}
			stopImport := busy(cmd.OutOrStdout(), g, "Importing the compiler indexes")
			rep.Indexes, err = pipeline.ImportPulled(ctx, reg, run.ID, root)
			if err == nil {
				err = reg.RefreshRunStats(ctx, run.ID)
			}
			if err == nil {
				err = reg.RefreshFileRollup(ctx, run.ID)
			}
			stopImport()
			if err != nil {
				return err
			}
			if rep.Indexes == nil {
				rep.Indexes = []pipeline.PulledImport{}
			}
			prec := proofsource.Record{Origin: proofsource.OriginSCIPPull, Repo: repoName, Commit: rep.Commit,
				ArtifactID: rep.ArtifactID, RunID: pr.RunID, RunPath: pr.Workflow, Event: pr.Event, Branch: pr.Branch,
				Digest: pr.Digest, Attested: att.Attested, AttestNote: att.Note, GHVersion: att.GHVersion, PulledUnix: time.Now().Unix()}
			if from != "" {
				prec.AttestNote = "imported from a local directory (--from); no CI run was checked"
			}
			if err := proofsource.Save(filepath.Dir(dbPath), prec); err != nil {
				return fmt.Errorf("the compiler indexes are imported, but where they came from could not be recorded: %w", err)
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			w := cmd.OutOrStdout()
			if rep.Commit != "" {
				_, _ = fmt.Fprintf(w, "%sPulled CI's compiler indexes for %s", donePrefix(w), shortSHA(rep.Commit))
				if rep.CommitsBehind != nil && *rep.CommitsBehind > 0 {
					_, _ = fmt.Fprintf(w, " (%d %s behind HEAD)", *rep.CommitsBehind, plural(*rep.CommitsBehind, "commit", "commits"))
				}
				_, _ = fmt.Fprintln(w, ".")
			}
			if rep.Attested {
				_, _ = fmt.Fprintf(w, "Attested: the artifact's build provenance names this repository's workflow run %d.\n", pr.RunID)
			} else if rep.AttestationNote != "" {
				_, _ = fmt.Fprintf(w, "Not attested: %s.\n", rep.AttestationNote)
			}
			if len(rep.Indexes) == 0 {
				_, _ = fmt.Fprintln(w, "The artifact holds no compiler index.")
			}
			for _, pi := range rep.Indexes {
				switch {
				case pi.Code != "":
					_, _ = fmt.Fprintf(w, "  %s (%s): not imported, %s: %s\n", pi.Dir, pi.Language, pi.Code, pi.Detail)
				default:
					_, _ = fmt.Fprintf(w, "  %s (%s): %d of %d files unchanged and imported; %d new, %d upgraded to exact\n",
						pi.Dir, pi.Language, pi.Matched, pi.Documents, pi.Import.Edges.Inserted, pi.Import.Edges.Upgraded)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&commit, "commit", "", "commit to fetch the indexes for (default: HEAD)")
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repository as OWNER/NAME (default: the origin remote)")
	cmd.Flags().StringVar(&from, "from", "", "import an artifact already downloaded and unpacked in this directory, without GitHub")
	cmd.Flags().IntVar(&lookback, "lookback", defaultPullLookback, "how many earlier first-parent commits to search when the commit has none")
	cmd.Flags().StringVar(&attestation, "attestation", "auto", "check the artifact's build-provenance attestation: auto (when gh 2.67+ and GitHub support it), required, or off")
	cmd.Flags().StringVar(&workflow, "workflow", "", "accept only artifacts uploaded by this workflow file (default: pull.workflow in user config, else any workflow on the default branch)")
	return cmd
}

// extractSCIPArtifact unpacks a downloaded artifact into dir. The zip is
// hostile input: only flat .scip and .key names are accepted, each once, as
// regular files, within the size cap counted on the bytes actually read.
func extractSCIPArtifact(zipPath, dir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("the downloaded artifact is not a valid zip: %w", err)
	}
	defer func() { _ = zr.Close() }()
	seen := map[string]bool{}
	remaining := maxSCIPArtifactBytes
	for _, f := range zr.File {
		if err := checkSCIPEntry(f.Name, seen, f.Mode()&os.ModeType == 0 && !f.FileInfo().IsDir()); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("read %s from the artifact: %w", f.Name, err)
		}
		n, err := writeCapped(rc, filepath.Join(dir, f.Name), remaining) //nolint:gosec // G305: the name is a flat file name (checkSCIPEntry)
		_ = rc.Close()
		if err != nil {
			return err
		}
		remaining -= n
	}
	return checkSCIPPairs(seen)
}

// copySCIPArtifactDir copies an unpacked artifact from src into dir, by the
// same rules as extractSCIPArtifact; anything but its .scip and .key files is
// ignored, since a directory a person downloaded into may hold other files.
func copySCIPArtifactDir(src, dir string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("--from %s: %w", src, err)
	}
	seen := map[string]bool{}
	remaining := maxSCIPArtifactBytes
	for _, e := range entries {
		if !scipArtifactEntry.MatchString(e.Name()) {
			continue
		}
		if err := checkSCIPEntry(e.Name(), seen, e.Type().IsRegular()); err != nil {
			return err
		}
		in, err := os.Open(filepath.Join(src, e.Name())) //nolint:gosec // G304: a regular file in the directory the user named
		if err != nil {
			return err
		}
		n, err := writeCapped(in, filepath.Join(dir, e.Name()), remaining)
		_ = in.Close()
		if err != nil {
			return err
		}
		remaining -= n
	}
	if len(seen) == 0 {
		return fmt.Errorf("--from %s holds no .scip or .key files", src)
	}
	return checkSCIPPairs(seen)
}

func checkSCIPEntry(name string, seen map[string]bool, regular bool) error {
	if !scipArtifactEntry.MatchString(name) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("refusing the artifact: unexpected entry %q (only flat .scip and .key files)", name)
	}
	if seen[name] {
		return fmt.Errorf("refusing the artifact: %q appears twice", name)
	}
	if !regular {
		return fmt.Errorf("refusing the artifact: %q is not a regular file", name)
	}
	seen[name] = true
	return nil
}

// checkSCIPPairs requires every index to come with its sidecar and every
// sidecar with its index: one without the other cannot be checked.
func checkSCIPPairs(seen map[string]bool) error {
	for name := range seen {
		base := strings.TrimSuffix(strings.TrimSuffix(name, ".scip"), ".key")
		if !seen[base+".scip"] || !seen[base+".key"] {
			return fmt.Errorf("refusing the artifact: %s.scip and %s.key must come together", base, base)
		}
	}
	return nil
}

func writeCapped(r io.Reader, dst string, limit int64) (int64, error) {
	out, err := os.OpenFile(filepath.Clean(dst), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(r, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, errors.New("refusing the artifact: it expands past the " + humanBytes(maxSCIPArtifactBytes) + " cap")
	}
	return n, nil
}
