package tee

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// RedactAgain redacts the logs and kept answers of a project once more, for
// when the redaction rules have grown since they were written. A log the
// current rules would still change is not served (ReadKept); this makes it
// readable again and takes the credential off the disk. Copies kept raw on
// request (RawDir) are left as they are.
func RedactAgain(project string) error {
	dir := openDir(project)
	defer dir.close()
	if dir.err != nil {
		return dir.err
	}
	var errs error
	for _, d := range []string{Dir, AnswersDir} {
		h, err := dir.root.Open(filepath.FromSlash(d))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		entries, err := h.ReadDir(-1)
		errs = errors.Join(errs, err, h.Close())
		for _, e := range entries {
			if e.Type().IsRegular() && (logName.MatchString(e.Name()) || answerID.MatchString(strings.TrimSuffix(e.Name(), ".log"))) {
				errs = errors.Join(errs, dir.redactAgain(d+"/"+e.Name()))
			}
		}
	}
	return errs
}

// redactAgain rewrites one log beside itself and moves the result into place,
// keeping its time, which its age is counted from.
func (s *store) redactAgain(name string) error {
	rel := filepath.FromSlash(name)
	src, err := s.root.Open(rel)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = src.Close()
		}
	}()
	if clean, err := IsRedacted(src); err != nil || clean {
		return err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	fi, err := src.Stat()
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(rel), strconv.Itoa(os.Getpid())+"-"+strconv.FormatInt(fi.ModTime().UnixNano(), 36)+partialSuffix)
	dst, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = redactingCopy(dst, src)
	closed = true // before the rename, which Windows refuses over an open file
	if err = errors.Join(err, dst.Close(), src.Close()); err == nil {
		if err = s.root.Rename(tmp, rel); err == nil {
			return s.root.Chtimes(rel, fi.ModTime(), fi.ModTime())
		}
	}
	_ = s.root.Remove(tmp)
	return err
}
