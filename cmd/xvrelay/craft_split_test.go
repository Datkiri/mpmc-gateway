package main

// Pins the Shift+Click craft-many split and the response fold.
//
// The measured facts these tests encode (relay log 2026-12-02, BDS 1.21.0.03 / 685):
//
//	16-craft request  -> status 21 ConsumedTooMuchFromSlot, every time (~40 samples)
//	1-craft  request  -> status 0
//
// so one client request has to become N single-craft requests, and the N answers have
// to become ONE response under the client's own request ID.

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func newSplitSession() *session {
	return &session{splits: make(map[int32]*splitGroup), splitNext: -1500000000}
}

// TestSplitCraftRequestShape checks every member is exactly the shape the host accepts:
// one CraftRecipe(n=1), CraftResults(times=1), Consume(1), and 4 planks moved out of the
// created-output slot.
func TestSplitCraftRequestShape(t *testing.T) {
	s := newSplitSession()
	req := liveShiftClickRequest().Requests[0]

	alloc := func() int32 { s.splitNext++; return s.splitNext }
	members, ids, ok := splitCraftRequest(req, alloc)
	if !ok {
		t.Fatal("live 16-craft request was not expanded")
	}
	if len(members) != 16 {
		t.Fatalf("members = %d, want 16 (one per craft)", len(members))
	}
	if len(ids) != 16 {
		t.Fatalf("ids = %d, want 16", len(ids))
	}

	moved := 0
	for i, m := range members {
		if m.RequestID != ids[i] {
			t.Fatalf("member %d RequestID = %d, want %d", i, m.RequestID, ids[i])
		}
		var (
			crafts   int
			times    = -1
			consumed = -1
			out      = 0
		)
		for _, a := range m.Actions {
			switch v := a.(type) {
			case *protocol.CraftRecipeStackRequestAction:
				crafts++
				if v.NumberOfCrafts != 1 {
					t.Fatalf("member %d CraftRecipe n = %d, want 1", i, v.NumberOfCrafts)
				}
				if v.RecipeNetworkID != 745 {
					t.Fatalf("member %d recipe = %d, want 745", i, v.RecipeNetworkID)
				}
			case *protocol.CraftResultsDeprecatedStackRequestAction:
				times = int(v.TimesCrafted)
			case *protocol.ConsumeStackRequestAction:
				consumed = int(v.Count)
				if v.Source.Container.ContainerID != protocol.ContainerCraftingInput {
					t.Fatalf("member %d consumes from container %d, want the crafting grid",
						i, v.Source.Container.ContainerID)
				}
				if v.Source.Slot != 29 || v.Source.StackNetworkID != 166 {
					t.Fatalf("member %d consumes from slot %d net %d, want 29/166",
						i, v.Source.Slot, v.Source.StackNetworkID)
				}
			case *protocol.PlaceStackRequestAction:
				if v.Source.Container.ContainerID != protocol.ContainerCreatedOutput || v.Source.Slot != 50 {
					t.Fatalf("member %d places from ctr %d slot %d, want created output 50",
						i, v.Source.Container.ContainerID, v.Source.Slot)
				}
				out += int(v.Count)
			case *protocol.TakeStackRequestAction:
				t.Fatalf("member %d used Take; the client's own shape is Place", i)
			}
		}
		if crafts != 1 {
			t.Fatalf("member %d has %d CraftRecipe actions, want 1", i, crafts)
		}
		if times != 1 {
			t.Fatalf("member %d TimesCrafted = %d, want 1", i, times)
		}
		if consumed != 1 {
			t.Fatalf("member %d consumed %d, want 1", i, consumed)
		}
		if out != 4 {
			t.Fatalf("member %d moved %d planks out, want 4", i, out)
		}
		moved += out
	}
	// The client asked to move 62 + 2 = 64 planks; the split must move exactly that.
	if moved != 64 {
		t.Fatalf("total moved = %d, want 64", moved)
	}
	// Destinations must follow the client's own order: 62 into slot 14 first, then 2
	// into slot 15.
	last := members[len(members)-1]
	var slots []byte
	for _, a := range last.Actions {
		if p, ok := a.(*protocol.PlaceStackRequestAction); ok {
			slots = append(slots, p.Destination.Slot)
		}
	}
	// 15 members x 4 = 60 planks fill slot 14 up to its predicted 62, so the 16th member
	// places 2 into slot 14 and its last 2 into slot 15.
	if len(slots) != 2 || slots[0] != 14 || slots[1] != 15 {
		t.Fatalf("last member places into %v, want [14 15]", slots)
	}
}

