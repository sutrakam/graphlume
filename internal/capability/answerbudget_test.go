package capability

import "testing"

func TestPage(t *testing.T) {
	items := []int{1, 2, 3, 4, 5}

	page, total, truncated := Page(items, 0, 2)
	if total != 5 || !truncated || len(page) != 2 || page[0] != 1 || page[1] != 2 {
		t.Fatalf("first page = %v total %d truncated %v", page, total, truncated)
	}

	page, total, truncated = Page(items, 2, 2)
	if total != 5 || !truncated || len(page) != 2 || page[0] != 3 {
		t.Fatalf("second page = %v total %d truncated %v", page, total, truncated)
	}

	page, total, truncated = Page(items, 4, 2)
	if total != 5 || !truncated || len(page) != 1 || page[0] != 5 {
		t.Fatalf("last page = %v total %d truncated %v", page, total, truncated)
	}

	page, total, truncated = Page(items, 0, 0)
	if total != 5 || truncated || len(page) != 5 {
		t.Fatalf("default limit on 5 items = %v total %d truncated %v", page, total, truncated)
	}

	page, total, truncated = Page(items, 9, 2)
	if total != 5 || !truncated || len(page) != 0 {
		t.Fatalf("offset past end = %v total %d truncated %v", page, total, truncated)
	}
}

func TestFitPrefixDropsFromTheEnd(t *testing.T) {
	page := []string{"aaaa", "bbbb", "cccc"}
	kept, dropped := FitPrefix(page, 8, func(rows []string) int {
		n := 0
		for _, r := range rows {
			n += len(r)
		}
		return n
	})
	if dropped != 1 || len(kept) != 2 || kept[0] != "aaaa" {
		t.Fatalf("kept %v dropped %d", kept, dropped)
	}
}
