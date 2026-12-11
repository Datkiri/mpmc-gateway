package main

// Offline tests for the generic interaction builders. They deliberately parse
// the exact JSON shapes a script would send, so a field-name change fails here
// instead of only at runtime against a live host.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func parseCommand(t *testing.T, line string) command {
	t.Helper()
	var c command
	if err := json.Unmarshal([]byte(line), &c); err != nil {
		t.Fatalf("parse %s: %v", line, err)
	}
	return c
}

func TestPlayerActionShape(t *testing.T) {
	s := newSession(config{})
	// The numeric id comes from the vendored protocol table, not from a
	// hardcoded literal: ContinueDestroyBlock is 27 in this gophertunnel fork.
	c := parseCommand(t, `{"cmd":"playeraction","action":27,"bx":10,"by":64,"bz":-3,"rx":10,"ry":65,"rz":-3,"face":1}`)

	act, err := s.buildPlayerAction(c)
	if err != nil {
		t.Fatalf("buildPlayerAction: %v", err)
	}
	if act.EntityRuntimeID != s.gd.EntityRuntimeID || act.ActionType != protocol.PlayerActionContinueDestroyBlock {
		t.Fatalf("built action = %+v", act)
	}
	if act.BlockPosition != (protocol.BlockPos{10, 64, -3}) || act.ResultPosition != (protocol.BlockPos{10, 65, -3}) || act.BlockFace != 1 {
		t.Fatalf("built positions = %v / %v face=%d", act.BlockPosition, act.ResultPosition, act.BlockFace)
	}

	// PlayerAction MUST be a standalone packet. Folding it into
	// PlayerAuthInput.BlockActions makes a 1.26.60 host reject the AuthInput
	// with "unsupported player block action type" (measured 2026-12-03 reverse).
	// A Jump (8) or DropItem (4) is not a PlayerBlockAction at all.
	if s.pendingPlayerAction != nil {
		t.Fatal("playeraction must not be queued as a BlockActions carrier")
	}
	pk := s.inputPacket()
	if pk.InputData.Load(packet.InputFlagPerformBlockActions) {
		t.Fatal("PerformBlockActions must not be set by playeraction")
	}
	if _, ok := pk.BlockActions.Value(); ok {
		t.Fatal("BlockActions must stay empty for playeraction")
	}

	// ResultPosition defaults to BlockPosition when rx/ry/rz are omitted.
	c = parseCommand(t, `{"cmd":"playeraction","action":0,"bx":1,"by":2,"bz":3}`)
	act, err = s.buildPlayerAction(c)
	if err != nil {
		t.Fatalf("buildPlayerAction (defaults): %v", err)
	}
	if act.ResultPosition != act.BlockPosition {
		t.Fatal("ResultPosition did not default to BlockPosition")
	}
}

func TestUseItemAttackShape(t *testing.T) {
	s := newSession(config{})
	s.joined = true
	s.gd.Items = []protocol.ItemEntry{{Name: "minecraft:stone", RuntimeID: 5}}
	s.craft.slots[3] = slotItem{StackNetworkID: 445}
	c := parseCommand(t, `{"cmd":"useitem","action_type":3,"bx":10,"by":64,"bz":-3,"face":4,"entity":42,"hotbar":3,"held_item":"stone","block_runtime_id":7}`)

	data, err := s.buildUseItem(c)
	if err != nil {
		t.Fatalf("buildUseItem: %v", err)
	}
	if data.ActionType != protocol.UseItemActionUseAsAttack {
		t.Fatalf("ActionType=%d, want UseAsAttack=%d", data.ActionType, protocol.UseItemActionUseAsAttack)
	}
	if data.BlockPosition != (protocol.BlockPos{10, 64, -3}) || data.BlockFace != 4 || data.BlockRuntimeID != 7 || data.HotBarSlot != 3 {
		t.Fatalf("use item shape = %+v", data)
	}
	if data.HeldItem.Stack.ItemType.NetworkID != 5 || data.HeldItem.Stack.Count != 1 || data.HeldItem.StackNetworkID != 445 {
		t.Fatalf("HeldItem = %+v, want stone nid=5 count=1 stackNet=445", data.HeldItem)
	}
	// Verified limitation: the target entity is not representable on this
	// packet; `entity` must not be mistaken for a wire field.
	if _, ok := reflect.TypeOf(*data).FieldByName("TargetEntityRuntimeID"); ok {
		t.Fatal("UseItemTransactionData unexpectedly has a target-entity field; document it")
	}

	// The exec path queues it on the input tick with the item-interaction flag.
	if res := s.exec(c); !res.OK {
		t.Fatalf("useitem: %s", res.Error)
	}
	if s.pendingItemInteraction == nil {
		t.Fatal("useitem did not queue pendingItemInteraction")
	}
	pk := s.inputPacket()
	if !pk.InputData.Load(packet.InputFlagPerformItemInteraction) {
		t.Fatal("input tick does not carry the item-interaction flag")
	}
	carried, ok := pk.ItemInteractionData.Value()
	if !ok || carried.ActionType != data.ActionType || carried.HotBarSlot != data.HotBarSlot {
		t.Fatalf("carried item interaction = %+v (present=%t)", carried, ok)
	}
}

