package v1_21_0

import (
	"fmt"
	"os"
	"strconv"

	"github.com/shawtymarco/go-multiversion/internal/packetio"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

type placeInContainerAction struct {
	Count               byte
	Source, Destination protocol.StackRequestSlotInfo
}

func (a *placeInContainerAction) Marshal(io protocol.IO) {
	legacy := asWireIO(io)
	legacy.Uint8(&a.Count)
	marshalStackRequestSlotInfo(legacy, &a.Source)
	marshalStackRequestSlotInfo(legacy, &a.Destination)
}

type takeOutContainerAction placeInContainerAction

func (a *takeOutContainerAction) Marshal(io protocol.IO) {
	(*placeInContainerAction)(a).Marshal(io)
}

// craftPadBytes writes XV685_CRAFT_PAD bytes after a craft action body, the first of them
// carrying the real craft count.
//
// ★ THIS IS A MEASUREMENT KNOB, NOT A FIX. Measured 2026-12-02 with a 1.21.0 host:
//
//	CraftCreative, body = Varuint32 (1 byte)        → status=7, SESSION ALIVE
//	CraftCreative, body + 4 empty filter strings    → session KILLED
//	CraftRecipe,   body = Varuint32 (1 byte)        → session KILLED
//
// The first two lines prove the host validates the PlayerAuthInput length EXACTLY: the
// 1-byte craft body parses (a semantic rejection, 7), and four surplus bytes are fatal.
// The third line therefore says the CraftRecipe body is the WRONG LENGTH — one byte short
// is the only candidate, because CraftCreative's body is correct at one byte and the two
// actions differ by exactly the trailing count byte that 686+ writes.
//
// The previous "685 has no NumberOfCrafts" conclusion was reached with the oracle "no
// PacketViolationWarning arrived", which this same file documents as a false negative
// (BDS drops the player silently). Set XV685_CRAFT_PAD=1 to test the 686 layout.
func craftPadBytes(io *wireIO, count uint8) {
	if craftPad <= 0 || io.reading {
		return
	}
	io.Uint8(&count)
	var zero uint8
	for i := 1; i < craftPad; i++ {
		io.Uint8(&zero)
	}
}

// craftPad is XV685_CRAFT_PAD, resolved once.
var craftPad = func() int {
	v, _ := strconv.Atoi(os.Getenv("XV685_CRAFT_PAD"))
	if v < 0 {
		v = 0
	}
	if v > 8 {
		v = 8
	}
	return v
}()

// marshalItemStackRequest writes one request in the protocol-685 layout.
//
// ★ THIS FILE NOW MIRRORS THE UPSTREAM 1.21.x ADAPTERS EXACTLY.
//
// Three fields here had been changed locally, each justified by a measurement
// that is now known to be invalid. Reverted 2026-11-26.
//
// WHY THE OLD MEASUREMENTS WERE WRONG. The oracle used was "did a
// PacketViolationWarning arrive?". That oracle is a FALSE NEGATIVE: BDS 1.21.0
// answers a request it cannot decode by DROPPING THE PLAYER with no warning at
// all. A dead socket therefore looked "accepted". Measured 2026-11-26 with a
// correct oracle — the host's own "Player disconnected" line, the socket's
// survival, and the presence of an ItemStackResponse:
//
//   - The violation text is NOISE, not a length oracle. Sweeping one fixed
//     request shape over 13/14/15/16 bytes gives incomplete, incomplete, NO
//     violation, incomplete — non-monotonic, which no single parser can do.
//     Never read that message as a statement about the last field.
//   - An EMPTY request list (`Requests` count 0, payload `00`) is decoded and
//     the session survives ⇒ the outer envelope is a varuint32 count and the
//     packet id (147) is right.
//   - Every non-empty request tried — 1..4 byte action bodies, varint/varint,
//     varint/int32, int32/varint and int32/int32 RequestID/FilterCause pairs —
//     drops the player within ~50 ms and yields NO ItemStackResponse.
//   - The ONE clean signal: an int32 RequestID ALWAYS produces
//     "Invalid TextProcessingEventOrigin" (4/4 runs), while a varint RequestID
//     NEVER does. A fixed-width id misaligns the parser onto a byte that is not
//     a valid TextProcessingEventOrigin; the zigzag varint does not.
//
// ★ THE NEAREST-SIBLING RULE FAILS ON THIS FILE, and that is the whole story.
// v1_21_20 (712), v1_21_40, v1_21_100 and v1_21_130 all write a Uint8
// NumberOfCrafts inside every craft action, so "copy the nearest sibling" looks
// obviously right. It is wrong for exactly one version: 685.
//
// The authoritative source is gophertunnel v1.38.0, whose CurrentProtocol is
// 685 — the release that targeted 1.21.0 itself. There, the three actions are:
//
//	CraftRecipe       Varuint32 RecipeNetworkID
//	CraftCreative     Varuint32 CreativeItemNetworkID
//	AutoCraftRecipe   Varuint32 RecipeNetworkID, Uint8 TimesCrafted, Ingredients
//
// i.e. no NumberOfCrafts anywhere. v1.39.0 (686) added it, and every later
// version kept it. One byte too many per craft action is enough to make the
// host fail to decode the packet and drop the player, which is precisely what
// was observed: every craft attempt, creative or recipe-book, ended the session.
//
// The same release also confirms the rest of this file: Varint32 RequestID,
// Int32 FilterCause, a bare Uint8 action id (no variant index), and
// StackRequestSlotInfo as a plain ContainerID byte. Packet id 147 is confirmed
// there too, so the id was never in question.
//
// ★ ONE FIELD IS DELIBERATELY NOT ALIGNED WITH THE NEWER SIBLINGS: the
// container reference in marshalStackRequestSlotInfo. See the note there.
//
// ★ RequestID IS A VARINT. This was written as a fixed Int32 for one release cycle,
// on the strength of a "BinaryStream read() incomplete" warning that looked like a
// length shortfall. That reading was wrong, and the arithmetic behind it was
// self-contradictory: it held the total payload at 71 bytes while varying the width of
// a field that sits INSIDE that payload, so a longer request makes a longer packet.
// After the request there are always exactly 8 bytes left (AnalogueMoveVector),
// whatever the width, so the tail can never be "7 bytes short".
//
// Three independent measurements say Varint32:
//
//  1. Every other adapter in this tree writes Varint32 — v1_16_100, v1_18_0,
//     v1_20_0, v1_20_60, v1_21_20, v1_21_30, v1_21_50, v1_21_80, v1_21_100,
//     v1_21_120. 685 was the only Int32 in the tree, and the only version where
//     crafting failed at all.
//  2. gophertunnel v1.38.0 — the release whose CurrentProtocol IS 685 — writes
//     Varint32 (minecraft/protocol/item_stack.go:39).
//  3. The host echoes the ID it read. With Int32 written for RequestID 1, the
//     response came back as req=-1, and zigzag(0x01) == -1: the host consumed only
//     the low byte of the little-endian Int32 and zigzag-decoded it. A width
//     difference alone could not produce that echo.
//
// The old warning was a real measurement of a DIFFERENT bug — a duplicate
// PlayerAuthInput tick, which makes the host kill the session in a way that is
// indistinguishable from a rejected request. The tick is written once per
// inputPacket() call under the session lock, so a duplicate can only come from
// a caller that sends a PAI outside inputLoop.
//
// ★ MEASURED LATER THE SAME DAY — THREE NEW FACTS, EACH REPRODUCIBLE.
//
//  1. THE NESTED FIELD IS BARE — THERE IS NO PRESENCE BYTE. A 1-byte presence
//     probe was tried on 2026-11-26 and REVERTED after checking the host's own
//     library: gophertunnel v1.38.0 (CurrentProtocol == 685) writes
//     `protocol.Single(io, &pk.ItemStackRequest)` at
//     minecraft/protocol/packet/player_auth_input.go:162, and protocol.Single
//     (minecraft/protocol/io.go:187) is literally `x.Marshal(r)`. It is 2225 that
//     uses protocol.OptionalFunc. The probe did silence the host's
//     PacketViolationWarning, which is exactly why a length symptom must not be
//     read as a field-layout fix: TestNestedRequestSurvivesConversion caught it.
//     This function writes the body only; marshalPlayerAuthInput frames it.
//
//  2. THE HOST VALIDATES THE PAI LENGTH EXACTLY, IN BOTH DIRECTIONS. A
//     request-bearing PAI is accepted only at its exact length; one byte short or
//     one byte long and the player is dropped. Measured by padding the same
//     payload to 79..86 bytes one byte at a time and recording survival: for a
//     single-Take request ONLY 80 survived, 3 runs out of 3. Do not treat
//     "the session survived" as "the request was accepted" — see (3).
//
//  3. AN INVALID REQUEST IS SILENTLY IGNORED, NOT ANSWERED. A fully-parsed Take
//     that names an empty inventory slot produces NO ItemStackResponse and does
//     NOT drop the player. So "no response" cannot distinguish "parsed and
//     rejected" from "never parsed", and only a semantically VALID action is a
//     usable oracle.
//
// STILL OPEN: a CraftCreative request needs ~6 more bytes than this function
// writes, and the shortfall could not be closed by padding: sweeping 74..86
// bytes left only 80 alive, with no ItemStackResponse. Note that crafting was
// NOT actually blocked on this. The user-visible symptoms ("recipe book has no
// recipes", "the output slot shows a crafting table") were an H->C ITEM-ID bug
// in mapCraftingData, fixed separately — the client never got far enough to
// send a request. Re-measure this path with a real client before spending more
// time on it.
func marshalItemStackRequest(io *wireIO, request *protocol.ItemStackRequest) {
	io.Varint32(&request.RequestID)
	protocol.FuncSlice(io.directional(), &request.Actions, func(action *protocol.StackRequestAction) {
		marshalStackRequestAction(io, action)
	})
	protocol.FuncSlice(io.directional(), &request.FilterStrings, io.String)
	io.Int32(&request.FilterCause)
}

func marshalStackRequestAction(io *wireIO, value *protocol.StackRequestAction) {
	var actionID uint8
	if io.reading {
		io.Uint8(&actionID)
		if !newStackRequestAction(actionID, value) {
			io.UnknownEnumOption(actionID, "stack request action type")
			return
		}
	} else {
		if !stackRequestActionID(*value, &actionID) {
			io.UnknownEnumOption(fmt.Sprintf("%T", *value), "stack request action type")
			return
		}
		io.Uint8(&actionID)
	}
	marshalStackRequestActionBody(io, *value)
}

func newStackRequestAction(id uint8, value *protocol.StackRequestAction) bool {
	switch id {
	case protocol.StackRequestActionTake:
		*value = &protocol.TakeStackRequestAction{}
	case protocol.StackRequestActionPlace:
		*value = &protocol.PlaceStackRequestAction{}
	case protocol.StackRequestActionSwap:
		*value = &protocol.SwapStackRequestAction{}
	case protocol.StackRequestActionDrop:
		*value = &protocol.DropStackRequestAction{}
	case protocol.StackRequestActionDestroy:
		*value = &protocol.DestroyStackRequestAction{}
	case protocol.StackRequestActionConsume:
		*value = &protocol.ConsumeStackRequestAction{}
	case protocol.StackRequestActionCreate:
		*value = &protocol.CreateStackRequestAction{}
	case protocol.StackRequestActionPlaceInContainer:
		*value = &placeInContainerAction{}
	case protocol.StackRequestActionTakeOutContainer:
		*value = &takeOutContainerAction{}
	case protocol.StackRequestActionLabTableCombine:
		*value = &protocol.LabTableCombineStackRequestAction{}
	case protocol.StackRequestActionBeaconPayment:
		*value = &protocol.BeaconPaymentStackRequestAction{}
	case protocol.StackRequestActionMineBlock:
		*value = &protocol.MineBlockStackRequestAction{}
	case protocol.StackRequestActionCraftRecipe:
		*value = &protocol.CraftRecipeStackRequestAction{}
	case protocol.StackRequestActionCraftRecipeAuto:
		*value = &protocol.AutoCraftRecipeStackRequestAction{}
	case protocol.StackRequestActionCraftCreative:
		*value = &protocol.CraftCreativeStackRequestAction{}
	case protocol.StackRequestActionCraftRecipeOptional:
		*value = &protocol.CraftRecipeOptionalStackRequestAction{}
	case protocol.StackRequestActionCraftGrindstone:
		*value = &protocol.CraftGrindstoneRecipeStackRequestAction{}
	case protocol.StackRequestActionCraftLoom:
		*value = &protocol.CraftLoomRecipeStackRequestAction{}
	case packetio.StackRequestActionCraftNonImplemented2193:
		*value = &protocol.CraftNonImplementedStackRequestAction{}
	case packetio.StackRequestActionCraftResults2193:
		*value = &protocol.CraftResultsDeprecatedStackRequestAction{}
	default:
		return false
	}
	return true
}

func stackRequestActionID(value protocol.StackRequestAction, id *uint8) bool {
	switch value.(type) {
	case *protocol.TakeStackRequestAction:
		*id = protocol.StackRequestActionTake
	case *protocol.PlaceStackRequestAction:
		*id = protocol.StackRequestActionPlace
	case *protocol.SwapStackRequestAction:
		*id = protocol.StackRequestActionSwap
	case *protocol.DropStackRequestAction:
		*id = protocol.StackRequestActionDrop
	case *protocol.DestroyStackRequestAction:
		*id = protocol.StackRequestActionDestroy
	case *protocol.ConsumeStackRequestAction:
		*id = protocol.StackRequestActionConsume
	case *protocol.CreateStackRequestAction:
		*id = protocol.StackRequestActionCreate
	case *placeInContainerAction:
		*id = protocol.StackRequestActionPlaceInContainer
	case *takeOutContainerAction:
		*id = protocol.StackRequestActionTakeOutContainer
	case *protocol.LabTableCombineStackRequestAction:
		*id = protocol.StackRequestActionLabTableCombine
	case *protocol.BeaconPaymentStackRequestAction:
		*id = protocol.StackRequestActionBeaconPayment
	case *protocol.MineBlockStackRequestAction:
		*id = protocol.StackRequestActionMineBlock
	case *protocol.CraftRecipeStackRequestAction:
		*id = protocol.StackRequestActionCraftRecipe
	case *protocol.AutoCraftRecipeStackRequestAction:
		*id = protocol.StackRequestActionCraftRecipeAuto
	case *protocol.CraftCreativeStackRequestAction:
		*id = protocol.StackRequestActionCraftCreative
	case *protocol.CraftRecipeOptionalStackRequestAction:
		*id = protocol.StackRequestActionCraftRecipeOptional
	case *protocol.CraftGrindstoneRecipeStackRequestAction:
		*id = protocol.StackRequestActionCraftGrindstone
	case *protocol.CraftLoomRecipeStackRequestAction:
		*id = protocol.StackRequestActionCraftLoom
	case *protocol.CraftNonImplementedStackRequestAction:
		*id = packetio.StackRequestActionCraftNonImplemented2193
	case *protocol.CraftResultsDeprecatedStackRequestAction:
		*id = packetio.StackRequestActionCraftResults2193
	default:
		return false
	}
	return true
}

func marshalStackRequestActionBody(io *wireIO, value protocol.StackRequestAction) {
	switch action := value.(type) {
	case *protocol.TakeStackRequestAction:
		io.Uint8(&action.Count)
		marshalStackRequestSlotInfo(io, &action.Source)
		marshalStackRequestSlotInfo(io, &action.Destination)
	case *protocol.PlaceStackRequestAction:
		io.Uint8(&action.Count)
		marshalStackRequestSlotInfo(io, &action.Source)
		marshalStackRequestSlotInfo(io, &action.Destination)
	case *protocol.SwapStackRequestAction:
		marshalStackRequestSlotInfo(io, &action.Source)
		marshalStackRequestSlotInfo(io, &action.Destination)
	case *protocol.DropStackRequestAction:
		io.Uint8(&action.Count)
		marshalStackRequestSlotInfo(io, &action.Source)
		io.Bool(&action.Randomly)
	case *protocol.DestroyStackRequestAction:
		io.Uint8(&action.Count)
		marshalStackRequestSlotInfo(io, &action.Source)
	case *protocol.ConsumeStackRequestAction:
		io.Uint8(&action.Count)
		marshalStackRequestSlotInfo(io, &action.Source)
	case *protocol.CreateStackRequestAction:
		io.Uint8(&action.ResultsSlot)
	case *placeInContainerAction:
		action.Marshal(io.directional())
	case *takeOutContainerAction:
		action.Marshal(io.directional())
	case *protocol.LabTableCombineStackRequestAction, *protocol.CraftNonImplementedStackRequestAction:
	case *protocol.BeaconPaymentStackRequestAction:
		io.Varint32(&action.PrimaryEffect)
		io.Varint32(&action.SecondaryEffect)
	case *protocol.MineBlockStackRequestAction:
		io.Varint32(&action.HotbarSlot)
		io.Varint32(&action.PredictedDurability)
		io.Varint32(&action.StackNetworkID)
	case *protocol.CraftRecipeStackRequestAction:
		// ★ NO NumberOfCrafts byte at 685. Authoritative source: gophertunnel
		// v1.38.0, whose CurrentProtocol is 685 (1.21.0) — its
		// CraftRecipeStackRequestAction.Marshal writes the recipe id and stops.
		// The field was introduced AFTER 685: v1.39.0 (686) onward, and hence
		// v1_21_20 (712) and every newer sibling in this module, all write it.
		// That is why copying the nearest sibling here is wrong even though it
		// is right for every other version.
		io.Varuint32(&action.RecipeNetworkID)
		if io.reading {
			// The current struct always has the field; 685 has no way to
			// express any value but "once".
			action.NumberOfCrafts = 1
		} else {
			n := action.NumberOfCrafts
			if n == 0 {
				n = 1
			}
			craftPadBytes(io, n)
			action.NumberOfCrafts = n
		}
	case *protocol.AutoCraftRecipeStackRequestAction:
		// 685 writes recipe id, ONE count byte (named TimesCrafted there), then
		// the ingredient descriptors. Still no NumberOfCrafts: v1.38.0's
		// AutoCraftRecipeStackRequestAction.Marshal is exactly these three
		// fields, in this order. The current struct has no TimesCrafted field,
		// so NumberOfCrafts occupies that slot — same meaning, how many times.
		//
		// ★ Authoritative reference: gophertunnel v1.38.0, whose CurrentProtocol is
		// exactly 685, writes Varuint32 count via FuncSlice. A prior binary
		// disassembly was read as "getByte for the ingredient count", but that
		// reading cannot be reconciled with v1.38.0 and the two encodings are
		// byte-identical for any realistic recipe (0..127 ingredients), so keep
		// the reference implementation's form.
		io.Varuint32(&action.RecipeNetworkID)
		io.Uint8(&action.NumberOfCrafts)
		protocol.FuncSlice(io.directional(), &action.Ingredients, io.ItemDescriptorCount)
	case *protocol.CraftCreativeStackRequestAction:
		// Same story as CraftRecipe: v1.38.0 writes the creative item id alone.
		//
		// MEASURED 2026-11-26: an extra NumberOfCrafts byte was tried here
		// (XV685_CRAFT_TRAILING_BYTE) and REVERTED — the host dropped the
		// session at 74 bytes exactly as it did at 73, so the shortfall was not
		// a missing field. v1.38.0 is unambiguous; keep the documented layout.
		io.Varuint32(&action.CreativeItemNetworkID)
		if io.reading {
			action.NumberOfCrafts = 1
		}
	case *protocol.CraftRecipeOptionalStackRequestAction:
		io.Varuint32(&action.RecipeNetworkID)
		io.Int32(&action.FilterStringIndex)
	case *protocol.CraftGrindstoneRecipeStackRequestAction:
		io.Varuint32(&action.RecipeNetworkID)
		io.Uint8(&action.NumberOfCrafts)
		io.Varint32(&action.Cost)
	case *protocol.CraftLoomRecipeStackRequestAction:
		io.String(&action.Pattern)
		io.Uint8(&action.TimesCrafted)
	case *protocol.CraftResultsDeprecatedStackRequestAction:
		// ★ A 685 result item is a FULL ItemStack, not a modern StackRequestItem.
		//
		// This used to call `io.StackRequestItem`, the interface method on the 2225
		// Reader/Writer, whose layout is
		//   variant Varuint32 + legacyVariant Uint8 + [String + Varint32 metadata]
		//   + Int16 count + Varuint32 blockRuntimeID + user data
		// while 685 writes
		//   Varint32 networkID + Uint16 count + Varuint32 metadata
		//   + Varint32 blockRuntimeID + user data
		// The two disagree on almost every field, and the host enforces the exact
		// PlayerAuthInput length: measured 2026-12-02, a 4-action craft carrying one
		// result item killed the session with `BinaryStream read() incomplete` on
		// packet 144, while CraftRecipe alone was answered status 7 and the session
		// survived. marshalStackRequestItem already writes the 685 form.
		protocol.FuncSlice(io.directional(), &action.ResultItems, func(item *protocol.StackRequestItem) {
			marshalStackRequestItem(io, item)
		})
		io.Uint8(&action.TimesCrafted)
	default:
		io.UnknownEnumOption(fmt.Sprintf("%T", value), "stack request action type")
	}
}

// marshalStackRequestSlotInfo writes a slot reference in the protocol-685 layout.
//
// ★ This is the ONE field where copying the upstream 1.21.x adapters would be wrong,
// and the sibling adapters themselves are what prove it. The container reference grew a
// payload and then shrank again across the 1.21 line:
//
//	685 (1.21.0)    io.Uint8(&value.Container.ContainerID)                       1 byte
//	712 (1.21.20)   marshalFullContainerName712: ContainerID + Uint32, always    5 bytes
//	729 (1.21.30)+  protocol.Single(&value.Container): ContainerID + Optional    2 bytes
//
// FullContainerName.Marshal in the 2225 fork writes ContainerID and then
// OptionalFunc(&DynamicContainerID), i.e. TWO bytes even when the dynamic id is unset.
// Dynamic container ids did not exist until 1.21.20, so at 685 there is no flag byte to
// write and the 2-byte form would push every following field one byte late — slot,
// stack network ID, the next action, the filter strings and the cause. That is precisely
// the class of misalignment that makes a host drop a request it cannot decode.
//
// v1_21_30 through v1_21_130 all use protocol.Single and are correct for THEIR versions;
// v1_21_20 needed its own helper for the same reason. Do not "align" this with the newer
// adapters.
func marshalStackRequestSlotInfo(io *wireIO, value *protocol.StackRequestSlotInfo) {
	io.Uint8(&value.Container.ContainerID)
	io.Uint8(&value.Slot)
	io.Varint32(&value.StackNetworkID)
}

// marshalItemStackRequestPacket marshals the STANDALONE ItemStackRequest packet (C->H).
//
// ★ The one divergence that actually matters here is the action TYPE. 1.26.60 encodes it
// through protocol.Writer.StackRequestAction:
//
//	variant := stackRequestActionVariant(id)   // id-2 above TakeOutContainer, else id
//	w.Varuint32(&variant)
//	w.Uint8(&id)
//
// The variant list omits PlaceInContainer and TakeOutContainer because they are never
// sent, so every id above 8 shifts down by two. 1.21.0 emits the bare id only — see
// marshalStackRequestAction below, which reads and writes a single Uint8.
//
// Everything else about the three actions that matter for crafting matches on
// both sides: Varint32 RequestID, Int32 FilterCause, a bare Uint8 action id at
// 685, and — for CraftRecipe and CraftCreative — a body of just
// `Varuint32 id`. AutoCraftRecipe is the one with a real body difference: 685
// writes recipe id, one count byte (TimesCrafted) and the ingredient
// descriptors, while 1.26.60 writes recipe id, NumberOfCrafts and the
// descriptors. All three are pinned byte for byte by
// cmd/xvrelay/craft_request_wire_test.go.
//
// With this packet ID absent from packetMarshals, translated_packet.go falls back to
// WrapWirePacket and encodes the 1.26.60 layout verbatim. The host then reads the variant
// index (10 for CraftRecipe) as the action id, dispatches the action to BeaconPayment, and
// consumes the rest of the request as that action's body: crafting is silently ignored.
//
// The nested copy inside PlayerAuthInput already used marshalItemStackRequest (see
// packets_complex.go), so before this registration the same action had two different wire
// layouts depending on which packet carried it.
func marshalItemStackRequestPacket(io *wireIO, raw packet.Packet) {
	// A bare type assertion here used to panic the whole process: any packet
	// carrying ID 147 that is not a *packet.ItemStackRequest — most importantly
	// a *packet.Unknown produced by WrapWirePacket — reaches this function
	// through packetMarshals[147]. Forwarding such a payload verbatim is the
	// only sane behaviour; the alternative is a crash on traffic we do not
	// understand.
	pk, ok := raw.(*packet.ItemStackRequest)
	if !ok {
		forwardRaw(io, raw)
		return
	}
	protocol.FuncIOSlice(io.directional(), &pk.Requests, func(raw protocol.IO, request *protocol.ItemStackRequest) {
		marshalItemStackRequest(asWireIO(raw), request)
	})
}

func marshalItemStackResponsePacket(io *wireIO, raw packet.Packet) {
	pk, ok := raw.(*packet.ItemStackResponse)
	if !ok {
		forwardRaw(io, raw)
		return
	}
	protocol.FuncIOSlice(io.directional(), &pk.Responses, func(io protocol.IO, response *protocol.ItemStackResponse) {
		marshalItemStackResponse(asWireIO(io), response)
	})
}

// forwardRaw writes an unknown packet's payload through untouched. Only
// *packet.Unknown is expected; anything else is a programming error and is
// reported as an unknown enum option rather than silently dropped.
func forwardRaw(io *wireIO, raw packet.Packet) {
	unknown, ok := raw.(*packet.Unknown)
	if !ok {
		io.UnknownEnumOption(fmt.Sprintf("%T", raw), "item stack packet")
		return
	}
	io.Bytes(&unknown.Payload)
}

func marshalItemStackResponse(io *wireIO, response *protocol.ItemStackResponse) {
	io.Uint8(&response.Status)
	io.Varint32(&response.RequestID)
	if response.Status == protocol.ItemStackResponseStatusOK {
		protocol.FuncIOSlice(io.directional(), &response.ContainerInfo, func(io protocol.IO, info *protocol.StackResponseContainerInfo) {
			io.Uint8(&info.Container.ContainerID)
			protocol.FuncIOSlice(io, &info.SlotInfo, func(io protocol.IO, slot *protocol.StackResponseSlotInfo) {
				legacy := asWireIO(io)
				legacy.Uint8(&slot.Slot)
				legacy.Uint8(&slot.HotbarSlot)
				legacy.Uint8(&slot.Count)
				legacy.Varint32(&slot.StackNetworkID)
				if slot.Slot != slot.HotbarSlot {
					legacy.InvalidValue(slot.HotbarSlot, "hotbar slot", "must equal the normal slot")
				}
				legacy.String(&slot.CustomName)
				if legacy.reading {
					slot.FilteredCustomName = protocol.Optional[string]{}
				}
				legacy.Varint32(&slot.DurabilityCorrection)
			})
		})
	} else if io.reading {
		response.ContainerInfo = nil
	}
}
