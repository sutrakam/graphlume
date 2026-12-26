package tee

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// AnswersDir is where answers too long to send whole are kept, apart from the
// logs of commands so that neither pushes the other out.
const AnswersDir = Dir + "/answers"

// maxKept is the largest kept text Read returns.
const maxKept = 16 << 20

var (
	// ErrNotKept says no kept text has the id asked for: it never existed, or
	// it was pruned.
	ErrNotKept = errors.New("nothing is kept under that id")
	// ErrNotRedacted refuses a log that still holds a credential, such as one
	// written before logs were redacted.
	ErrNotRedacted = errors.New("the kept text still holds something that looks like a credential, so it is not served")
)

// answerID is the id Keep mints: it follows from the text alone, so the same
// answer always has the same one.
var answerID = regexp.MustCompile(`^ans-[0-9a-f]{16}$`)

// Kept is one text that can be read back by its id.
type Kept struct {
	ID    string
	Bytes int64
	At    time.Time
}

// Keep saves text, credentials redacted, under AnswersDir and returns its id.
// Keeping the same text again keeps one copy and renews its age.
func Keep(project, text string, now time.Time) (string, error) {
	dir := openDir(project)
	defer dir.close()
	if err := dir.ready(); err != nil {
		return "", err
	}
	if err := dir.root.Mkdir(filepath.FromSlash(AnswersDir), 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if fi, err := dir.root.Lstat(filepath.FromSlash(AnswersDir)); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", AnswersDir)
	}
	sum := sha256.Sum256([]byte(text))
	id := "ans-" + hex.EncodeToString(sum[:8])
	rel := filepath.FromSlash(AnswersDir + "/" + id + ".log")
	if fi, err := dir.root.Lstat(rel); err == nil && fi.Mode().IsRegular() {
		return id, dir.root.Chtimes(rel, now, now)
	}
	// Written beside its name and moved there, so a reader and a second writer
	// of the same text only ever see all of it.
	tmp := filepath.FromSlash(fmt.Sprintf("%s/%d-%s%s", AnswersDir, os.Getpid(), hex.EncodeToString(sum[8:16]), partialSuffix))
	f, err := dir.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	err = redactingCopy(f, strings.NewReader(text))
	if err = errors.Join(err, f.Close()); err == nil {
		err = dir.root.Rename(tmp, rel)
	}
	if err != nil {
		_ = dir.root.Remove(tmp)
		return "", err
	}
	dir.pruneDir(AnswersDir, now)
	return id, nil
}

// IsAnswer reports whether an id is one Keep minted, not a command's log.
func IsAnswer(id string) bool { return answerID.MatchString(id) }

// keptPath is the file an id names. An id is the name of a command's log,
// with or without its directory and suffix, or one Keep minted; anything else
// names nothing, so no id can reach another file.
func keptPath(id string) (string, bool) {
	id = strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(id)), Dir+"/"), ".log")
	switch {
	case answerID.MatchString(id):
		return filepath.FromSlash(AnswersDir + "/" + id + ".log"), true
	case logName.MatchString(id + ".log"):
		return filepath.FromSlash(Dir + "/" + id + ".log"), true
	}
	return "", false
}

// ReadKept returns the text kept under id.
func ReadKept(project, id string) (string, error) {
	rel, ok := keptPath(id)
	if !ok {
		return "", ErrNotKept
	}
	dir := openDir(project)
	defer dir.close()
	if dir.err != nil {
		return "", dir.err
	}
	fi, err := dir.root.Lstat(rel)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !fi.Mode().IsRegular()) {
		return "", ErrNotKept
	}
	if err != nil {
		return "", err
	}
	if fi.Size() > maxKept {
		return "", fmt.Errorf("the kept text is %d bytes, over the %d that are served", fi.Size(), maxKept)
	}
	f, err := dir.root.Open(rel)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxKept))
	if err != nil {
		return "", err
	}
	if clean, err := IsRedacted(strings.NewReader(string(raw))); err != nil || !clean {
		return "", errors.Join(err, ErrNotRedacted)
	}
	return string(raw), nil
}

// ListKept returns what can be read back, newest first. A success's log, kept
// only because it was not shown whole, is not in the list, whose reader looks
// for the last command that failed; ReadKept returns it by the name that the
// command's output gave.
func ListKept(project string) ([]Kept, error) {
	dir := openDir(project)
	defer dir.close()
	if dir.err != nil {
		return nil, dir.err
	}
	var out []Kept
	for _, d := range []string{Dir, AnswersDir} {
		f, err := dir.root.Open(filepath.FromSlash(d))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := f.ReadDir(-1)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			id := strings.TrimSuffix(e.Name(), ".log")
			if id == e.Name() || strings.HasSuffix(id, passedMark) || (d == Dir && !logName.MatchString(e.Name())) || (d == AnswersDir && !answerID.MatchString(id)) {
				continue
			}
			if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
				out = append(out, Kept{ID: id, Bytes: fi.Size(), At: fi.ModTime()})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}