func TestSlotRequestShape(t *testing.T) {
	s := newSession(config{})
	s.joined = true
	c := parseCommand(t, `{"cmd":"slot","window":13,"src":29,"dst":13,"srcslot":13,"dstslot":0,"count":4,"net":445}`)

	pk, id, err := s.buildSlotRequest(c)
	if err != nil {
		t.Fatalf("buildSlotRequest: %v", err)
	}
	if id >= 0 || len(pk.Requests) != 1 || pk.Requests[0].RequestID != id || len(pk.Requests[0].Actions) != 1 {
		t.Fatalf("request = %+v id=%d", pk, id)
	}
	take, ok := pk.Requests[0].Actions[0].(*protocol.TakeStackRequestAction)
	if !ok {
		t.Fatalf("action = %T, want Take", pk.Requests[0].Actions[0])
	}
	if take.Count != 4 || take.Source.Container.ContainerID != 29 || take.Source.Slot != 13 || take.Source.StackNetworkID != 445 {
		t.Fatalf("take source = %+v count=%d", take.Source, take.Count)
	}
	if take.Destination.Container.ContainerID != 13 || take.Destination.Slot != 0 {
		t.Fatalf("take destination = %+v", take.Destination)
	}

	// The host-echoed stack net and the Place direction both work, so furnace
	// input/fuel/output and chest/trade slots are all reachable.
	s.craft.nets[uint16(protocol.ContainerInventory)<<8|13] = 777
	c = parseCommand(t, `{"cmd":"slot","window":29,"srcslot":13,"dstslot":2,"count":1,"op":"place"}`)
	pk, _, err = s.buildSlotRequest(c)
	if err != nil {
		t.Fatalf("buildSlotRequest (place): %v", err)
	}
	place, ok := pk.Requests[0].Actions[0].(*protocol.PlaceStackRequestAction)
	if !ok {
		t.Fatalf("action = %T, want Place", pk.Requests[0].Actions[0])
	}
	if place.Source.Container.ContainerID != protocol.ContainerInventory || place.Source.StackNetworkID != 777 {
		t.Fatalf("place source = %+v, want inventory net=777", place.Source)
	}
	if place.Destination.Container.ContainerID != protocol.ContainerInventory || place.Destination.Slot != 2 {
		t.Fatalf("place destination = %+v", place.Destination)
	}
}

func TestInteractShape(t *testing.T) {
	// Named constants from the vendored packet table: MouseOverEntity=4,
	// OpenInventory=6 (not the older 2/4 values).
	c := parseCommand(t, `{"cmd":"entity","entity":42,"action":4}`)
	pk, err := newSession(config{}).buildInteract(c)
	if err != nil {
		t.Fatalf("buildInteract: %v", err)
	}
	if pk.ActionType != packet.InteractActionMouseOverEntity || pk.TargetEntityRuntimeID != 42 {
		t.Fatalf("Interact = %+v", pk)
	}
	// OpenInventory is the one action that needs no target.
	c = parseCommand(t, `{"cmd":"entity","action":6}`)
	pk, err = newSession(config{}).buildInteract(c)
	if err != nil || pk.ActionType != packet.InteractActionOpenInventory || pk.TargetEntityRuntimeID != 0 {
		t.Fatalf("OpenInventory = %+v err=%v", pk, err)
	}
	c = parseCommand(t, `{"cmd":"entity","entity":42}`)
	if _, err := newSession(config{}).buildInteract(c); err != nil {
		t.Fatalf("default mouse-over must build: %v", err)
	}
	if _, err := newSession(config{}).buildInteract(parseCommand(t, `{"cmd":"entity","action":2}`)); err == nil {
		t.Fatal("mouse-over without an entity must fail")
	}
}

