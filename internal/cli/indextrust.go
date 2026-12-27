package cli

import (
	"bytes"
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/parsecache"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/sharedstore"
	"github.com/sutrakam/graphlume/internal/store"
)

// An index this machine did not build is not read.
//
// A repository can commit its own .graphlume/index.db (git add -f past the
// directory's .gitignore). After a clone it would otherwise be served as is:
// files that do not exist, relationships marked exact that no compiler
// proved, text that was never redacted. None of the checks a pulled snapshot
// passes apply to a file that is simply there.
//
// So every index GraphLume creates is stamped (store/stamp.go) with an
// HMAC under a key that never leaves the machine (indexTrustKeyFile), and
// every door to a project index in this package (opendb.go) checks the stamp:
//
//   - a valid stamp: the index is read.
//   - no valid stamp, and the index is one an earlier GraphLume built on
//     this machine (isLegacyIndex): it is put through the checks a pulled
//     snapshot passes, once, and stamped when it passes.
//   - otherwise it is foreign. A command that builds the index (index, watch,
//     init) sets it aside and builds a new one from the source, so no row of
//     it survives; every other command refuses it and says why.
//
// 'snapshot pull' and 'index pull' install an index after their own checks
// and stamp it (installIndex). Exports drop the stamp from the copy.

// indexTrustKeyFile and indexTrustLegacyFile are kept in the per-user state
// directory, ~/.graphlume.
const (
	indexTrustKeyFile    = "index-trust.key"
	indexTrustLegacyFile = "index-trust-legacy.json"
)

// stampSchemaVersion is the schema that brought the stamp (migration 0022).
// A build whose own schema is older leaves every index it makes unstamped.
const stampSchemaVersion = 22

// indexTrustDir is the per-user state directory; a test points it elsewhere.
var indexTrustDir = func() string { return download.UserDir("") }

// untrustedIndexError is the refusal of an index this machine did not build.
type untrustedIndexError struct {
	Path string
	Why  string
}

func (e *untrustedIndexError) Error() string {
	return fmt.Sprintf("the index at %s was not built on this machine (%s), so GraphLume does not read it: "+
		"an index made elsewhere can list files, relationships and text that are not in this repository. "+
		"Run 'graphlume index' to build one from the source here (the file is set aside, not deleted), "+
		"or install a shared index with 'graphlume snapshot pull' or 'graphlume index pull', which check it first",
		e.Path, e.Why)
}

// trustBypassKey marks a context in which the index at the path it holds is
// opened by the trust check itself (admitLegacyIndex), which must read an
// index that is not trusted yet.
type trustBypassKey struct{}

// trustGated reports whether opening path checks its stamp: a project index
// (.graphlume/index.db), unless ctx is the trust check's own. Staged
// candidates, export copies and scratch databases have other names and are
// checked by their own callers.
func trustGated(ctx stdctx.Context, path string) bool {
	if path == "" || filepath.Base(path) != IndexFile || filepath.Base(filepath.Dir(path)) != IndexDir {
		return false
	}
	if p, _ := ctx.Value(trustBypassKey{}).(string); p != "" && p == filepath.Clean(path) {
		return false
	}
	return true
}

func init() {
	// Every database this program creates is stamped as it is migrated.
	store.SetStampKey(machineIndexKey)
}

var machineKeyCache struct {
	sync.Mutex
	dir string
	key []byte
}

// machineIndexKey is this machine's index key, made on first use. Before it
// is made, the indexes an earlier GraphLume registered on this machine are
// recorded (recordLegacyIndexes): they are the ones that may be checked and
// stamped rather than rebuilt.
func machineIndexKey() ([]byte, error) {
	dir := indexTrustDir()
	if dir == "" {
		return nil, errors.New("GraphLume has no home directory to keep its machine key in (set HOME)")
	}
	guardRealStateDir(dir)
	machineKeyCache.Lock()
	defer machineKeyCache.Unlock()
	if machineKeyCache.dir == dir && machineKeyCache.key != nil {
		return machineKeyCache.key, nil
	}
	path := filepath.Join(dir, indexTrustKeyFile)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		if err := recordLegacyIndexes(dir); err != nil {
			return nil, fmt.Errorf("record this machine's existing indexes: %w", err)
		}
	}
	key, _, err := security.LoadMachineKey(path)
	if err != nil {
		return nil, fmt.Errorf("GraphLume could not read or create its machine key %s: %w", path, err)
	}
	machineKeyCache.dir, machineKeyCache.key = dir, key
	return key, nil
}

// guardRealStateDir panics in a test binary about to write the developer's
// real ~/.graphlume. Tests run with a temporary HOME (internal/testhome).
func guardRealStateDir(dir string) {
	if !testing.Testing() {
		return
	}
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		return
	}
	if multirepo.CanonicalPath(dir) == multirepo.CanonicalPath(filepath.Join(u.HomeDir, ".graphlume")) {
		panic("cli: a test is about to write the machine key under the developer's real ~/.graphlume; isolate HOME")
	}
}

