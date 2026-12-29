package capability

// DefaultAnswerItems is the page size of a list answer when the caller names
// none. It matches the MCP default of 50 items.
const DefaultAnswerItems = 50

// DefaultAnswerBytes is the rendered-byte cap of an inline answer. A result
// that exceeds the host's inline tool-result cap is written to a file and
// read back, which costs more than not calling GraphLume. CLI list commands
// use the same cap so a person and an agent see the same bound.
const DefaultAnswerBytes = 24 * 1024

// Page keeps one page of items and reports the real total.
//
// limit <= 0 means DefaultAnswerItems. offset < 0 is treated as 0. An offset
// past the end returns an empty page and the real total.
func Page[T any](items []T, offset, limit int) (page []T, total int, truncated bool) {
	total = len(items)
	if limit <= 0 {
		limit = DefaultAnswerItems
	}
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return items[offset:end], total, end < total || offset > 0
}

// FitPrefix drops items from the end of page until render(page) fits in
// maxBytes, and reports whether any were dropped. An empty page is returned
// as-is: a single item larger than the cap is still the answer.
func FitPrefix[T any](page []T, maxBytes int, render func([]T) int) (kept []T, dropped int) {
	if maxBytes <= 0 {
		maxBytes = DefaultAnswerBytes
	}
	kept = page
	for len(kept) > 1 && render(kept) > maxBytes {
		kept = kept[:len(kept)-1]
		dropped++
	}
	return kept, dropped
}
