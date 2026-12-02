package main

import (
	"bytes"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
)

// TestProbeOutboundEncoding prints the exact bytes clientclone would put on a
// 1.21.0 wire for the packets that currently kill the connection. It exists to
// separate "the adapter encodes it wrong" from "the adapter is never asked".
func TestProbeOutboundEncoding(t *testing.T) {
	proto := v1_21_0.New()

	take := &protocol.TakeStackRequestAction{}
	take.Count = 1
	take.Source = protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
		Slot:           9,
		StackNetworkID: 21,
	}
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerHotBar},
		Slot:      0,
	}

	cases := []packet.Packet{
		&packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
			RequestID: 7,
			Actions:   []protocol.StackRequestAction{take},
		}}},
		&packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
			RequestID: 8,
			Actions: []protocol.StackRequestAction{
				&protocol.CraftRecipeStackRequestAction{RecipeNetworkID: 144, NumberOfCrafts: 1},
			},
		}}},
		&packet.CommandRequest{
			CommandLine: "give @s oak_log 8",
			CommandOrigin: protocol.CommandOrigin{
				Origin: protocol.CommandOriginPlayer,
			},
		},
	}

	for _, pk := range cases {
		out := proto.ConvertFromLatest(pk, nil)
		if len(out) != 1 {
			t.Logf("%T -> %d packets", pk, len(out))
			continue
		}
		buf := &bytes.Buffer{}
		w := proto.NewWriter(buf, 0)
		out[0].Marshal(w)
		t.Logf("%-24T wrapped=%-28T id=%d hex=%x", pk, out[0], out[0].ID(), buf.Bytes())
	}
}
