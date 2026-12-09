package store

import (
	"bytes"
	"compress/flate"
	"database/sql/driver"
	"fmt"
	"io"

	"modernc.org/sqlite"
)

// file_text (0018) held a file's text under storage.file_text: compressed until
// 0032_file_blobs moved every index's text to file_blobs and dropped it. Its
// codecs are kept so the migrations that read it (0027, 0032) can.

// Codecs of file_text.z.
const (
	FileTextRaw   = 0
	FileTextFlate = 1
)

// EncodeFileText compresses a file's text for file_text. It falls back to the
// raw bytes when flate would not make them smaller.
func EncodeFileText(s string) (codec int, z []byte, err error) {
	var b bytes.Buffer
	w, err := flate.NewWriter(&b, flate.BestSpeed)
	if err != nil {
		return 0, nil, err
	}
	if _, err := io.WriteString(w, s); err != nil {
		return 0, nil, err
	}
	if err := w.Close(); err != nil {
		return 0, nil, err
	}
	if b.Len() >= len(s) {
		return FileTextRaw, append([]byte{}, s...), nil
	}
	return FileTextFlate, b.Bytes(), nil
}

// DecodeFileText is EncodeFileText's inverse.
func DecodeFileText(codec int, z []byte) (string, error) {
	switch codec {
	case FileTextRaw:
		return string(z), nil
	case FileTextFlate:
		out, err := io.ReadAll(flate.NewReader(bytes.NewReader(z)))
		if err != nil {
			return "", fmt.Errorf("file text: %w", err)
		}
		return string(out), nil
	}
	return "", fmt.Errorf("file text: unknown codec %d", codec)
}

// FileTextFunc is the SQL function that read a file's text before 0032: the
// stored text of file_text when the row exists, else files_fts's own content
// column. Readers now select FileBlobFunc.
const FileTextFunc = "gl_file_text"

func init() {
	sqlite.MustRegisterDeterministicScalarFunction(FileTextFunc, 3,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if args[2] == nil {
				return args[0], nil
			}
			z, ok := args[2].([]byte)
			if !ok {
				if s, isStr := args[2].(string); isStr {
					z = []byte(s)
				} else {
					return nil, fmt.Errorf("file text: unexpected %T", args[2])
				}
			}
			codec, _ := args[1].(int64)
			return DecodeFileText(int(codec), z)
		})
}
