// Package tee runs a command, shows an agent a shortened form of its output,
// and keeps the whole of it when the command fails or a part is not shown.
//
// What is shown can be lossy because what is kept is not: the log under
// .graphlume/tee holds every line the command printed, with credentials
// redacted as it is written by the redactor the shown form goes through. So
// nobody has to run a command again to see the rest of what it printed, which
// a build or a migration may not allow. A raw copy is kept under
// .graphlume/tee/raw only when asked for (KeepRaw), and nothing shown to an
// agent names it. When the log cannot be written, the output is shown whole
// instead.
package tee

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sutrakam/graphlume/internal/compress"
	"github.com/sutrakam/graphlume/internal/hookindex"
)

// Dir is where logs are kept, relative to the project.
const Dir = ".graphlume/tee"

// RawDir is where the unredacted copies KeepRaw asks for are kept.
const RawDir = Dir + "/raw"

const (
	// readLimit is how much of an output is read back to be shown; of a longer
	// one its beginning and its end are.
	readLimit = 4 << 20
	showHead  = 256 << 10
	showTail  = 768 << 10

	// stopDelay is how long a command asked to stop has to do it.
	stopDelay = 2 * time.Second
)

// Options says what to run and how to show it.
type Options struct {
	// Root is the project, or "" outside one: nothing is then kept.
	Root string
	// Cwd is where the command runs, "" for this process's directory.
	Cwd string
	// Shell and Command: Command is run by Shell -c. Args are its words, as
	// far as they are known, and say what kind of output to expect. With no
	// Shell, Args are run as they are, without a shell, and Shown says so.
	Shell   string
	Command string
	Args    []string
	Stdin   io.Reader

	MaxTokens int
	AlwaysTee bool
	// KeepRaw also keeps an unredacted copy, under RawDir, of the log of a
	// command that failed or was run with AlwaysTee, for a person. Shown never
	// names it.
	KeepRaw bool

	// Index opens the project's index; nil, or a nil result, shows no code.
	Index func() *hookindex.Index
	Now   func() time.Time
}

// Result is what a run came to.
type Result struct {
	// Shown is what to print.
	Shown    string
	ExitCode int
	RawBytes int64
	// Log is the saved log, credentials redacted, relative to the project,
	// or "".
	Log string
	// RawLog is the unredacted copy KeepRaw asked for, or "". It is for a
	// person and never part of Shown.
	RawLog string
}

// output is the file a command prints to. A file and not a pipe: what the
// command leaves running keeps a working standard output after this program
// is gone, nothing is held in memory, and if this program is killed what was
// printed until then is still there.
type output struct {
	f      *os.File
	remove func()
	size   int64
}

// read is the output, or when it is long its beginning, its end, and of the
// part between them what compress.Skim keeps.
func (o *output) read(args []string) (string, error) {
	if o.size <= readLimit {
		b := make([]byte, o.size)
		_, err := o.f.ReadAt(b, 0)
		if errors.Is(err, io.EOF) {
			err = nil
		}
		return string(b), err
	}
	head, tail := make([]byte, showHead), make([]byte, showTail)
	if _, err := o.f.ReadAt(head, 0); err != nil {
		return "", err
	}
	if _, err := o.f.ReadAt(tail, o.size-showTail); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	h, t := string(head), string(tail)
	from, to := int64(showHead), o.size-showTail
	if i := strings.LastIndexByte(h, '\n'); i >= 0 {
		h = h[:i+1]
		from = int64(i + 1)
	} else {
		h += "\n"
	}
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
		to += int64(i + 1)
	}
	between, err := compress.Skim(io.NewSectionReader(o.f, from, to-from), args)
	if err != nil {
		return "", err
	}
	return h + between + t, nil
}

// NoShellNote is the line Shown carries when the command ran without a shell.
const NoShellNote = "[graphlume] no POSIX shell found; the command ran without one"

