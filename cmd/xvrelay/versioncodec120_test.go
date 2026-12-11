package main

import (
	"bytes"
	"testing"

	"bedrock-cross-version-relay/internal/versioncodec"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestLegacyStartGameItems120RoundTrip proves every 1.20 adapter's embedded
// StartGame item table is recoverable by the client-side compatibility reader.
// Regression for the forward 1.20 smoke failure "GameData().Items is empty":
// the 685 reader desynchronises on the 1.20 byte layout (no ServerID/WorldID/
// ScenarioID, bool vs varint EditorWorldType on 589/594, Hardcore on 671).
func TestLegacyStartGameItems120RoundTrip(t *testing.T) {
	for _, id := range []int32{589, 594, 618, 622, 630, 649, 662, 671} {
		codec, err := historicalCodec(id)
		if err != nil {
			t.Fatalf("codec %d: %v", id, err)
		}
		out := codec.ConvertFromLatest(&packet.StartGame{}, nil)
		if len(out) == 0 {
			t.Fatalf("protocol %d: StartGame was dropped", id)
		}
		buf := &bytes.Buffer{}
		out[0].Marshal(codec.NewWriter(buf, 0))
		if buf.Len() == 0 {
			t.Fatalf("protocol %d: StartGame marshalled to zero bytes", id)
		}
		items, err := versioncodec.LegacyStartGameItems120(buf.Bytes(), id)
		if err != nil {
			t.Fatalf("protocol %d: LegacyStartGameItems120: %v", id, err)
		}
		if len(items) == 0 {
			t.Fatalf("protocol %d: recovered an empty item table", id)
		}
		var shield bool
		for _, item := range items {
			if item.Name == "minecraft:shield" && item.RuntimeID != 0 {
				shield = true
			}
		}
		if !shield {
			t.Errorf("protocol %d: recovered table has no usable shield entry (%d items)", id, len(items))
		}
		t.Logf("protocol %d: recovered %d items from %d StartGame bytes", id, len(items), buf.Len())
	}
}
