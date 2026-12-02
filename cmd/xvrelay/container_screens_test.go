package main

import (
	"bytes"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"

	"bedrock-cross-version-relay/internal/blocktranslate"
	v685 "github.com/shawtymarco/go-multiversion/data/v685"
)

// Full inventory of protocol-685 screens and their slot containers.
//
// The relay's job at this layer is protocol translation, not gameplay: when a
// 1.26.60 client opens a furnace / villager / anvil / smithing table / composter
// / spawner on a 1.21.0 host, the ContainerOpen packet must survive the 685
// codec unchanged. This table enumerates EVERY screen type Bedrock 1.21.0 can
// open, so a new adapter that shifts a byte or drops a field fails here rather
// than in the world.
//
// Screen type values are from gophertunnel v1.38.0 (protocol 685)
// minecraft/protocol/container.go; ContainerTypeInventory is -1.
var allScreenTypes = []struct {
	name string
	id   byte
}{
	{"inventory", 0xff}, // ContainerTypeInventory == iota-1 == -1
	{"container", 0},
	{"workbench", 1},
	{"furnace", 2},
	{"enchantment", 3},
	{"brewing_stand", 4},
	{"anvil", 5},
	{"dispenser", 6},
	{"dropper", 7},
	{"hopper", 8},
	{"cauldron", 9},
	{"cart_chest", 10},
	{"cart_hopper", 11},
	{"horse", 12},
	{"beacon", 13},
	{"structure_editor", 14},
	{"trade", 15},
	{"command_block", 16},
	{"jukebox", 17},
	{"armour", 18},
	{"hand", 19},
	{"compound_creator", 20},
	{"element_constructor", 21},
	{"material_reducer", 22},
	{"lab_table", 23},
	{"loom", 24},
	{"lectern", 25},
	{"grindstone", 26},
	{"blast_furnace", 27},
	{"smoker", 28},
	{"stonecutter", 29},
	{"cartography", 30},
	{"hud", 31},
	{"jigsaw_editor", 32},
	{"smithing_table", 33},
	{"chest_boat", 34},
	{"decorated_pot", 35},
	{"crafter", 36},
}

// Slot containers used by the screens above. These are the IDs that appear in
// StackRequestSlotInfo.ContainerID and must be preserved byte-for-byte.
var allSlotContainers = []struct {
	name string
	id   byte
}{
	{"anvil_input", 0}, {"anvil_material", 1}, {"anvil_result", 2},
	{"smithing_input", 3}, {"smithing_material", 4}, {"smithing_result", 5},
	{"armor", 6}, {"level_entity", 7}, {"beacon_payment", 8},
	{"brewing_input", 9}, {"brewing_result", 10}, {"brewing_fuel", 11},
	{"combined_hotbar_inventory", 12},
	{"crafting_input", 13}, {"crafting_output_preview", 14},
	{"recipe_construction", 15}, {"recipe_nature", 16}, {"recipe_items", 17},
	{"recipe_search", 18}, {"recipe_search_bar", 19}, {"recipe_equipment", 20},
	{"recipe_book", 21},
	{"enchanting_input", 22}, {"enchanting_material", 23},
	{"furnace_fuel", 24}, {"furnace_ingredient", 25}, {"furnace_result", 26},
	{"horse_equip", 27}, {"hotbar", 28}, {"inventory", 29}, {"shulker_box", 30},
	{"trade_ingredient_one", 31}, {"trade_ingredient_two", 32}, {"trade_result", 33},
	{"offhand", 34},
	{"compound_creator_input", 35}, {"compound_creator_output", 36},
	{"element_constructor_output", 37},
	{"material_reducer_input", 38}, {"material_reducer_output", 39},
	{"lab_table_input", 40},
	{"loom_input", 41}, {"loom_dye", 42}, {"loom_material", 43}, {"loom_result", 44},
	{"blast_furnace_ingredient", 45}, {"smoker_ingredient", 46},
	{"trade_two_ingredient_one", 47}, {"trade_two_ingredient_two", 48},
	{"trade_two_result", 49},
	{"grindstone_input", 50}, {"grindstone_additional", 51}, {"grindstone_result", 52},
	{"stonecutter_input", 53}, {"stonecutter_result", 54},
	{"cartography_input", 55}, {"cartography_additional", 56}, {"cartography_result", 57},
	{"barrel", 58}, {"cursor", 59}, {"created_output", 60},
	{"smithing_template", 61}, {"crafter_level_entity", 62},
}

