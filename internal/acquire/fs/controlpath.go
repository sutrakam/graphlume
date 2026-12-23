package fs

// HasControlChar reports whether a repository path holds a control character:
// a C0 control (U+0000 to U+001F, which includes tab, newline, carriage return
// and escape), DEL (U+007F) or a C1 control (U+0080 to U+009F).
//
// Git allows every one of these in a file name. A path is printed into
// GraphLume's answers and into a terminal, where a newline can forge a line of
// GraphLume's own output and an escape sequence can rewrite the screen, so the
// walk refuses such a file (SkipControlChar) rather than indexing it. Bytes
// that are not valid UTF-8 are not control characters and do not count.
func HasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return true
		}
	}
	return false
}

// controlPath is the record of a file refused for its path: skipped, never
// opened, and named by its extension alone, as a skipped symlink is.
func (w *Walker) controlPath(rel string) Discovered {
	d := Discovered{Path: rel, Skipped: true, SkipReason: SkipControlChar}
	d.setDetection(w.detector.Detect(rel, nil, nil))
	return d
}