// Run runs the command and shortens what it printed. An error is returned
// only when the command could not be run or its output not be read.
func Run(ctx context.Context, o Options) (Result, error) {
	if o.Shell == "" && len(o.Args) == 0 {
		return Result{ExitCode: 127}, fmt.Errorf("no shell to run %q and no words to run without one", o.Command)
	}
	res, err := run(ctx, o)
	if o.Shell == "" && err == nil {
		res.Shown = join(NoShellNote, res.Shown)
	}
	return res, err
}

func run(ctx context.Context, o Options) (Result, error) {
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	dir := openDir(o.Root)
	defer dir.close()
	out, err := dir.output()
	if err != nil {
		return Result{ExitCode: 127}, fmt.Errorf("a file for the command's output: %w", err)
	}
	defer out.remove()
	defer func() { _ = out.f.Close() }()

	flag := "-c"
	if runtime.GOOS == "windows" && strings.EqualFold(strings.TrimSuffix(filepath.Base(o.Shell), ".exe"), "cmd") {
		flag = "/c"
	}
	cmd := exec.CommandContext(ctx, o.Shell, flag, o.Command)
	if o.Shell == "" {
		cmd = exec.CommandContext(ctx, o.Args[0], o.Args[1:]...)
	}
	cmd.Dir, cmd.Stdin = o.Cwd, o.Stdin
	cmd.Stdout, cmd.Stderr = out.f, out.f // one file: the order it was printed in
	cmd.WaitDelay = stopDelay
	if runtime.GOOS != "windows" {
		// Ended, not killed: a test runner prints its results when asked to stop.
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	if err := cmd.Start(); err != nil {
		return Result{ExitCode: 127}, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	waitErr := cmd.Wait()
	res := Result{ExitCode: exitCode(cmd.ProcessState, waitErr)}
	fi, err := out.f.Stat()
	if err != nil {
		return res, err
	}
	// What a process left running prints from here on is not the command's.
	out.size = fi.Size()
	res.RawBytes = out.size
	raw, err := out.read(o.Args)
	if err != nil {
		return res, fmt.Errorf("read the command's output: %w", err)
	}

	code := codeIndex{index: o.Index, root: o.Root, cwd: o.Cwd}
	shown, cut := compress.Shorten(raw, compress.Options{MaxTokens: o.MaxTokens, Args: o.Args, Symbol: code.symbol})
	res.Shown = shown
	cut = cut || out.size > readLimit
	asked := res.ExitCode != 0 || o.AlwaysTee
	if !asked && !cut || out.size == 0 {
		dir.prune(now())
		return res, nil
	}
	slice := ""
	if res.ExitCode != 0 {
		slice = code.slice(raw)
	}
	log, rawLog, err := dir.save(out, o.Command, now(), o.KeepRaw && asked, !asked)
	if err != nil {
		// Nothing kept the rest, so all of it is shown.
		note := UnsavedNote + err.Error()
		if out.size > readLimit {
			note += "; it is too long to show whole, so the lines marked omitted are lost"
		}
		res.Shown = join(compress.ScrubSecrets(strings.TrimRight(raw, "\n")), slice, note)
		return res, nil
	}
	res.Log, res.RawLog = log, rawLog
	dir.prune(now())
	note := SavedNote
	if cut {
		// The one line that says what is shown is not all of it, and where
		// the rest is.
		note = ShortenedNote
	}
	res.Shown = join(res.Shown, slice, note+log)
	return res, nil
}

// UnsavedNote is the line that says nothing was kept, followed by the reason.
const UnsavedNote = "[graphlume tee] raw output could not be saved: "

// SavedNote is the line that names the kept log, followed by its path.
const SavedNote = "[graphlume tee] full output saved, credentials redacted: "

// ShortenedNote is SavedNote for output that was cut to its budget.
const ShortenedNote = "[graphlume tee] shortened; full output saved, credentials redacted: "

func join(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, "\n")
}

// exitCode is the command's own code, or 128 and the signal that ended it, as
// a shell reports it.
func exitCode(ps *os.ProcessState, err error) int {
	if ps == nil {
		return 1
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	if c := ps.ExitCode(); c >= 0 {
		return c
	}
	if err != nil {
		return 1
	}
	return 0
}

// store is the tee directory, reached through an os.Root so that no link in a
// checkout can send a log outside the project.
type store struct {
	root *os.Root
	err  error
}

func openDir(project string) *store {
	if project == "" {
		return &store{err: errors.New("not in a project")}
	}
	root, err := os.OpenRoot(project)
	return &store{root: root, err: err}
}

func (s *store) close() {
	if s.root != nil {
		_ = s.root.Close()
	}
}

// ready creates the directory, which is done only when there is a log to
// write, and makes sure Git ignores it.
func (s *store) ready() error {
	if s.err != nil {
		return s.err
	}
	for _, d := range []string{".graphlume", Dir} {
		if err := s.root.Mkdir(filepath.FromSlash(d), 0o750); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, err := s.root.Lstat(filepath.FromSlash(d))
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", d)
		}
	}
	f, err := s.root.OpenFile(filepath.FromSlash(".graphlume/.gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = f.WriteString("*\n")
		return errors.Join(err, f.Close())
	}
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

const partialSuffix = ".partial"

// output opens the file a command prints to: beside the logs when there is a
// directory for them, where a run that was killed leaves it to be found, and
// else among the system's temporary files, so that a command that succeeds
// creates nothing in the project.
func (s *store) output() (*output, error) {
	if s.err == nil {
		fi, err := s.root.Lstat(filepath.FromSlash(".graphlume"))
		if err == nil && fi.IsDir() {
			fi, err = s.root.Lstat(filepath.FromSlash(Dir))
		}
		if err == nil && fi.IsDir() {
			rel := filepath.FromSlash(Dir + "/" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + partialSuffix)
			if f, err := s.root.OpenFile(rel, os.O_RDWR|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600); err == nil {
				return &output{f: f, remove: func() { _ = s.root.Remove(rel) }}, nil
			}
		}
	}
	// 0600, under a name that cannot be guessed.
	f, err := os.CreateTemp("", "graphlume-wrap-*")
	if err != nil {
		return nil, err
	}
	name := f.Name()
	return &output{f: f, remove: func() { _ = os.Remove(name) }}, nil
}

// save writes the log, credentials redacted, and when keepRaw is set an
// unredacted copy under RawDir; it returns both paths. passed marks the log of
// a success nobody asked to keep.
func (s *store) save(o *output, command string, now time.Time, keepRaw, passed bool) (string, string, error) {
	if err := s.ready(); err != nil {
		return "", "", err
	}
	end := ".log"
	if passed {
		end = passedMark + end
	}
	// The hash names the run; a second one within the second gets another.
	for try := range 100 {
		sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%d", command, now.UnixNano(), os.Getpid(), try))
		name := now.Format("20060102-150405") + "-" + hex.EncodeToString(sum[:4]) + end
		rel := Dir + "/" + name
		f, err := s.root.OpenFile(filepath.FromSlash(rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		err = redactingCopy(f, io.NewSectionReader(o.f, 0, o.size))
		if err = errors.Join(err, f.Close()); err != nil {
			_ = s.root.Remove(filepath.FromSlash(rel))
			return "", "", err
		}
		rawRel := ""
		if keepRaw {
			// A raw copy that cannot be written leaves the redacted log.
			rawRel, _ = s.saveRaw(o, name)
		}
		return rel, rawRel, nil
	}
	return "", "", errors.New("no free name for the log")
}

// saveRaw writes the unredacted copy of the output under RawDir.
func (s *store) saveRaw(o *output, name string) (string, error) {
	if err := s.root.Mkdir(filepath.FromSlash(RawDir), 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if fi, err := s.root.Lstat(filepath.FromSlash(RawDir)); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", RawDir)
	}
	rel := RawDir + "/" + name
	f, err := s.root.OpenFile(filepath.FromSlash(rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.NewSectionReader(o.f, 0, o.size))
	if err == nil && n != o.size {
		err = io.ErrUnexpectedEOF
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = s.root.Remove(filepath.FromSlash(rel))
		return "", err
	}
	return rel, nil
}
