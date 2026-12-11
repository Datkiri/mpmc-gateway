package blocktranslate

import "testing"

// The 1.20.x codecs use the legacy map[string]int32 item snapshots. Pin that the
// relay provider exposes those tables with a recognizable item still intact.
func TestItemRegistries120(t *testing.T) {
	for _, id := range []int32{589, 594, 618, 622, 630, 649, 662, 671} {
		entries, err := Items(id)
		if err != nil {
			t.Fatalf("Items(%d): %v", id, err)
		}
		if len(entries) == 0 {
			t.Fatalf("Items(%d) is empty", id)
		}
		found := false
		for _, e := range entries {
			if e.Name == "minecraft:shield" {
				found = true
				if e.RuntimeID == 0 {
					t.Errorf("Items(%d) minecraft:shield has a zero runtime ID", id)
				}
				break
			}
		}
		if !found {
			t.Errorf("Items(%d) has no minecraft:shield", id)
		}
	}
}

// NativeRegistry is what the go-multiversion adapter consumes; it must resolve
// for every 1.20.x protocol, not only for items.
func TestNativeRegistry120(t *testing.T) {
	for _, id := range []int32{589, 594, 618, 622, 630, 649, 662, 671} {
		if _, err := NativeRegistry(id); err != nil {
			t.Errorf("NativeRegistry(%d): %v", id, err)
		}
	}
}