type legacyIndexList struct {
	Indexes []string `json:"indexes"`
}

// recordLegacyIndexes writes the index files registered in
// ~/.graphlume/registry.json, as they are before this machine's key exists.
// An entry with a schema version was written by 'init' or 'setup', which
// only ever register an index they created; the portal registers an index it
// finds with none, so such entries are left out.
func recordLegacyIndexes(dir string) error {
	home := filepath.Dir(dir)
	var list legacyIndexList
	if reg, err := multirepo.LoadGlobalRegistry(home); err == nil {
		for _, p := range reg.Projects {
			if p.SchemaVersion <= 0 || p.DBPath == "" {
				continue
			}
			if _, err := os.Stat(p.DBPath); err != nil {
				continue
			}
			list.Indexes = append(list.Indexes, multirepo.CanonicalPath(p.DBPath))
		}
	}
	return writeLegacyIndexes(dir, list)
}

func writeLegacyIndexes(dir string, list legacyIndexList) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".legacy-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	_, werr := tmp.Write(append(b, '\n'))
	if werr = errors.Join(werr, tmp.Chmod(0o600), tmp.Close()); werr != nil {
		return werr
	}
	return os.Rename(name, filepath.Join(dir, indexTrustLegacyFile))
}

func readLegacyIndexes(dir string) legacyIndexList {
	var list legacyIndexList
	b, err := os.ReadFile(filepath.Join(dir, indexTrustLegacyFile)) //nolint:gosec // G304: GraphLume's own state file
	if err == nil {
		_ = json.Unmarshal(b, &list)
	}
	return list
}

// isLegacyIndex reports whether path was a registered index before this
// machine's key was made.
func isLegacyIndex(path string) bool {
	dir := indexTrustDir()
	if dir == "" {
		return false
	}
	return slices.Contains(readLegacyIndexes(dir).Indexes, multirepo.CanonicalPath(path))
}

// isRegisteredUnstamped reports whether the build that registered the index
// at path since then is one that does not stamp: an older GraphLume used
// beside this one. Its init writes its own schema version to the registry, a
// file of this machine that no repository can reach, and is the only thing
// that writes one below stampSchemaVersion. It vouches for an index with no
// stamp only, and once: see forgetLegacyIndex.
func isRegisteredUnstamped(path string) bool {
	dir := indexTrustDir()
	if dir == "" {
		return false
	}
	path = multirepo.CanonicalPath(path)
	reg, err := multirepo.LoadGlobalRegistry(filepath.Dir(dir))
	if err != nil {
		return false
	}
	return slices.ContainsFunc(reg.Projects, func(p multirepo.ProjectEntry) bool {
		return registeredUnstamped(p, path)
	})
}

// registeredUnstamped reports whether p names the index at path, a canonical
// path, and was written by a build that does not stamp.
func registeredUnstamped(p multirepo.ProjectEntry, path string) bool {
	return p.SchemaVersion > 0 && p.SchemaVersion < stampSchemaVersion &&
		p.DBPath != "" && multirepo.CanonicalPath(p.DBPath) == path
}

// failedLegacyChecks is the reason given for refusing an earlier GraphLume's
// index that admitLegacyIndex did not accept.
func failedLegacyChecks(err error) string {
	return "an earlier GraphLume built it, but it failed the checks a shared index passes: " + err.Error()
}

// forgetLegacyIndex takes path off the legacy list, and records in the
// registry that its index is now stamped, so a file later put in its place is
// not admitted the same way.
func forgetLegacyIndex(ctx stdctx.Context, path string) error {
	dir := indexTrustDir()
	if dir == "" {
		return nil
	}
	list := readLegacyIndexes(dir)
	want := multirepo.CanonicalPath(path)
	kept := list.Indexes[:0]
	for _, p := range list.Indexes {
		if p != want {
			kept = append(kept, p)
		}
	}
	if len(kept) != len(list.Indexes) {
		if err := writeLegacyIndexes(dir, legacyIndexList{Indexes: kept}); err != nil {
			return err
		}
	}
	home := filepath.Dir(dir)
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil || !slices.ContainsFunc(reg.Projects, func(p multirepo.ProjectEntry) bool { return registeredUnstamped(p, want) }) {
		return nil //nolint:nilerr // no registry to read: nothing in it admits the index
	}
	version, err := store.LatestVersion()
	if err != nil {
		return err
	}
	return multirepo.MutateGlobalRegistry(ctx, home, func(reg *multirepo.GlobalRegistry) error {
		for i := range reg.Projects {
			if registeredUnstamped(reg.Projects[i], want) {
				reg.Projects[i].SchemaVersion = version
			}
		}
		return nil
	})
}

