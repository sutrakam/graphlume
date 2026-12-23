package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/auditfile"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

// openAuditLog opens the audit log at auditPath, falling back to
// GRAPHLUME_AUDIT_LOG, with the user's sinks, chain key and salt. A relative
// path is the project's. It returns nil, nil, nil when no log is kept, and
// otherwise the log and the func that closes it.
func openAuditLog(g *Global, cfg config.Config, auditPath string, gate *auditGate) (*devmcp.AuditLog, func(), error) {
	var closers []func()
	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	auditPath = auditLogPath(cfg, auditPath)
	if auditPath == "" {
		return nil, nil, nil
	}
	aopts := auditOptions(cfg)
	if key, err := auditChainKey(); err == nil {
		aopts.ChainKey = key
	} else {
		g.Log().Warn("audit log: the seals of rotated files will not be signed", "error", err)
	}
	if (auditSyslogIsNetwork(cfg.AuditSyslog) || cfg.AuditOTLPEndpoint != "") && download.Offline() {
		cleanup()
		return nil, nil, errors.New("audit.syslog (udp:// or tcp://) and audit.otlp_endpoint send audit lines over the network, which " + download.OfflineEnv + " forbids; unset one or the other")
	}
	exportFile := auditExportFile(cfg)
	if exportFile != "" && filepath.Clean(exportFile) == filepath.Clean(auditPath) {
		cleanup()
		return nil, nil, fmt.Errorf("audit: the export file %s is the audit log itself; name another file", exportFile)
	}
	for _, mk := range []struct {
		name string
		make func() (auditfile.Sink, error)
	}{
		{"audit.syslog", func() (auditfile.Sink, error) {
			if cfg.AuditSyslog == "" {
				return nil, nil
			}
			return auditfile.NewSyslogSink(cfg.AuditSyslog, "graphlume")
		}},
		{"audit.otlp_endpoint", func() (auditfile.Sink, error) {
			if cfg.AuditOTLPEndpoint == "" {
				return nil, nil
			}
			return auditfile.NewOTLPSink(cfg.AuditOTLPEndpoint, "graphlume")
		}},
		{"audit.export_file", func() (auditfile.Sink, error) {
			if exportFile == "" {
				return nil, nil
			}
			return auditfile.NewFileSink(exportFile)
		}},
	} {
		sink, err := mk.make()
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("audit: %w", err)
		}
		if sink == nil {
			continue
		}
		name := mk.name
		// Exporting never fails a call: a line a sink cannot deliver is
		// dropped and counted. The first drop is said once, the total when
		// the log closes.
		if dr, ok := sink.(auditfile.DropReporter); ok {
			dr.SetDropNotice(func() {
				g.Log().Warn("audit export: dropping lines; the audit log keeps them, the export does not", "sink", name)
			})
		}
		aopts.Sinks = append(aopts.Sinks, sink)
		closers = append(closers, func() {
			if err := sink.Close(); err != nil {
				g.Log().Warn("audit export: close", "sink", name, "error", err)
			}
			if dr, ok := sink.(auditfile.DropReporter); ok && dr.Dropped() > 0 {
				g.Log().Warn("audit export: lines dropped", "sink", name, "dropped", dr.Dropped())
			}
		})
	}
	w, err := auditfile.Open(auditPath, aopts)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	if cfg.AuditCompliance && gate != nil {
		gate.set(w.Ready)
	}
	// Lines go through one writer goroutine that takes the lock once per
	// burst; closing it writes what is queued and records the drops.
	bw := auditfile.NewBatcher(w)
	closers = append(closers, func() {
		_ = bw.Close()
		if n := w.Dropped(); n > 0 {
			g.Log().Warn("audit log: lines dropped because another process held the log's lock for longer than the wait",
				"path", auditPath, "dropped", n, "wait", auditfile.DefaultLockWait)
		}
	})
	audit := devmcp.NewAuditLog(bw)
	// The argument hash is salted per user and the salt persists, so a
	// user's logs compare across restarts. Without it the log still
	// records no arguments; only the hashes stop matching across runs.
	if salt, err := loadAuditSalt(); err == nil {
		audit.SetSalt(salt)
	} else {
		g.Log().Warn("audit log: the argument hash salt could not be kept; hashes will not compare across restarts", "error", err)
	}

	return audit, cleanup, nil
}

// auditLogPath is the file the audit log is kept in: auditPath (the flag),
// else GRAPHLUME_AUDIT_LOG; empty when no log is kept.
func auditLogPath(cfg config.Config, auditPath string) string {
	if auditPath == "" {
		auditPath = strings.TrimSpace(os.Getenv(auditLogEnv))
	}
	if auditPath != "" && !filepath.IsAbs(auditPath) && cfg.RepoRoot != "" {
		// A relative path is the project's: a committed .mcp.json names
		// .graphlume/audit.jsonl, whatever directory the agent starts in.
		auditPath = filepath.Join(cfg.RepoRoot, auditPath)
	}
	return auditPath
}

// auditExportEnv names a JSON-lines file every audit line is also appended
// to; it wins over audit.export_file in the user config.
const auditExportEnv = "GRAPHLUME_AUDIT_EXPORT_FILE"

// auditExportFile is the export file in force: GRAPHLUME_AUDIT_EXPORT_FILE,
// else audit.export_file, a relative path taken from the project's root.
// Empty means no file export.
func auditExportFile(cfg config.Config) string {
	p := strings.TrimSpace(os.Getenv(auditExportEnv))
	if p == "" {
		p = cfg.AuditExportFile
	}
	if p != "" && !filepath.IsAbs(p) && cfg.RepoRoot != "" {
		p = filepath.Join(cfg.RepoRoot, p)
	}
	return p
}

// auditSyslogIsNetwork reports whether the syslog address leaves the machine:
// anything but a unix:// socket.
func auditSyslogIsNetwork(addr string) bool {
	return addr != "" && !strings.HasPrefix(addr, "unix://")
}
