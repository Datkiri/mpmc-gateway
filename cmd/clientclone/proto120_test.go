package main

import "testing"

// The 1.20 codecs are selected by their wire protocol IDs. New() (not
// NewWithRegistries) is required so clientclone keeps the protocol's own item
// IDs instead of remapping them to the host's registry.
func TestCodecFor1_20Protocols(t *testing.T) {
	for _, id := range []int32{589, 594, 618, 622, 630, 649, 662, 671} {
		codec, err := codecFor(id)
		if err != nil {
			t.Errorf("codecFor(%d): %v", id, err)
			continue
		}
		if codec == nil {
			t.Errorf("codecFor(%d) returned nil", id)
			continue
		}
		if got := codec.ID(); got != id {
			t.Errorf("codecFor(%d).ID() = %d", id, got)
		}
	}
	// The pre-existing 1.21.0 selection must be unchanged.
	codec, err := codecFor(685)
	if err != nil || codec == nil || codec.ID() != 685 {
		t.Fatalf("codecFor(685) = %v, %v; want a non-nil 685 protocol", codec, err)
	}
}
