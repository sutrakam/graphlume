package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// bundleLogLines is how many trailing lines of each log the bundle carries.
const bundleLogLines = 200

// bundleLogReadBytes bounds how much of a log's end is read to find them.
const bundleLogReadBytes = 1 << 20

// IssueBundle represents a sanitized diagnostic bundle ready for bug reports.
// It names no path on the reporter's machine: the home folder reads ~, the
// repository <repo>, and the project name is a hash.
type IssueBundle struct {
	Timestamp        string              `json:"timestamp"`
	GraphLumeVersion string              `json:"graphlume_version"`
	Commit           string              `json:"commit"`
	BuildTime        string              `json:"build_time"`
	GoVersion        string              `json:"go_version"`
	OS               string              `json:"os"`
	Arch             string              `json:"arch"`
	NumCPU           int                 `json:"num_cpu"`
	Project          string              `json:"project"`
	Checks           []check             `json:"doctor_checks"`
	Status           map[string]any      `json:"index_status,omitempty"`
	Machine          bundleMachine       `json:"machine"`
	Processes        []procreg.Entry     `json:"processes"`
	Indexers         any                 `json:"indexers"`
	Hooks            any                 `json:"hooks"`
	Config           map[string]any      `json:"config"`
	Logs             map[string][]string `json:"logs"`
	SubmitInfo       SubmitDetails       `json:"submit_info"`
}

// bundleMachine is what the machine allows the index: open files, free disk
// and the file system it is on.
type bundleMachine struct {
	FileSystem    string        `json:"file_system"`
	FreeDiskBytes *uint64       `json:"free_disk_bytes,omitempty"`
	OpenFiles     *bundleRlimit `json:"open_files_limit,omitempty"`
}

// bundleRlimit is one resource limit, soft and hard.
type bundleRlimit struct {
	Soft uint64 `json:"soft"`
	Hard uint64 `json:"hard"`
}

// SubmitDetails guides the user on where and how to submit their issue.
type SubmitDetails struct {
	GitHubIssuesURL string `json:"github_issues_url"`
	SupportEmail    string `json:"support_email"`
	Instructions    string `json:"instructions"`
}

