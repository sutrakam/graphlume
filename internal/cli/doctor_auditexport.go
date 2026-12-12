package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// auditExportCheck reports the audit exports the user config (and
// GRAPHLUME_AUDIT_EXPORT_FILE) turn on: audit.syslog, audit.otlp_endpoint and
// audit.export_file. It checks each setting the way a server opening its
// audit log would, without sending anything or creating a file (doctor makes
// no network request). Lines dropped at run time are counted by the server
// that drops them and said in its log. Nothing is reported when no export is
// configured, which is the default.
func auditExportCheck(cfg config.Config) (check, bool) {
	file := auditExportFile(cfg)
	if cfg.AuditSyslog == "" && cfg.AuditOTLPEndpoint == "" && file == "" {
		return check{}, false
	}
	c := check{Name: "audit export", Status: "ok"}
	var on, problems []string
	if a := cfg.AuditSyslog; a != "" {
		if _, _, err := auditfile.ParseSyslogAddr(a); err != nil {
			problems = append(problems, "audit.syslog: "+err.Error())
		} else {
			on = append(on, "syslog "+a)
		}
	}
	if e := cfg.AuditOTLPEndpoint; e != "" {
		if !strings.HasPrefix(e, "http://") && !strings.HasPrefix(e, "https://") {
			problems = append(problems, fmt.Sprintf("audit.otlp_endpoint %q: want an http:// or https:// URL", e))
		} else {
			on = append(on, "otlp "+e)
		}
	}
	if file != "" {
		if err := exportFileUsable(file); err != nil {
			problems = append(problems, "audit export file: "+err.Error())
		} else {
			on = append(on, "file "+file+" (schema "+auditfile.SchemaID+")")
		}
	}
	if len(problems) > 0 {
		c.Status = "fail"
		c.Detail = strings.Join(problems, "; ")
		c.Impact = "a server or `tool call` with an audit log refuses to start until it is fixed"
		c.Remedy = "fix or remove the setting in your user config (audit: block) or GRAPHLUME_AUDIT_EXPORT_FILE"
		return c, true
	}
	c.Detail = strings.Join(on, "; ") + "; used while an audit log is kept (--audit-log or GRAPHLUME_AUDIT_LOG); a line an export cannot take is dropped and counted, never the call"
	if (auditSyslogIsNetwork(cfg.AuditSyslog) || cfg.AuditOTLPEndpoint != "") && download.Offline() {
		c.Status = "warn"
		c.Impact = download.OfflineEnv + " forbids network exports: a server with an audit log refuses to start"
		c.Remedy = "unset " + download.OfflineEnv + ", or use audit.export_file or a unix:// syslog socket"
	}
	return c, true
}

// exportFileUsable reports why path cannot be the export file: a link, a
// directory, or a parent that is not a directory. It creates nothing.
func exportFileUsable(path string) error {
	fi, err := os.Lstat(path)
	switch {
	case err == nil:
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a link; the export is never written through one", path)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	// Not there yet: the nearest existing ancestor must be a directory.
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		fi, err := os.Stat(dir)
		if err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("%s is not a directory", dir)
			}
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if parent := filepath.Dir(dir); parent == dir {
			return nil
		}
	}
}
