package cli

import (
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// planJSON is the plan as `indexers list --json` prints it. It is written for
// the JSON contract rather than taken from indexer.Plan, whose field names and
// types are the orchestrator's: snake_case keys, the timeout in milliseconds,
// maps keyed by language name, and [] or {} for an empty list or map, never
// null. rows sits beside it unchanged.
type planJSON struct {
	RepoRoot        string                `json:"repo_root"`
	Accuracy        string                `json:"accuracy"`
	ProvisionPolicy string                `json:"provision_policy"`
	Restrictions    security.Restrictions `json:"restrictions"`
	Runner          string                `json:"runner"`
	// Containers are the languages indexed in a container whatever runner says.
	Containers []string          `json:"containers"`
	TimeoutMS  int64             `json:"timeout_ms"`
	Projects   []planProjectJSON `json:"projects"`
	Toolchain  []planToolJSON    `json:"toolchain"`
	Steps      []planStepJSON    `json:"steps"`
	// Unplanned are languages with source files and no detected project.
	Unplanned           []planLooseJSON `json:"unplanned"`
	NodeHeapMB          int             `json:"node_heap_mb"`
	MaxParallel         int             `json:"max_parallel"`
	AllowRepoBuild      bool            `json:"allow_repo_build"`
	BuildConsent        map[string]bool `json:"build_consent"`
	CIProved            map[string]bool `json:"ci_proved"`
	MountLocalArtifacts bool            `json:"mount_local_artifacts"`
	NPMInstall          string          `json:"npm_install"`
	ManagedNode         bool            `json:"managed_node"`
	ContainerWorkcopy   bool            `json:"container_workcopy"`
	JavaOffline         bool            `json:"java_offline"`
	ManagedNodeBin      string          `json:"managed_node_bin"`
	// Sources counts source files per language for languages whose code can
	// exist without a project marker.
	Sources map[string]int `json:"sources"`
	Note    string         `json:"note"`
	Rows    []listRow      `json:"rows"`
}

type planProjectJSON struct {
	Language string   `json:"language"`
	Dir      string   `json:"dir"`
	Markers  []string `json:"markers"`
}

type planToolJSON struct {
	Tool     string `json:"tool"`
	Present  bool   `json:"present"`
	Path     string `json:"path"`
	Version  string `json:"version"`
	ProbeErr string `json:"probe_error"`
	TimedOut bool   `json:"timed_out"`
	OffPath  bool   `json:"off_path"`
}

type planLooseJSON struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
	Dir      string `json:"dir"`
	Why      string `json:"why"`
}

type planStepJSON struct {
	Language   string `json:"language"`
	Dir        string `json:"dir"`
	Indexer    string `json:"indexer"`
	PinVersion string `json:"pin_version"`
	// Installed is whether the indexer is already usable; the installed_*
	// fields describe the copy found and are empty when it is not.
	Installed         bool     `json:"installed"`
	InstalledVersion  string   `json:"installed_version"`
	InstalledPath     string   `json:"installed_path"`
	InstalledImage    string   `json:"installed_image"`
	Preexisting       bool     `json:"preexisting"`
	Shipped           bool     `json:"shipped"`
	ProbeTimedOut     bool     `json:"probe_timed_out"`
	NeedsProvision    bool     `json:"needs_provision"`
	ProvisionRefused  bool     `json:"provision_refused"`
	NeedsBuildConsent bool     `json:"needs_build_consent"`
	NeedsManagedNode  bool     `json:"needs_managed_node"`
	MissingTools      []string `json:"missing_tools"`
	Blocked           bool     `json:"blocked"`
	Reason            string   `json:"reason"`
	Advisory          string   `json:"advisory"`
	Notes             []string `json:"notes"`
	Excluded          bool     `json:"excluded"`
}