// newBundleCmd generates a diagnostic issue bundle.
func newBundleCmd(g *Global) *cobra.Command {
	var outPath string

	cmd := &cobra.Command{
		Use:         "bundle",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Generate a sanitized diagnostic bundle for bug reports & GitHub issues",
		Long: `Collects every check doctor runs, the index's state, the last 200 lines of
each log under .graphlume/logs and of the portal's hub.log, the running
GraphLume processes, the indexer plan, the Git hooks, the effective
configuration, the open-file limit, free disk and the file system type into
one JSON file.

The bundle contains NO source code, secrets or tokens, and names no path on
this machine: the home folder reads ~, the repository <repo>, and the project
name is a hash. It is ready to attach to a GitHub issue or support email.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runGenerateBundle(cmd, g, outPath)
		},
	}
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "file path to write the bundle to (default: graphlume-issue-bundle-<timestamp>.json)")
	return cmd
}

func runGenerateBundle(cmd *cobra.Command, g *Global, outPath string) error {
	ctx := cmd.Context()
	cfg := g.Config()
	out := cmd.OutOrStdout()
	ui := NewUI(out)

	ui.Header("Generating Issue Diagnostic Bundle")

	if outPath == "" {
		timestamp := time.Now().Format("20060102-150405")
		outPath = fmt.Sprintf("graphlume-issue-bundle-%s.json", timestamp)
	}

	// 1. Doctor's own checks, with the graph's invariants verified.
	stop := busy(cmd.OutOrStdout(), g, "Checking the environment and the graph's integrity")
	checks := collectDoctorChecks(g, cmd, true)
	stop()
	ui.Success("Environment & graph integrity diagnostics collected (%d checks)", len(checks))

	// 2. Collect index status summary
	stop = busy(cmd.OutOrStdout(), g, "Reading the index state")
	stMap := collectStatusMap(ctx, g)
	stop()
	if stMap != nil {
		ui.Success("Index state & parse breakdown gathered")
	} else {
		ui.Info("No index detected (clean state)")
	}

	// 3. The machine, the processes, the indexers, the hooks, the
	// configuration and the logs.
	stop = busy(cmd.OutOrStdout(), g, "Reading the logs and the machine's state")
	home, _ := os.UserHomeDir()
	bundle := IssueBundle{
		Timestamp:        time.Now().UTC().Format(time.RFC3339),
		GraphLumeVersion: Version,
		Commit:           Commit,
		BuildTime:        BuildTime,
		GoVersion:        runtime.Version(),
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		NumCPU:           runtime.NumCPU(),
		Project:          hashProjectName(cfg.ProjectName),
		Checks:           checks,
		Status:           stMap,
		Machine:          bundleMachineState(filepath.Dir(g.DBPath())),
		Processes:        bundleProcesses(cfg.RepoRoot),
		Indexers:         bundleIndexers(ctx, g),
		Hooks:            AllHooksStatus(cfg.RepoRoot),
		Config:           bundleConfig(cfg),
		Logs:             bundleLogs(filepath.Dir(g.DBPath()), home),
		SubmitInfo: SubmitDetails{
			GitHubIssuesURL: "https://github.com/satyendrakumarsingh/graphlume/issues/new",
			SupportEmail:    "hi@satyendra.dev",
			Instructions:    "Attach this file to your GitHub issue or email with a brief summary of the unexpected behavior.",
		},
	}
	stop()
	ui.Success("Logs, processes, indexers, hooks and configuration gathered (%d logs)", len(bundle.Logs))

	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal issue bundle: %w", err)
	}
	data = newBundleAnonymiser(cfg.RepoRoot, home).apply(data)

	if err := os.WriteFile(outPath, data, 0o600); err != nil {
		return fmt.Errorf("write issue bundle to %s: %w", outPath, err)
	}

	absPath, _ := filepath.Abs(outPath)
	ui.Success("Diagnostic bundle saved to: %s", absPath)
	_, _ = fmt.Fprintln(out)
	ui.Header("How to Submit This Issue")
	_, _ = fmt.Fprintf(out, "  • GitHub: %s\n", bundle.SubmitInfo.GitHubIssuesURL)
	_, _ = fmt.Fprintf(out, "  • Email:  %s\n", bundle.SubmitInfo.SupportEmail)
	_, _ = fmt.Fprintln(out, "  • Attach the bundle file above.")
	_, _ = fmt.Fprintln(out, "    (Note: The bundle contains sanitized metadata only; source code and credentials are excluded.)")

	return nil
}

// hashProjectName stands in for the project's name: equal names give equal
// hashes, so two bundles of one project can be matched, and the name itself
// is not sent.
func hashProjectName(name string) string {
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(name))
	return "sha256:" + hex.EncodeToString(sum[:6])
}

// bundleMachineState reads the limits of the machine the index is on.
func bundleMachineState(indexDir string) bundleMachine {
	dir := indexDir
	if _, err := os.Stat(dir); err != nil {
		dir = filepath.Dir(dir)
	}
	m := bundleMachine{FileSystem: store.FileSystemType(dir)}
	if m.FileSystem == "" {
		m.FileSystem = "unknown"
	}
	openFiles, free, ok := machineLimits(dir)
	m.OpenFiles = openFiles
	if ok {
		m.FreeDiskBytes = &free
	}
	return m
}

// bundleProcesses is `graphlume ps` for this project: the servers, watchers
// and enrichers running on it. Other projects' are left out.
func bundleProcesses(root string) []procreg.Entry {
	out := []procreg.Entry{}
	entries, err := procreg.List()
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.Project == root {
			out = append(out, e)
		}
	}
	return out
}

// bundleIndexers is `indexers list --json`, or why it could not be made.
func bundleIndexers(ctx context.Context, g *Global) any {
	cfg := g.Config()
	plan, err := indexer.NewPlan(ctx, cfg.RepoRoot, cfg)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	return newPlanJSON(plan, listRows(plan, indexCoverage(ctx, g)))
}

// bundleLogs is the last bundleLogLines lines of each log under the index's
// logs folder and of the portal's hub.log, keyed by the log's path, with
// every credential in them redacted.
func bundleLogs(indexDir, home string) map[string][]string {
	paths, _ := filepath.Glob(filepath.Join(indexDir, "logs", "*.log"))
	if home != "" {
		paths = append(paths, filepath.Join(home, multirepo.GlobalRegistryDir, "hub.log"))
	}
	logs := map[string][]string{}
	for _, p := range paths {
		lines, ok := tailLogLines(p, bundleLogLines)
		if !ok {
			continue
		}
		logs[filepath.ToSlash(p)] = lines
	}
	return logs
}

// tailLogLines reads the last n lines of the regular file at path, reading
// at most bundleLogReadBytes of its end. ok is false when it is not a
// regular file or cannot be read.
func tailLogLines(path string, n int) (lines []string, ok bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(path) //nolint:gosec // G304: GraphLume's own log under its own folders
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	partial := false
	if fi.Size() > bundleLogReadBytes {
		if _, err := f.Seek(fi.Size()-bundleLogReadBytes, io.SeekStart); err != nil {
			return nil, false
		}
		partial = true
	}
	sc := bufio.NewScanner(io.LimitReader(f, bundleLogReadBytes))
	sc.Buffer(make([]byte, 0, 64*1024), bundleLogReadBytes)
	for sc.Scan() {
		if partial {
			// The read began inside a line.
			partial = false
			continue
		}
		red, _ := security.Redact(sc.Text())
		lines = append(lines, red)
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	if lines == nil {
		lines = []string{}
	}
	return lines, true
}

// bundleSecretField matches the configuration fields whose values are never
// put in a bundle.
var bundleSecretField = regexp.MustCompile(`(?i)secret|token|passw|credential|api_?key|private_?key|auth`)

// bundleConfig is the effective configuration as a JSON object with
// snake_case keys: every value a credential could be in removed, every
// string redacted, and the project name hashed.
func bundleConfig(cfg config.Config) map[string]any {
	m, _ := bundleValue(reflect.ValueOf(cfg)).(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	m["project_name"] = hashProjectName(cfg.ProjectName)
	return m
}

var durationType = reflect.TypeOf(time.Duration(0))

// bundleValue turns v into JSON-ready values, walking structs by their
// exported fields.
func bundleValue(v reflect.Value) any {
	if !v.IsValid() {
		return nil
	}
	if v.Type() == durationType {
		return v.Interface().(time.Duration).String()
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return bundleValue(v.Elem())
	case reflect.Struct:
		out := map[string]any{}
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name := f.Name
			if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag == "-" {
				continue
			} else if tag != "" {
				name = tag
			} else if yt, _, _ := strings.Cut(f.Tag.Get("yaml"), ","); yt != "" && yt != "-" {
				name = yt
			} else {
				name = camelToSnakeKey(name)
			}
			fv := v.Field(i)
			if bundleSecretField.MatchString(f.Name) {
				if !fv.IsZero() {
					out[name] = "[removed]"
				}
				continue
			}
			out[name] = bundleValue(fv)
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return nil
		}
		out := map[string]any{}
		for _, k := range v.MapKeys() {
			key := fmt.Sprint(k.Interface())
			if bundleSecretField.MatchString(key) {
				out[key] = "[removed]"
				continue
			}
			out[key] = bundleValue(v.MapIndex(k))
		}
		return out
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return nil
		}
		out := make([]any, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			out = append(out, bundleValue(v.Index(i)))
		}
		return out
	case reflect.String:
		red, _ := security.Redact(v.String())
		return red
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		return v.Float()
	}
	return nil
}

// camelToSnakeKey converts a Go field name to a snake_case key; runs of
// capitals stay together, so MCPProfile becomes mcp_profile and
// IndexerContainerCPUs indexer_container_cpus.
func camelToSnakeKey(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			prevLower := i > 0 && s[i-1] >= 'a' && s[i-1] <= 'z'
			nextLower := i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z'
			// A plural "s" after a run of capitals ends the run: CPUs.
			plural := nextLower && s[i+1] == 's' && (i+2 == len(s) || s[i+2] < 'a' || s[i+2] > 'z')
			if i > 0 && (prevLower || (nextLower && !plural && s[i-1] != '_')) {
				b.WriteByte('_')
			}
			b.WriteByte(c + 32)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// bundleAnonymiser replaces the paths that name the reporter's machine in a
// JSON document: the repository with <repo>, the user's configuration folder
// with <config> and the home folder with ~.
type bundleAnonymiser struct {
	rules []bundleAnonRule
}

type bundleAnonRule struct {
	re   *regexp.Regexp
	repl string
}

func newBundleAnonymiser(root, home string) bundleAnonymiser {
	type pair struct{ path, repl string }
	pairs := []pair{{root, "<repo>"}, {home, "~"}}
	if p, err := config.UserConfigPath(); err == nil {
		pairs = append(pairs, pair{filepath.Dir(p), "<config>"})
	}
	seen := map[string]bool{}
	type form struct{ text, repl string }
	var forms []form
	for _, p := range pairs {
		if p.path == "" || filepath.Dir(p.path) == p.path {
			continue // never "" or a volume root: that would rewrite every path
		}
		variants := []string{p.path}
		if r, err := filepath.EvalSymlinks(p.path); err == nil {
			variants = append(variants, r)
		}
		for _, v := range variants {
			for _, s := range []string{v, filepath.ToSlash(v)} {
				esc, _ := json.Marshal(s)
				text := strings.Trim(string(esc), `"`)
				if text == "" || seen[text] {
					continue
				}
				seen[text] = true
				forms = append(forms, form{text, p.repl})
			}
		}
	}
	// The longest first, so the repository is <repo> even when it is under
	// the home folder.
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i].text) > len(forms[j].text) })
	a := bundleAnonymiser{}
	for _, f := range forms {
		a.rules = append(a.rules, bundleAnonRule{
			re:   regexp.MustCompile(regexp.QuoteMeta(f.text) + `([^A-Za-z0-9._-]|$)`),
			repl: f.repl,
		})
	}
	return a
}

