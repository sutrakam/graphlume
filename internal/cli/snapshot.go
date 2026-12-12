package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/dx"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
)

// A snapshot is an index artifact (the index.db and manifest.json that
// `index export` writes) in one file, for moving an index by hand: to a CI
// cache, or to another workstation. It is taken and installed exactly as an
// artifact is: VACUUM INTO under the index lock on the way out; the same
// manifest, schema, integrity and graph checks, then an atomic swap under the
// index lock, on the way in. Nothing here touches the network.

const defaultSnapshotName = "snapshot.tar.gz"

func newSnapshotCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Pack the index into one verified file, or install one",
		Long: `Packs the committed index into a single file and installs such a file,
for warming a CI cache or setting up another workstation without indexing.

  graphlume snapshot pack --out /tmp/index.tar.gz
  graphlume snapshot pull --from /tmp/index.tar.gz

A snapshot is the artifact 'graphlume index export' writes (index.db and
manifest.json) in a gzip-compressed tar, with its SHA-256 in FILE.sha256.
Nothing is downloaded: pull reads a local file only.`,
	}
	cmd.AddCommand(newSnapshotPackCmd(g), newSnapshotPullCmd(g))
	return cmd
}

type snapshotPackReport struct {
	Path          string `json:"path"`
	SHA256        string `json:"sha256"`
	Commit        string `json:"commit"`
	Dirty         bool   `json:"dirty,omitempty"`
	SchemaVersion int    `json:"index_schema_version"`
	Files         int64  `json:"files"`
	Symbols       int64  `json:"symbols"`
	Edges         int64  `json:"edges"`
}

