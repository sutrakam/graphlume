// Package procreg records GraphLume's long-running processes (serve, watch,
// ui, enrich) so that `graphlume ps` can list them and `graphlume reload`
// can reach them.
//
// Each process writes one file, <dir>/<pid>.json, when it starts and removes
// it when it ends. The directory is the user's own (beside the user config),
// never the repository's. A file left by a process that died is dropped the
// next time the registry is read. Nothing here is trusted as identity: before
// a process is signalled, enrich.OwnedCommand checks it is this user's
// GraphLume running the command its entry names.
package procreg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// Entry is one running process.
type Entry struct {
	PID     int    `json:"pid"`
	Command string `json:"command"` // serve, watch, ui, enrich
	Project string `json:"project"` // repository root
	Addr    string `json:"addr,omitempty"`
	Version string `json:"version"`
	Started int64  `json:"started_unix"`
	// Reloads says what SIGHUP re-reads; empty when the process has nothing
	// to reload.
	Reloads string `json:"reloads,omitempty"`
}

// Dir is where the entries live.
func Dir() (string, error) {
	p, err := config.UserConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "run"), nil
}

// Register records e for this process and returns the function that removes
// it. A registry that cannot be written is not an error worth failing a
// server over: the caller logs it and carries on.
func Register(e Entry) (func(), error) {
	dir, err := Dir()
	if err != nil {
		return func() {}, err
	}
	if err := ensureDir(dir); err != nil {
		return func() {}, err
	}
	e.PID = os.Getpid()
	if e.Started == 0 {
		e.Started = time.Now().Unix()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return func() {}, err
	}
	path := filepath.Join(dir, strconv.Itoa(e.PID)+".json")
	tmp, err := os.CreateTemp(dir, ".entry-*")
	if err != nil {
		return func() {}, err
	}
	name := tmp.Name()
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return func() {}, err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return func() {}, err
	}
	return func() {
		_ = os.Remove(path)
		_ = os.Remove(ctlPath(dir, e.PID))
		_ = os.Remove(resultPath(dir, e.PID))
	}, nil
}

// List returns the live entries, oldest first, removing those whose process
// is gone or is no longer the GraphLume command the entry names.
func List() ([]Entry, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, f := range files {
		if f.Type().IsRegular() && strings.HasSuffix(f.Name(), hubTokenSuffix) {
			sweepHubToken(dir, f.Name())
			continue
		}
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, f.Name())
		b, err := os.ReadFile(path) //nolint:gosec // G304: a regular file in the user's own registry directory
		if err != nil || len(b) > 64<<10 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(b, &e); err != nil || f.Name() != strconv.Itoa(e.PID)+".json" {
			continue
		}
		if e.PID != os.Getpid() && !enrich.OwnedCommand(e.PID, e.Command) {
			_ = os.Remove(path)
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Started != out[j].Started {
			return out[i].Started < out[j].Started
		}
		return out[i].PID < out[j].PID
	})
	return out, nil
}

// hubTokenSuffix names the file a `ui` hub keeps its token in,
// <dir>/<pid>.hub-token.
const hubTokenSuffix = ".hub-token"

// sweepHubToken removes a hub token whose `ui` process is gone or is no
// longer GraphLume's, so a token never outlives the hub that made it.
func sweepHubToken(dir, name string) {
	pid, err := strconv.Atoi(strings.TrimSuffix(name, hubTokenSuffix))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return
	}
	if !enrich.OwnedCommand(pid, "ui") {
		_ = os.Remove(filepath.Join(dir, name))
	}
}

func ensureDir(dir string) error {
	fi, err := os.Lstat(dir)
	switch {
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return fmt.Errorf("procreg: %s is not a directory", dir)
	case errors.Is(err, os.ErrNotExist):
		return os.MkdirAll(dir, 0o700)
	default:
		return err
	}
}
