package mcp

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/edit"
)

// The apply half of rename. A preview that may be applied carries a plan_token:
// the server remembers exactly which sites and which file hashes that preview
// showed, and apply writes those edits and nothing else. The token is
// single-use and short-lived, and an HMAC over the plan ties it to the plan, so
// a token cannot be pointed at a different rename.

// renameTokenLife is how long a plan_token stays valid after the preview.
const renameTokenLife = 15 * time.Minute

// maxRenameGrants bounds the previews remembered at once; the oldest goes
// first. A preview is cheap to ask for again.
const maxRenameGrants = 64

// renameGrant is one preview that may be applied.
type renameGrant struct {
	name, newName string
	edits         []edit.FileEdit // WantHash is the hash the preview saw
	heuristic     bool            // the plan includes sites a compiler did not prove
	// rewrites, when set, make this a pattern rewrite's grant: whole-file
	// contents planned by the pattern action, not a rename. A rename apply
	// refuses such a token and a pattern apply refuses any other.
	rewrites []rewriteGrant
	expires  time.Time
	mac      []byte
}

// renameGrants is the server's memory of the previews it handed a token for.
type renameGrants struct {
	mu     sync.Mutex
	key    []byte
	grants map[string]renameGrant
}

func newRenameGrants() (*renameGrants, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("mcp: rename token key: %w", err)
	}
	return &renameGrants{key: key, grants: map[string]renameGrant{}}, nil
}

// planMAC is the HMAC of the plan: the names, the expiry and, per file in path
// order, its hash and the lines edited.
func (g *renameGrants) planMAC(id string, gr renameGrant) []byte {
	m := hmac.New(sha256.New, g.key)
	fmt.Fprintf(m, "%s\x00%s\x00%s\x00%d\x00%t\x00", id, gr.name, gr.newName, gr.expires.UnixNano(), gr.heuristic)
	for _, rw := range gr.rewrites {
		fmt.Fprintf(m, "rewrite\x00%s\x00%s\x00%s\x00", rw.Path, rw.WantHash, afs.HashBytes(rw.After))
	}
	files := append([]edit.FileEdit(nil), gr.edits...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	for _, f := range files {
		lines := make([]int, 0, len(f.Lines))
		for l := range f.Lines {
			lines = append(lines, l)
		}
		sort.Ints(lines)
		fmt.Fprintf(m, "%s\x00%s\x00%v\x00", f.Path, f.WantHash, lines)
	}
	return m.Sum(nil)
}

// mint remembers gr and returns its token.
func (g *renameGrants) mint(gr renameGrant, now time.Time) (string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("mcp: rename token: %w", err)
	}
	id := hex.EncodeToString(nonce)
	gr.expires = now.Add(renameTokenLife)
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, old := range g.grants {
		if now.After(old.expires) {
			delete(g.grants, k)
		}
	}
	for len(g.grants) >= maxRenameGrants {
		oldest, first := "", true
		var at time.Time
		for k, old := range g.grants {
			if first || old.expires.Before(at) {
				oldest, at, first = k, old.expires, false
			}
		}
		delete(g.grants, oldest)
	}
	gr.mac = g.planMAC(id, gr)
	g.grants[id] = gr
	return id + "." + hex.EncodeToString(gr.mac), nil
}

// Why a token was refused.
var (
	errRenameTokenUnknown = errors.New("plan_token is not one this server issued, or was already used")
	errRenameTokenExpired = errors.New("plan_token expired")
	// errRenameHeuristic: the plan holds sites no compiler proved and the
	// apply did not set allow_heuristic.
	errRenameHeuristic = errors.New("the plan includes non-exact sites; apply needs allow_heuristic=true")
	// errRenameDelta: the files, once written, differ from the plan.
	errRenameDelta = errors.New("the applied rename differs from the planned one")
)

