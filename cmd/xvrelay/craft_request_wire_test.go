package main

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// These tests pin the protocol-685 ItemStackRequest wire layout against the 1.26.60 one.
//
// ★ WHAT THEY DO AND DO NOT PROVE. They prove the encoder emits the bytes we intend, and
// that a round trip preserves the fields. They do NOT prove the 1.21.0 host accepts them.
// No ItemStackRequest has ever been accepted by this project's 1.21.0 host — see the long
// note in third_party/go-multiversion-sova/protocols/v1_21_0/stack_requests.go. The only
// acceptable proof of acceptance is an ItemStackResponse coming back.
//
// ★ THE PREVIOUS VERSION OF THIS FILE WAS WRONG, and it was wrong in a way that hid a
// broken encoder for hours. It asserted that 1.21.0 writes a fixed int32 RequestID, pins
// NumberOfCrafts to 1, and has a varint FilterCause. All three claims came from reading
// PacketViolationWarning text as a length oracle — an oracle since measured to be noise.
// The 685 encoder now mirrors the upstream v1_21_40 / v1_21_100 / v1_21_130 adapters,
// which agree with each other without exception, and these expectations follow from that
// code rather than from a guess about host behaviour.
//
// ★ THE ONLY REAL DIVERGENCE LEFT, for the three actions covered here, is the action
// HEADER. 1.26.60 goes through protocol.Writer.StackRequestAction, which emits a variant
// index and then the id:
//
//	variant := stackRequestActionVariant(id)   // id-2 above TakeOutContainer, else id
//	w.Varuint32(&variant)
//	w.Uint8(&id)
//
// The variant list omits PlaceInContainer and TakeOutContainer because they are never
// sent, so every id above 8 shifts down by two. 1.21.0 emits the bare id only.
//
// Everything else matches on both sides: Varint32 RequestID, Int32 FilterCause, and
// CraftRecipe / CraftCreative bodies of exactly `Varuint32 id, Uint8 count`.

// craftRequestFixture builds a standalone ItemStackRequest carrying a single CraftRecipe
// action, i.e. exactly what a 1.26.60 client sends when it clicks a recipe in the crafting
// grid. NumberOfCrafts is deliberately 3 so that a codec which silently drops the field
// cannot be confused with one that pins it to 1.
func craftRequestFixture() *packet.ItemStackRequest {
	return &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
		RequestID: 1,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftRecipeStackRequestAction{RecipeNetworkID: 12345, NumberOfCrafts: 3},
		},
	}}}
}

// legacyHex marshals a converted packet with the 685 writer and returns its hex.
func legacyHex(t *testing.T, codec minecraft.Protocol, req *packet.ItemStackRequest) string {
	t.Helper()
	converted := codec.ConvertFromLatest(req, nil)
	if len(converted) != 1 {
		t.Fatalf("converted count=%d, want 1", len(converted))
	}
	var legacy bytes.Buffer
	converted[0].Marshal(codec.NewWriter(&legacy, 0))
	return hex.EncodeToString(legacy.Bytes())
}

// nativeHex marshals the same packet with the 1.26.60 writer.
func nativeHex(t *testing.T, req *packet.ItemStackRequest) string {
	t.Helper()
	var native bytes.Buffer
	req.Marshal(minecraft.DefaultProtocol.NewWriter(&native, 0))
	return hex.EncodeToString(native.Bytes())
}

