package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"

	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
)

func zzInt16(r *byteReader) int16 {
	b := r.take(2)
	return int16(uint16(b[0]) | uint16(b[1])<<8)
}

func zzString(r *byteReader) string {
	n := r.varuint()
	return string(r.take(int(n)))
}

// zzHeader consumes the 685 PlayerAuthInput prefix and returns the request bytes
// (everything between the header and the 8-byte AnalogueMoveVector trailer).
func zzRequest(t *testing.T, pk *packet.PlayerAuthInput) []byte {
	t.Helper()
	codec := v1_21_0.New()
	converted := codec.ConvertFromLatest(pk, nil)
	if len(converted) != 1 {
		t.Fatalf("converted count=%d", len(converted))
	}
	var buf bytes.Buffer
	converted[0].Marshal(codec.NewWriter(&buf, 0))
	all := buf.Bytes()
	fmt.Printf("PAI_TOTAL len=%d hex=%s\n", len(all), hex.EncodeToString(all))

	r := &byteReader{buf: all}
	r.skip(4 + 4 + 12 + 8 + 4)
	flags := r.varuint()
	r.varuint()
	r.varuint()
	r.varuint()
	r.varuint()
	r.skip(12)
	fmt.Printf("INPUTDATA=%#x headerConsumed=%d rest=%d\n", flags, r.off, len(r.rest()))
	rest := r.rest()
	req := rest[:len(rest)-8]
	fmt.Printf("REQUEST len=%d hex=%s\n", len(req), hex.EncodeToString(req))
	fmt.Printf("TRAILER len=8 hex=%s\n", hex.EncodeToString(rest[len(rest)-8:]))
	return req
}

// Temporary diagnostic: dump the exact 685 bytes of an AutoCraft request so the
// action body can be hand-decoded against gophertunnel v1.38.0's layout.
func TestZZDumpAutoCraft(t *testing.T) {
	req := protocol.ItemStackRequest{
		RequestID: 1,
		Actions: []protocol.StackRequestAction{
			&protocol.AutoCraftRecipeStackRequestAction{
				RecipeNetworkID: 745,
				NumberOfCrafts:  1,
				Ingredients: []protocol.ItemDescriptorCount{{
					Descriptor: &protocol.DefaultItemDescriptor{
						Name:          "minecraft:oak_log",
						MetadataValue: 0,
					},
					Count: 1,
				}},
			},
		},
		FilterCause: 0,
	}
	pk := &packet.PlayerAuthInput{
		Position:         [3]float32{0.5, 70, 0.5},
		InputMode:        packet.InputModeTouch,
		PlayMode:         packet.PlayModeNormal,
		InteractionModel: packet.InteractionModelTouch,
		Tick:             42,
		InputData:        protocol.NewInputFlags(packet.InputFlagCount),
		ItemStackRequest: protocol.Option(req),
	}

	reqBytes := zzRequest(t, pk)
	d := &byteReader{buf: reqBytes}
	fmt.Printf("  RequestID(int32)=%d\n", d.int32())
	fmt.Printf("  actions=%d\n", d.varuint())
	fmt.Printf("  actionID=%d (CraftRecipeAuto=%d)\n", d.byte(), protocol.StackRequestActionCraftRecipeAuto)
	fmt.Printf("  recipeID(varuint)=%d\n", d.varuint())
	fmt.Printf("  timesCrafted(uint8)=%d\n", d.byte())
	nIng := d.varuint()
	fmt.Printf("  ingredients=%d\n", nIng)
	for i := uint64(0); i < nIng; i++ {
		fmt.Printf("    ing[%d] kind=%d\n", i, d.byte())
		fmt.Printf("    ing[%d] name=%q\n", i, zzString(d))
		fmt.Printf("    ing[%d] metadata(int16)=%d\n", i, zzInt16(d))
		fmt.Printf("    ing[%d] count(varint)=%d\n", i, d.zigzag())
	}
	fmt.Printf("  filterStrings=%d\n", d.varuint())
	fmt.Printf("  filterCause(int32)=%d\n", d.int32())
	fmt.Printf("  LEFTOVER=%d hex=%s err=%v\n", len(d.rest()), hex.EncodeToString(d.rest()), d.err())
}

func TestZZDumpTake(t *testing.T) {
	take := &protocol.TakeStackRequestAction{}
	take.Count = 1
	take.Source = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
		Slot:      0,
	}
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
		Slot:      1,
	}
	req := protocol.ItemStackRequest{
		RequestID: 1,
		Actions:   []protocol.StackRequestAction{take},
	}
	pk := &packet.PlayerAuthInput{
		Position:         [3]float32{0.5, 70, 0.5},
		InputMode:        packet.InputModeTouch,
		PlayMode:         packet.PlayModeNormal,
		InteractionModel: packet.InteractionModelTouch,
		Tick:             42,
		InputData:        protocol.NewInputFlags(packet.InputFlagCount),
		ItemStackRequest: protocol.Option(req),
	}
	reqBytes := zzRequest(t, pk)
	d := &byteReader{buf: reqBytes}
	fmt.Printf("  RequestID(int32)=%d\n", d.int32())
	fmt.Printf("  actions=%d\n", d.varuint())
	fmt.Printf("  actionID=%d (Take=%d)\n", d.byte(), protocol.StackRequestActionTake)
	fmt.Printf("  count=%d\n", d.byte())
	fmt.Printf("  srcContainer=%d srcSlot=%d srcNet=%d\n", d.byte(), d.byte(), d.zigzag())
	fmt.Printf("  dstContainer=%d dstSlot=%d dstNet=%d\n", d.byte(), d.byte(), d.zigzag())
	fmt.Printf("  filterStrings=%d\n", d.varuint())
	fmt.Printf("  filterCause(int32)=%d\n", d.int32())
	fmt.Printf("  LEFTOVER=%d hex=%s err=%v\n", len(d.rest()), hex.EncodeToString(d.rest()), d.err())
}
