// Package tee runs a command, shows an agent a shortened form of its output,
// and keeps the whole of it when the command fails.
//
// What is shown can be lossy because what is kept is not: the log of a failed
// command under .graphlume/tee holds every byte it printed. When the log
// cannot be written, the output is shown whole instead.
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
	"sync"
	"syscall"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/compress"
	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
)

// Dir is where logs are kept, relative to the project.
const Dir = ".graphlume/tee"

const (
	// memLimit is how much output is held in memory; past it the output goes
	// to a file as it arrives.
	memLimit = 4 << 20
	// showHead and showTail are what is read back of one that did.
	showHead = 256 << 10
	showTail = 768 << 10

	// waitDelay is how long output is waited for after the command exits: a
	// process it left running holds the pipe open for as long as it lives.
	waitDelay = 2 * time.Second
)

// Options says what to run and how to show it.
type Options struct {
	// Root is the project, or "" outside one: nothing is then kept.
	Root string
	// Cwd is where the command runs, "" for this process's directory.
	Cwd string
	// Shell and Command: Command is run by Shell -c. Args are its words, as
	// far as they are known, and say what kind of output to expect.
	Shell   string
	Command string
	Args    []string
	Stdin   io.Reader

	MaxTokens int
	AlwaysTee bool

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
	// Log is the saved log, relative to the project, or "".
	Log string
}

// capture collects output: in memory, then in a file.
type capture struct {
	mu    sync.Mutex
	n     int64
	lines int
	mem   []byte
	spill *os.File
	open  func() (*os.File, error)
	err   error
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n += int64(len(p))
	c.lines += strings.Count(string(p), "\n")
	if c.spill == nil && c.err == nil && c.open != nil && len(c.mem)+len(p) > memLimit {
		if c.spill, c.err = c.open(); c.err == nil {
			_, c.err = c.spill.Write(c.mem)
			c.mem = nil
		}
	}
	if c.spill != nil {
		if c.err == nil {
			_, c.err = c.spill.Write(p)
		}
	} else {
		c.mem = append(c.mem, p...)
	}
	// Never an error: that would end the command for this program's trouble.
	return len(p), nil
}

// text is the output, or its beginning and end when it was spilled.
func (c *capture) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.spill == nil {
		return string(c.mem)
	}
	head, tail := make([]byte, showHead), make([]byte, showTail)
	n, _ := c.spill.ReadAt(head, 0)
	m, _ := c.spill.ReadAt(tail, max(c.n-showTail, int64(n)))
	h, t := string(head[:n]), string(tail[:m])
	h = h[:strings.LastIndexByte(h, '\n')+1]
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	}
	hidden := c.lines - strings.Count(h, "\n") - strings.Count(t, "\n")
	return h + fmt.Sprintf("[... %d lines omitted ...]\n", hidden) + t
}

// Run runs the command and shortens what it printed. An error is returned
// only when the command could not be started.
func Run(ctx context.Context, o Options) (Result, error) {
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	dir := openDir(o.Root)
	defer dir.close()
	out := &capture{}
	if o.Root != "" {
		out.open = dir.partial
	}

	flag := "-c"
	if runtime.GOOS == "windows" && strings.EqualFold(strings.TrimSuffix(filepath.Base(o.Shell), ".exe"), "cmd") {
		flag = "/c"
	}
	cmd := exec.CommandContext(ctx, o.Shell, flag, o.Command)
	cmd.Dir, cmd.Stdin = o.Cwd, o.Stdin
	cmd.Stdout, cmd.Stderr = out, out // one writer: the order it was printed in
	cmd.WaitDelay = waitDelay
	if runtime.GOOS != "windows" {
		// Ended, not killed: a test runner prints its results when asked to stop.
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	if err := cmd.Start(); err != nil {
		return Result{ExitCode: 127}, fmt.Errorf("start %s: %w", o.Shell, err)
	}
	waitErr := cmd.Wait()
	res := Result{ExitCode: exitCode(cmd.ProcessState, waitErr), RawBytes: out.n}

	raw := out.text()
	code := codeIndex{index: o.Index, root: o.Root, cwd: o.Cwd}
	res.Shown = compress.Run(raw, compress.Options{MaxTokens: o.MaxTokens, Args: o.Args, Symbol: code.symbol})
	if (res.ExitCode == 0 && !o.AlwaysTee) || out.n == 0 {
		dir.discard(out)
		return res, nil
	}
	slice := ""
	if res.ExitCode != 0 {
		slice = code.slice(raw)
	}
	log, err := dir.save(out, o.Command, now())
	if err != nil {
		// Nothing kept the rest, so all of it is shown.
		res.Shown = join(compress.ScrubSecrets(strings.TrimRight(raw, "\n")), slice, "[graphlume tee] raw output could not be saved: "+err.Error())
		dir.discard(out)
		return res, nil
	}
	res.Log = log
	dir.prune(now())
	res.Shown = join(res.Shown, slice, "[graphlume tee] full raw output saved: "+log)
	return res, nil
}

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

// partial is the file output goes to when it is too long for memory.
func (s *store) partial() (*os.File, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	name := strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + partialSuffix
	return s.root.OpenFile(filepath.FromSlash(Dir+"/"+name), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
}

func (s *store) discard(c *capture) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.spill != nil {
		_ = c.spill.Close()
		_ = s.root.Remove(filepath.FromSlash(Dir + "/" + filepath.Base(c.spill.Name())))
	}
}

// save writes the log and returns its path.
func (s *store) save(c *capture, command string, now time.Time) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return "", c.err
	}
	if err := s.ready(); err != nil {
		return "", err
	}
	// The hash names the run; a second one within the second gets another.
	for try := range 100 {
		sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%d", command, now.UnixNano(), os.Getpid(), try))
		rel := Dir + "/" + now.Format("20060102-150405") + "-" + hex.EncodeToString(sum[:4]) + ".log"
		f, err := s.root.OpenFile(filepath.FromSlash(rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if c.spill == nil {
			_, err = f.Write(c.mem)
		} else if _, err = c.spill.Seek(0, io.SeekStart); err == nil {
			_, err = io.Copy(f, c.spill)
		}
		if err = errors.Join(err, f.Close()); err != nil {
			_ = s.root.Remove(filepath.FromSlash(rel))
			return "", err
		}
		if c.spill != nil {
			_ = c.spill.Close()
			_ = s.root.Remove(filepath.FromSlash(Dir + "/" + filepath.Base(c.spill.Name())))
			c.spill = nil
		}
		return rel, nil
	}
	return "", errors.New("no free name for the log")
}
