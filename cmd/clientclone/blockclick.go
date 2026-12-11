package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// runCommand sends one slash command through CommandRequest. The line must not carry a
// leading slash: BDS parses that as an empty command name (measured 2026-11-25).
func (s *session) runCommand(line string, origin uuid.UUID, version string) error {
	if version == "" {
		version = "1"
	}
	return s.send(&packet.CommandRequest{
		CommandLine: line,
		CommandOrigin: protocol.CommandOrigin{
			Origin: protocol.CommandOriginPlayer,
			UUID:   origin,
			// 1.26.x writes player_entity_id unconditionally (li64). A zero here
			// leaves BDS unable to resolve the command's player, so privileged
			// commands (/say, /give) answer permission errors while /list works.
			PlayerUniqueID: int64(s.gd.EntityRuntimeID),
		},
		Version: version,
	})
}

// openWorkbench places a crafting table and opens it, returning the block's position.
//
// Why this exists: a stack request whose destination is the crafting grid or the cursor
// is answered 50 FailedToValidateDstSlot until the host has a screen open for the player
// (measured 2026-12-02, ~10 runs). Interact(OpenInventory) does not open one at 1.21.0,
// but a real UseItemOn click does — provided the transaction echoes the block's actual
// runtime ID, because a click naming 0 (air) is silently ignored.
//
// The position cannot be computed from s.pos: after the spawn fall the server's idea of
// `~` is a block below what the client thinks. So each attempt places the table with a
// relative command and reads the position back from the UpdateBlock the host sends.
//
// ★ THE CLICK IS VERIFIED, NOT ASSUMED. A first version returned as soon as the click
// was queued, and it reported success while no ContainerOpen ever arrived (measured
// 2026-12-02 21:47: `openworkbench` OK, `"window_id":0`, grid put 50). A queued
// UseItemTransactionData is not an opened screen: the host may ignore it if the block
// is out of reach, if a block actor already occupies the cell, or if the click lands
// on the wrong face. So every attempt now waits for windowID to become non-zero and
// only then reports success; otherwise it tries the next height.
func (s *session) openWorkbench() (protocol.BlockPos, error) {
	s.mu.Lock()
	before := make(map[protocol.BlockPos]uint32, len(s.blocks))
	for p, id := range s.blocks {
		before[p] = id
	}
	s.mu.Unlock()

	var lastErr error
	for dy := 2; dy <= 6; dy++ {
		pos := fmt.Sprintf("~2 ~%d ~", dy)
		// ★ Two commands, both in `destroy` mode. A plain /setblock that finds a crafting
		// table already there answers commands.setblock.noChange and sends NO UpdateBlock
		// (measured 2026-12-02: five attempts in a row produced nothing, because earlier
		// runs had already put tables at those offsets). Forcing air first guarantees the
		// second command is a real change, so the host always announces the new block.
		if err := s.runCommand("setblock "+pos+" air destroy", s.identity, "1"); err != nil {
			return protocol.BlockPos{}, err
		}
		time.Sleep(200 * time.Millisecond)
		if err := s.runCommand("setblock "+pos+" crafting_table destroy", s.identity, "1"); err != nil {
			return protocol.BlockPos{}, err
		}
		best, ok := s.waitNewBlock(before, 2*time.Second)
		if !ok {
			lastErr = fmt.Errorf("dy=%d: no UpdateBlock for the new crafting table", dy)
			continue
		}
		bx, by, bz := best.X(), best.Y(), best.Z()
		res := s.blockClick("openworkbench", command{
			Cmd: "click", BlockX: &bx, BlockY: &by, BlockZ: &bz,
		})
		if !res.OK {
			return best, fmt.Errorf("%s", res.Error)
		}
		if s.waitWindow(1500 * time.Millisecond) {
			return best, nil
		}
		lastErr = fmt.Errorf("dy=%d: clicked (%d,%d,%d) id=%d but the host sent no ContainerOpen",
			dy, bx, by, bz, s.blockID(best))
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no UpdateBlock after 5 setblock attempts; the click needs a real block runtime ID")
	}
	return protocol.BlockPos{}, lastErr
}

// waitNewBlock waits for an UpdateBlock that differs from the `before` snapshot and is
// not air, preferring the highest Y so a neighbour update cannot win.
func (s *session) waitNewBlock(before map[protocol.BlockPos]uint32, d time.Duration) (protocol.BlockPos, bool) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		s.mu.Lock()
		var best protocol.BlockPos
		found := false
		for p, id := range s.blocks {
			if id == 0 {
				continue // the air step, not the table
			}
			if old, seen := before[p]; seen && old == id {
				continue // unchanged: a neighbour update, not the new block
			}
			if !found || p.Y() > best.Y() {
				best, found = p, true
			}
		}
		s.mu.Unlock()
		if found {
			return best, true
		}
	}
	return protocol.BlockPos{}, false
}

// waitWindow reports whether the host opened a screen within d.
func (s *session) waitWindow(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		open := s.windowID != 0
		s.mu.Unlock()
		if open {
			return true
		}
		time.Sleep(40 * time.Millisecond)
	}
	return false
}

// waitNewContainerOpen reports whether the host opened a screen after the
// caller recorded before. Counting packets rather than just checking windowID
// avoids accepting a stale window left open by an earlier command.
func (s *session) waitNewContainerOpen(before uint64, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		opened := s.containerOpens > before && s.windowID != 0
		s.mu.Unlock()
		if opened {
			return true
		}
		time.Sleep(40 * time.Millisecond)
	}
	return false
}