// TestAttackEmitsSwingArm pins the two-packet wire shape of an entity attack.
// BDS only emits Animate(CriticalHit) when a swing precedes the transaction.
func TestAttackEmitsSwingArm(t *testing.T) {
	s := newSession(config{})
	s.joined = true
	s.gd.EntityRuntimeID = 777
	s.gd.Items = []protocol.ItemEntry{{Name: "minecraft:stone", RuntimeID: 5}}
	s.craft.slots[3] = slotItem{Name: "minecraft:stone", Count: 2, StackNetworkID: 445}
	c := parseCommand(t, `{"cmd":"attack","entity":42,"hotbar":3}`)

	swing, tx, err := s.buildAttackPackets(c)
	if err != nil {
		t.Fatalf("buildAttackPackets: %v", err)
	}
	if swing.ActionType != packet.AnimateActionSwingArm || swing.EntityRuntimeID != 777 || swing.Hand != 0 ||
		swing.SwingSource != packet.AnimateSwingSourceAttack {
		t.Fatalf("SwingArm = %+v, want action=%d rid=777 source=attack hand=0", swing, packet.AnimateActionSwingArm)
	}
	data, ok := tx.TransactionData.(*protocol.UseItemOnEntityTransactionData)
	if !ok {
		t.Fatalf("TransactionData = %T, want UseItemOnEntity", tx.TransactionData)
	}
	if data.TargetEntityRuntimeID != 42 || data.ActionType != protocol.UseItemOnEntityActionAttack || data.HotBarSlot != 3 {
		t.Fatalf("attack data = %+v", data)
	}
	// With held_item omitted, the live hotbar stack is echoed (name, count,
	// stack network ID) instead of an empty instance.
	if data.HeldItem.Stack.ItemType.NetworkID != 5 || data.HeldItem.Stack.Count != 2 || data.HeldItem.StackNetworkID != 445 {
		t.Fatalf("HeldItem = %+v, want stone nid=5 count=2 stackNet=445", data.HeldItem)
	}

	// No slot data -> keep the empty-instance fallback rather than erroring.
	empty, emptyTx, err := s.buildAttackPackets(parseCommand(t, `{"cmd":"attack","entity":42,"hotbar":2}`))
	if err != nil || empty.ActionType != packet.AnimateActionSwingArm {
		t.Fatalf("attack without slot data: swing=%+v err=%v", empty, err)
	}
	fallback := emptyTx.TransactionData.(*protocol.UseItemOnEntityTransactionData).HeldItem
	if fallback.StackNetworkID != 0 || fallback.Stack.ItemType.NetworkID != 0 || fallback.Stack.Count != 0 {
		t.Fatalf("HeldItem fallback = %+v, want empty instance", fallback)
	}
}

// TestAttackUsesAirborneInputPosition makes sure the attack transaction
// echoes the same Y the current PlayerAuthInput tick advertises mid-jump.
func TestAttackUsesAirborneInputPosition(t *testing.T) {
	s := newSession(config{})
	s.joined = true
	s.onGround = true
	s.pos = mgl32.Vec3{1, 64, 2}
	s.wantJump = true
	input := s.inputPacket()
	if input.Position.Y() <= s.pos.Y() {
		t.Fatal("test setup: jump arc did not lift the input position")
	}
	_, tx, err := s.buildAttackPackets(parseCommand(t, `{"cmd":"attack","entity":42}`))
	if err != nil {
		t.Fatalf("buildAttackPackets: %v", err)
	}
	got := tx.TransactionData.(*protocol.UseItemOnEntityTransactionData).Position
	if got != input.Position {
		t.Fatalf("attack position=%v, want input position=%v", got, input.Position)
	}
}