// TestSplitLeavesSingleCraftAlone: a request the host already accepts must not change.
func TestSplitLeavesSingleCraftAlone(t *testing.T) {
	s := newSplitSession()
	req := liveShiftClickRequest().Requests[0]
	for _, a := range req.Actions {
		if c, ok := a.(*protocol.CraftRecipeStackRequestAction); ok {
			c.NumberOfCrafts = 1
		}
	}
	if _, _, ok := splitCraftRequest(req, func() int32 { s.splitNext++; return s.splitNext }); ok {
		t.Fatal("a single craft was expanded; it must be forwarded untouched")
	}
}

// TestSplitRequiresOutputMove: without a created-output move there is nothing to split
// per craft, so the request must fall through to the old path instead of being guessed.
func TestSplitRequiresOutputMove(t *testing.T) {
	s := newSplitSession()
	req := liveShiftClickRequest().Requests[0]
	kept := make([]protocol.StackRequestAction, 0, len(req.Actions))
	for _, a := range req.Actions {
		switch a.(type) {
		case *protocol.PlaceStackRequestAction, *protocol.TakeStackRequestAction:
			continue
		}
		kept = append(kept, a)
	}
	req.Actions = kept
	if _, _, ok := splitCraftRequest(req, func() int32 { s.splitNext++; return s.splitNext }); ok {
		t.Fatal("expanded a request with no output move")
	}
}

// TestSplitTakeUsesOwnRequestID pins the placeholder stack id of a Take out of the
// created output. The live client sent `req=-361 ... net=-361`, i.e. the request id
// itself; a negated (positive) id names a stack the host does not have and the host
// kills the session instead of answering.
func TestSplitTakeUsesOwnRequestID(t *testing.T) {
	s := newSplitSession()
	take := &protocol.TakeStackRequestAction{}
	take.Count = 8
	take.Source = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerCreatedOutput},
		Slot:      50,
	}
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerCursor},
		Slot:      0,
	}
	req := protocol.ItemStackRequest{
		RequestID: -400,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftRecipeStackRequestAction{RecipeNetworkID: 745, NumberOfCrafts: 2},
			&protocol.CraftResultsDeprecatedStackRequestAction{
				ResultItems:  []protocol.StackRequestItem{{Identifier: "minecraft:oak_planks", Count: 4}},
				TimesCrafted: 1,
			},
			&protocol.ConsumeStackRequestAction{DestroyStackRequestAction: protocol.DestroyStackRequestAction{
				Count: 2,
				Source: protocol.StackRequestSlotInfo{
					Container: protocol.FullContainerName{ContainerID: protocol.ContainerCraftingInput},
					Slot:      32,
				},
			}},
			take,
		},
	}
	alloc := func() int32 { s.splitNext++; return s.splitNext }
	members, ids, ok := splitCraftRequest(req, alloc)
	if !ok || len(members) != 2 {
		t.Fatalf("expanded=%v members=%d, want 2", ok, len(members))
	}
	for i, m := range members {
		for _, a := range m.Actions {
			if tk, ok := a.(*protocol.TakeStackRequestAction); ok {
				if tk.Source.StackNetworkID != ids[i] {
					t.Fatalf("member %d Take source net = %d, want its own request id %d",
						i, tk.Source.StackNetworkID, ids[i])
				}
				if tk.Source.StackNetworkID >= 0 {
					t.Fatalf("member %d Take source net is not negative: %d", i, tk.Source.StackNetworkID)
				}
			}
		}
	}
}

