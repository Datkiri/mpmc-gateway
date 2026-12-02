package main

import (
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
)

// TestChainIDDiagnostic pins down the one recipe that still looked wrong live:
// the 1.21.0 "chain" recipe. It prints the raw 685 ID, the mapped 2225 ID and
// the names on both sides of the table so a wrong lookup is visible directly.
func TestChainIDDiagnostic(t *testing.T) {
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

	nativeByID := make(map[int32]string, len(native))
	nativeByName := make(map[string]int32, len(native))
	for _, entry := range native {
		nativeByID[int32(entry.RuntimeID)] = entry.Name
		nativeByName[entry.Name] = int32(entry.RuntimeID)
	}

	for _, name := range []string{
		"minecraft:chain",
		"minecraft:iron_chain",
		"minecraft:iron_ingot",
		"minecraft:iron_nugget",
		"minecraft:warped_fungus_on_a_stick",
	} {
		histID, inHist := historical[name]
		natID, inNat := nativeByName[name]
		natName := ""
		if inHist {
			natName = nativeByID[histID]
		}
		t.Logf("%-38s 685=%-6v(%v)  2225=%-6v(%v)  same-number-2225-name=%q",
			name, histID, inHist, natID, inNat, natName)
	}

	if histID, ok := historical["minecraft:chain"]; ok {
		mapped, mappedOK := mapOneItem(codec, histID)
		t.Logf("MAP 685 chain (%d) -> %d (%v) = %q", histID, mapped, mappedOK, nativeByID[mapped])
	}

	// The recipe itself, straight through the adapter.
	content := &packet.CraftingData{ShapelessRecipes: []protocol.ShapelessRecipe{{
		RecipeID: "minecraft:chain_recipeId",
		Output: []protocol.ItemStack{{
			ItemType: protocol.ItemType{NetworkID: historical["minecraft:chain"]},
			Count:    1,
		}},
	}}}
	out := codec.ConvertToLatest(content, nil)
	if len(out) != 1 {
		t.Fatalf("conversion returned %d packets", len(out))
	}
	converted, ok := out[0].(*packet.CraftingData)
	if !ok || len(converted.ShapelessRecipes) != 1 {
		t.Fatalf("shapeless recipe did not survive: %#v", out[0])
	}
	result := converted.ShapelessRecipes[0].Output[0]
	t.Logf("SHAPELESS OUTPUT AFTER CONVERSION: id=%d name=%q", result.NetworkID, nativeByID[result.NetworkID])
}