// TestResolveBlockIDNameHashedAndIndexed exercises the hash-vs-index choice
// in isolation. Both forms name the same vanilla state; an unknown hash must
// fail loudly instead of silently skipping a custom resource-pack block.
func TestResolveBlockIDNameHashedAndIndexed(t *testing.T) {
	const proto = int32(blocktranslate.NativeProtocol)
	reg, err := blocktranslate.NativeRegistry(proto)
	if err != nil {
		t.Skipf("block registry unavailable: %v", err)
	}
	var id uint32
	var name string
	var props map[string]any
	for i := uint32(0); i < uint32(reg.BlockCount()); i++ {
		n, p, ok := reg.RuntimeIDToState(i)
		if ok && strings.Contains(n, "crafting_table") {
			id, name, props = i, n, p
			break
		}
	}
	if name == "" {
		t.Fatal("registry lacks a crafting_table state")
	}
	hash, err := blocktranslate.StateHash(name, props)
	if err != nil {
		t.Fatalf("StateHash: %v", err)
	}

	if got, ok, err := resolveBlockIDName(proto, id, false); err != nil || !ok || got != name {
		t.Fatalf("indexed resolve = %q,%t,%v, want %q", got, ok, err, name)
	}
	if got, ok, err := resolveBlockIDName(proto, hash, true); err != nil || !ok || got != name {
		t.Fatalf("hashed resolve = %q,%t,%v, want %q", got, ok, err, name)
	}
	const unknown = uint32(0xdeadbeef)
	if _, ok, err := resolveBlockIDName(proto, unknown, true); ok || err == nil ||
		!strings.Contains(err.Error(), "hash 0xdeadbeef is not in the pinned palette for protocol 2225") {
		t.Fatalf("unknown hash = %t,%v, want explicit pinned-palette error", ok, err)
	}
}

// TestResolveBlockName pins the name-matching resolver used by clickname:
// newest-first, case-insensitive, air/superseded entries ignored.
func TestResolveBlockName(t *testing.T) {
	reg, err := blocktranslate.NativeRegistry(blocktranslate.NativeProtocol)
	if err != nil {
		t.Skipf("block registry unavailable: %v", err)
	}
	var tableID, furnaceID uint32
	var tableFound, furnaceFound bool
	for id := uint32(0); id < uint32(reg.BlockCount()); id++ {
		name, _, ok := reg.RuntimeIDToState(id)
		if !ok {
			continue
		}
		switch {
		case !tableFound && strings.Contains(name, "crafting_table"):
			tableID, tableFound = id, true
		case !furnaceFound && strings.Contains(name, "furnace"):
			furnaceID, furnaceFound = id, true
		}
		if tableFound && furnaceFound {
			break
		}
	}
	if !tableFound || !furnaceFound {
		t.Fatalf("registry lacks crafting_table (%t) or furnace (%t)", tableFound, furnaceFound)
	}

	s := newSession(config{})
	s.proto = blocktranslate.NativeProtocol
	s.handle(&packet.UpdateBlock{Position: protocol.BlockPos{0, 64, 0}, NewBlockRuntimeID: tableID})
	s.handle(&packet.UpdateBlock{Position: protocol.BlockPos{1, 65, 1}, NewBlockRuntimeID: furnaceID})
	// Supersede the table with air: the older entry at that pos must be skipped.
	s.handle(&packet.UpdateBlock{Position: protocol.BlockPos{0, 64, 0}, NewBlockRuntimeID: 0})

	pos, id, err := s.resolveBlockName("furnace")
	if err != nil {
		t.Fatalf("resolve furnace: %v", err)
	}
	if pos != (protocol.BlockPos{1, 65, 1}) || id != furnaceID {
		t.Fatalf("resolved (%v,%d), want pos=(1,65,1) id=%d", pos, id, furnaceID)
	}
	if _, _, err := s.resolveBlockName("FURNACE"); err != nil {
		t.Fatalf("case-insensitive hint failed: %v", err)
	}
	// The superseded table must not be selected.
	if _, _, err := s.resolveBlockName("crafting_table"); err == nil {
		t.Fatal("air-superseded crafting_table must not resolve")
	}
	missing := "no_such_block_for_clickname"
	_, _, err = s.resolveBlockName(missing)
	want := "clickname \"" + missing + "\" matched no UpdateBlock (run the staged setblock and wait)"
	if err == nil || err.Error() != want {
		t.Fatalf("unmatched error = %v, want %q", err, want)
	}
	// A hashed StartGame registry resolves state hashes, not dense indices.
	furnaceName, furnaceProps, ok := reg.RuntimeIDToState(furnaceID)
	if !ok {
		t.Fatal("furnace state not in registry")
	}
	furnaceHash, err := blocktranslate.StateHash(furnaceName, furnaceProps)
	if err != nil {
		t.Fatalf("StateHash: %v", err)
	}
	s.gd.UseBlockNetworkIDHashes = true
	s.handle(&packet.UpdateBlock{Position: protocol.BlockPos{2, 66, 2}, NewBlockRuntimeID: furnaceHash})
	pos, id, err = s.resolveBlockName("furnace")
	if err != nil {
		t.Fatalf("hashed resolve furnace: %v", err)
	}
	if pos != (protocol.BlockPos{2, 66, 2}) || id != furnaceHash {
		t.Fatalf("hashed resolved (%v,%d), want pos=(2,66,2) hash=%d", pos, id, furnaceHash)
	}
	// An unknown hash names a resource-pack block the pinned palette cannot
	// resolve; that is an explicit error, not a no-match.
	s.handle(&packet.UpdateBlock{Position: protocol.BlockPos{3, 67, 3}, NewBlockRuntimeID: 0xdeadbeef})
	_, _, err = s.resolveBlockName("furnace")
	if err == nil || !strings.Contains(err.Error(), "hash 0xdeadbeef is not in the pinned palette for protocol 2225") {
		t.Fatalf("unknown hashed error = %v, want explicit pinned-palette message", err)
	}
}