// blockID returns the last announced runtime ID for pos, for error text only.
func (s *session) blockID(pos protocol.BlockPos) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blocks[pos]
}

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
		// No explicit position: click the block the host last announced. `/setblock`
		// makes the host send UpdateBlock, so `command` + `click` with no arguments is
		// the whole "place a crafting table and open it" sequence.
		s.mu.Lock()
		var last protocol.BlockPos
		found := false
		for pos := range s.blocks {
			if !found || pos.Y() > last.Y() {
				last, found = pos, true
			}
		}
		s.mu.Unlock()
		if !found {
			return errResult(cmd, fmt.Errorf("click needs bx, by and bz (no UpdateBlock seen yet)"))
		}
		bx, by, bz := last.X(), last.Y(), last.Z()
		c.BlockX, c.BlockY, c.BlockZ = &bx, &by, &bz
	}
	if c.BlockRuntimeID == nil {
		// The host ignores a click whose BlockRuntimeID does not match the block at the
		// position, and 0 (air) never matches. Resolve it from the UpdateBlock table.
		s.mu.Lock()
		id, ok := s.blocks[protocol.BlockPos{*c.BlockX, *c.BlockY, *c.BlockZ}]
		s.mu.Unlock()
		if !ok {
			return errResult(cmd, fmt.Errorf("no UpdateBlock for (%d,%d,%d); run /setblock and wait",
				*c.BlockX, *c.BlockY, *c.BlockZ))
		}
		c.BlockRuntimeID = &id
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
	// Aim at the block centre before queueing: a vanilla client right-clicks
	// what its crosshair raycasts, and BDS re-validates reach/line-of-sight
	// against the PlayerAuthInput direction riding with the transaction.
	// A level pitch at a block below eye height raycasts past it and the host
	// silently ignores the interaction (measured 2026-12-10, BDS 1.26.33).
	eye := mgl32.Vec3{s.pos[0], s.pos[1] + 1.62, s.pos[2]}
	centre := mgl32.Vec3{float32(*c.BlockX) + 0.5, float32(*c.BlockY) + 0.5, float32(*c.BlockZ) + 0.5}
	dx, dy, dz := centre[0]-eye[0], centre[1]-eye[1], centre[2]-eye[2]
	s.yaw = float32(math.Atan2(-float64(dx), float64(dz)) * 180 / math.Pi)
	s.pitch = float32(-math.Atan2(float64(dy), math.Hypot(float64(dx), float64(dz))) * 180 / math.Pi)
	pos := s.pos
	pos[1] += s.jumpOffset // same value currentInputPosition() reports, lock already held
	hotbar := s.hotbarSlot
	gd := s.gd
	s.mu.Unlock()

	blockRuntimeID := uint32(0)
	if c.BlockRuntimeID != nil {
		blockRuntimeID = *c.BlockRuntimeID
	}
	held := s.heldItemForClick(c.HeldItem, byte(hotbar), gd)
	data := protocol.UseItemTransactionData{
		ActionType:      actionType,
		BlockPosition:   protocol.BlockPos{*c.BlockX, *c.BlockY, *c.BlockZ},
		BlockFace:       face,
		HotBarSlot:      int32(hotbar),
		HeldItem:        held,
		Position:        pos,
		ClickedPosition: mgl32.Vec3{0.5, 1.0, 0.5},
		BlockRuntimeID:  blockRuntimeID,
		TriggerType:     protocol.TriggerTypePlayerInput,
		ClientPrediction: protocol.ClientPredictionSuccess,
	}

	s.mu.Lock()
	s.pendingItemInteraction = &data
	s.mu.Unlock()
	return okResult(cmd, fmt.Sprintf("queued block click pos=(%d,%d,%d) face=%d action=%d",
		*c.BlockX, *c.BlockY, *c.BlockZ, face, actionType))
}

// heldItemForClick resolves the HeldItem for a block click: explicit held_item
// name wins; otherwise echo the hotbar slot's stack so BDS sees a valid item.
// Fallback to oak_planks (runtimeID 5) when the hotbar slot is empty or
// inventory has not been captured yet (Interact OpenInventory does not deliver
// the player's own InventoryContent).
func (s *session) heldItemForClick(name string, hotbar byte, gd minecraft.GameData) protocol.ItemInstance {
	if strings.TrimSpace(name) != "" {
		held, err := s.heldItemInstance(name, hotbar)
		if err == nil {
			return held
		}
	}
	s.mu.Lock()
	slot, ok := s.craft.slots[hotbar]
	var runtimeID int16
	found := false
	if ok && slot.Name != "" {
		for _, e := range gd.Items {
			if strings.EqualFold(e.Name, slot.Name) {
				runtimeID, found = e.RuntimeID, true
				break
			}
		}
	}
	s.mu.Unlock()
	if !found {
		// oak_planks runtimeID=5, stack network ID 0, count 1
		return protocol.ItemInstance{
			Stack: protocol.ItemStack{
				ItemType: protocol.ItemType{NetworkID: 5},
				Count:    1,
			},
		}
	}
	count := slot.Count
	if count == 0 {
		count = 1
	}
	return protocol.ItemInstance{
		StackNetworkID: slot.StackNetworkID,
		Stack: protocol.ItemStack{
			ItemType: protocol.ItemType{NetworkID: int32(runtimeID)},
			Count:    count,
		},
	}
}
