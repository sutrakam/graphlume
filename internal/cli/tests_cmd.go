package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/globmatch"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// tests --select picks the tests a CI run should execute for a change.
//
// Three decisions keep it safe to gate on:
//
//   - The selection config (selectionConfigFile) is read from the merge base,
//     never from the working tree, so a pull request cannot weaken the rules
//     that select its own tests.
//   - Coverage evidence (--evidence) is used only when it names the merge base
//     and its SHA-256 digest, taken over that commit and the coverage map,
//     matches. Evidence for another commit, or edited, is not evidence.
//   - A test the evidence says nothing about is uncertain, and an uncertain
//     test is always selected. Selection may only skip a test it can show is
//     unaffected.

// selectionConfigFile is the repository file that holds the selection rules.
const selectionConfigFile = ".graphlume-select.yml"

const selectEvidenceMaxBytes = 32 << 20

var fullRevision = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// selectionConfig is the content of selectionConfigFile.
type selectionConfig struct {
	// Always are globs of test files that are selected for every change.
	Always []string `yaml:"always" json:"always"`
	// SkipChanges are globs of changed files that select nothing by themselves
	// (documentation, say).
	SkipChanges []string `yaml:"skip_changes" json:"skip_changes"`
}

// selectionEvidence maps a test id (file::name) to the files it covered when
// it ran at Commit.
type selectionEvidence struct {
	Commit string              `json:"commit"`
	SHA256 string              `json:"sha256"`
	Tests  map[string][]string `json:"tests"`
}

