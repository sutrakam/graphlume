// Package gitexec is GraphLume's one way to run git.
//
// A repository can make git run programs of its choosing: an fsmonitor hook
// (core.fsmonitor) runs on almost every command that looks at the working
// tree, and a filter driver (filter.<name>.clean, .smudge, .process) runs
// whenever a path whose attributes name it is read or written. A cloned or
// unpacked repository chooses its attributes, and its .git/config may have
// come with it. An object that is missing from a repository with a promisor
// remote is fetched on the spot, by the program core.sshCommand or
// remote.<name>.uploadpack names, whatever the command was. Command turns every
// one of those off, so indexing a
// repository never runs a program it names, and it asks git to take no
// optional locks, so a read never contends with the user's own git.
//
// An archtest (TestArchNoDirectGitExec) keeps every other package from
// starting git itself.
package gitexec

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// program is the git found on PATH.
const program = "git"

// filterKeys are the settings of a filter driver that name a program.
// required is cleared too: a required driver with no program is an error.
var filterKeys = []string{"clean=", "smudge=", "process=", "required=false"}

// Path is the git executable on PATH, or "" when there is none.
func Path() string {
	p, err := exec.LookPath(program)
	if err != nil {
		return ""
	}
	return p
}

// Command returns git with args, run in dir (the current directory when dir
// is ""), with the repository's fsmonitor hook, submodule recursion and every
// configured filter driver turned off, no optional locks taken, and no remote
// reached unless args are a fetch or the merge after one. args may
// begin with more global options ("-c", "key=value") before the subcommand.
// The environment is this process's, with credential prompts off; a caller
// may append to cmd.Env.
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	full := globalOptions(dir)
	if !readsHooksPath[subcommand(args)] {
		// No hook the repository names runs: worktree add, checkout and the
		// like fire post-checkout, reference-transaction and others.
		full = append(full, "-c", "core.hooksPath="+os.DevNull)
	}
	if mayRunFilters(args) {
		for _, name := range filterDrivers(ctx, dir) {
			for _, k := range filterKeys {
				full = append(full, "-c", "filter."+name+"."+k)
			}
		}
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, program, full...) //nolint:gosec // G204: git on PATH; the options above come first
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	if !reachesRemote[subcommand(args)] {
		// The list of allowed transports holds none, and unlike
		// protocol.allow no config can add one. The second variable is read
		// from git 2.44 on, which then does not try.
		cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1")
	}
	return cmd
}

// globalOptions are the options every git run starts with.
func globalOptions(dir string) []string {
	var out []string
	if dir != "" {
		out = append(out, "-C", dir)
	}
	return append(out,
		"--no-optional-locks",
		"-c", "core.fsmonitor=false",
		"-c", "submodule.recurse=false",
	)
}

// objectOnly are the subcommands that never read or write a working-tree
// file, so no filter driver can run for them: they answer from the
// repository's layout, config and object store. For these, Command skips the
// separate git run that lists the drivers, which doubled the cost of every
// such query. config reads and writes only config files.
var objectOnly = map[string]bool{"rev-parse": true, "merge-base": true, "cat-file": true, "config": true}

// indexListing are the options of ls-files that keep it to the index and the
// ignore files. With only these it opens no tracked file; -m, --eol and the
// others that look at one are left out, so they get the filter guard.
var indexListing = map[string]bool{"-z": true, "-c": true, "--cached": true, "-i": true, "--ignored": true, "--exclude-standard": true}

// readsHooksPath are the subcommands that may be asked where the hooks live
// (rev-parse --git-path hooks, config core.hooksPath) and never run a hook,
// so the override that disables hooks must not change their answer.
var readsHooksPath = map[string]bool{"rev-parse": true, "config": true}

// reachesRemote are the subcommands of a sync the user asked for: the fetch,
// and the merge, which in a partial clone fetches the files it writes.
var reachesRemote = map[string]bool{"fetch": true, "merge": true}

// subcommand returns the git subcommand in args, after any global options,
// or "" when there is none.
func subcommand(args []string) string {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if args[i] == "-c" || args[i] == "-C" {
			i++ // the option's value
		}
		i++
	}
	if i >= len(args) {
		return ""
	}
	return args[i]
}

// mayRunFilters reports whether git with args could run a filter driver: true
// unless the subcommand is in objectOnly, or is ls-files with only the options
// in indexListing. cat-file counts only without --filters or --textconv, the
// options that make it convert content as a checkout would. When in doubt,
// true.
func mayRunFilters(args []string) bool {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if args[i] == "-c" || args[i] == "-C" {
			i++ // the option's value
		}
		i++
	}
	if i >= len(args) {
		return true
	}
	if args[i] == "ls-files" {
		for _, a := range args[i+1:] {
			if a == "--" {
				break // paths follow
			}
			if !indexListing[a] {
				return true
			}
		}
		return false
	}
	if !objectOnly[args[i]] {
		return true
	}
	if args[i] == "cat-file" {
		for _, a := range args[i+1:] {
			if strings.HasPrefix(a, "--filters") || strings.HasPrefix(a, "--textconv") {
				return true
			}
		}
	}
	return false
}

// filterDrivers names every filter driver configured for dir, at any scope.
// Reading config runs no program the repository names. A failure (no
// repository, no git) yields none: the command that follows fails the same
// way, or has no config to read drivers from.
func filterDrivers(ctx context.Context, dir string) []string {
	args := append(globalOptions(dir), "config", "--null", "--name-only", "--get-regexp", `^filter\.`)
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // G204: git on PATH with fixed arguments
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return driverNames(out)
}

// driverNames reads the driver names out of NUL-separated "filter.<name>.<key>"
// config keys. A name may itself hold dots; the key is after the last one.
func driverNames(out []byte) []string {
	var names []string
	for _, raw := range bytes.Split(out, []byte{0}) {
		key := strings.TrimPrefix(string(raw), "filter.")
		i := strings.LastIndexByte(key, '.')
		if len(key) == len(raw) || i <= 0 {
			continue
		}
		names = append(names, key[:i])
	}
	slices.Sort(names)
	return slices.Compact(names)
}
