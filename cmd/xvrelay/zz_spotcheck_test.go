package main

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
)

// TestSpotCheck685IDs prints the baked 685 names for the IDs the host actually
// put on the wire in the captured CraftingData. If the low, well-known IDs line
// up (torch=50, redstone_torch=76, stick=327) but the chain output does not,
// the discrepancy is localised to the 638/639 boundary rather than a global
// shift.
func TestSpotCheck685IDs(t *testing.T) {
	historical, err := v685.Items()
	if err != nil {
		t.Fatalf("685 item table: %v", err)
	}
	byID := make(map[int32]string, len(historical))
	for name, id := range historical {
		byID[id] = name
	}
	for _, id := range []int32{50, 76, 44, 143, 151, 155, 179, 201, 311, 327, 426, 525, 585, 608, 638, 639} {
		t.Logf("v685[%-4d] = %q", id, byID[id])
	}
	// Reverse direction: what does the table say the ID of these names is?
	for _, name := range []string{
		"minecraft:torch", "minecraft:redstone_torch", "minecraft:stick",
		"minecraft:iron_ingot", "minecraft:iron_nugget", "minecraft:chain",
		"minecraft:warped_fungus_on_a_stick", "minecraft:music_disc_pigstep",
	} {
		id, ok := historical[name]
		t.Logf("v685[%q] = %d (present=%v)", name, id, ok)
	}
}

// TestPacketIDsForCapture prints the IDs needed by -dumpc2h.
func TestPacketIDsForCapture(t *testing.T) {
	t.Logf("StartGame=%d CreativeContent=%d CraftingData=%d ItemRegistry=%d",
		packet.IDStartGame, packet.IDCreativeContent, packet.IDCraftingData, packet.IDItemRegistry)
}
