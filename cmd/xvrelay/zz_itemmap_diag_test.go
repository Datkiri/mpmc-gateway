package main

import (
	"sort"
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
)

// TestItemMappingRoundTripDiagnostic walks EVERY item in the 685 table, maps its
// runtime ID into the native 2225 domain through the adapter's own mapper, and
// reports how many land back on the same semantic name.
//
// This is the measurement behind "recipe results were the wrong item": a
// correct mapping is a name-preserving round trip, so any mismatch is a bug the
// client renders as a nearby-but-wrong item. Run with -v to see the table.
func TestItemMappingRoundTripDiagnostic(t *testing.T) {
	reg, err := blocktranslate.NativeRegistry(blocktranslate.NativeProtocol)
	if err != nil {
		t.Fatalf("native block registry: %v", err)
	}
	native, err := blocktranslate.NativeItems()
	if err != nil {
		t.Fatalf("native item registry: %v", err)
	}
	codec, err := v1_21_0.NewWithRegistries(reg, native)
	if err != nil {
		t.Fatalf("build 685 adapter: %v", err)
	}
	historical, err := v685.Items()
	if err != nil {
		t.Fatalf("685 item table: %v", err)
	}

	nativeName := make(map[int32]string, len(native))
	for _, entry := range native {
		nativeName[int32(entry.RuntimeID)] = entry.Name
	}

	names := make([]string, 0, len(historical))
	for name := range historical {
		names = append(names, name)
	}
	sort.Strings(names)

	mismatch, dropped := 0, 0
	for _, name := range names {
		mapped, ok := mapOneItem(codec, historical[name])
		if !ok {
			dropped++
			if dropped <= 25 {
				t.Logf("DROP  %-44s 685=%-5d -> no native counterpart", name, historical[name])
			}
			continue
		}
		gotName := nativeName[mapped]
		if gotName == "" {
			mismatch++
			if mismatch <= 25 {
				t.Logf("MISS  %-44s 685=%-5d -> %-5d (not in the native table)", name, historical[name], mapped)
			}
			continue
		}
		if gotName != name && !equivalentName(name, gotName) {
			mismatch++
			if mismatch <= 25 {
				t.Logf("WRONG %-44s 685=%-5d -> %-5d = %s", name, historical[name], mapped, gotName)
			}
		}
	}
	preserved := len(names) - mismatch - dropped
	t.Logf("ROUND TRIP: %d/%d names preserved, %d mismatched, %d dropped",
		preserved, len(names), mismatch, dropped)
}

// mapOneItem runs one item through the adapter's public conversion path.
func mapOneItem(codec minecraft.Protocol, historicalID int32) (int32, bool) {
	content := &packet.CreativeContent{Items: []protocol.CreativeItem{{
		CreativeItemNetworkID: 1,
		Item: protocol.ItemStack{
			ItemType: protocol.ItemType{NetworkID: historicalID},
			Count:    1,
		},
	}}}
	out := codec.ConvertToLatest(content, nil)
	if len(out) != 1 {
		return 0, false
	}
	converted, ok := out[0].(*packet.CreativeContent)
	if !ok || len(converted.Items) != 1 {
		return 0, false
	}
	return converted.Items[0].Item.NetworkID, true
}

// equivalentName accepts the renames the mapper is explicitly documented to
// apply, so a legitimate rename is not reported as a mapping error.
func equivalentName(historical, native string) bool {
	switch historical {
	case "minecraft:chain":
		return native == "minecraft:iron_chain"
	case "minecraft:reeds":
		return native == "minecraft:sugar_cane"
	}
	return false
}
