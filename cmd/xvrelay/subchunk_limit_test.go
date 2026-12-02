package main

import "testing"

// TestNormaliseSubChunkLimit pins the off-by-one that made terrain render one sub-chunk
// short. The 1.21.0 host writes the HIGHEST sub-chunk index it has data for; a 1.26.60
// client reads the same field as a COUNT of sub-chunks to fetch. Ground truth came from
// the world itself: for 58 chunks the block at y = 16*hostLimit - 64 (the first block the
// client did NOT receive) was always solid, and never solid one sub-chunk higher.
//
// If this test ever "fails because the fix is unnecessary", re-run the world probe before
// changing it — do not simply drop the +1.
func TestNormaliseSubChunkLimit(t *testing.T) {
	cases := []struct {
		name      string
		dimension int32
		hostLimit int32
		hasLimit  bool
		want      int32
	}{
		// Overworld: host 7..11 observed live; the client needs one more.
		{"overworld 7 -> 8", 0, 7, true, 8},
		{"overworld 8 -> 9", 0, 8, true, 9},
		{"overworld 9 -> 10", 0, 9, true, 10},
		{"overworld 11 -> 12", 0, 11, true, 12},
		// Clamp: never ask a client to fetch above the build limit.
		{"overworld 24 stays 24", 0, 24, true, 24},
		{"overworld 30 clamps to 24", 0, 30, true, 24},
		// "No limit" sentinels fetch the whole column.
		{"overworld -1 -> full column", 0, -1, true, 24},
		{"overworld no limit field -> full column", 0, 0, false, 24},
		// Nether (8 sub-chunks) and end (16).
		{"nether 7 -> 8", 1, 7, true, 8},
		{"nether 8 clamps to 8", 1, 8, true, 8},
		{"end 15 -> 16", 2, 15, true, 16},
		{"end 16 clamps to 16", 2, 16, true, 16},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := normaliseSubChunkLimit(c.dimension, c.hostLimit, c.hasLimit)
			if got != c.want {
				t.Fatalf("normaliseSubChunkLimit(dim=%d, host=%d, has=%v) = %d, want %d",
					c.dimension, c.hostLimit, c.hasLimit, got, c.want)
			}
		})
	}
}