// TestCraftRecipeRequestWireLayout pins one CraftRecipe action, id 12, recipe 12345, 3 crafts.
//
// 685 layout, byte for byte:
//
//	01        Requests count            varuint32 1
//	02        RequestID                 varint32  1   (zigzag: 1<<1)
//	01        Actions count             varuint32 1
//	0c        action id                 uint8     StackRequestActionCraftRecipe == 12
//	          (no variant index byte)
//	b9 60     RecipeNetworkID           varuint32 12345
//	          (NO NumberOfCrafts byte at 685)
//	00        FilterStrings count       varuint32 0
//	00 00 00 00  FilterCause            int32     0
//
// 1.26.60 adds exactly two bytes: the variant index at offset 3 (10 = 12-2) and
// the NumberOfCrafts byte after the recipe id.
func TestCraftRecipeRequestWireLayout(t *testing.T) {
	codec, err := historicalCodec(685)
	if err != nil {
		t.Fatalf("685 codec: %v", err)
	}
	req := craftRequestFixture()

	got := legacyHex(t, codec, req)
	const want = "0102010cb9600000000000"
	if got != want {
		t.Fatalf("685 layout drifted:\n got %s\nwant %s", got, want)
	}

	native := nativeHex(t, req)
	const wantNative = "0102010a0cb960030000000000"
	if native != wantNative {
		t.Fatalf("1.26.60 layout drifted:\n got %s\nwant %s", native, wantNative)
	}
	// Variant index plus NumberOfCrafts.
	if d := len(native)/2 - len(got)/2; d != 2 {
		t.Fatalf("expected the modern layout to be exactly 2 bytes LONGER, got delta=%d "+
			"(legacy %d bytes, native %d bytes)", d, len(got)/2, len(native)/2)
	}

	// Round trip: the host must still see the recipe the client asked for, at the count
	// the client asked for. A decoder that silently pins NumberOfCrafts would pass every
	// byte-level assertion above and still craft the wrong amount.
	back := codec.Packets(false)[packet.IDItemStackRequest]()
	raw, _ := hex.DecodeString(got)
	back.Marshal(codec.NewReader(bytes.NewBuffer(raw), 0, true))
	latest := codec.ConvertToLatest(back, nil)
	if len(latest) != 1 {
		t.Fatalf("round-trip count=%d, want 1", len(latest))
	}
	got2 := latest[0].(*packet.ItemStackRequest)
	if len(got2.Requests) != 1 {
		t.Fatalf("round-trip requests=%d, want 1", len(got2.Requests))
	}
	r := got2.Requests[0]
	if r.RequestID != 1 {
		t.Errorf("RequestID=%d, want 1", r.RequestID)
	}
	if len(r.Actions) != 1 {
		t.Fatalf("round-trip actions=%d, want 1", len(r.Actions))
	}
	action, ok := r.Actions[0].(*protocol.CraftRecipeStackRequestAction)
	if !ok {
		t.Fatalf("round-trip action type %T, want *CraftRecipeStackRequestAction", r.Actions[0])
	}
	if action.RecipeNetworkID != 12345 {
		t.Errorf("RecipeNetworkID=%d, want 12345", action.RecipeNetworkID)
	}
	// 685 cannot express a craft count, so the field must come back as 1 — not as
	// the 3 the fixture asked for. If this ever reads 3, the encoder has started
	// writing a byte the host does not expect.
	if action.NumberOfCrafts != 1 {
		t.Errorf("NumberOfCrafts=%d, want 1 (685 has no count field)", action.NumberOfCrafts)
	}
}

// TestCraftCreativeRequestWireLayout covers taking an item out of the creative inventory.
// This is the action the real 1.26.60 client sent at 11:40:01.806, 15 ms before BDS logged
// "Player disconnected" with no error line — i.e. a decode exception, not a rejection.
// A registry regression here would break the creative menu while normal crafting worked.
func TestCraftCreativeRequestWireLayout(t *testing.T) {
	codec, err := historicalCodec(685)
	if err != nil {
		t.Fatalf("685 codec: %v", err)
	}
	req := &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
		RequestID: 1,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftCreativeStackRequestAction{CreativeItemNetworkID: 300, NumberOfCrafts: 5},
		},
	}}}

	// 0e = StackRequestActionCraftCreative (14); ac 02 = varuint32 300. No craft
	// count byte: 685 writes the creative item id and nothing else.
	got := legacyHex(t, codec, req)
	const want = "0102010eac020000000000"
	if got != want {
		t.Fatalf("685 layout drifted:\n got %s\nwant %s", got, want)
	}

	// Variant index for id 14 is 12 (0x0c); 1.26.60 also appends NumberOfCrafts.
	native := nativeHex(t, req)
	const wantNative = "0102010c0eac02050000000000"
	if native != wantNative {
		t.Fatalf("1.26.60 layout drifted:\n got %s\nwant %s", native, wantNative)
	}
	if d := len(native)/2 - len(got)/2; d != 2 {
		t.Fatalf("expected a +2-byte delta, got %d (legacy %d bytes, native %d bytes)",
			d, len(got)/2, len(native)/2)
	}

	back := codec.Packets(false)[packet.IDItemStackRequest]()
	raw, _ := hex.DecodeString(got)
	back.Marshal(codec.NewReader(bytes.NewBuffer(raw), 0, true))
	latest := codec.ConvertToLatest(back, nil)
	if len(latest) != 1 {
		t.Fatalf("round-trip count=%d, want 1", len(latest))
	}
	action, ok := latest[0].(*packet.ItemStackRequest).Requests[0].Actions[0].(*protocol.CraftCreativeStackRequestAction)
	if !ok {
		t.Fatalf("round-trip action type %T", latest[0].(*packet.ItemStackRequest).Requests[0].Actions[0])
	}
	if action.CreativeItemNetworkID != 300 {
		t.Errorf("CreativeItemNetworkID=%d, want 300", action.CreativeItemNetworkID)
	}
	if action.NumberOfCrafts != 1 {
		t.Errorf("NumberOfCrafts=%d, want 1 (685 has no count field)", action.NumberOfCrafts)
	}
}

