package repeats

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/lockfile"
)

// A memory is kept for the user in ~/.graphlume/shown, one file for each
// agent, and not in the project: it holds nothing but a time, counts and
// salted hashes, and belongs to a conversation, not to a checkout.
const (
	dirName  = "shown"
	format   = "GLR1"
	lockWait = 50 * time.Millisecond
	maxFile  = 16 + 8*maxLines + 1<<20
)

var errFormat = errors.New("not a memory of this version")

// Path is the file of one agent's memory. conversation names the agent, and
// is kept only as a hash.
func Path(conversation string) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || conversation == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte("shown\x00" + conversation))
	return filepath.Join(home, ".graphlume", dirName, hex.EncodeToString(sum[:16])), true
}

// Update loads the agent's memory, lets f use it and keeps it when f says it
// changed. Without a lock, a readable file or a home directory f is not
// called, or sees an empty memory: what is not known to have been shown is
// shown.
func Update(ctx context.Context, conversation string, now time.Time, f func(*Memory) bool) {
	path, ok := Path(conversation)
	if !ok || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	lock, err := lockfile.Within(ctx, path+".lock", lockWait)
	if err != nil {
		return
	}
	defer func() { _ = lock.Unlock() }()
	m, err := load(path)
	if err != nil {
		m = New()
		prune(filepath.Dir(path), now) // once for each agent, at its first result
	}
	if !f(m) {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp-")
	if err != nil {
		return
	}
	_, err = tmp.Write(m.encode(now))
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		// An old memory would name lines a compaction may have dropped since.
		_ = os.Remove(path)
	}
}

// Forget drops the agent's memory: its context was compacted or cleared.
func Forget(conversation string) {
	if path, ok := Path(conversation); ok {
		_ = os.Remove(path)
	}
}

// prune removes the files of conversations long over.
func prune(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > 24*time.Hour {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// encode is m without what is too old to be used.
func (m *Memory) encode(now time.Time) []byte {
	since := now.Add(-MaxAge).Unix()
	b := append([]byte(format), m.salt[:]...)
	u64 := func(v uint64) { b = binary.LittleEndian.AppendUint64(b, v) }
	var keys []uint64
	for k, at := range m.repeated {
		if at >= since {
			keys = append(keys, k)
		}
	}
	u64(uint64(len(keys)))
	for _, k := range keys {
		u64(k)
		u64(uint64(m.repeated[k])) //nolint:gosec // G115: a time after 1970
	}
	for _, bl := range m.blocks {
		if bl.at < since {
			continue
		}
		u64(uint64(bl.at)) //nolint:gosec // G115: as above
		u64(uint64(len(bl.lines)))
		for _, h := range bl.lines {
			u64(h)
		}
	}
	return b
}

func load(path string) (*Memory, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxFile {
		return nil, errFormat
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: a hash under the user's own state directory
	if err != nil {
		return nil, err
	}
	return decode(b)
}

func decode(b []byte) (*Memory, error) {
	if len(b) < len(format)+saltLen+8 || string(b[:len(format)]) != format || (len(b)-len(format)-saltLen)%8 != 0 {
		return nil, errFormat
	}
	m := &Memory{repeated: map[uint64]int64{}}
	copy(m.salt[:], b[len(format):])
	b = b[len(format)+saltLen:]
	next := func() uint64 {
		v := binary.LittleEndian.Uint64(b)
		b = b[8:]
		return v
	}
	n := next()
	if n > uint64(len(b)/16) {
		return nil, errFormat
	}
	for range n {
		k := next()
		m.repeated[k] = int64(next()) //nolint:gosec // G115: a wrong time only ages the entry
	}
	for len(b) > 0 {
		if len(b) < 16 {
			return nil, errFormat
		}
		at, n := int64(next()), next() //nolint:gosec // G115: as above
		if n > uint64(len(b)/8) {
			return nil, errFormat
		}
		lines := make([]uint64, n)
		for i := range lines {
			lines[i] = next()
		}
		m.blocks = append(m.blocks, block{at, lines})
		m.total += len(lines)
	}
	return m, nil
}
