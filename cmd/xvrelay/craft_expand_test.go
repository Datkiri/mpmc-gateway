package main

// Pins the multi-craft count fix against the exact request a 1.26.60 client sends for
// Shift+Click on the crafting output (captured live 2026-12-02 19:42:06, req=-81).
//
// Protocol 685 cannot carry the craft count in CraftRecipeStackRequestAction (no such
// field — gophertunnel@v1.38.0 minecraft/protocol/item_stack.go:409 writes
// RecipeNetworkID and stops). The count has to travel in
// CraftResultsDeprecatedStackRequestAction.TimesCrafted instead, which sits directly
// after CraftRecipe and is the only field in this shape that can express "how many".
// These tests pin both halves: the field moves, and everything else does not.

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// placeAction builds a Place action. transferStackRequestAction is unexported, so the
// struct cannot be filled with a composite literal; the promoted fields are assignable.
func placeAction(count byte, srcContainer, srcSlot byte, srcNet int32, dstSlot byte) *protocol.PlaceStackRequestAction {
	p := &protocol.PlaceStackRequestAction{}
	p.Count = count
	p.Source = protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: srcContainer},
		Slot:           srcSlot,
		StackNetworkID: srcNet,
	}
	p.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerCombinedHotBarAndInventory},
		Slot:      dstSlot,
	}
	return p
}

// liveShiftClickRequest rebuilds the captured request verbatim, including the counts.
func liveShiftClickRequest() *packet.ItemStackRequest {
	return &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
		RequestID: -81,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftRecipeStackRequestAction{RecipeNetworkID: 745, NumberOfCrafts: 16},
			&protocol.CraftResultsDeprecatedStackRequestAction{
				ResultItems:  []protocol.StackRequestItem{{Identifier: "minecraft:oak_planks", Count: 4}},
				TimesCrafted: 1,
			},
			&protocol.ConsumeStackRequestAction{
				DestroyStackRequestAction: protocol.DestroyStackRequestAction{
					Count:  16,
					Source: protocol.StackRequestSlotInfo{Container: protocol.FullContainerName{ContainerID: protocol.ContainerCraftingInput}, Slot: 29, StackNetworkID: 166},
				},
			},
			placeAction(62, protocol.ContainerCreatedOutput, 50, 166, 14),
			placeAction(2, protocol.ContainerCreatedOutput, 50, 166, 15),
		},
	}}}
}

// TestRewriteMovesCountIntoCraftResults is the core assertion: the count lands in
// TimesCrafted, and the client's own Consume/Place prediction is forwarded untouched.
func TestRewriteMovesCountIntoCraftResults(t *testing.T) {
	pk := liveShiftClickRequest()
	out, n := rewriteMultiCraft(pk)
	if n != 1 {
		t.Fatalf("rewrite reported %d conversions, want 1", n)
	}
	got := out.(*packet.ItemStackRequest)
	if len(got.Requests) != 1 {
		t.Fatalf("requests=%d, want 1", len(got.Requests))
	}
	req := got.Requests[0]
	if req.RequestID != -81 {
		t.Fatalf("RequestID=%d, want -81 (the client must still recognise its own response)", req.RequestID)
	}
	if len(req.Actions) != 5 {
		t.Fatalf("actions=%d, want the original 5: only the count field may change", len(req.Actions))
	}
	craft, ok := req.Actions[0].(*protocol.CraftRecipeStackRequestAction)
	if !ok || craft.RecipeNetworkID != 745 {
		t.Fatalf("actions[0]=%T, want CraftRecipe(id=745)", req.Actions[0])
	}
	results, ok := req.Actions[1].(*protocol.CraftResultsDeprecatedStackRequestAction)
	if !ok {
		t.Fatalf("actions[1]=%T, want CraftResults", req.Actions[1])
	}
	if results.TimesCrafted != 16 {
		t.Fatalf("TimesCrafted=%d, want 16 — this is the only field 685 can carry the count in",
			results.TimesCrafted)
	}
	if len(results.ResultItems) != 1 || results.ResultItems[0].Count != 4 {
		t.Fatalf("ResultItems=%v, want the captured oak_planks x4 untouched", results.ResultItems)
	}
	consume, ok := req.Actions[2].(*protocol.ConsumeStackRequestAction)
	if !ok || consume.Count != 16 || consume.Source.Slot != 29 {
		t.Fatalf("Consume=%T n=%d slot=%d, want n=16 slot=29 untouched",
			req.Actions[2], consume.Count, consume.Source.Slot)
	}
	for i, want := range []byte{62, 2} {
		place, ok := req.Actions[3+i].(*protocol.PlaceStackRequestAction)
		if !ok || place.Count != want {
			t.Fatalf("actions[%d]=%T count=%d, want Place(n=%d) untouched", 3+i, req.Actions[3+i], place.Count, want)
		}
	}
}

