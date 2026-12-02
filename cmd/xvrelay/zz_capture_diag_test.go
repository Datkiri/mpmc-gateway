package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestDecodeCapturedCraftingData decodes the 2225 client-bound CraftingData the
// relay wrote at 19:37, before the item-ID fix. At that time the packet passed
// through untouched, so its payload still carries the host's RAW 685 values —
// which makes it the only available record of the host's own recipe fields.
//
// Purpose: read the chain recipe exactly as the host sent it (output ID,
// BlockRuntimeID, metadata) so the reason it disappears during the upgrade can
// be measured instead of guessed.
func TestDecodeCapturedCraftingData(t *testing.T) {
	path := `D:\Documents\Muti Player For MCPE\_xver-historical-publish\dist\log\wire-52-193753.bin`
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("capture not available: %v", err)
	}
	t.Logf("payload=%d bytes", len(data))

	var pk packet.CraftingData
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("decode panicked: %v", r)
			}
		}()
		pk.Marshal(protocol.NewReader(bytes.NewBuffer(data), 0, false))
	}()
	t.Logf("decoded: shaped=%d shapeless=%d multi=%d userdata=%d potion=%d container=%d",
		len(pk.ShapedRecipes), len(pk.ShapelessRecipes), len(pk.MultiRecipes),
		len(pk.UserDataShapelessRecipes), len(pk.PotionRecipes),
		len(pk.PotionContainerChangeRecipes))

	show := func(kind, id string, out []protocol.ItemStack, in []protocol.ItemDescriptorCount) {
		lower := strings.ToLower(id)
		if !strings.Contains(lower, "chain") && !strings.Contains(lower, "torch") {
			return
		}
		for _, stack := range out {
			names := make([]string, 0, len(in))
			for _, d := range in {
				switch desc := d.Descriptor.(type) {
				case *protocol.DefaultItemDescriptor:
					names = append(names, desc.Name)
				case *protocol.ItemTagItemDescriptor:
					names = append(names, "tag:"+desc.Tag)
				default:
					names = append(names, "?")
				}
			}
			t.Logf("RECIPE %-9s id=%-34q outNID=%-5d count=%d blockRuntimeID=%d meta=%d in=%v",
				kind, id, stack.NetworkID, stack.Count, stack.BlockRuntimeID, stack.MetadataValue, names)
		}
	}
	for _, recipe := range pk.ShapedRecipes {
		show("shaped", recipe.RecipeID, recipe.Output, recipe.Input)
	}
	for _, recipe := range pk.ShapelessRecipes {
		show("shapeless", recipe.RecipeID, recipe.Output, recipe.Input)
	}
}