// clickname must not accept hardcoded coordinates: staging is relative.
func TestClickNameRejectsAbsoluteCoords(t *testing.T) {
	s := newSession(config{})
	s.joined = true
	res := s.exec(parseCommand(t, `{"cmd":"clickname","block":"furnace","bx":1,"by":2,"bz":3}`))
	if res.OK || !strings.Contains(res.Error, "rejects absolute bx/by/bz") {
		t.Fatalf("clickname with absolute coords = %+v", res)
	}
}

func TestAttackShape(t *testing.T) {
	s := newSession(config{})
	s.joined = true
	s.gd.Items = []protocol.ItemEntry{{Name: "minecraft:stone", RuntimeID: 5}}
	s.craft.slots[3] = slotItem{StackNetworkID: 445}
	s.entities = []entitySeen{
		{kind: "minecraft:cow", runtimeID: 41},
		{kind: "minecraft:cow", runtimeID: 99}, // newest wins
	}
	c := parseCommand(t, `{"cmd":"attack","entity_name":"cow","hotbar":3,"held_item":"stone"}`)

	pk, err := s.buildAttack(c)
	if err != nil {
		t.Fatalf("buildAttack: %v", err)
	}
	data, ok := pk.TransactionData.(*protocol.UseItemOnEntityTransactionData)
	if !ok {
		t.Fatalf("TransactionData = %T, want UseItemOnEntity", pk.TransactionData)
	}
	if data.ActionType != protocol.UseItemOnEntityActionAttack {
		t.Fatalf("ActionType=%d, want Attack=%d", data.ActionType, protocol.UseItemOnEntityActionAttack)
	}
	if data.TargetEntityRuntimeID != 99 {
		t.Fatalf("target=%d, want newest cow rid=99", data.TargetEntityRuntimeID)
	}
	if data.HotBarSlot != 3 || data.HeldItem.Stack.ItemType.NetworkID != 5 || data.HeldItem.StackNetworkID != 445 {
		t.Fatalf("held/hotbar = %+v / %d", data.HeldItem, data.HotBarSlot)
	}
	// A direct literal id must still be honoured, and a missing target must fail
	// instead of silently producing an attack on rid=0.
	lit, err := s.buildAttack(parseCommand(t, `{"cmd":"attack","entity":42}`))
	if err != nil || lit.TransactionData.(*protocol.UseItemOnEntityTransactionData).TargetEntityRuntimeID != 42 {
		t.Fatalf("literal entity = %+v err=%v", lit, err)
	}
	if _, err := s.buildAttack(parseCommand(t, `{"cmd":"attack"}`)); err == nil {
		t.Fatal("attack without entity/entity_name must fail")
	}
	if _, err := s.buildAttack(parseCommand(t, `{"cmd":"attack","entity_name":"villager"}`)); err == nil {
		t.Fatal("unmatched entity_name must fail")
	}
}
