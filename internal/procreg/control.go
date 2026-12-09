package procreg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// A control file lets one GraphLume command ask another process of the same
// user for something, with no network listener. The asker writes
// <dir>/<pid>.ctl; the target, which polls for it, removes it, acts, and
// writes <dir>/<pid>.result. Both sit in the user's own registry directory
// (mode 0700), so another user cannot plant or read either.

// ProfileRequest asks a process for a Go profile.
type ProfileRequest struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // heap, goroutine or cpu
	Seconds int    `json:"seconds,omitempty"`
}

// ProfileResult answers a ProfileRequest.
type ProfileResult struct {
	ID    string `json:"id"`
	Path  string `json:"path,omitempty"`
	Error string `json:"error,omitempty"`
}

// ErrNotOwned means the pid is not a GraphLume process of this user.
var ErrNotOwned = errors.New("not a GraphLume process of this user")

const controlPoll = 100 * time.Millisecond

func ctlPath(dir string, pid int) string    { return filepath.Join(dir, strconv.Itoa(pid)+".ctl") }
func resultPath(dir string, pid int) string { return filepath.Join(dir, strconv.Itoa(pid)+".result") }

// ServeProfiles polls this process's control file and answers each profile
// request with handle, which returns the path it wrote. It returns the
// function that stops the polling.
func ServeProfiles(handle func(ProfileRequest) (string, error)) func() {
	dir, err := Dir()
	if err != nil {
		return func() {}
	}
	pid := os.Getpid()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(controlPoll)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			b, err := readSmall(ctlPath(dir, pid))
			if err != nil {
				continue
			}
			_ = os.Remove(ctlPath(dir, pid))
			var req ProfileRequest
			if json.Unmarshal(b, &req) != nil || req.ID == "" {
				continue
			}
			res := ProfileResult{ID: req.ID}
			if p, err := handle(req); err != nil {
				res.Error = err.Error()
			} else {
				res.Path = p
			}
			_ = writeAtomic(dir, resultPath(dir, pid), res)
		}
	}()
	return func() { close(stop); <-done }
}

// RequestProfile asks pid, one of this user's registered GraphLume
// processes, for a profile, and waits for the answer. The entry is the one
// List vouches for, so a pid this user does not own is refused before
// anything is written.
func RequestProfile(pid int, req ProfileRequest, wait time.Duration) (Entry, ProfileResult, error) {
	entries, err := List()
	if err != nil {
		return Entry{}, ProfileResult{}, err
	}
	var target *Entry
	for i := range entries {
		if entries[i].PID == pid {
			target = &entries[i]
		}
	}
	if target == nil {
		return Entry{}, ProfileResult{}, fmt.Errorf("pid %d: %w (graphlume ps --all lists them)", pid, ErrNotOwned)
	}
	if pid != os.Getpid() && !enrich.OwnedCommand(pid, target.Command) {
		return Entry{}, ProfileResult{}, fmt.Errorf("pid %d: %w", pid, ErrNotOwned)
	}
	dir, err := Dir()
	if err != nil {
		return Entry{}, ProfileResult{}, err
	}
	if !ownedByMe(dir) {
		return Entry{}, ProfileResult{}, fmt.Errorf("the registry directory %s is not this user's", dir)
	}
	_ = os.Remove(resultPath(dir, pid))
	if err := writeAtomic(dir, ctlPath(dir, pid), req); err != nil {
		return *target, ProfileResult{}, err
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if b, err := readSmall(resultPath(dir, pid)); err == nil {
			var res ProfileResult
			if json.Unmarshal(b, &res) == nil && res.ID == req.ID {
				_ = os.Remove(resultPath(dir, pid))
				return *target, res, nil
			}
		}
		time.Sleep(controlPoll)
	}
	_ = os.Remove(ctlPath(dir, pid))
	return *target, ProfileResult{}, fmt.Errorf("pid %d did not answer within %s", pid, wait.Round(time.Second))
}

func readSmall(path string) ([]byte, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file in the user's own registry directory
	if err != nil {
		return nil, err
	}
	if len(b) > 4<<10 {
		return nil, errors.New("control file too large")
	}
	return b, nil
}

func writeAtomic(dir, path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ctl-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(b)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
