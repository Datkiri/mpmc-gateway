package main

// Generic world-interaction commands for the cross-version relay test suite.
// All of them reuse the packet carriers the harness already proved against a
// 685 host: UseItemTransactionData and ItemStackRequest ride inside the next
// PlayerAuthInput; a player action rides in BlockActions on the same tick.
// Only Interact goes out standalone, because the existing `openinv` command
// already sends it that way successfully (commands.go, case "openinv").

import (
	"fmt"
	"strings"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// buildPlayerAction builds the packet.PlayerAction a `playeraction` command asks
// for. bx/by/bz and rx/ry/rz are optional: non-block actions such as Jump use
// zero positions, and a missing result position defaults to the block position.
func (s *session) buildPlayerAction(c command) (*packet.PlayerAction, error) {
	if c.Action == nil {
		return nil, fmt.Errorf("playeraction needs action (protocol.PlayerAction* id)")
	}
	var block protocol.BlockPos
	if c.BlockX != nil || c.BlockY != nil || c.BlockZ != nil {
		if c.BlockX == nil || c.BlockY == nil || c.BlockZ == nil {
			return nil, fmt.Errorf("playeraction needs bx, by and bz together")
		}
		block = protocol.BlockPos{*c.BlockX, *c.BlockY, *c.BlockZ}
	}
	result := block
	if c.ResultX != nil || c.ResultY != nil || c.ResultZ != nil {
		if c.ResultX == nil || c.ResultY == nil || c.ResultZ == nil {
			return nil, fmt.Errorf("playeraction needs rx, ry and rz together")
		}
		result = protocol.BlockPos{*c.ResultX, *c.ResultY, *c.ResultZ}
	}
	face := int32(0)
	if c.Face != nil {
		face = *c.Face
	}
	s.mu.Lock()
	runtimeID := s.gd.EntityRuntimeID
	s.mu.Unlock()
	return &packet.PlayerAction{
		EntityRuntimeID: runtimeID,
		ActionType:      *c.Action,
		BlockPosition:   block,
		ResultPosition:  result,
		BlockFace:       face,
	}, nil
}

func (s *session) playerActionCommand(c command) result {
	const cmd = "playeraction"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	act, err := s.buildPlayerAction(c)
	if err != nil {
		return errResult(cmd, err)
	}
	// PlayerAction is a standalone packet (ID 36) — that is how a real client
	// sends jump / drop / break / sprint. It must NOT be folded into
	// PlayerAuthInput.BlockActions: that field carries protocol.PlayerBlockAction
	// values (a different enum), so a Jump (8) or DropItem (4) there makes a
	// 1.26.60 host reject the whole AuthInput with
	// "unsupported player block action type" (measured 2026-12-03 reverse).
	// Only ItemStackRequest has the standalone-form hazard on a 1.21.0 host.
	if err := s.send(act); err != nil {
		return errResult(cmd, err)
	}
	return okResult(cmd, fmt.Sprintf(
		"sent PlayerAction action=%d pos=(%d,%d,%d) result=(%d,%d,%d) face=%d",
		act.ActionType, act.BlockPosition.X(), act.BlockPosition.Y(), act.BlockPosition.Z(),
		act.ResultPosition.X(), act.ResultPosition.Y(), act.ResultPosition.Z(), act.BlockFace))
}

// heldItemInstance resolves a `held_item` name against the StartGame item table.
// An empty name leaves HeldItem as the empty ItemInstance blockClick uses.
func (s *session) heldItemInstance(name string, hotbar byte) (protocol.ItemInstance, error) {
	if strings.TrimSpace(name) == "" {
		return protocol.ItemInstance{}, nil
	}
	want := strings.ToLower(strings.TrimSpace(name))
	if !strings.Contains(want, ":") {
		want = "minecraft:" + want
	}
	s.mu.Lock()
	var runtimeID int16
	found := false
	for _, e := range s.gd.Items {
		if strings.EqualFold(e.Name, want) {
			runtimeID, found = e.RuntimeID, true
			break
		}
	}
	net := int32(0)
	count := uint16(1)
	if it, ok := s.craft.slots[hotbar]; ok {
		net = it.StackNetworkID
		// HeldItem must echo the REAL stack: BDS compares ItemType+Count against
		// the hotbar slot and silently drops the whole interaction when they
		// disagree (measured 2026-12-10 on BDS 1.26.33: apple x5 with Count=1
		// never fired beforeEvents.itemUse). Take the count the server last
		// described for this slot instead of hardcoding 1.
		if it.Count > 0 {
			count = it.Count
		}
		if it.Name != "" && !strings.EqualFold(it.Name, want) {
			s.mu.Unlock()
			return protocol.ItemInstance{}, fmt.Errorf("held_item %q but hotbar slot %d holds %s", want, hotbar, it.Name)
		}
	}
	s.mu.Unlock()
	if !found {
		return protocol.ItemInstance{}, fmt.Errorf("held_item %q is not in the StartGame item table", name)
	}
	return protocol.ItemInstance{
		StackNetworkID: net,
		Stack: protocol.ItemStack{
			ItemType: protocol.ItemType{NetworkID: int32(runtimeID)},
			Count:    count,
		},
	}, nil
}

// buildUseItem builds a generic UseItemTransactionData for place/attack/air
// interactions. It has the same shape as blockClick's data but is parameterised
// so a sweep can vary action, face, hotbar and held item independently.
//
// LIMITATION: `entity` cannot be written to this packet. gophertunnel's
// UseItemTransactionData (third_party/gophertunnel-2225/.../protocol/inventory.go:143)
// has no TargetEntityRuntimeID; that field exists only on
// UseItemOnEntityTransactionData (inventory.go:210) and on packet.Interact. Use
// `cmd:"entity"` to target an entity. The field is still accepted so scripts can
// name the target without failing to parse.
func (s *session) buildUseItem(c command) (*protocol.UseItemTransactionData, error) {
	actionType := uint32(protocol.UseItemActionClickBlock)
	if c.ActionType != nil {
		actionType = *c.ActionType
	}
	var block protocol.BlockPos
	if c.BlockX != nil || c.BlockY != nil || c.BlockZ != nil {
		if c.BlockX == nil || c.BlockY == nil || c.BlockZ == nil {
			return nil, fmt.Errorf("useitem needs bx, by and bz together")
		}
		block = protocol.BlockPos{*c.BlockX, *c.BlockY, *c.BlockZ}
	}
	face := int32(1) // top face, the default blockClick uses
	if c.Face != nil {
		face = *c.Face
	}
	hotbar := int(s.hotbarSlot)
	if c.Hotbar != nil {
		hotbar = *c.Hotbar
	} else if c.Slot != nil {
		hotbar = *c.Slot
	}
	if hotbar < 0 || hotbar > 8 {
		return nil, fmt.Errorf("useitem hotbar must be in 0..8")
	}
	held, err := s.heldItemInstance(c.HeldItem, byte(hotbar))
	if err != nil {
		return nil, err
	}
	blockRuntimeID := uint32(0)
	if c.BlockRuntimeID != nil {
		blockRuntimeID = *c.BlockRuntimeID
	} else {
		s.mu.Lock()
		blockRuntimeID = s.blocks[block]
		s.mu.Unlock()
	}
	// Echo the same Position the PlayerAuthInput tick advertises (feet +
	// jump arc), not the raw s.pos: after the spawn fall s.pos is off by a
	// block from the host's idea of the player, and BDS validates the
	// interaction against the tick position.
	pos := s.currentInputPosition()
	return &protocol.UseItemTransactionData{
		ActionType:      actionType,
		BlockPosition:   block,
		BlockFace:       face,
		HotBarSlot:      int32(hotbar),
		HeldItem:        held,
		Position:        pos,
		ClickedPosition: mgl32.Vec3{0.5, 1.0, 0.5},
		BlockRuntimeID:  blockRuntimeID,
	}, nil
}

func (s *session) useItemCommand(c command) result {
	const cmd = "useitem"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	data, err := s.buildUseItem(c)
	if err != nil {
		return errResult(cmd, err)
	}
	s.mu.Lock()
	s.pendingItemInteraction = data
	s.mu.Unlock()
	detail := fmt.Sprintf("queued UseItem action=%d pos=(%d,%d,%d) face=%d hotbar=%d held.name=%s held.count=%v held.networkID=%v blockRuntimeID=%d stackNetworkID=%v on next PlayerAuthInput",
		data.ActionType, data.BlockPosition.X(), data.BlockPosition.Y(), data.BlockPosition.Z(),
		data.BlockFace, data.HotBarSlot, c.HeldItem, data.HeldItem.Stack.Count,
		data.HeldItem.Stack.ItemType.NetworkID, data.BlockRuntimeID, data.HeldItem.StackNetworkID)
	if c.Entity != nil {
		detail += fmt.Sprintf("; entity=%d not encoded: UseItemTransactionData has no target-entity field (use cmd=entity)", *c.Entity)
	}
	return okResult(cmd, detail)
}

// useItemStandaloneCommand sends the same UseItemTransactionData as a typed
// InventoryTransaction instead of riding the next PlayerAuthInput tick. This
// is the other wire shape a vanilla client can produce; it is a diagnostic
// probe for hosts that ignore the PlayerAuthInput-carried interaction.
func (s *session) useItemStandaloneCommand(c command) result {
	const cmd = "useitemstandalone"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	data, err := s.buildUseItem(c)
	if err != nil {
		return errResult(cmd, err)
	}
	data.TriggerType = protocol.TriggerTypePlayerInput
	data.ClientPrediction = protocol.ClientPredictionSuccess
	if err := s.send(&packet.InventoryTransaction{TransactionData: data}); err != nil {
		return errResult(cmd, err)
	}
	return okResult(cmd, fmt.Sprintf("sent InventoryTransaction(UseItem) action=%d pos=(%d,%d,%d) hotbar=%d held.count=%v blockRuntimeID=%d",
		data.ActionType, data.BlockPosition.X(), data.BlockPosition.Y(), data.BlockPosition.Z(),
		data.HotBarSlot, data.HeldItem.Stack.Count, data.BlockRuntimeID))
}

// buildInteract builds the packet.Interact used for mouse-over, NPC open,
// leave-vehicle and open-inventory. Unlike item interactions, Interact is not
// one of the packets that kill a 685 host when sent standalone: `openinv` has
// used this exact path successfully (commands.go, case "openinv").
func (s *session) buildInteract(c command) (*packet.Interact, error) {
	action := byte(packet.InteractActionMouseOverEntity)
	if c.Action != nil {
		if *c.Action < 0 || *c.Action > 255 {
			return nil, fmt.Errorf("entity action must be in 0..255")
		}
		action = byte(*c.Action)
	}
	target := uint64(0)
	if c.Entity != nil {
		target = *c.Entity
	}
	if want := strings.ToLower(strings.TrimSpace(c.EntityName)); want != "" {
		// Resolve newest-first: a re-summoned villager gets a fresh runtime ID,
		// and the script must hit the one that is actually in the world now.
		s.mu.Lock()
		for i := len(s.entities) - 1; i >= 0; i-- {
			if strings.Contains(strings.ToLower(s.entities[i].kind), want) {
				target = s.entities[i].runtimeID
				break
			}
		}
		s.mu.Unlock()
		if target == 0 {
			return nil, fmt.Errorf("entity_name %q matched no AddActor/AddPlayer this session (run `entities` to list)", c.EntityName)
		}
	}
	if action != packet.InteractActionOpenInventory && target == 0 {
		return nil, fmt.Errorf("entity needs a non-zero entity runtime id (or entity_name) unless action=%d (OpenInventory)", packet.InteractActionOpenInventory)
	}
	return &packet.Interact{ActionType: action, TargetEntityRuntimeID: target}, nil
}

func (s *session) entityCommand(c command) result {
	const cmd = "entity"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	pk, err := s.buildInteract(c)
	if err != nil {
		return errResult(cmd, err)
	}
	if err := s.send(pk); err != nil {
		return errResult(cmd, err)
	}
	return okResult(cmd, fmt.Sprintf("sent Interact action=%d entity=%d", pk.ActionType, pk.TargetEntityRuntimeID))
}

// attackCommand sends a REAL entity attack. The older `useitem action_type=3`
// (UseItemActionUseAsAttack) is a block-swipe action: measured 2026-12-04 on
// BDS 1.26.60 it produced zero H->C Animate packets and no CriticalHit audit
// line even when a cow was summoned in front of the player. Modern Bedrock
// attacks an entity with InventoryTransaction(UseItemOnEntity, Attack).
func (s *session) buildAttack(c command) (*packet.InventoryTransaction, error) {
	target := uint64(0)
	if c.Entity != nil {
		target = *c.Entity
	}
	if want := strings.ToLower(strings.TrimSpace(c.EntityName)); want != "" {
		s.mu.Lock()
		for i := len(s.entities) - 1; i >= 0; i-- {
			if strings.Contains(strings.ToLower(s.entities[i].kind), want) {
				target = s.entities[i].runtimeID
				break
			}
		}
		s.mu.Unlock()
		if target == 0 {
			return nil, fmt.Errorf("entity_name %q matched no AddActor/AddPlayer this session (run `entities` to list)", c.EntityName)
		}
	}
	if target == 0 {
		return nil, fmt.Errorf("attack needs entity or entity_name")
	}
	hotbar := int(s.hotbarSlot)
	if c.Hotbar != nil {
		hotbar = *c.Hotbar
	} else if c.Slot != nil {
		hotbar = *c.Slot
	}
	if hotbar < 0 || hotbar > 8 {
		return nil, fmt.Errorf("attack hotbar must be in 0..8")
	}
	held, err := s.heldItemInstance(c.HeldItem, byte(hotbar))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(c.HeldItem) == "" {
		// A script that omits held_item still wants the weapon it is holding
		// echoed: BDS checks HeldItem against the hotbar slot, and an empty
		// instance makes a sword attack look like a bare-hand swipe. Keep the
		// empty instance when the slot has no resolvable stack.
		s.mu.Lock()
		slot, ok := s.craft.slots[byte(hotbar)]
		var runtimeID int16
		found := false
		if ok && slot.Name != "" {
			for _, e := range s.gd.Items {
				if strings.EqualFold(e.Name, slot.Name) {
					runtimeID, found = e.RuntimeID, true
					break
				}
			}
		}
		s.mu.Unlock()
		if found {
			count := slot.Count
			if count == 0 {
				count = 1
			}
			held = protocol.ItemInstance{
				StackNetworkID: slot.StackNetworkID,
				Stack: protocol.ItemStack{
					ItemType: protocol.ItemType{NetworkID: int32(runtimeID)},
					Count:    count,
				},
			}
		}
	}
	// Echo the same airborne Y the current PlayerAuthInput tick advertises.
	pos := s.currentInputPosition()
	return &packet.InventoryTransaction{
		TransactionData: &protocol.UseItemOnEntityTransactionData{
			TargetEntityRuntimeID: target,
			ActionType:            protocol.UseItemOnEntityActionAttack,
			HotBarSlot:            int32(hotbar),
			Hand:                  0,
			HeldItem:              held,
			Position:              pos,
			ClickedPosition:       mgl32.Vec3{0.5, 1.0, 0.5},
		},
	}, nil
}

// buildAttackPackets builds the two packets a modern client emits for an
// entity attack, in wire order: the arm swing first, then the transaction.
// Keeping them together makes the emission logic testable without a live conn.
func (s *session) buildAttackPackets(c command) (*packet.Animate, *packet.InventoryTransaction, error) {
	tx, err := s.buildAttack(c)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	runtimeID := s.gd.EntityRuntimeID
	s.mu.Unlock()
	return &packet.Animate{
		ActionType:      packet.AnimateActionSwingArm,
		EntityRuntimeID: runtimeID,
		// The 2225 marshaller encodes SwingSource as an Optional[string], so
		// use the typed enum ("attack") rather than a raw byte.
		SwingSource: packet.AnimateSwingSourceAttack,
		Hand:        0,
	}, tx, nil
}

func (s *session) attackCommand(c command) result {
	const cmd = "attack"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	swing, pk, err := s.buildAttackPackets(c)
	if err != nil {
		return errResult(cmd, err)
	}
	// BDS only emits Animate(CriticalHit) when the attack is preceded by a
	// real arm swing on the same tick as an airborne input position.
	if err := s.send(swing); err != nil {
		return errResult(cmd, err)
	}
	if err := s.send(pk); err != nil {
		return errResult(cmd, err)
	}
	data := pk.TransactionData.(*protocol.UseItemOnEntityTransactionData)
	// Diagnostic only: the arc needs s.onGround=true from a host movement
	// packet. Surface both values so a live run can tell "arc never started"
	// apart from "wire shape is wrong" without changing packet behaviour.
	s.mu.Lock()
	onGround, jumpOffset := s.onGround, s.jumpOffset
	s.mu.Unlock()
	return okResult(cmd, fmt.Sprintf("sent Animate(SwingArm) + InventoryTransaction(UseItemOnEntity Attack) entity=%d hotbar=%d on_ground=%t jump_offset=%.3f",
		data.TargetEntityRuntimeID, data.HotBarSlot, onGround, jumpOffset))
}

// buildUseEntity builds an InventoryTransaction(UseItemOnEntity, Interact):
// the vanilla "use held item on entity" action. It rides its own packet
// exactly like an attack, so it exercises the standalone path a real client
// uses for entity interactions instead of queueing onto PlayerAuthInput.
func (s *session) buildUseEntity(c command) (*packet.InventoryTransaction, error) {
	target := uint64(0)
	if c.Entity != nil {
		target = *c.Entity
	}
	if want := strings.ToLower(strings.TrimSpace(c.EntityName)); want != "" {
		s.mu.Lock()
		for i := len(s.entities) - 1; i >= 0; i-- {
			if strings.Contains(strings.ToLower(s.entities[i].kind), want) {
				target = s.entities[i].runtimeID
				break
			}
		}
		s.mu.Unlock()
		if target == 0 {
			return nil, fmt.Errorf("entity_name %q matched no AddActor/AddPlayer this session (run `entities` to list)", c.EntityName)
		}
	}
	if target == 0 {
		return nil, fmt.Errorf("useentity needs entity or entity_name")
	}
	hotbar := int(s.hotbarSlot)
	if c.Hotbar != nil {
		hotbar = *c.Hotbar
	} else if c.Slot != nil {
		hotbar = *c.Slot
	}
	if hotbar < 0 || hotbar > 8 {
		return nil, fmt.Errorf("useentity hotbar must be in 0..8")
	}
	held, err := s.heldItemInstance(c.HeldItem, byte(hotbar))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(c.HeldItem) == "" {
		s.mu.Lock()
		slot, ok := s.craft.slots[byte(hotbar)]
		var runtimeID int16
		found := false
		if ok && slot.Name != "" {
			for _, e := range s.gd.Items {
				if strings.EqualFold(e.Name, slot.Name) {
					runtimeID, found = e.RuntimeID, true
					break
				}
			}
		}
		s.mu.Unlock()
		if found {
			count := slot.Count
			if count == 0 {
				count = 1
			}
			held = protocol.ItemInstance{
				StackNetworkID: slot.StackNetworkID,
				Stack: protocol.ItemStack{
					ItemType: protocol.ItemType{NetworkID: int32(runtimeID)},
					Count:    count,
				},
			}
		}
	}
	return &packet.InventoryTransaction{
		TransactionData: &protocol.UseItemOnEntityTransactionData{
			TargetEntityRuntimeID: target,
			ActionType:            protocol.UseItemOnEntityActionInteract,
			HotBarSlot:            int32(hotbar),
			Hand:                  0,
			HeldItem:              held,
			Position:              s.currentInputPosition(),
			ClickedPosition:       mgl32.Vec3{0.5, 1.0, 0.5},
		},
	}, nil
}

func (s *session) useEntityCommand(c command) result {
	const cmd = "useentity"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	pk, err := s.buildUseEntity(c)
	if err != nil {
		return errResult(cmd, err)
	}
	if err := s.send(pk); err != nil {
		return errResult(cmd, err)
	}
	data := pk.TransactionData.(*protocol.UseItemOnEntityTransactionData)
	return okResult(cmd, fmt.Sprintf("sent InventoryTransaction(UseItemOnEntity Interact) entity=%d hotbar=%d held_count=%d",
		data.TargetEntityRuntimeID, data.HotBarSlot, data.HeldItem.Stack.Count))
}

// buildSlotRequest builds a single-action ItemStackRequest between arbitrary
// container IDs. `window` is the container ID reported by ContainerOpen and
// fills in either side; `src`/`dst` override it, and an omitted `src` for a
// player slot falls back to invSlot's hotbar/inventory mapping. This is what
// makes chest, furnace and villager-trade slots addressable without hardcoding
// one container type. `net` defaults to the stack ID the host last echoed for
// the source slot; `op` selects Take (default) or Place.
func (s *session) buildSlotRequest(c command) (*packet.ItemStackRequest, int32, error) {
	if c.DstSlot == nil {
		return nil, 0, fmt.Errorf("slot needs dstslot")
	}
	srcSlot := -1
	if c.SrcSlot != nil {
		srcSlot = *c.SrcSlot
	} else if c.Slot != nil {
		srcSlot = *c.Slot
	}
	if srcSlot < 0 || srcSlot > 255 || *c.DstSlot < 0 || *c.DstSlot > 255 {
		return nil, 0, fmt.Errorf("slot indices must be in 0..255")
	}
	srcContainer, dstContainer := -1, -1
	if c.Src != nil {
		srcContainer = *c.Src
	}
	if c.Dst != nil {
		dstContainer = *c.Dst
	}
	if c.Window != nil {
		if srcContainer < 0 {
			srcContainer = *c.Window
		}
		if dstContainer < 0 {
			dstContainer = *c.Window
		}
	}
	if srcContainer < 0 && srcSlot < 36 {
		sc, _ := invSlot(byte(srcSlot))
		srcContainer = int(sc)
	}
	if srcContainer < 0 || srcContainer > 255 || dstContainer < 0 || dstContainer > 255 {
		return nil, 0, fmt.Errorf("slot needs src/dst container IDs (or window), e.g. 28 hotbar, 29 inventory, 13 crafting input, 59 cursor, 60 created output")
	}
	net := int32(0)
	if c.Net != nil {
		net = *c.Net
	} else {
		s.mu.Lock()
		net = s.craft.nets[uint16(srcContainer)<<8|uint16(srcSlot)]
		if net == 0 && (srcContainer == hotbarContainer || srcContainer == inventoryContainer) {
			if it, ok := s.craft.slots[byte(srcSlot)]; ok {
				net = it.StackNetworkID
			}
		}
		s.mu.Unlock()
	}
	// ★ Never auto-build a Take/Place that names StackNetworkID=0. A real client
	// cannot take from an empty slot, and BDS 1.26.60 answers that packet with
	// PACKET_VIOLATION packetID=144 "expected a valid ItemStackRequestId"
	// (measured 2026-12-04, direct 2225 and through the relay). An explicit
	// "net":0 override is still honoured for diagnostics.
	if c.Net == nil && net == 0 {
		return nil, 0, fmt.Errorf("slot source ctr%d/s%d is empty: no StackNetworkID (BDS violates packet 144 on net=0)",
			srcContainer, srcSlot)
	}
	if c.Count < 0 || c.Count > 255 {
		return nil, 0, fmt.Errorf("slot count must be in 0..255")
	}
	count := byte(c.Count)
	if count == 0 {
		count = 1
	}
	src := protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: byte(srcContainer)},
		Slot:           byte(srcSlot),
		StackNetworkID: net,
	}
	dst := protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: byte(dstContainer)},
		Slot:      byte(*c.DstSlot),
	}
	verb := strings.ToLower(strings.TrimSpace(c.Op))
	var action protocol.StackRequestAction
	switch verb {
	case "", "take":
		take := &protocol.TakeStackRequestAction{}
		take.Count = count
		take.Source, take.Destination = src, dst
		action = take
	case "place":
		place := &protocol.PlaceStackRequestAction{}
		place.Count = count
		place.Source, place.Destination = src, dst
		action = place
	default:
		return nil, 0, fmt.Errorf("slot op must be take or place, got %q", c.Op)
	}
	id := s.nextCraftRequestID()
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{action},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, nil
}

