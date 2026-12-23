package fs

import (
	"encoding/binary"
	"math"
	"unicode/utf16"
)

// filetimeUnixOffset is 1970-01-01 in FILETIME units (100ns since 1601).
const filetimeUnixOffset = 116444736000000000

// parseDirInfo reads a buffer of FILE_ID_BOTH_DIR_INFO records (as
// GetFileInformationByHandleEx returns them) into name -> change time in Unix
// seconds. Portable so it is tested everywhere; only Windows calls it.
func parseDirInfo(buf []byte, out map[string]int64) {
	for off := 0; off+104 <= len(buf); {
		rec := buf[off:]
		next := binary.LittleEndian.Uint32(rec[0:])
		change := int64(binary.LittleEndian.Uint64(rec[32:]) & math.MaxInt64)
		nameLen := int(binary.LittleEndian.Uint32(rec[60:])) //nolint:gosec // G602: the loop condition guarantees len(rec) >= 104, so rec[60:64] is in range
		if 104+nameLen > len(rec) || nameLen%2 != 0 {
			return
		}
		u := make([]uint16, nameLen/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(rec[104+2*i:])
		}
		if name := string(utf16.Decode(u)); name != "." && name != ".." {
			out[name] = (change - filetimeUnixOffset) / 10_000_000
		}
		if next == 0 {
			return
		}
		off += int(next)
	}
}