// TestRewriteLeavesSingleCraftAlone guards the working path: a one-at-a-time craft must
// not be touched, or every ordinary click would change behaviour.
func TestRewriteLeavesSingleCraftAlone(t *testing.T) {
	pk := &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
		RequestID: -5,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftRecipeStackRequestAction{RecipeNetworkID: 745, NumberOfCrafts: 1},
			&protocol.CreateStackRequestAction{ResultsSlot: 0},
		},
	}}}
	out, n := rewriteMultiCraft(pk)
	if n != 0 {
		t.Fatalf("rewrite converted a single craft (n=%d)", n)
	}
	got := out.(*packet.ItemStackRequest)
	if len(got.Requests[0].Actions) != 2 {
		t.Fatalf("actions=%d, want the original 2 untouched", len(got.Requests[0].Actions))
	}
}

// TestRewriteNeedsACraftResultsRecord: with no CraftResults there is nowhere to put the
// count, and inventing an action the client never sent would be worse than doing
// nothing. The request must come back byte-identical.
func TestRewriteNeedsACraftResultsRecord(t *testing.T) {
	pk := &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
		RequestID: -7,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftRecipeStackRequestAction{RecipeNetworkID: 745, NumberOfCrafts: 16},
			&protocol.CreateStackRequestAction{ResultsSlot: 0},
		},
	}}}
	out, n := rewriteMultiCraft(pk)
	if n != 0 {
		t.Fatalf("rewrite fired without a CraftResults carrier (n=%d)", n)
	}
	if got := len(out.(*packet.ItemStackRequest).Requests[0].Actions); got != 2 {
		t.Fatalf("actions=%d, want 2 untouched", got)
	}
}

// TestRewriteHandlesNestedCarrier covers the 1.26.60 carrier: the request rides inside
// PlayerAuthInput, not as a standalone packet.
func TestRewriteHandlesNestedCarrier(t *testing.T) {
	inner := liveShiftClickRequest().Requests[0]
	pk := &packet.PlayerAuthInput{ItemStackRequest: protocol.Option(inner)}
	out, n := rewriteMultiCraft(pk)
	if n != 1 {
		t.Fatalf("rewrite reported %d conversions, want 1", n)
	}
	auth := out.(*packet.PlayerAuthInput)
	req, ok := auth.ItemStackRequest.Value()
	if !ok {
		t.Fatal("nested request disappeared")
	}
	results, ok := req.Actions[1].(*protocol.CraftResultsDeprecatedStackRequestAction)
	if !ok || results.TimesCrafted != 16 {
		t.Fatalf("nested CraftResults=%T times=%d, want 16", req.Actions[1], results.TimesCrafted)
	}
}

