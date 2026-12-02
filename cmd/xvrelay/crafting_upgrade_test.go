package main

import (
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
)

// TestCraftingDataUpgradesItemIDsToNative pins the live symptom "the crafting
// menu has recipes but every result is the WRONG item" (reported 2026-11-26:
// a wood log in the grid produced a crafting-table icon in the output slot).
//
// The 685 adapter's wire reader decodes recipe ItemStacks verbatim, so a
// CraftingData packet leaving the host carries 685 runtime IDs. The relay's
// semantic domain between codecs is the native 2225 table (see
// registryAwareCodec), so ConvertToLatest must translate them. It did not:
// convertGameplayToLatest had no *packet.CraftingData case at all, and 685
// IDs happen to land inside the 2225 ID range, so every recipe result
// resolved to a DIFFERENT valid item instead of failing loudly.
//
// Measured before the fix: gold_ingot_from_block output arrived as
// minecraft:wooden_pickaxe x9, stick arrived as minecraft:golden_pickaxe.
// TestCreativeContentUpgradesItemIDsToNative pins the second half of the same
// bug. marshalCreativeContent decodes each entry through legacy.Item(), which
// is marshalItem — identity, no translation — so the flat 685 creative list
// reached a 1.26.60 client carrying 685 runtime IDs.
//
// The damage was doubled by fillCreativeGroups, which resolves GroupIndex
// against the 2225-era blocktranslate.Creative() snapshot: looking a 685 ID up
// in a 2225 index put items in the wrong tab, which is why the creative screen
// looked empty even though CreativeContent=1 was on the wire.
func TestCreativeContentUpgradesItemIDsToNative(t *testing.T) {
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
	nativeByName := make(map[string]int32, len(native))
	for _, entry := range native {
		nativeByName[entry.Name] = int32(entry.RuntimeID)
	}

	names := []string{
		"minecraft:bedrock",
		"minecraft:oak_log",
		"minecraft:stick",
		"minecraft:diamond_pickaxe",
		"minecraft:command_block",
		"minecraft:gold_ingot",
	}
	content := &packet.CreativeContent{}
	for index, name := range names {
		nativeID, ok := historical[name]
		if !ok {
			t.Fatalf("%s missing from the 685 item table", name)
		}
		content.Items = append(content.Items, protocol.CreativeItem{
			CreativeItemNetworkID: uint32(index + 1),
			Item: protocol.ItemStack{
				ItemType: protocol.ItemType{NetworkID: nativeID},
				Count:    1,
			},
			GroupIndex: 0,
		})
	}

	out := codec.ConvertToLatest(content, nil)
	if len(out) != 1 {
		t.Fatalf("ConvertToLatest returned %d packets, want 1", len(out))
	}
	converted, ok := out[0].(*packet.CreativeContent)
	if !ok {
		t.Fatalf("ConvertToLatest returned %T, want *packet.CreativeContent", out[0])
	}
	if len(converted.Items) != len(names) {
		t.Fatalf("creative item count changed: %d -> %d", len(names), len(converted.Items))
	}
	for index, name := range names {
		got := converted.Items[index].Item.NetworkID
		want := nativeByName[name]
		if got != want {
			gotName := "unknown"
			for _, entry := range native {
				if int32(entry.RuntimeID) == got {
					gotName = entry.Name
					break
				}
			}
			t.Errorf("creative %q: arrived as id %d (%s), want id %d", name, got, gotName, want)
		}
	}
}

func TestCraftingDataUpgradesItemIDsToNative(t *testing.T) {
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
	nativeByName := make(map[string]int32, len(native))
	for _, entry := range native {
		nativeByName[entry.Name] = int32(entry.RuntimeID)
	}

	// Every one of these was observed arriving as a different item.
	names := []string{
		"minecraft:stick",
		"minecraft:gold_ingot",
		"minecraft:gold_nugget",
		"minecraft:charcoal",
		"minecraft:redstone",
		"minecraft:pumpkin_seeds",
		"minecraft:oak_planks",
	}
	recipes := make([]protocol.ShapedRecipe, 0, len(names))
	for index, name := range names {
		nativeID, ok := historical[name]
		if !ok {
			t.Fatalf("%s missing from the 685 item table", name)
		}
		recipes = append(recipes, protocol.ShapedRecipe{
			RecipeID: name,
			Width:    1,
			Height:   1,
			Input: []protocol.ItemDescriptorCount{{
				Descriptor: &protocol.DefaultItemDescriptor{Name: "minecraft:oak_log"},
				Count:      1,
			}},
			Output: []protocol.ItemStack{{
				ItemType: protocol.ItemType{NetworkID: nativeID},
				Count:    1,
			}},
			RecipeNetworkID: uint32(index + 1),
		})
	}

	out := codec.ConvertToLatest(&packet.CraftingData{ShapedRecipes: recipes}, nil)
	if len(out) != 1 {
		t.Fatalf("ConvertToLatest returned %d packets, want 1", len(out))
	}
	converted, ok := out[0].(*packet.CraftingData)
	if !ok {
		t.Fatalf("ConvertToLatest returned %T, want *packet.CraftingData", out[0])
	}
	if len(converted.ShapedRecipes) != len(recipes) {
		t.Fatalf("recipe count changed: %d -> %d", len(recipes), len(converted.ShapedRecipes))
	}

	for index, name := range names {
		got := converted.ShapedRecipes[index].Output[0].NetworkID
		want, ok := nativeByName[name]
		if !ok {
			t.Fatalf("%s missing from the native 2225 item table", name)
		}
		if got != want {
			gotName := "unknown"
			for _, entry := range native {
				if int32(entry.RuntimeID) == got {
					gotName = entry.Name
					break
				}
			}
			t.Errorf("recipe %q: output arrived as id %d (%s), want id %d (%s)",
				name, got, gotName, want, name)
		}
	}
}