// TestAutoCraftRecipeRequestWireLayout pins one AutoCraftRecipe action, id 13, recipe
// 12345, 3 crafts, no ingredients — what shift-clicking a recipe-book entry sends.
//
// ★ This is the one action whose body differs, and the difference is NOT the one this
// file used to claim. 685 writes recipe id, ONE count byte (which gophertunnel v1.38.0
// calls TimesCrafted) and then the ingredient descriptors:
//
//	685      : b9 60 | 03 | 00                  (id, timesCrafted, ingredients)
//	1.26.60  : b9 60 | 03 | 00                  (id, NumberOfCrafts, ingredients)
//
// The two are byte-identical in shape and differ only in the field's NAME — the current
// struct has no TimesCrafted, so NumberOfCrafts occupies that slot. What 685 does NOT
// have is a separate NumberOfCrafts alongside it, which is what the newer siblings write
// and what an earlier version of this test wrongly asserted.
func TestAutoCraftRecipeRequestWireLayout(t *testing.T) {
	codec, err := historicalCodec(685)
	if err != nil {
		t.Fatalf("685 codec: %v", err)
	}
	req := &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
		RequestID: 1,
		Actions: []protocol.StackRequestAction{
			&protocol.AutoCraftRecipeStackRequestAction{RecipeNetworkID: 12345, NumberOfCrafts: 3},
		},
	}}}

	// 0d = StackRequestActionCraftRecipeAuto (13); b9 60 = 12345; 03 = times crafted;
	// 00 = ingredient count; 00 = FilterStrings; 00000000 = cause.
	got := legacyHex(t, codec, req)
	const want = "0102010db96003000000000000"
	if got != want {
		t.Fatalf("685 layout drifted:\n got %s\nwant %s", got, want)
	}

	// Variant index for id 13 is 11 (0x0b); the body itself is unchanged.
	native := nativeHex(t, req)
	const wantNative = "0102010b0db96003000000000000"
	if native != wantNative {
		t.Fatalf("1.26.60 layout drifted:\n got %s\nwant %s", native, wantNative)
	}
	// Only the header differs, so the delta is exactly the variant byte.
	if d := len(native)/2 - len(got)/2; d != 1 {
		t.Fatalf("expected a +1-byte delta, got %d (legacy %d bytes, native %d bytes)",
			d, len(got)/2, len(native)/2)
	}

	back := codec.Packets(false)[packet.IDItemStackRequest]()
	raw, _ := hex.DecodeString(got)
	back.Marshal(codec.NewReader(bytes.NewBuffer(raw), 0, true))
	latest := codec.ConvertToLatest(back, nil)
	if len(latest) != 1 {
		t.Fatalf("round-trip count=%d, want 1", len(latest))
	}
	action, ok := latest[0].(*packet.ItemStackRequest).Requests[0].Actions[0].(*protocol.AutoCraftRecipeStackRequestAction)
	if !ok {
		t.Fatalf("round-trip action type %T", latest[0].(*packet.ItemStackRequest).Requests[0].Actions[0])
	}
	if action.RecipeNetworkID != 12345 {
		t.Errorf("RecipeNetworkID=%d, want 12345", action.RecipeNetworkID)
	}
	if action.NumberOfCrafts != 3 {
		t.Errorf("NumberOfCrafts=%d, want 3", action.NumberOfCrafts)
	}
}