// redeem checks token and spends it: a second call with the same token finds
// nothing. A token that is presented is spent whether or not the apply that
// follows succeeds, so a refused apply needs a fresh preview.
func (g *renameGrants) redeem(token string, now time.Time) (renameGrant, error) {
	id, macHex, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok {
		return renameGrant{}, errRenameTokenUnknown
	}
	got, err := hex.DecodeString(macHex)
	if err != nil {
		return renameGrant{}, errRenameTokenUnknown
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	gr, found := g.grants[id]
	if !found || !hmac.Equal(got, gr.mac) || !hmac.Equal(got, g.planMAC(id, gr)) {
		return renameGrant{}, errRenameTokenUnknown
	}
	delete(g.grants, id)
	if now.After(gr.expires) {
		return renameGrant{}, errRenameTokenExpired
	}
	return gr, nil
}

// grants returns the server's token book, made on first use.
func (s *Server) grants() *renameGrants {
	s.grantsOnce.Do(func() { s.renameGrants, s.renameGrantsErr = newRenameGrants() })
	return s.renameGrants
}

func (s *Server) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// grantRename prepares the previewed sites for an apply and, when every file
// still holds what it held and every site can be located, returns the token
// that applies exactly them. note says why there is no token.
//
// The sites are lines the index read in run runID. A file whose bytes on disk
// are not the bytes the index read (its content hash differs) has moved on:
// its line may now hold some other occurrence of the name, so it gets no
// token, and an apply never edits by stale lines. A server with
// no registry has no index to compare with and skips that check.
func (s *Server) grantRename(ctx context.Context, runID int64, name, newName string, sites []RenameEdit, heuristic bool) (token, note string) {
	if !s.deps.Config.AllowEdits {
		return "", "Read-only: this preview cannot be applied. Editing is off for this server or token."
	}
	root := s.deps.Config.RepoRoot
	if root == "" || len(sites) == 0 {
		return "", ""
	}
	if s.grants() == nil {
		return "", "No plan_token: " + s.renameGrantsErr.Error()
	}
	ed := edit.New(root)
	byPath := map[string]*edit.FileEdit{}
	var order []string
	for _, site := range sites {
		fe := byPath[site.Path]
		if fe == nil {
			f, prob, err := ed.Load(site.Path)
			if err != nil || prob != nil || !f.Exists {
				return "", "No plan_token: " + site.Path + " cannot be edited safely, so this preview is not applyable."
			}
			if s.deps.Registry != nil {
				indexed, ierr := s.deps.Registry.FileByPath(ctx, runID, site.Path)
				if ierr != nil || indexed == nil || indexed.ContentHash != f.Hash() {
					return "", "No plan_token: " + site.Path + " changed since it was indexed, so its lines may not be the lines this preview names; run 'graphlume index' and preview again."
				}
			}
			fe = &edit.FileEdit{Path: site.Path, WantHash: f.Hash(), Old: name, New: newName, Lines: map[int][]int{}}
			byPath[site.Path] = fe
			order = append(order, site.Path)
		}
		fe.Lines[site.Line] = []int{-1}
	}
	edits := make([]edit.FileEdit, 0, len(order))
	for _, p := range order {
		edits = append(edits, *byPath[p])
	}
	// Prepare is the check apply will make; running it now means a token is
	// only ever given for a plan that can be located line by line.
	if _, problems, err := ed.Prepare(ctx, edits); err != nil || len(problems) > 0 {
		why := "the files could not be read"
		if len(problems) > 0 {
			why = fmt.Sprintf("%s:%d: %s", problems[0].Path, problems[0].Line, problems[0].Reason)
		}
		return "", "No plan_token: this preview cannot be applied as planned (" + why + "); rename those lines by hand."
	}
	tok, err := s.grants().mint(renameGrant{name: name, newName: newName, edits: edits, heuristic: heuristic}, s.clock())
	if err != nil {
		return "", "No plan_token: " + err.Error()
	}
	return tok, ""
}

// applyRenameToken writes the edits a token's preview showed: each file is
// re-checked against the hash the preview saw, and nothing else is edited.
func (s *Server) applyRenameToken(ctx context.Context, token string, allowHeuristic bool) (files []string, err error) {
	if !s.deps.Config.AllowEdits {
		return nil, errRenameReadOnly
	}
	if s.grants() == nil {
		return nil, s.renameGrantsErr
	}
	gr, err := s.grants().redeem(token, s.clock())
	if err != nil {
		return nil, err
	}
	if gr.rewrites != nil {
		return nil, errRenameTokenUnknown
	}
	if gr.heuristic && !allowHeuristic {
		return nil, errRenameHeuristic
	}
	for _, fe := range gr.edits {
		if !inPathScope(s.deps.PathScope, fe.Path) {
			return nil, fmt.Errorf("rename: %s is outside path scope", fe.Path)
		}
	}
	ed := edit.New(s.deps.Config.RepoRoot)
	prepared, problems, err := ed.Prepare(ctx, gr.edits)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		pr := problems[0]
		if pr.Err != nil {
			return nil, fmt.Errorf("%s:%d: %s: %w", pr.Path, pr.Line, pr.Reason, pr.Err)
		}
		return nil, fmt.Errorf("%s:%d: %s", pr.Path, pr.Line, pr.Reason)
	}
	// The graph delta of a rename is the planned lines and no others. Check
	// it while the root is locked; a mismatch restores every file.
	before := map[string][]byte{}
	for _, fe := range gr.edits {
		f, _, lerr := ed.Load(fe.Path)
		if lerr != nil {
			return nil, lerr
		}
		before[fe.Path] = f.Data
	}
	check := func(context.Context) error {
		after := map[string][]byte{}
		for _, fe := range gr.edits {
			f, prob, lerr := ed.Load(fe.Path)
			if lerr != nil {
				return lerr
			}
			if prob != nil {
				return fmt.Errorf("%s: %s", prob.Path, prob.Reason)
			}
			after[fe.Path] = f.Data
		}
		if diff := renamePostcheck(before, after, gr); len(diff) > 0 {
			return fmt.Errorf("%w: %s", errRenameDelta, strings.Join(diff, "; "))
		}
		return nil
	}
	if err := ed.CommitChecked(ctx, prepared, check); err != nil {
		return nil, err
	}
	for _, p := range prepared {
		files = append(files, p.Path)
	}
	sort.Strings(files)
	return files, nil
}

