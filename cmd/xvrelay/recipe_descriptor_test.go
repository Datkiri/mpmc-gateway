package main

import (
	"bytes"
	"encoding/binary"
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// buildLegacyShapedRecipePacket hand-builds a 1.21.0 CraftingData payload containing exactly
// one 1x1 shaped recipe whose single input is an itemDescriptorDefault — the int16 network-ID
// form the real host uses for recipe ingredients. Nothing here is produced by the codec under
// test, so the fixture cannot drift with it.
//
// 1.21.0 CraftingData layout (see marshalCraftingData):
//
//	varuint32  recipe count
//	  varint32 recipe type (zigzag; 1 = shaped)
//	  string   RecipeID
//	  varint32 Width
//	  varint32 Height
//	  Width*Height x ItemDescriptorCount, NO count prefix (FuncSliceOfLen)
//	    uint8    descriptor kind (1 = itemDescriptorDefault)
//	    int16    network ID
//	    int16    metadata, ONLY when network ID != 0
//	    varint32 Count            <-- written after the descriptor, zigzag
//	  varuint32 output count
//	    ...ItemStack entries...
//	  16 bytes UUID
//	  string   Block
//	  varint32 Priority
//	  bool     AssumeSymmetry
//	  uint8    unlock context (0 = None, then a descriptor slice follows)
//	  varuint32 unlock ingredient count
//	  varuint32 RecipeNetworkID
//	varuint32  potion recipe count
//	varuint32  potion container change count
//	varuint32  material reducer count
//	bool       ClearRecipes
func buildLegacyShapedRecipePacket(t *testing.T, inputNetworkID int16) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteByte(1)                // one recipe
	b.WriteByte(2)                // recipe type 1 (shaped), zigzag-encoded
	b.WriteByte(1)                // RecipeID length
	b.WriteByte('p')              // RecipeID "p"
	b.WriteByte(2)                // Width 1
	b.WriteByte(2)                // Height 1
	b.WriteByte(1)                // descriptor kind 1 = itemDescriptorDefault
	if err := binary.Write(&b, binary.LittleEndian, inputNetworkID); err != nil {
		t.Fatal(err)
	}
	if err := binary.Write(&b, binary.LittleEndian, int16(0)); err != nil { // metadata
		t.Fatal(err)
	}
	b.WriteByte(2)                // Count 1 (varint32, zigzag)
	b.WriteByte(0)                // output count 0 — keeps the fixture free of ItemStack encoding
	b.Write(make([]byte, 16))     // UUID
	b.WriteByte(0)                // Block ""
	b.WriteByte(0)                // Priority 0
	b.WriteByte(0)                // AssumeSymmetry false
	b.WriteByte(0)                // unlock context None
	b.WriteByte(0)                // unlock ingredient count 0
	b.Write([]byte{0x90, 0x01})   // RecipeNetworkID 144 (varuint32)
	b.WriteByte(0)                // potion recipes
	b.WriteByte(0)                // potion container changes
	b.WriteByte(0)                // material reducers
	b.WriteByte(1)                // ClearRecipes
	return b.Bytes()
}

// TestLegacyRecipeDescriptorResolvesName is the regression guard for the empty recipe book.
//
// The 1.21.0 wire identifies a recipe ingredient by NETWORK ID (itemDescriptorDefault),
// while 1.26.60 descriptors carry a NAME. The adapter used to read the id and discard it,
// so every recipe input reached the client with Name == "". The client then had nothing to
// bind the recipes to: the recipe book rendered empty, and a nameless 2x2 recipe
// (4 planks -> crafting table) matched an EMPTY grid, offering a crafting table in the
// output slot with nothing placed.
//
// This test decodes the real 1.21.0 byte form and asserts the name survives.
func TestLegacyRecipeDescriptorResolvesName(t *testing.T) {
	entries, err := blocktranslate.NativeItems()
	if err != nil {
		t.Fatalf("native items: %v", err)
	}
	var planksID int32
	found := false
	for _, entry := range entries {
		if entry.Name == "minecraft:oak_planks" {
			planksID, found = int32(entry.RuntimeID), true
			break
		}
	}
	if !found {
		t.Fatal("native registry has no minecraft:oak_planks — fixture cannot be built")
	}
	if planksID <= 0 || planksID > 0x7fff {
		t.Fatalf("oak planks runtime ID %d does not fit the wire's int16", planksID)
	}

	codec, err := historicalCodec(685)
	if err != nil {
		t.Fatalf("685 codec: %v", err)
	}
	raw := buildLegacyShapedRecipePacket(t, int16(planksID))
	pk := codec.Packets(false)[packet.IDCraftingData]()
	pk.Marshal(codec.NewReader(bytes.NewBuffer(raw), 0, true))

	decoded, ok := unwrapWirePacket(pk).(*packet.CraftingData)
	if !ok {
		t.Fatalf("decoded %T, want *packet.CraftingData", pk)
	}
	if len(decoded.ShapedRecipes) != 1 {
		t.Fatalf("decoded %d shaped recipes, want 1 (fixture layout is wrong)", len(decoded.ShapedRecipes))
	}
	if len(decoded.ShapedRecipes[0].Input) != 1 {
		t.Fatalf("decoded %d inputs, want 1", len(decoded.ShapedRecipes[0].Input))
	}
	descriptor, ok := decoded.ShapedRecipes[0].Input[0].Descriptor.(*protocol.DefaultItemDescriptor)
	if !ok {
		t.Fatalf("input descriptor is %T, want *DefaultItemDescriptor",
			decoded.ShapedRecipes[0].Input[0].Descriptor)
	}
	if descriptor.Name != "minecraft:oak_planks" {
		t.Fatalf("input descriptor name is %q, want %q — the network ID was read but not "+
			"resolved, which empties the client's recipe book",
			descriptor.Name, "minecraft:oak_planks")
	}
	if decoded.ShapedRecipes[0].RecipeNetworkID != 144 {
		t.Errorf("RecipeNetworkID=%d, want 144", decoded.ShapedRecipes[0].RecipeNetworkID)
	}
}