// TestFoldSplitResponses merges N member answers into ONE response under the client's
// original request ID, keeps a foreign response untouched, and only emits the merged
// answer once every member has been seen.
func TestFoldSplitResponses(t *testing.T) {
	s := newSplitSession()
	s.registerSplit(-81, []int32{-1500000001, -1500000002, -1500000003})

	foreign := protocol.ItemStackResponse{Status: 0, RequestID: -82}
	resp := func(id int32, status uint8, slot byte, net int32) protocol.ItemStackResponse {
		return protocol.ItemStackResponse{
			Status:    status,
			RequestID: id,
			ContainerInfo: []protocol.StackResponseContainerInfo{{
				Container: protocol.FullContainerName{ContainerID: protocol.ContainerCombinedHotBarAndInventory},
				SlotInfo:  []protocol.StackResponseSlotInfo{{Slot: slot, Count: 4, StackNetworkID: net}},
			}},
		}
	}

	// First packet: the foreign answer plus two of the three members.
	pk := &packet.ItemStackResponse{Responses: []protocol.ItemStackResponse{
		foreign,
		resp(-1500000001, 0, 14, 900),
		resp(-1500000002, 0, 15, 901),
	}}
	folded, changed := s.foldSplitResponses(pk)
	if !changed {
		t.Fatal("two member answers did not count as a change")
	}
	if len(folded.Responses) != 1 || folded.Responses[0].RequestID != -82 {
		t.Fatalf("folded = %+v, want only the foreign response", folded.Responses)
	}
	// The members must NOT have reached the client.
	for _, r := range folded.Responses {
		if r.RequestID < -1000000000 {
			t.Fatalf("member answer %d leaked to the client", r.RequestID)
		}
	}

	// Second packet: the last member completes the group.
	pk2 := &packet.ItemStackResponse{Responses: []protocol.ItemStackResponse{
		resp(-1500000003, 0, 14, 902),
	}}
	folded2, changed := s.foldSplitResponses(pk2)
	if !changed {
		t.Fatal("completing member did not count as a change")
	}
	if len(folded2.Responses) != 1 {
		t.Fatalf("responses = %d, want 1 merged answer", len(folded2.Responses))
	}
	got := folded2.Responses[0]
	if got.RequestID != -81 {
		t.Fatalf("merged RequestID = %d, want the client's -81", got.RequestID)
	}
	if got.Status != 0 {
		t.Fatalf("merged Status = %d, want 0", got.Status)
	}
	if len(got.ContainerInfo) != 1 {
		t.Fatalf("containers = %d, want 1", len(got.ContainerInfo))
	}
	// Both slots must survive: slot 14 keeps the LAST write (902), slot 15 keeps 901.
	seen := map[byte]int32{}
	for _, si := range got.ContainerInfo[0].SlotInfo {
		seen[si.Slot] = si.StackNetworkID
	}
	if seen[14] != 902 || seen[15] != 901 {
		t.Fatalf("merged slots = %v, want {14:902 15:901}", seen)
	}
	// The group must be gone, so a late duplicate answer passes through instead of
	// resurrecting it.
	if _, ok := s.splits[-81]; ok {
		t.Fatal("completed group was not released")
	}
}

// TestFoldErrorWins: if any member fails, the client must see the failure so it reverts
// its prediction instead of trusting a half-applied craft.
func TestFoldErrorWins(t *testing.T) {
	s := newSplitSession()
	s.registerSplit(-90, []int32{-1, -2})
	folded, _ := s.foldSplitResponses(&packet.ItemStackResponse{Responses: []protocol.ItemStackResponse{
		{Status: 0, RequestID: -1},
	}})
	if len(folded.Responses) != 0 {
		t.Fatalf("half a group was emitted: %+v", folded.Responses)
	}
	folded, _ = s.foldSplitResponses(&packet.ItemStackResponse{Responses: []protocol.ItemStackResponse{
		{Status: 21, RequestID: -2},
	}})
	if len(folded.Responses) != 1 || folded.Responses[0].Status != 21 {
		t.Fatalf("folded = %+v, want one status-21 answer", folded.Responses)
	}
}