// gitTracksIndex reports whether git tracks the index at path, or a file
// SQLite keeps beside it: the repository commits it. False when git or the
// repository is absent. Only read; the repository's fsmonitor is off.
func gitTracksIndex(ctx stdctx.Context, path string) bool {
	if gitexec.Path() == "" {
		return false
	}
	root := filepath.Dir(filepath.Dir(path))
	ctx, cancel := stdctx.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rel := anyCase + IndexDir + "/" + IndexFile
	cmd := gitexec.Command(ctx, root, "ls-files", "-z", "--", rel, rel+"-wal", rel+"-shm", rel+"-journal")
	cmd.Env = append(cmd.Env, "LC_ALL=C")
	out, err := cmd.Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

type indexTrust int

const (
	trustOK indexTrust = iota
	trustLegacy
	trustForeign
)

// assessIndex decides whether the opened index at path is this machine's.
// why says, for a foreign one, what gave it away.
func assessIndex(ctx stdctx.Context, db *store.DB, path string) (indexTrust, string, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
		return trustForeign, "", err
	}
	if n == 0 {
		// Nothing in it yet: a database being created by this open.
		return trustOK, "", nil
	}
	key, err := machineIndexKey()
	if err != nil {
		return trustForeign, "", err
	}
	st, err := store.ReadStamp(ctx, db.DB, key)
	if err != nil {
		return trustForeign, "", err
	}
	if st == store.StampValid {
		return trustOK, "", nil
	}
	if gitTracksIndex(ctx, path) {
		return trustForeign, "git tracks it: the repository commits its own " + IndexDir + "/" + IndexFile, nil
	}
	if isLegacyIndex(path) || st == store.StampMissing && isRegisteredUnstamped(path) {
		return trustLegacy, "", nil
	}
	if st == store.StampInvalid {
		return trustForeign, "its stamp was not made with this machine's key", nil
	}
	return trustForeign, "it carries no stamp from this machine: another machine or an older GraphLume made it", nil
}

// admitLegacyIndex runs an index an earlier GraphLume built here through the
// checks a pulled snapshot passes (index_artifact.go): this build's schema
// with no object it does not create, PRAGMA integrity_check, clean stored
// paths, the graph invariants, and symbol and file text redacted again. Then
// it is stamped and taken off the legacy list. The index must be at this
// build's schema.
func admitLegacyIndex(ctx stdctx.Context, path string) error {
	ctx = stdctx.WithValue(ctx, trustBypassKey{}, filepath.Clean(path))
	err := func() error {
		db, err := openReadOnly(ctx, path)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		if err := checkSchemaObjects(ctx, db); err != nil {
			return err
		}
		var verdict string
		if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&verdict); err != nil {
			return fmt.Errorf("integrity check: %w", err)
		}
		if verdict != "ok" {
			return fmt.Errorf("integrity check: %s", verdict)
		}
		return checkStoredPaths(ctx, db)
	}()
	if err != nil {
		return err
	}
	c := &cobra.Command{}
	c.SetContext(ctx)
	var bad []string
	for _, ch := range verifyGraph(c, path) {
		if ch.Status == "fail" {
			bad = append(bad, ch.Name+": "+ch.Detail)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("graph invariants: %s", strings.Join(bad, "; "))
	}
	if err := redactCandidateSymbolText(ctx, path); err != nil {
		return err
	}
	if err := redactCandidateFileText(ctx, path); err != nil {
		return err
	}
	if err := stampIndexFile(ctx, path); err != nil {
		return err
	}
	return forgetLegacyIndex(ctx, path)
}

// setAsideForeignIndex moves a foreign index, with its -wal and -shm, to a
// dated name beside it and returns that name. Older set-aside copies are
// pruned (pruneSetAside): the newest, this one, is kept for a week.
func setAsideForeignIndex(path string) (string, error) {
	aside, err := store.SetAside(path, "untrusted", time.Now())
	if err != nil {
		return "", fmt.Errorf("set the untrusted index aside: %w", err)
	}
	pruneSetAside(path, time.Now())
	return aside, nil
}

// guardOpened applies the trust check to db, just opened at path for
// reading. A trusted index is returned as it is; a legacy one is checked and
// stamped, then reopened with reopen; a foreign one is closed and refused.
func guardOpened(ctx stdctx.Context, db *store.DB, path string, reopen func() (*store.DB, error)) (*store.DB, error) {
	if !trustGated(ctx, path) {
		return db, nil
	}
	v, why, err := assessIndex(ctx, db, path)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	switch v {
	case trustOK:
		return db, nil
	case trustLegacy:
		_ = db.Close()
		if err := admitLegacyIndex(ctx, path); err != nil {
			return nil, &untrustedIndexError{Path: path, Why: failedLegacyChecks(err)}
		}
		return reopen()
	default:
		_ = db.Close()
		return nil, &untrustedIndexError{Path: path, Why: why}
	}
}

