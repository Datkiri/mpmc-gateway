package main

import (
	"fmt"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// blockClick builds the UseItemTransactionData a vanilla client sends when it
// right-clicks a block. It is queued onto the next PlayerAuthInput tick behind
// InputFlagPerformItemInteraction, which is how the host is told to open a
// furnace / anvil / smithing table / villager trade / composter / spawner.
//
// Unlike a scripted /setblock, this goes through the real item-interaction
// path: the relay translates UseItemTransactionData into the 685 layout via
// marshalPlayerInventoryAction, so a byte-order mistake there shows up as a
// ContainerOpen that never arrives.
func (s *session) blockClick(cmd string, c command) result {
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	if c.BlockX == nil || c.BlockY == nil || c.BlockZ == nil {
		return errResult(cmd, fmt.Errorf("click needs bx, by and bz"))
	}
	actionType := uint32(protocol.UseItemActionClickBlock)
	if c.ActionType != nil {
		actionType = *c.ActionType
	}
	face := int32(1) // top face; the host only uses it for break/crack actions
	if c.Face != nil {
		face = *c.Face
	}

	s.mu.Lock()
	pos := s.pos
	hotbar := s.hotbarSlot
	gd := s.gd
	s.mu.Unlock()

	data := protocol.UseItemTransactionData{
		ActionType:      actionType,
		BlockPosition:   protocol.BlockPos{*c.BlockX, *c.BlockY, *c.BlockZ},
		BlockFace:       face,
		HotBarSlot:      int32(hotbar),
		HeldItem:        protocol.ItemInstance{},
		Position:        pos,
		ClickedPosition: mgl32.Vec3{0.5, 1.0, 0.5},
		BlockRuntimeID:  0,
	}
	_ = gd // kept for a future held-item sanity check against GameData
	blockRuntimeID := uint32(0)
	if c.BlockRuntimeID != nil {
		blockRuntimeID = *c.BlockRuntimeID
	}
	data.BlockRuntimeID = blockRuntimeID

	s.mu.Lock()
	s.pendingItemInteraction = &data
	s.mu.Unlock()
	return okResult(cmd, fmt.Sprintf("queued block click pos=(%d,%d,%d) face=%d action=%d",
		*c.BlockX, *c.BlockY, *c.BlockZ, face, actionType))
}
