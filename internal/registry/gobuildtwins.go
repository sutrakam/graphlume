package registry

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// GoBuildTwins lists, as path:line, the other definitions of a Go symbol's name
// in its package that a build constraint keeps out of the same build:
// conn_linux.go and conn_windows.go both defining dial. A call names one of
// them in the index, so the others show no callers.
func (r *Registry) GoBuildTwins(ctx context.Context, runID, symbolID int64) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT sf.path, s.fqn, tf.path, t.fqn, t.start_line
		  FROM symbols s
		  JOIN files sf ON sf.id = s.file_id
		  JOIN symbols t ON t.index_run_id = s.index_run_id AND t.name = s.name AND t.kind = s.kind AND t.file_id <> s.file_id
		  JOIN files tf ON tf.id = t.file_id
		 WHERE s.id = ? AND s.index_run_id = ? AND sf.language = 'go' AND tf.language = 'go'
		   AND (s.flags | t.flags) & ? <> 0
		 ORDER BY tf.path, t.start_line`, symbolID, runID, model.SymbolFlagConditional)
	if err != nil {
		return nil, fmt.Errorf("registry: build twins of symbol %d: %w", symbolID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var from, fqn, twin, twinFQN string
		var line int
		if err := rows.Scan(&from, &fqn, &twin, &twinFQN, &line); err != nil {
			return nil, fmt.Errorf("registry: build twins of symbol %d: %w", symbolID, err)
		}
		if path.Dir(from) == path.Dir(twin) && strings.HasSuffix(from, "_test.go") == strings.HasSuffix(twin, "_test.go") &&
			fqn[strings.LastIndexByte(fqn, ':')+1:] == twinFQN[strings.LastIndexByte(twinFQN, ':')+1:] {
			out = append(out, fmt.Sprintf("%s:%d", twin, line))
		}
	}
	return out, rows.Err()
}

// BuildTwinNote explains an answer without callers for a symbol with twins, as
// GoBuildTwins lists them. Empty without any.
func BuildTwinNote(twins []string) string {
	if len(twins) == 0 {
		return ""
	}
	return "The same name is defined for another build at " + strings.Join(twins[:min(len(twins), 3)], ", ") +
		". A call is recorded against one of them only, so calls made in this one's build may be listed there: " +
		"no callers here does not mean it is unused."
}
