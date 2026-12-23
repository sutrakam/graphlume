package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/semantic/builtin"
	"github.com/sutrakam/graphlume/internal/semantic/fetch"
)

// Doctor's exit status: every check ok (or, without --fail-on warn, only
// warnings), warnings under --fail-on warn (--strict is its deprecated alias),
// or at least one blocking failure.
const (
	doctorHealthy  = 0
	doctorDegraded = 1
	doctorBlocking = exitCodeOperational
)

// doctorExit is the exit status for checks. A warning says what to do and
// does not stop anything from working, so it fails the run only when the
// caller asked for that (--fail-on warn, for a CI gate).
func doctorExit(checks []check, strict bool) int {
	code := doctorHealthy
	for _, c := range checks {
		switch c.Status {
		case "fail":
			return doctorBlocking
		case "warn":
			if strict {
				code = doctorDegraded
			}
		}
	}
	return code
}

// renderDoctor prints the checks and returns doctor's exit status as an
// error: nil when healthy (or only warning without --fail-on warn), exit 1
// when degraded under --fail-on warn, exit 3 when blocking.
func renderDoctor(cmd *cobra.Command, g *Global, checks []check, prec *precisionReport, strict bool) error {
	code := doctorExit(checks, strict)
	if err := writeChecks(cmd, g, checks, prec, map[string]any{"exit_code": code}); err != nil {
		return err
	}
	if !g.JSON && !strict && countStatus(checks, "warn") > 0 && countStatus(checks, "fail") == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "Warnings do not fail doctor; pass --fail-on warn to exit 1 on them.")
	}
	switch code {
	case doctorBlocking:
		err := fmt.Errorf("%d check(s) failed", countStatus(checks, "fail"))
		if g.JSON {
			// The report is the one JSON document on stdout; the failure is
			// said on stderr, not as a second document after it.
			errorLine(cmd.ErrOrStderr(), err.Error())
			return &ExitCodeError{Code: code, Legacy: 2, Silent: true, Err: err}
		}
		return &ExitCodeError{Code: code, Legacy: 2, Err: err}
	case doctorDegraded:
		// Each warning already says what to do; the status is for scripts.
		return &ExitCodeError{Code: code, Silent: true,
			Err: fmt.Errorf("%d check(s) degraded", countStatus(checks, "warn"))}
	}
	return nil
}

func countStatus(checks []check, status string) int {
	n := 0
	for _, c := range checks {
		if c.Status == status {
			n++
		}
	}
	return n
}

// policyChecks report the OS policy file and where it came from, the
// restrictions in force and which layer set each, and the settings a weaker
// layer wrote that tried to relax one.
func policyChecks(cfg config.Config) []check {
	pf := cfg.OSPolicy
	policy := check{Name: "os policy", Status: "ok"}
	switch {
	case pf.Path == "":
		policy.Detail = "none: this system has no policy file location"
	case !pf.Found:
		policy.Detail = "none (" + pf.Path + " does not exist)"
	case pf.Err != nil:
		policy.Status = "fail"
		policy.Detail = pf.Err.Error()
		policy.Impact = "none of its restrictions are applied, so it locks nothing on this machine"
		policy.Remedy = policyRemedy(pf.Path)
	default:
		policy.Detail = "active: " + pf.Path
	}
	out := []check{policy}

	restrictions := check{Name: "restrictions", Status: "ok", Detail: "none"}
	if src := cfg.RestrictionSources(); len(src) > 0 {
		restrictions.Detail = strings.Join(src, "; ")
	}
	out = append(out, restrictions)

	rejected := check{Name: "rejected overrides", Status: "ok", Detail: "none"}
	if n := len(cfg.RejectedOverrides); n > 0 {
		rejected.Status = "warn"
		rejected.Detail = fmt.Sprintf("%d %s tried to relax a restriction and %s ignored", n,
			plural(n, "setting", "settings"), plural(n, "was", "were"))
		rejected.Impact = "these settings have no effect"
		rejected.Remedy = "remove them: a weaker layer (environment, user config, .graphlume.yml) can only tighten what a stronger one set"
		for _, o := range cfg.RejectedOverrides {
			rejected.Examples = append(rejected.Examples, fmt.Sprintf("%s: %s: %s (%s)", o.Layer, o.Key, o.Value, o.Reason))
		}
	}
	return append(out, rejected)
}

// policyRemedy says how an administrator makes the policy file at path one
// the loader accepts.
func policyRemedy(path string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("as an administrator, give the file to Administrators and let only Administrators and SYSTEM write it "+
			"(icacls %q /setowner Administrators && icacls %q /inheritance:r /grant:r Administrators:F SYSTEM:F Users:R), "+
			"and correct any key or value the error names", path, path)
	}
	return fmt.Sprintf("as root: chown root %s %s && chmod 644 %s && chmod 755 %s, "+
		"and correct any key or value the error names", path, filepath.Dir(path), path, filepath.Dir(path))
}

