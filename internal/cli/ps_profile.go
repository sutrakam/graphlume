package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/spf13/cobra"
)

// `graphlume ps profile` takes a Go profile of a running GraphLume process
// without a debug port: the request goes through the process registry's
// control file, which only this user can write, and the target writes the
// profile into its own project's .graphlume/profiles/.

const (
	psProfileDefaultSeconds = 30
	psProfileMaxSeconds     = 300
	psProfileDir            = "profiles"
)

func validPsProfileKind(kind string) bool {
	return kind == "heap" || kind == "goroutine" || kind == "cpu"
}

// writeRequestedProfile runs in the target process: it writes the requested
// profile under root's .graphlume/profiles/ and returns the path. The
// location is never taken from the request.
func writeRequestedProfile(root string, r procreg.ProfileRequest) (string, error) {
	if !validPsProfileKind(r.Kind) {
		return "", fmt.Errorf("kind %q: want heap, goroutine or cpu", r.Kind)
	}
	dir := filepath.Join(root, IndexDir, psProfileDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%d-%d.pprof", r.Kind, os.Getpid(), time.Now().Unix())
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a fixed name under this project's profiles directory
	if err != nil {
		return "", err
	}
	var werr error
	switch r.Kind {
	case "cpu":
		secs := min(max(r.Seconds, 1), psProfileMaxSeconds)
		if werr = pprof.StartCPUProfile(f); werr == nil {
			time.Sleep(time.Duration(secs) * time.Second)
			pprof.StopCPUProfile()
		}
	case "heap":
		runtime.GC() // what is live, not garbage
		werr = pprof.Lookup("heap").WriteTo(f, 0)
	default:
		werr = pprof.Lookup(r.Kind).WriteTo(f, 0)
	}
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func newPsProfileCmd(g *Global) *cobra.Command {
	var kind string
	var seconds int
	cmd := &cobra.Command{
		Use:   "profile <pid>",
		Short: "Take a Go profile of a running GraphLume process",
		Long: `Asks one of this user's running GraphLume processes (see 'graphlume ps') to
write a Go profile of itself into its project's .graphlume/profiles/, and prints
where it went. Read it with 'go tool pprof'.

--kind heap and goroutine are instant; cpu samples for --seconds. The request
travels through a file only this user can write: no network listener is
opened, and another user's process is refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, err := strconv.Atoi(args[0])
			if err != nil || pid <= 0 {
				return fmt.Errorf("%w: profile %q: give a pid from graphlume ps", errInvalidArgument, args[0])
			}
			if !validPsProfileKind(kind) {
				return fmt.Errorf("%w: --kind %q: want heap, goroutine or cpu", errInvalidArgument, kind)
			}
			if seconds < 1 || seconds > psProfileMaxSeconds {
				return fmt.Errorf("%w: --seconds %d: want 1 to %d", errInvalidArgument, seconds, psProfileMaxSeconds)
			}
			wait := 15 * time.Second
			if kind == "cpu" {
				wait += time.Duration(seconds) * time.Second
			}
			req := procreg.ProfileRequest{
				ID: strconv.FormatInt(time.Now().UnixNano(), 36), Kind: kind, Seconds: seconds,
			}
			entry, res, err := procreg.RequestProfile(pid, req, wait)
			if err != nil {
				return err
			}
			if res.Error != "" {
				return fmt.Errorf("pid %d could not write the %s profile: %s", pid, kind, res.Error)
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"pid": pid, "kind": kind, "path": res.Path, "project": entry.Project})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Wrote the %s profile of pid %d (%s) to %s\nRead it with: go tool pprof %s\n",
				kind, pid, entry.Command, res.Path, res.Path)
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "heap", "profile kind: heap, goroutine or cpu")
	cmd.Flags().IntVar(&seconds, "seconds", psProfileDefaultSeconds, "how long a cpu profile samples")
	return cmd
}
