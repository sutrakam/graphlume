package indexer

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// ToolchainDirEnv overrides where toolchains are installed. Tests set it; a
// user may, to keep toolchains on another disk.
const ToolchainDirEnv = "GRAPHLUME_TOOLCHAIN_DIR"

// stageRoot, while StageToolchains runs, is where installs go instead of the
// user's cache: the full edition's folder being built.
var stageRoot atomic.Value // string

// stageMu lets one StageToolchains run at a time: stageRoot is one value for
// the whole process, and a second stage would send the first one's installs
// into its own folder.
var stageMu sync.Mutex

func setStageRoot(dir string) (restore func()) {
	stageMu.Lock()
	stageRoot.Store(dir)
	return func() { stageRoot.Store(""); stageMu.Unlock() }
}

// ToolchainsDir is where GraphLume installs the toolchains it provisions:
// os.UserCacheDir()/graphlume/toolchains, one directory per <tool>@<version>.
// A cache directory, because every file in it can be fetched again and
// checked against a pin; ~/.graphlume holds state that cannot. A full
// edition's shipped folder is read by findToolchainDir and never written.
func ToolchainsDir() string {
	if v, _ := stageRoot.Load().(string); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv(ToolchainDirEnv)); v != "" {
		return v
	}
	cache, err := os.UserCacheDir()
	if err != nil || cache == "" {
		return ""
	}
	return filepath.Join(cache, "graphlume", "toolchains")
}

// ToolchainDir is the directory of one pinned toolchain.
func ToolchainDir(ix Indexer, version string) string {
	base := ToolchainsDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, string(ix)+"@"+version)
}

// pinnedBinary is pin's executable in its toolchain directory, when a
// standalone install of exactly this release is there.
func pinnedBinary(pin Pin) (string, bool) {
	if pin.Channel != ChannelStandaloneRelease || pin.Version == "" {
		return "", false
	}
	dir := findToolchainDir(pin.Indexer, pin.Version)
	if dir == "" {
		return "", false
	}
	p := filepath.Join(dir, "bin", installedName(pin))
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return p, true
}

// toolchainBinDirs lists the bin directory of every pinned toolchain, in pin
// order. Only pinned versions: a directory left by an older GraphLume is
// never searched, so an unpinned binary cannot be picked up by name.
func toolchainBinDirs() []string {
	var out []string
	for _, pin := range Pins() {
		if d := findToolchainDir(pin.Indexer, pin.Version); d != "" {
			out = append(out, filepath.Join(d, "bin"))
		}
	}
	for _, np := range nodePinsForHost() {
		if d := findToolchainDir(Indexer("node"), np.Version); d != "" {
			out = append(out, filepath.Join(d, "bin"))
		}
	}
	return out
}

// migrateLegacyBinary moves a standalone pin's binary from ~/.graphlume/bin
// (where GraphLume 1.0 put it) into its toolchain directory, when and only
// when the file there is the pinned release byte for byte. It reports
// whether it moved one. A file whose digest differs is left where it is.
func migrateLegacyBinary(pin Pin) (bool, error) {
	if pin.Channel != ChannelStandaloneRelease || pin.ReleaseSHA256 == "" || pin.ReleaseArchive != ArchiveNone {
		return false, nil
	}
	legacy := GraphlumeBinDir()
	if legacy == "" {
		return false, nil
	}
	tc := ToolchainDir(pin.Indexer, pin.Version)
	if tc == "" {
		// No toolchain directory to move it into; joining "" would name a
		// bin folder relative to wherever GraphLume runs.
		return false, nil
	}
	name := legacyBinaryName(legacy, pin)
	src := filepath.Join(legacy, name)
	fi, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false, err
	}
	got, err := download.SHA256File(src)
	if err != nil || !download.EqualHex(got, pin.ReleaseSHA256) {
		return false, err
	}
	dstDir := filepath.Join(tc, "bin")
	if err := os.MkdirAll(dstDir, 0o750); err != nil {
		return false, err
	}
	if err := moveOrCopy(src, filepath.Join(dstDir, name)); err != nil {
		return false, err
	}
	_ = os.Chmod(filepath.Join(dstDir, name), 0o755) //nolint:gosec // G302: an executable toolchain binary
	return true, nil
}

// legacyBinaryName is pin's file name in GraphLume 1.0's bin directory: with
// .exe on Windows when that is the file there.
func legacyBinaryName(legacy string, pin Pin) string {
	name := pin.Binary
	if runtime.GOOS == "windows" && !strings.HasSuffix(name, ".exe") {
		if _, err := os.Stat(filepath.Join(legacy, name+".exe")); err == nil {
			name += ".exe"
		}
	}
	return name
}
