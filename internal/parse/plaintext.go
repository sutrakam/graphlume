package parse

import (
	"context"

	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/pkg/model"
)

// textParser is the parser of langdetect.PlainText. It builds no tree: it
// records that the file is held for its text, under the same size limit as a
// file that is parsed.
type textParser struct{ limit int }

func (textParser) Language() string { return langdetect.PlainText }

func (p textParser) Parse(ctx context.Context, _ string, src []byte) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res := &Result{Language: langdetect.PlainText}
	switch {
	case len(src) == 0:
		skip(res, model.ParseReasonEmpty, "")
	case len(src) > p.limit:
		skip(res, model.ParseReasonTooLarge, tooLargeDetail(int64(len(src)), int64(p.limit)))
	default:
		skip(res, model.ParseReasonTextOnly, "plain text; indexed for search, no symbols are extracted")
	}
	return res, nil
}