// TestSplitAuthInputQueuesMembers pins the CARRIER of the extra members.
//
// ★ The first implementation sent members 2..N in a standalone ItemStackRequest packet,
// which is the one form a 685 host kills outright (see stack_requests.go, "a 1.21.0 host
// kills the standalone form"). Measured 2026-12-02: with that version the relay logged
// `requests=1` and the session died. The members must ride on the client's own following
// PlayerAuthInput ticks instead, one per tick.
func TestSplitAuthInputQueuesMembers(t *testing.T) {
	s := newSplitSession()
	req := liveShiftClickRequest().Requests[0]
	for _, a := range req.Actions {
		if c, ok := a.(*protocol.CraftRecipeStackRequestAction); ok {
			c.NumberOfCrafts = 4
		}
	}
	pk := &packet.PlayerAuthInput{Tick: 500}
	pk.ItemStackRequest = protocol.Option(req)

	out, n, drop := s.splitMultiCraft(pk)
	if drop {
		t.Fatal("a PlayerAuthInput tick must be rewritten, not dropped")
	}
	if n != 4 {
		t.Fatalf("splitMultiCraft reported %d members, want 4", n)
	}
	pai, ok := out.(*packet.PlayerAuthInput)
	if !ok {
		t.Fatalf("splitMultiCraft returned %T, want *packet.PlayerAuthInput", out)
	}
	first, ok := pai.ItemStackRequest.Value()
	if !ok {
		t.Fatal("the client's own tick lost its request; member 1 must keep it")
	}
	if first.RequestID == req.RequestID {
		t.Fatal("member 1 kept the client's request id; it needs its own")
	}
	if len(s.splitPending) != 3 {
		t.Fatalf("queued %d members, want 3", len(s.splitPending))
	}
	if pai.Tick != 500 {
		t.Fatalf("the client's tick was rewritten to %d; it must stay 500", pai.Tick)
	}
}

// TestStandaloneCraftBatchIsDropped: a standalone ItemStackRequest whose members were
// queued must NOT be forwarded as an empty batch. BDS 1.26.60 answers that with
// PACKET_VIOLATION packetID=144 "expected a valid ItemStackRequestId" (2026-12-04).
func TestStandaloneCraftBatchIsDropped(t *testing.T) {
	s := newSplitSession()
	multi := liveShiftClickRequest()
	for _, a := range multi.Requests[0].Actions {
		if c, ok := a.(*protocol.CraftRecipeStackRequestAction); ok {
			c.NumberOfCrafts = 4
		}
	}
	pk := &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{multi.Requests[0]}}
	out, n, drop := s.splitMultiCraft(pk)
	if !drop {
		t.Fatal("a fully expanded standalone batch must be marked for dropping")
	}
	if out != nil {
		t.Fatalf("dropped batch returned %T, want nil", out)
	}
	// The standalone path reports expanded REQUESTS (1), not expanded members (4).
	if n != 1 {
		t.Fatalf("reported %d expanded requests, want 1", n)
	}
	if len(s.splitPending) != 4 {
		t.Fatalf("queued %d members, want 4", len(s.splitPending))
	}
}

// TestPendingMembersRideOnClientTicks: each following tick carries exactly one member,
// a tick that already has a request is left alone, and the queue drains.
func TestPendingMembersRideOnClientTicks(t *testing.T) {
	s := newSplitSession()
	for i := 0; i < 3; i++ {
		s.splitPending = append(s.splitPending, protocol.ItemStackRequest{RequestID: int32(-100 - i)})
	}
	// A tick that already carries the client's own request must not be hijacked.
	busy := &packet.PlayerAuthInput{Tick: 1}
	busy.ItemStackRequest = protocol.Option(protocol.ItemStackRequest{RequestID: -1})
	if _, attached := s.attachPendingCraft(busy); attached {
		t.Fatal("a tick that already carries a request was hijacked")
	}
	if len(s.splitPending) != 3 {
		t.Fatalf("the queue moved while a busy tick was seen: %d left", len(s.splitPending))
	}
	for i := 0; i < 3; i++ {
		next := &packet.PlayerAuthInput{Tick: uint64(10 + i)}
		out, attached := s.attachPendingCraft(next)
		if !attached {
			t.Fatalf("tick %d: no member attached", i)
		}
		got, ok := out.(*packet.PlayerAuthInput).ItemStackRequest.Value()
		if !ok {
			t.Fatalf("tick %d: attached no request", i)
		}
		if got.RequestID != int32(-100-i) {
			t.Fatalf("tick %d carried request %d, want %d", i, got.RequestID, -100-i)
		}
	}
	if len(s.splitPending) != 0 {
		t.Fatalf("queue not drained: %d left", len(s.splitPending))
	}
	if _, attached := s.attachPendingCraft(&packet.PlayerAuthInput{Tick: 99}); attached {
		t.Fatal("attached a member from an empty queue")
	}
}
