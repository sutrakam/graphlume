package cli

import "testing"

// The measured case behind bulkRebuildShare: 1,600 of 36,700 files changed
// updated in 127 s and rebuilt in 145 s, so `index` must update it in place,
// while a change of one file in ten still rebuilds.
func TestBulkRebuildCutoffFollowsTheMeasurement(t *testing.T) {
	parallelTest(t)
	cutoff := func(files int) int { return max(bulkRebuildMin, files/bulkRebuildShare) }
	if c := cutoff(36700); 1600 >= c {
		t.Errorf("1,600 of 36,700 changed files reach the rebuild cutoff (%d); updating them was measured faster", c)
	}
	if c := cutoff(36700); 3670 < c {
		t.Errorf("one file in ten (3,670 of 36,700) stays under the rebuild cutoff (%d)", c)
	}
}