func newSnapshotPackCmd(g *Global) *cobra.Command {
	var (
		out        string
		allowDirty bool
	)
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Write the committed index to one compressed, checksummed file",
		Long: `Writes the committed index to a gzip-compressed tar (default
.graphlume/` + defaultSnapshotName + `) and its SHA-256 to FILE.sha256.

The database is copied with SQLite's VACUUM INTO while holding the index lock,
so a running indexer cannot tear it and the live -wal file is never copied raw.
The manifest inside records the git commit and schema version it describes.

Like 'index export', pack refuses a working tree with uncommitted changes, or
an index built at another commit; --allow-dirty overrides both and records
"dirty": true.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep, err := packSnapshot(cmd, g, out, allowDirty)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), donePrefix(cmd.OutOrStdout())+
				"Packed the index at %s into %s (%d files, %d symbols, %d edges, schema v%d)\nSHA-256: %s (also in %s)\n",
				shortSHA(rep.Commit), rep.Path, rep.Files, rep.Symbols, rep.Edges, rep.SchemaVersion,
				rep.SHA256, filepath.Base(rep.Path)+dx.ChecksumSuffix)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "file to write (default .graphlume/"+defaultSnapshotName+")")
	cmd.Flags().BoolVar(&allowDirty, "allow-dirty", false,
		"pack even when the working tree has uncommitted changes or the index was built at another commit (recorded as dirty)")
	return cmd
}

// packArchive writes the staged snapshot files to one archive. A var so a
// test can check what is held while it runs.
var packArchive = dx.PackSnapshot

func packSnapshot(cmd *cobra.Command, g *Global, out string, allowDirty bool) (*snapshotPackReport, error) {
	ctx := cmd.Context()
	dbPath := g.DBPath()
	if !fileExists(dbPath) {
		return nil, classed(errNotIndexed, fmt.Errorf("no index at %s — run 'graphlume index' first", dbPath))
	}
	if out == "" {
		out = filepath.Join(filepath.Dir(dbPath), defaultSnapshotName)
	}
	indexDir := filepath.Dir(dbPath)

	// The lock keeps an indexer from writing while the copy is taken: VACUUM
	// INTO reads one transaction, but an index pass commits in batches, and a
	// snapshot taken between them would carry a half-built run.
	// Only the copy needs it: the archive is written from the staged copy,
	// after the lock is released, so writers do not wait out the gzip of a
	// database that can be gigabytes.
	stage, err := os.MkdirTemp(indexDir, ".snapshot-pack-") // 0700
	if err != nil {
		return nil, fmt.Errorf("create a staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	stopPack := busy(cmd.OutOrStdout(), g, "Packing the index into a snapshot")
	defer stopPack()
	m, err := exportIndexArtifact(ctx, g, stage, allowDirty)
	unlock()
	if err != nil {
		return nil, err
	}
	sum, err := packArchive(stage, []string{indexArtifactMani, indexArtifactDB}, out)
	if err != nil {
		return nil, err
	}
	return &snapshotPackReport{
		Path: out, SHA256: sum, Commit: m.Commit, Dirty: m.Dirty, SchemaVersion: m.SchemaVersion,
		Files: m.Files, Symbols: m.Symbols, Edges: m.Edges,
	}, nil
}

type snapshotPullReport struct {
	From            string `json:"from"`
	IndexPath       string `json:"index_path"`
	Commit          string `json:"commit"`
	Head            string `json:"head,omitempty"`
	SchemaVersion   int    `json:"index_schema_version"`
	Files           int64  `json:"files"`
	Symbols         int64  `json:"symbols"`
	Edges           int64  `json:"edges"`
	ReplacedExisted bool   `json:"replaced_existing"`
	Updated         bool   `json:"updated"`
}

func newSnapshotPullCmd(g *Global) *cobra.Command {
	var (
		from   string
		sha    string
		force  bool
		update bool
	)
	cmd := &cobra.Command{
		Use:   "pull --from FILE",
		Short: "Verify a snapshot file and install it as this project's index",
		Long: `Installs a snapshot written by 'graphlume snapshot pack'. Only a local file is
read; nothing is downloaded.

The file is untrusted. Before anything is installed: (1) its SHA-256 must match
--sha, or FILE.sha256 when --sha is not given (there is no way to skip this);
(2) it may contain only index.db and manifest.json, as regular files, within
the size caps (index.db at most 4 GiB, the manifest 1 MiB, enforced on the
bytes decompressed); (3) index.db must match the SHA-256 and size in the
manifest; (4) it must open read-only at exactly this build's schema version,
with no tables, triggers or views this build does not create; (5) it must pass
PRAGMA integrity_check and the graph invariants 'doctor --verify-index' runs.

It is unpacked into a staging directory, and only a snapshot that passes every
check is swapped in, under the index lock, so a corrupt or oversized file
leaves the current index untouched. An existing index is replaced only with
--force; it is kept as index.db.bak until the new one is in place.

Run 'graphlume index' afterwards (or pass --update) to catch up with commits
made since the snapshot; only the files that changed are indexed again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep, err := pullSnapshot(cmd, g, from, sha, force)
			if err != nil {
				return err
			}
			if err := proofsource.Save(filepath.Dir(g.DBPath()), proofsource.Record{
				Origin: proofsource.OriginSnapshot, Commit: rep.Commit, PulledUnix: time.Now().Unix(),
			}); err != nil {
				return fmt.Errorf("the snapshot is installed, but its provenance could not be recorded: %w", err)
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
			_, _ = fmt.Fprintf(w, "%sInstalled the snapshot of %s at %s (%d files, %d symbols, %d edges, schema v%d)\n",
				donePrefix(w), shortSHA(rep.Commit), rep.IndexPath, rep.Files, rep.Symbols, rep.Edges, rep.SchemaVersion)
			if !rep.Updated && rep.Head != "" && rep.Head != rep.Commit {
				if colorSupported(w) {
					_, _ = fmt.Fprintf(w, "HEAD is %s.\n", shortSHA(rep.Head))
					nextStepLine(w, "Catch up:", "graphlume index")
				} else {
					_, _ = fmt.Fprintf(w, "HEAD is %s; run 'graphlume index' to catch up incrementally.\n", shortSHA(rep.Head))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "snapshot file to install (required)")
	cmd.Flags().StringVar(&sha, "sha", "", "expected SHA-256 of the file (default: read from FILE.sha256)")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing index (kept as index.db.bak until the new one is installed)")
	cmd.Flags().BoolVar(&update, "update", false, "after installing, run an incremental 'graphlume index' to catch up with the working tree")
	return cmd
}

func pullSnapshot(cmd *cobra.Command, g *Global, from, sha string, force bool) (*snapshotPullReport, error) {
	ctx := cmd.Context()
	if from == "" {
		return nil, fmt.Errorf("%w: --from FILE is required (a snapshot written by 'graphlume snapshot pack')", errInvalidArgument)
	}
	fi, err := os.Stat(from)
	if err != nil {
		return nil, fmt.Errorf("read the snapshot: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", errInvalidArgument, from)
	}
	want := sha
	if want == "" {
		want, err = dx.ReadChecksumFile(from + dx.ChecksumSuffix)
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("refusing the snapshot: no checksum to verify it against; pass --sha, or keep %s next to it",
				filepath.Base(from)+dx.ChecksumSuffix)
		}
		if err != nil {
			return nil, fmt.Errorf("refusing the snapshot: %w", err)
		}
	}

	dbPath := g.DBPath()
	// Refuse before any work: nobody should wait for a multi-gigabyte check
	// only to be told the index they already have is in the way.
	if fileExists(dbPath) && !force {
		return nil, fmt.Errorf("an index already exists at %s; pass --force to replace it "+
			"(the current one is kept as %s until the new one is installed)", dbPath, filepath.Base(dbPath)+".bak")
	}

	stageParent := filepath.Dir(dbPath)
	if err := os.MkdirAll(stageParent, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", stageParent, err)
	}
	if err := writeIfAbsent(filepath.Join(stageParent, ".gitignore"), "*\n"); err != nil {
		return nil, err
	}
	// Staged inside the index directory so the final rename never crosses a
	// file system, which would turn the atomic swap into a copy.
	stage, err := os.MkdirTemp(stageParent, ".snapshot-pull-") // 0700
	if err != nil {
		return nil, fmt.Errorf("create a staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	// The checksum is verified on a private copy and the copy is what is
	// unpacked, so the file cannot change between the check and the use.
	archive := filepath.Join(stage, "snapshot.tar.gz")
	steps := newBusySteps(cmd.OutOrStdout(), g)
	defer steps.stop()
	steps.step("Copying and checking the snapshot's SHA-256")
	if err := copyCapped(from, archive, maxArtifactDBBytes+maxArtifactManifestBytes+(1<<20)); err != nil {
		return nil, err
	}
	if err := dx.VerifySnapshotChecksum(archive, want); err != nil {
		return nil, fmt.Errorf("refusing the snapshot: %w", err)
	}
	extractDir := filepath.Join(stage, "x")
	steps.step("Unpacking and verifying the index")
	if err := os.Mkdir(extractDir, 0o700); err != nil {
		return nil, err
	}
	af, err := os.Open(filepath.Clean(archive))
	if err != nil {
		return nil, err
	}
	err = dx.ExtractSnapshot(af, extractDir, map[string]int64{
		indexArtifactDB:   maxArtifactDBBytes,
		indexArtifactMani: maxArtifactManifestBytes,
	})
	_ = af.Close()
	if err != nil {
		return nil, fmt.Errorf("refusing the snapshot: %w", err)
	}
	m, err := checkExtractedArtifact(extractDir)
	if err != nil {
		return nil, err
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
	if replaced && !force {
		return nil, fmt.Errorf("an index appeared at %s while the snapshot was checked; pass --force to replace it", dbPath)
	}
	steps.step("Installing the index")
	if err := installIndex(ctx, candidate, dbPath); err != nil {
		return nil, err
	}
	steps.stop()
	return &snapshotPullReport{
		From: from, IndexPath: dbPath, Commit: m.Commit, Head: headRevision(ctx, g.Config().RepoRoot),
		SchemaVersion: m.SchemaVersion, Files: counts.Files, Symbols: counts.Symbols, Edges: counts.Edges,
		ReplacedExisted: replaced,
	}, nil
}

// copyCapped copies src to a new file dst, refusing a source larger than
// limit bytes.
func copyCapped(src, dst string, limit int64) (err error) {
	in, err := os.Open(filepath.Clean(src))
	if err != nil {
		return fmt.Errorf("read the snapshot: %w", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(filepath.Clean(dst), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err := io.Copy(&capWriter{w: out, remaining: limit}, in); err != nil {
		if errors.Is(err, errCapExceeded) {
			return fmt.Errorf("refusing the snapshot: it is larger than the %s cap", humanBytes(limit))
		}
		return fmt.Errorf("read the snapshot: %w", err)
	}
	return nil
}
