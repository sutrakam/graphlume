package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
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
	if auditPath == "" {
		auditPath = strings.TrimSpace(os.Getenv(auditLogEnv))
	}
	if auditPath == "" {
		return nil, nil, nil
	}
	if !filepath.IsAbs(auditPath) && cfg.RepoRoot != "" {
		// A relative path is the project's: a committed .mcp.json names
		// .graphlume/audit.jsonl, whatever directory the agent starts in.
		auditPath = filepath.Join(cfg.RepoRoot, auditPath)
	}
	aopts := auditOptions(cfg)
	if key, err := auditChainKey(); err == nil {
		aopts.ChainKey = key
	} else {
		g.Log().Warn("audit log: the seals of rotated files will not be signed", "error", err)
	}
	if (cfg.AuditSyslog != "" || cfg.AuditOTLPEndpoint != "") && download.Offline() {
		cleanup()
		return nil, nil, errors.New("audit.syslog and audit.otlp_endpoint send audit lines over the network, which " + download.OfflineEnv + " forbids; unset one or the other")
	}
	for _, mk := range []func() (auditfile.Sink, error){
		func() (auditfile.Sink, error) {
			if cfg.AuditSyslog == "" {
				return nil, nil
			}
			return auditfile.NewSyslogSink(cfg.AuditSyslog, "graphlume")
		},
		func() (auditfile.Sink, error) {
			if cfg.AuditOTLPEndpoint == "" {
				return nil, nil
			}
			return auditfile.NewOTLPSink(cfg.AuditOTLPEndpoint, "graphlume")
		},
	} {
		sink, err := mk()
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("audit: %w", err)
		}
		if sink != nil {
			aopts.Sinks = append(aopts.Sinks, sink)
			closers = append(closers, func() { _ = sink.Close() })
		}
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