// newPlanJSON builds the JSON view of plan with rows beside it.
func newPlanJSON(plan indexer.Plan, rows []listRow) planJSON {
	v := planJSON{
		RepoRoot:            plan.RepoRoot,
		Accuracy:            string(plan.Accuracy),
		ProvisionPolicy:     string(plan.ProvisionPolicy),
		Restrictions:        plan.Restrictions,
		Runner:              plan.Runner,
		Containers:          []string{},
		TimeoutMS:           plan.Timeout.Milliseconds(),
		Projects:            make([]planProjectJSON, 0, len(plan.Projects)),
		Toolchain:           make([]planToolJSON, 0, len(plan.Toolchain.Tools)),
		Steps:               make([]planStepJSON, 0, len(plan.Steps)),
		Unplanned:           []planLooseJSON{},
		NodeHeapMB:          plan.NodeHeapMB,
		MaxParallel:         plan.MaxParallel,
		AllowRepoBuild:      plan.AllowRepoBuild,
		BuildConsent:        languageSet(plan.BuildConsent),
		CIProved:            languageSet(plan.CIProved),
		MountLocalArtifacts: plan.MountLocalArtifacts,
		NPMInstall:          plan.NPMInstall,
		ManagedNode:         plan.ManagedNode,
		ContainerWorkcopy:   plan.ContainerWorkcopy,
		JavaOffline:         plan.JavaOffline,
		ManagedNodeBin:      plan.ManagedNodeBin,
		Sources:             map[string]int{},
		Note:                plan.Note,
		Rows:                rows,
	}
	if v.Rows == nil {
		v.Rows = []listRow{}
	}
	for l, on := range plan.Containers {
		if on {
			v.Containers = append(v.Containers, string(l))
		}
	}
	sort.Strings(v.Containers)
	for _, p := range plan.Projects {
		v.Projects = append(v.Projects, planProjectJSON{Language: string(p.Language), Dir: p.Dir, Markers: nonNilStrings(p.Markers)})
	}
	for _, t := range plan.Toolchain.Tools {
		v.Toolchain = append(v.Toolchain, planToolJSON{
			Tool: string(t.Tool), Present: t.Present, Path: t.Path, Version: t.Version,
			ProbeErr: t.ProbeErr, TimedOut: t.TimedOut, OffPath: t.OffPath,
		})
	}
	sort.Slice(v.Toolchain, func(i, j int) bool { return v.Toolchain[i].Tool < v.Toolchain[j].Tool })
	for _, s := range plan.Steps {
		missing := make([]string, 0, len(s.MissingTools))
		for _, t := range s.MissingTools {
			missing = append(missing, string(t))
		}
		v.Steps = append(v.Steps, planStepJSON{
			Language:          string(s.Project.Language),
			Dir:               s.Project.Dir,
			Indexer:           string(s.Indexer),
			PinVersion:        s.Pin.Version,
			Installed:         s.Installed.Indexer != "" || s.Installed.Path != "" || s.Installed.Image != "",
			InstalledVersion:  s.Installed.Version,
			InstalledPath:     s.Installed.Path,
			InstalledImage:    s.Installed.Image,
			Preexisting:       s.Installed.Preexisting,
			Shipped:           s.Installed.Shipped,
			ProbeTimedOut:     s.Installed.ProbeTimedOut,
			NeedsProvision:    s.NeedsProvision,
			ProvisionRefused:  s.ProvisionRefused,
			NeedsBuildConsent: s.NeedsBuildConsent,
			NeedsManagedNode:  s.NeedsManagedNode,
			MissingTools:      missing,
			Blocked:           s.Blocked,
			Reason:            s.Reason,
			Advisory:          s.Advisory,
			Notes:             nonNilStrings(s.Notes),
			Excluded:          s.Excluded,
		})
	}
	for _, l := range plan.Unplanned() {
		v.Unplanned = append(v.Unplanned, planLooseJSON{Language: string(l.Language), Files: l.Files, Dir: l.Dir, Why: l.Why})
	}
	for l, n := range plan.Sources {
		v.Sources[string(l)] = n
	}
	return v
}

// languageSet copies a per-language map to one keyed by language name.
func languageSet(m map[indexer.Language]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for l, on := range m {
		out[string(l)] = on
	}
	return out
}

// nonNilStrings returns s, or an empty slice when s is nil, so it encodes as [].
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