// apply rewrites every path the anonymiser knows in data. A path counts only
// as a whole: /home/u is not replaced inside /home/user, another directory.
func (a bundleAnonymiser) apply(data []byte) []byte {
	for _, r := range a.rules {
		repl := []byte(strings.ReplaceAll(r.repl, "$", "$$") + "${1}")
		data = r.re.ReplaceAll(data, repl)
	}
	return data
}

// collectDoctorChecks is doctor's standard check list, with the graph's
// invariants verified when verifyIndex is set.
func collectDoctorChecks(g *Global, cmd *cobra.Command, verifyIndex bool) []check {
	checks, _, err := doctorChecks(cmd, g, doctorOptions{verifyIndex: verifyIndex})
	if err != nil {
		checks = append(checks, check{Name: "doctor", Status: "fail", Detail: err.Error()})
	}
	return checks
}

// collectStatusMap extracts a generic key-value map from status if index exists.
func collectStatusMap(ctx context.Context, g *Global) map[string]any {
	dbPath := g.DBPath()
	if fi, err := os.Stat(dbPath); err != nil || fi.Size() == 0 {
		return nil
	}
	res := map[string]any{
		"index_path":  dbPath,
		"accuracy":    string(g.Config().Accuracy),
		"mcp_profile": string(g.Config().MCPProfile),
	}
	return res
}