func (s *session) slotCommand(c command) result {
	const cmd = "slot"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	pk, reqID, err := s.buildSlotRequest(c)
	if err != nil {
		return errResult(cmd, err)
	}
	if err := s.sendStackRequest(pk); err != nil {
		return errResult(cmd, err)
	}
	src, dst := slotActionEndpoints(pk.Requests[0].Actions[0])
	verb := strings.ToLower(strings.TrimSpace(c.Op))
	if verb == "" {
		verb = "take"
	}
	return okResult(cmd, fmt.Sprintf("sent ItemStackRequest req=%d src=ctr%d/s%d net=%d dst=ctr%d/s%d count=%d op=%s",
		reqID, src.Container.ContainerID, src.Slot, src.StackNetworkID,
		dst.Container.ContainerID, dst.Slot, countOfAction(pk), verb))
}

// slotActionEndpoints reads Source/Destination from a Take or Place stack
// action (both embed the same transfer fields), for the detail line only.
func slotActionEndpoints(a protocol.StackRequestAction) (protocol.StackRequestSlotInfo, protocol.StackRequestSlotInfo) {
	switch v := a.(type) {
	case *protocol.TakeStackRequestAction:
		return v.Source, v.Destination
	case *protocol.PlaceStackRequestAction:
		return v.Source, v.Destination
	}
	return protocol.StackRequestSlotInfo{}, protocol.StackRequestSlotInfo{}
}

// countOfAction reads Count from a Take or Place stack action (both embed the
// same transfer fields), for the slot command's detail line only.
func countOfAction(pk *packet.ItemStackRequest) byte {
	a := pk.Requests[0].Actions[0]
	switch v := a.(type) {
	case *protocol.TakeStackRequestAction:
		return v.Count
	case *protocol.PlaceStackRequestAction:
		return v.Count
	}
	return 0
}
