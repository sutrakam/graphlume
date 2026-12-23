package langdetect

import "bytes"

// BlankBOM returns src with a leading UTF-8 byte order mark replaced by three
// spaces. The length is kept, so every byte offset and line number of the
// text stays what the file says, and no grammar or detection rule sees the
// mark as a character. A source without a mark is returned as it is.
func BlankBOM(src []byte) []byte {
	if !bytes.HasPrefix(src, utf8BOM) {
		return src
	}
	out := make([]byte, len(src))
	copy(out, src)
	copy(out[:len(utf8BOM)], "   ")
	return out
}