func TestAllContainerOpenScreensRoundTrip685(t *testing.T) {
	codec, err := historicalCodec(685)
	if err != nil {
		t.Fatalf("685 codec: %v", err)
	}
	for _, screen := range allScreenTypes {
		t.Run(screen.name, func(t *testing.T) {
			pk := &packet.ContainerOpen{
				WindowID:                7,
				ContainerType:           screen.id,
				ContainerPosition:       protocol.BlockPos{3, 0, -5},
				ContainerEntityUniqueID: 0,
			}
			var buf bytes.Buffer
			w := codec.NewWriter(&buf, 0)
			pk.Marshal(w)

			// 685 ContainerOpen: WindowID u8, ContainerType u8, UBlockPos
			// (x varint, y varuint, z varint), entity ID varint64.
			if buf.Len() < 4 {
				t.Fatalf("ContainerOpen too short: %d bytes", buf.Len())
			}
			back := codec.Packets(false)[packet.IDContainerOpen]()
			back.Marshal(codec.NewReader(bytes.NewReader(buf.Bytes()), 0, true))
			latest := codec.ConvertToLatest(back, nil)
			if len(latest) != 1 {
				t.Fatalf("ConvertToLatest returned %d packets", len(latest))
			}
			got, ok := latest[0].(*packet.ContainerOpen)
			if !ok {
				t.Fatalf("round trip produced %T, want *packet.ContainerOpen", latest[0])
			}
			if got.WindowID != pk.WindowID || got.ContainerType != pk.ContainerType ||
				got.ContainerPosition != pk.ContainerPosition {
				t.Fatalf("round trip drifted: got %+v want %+v (hex=%x)", got, pk, buf.Bytes())
			}
		})
	}
}

func TestAllSlotContainersAreDistinct(t *testing.T) {
	seen := map[byte]string{}
	for _, c := range allSlotContainers {
		if prev, ok := seen[c.id]; ok {
			t.Errorf("container id %d used by both %s and %s", c.id, prev, c.name)
		}
		seen[c.id] = c.name
	}
	if len(seen) != 63 {
		t.Errorf("enumerated %d distinct slot containers, want 63", len(seen))
	}
	if len(allScreenTypes) != 38 {
		t.Errorf("enumerated %d screens, want 38", len(allScreenTypes))
	}
}

// The interactive blocks the user asked about must have a defined screen type
// and a defined set of slot containers. A missing entry means the relay cannot
// represent that interaction at all.
func TestRequestedInteractiveBlocksHaveScreens(t *testing.T) {
	want := []string{
		"furnace", "blast_furnace", "smoker", "trade", "smithing_table",
		"anvil", "workbench", "brewing_stand", "enchantment", "loom",
		"grindstone", "stonecutter", "cartography", "beacon", "hopper",
		"dispenser", "dropper", "container",
		"compound_creator", "element_constructor", "material_reducer",
		"lab_table", "crafter", "lectern", "horse", "cauldron",
	}
	known := map[string]bool{}
	for _, s := range allScreenTypes {
		known[s.name] = true
	}
	for _, name := range want {
		if !known[name] {
			t.Errorf("requested interactive block %q has no screen type in protocol 685", name)
		}
	}
	// Composter and mob spawner are not container screens: they are driven by
	// block actions / entity data. Pin that fact so nobody expects a ContainerOpen.
	for _, name := range []string{"composter", "spawner", "barrel", "shulker_box"} {
		if known[name] {
			t.Errorf("%q is not a distinct ContainerType screen", name)
		}
	}
	// barrel and shulker box both open as ContainerTypeContainer (0); that is
	// correct and the case is covered by the round-trip table above.
}

// Every block the user asked about must have at least one state that survives
// the 685 -> 2225 block translation. Use the real registry states (with their
// exact typed properties) instead of SourceID(name, nil), which only matches
// property-free blocks.
func TestInteractiveBlocksTranslate685To2225(t *testing.T) {
	states, err := v685.BlockStates()
	if err != nil {
		t.Fatalf("v685 block states: %v", err)
	}
	blocks := []string{
		"minecraft:furnace", "minecraft:blast_furnace", "minecraft:smoker",
		"minecraft:anvil",
		"minecraft:smithing_table", "minecraft:grindstone", "minecraft:loom",
		"minecraft:stonecutter", "minecraft:cartography_table",
		"minecraft:enchanting_table", "minecraft:brewing_stand",
		"minecraft:composter", "minecraft:mob_spawner",
		"minecraft:barrel", "minecraft:hopper", "minecraft:dispenser",
		"minecraft:dropper", "minecraft:beacon", "minecraft:lectern",
		"minecraft:crafter", "minecraft:decorated_pot",
		"minecraft:chest", "minecraft:trapped_chest", "minecraft:undyed_shulker_box",
	}
	m, err := blocktranslate.New(685, 2225, true, nil)
	if err != nil {
		t.Fatalf("685 -> 2225 block mapper: %v", err)
	}
	for _, name := range blocks {
		t.Run(name, func(t *testing.T) {
			var found bool
			for _, st := range states {
				if st.Name != name {
					continue
				}
				found = true
				id, ok := m.SourceID(name, st.Properties)
				if !ok {
					t.Fatalf("state %s %v absent from mapper", name, st.Properties)
				}
				out, err := m.Map(id)
				if err != nil {
					t.Fatalf("translate %s: %v", name, err)
				}
				if out == 0 {
					t.Fatalf("%s translated to AIR", name)
				}
				return // one state is enough to prove the block translates
			}
			if !found {
				t.Fatalf("block %s absent from v685 registry", name)
			}
		})
	}
}
