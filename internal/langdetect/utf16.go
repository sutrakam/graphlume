package langdetect

// IsUTF16 reports whether src begins with a UTF-16 byte order mark. Only a
// mark makes a file UTF-16 here: without one a run of NUL bytes is binary
// data, not text. A UTF-32 little-endian mark (FF FE 00 00) is not UTF-16.
func IsUTF16(src []byte) bool {
	if len(src) < 2 {
		return false
	}
	switch {
	case src[0] == 0xFF && src[1] == 0xFE:
		return !(len(src) >= 4 && src[2] == 0 && src[3] == 0)
	case src[0] == 0xFE && src[1] == 0xFF:
		return true
	}
	return false
}
