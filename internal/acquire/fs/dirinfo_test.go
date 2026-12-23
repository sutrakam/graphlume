package fs

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// record builds one FILE_ID_BOTH_DIR_INFO entry.
func record(name string, changeFiletime int64, last bool) []byte {
	u := utf16.Encode([]rune(name))
	n := 104 + 2*len(u)
	size := (n + 7) &^ 7
	b := make([]byte, size)
	if !last {
		binary.LittleEndian.PutUint32(b[0:], uint32(size))
	}
	binary.LittleEndian.PutUint64(b[32:], uint64(changeFiletime))
	binary.LittleEndian.PutUint32(b[60:], uint32(2*len(u)))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[104+2*i:], c)
	}
	return b
}

func TestParseDirInfo(t *testing.T) {
	// 2020-01-01T00:00:00Z as a FILETIME.
	const ft = 116444736000000000 + 1577836800*10_000_000
	buf := append(record("a.go", ft, false), record("é.txt", ft+10_000_000, true)...)
	got := map[string]int64{}
	parseDirInfo(buf, got)
	if got["a.go"] != 1577836800 || got["é.txt"] != 1577836801 {
		t.Errorf("parsed %v", got)
	}
}

func TestParseDirInfoStopsOnShortBuffer(t *testing.T) {
	got := map[string]int64{}
	parseDirInfo(make([]byte, 50), got) // shorter than one header: no panic, nothing parsed
	if len(got) != 0 {
		t.Errorf("parsed %v from garbage", got)
	}
}