var errRenameReadOnly = errors.New("editing is disabled")

// renamePostcheck is the check of a written rename; a test replaces it.
var renamePostcheck = renameDelta

// renameDelta compares the files before and after an apply with the plan and
// returns every difference: a planned line that still holds the old name or
// lacks the new one, an unplanned line that changed, or a changed line count.
func renameDelta(before, after map[string][]byte, gr renameGrant) []string {
	var diff []string
	for _, fe := range gr.edits {
		b := strings.Split(string(before[fe.Path]), "\n")
		a := strings.Split(string(after[fe.Path]), "\n")
		if len(a) != len(b) {
			diff = append(diff, fmt.Sprintf("%s: line count %d, planned %d", fe.Path, len(a), len(b)))
			continue
		}
		for i := range b {
			planned := fe.Lines[i+1] != nil
			if !planned {
				if a[i] != b[i] {
					diff = append(diff, fmt.Sprintf("%s:%d changed but was not planned", fe.Path, i+1))
				}
				continue
			}
			if len(edit.Occurrences([]byte(a[i]), gr.name)) >= len(edit.Occurrences([]byte(b[i]), gr.name)) ||
				len(edit.Occurrences([]byte(a[i]), gr.newName)) <= len(edit.Occurrences([]byte(b[i]), gr.newName)) {
				diff = append(diff, fmt.Sprintf("%s:%d was planned but not renamed", fe.Path, i+1))
			}
		}
	}
	sort.Strings(diff)
	return diff
}