// TestRewriteCountSurvives685Wire is the one that would have caught the original bug:
// it encodes the rewritten request with the protocol-685 writer and decodes it back, so
// a count the old wire cannot carry shows up as a mismatch instead of as a silent
// in-game failure.
//
// 685 layout of the rewritten request, byte for byte:
//
//	01              Requests count        varuint32 1
//	a1 01           RequestID             varint32  -81 (zigzag 161)
//	05              Actions count         varuint32 5
//	0c              action id             uint8     12 = StackRequestActionCraftRecipe
//	e9 05           RecipeNetworkID       varuint32 745
//	                       <- no NumberOfCrafts: that is the whole bug
//	0a              action id             uint8     10 = CraftResultsDeprecated
//	01              ResultItems count     varuint32 1
//	00              item kind             uint8     0 = network id form
//	04              item count            int16     4
//	01 00           item network id       varint32  1
//	10              TimesCrafted          uint8     16   <- where the count now lives
//	...
func TestRewriteCountSurvives685Wire(t *testing.T) {
	codec, err := historicalCodec(685)
	if err != nil {
		t.Fatalf("685 codec: %v", err)
	}
	out, _ := rewriteMultiCraft(liveShiftClickRequest())
	pk := out.(*packet.ItemStackRequest)

	converted := codec.ConvertFromLatest(pk, nil)
	if len(converted) != 1 {
		t.Fatalf("converted count=%d, want 1", len(converted))
	}
	var buf bytes.Buffer
	converted[0].Marshal(codec.NewWriter(&buf, 0))
	raw := buf.Bytes()
	if len(raw) == 0 {
		t.Fatal("685 writer produced no bytes")
	}
	// The count must appear as a TimesCrafted byte inside the CraftResults action,
	// and the request must NOT have grown a NumberOfCrafts byte on CraftRecipe.
	// Round-tripping is the robust check: the decoder reads 685's layout, so a field
	// the old wire does not have can never come back.
	back := codec.Packets(false)[packet.IDItemStackRequest]()
	back.Marshal(codec.NewReader(bytes.NewBuffer(raw), 0, true))
	latest := codec.ConvertToLatest(back, nil)
	if len(latest) != 1 {
		t.Fatalf("decode count=%d, want 1", len(latest))
	}
	decoded := latest[0].(*packet.ItemStackRequest)
	if len(decoded.Requests) != 1 || len(decoded.Requests[0].Actions) != 5 {
		t.Fatalf("decoded shape wrong: %d requests, %d actions",
			len(decoded.Requests), len(decoded.Requests[0].Actions))
	}
	craft, ok := decoded.Requests[0].Actions[0].(*protocol.CraftRecipeStackRequestAction)
	if !ok {
		t.Fatalf("decoded actions[0]=%T, want CraftRecipe", decoded.Requests[0].Actions[0])
	}
	if craft.RecipeNetworkID != 745 {
		t.Fatalf("decoded RecipeNetworkID=%d, want 745", craft.RecipeNetworkID)
	}
	// 685 has no field for it, so the decoder must report the only value the old wire
	// can express. If this ever reads 16, the adapter started writing a field that
	// does not exist in 685 and the host will drop the session.
	if craft.NumberOfCrafts != 1 {
		t.Fatalf("decoded NumberOfCrafts=%d, want 1: 685 cannot carry this field", craft.NumberOfCrafts)
	}
	results, ok := decoded.Requests[0].Actions[1].(*protocol.CraftResultsDeprecatedStackRequestAction)
	if !ok {
		t.Fatalf("decoded actions[1]=%T, want CraftResults", decoded.Requests[0].Actions[1])
	}
	if results.TimesCrafted != 16 {
		t.Fatalf("decoded TimesCrafted=%d, want 16: the count did not survive the 685 wire",
			results.TimesCrafted)
	}
	consume, ok := decoded.Requests[0].Actions[2].(*protocol.ConsumeStackRequestAction)
	if !ok || consume.Count != 16 {
		t.Fatalf("decoded Consume count=%d, want 16", consume.Count)
	}
	t.Logf("685 wire (%d bytes): %s", len(raw), hex.EncodeToString(raw))
}
