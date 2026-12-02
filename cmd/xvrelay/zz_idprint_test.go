package main

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func TestPrintIDs(t *testing.T) {
	t.Logf("ItemStackRequest=%d", packet.IDItemStackRequest)
	t.Logf("ItemStackResponse=%d", packet.IDItemStackResponse)
	t.Logf("ClientCameraAimAssist=%d", packet.IDClientCameraAimAssist)
	t.Logf("PartyDestinationCookieResponse=%d", packet.IDPartyDestinationCookieResponse)
	t.Logf("CraftingData=%d", packet.IDCraftingData)
	t.Logf("CommandRequest=%d", packet.IDCommandRequest)
}
