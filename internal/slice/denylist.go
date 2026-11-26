package slice

import (
	"bytes"
	"path/filepath"
	"strings"
)

// FileClassification describes whether a file should be excluded from normal
// agent context reads ("do_not_read").
type FileClassification struct {
	FilePath string `json:"file_path"`
	Kind     string `json:"kind"` // "source" | "generated" | "vendor" | "lockfile" | "fixture"
	Reason   string `json:"reason"`
	ByteSize int64  `json:"byte_size"`
}

// IsNegativeContext returns true if the file should be skipped during context reads.
func (f FileClassification) IsNegativeContext() bool {
	return f.Kind != "source"
}

const MaxSourceFixtureBytes int64 = 250 * 1024

// ClassifyFile inspects a file's path, size, and up to the first 512 bytes of
// content to detect generated, vendored, lockfile, or oversized fixture files.
func ClassifyFile(filePath string, byteSize int64, head512 []byte) FileClassification {
	norm := filepath.ToSlash(filePath)
	base := strings.ToLower(filepath.Base(norm))

	if strings.Contains(norm, "/vendor/") || strings.HasPrefix(norm, "vendor/") ||
		strings.Contains(norm, "/node_modules/") || strings.HasPrefix(norm, "node_modules/") {
		return FileClassification{FilePath: norm, Kind: "vendor", Reason: "dir:vendor", ByteSize: byteSize}
	}

	switch base {
	case "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "go.sum", "cargo.lock", "poetry.lock":
		return FileClassification{FilePath: norm, Kind: "lockfile", Reason: "lockfile:" + base, ByteSize: byteSize}
	}

	for _, suf := range []string{".pb.go", "_generated.go", ".generated.ts", ".min.js", ".min.css"} {
		if strings.HasSuffix(base, suf) {
			return FileClassification{FilePath: norm, Kind: "generated", Reason: "ext:" + suf, ByteSize: byteSize}
		}
	}

	if len(head512) > 512 {
		head512 = head512[:512]
	}
	for _, marker := range [][]byte{
		[]byte("Code generated"),
		[]byte("@generated"),
		[]byte("DO NOT EDIT"),
	} {
		if bytes.Contains(head512, marker) {
			return FileClassification{FilePath: norm, Kind: "generated", Reason: "header:" + string(marker), ByteSize: byteSize}
		}
	}

	if byteSize > MaxSourceFixtureBytes {
		return FileClassification{FilePath: norm, Kind: "fixture", Reason: "size:>250KB", ByteSize: byteSize}
	}
	return FileClassification{FilePath: norm, Kind: "source", Reason: "source", ByteSize: byteSize}
}