// semanticModelCheck verifies the cached semantic model from the file alone
// (its size and SHA-256 against the pin) and against the allow-list of the
// restrictions. It never dials.
func semanticModelCheck(cfg config.Config) check {
	c := check{Name: "semantic model", Status: "ok"}
	consent := cfg.Semantic
	id := strings.TrimSpace(consent.Model)
	if id == "" {
		id = semanticDefaultName
	}
	pin, ok := lookupSemanticPin(id)
	if !ok {
		if consent.Enabled {
			c.Status = "warn"
			c.Detail = fmt.Sprintf("your user config names the model %q, which this build does not know", id)
			c.Remedy = "run `graphlume semantic enable` to switch to the model this build pins"
			return c
		}
		c.Detail = "off"
		return c
	}
	consented := consent.Covers(pin.ModelID, pin.SHA256)
	if builtin.Has(pin) {
		if err := fetch.Permitted(cfg.Restrictions, pin); err != nil && consented {
			c.Status = "warn"
			c.Detail = err.Error()
			c.Impact = "semantic search will not load the built-in model; answers are lexical only"
			c.Remedy = "ask whoever manages " + cfg.Restrictions.ModelSHA256.By + " to allow sha256 " + pin.SHA256 +
				", or run `graphlume semantic disable`"
			return c
		}
		state := "semantic search is off"
		if consented {
			state = "semantic search is on"
		}
		c.Detail = fmt.Sprintf("%s built into this binary: sha256 %s matches the pin (%s)", pin.ModelID, pin.SHA256, state)
		return c
	}
	path := filepath.Join(fetch.DefaultCacheDir(), pin.AssetName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if !consented {
			c.Detail = "off (no model in the cache)"
			return c
		}
		c.Status = "warn"
		c.Detail = fmt.Sprintf("semantic search is on, but %s is not in the cache", path)
		c.Impact = "search answers are lexical only"
		c.Remedy = "run `graphlume semantic enable --model-dir DIR` from a copy, or use a release binary, which has the model built in"
		return c
	}
	if err := fetch.Verify(path, pin); err != nil {
		c.Status = "fail"
		c.Detail = err.Error()
		c.Impact = "the cached file is not the pinned model; semantic search refuses it and answers are lexical only"
		c.Remedy = "run `graphlume semantic disable --purge-model`, then `graphlume semantic enable` to fetch the pinned asset again"
		return c
	}
	if err := fetch.Permitted(cfg.Restrictions, pin); err != nil {
		c.Status = "warn"
		c.Detail = err.Error()
		c.Impact = "semantic search will not load it; answers are lexical only"
		c.Remedy = "ask whoever manages " + cfg.Restrictions.ModelSHA256.By + " to allow sha256 " + pin.SHA256 +
			", or run `graphlume semantic disable --purge-model`"
		return c
	}
	state := "in the cache; semantic search is off"
	if consented {
		state = "semantic search is on"
	}
	c.Detail = fmt.Sprintf("%s verified offline: sha256 %s matches the pin (%s)", pin.ModelID, pin.SHA256, state)
	return c
}

// auditRedactionCheck applies enforce_audit_redaction to the audit logs this
// project writes (.graphlume/audit.jsonl, and $GRAPHLUME_AUDIT_LOG when set).
// This build never writes a call's arguments, so what can break the rule is
// a log written before 1.0.1 that still holds them. Nothing is reported when
// no restriction enforces redaction.
func auditRedactionCheck(cfg config.Config) (check, bool) {
	r := cfg.Restrictions
	if !r.AuditRedactionEnforced() {
		return check{}, false
	}
	c := check{Name: "audit redaction", Status: "ok"}
	logs := []string{filepath.Join(cfg.RepoRoot, IndexDir, "audit.jsonl")}
	if env := strings.TrimSpace(os.Getenv(auditLogEnv)); env != "" && filepath.Clean(env) != logs[0] {
		logs = append(logs, env)
	}
	checked := 0
	for _, path := range logs {
		// Opened within its own directory: the name comes from the
		// environment, and a log is a file, never a path to climb out of.
		f, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			continue
		}
		sum, err := mcp.SummarizeAudit(f, mcp.AuditSummaryOptions{})
		_ = f.Close()
		if err != nil {
			c.Status = "fail"
			c.Detail = fmt.Sprintf("%s cannot be read: %v", path, err)
			c.Remedy = "check the file's permissions, or move it aside"
			return c, true
		}
		checked++
		if n := sum.LegacyArgumentEvents; n > 0 {
			c.Status = "fail"
			c.Detail = fmt.Sprintf("%s holds the arguments of %d call(s), and %s requires them redacted", path, n, r.AuditRedactionBy)
			c.Impact = "task text or pasted content an agent sent is kept in that file"
			c.Remedy = "stop the servers writing it, then run `graphlume stats --purge-args " + path + "`"
			c.Examples = append(c.Examples, path)
			return c, true
		}
	}
	c.Detail = fmt.Sprintf("enforced (%s): this build never writes arguments; %d audit %s checked, none holds them",
		r.AuditRedactionBy, checked, plural(checked, "log", "logs"))
	return c, true
}

// repoBuildConsentCheck reports recorded consents to run this repository's
// build that no longer apply: the repository at the path is not the one the
// yes was given for, or the yes was recorded without an identity. It reports
// nothing when there are none.
func repoBuildConsentCheck(cfg config.Config) (check, bool) {
	probs := cfg.RepoBuildConsentProblems()
	if len(probs) == 0 {
		return check{}, false
	}
	return check{
		Name:   "repo build consent",
		Status: "warn",
		Detail: strings.Join(probs, "; "),
		Impact: "these languages' builds do not run until agreed to again; a run that cannot ask refuses them",
		Remedy: "run 'graphlume init' at a terminal to answer again for this repository, or pass --allow-repo-build for one run",
	}, true
}
