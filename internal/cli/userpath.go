package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// A git hook, a desktop client and a remote shell start GraphLume without the
// user's shell profile, so node, go and cargo are installed and not on PATH.
// The compiler passes then skipped whole languages, and the index lost its
// proven edges with no error. ExtendPath adds the folders those tools are
// usually installed in.

// userToolDirs lists those folders, most specific first. Every one is in the
// user's home or a system location: never the working directory or a project.
func userToolDirs(home string) []string {
	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".cargo", "bin"),
		)
		// The installed Node itself, never a version manager's shims (volta,
		// mise, asdf): a shim picks its version, and may fetch it, from files
		// in the working directory, which is the repository being indexed.
		for _, d := range []string{
			nvmNodeBin(filepath.Join(home, ".nvm")),
			newestNodeBin(filepath.Join(home, ".volta", "tools", "image", "node"), ""),
			newestNodeBin(filepath.Join(home, ".local", "share", "mise", "installs", "node"), ""),
			newestNodeBin(filepath.Join(home, ".asdf", "installs", "nodejs"), ""),
		} {
			if d != "" {
				dirs = append(dirs, d)
			}
		}
		dirs = append(dirs, filepath.Join(home, "go", "bin"))
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/local/go/bin")
}

// nvmNodeBin is the bin folder of the Node nvm would use: the version its
// default alias names, or the newest installed.
func nvmNodeBin(nvm string) string {
	want := ""
	if b, err := os.ReadFile(filepath.Join(nvm, "alias", "default")); err == nil { //nolint:gosec // G304: a fixed file in the user's own nvm folder
		want = strings.TrimPrefix(strings.TrimSpace(string(b)), "v")
	}
	versions := filepath.Join(nvm, "versions", "node")
	if want != "" {
		if d := newestNodeBin(versions, want); d != "" {
			return d
		}
	}
	return newestNodeBin(versions, "")
}

// newestNodeBin is the bin folder of the newest Node under versions, a folder
// of one folder per version; want, when set, limits it to that version or
// those it begins ("22").
func newestNodeBin(versions, want string) string {
	entries, err := os.ReadDir(versions)
	if err != nil {
		return ""
	}
	var best string
	var bestV []int
	for _, e := range entries {
		v, ok := nodeVersion(e.Name())
		if !ok || !e.IsDir() {
			continue
		}
		name := strings.TrimPrefix(e.Name(), "v")
		if want != "" && name != want && !strings.HasPrefix(name, want+".") {
			continue
		}
		bin := filepath.Join(versions, e.Name(), "bin")
		if fi, err := os.Stat(filepath.Join(bin, "node")); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if best == "" || slices.Compare(v, bestV) > 0 {
			best, bestV = bin, v
		}
	}
	return best
}

func nodeVersion(name string) ([]int, bool) {
	var out []int
	for _, p := range strings.Split(strings.TrimPrefix(name, "v"), ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// extendedPath is path with the folders of dirs that exist and are not in it
// added at the end, so nothing the user's PATH already finds changes.
func extendedPath(path string, dirs []string) string {
	have := filepath.SplitList(path)
	for _, d := range dirs {
		if slices.Contains(have, d) {
			continue
		}
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			continue
		}
		have = append(have, d)
	}
	return strings.Join(have, string(filepath.ListSeparator))
}

// ExtendPath does this for the running process and what it starts. Windows
// keeps PATH in the registry, where every process gets it.
func ExtendPath() {
	if runtime.GOOS == "windows" {
		return
	}
	home, _ := os.UserHomeDir()
	if p := extendedPath(os.Getenv("PATH"), userToolDirs(home)); p != os.Getenv("PATH") {
		_ = os.Setenv("PATH", p)
	}
}