// setAsideIfForeign is init's check of an index it found: a foreign one is
// moved aside, so init builds a new one rather than reporting the project as
// set up. It returns the new name and the reason, or "" when the index stays.
func setAsideIfForeign(ctx stdctx.Context, path string) (aside, why string, err error) {
	db, err := openForTrustCheck(ctx, path)
	if err != nil {
		// setAsideIfCorrupt has judged an index that does not open; a
		// link is init's own refusal, made before this.
		return "", "", nil //nolint:nilerr // see above
	}
	v, why, err := assessIndex(ctx, db, path)
	_ = db.Close()
	if err != nil {
		return "", "", err
	}
	if v != trustForeign {
		return "", "", nil
	}
	aside, err = setAsideForeignIndex(path)
	return aside, why, err
}

// sharedStoreFor opens the shared store of the project g serves
// (internal/sharedstore), or returns nil when it is off (storage.shared,
// GRAPHLUME_SHARED_STORE) or the project has none: not a git repository, or
// one with no commit and no origin. A store GraphLume refuses (another user
// owns it, or others can write it) is reported and not used. A committed
// index is seeded only if it verifies under this machine's index key, and
// the seeded copy is stamped anew.
func sharedStoreFor(g *Global) *sharedstore.Store {
	cfg := g.Config()
	if cfg.RepoRoot == "" || g.ephemeral || !sharedstore.Enabled(cfg.Storage.Shared) {
		return nil
	}
	s, err := sharedstore.Open(cfg.RepoRoot, indexSettingsHash(g), machineIndexKey)
	if err != nil {
		if !errors.Is(err, sharedstore.ErrNoStore) {
			g.Log().Warn("the shared index store is not used", "err", err)
		}
		return nil
	}
	return s
}

// parseCaches holds the parse cache opened for each project and store base
// in this process (parseCacheKey -> *parsecache.Cache). A refresh, whether a
// hook's, a watch pass's or serve's, reuses it: opening it again would
// compute the store key and read the cache's whole index each time, where
// the open cache only reads what other processes appended since.
var parseCaches sync.Map

type parseCacheKey struct{ root, base string }

// parseCacheFor is the parse cache in the shared store of the project g
// serves, or nil when there is no store (see sharedStoreFor) or the cache
// cannot be opened: then every file is parsed, as without a store. It is
// opened once per process; only an open that succeeded is kept.
func parseCacheFor(g *Global) pipeline.ParseCache {
	cfg := g.Config()
	if cfg.RepoRoot == "" || !sharedstore.Enabled(cfg.Storage.Shared) {
		return nil
	}
	key := parseCacheKey{root: cfg.RepoRoot, base: sharedstore.BaseDir()}
	if c, ok := parseCaches.Load(key); ok {
		return c.(*parsecache.Cache)
	}
	s := sharedStoreFor(g)
	if s == nil {
		return nil
	}
	c, err := parsecache.Open(s.ParseCacheDir())
	if err != nil {
		g.Log().Warn("the parse cache is not used", "err", err)
		return nil
	}
	got, _ := parseCaches.LoadOrStore(key, c)
	return got.(*parsecache.Cache)
}

// indexSettingsHash names what an index of this project depends on besides
// its commit: the project's .graphlume.yml, the workspace scope, the
// extractor versions and the schema. A committed index built under other
// settings is never seeded.
func indexSettingsHash(g *Global) string {
	cfg := g.Config()
	var yml []byte
	if cfg.RepoConfigFile != "" {
		// Read under the same cap and regular-file check as the loader; a
		// file the loader accepted reads the same here.
		yml, _, _ = config.ReadRepoConfig(cfg.RepoConfigFile)
	}
	latest, _ := store.LatestVersion()
	return sharedstore.SettingsHash(string(yml), "workspace="+g.Workspace, extractver.Describe(), fmt.Sprintf("schema=%d", latest))
}

// commitToSharedStore publishes the index at primary as the committed index
// of HEAD when the checkout is clean, and points the checkout at the store.
// A failure only means the next checkout builds its own index.
func commitToSharedStore(ctx stdctx.Context, g *Global, s *sharedstore.Store, primary string) {
	if s == nil {
		return
	}
	root := g.Config().RepoRoot
	if head, ok := sharedstore.HeadIfClean(ctx, root); ok {
		if err := s.CommitIndex(head, s.SettingsHash, primary); err != nil {
			g.Log().Warn("the index was not added to the shared store", "err", err)
		}
	}
	if err := s.WritePointer(root, ""); err != nil {
		g.Log().Warn("could not write "+IndexDir+"/"+sharedstore.PointerFile, "err", err)
	}
}