// selectionEvidenceDigest binds a coverage map to the commit it was measured at.
func selectionEvidenceDigest(commit string, tests map[string][]string) string {
	body, _ := json.Marshal(tests) // map keys are sorted: the encoding is canonical
	h := sha256.New()
	h.Write([]byte(commit))
	h.Write([]byte{'\n'})
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

type selectedTest struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type selectionReport struct {
	Base         string         `json:"base"`
	MergeBase    string         `json:"merge_base"`
	ConfigFrom   string         `json:"config_from"`
	Changed      []string       `json:"changed"`
	Evidence     string         `json:"evidence"`
	EvidenceNote string         `json:"evidence_note,omitempty"`
	Selected     []selectedTest `json:"selected"`
	Skipped      []string       `json:"skipped"`
}

func gitOut(cmd *cobra.Command, root string, args ...string) ([]byte, error) {
	return gitexec.Command(cmd.Context(), root, args...).Output()
}

// loadSelectionConfigAt reads the selection rules as they were at rev. A
// repository with no such file at rev has no rules; a file that does not parse
// is an error, because a rule set that silently fell back to nothing would
// select less.
func loadSelectionConfigAt(cmd *cobra.Command, root, rev string) (selectionConfig, bool, error) {
	var cfg selectionConfig
	if err := gitexec.Command(cmd.Context(), root, "cat-file", "-e", rev+":"+selectionConfigFile).Run(); err != nil {
		return cfg, false, nil //nolint:nilerr // no such file at rev: the repository has no rules
	}
	raw, err := gitOut(cmd, root, "show", rev+":"+selectionConfigFile)
	if err != nil {
		return cfg, false, fmt.Errorf("read %s at %s: %w", selectionConfigFile, rev, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return cfg, false, fmt.Errorf("%s at %s: %w", selectionConfigFile, rev, err)
	}
	return cfg, true, nil
}

func matchesAny(globs []string, p string) bool {
	for _, g := range globs {
		if globmatch.Path(g, p) {
			return true
		}
	}
	return false
}

// readEvidenceFile reads at most selectEvidenceMaxBytes (looping over short
// reads); a longer file is an error, not a silently truncated one.
func readEvidenceFile(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // operator-supplied evidence path
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, selectEvidenceMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > selectEvidenceMaxBytes {
		return nil, fmt.Errorf("larger than %d bytes", selectEvidenceMaxBytes)
	}
	return raw, nil
}

// checkEvidence says whether the evidence at path may be used for a selection
// against mergeBase, and why not when it may not.
func checkEvidence(path, mergeBase string) (*selectionEvidence, string) {
	raw, err := readEvidenceFile(path)
	if err != nil {
		return nil, "cannot read the evidence file: " + err.Error()
	}
	var ev selectionEvidence
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, "the evidence file is not valid JSON: " + err.Error()
	}
	if ev.Commit != mergeBase {
		return nil, fmt.Sprintf("the evidence was measured at %s, not at the merge base %s", ev.Commit, mergeBase)
	}
	if ev.SHA256 != selectionEvidenceDigest(ev.Commit, ev.Tests) {
		return nil, "the evidence does not match its SHA-256 digest"
	}
	return &ev, ""
}

func runTestsSelect(cmd *cobra.Command, g *Global, base, evidencePath string) error {
	if base == "" {
		return exitUsage(errors.New("--select needs --base <ref>: the branch the change is compared with"))
	}
	if strings.HasPrefix(base, "-") {
		return exitUsage(fmt.Errorf("--base %q is not a ref", base))
	}
	ctx := cmd.Context()
	root := g.Config().RepoRoot

	out, err := gitOut(cmd, root, "merge-base", "--end-of-options", base, "HEAD")
	mergeBase := strings.TrimSpace(string(out))
	if err != nil || !fullRevision.MatchString(mergeBase) {
		return fmt.Errorf("no merge base of %q and HEAD: fetch enough history", base)
	}
	cfg, found, err := loadSelectionConfigAt(cmd, root, mergeBase)
	if err != nil {
		return err
	}
	diff, err := gitOut(cmd, root, "diff", "--name-only", "--no-renames", "-z", mergeBase, "HEAD")
	if err != nil {
		return fmt.Errorf("list the changed files: %w", err)
	}
	changed := map[string]bool{}
	var changedList []string
	for _, p := range strings.Split(string(diff), "\x00") {
		if p == "" {
			continue
		}
		changedList = append(changedList, p)
		if !matchesAny(cfg.SkipChanges, p) {
			changed[p] = true
		}
	}
	sort.Strings(changedList)

	rep := selectionReport{Base: base, MergeBase: mergeBase, ConfigFrom: "none", Changed: changedList,
		Evidence: "none", Selected: []selectedTest{}, Skipped: []string{}}
	if found {
		rep.ConfigFrom = "merge base"
	}
	var ev *selectionEvidence
	if evidencePath != "" {
		var why string
		if ev, why = checkEvidence(evidencePath, mergeBase); ev != nil {
			rep.Evidence = "valid"
		} else {
			rep.Evidence, rep.EvidenceNote = "rejected", why
		}
	}

	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()
	files, err := s.reg.Files(ctx, s.runID)
	if err != nil {
		return err
	}
	var testFiles []string
	for _, f := range files {
		if capability.IsTestPath(f.Path) {
			testFiles = append(testFiles, f.Path)
		}
	}
	syms, pathOf, err := s.reg.SymbolsOfFiles(ctx, s.runID, testFiles)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var ids []string
	idFile := map[string]string{}
	for _, sym := range syms {
		p := pathOf[sym.ID]
		if !capability.IsTestSymbol(string(sym.Kind), sym.Name, p) {
			continue
		}
		id := p + "::" + sym.Name
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
			idFile[id] = p
		}
	}
	sort.Strings(ids)

	for _, id := range ids {
		reason := ""
		switch {
		case matchesAny(cfg.Always, idFile[id]):
			reason = "always"
		case changed[idFile[id]]:
			reason = "test changed"
		case ev == nil:
			reason = "uncertain"
		default:
			covered, known := ev.Tests[id]
			if !known {
				reason = "uncertain"
				break
			}
			for _, f := range covered {
				if changed[f] {
					reason = "covers a changed file"
					break
				}
			}
		}
		if reason == "" {
			rep.Skipped = append(rep.Skipped, id)
		} else {
			rep.Selected = append(rep.Selected, selectedTest{ID: id, Reason: reason})
		}
	}

	o := cmd.OutOrStdout()
	if g.JSON {
		return emitJSON(o, rep)
	}
	fmt.Fprintf(o, "Selected %d of %d test(s) for the change since %s (config: %s, evidence: %s).\n",
		len(rep.Selected), len(ids), mergeBase[:12], rep.ConfigFrom, rep.Evidence)
	if rep.EvidenceNote != "" {
		fmt.Fprintf(o, "Evidence not used: %s. Every test with no other reason is uncertain, so it is selected.\n", rep.EvidenceNote)
	}
	for _, t := range rep.Selected {
		fmt.Fprintf(o, "%s\t%s\n", t.ID, t.Reason)
	}
	return nil
}
