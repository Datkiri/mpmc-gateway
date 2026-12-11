package main

// Shift+Click craft-many for a 685 host: expand ONE client request into N single-craft
// requests, then fold the N answers back into ONE response.
//
// ── What is measured ─────────────────────────────────────────────────────────────
//
// A real 1.26.60 client shift-clicking the crafting output sends, in one request:
//
//	CraftRecipe(id=745 n=16)
//	CraftResults(times=16, results=[minecraft:oak_planks x4])
//	Consume(n=16 ctr=13 slot=31 net=445)
//	Place(n=40 ctr=60 slot=50 -> ctr=12 slot=17)
//	Place(n=24 ctr=60 slot=50 -> ctr=12 slot=8)
//
// The 1.21.0.03 host answers `status=21 ConsumedTooMuchFromSlot`, and the three requests
// that follow in the same batch cascade into `status=49` because they name stacks the
// failed request never created. The SAME host answers a single craft of the same recipe
// with `status=0` (relay log 20:36:09):
//
//	CraftRecipe(id=745 n=1) CraftResults(times=1,[planks x4])
//	Consume(n=1 ctr=13 slot=31 net=445)
//	Take(n=4 ctr=60 slot=50 net=-361 -> ctr=59 slot=0)
//
// ── Why the count cannot simply be forwarded ─────────────────────────────────────
//
// Protocol 685 has no `NumberOfCrafts` on CraftRecipeStackRequestAction (verified against
// gophertunnel v1.38.0, whose CurrentProtocol IS 685). The only count-shaped field left
// is CraftResultsDeprecatedStackRequestAction.TimesCrafted, and moving the count there
// does NOT help: the 685 encoder writes that byte faithfully (pinned by
// TestRewriteCountSurvives685Wire, which round-trips 16 through the real codec), the
// relay's audit confirms `times=16` on the host-bound packet, and the host still answers
// 21. Status 21 sits in the "expected consumed item" cluster (18..27), i.e. the host
// compares the client's Consume against what ONE craft of the recipe needs. A 16-craft
// request is therefore inexpressible at 685, not merely mis-encoded.
//
// ── The fix ──────────────────────────────────────────────────────────────────────
//
// Emit N requests, each of which is byte-for-byte the shape the host is measured to
// accept: one CraftRecipe, CraftResults(times=1), Consume(1), and the output move split
// per craft. This is correct under BOTH surviving readings of the host's rule:
//
//	H1a  it consumes one item per grid cell it uses  -> every split has Consume(1)
//	H1b  it performs exactly one craft per request   -> every split is one craft
//
// Splitting also cannot over-craft: the number of splits IS the client's own count.
//
// ★ The response must be folded back. The client asked ONE question and its prediction
// covers all N crafts; N responses carrying N different request IDs would be discarded
// as unknown and the client would keep its own (now wrong) prediction. So the members are
// swallowed and ONE response is emitted under the client's original ID, carrying the
// merged final state of every slot any member touched.

import (
	"log/slog"
	"sync/atomic"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// craftSplitLogged caps the per-process log line so a long shift-click session does not
// bury the rest of the log.
var craftSplitLogged atomic.Int64

// splitMultiCraft expands every multi-craft request in the packet, in place.
//
// Returns the packet to send (nil when the original must be DROPPED entirely), how many
// requests were expanded, and that drop flag. A standalone ItemStackRequest is swallowed:
// its members are queued onto client ticks, so writing the emptied batch would only send
// a packet with zero requests. A 685 host tolerates that, but BDS 1.26.60 rejects it with
// PACKET_VIOLATION packetID=144 "expected a valid ItemStackRequestId" (measured 2026-12-04,
// wire payload was exactly one 0x00 byte = a zero-length request slice).
func (s *session) splitMultiCraft(pk packet.Packet) (packet.Packet, int, bool) {
	alloc := func() int32 {
		s.splitMu.Lock()
		s.splitNext++
		id := s.splitNext
		s.splitMu.Unlock()
		return id
	}
	switch p := pk.(type) {
	case *packet.ItemStackRequest:
		// A standalone ItemStackRequest is the one carrier a 685 host kills outright, so
		// there is no point splitting one INTO standalone packets. Swallow the whole batch
		// and let every member ride on the next client ticks instead. Never write an
		// emptied batch: BDS 1.26.60 treats a zero-length request slice as a violation.
		expanded := 0
		var queued []protocol.ItemStackRequest
		for _, req := range p.Requests {
			members, ids, ok := splitCraftRequest(req, alloc)
			if !ok {
				queued = append(queued, req)
				continue
			}
			s.registerSplit(req.RequestID, ids)
			queued = append(queued, members...)
			expanded++
		}
		if expanded == 0 {
			return pk, 0, false
		}
		s.splitMu.Lock()
		s.splitPending = append(s.splitPending, queued...)
		s.splitMu.Unlock()
		return nil, expanded, true
	case *packet.PlayerAuthInput:
		req, ok := p.ItemStackRequest.Value()
		if !ok {
			return pk, 0, false
		}
		members, ids, ok := splitCraftRequest(req, alloc)
		if !ok {
			return pk, 0, false
		}
		s.registerSplit(req.RequestID, ids)
		// The first member keeps the client's own tick; the rest queue up and are attached
		// to the following ticks by attachPendingCraft.
		p.ItemStackRequest = protocol.Option(members[0])
		s.splitMu.Lock()
		s.splitPending = append(s.splitPending, members[1:]...)
		s.splitMu.Unlock()
		return p, len(members), false
	}
	return pk, 0, false
}

// attachPendingCraft puts one queued split member into this client tick, if the tick has
// no request of its own.
//
// One member per tick, not all at once: the client sends PlayerAuthInput at 20 Hz, so N
// members are delivered over N/20 s in the exact carrier the host accepts, with the
// client's own Tick values. A tick that already carries a request is left alone — the
// client's own request takes priority and the queue simply waits for the next tick.
func (s *session) attachPendingCraft(pk packet.Packet) (packet.Packet, bool) {
	p, ok := pk.(*packet.PlayerAuthInput)
	if !ok {
		return pk, false
	}
	if _, busy := p.ItemStackRequest.Value(); busy {
		return pk, false
	}
	s.splitMu.Lock()
	if len(s.splitPending) == 0 {
		s.splitMu.Unlock()
		return pk, false
	}
	next := s.splitPending[0]
	s.splitPending = s.splitPending[1:]
	remaining := len(s.splitPending)
	s.splitMu.Unlock()
	p.ItemStackRequest = protocol.Option(next)
	if craftSplitLogged.Add(1) <= 200 {
		slog.Info("xvrelay: split craft member attached to a client tick",
			"request", next.RequestID, "remaining", remaining)
	}
	return p, true
}

// splitSlotKey identifies one slot inside one container.
type splitSlotKey struct {
	container byte
	slot      byte
}

// splitGroup accumulates the host's answers to the members of one expanded request.
type splitGroup struct {
	origID   int32
	members  map[int32]struct{}
	seen     int
	status   uint8
	statusAt bool
	slots    map[splitSlotKey]protocol.StackResponseSlotInfo
	names    map[splitSlotKey]protocol.FullContainerName
	order    []splitSlotKey
}

// splitCraftRequest expands one multi-craft request into N single-craft requests.
//
// It returns the replacement list and true when the request was expanded. A request that
// does not need expanding (no CraftRecipe with a count above 1, or no per-craft output to
// move) is returned untouched with false, so every path that is not broken keeps behaving
// exactly as before.
func splitCraftRequest(req protocol.ItemStackRequest, alloc func() int32) ([]protocol.ItemStackRequest, []int32, bool) {
	var (
		craft    *protocol.CraftRecipeStackRequestAction
		results  *protocol.CraftResultsDeprecatedStackRequestAction
		consume  *protocol.ConsumeStackRequestAction
		outputs  []protocol.StackRequestAction
		craftIdx = -1
	)
	for i, a := range req.Actions {
		switch v := a.(type) {
		case *protocol.CraftRecipeStackRequestAction:
			// Only the first craft action is expanded; a request that batches several
			// crafts is left alone rather than guessing how to interleave them.
			if craft != nil {
				return nil, nil, false
			}
			craft, craftIdx = v, i
		case *protocol.CraftResultsDeprecatedStackRequestAction:
			results = v
		case *protocol.ConsumeStackRequestAction:
			consume = v
		case *protocol.PlaceStackRequestAction:
			if v.Source.Container.ContainerID == protocol.ContainerCreatedOutput {
				outputs = append(outputs, v)
			}
		case *protocol.TakeStackRequestAction:
			if v.Source.Container.ContainerID == protocol.ContainerCreatedOutput {
				outputs = append(outputs, v)
			}
		}
	}
	if craft == nil || craftIdx < 0 || craft.NumberOfCrafts <= 1 || len(outputs) == 0 {
		return nil, nil, false
	}
	n := int(craft.NumberOfCrafts)
	if n > 64 {
		// A sane ceiling: 64 crafts is already a full stack of most recipes, and an
		// absurd count would turn one bad request into a packet flood.
		n = 64
	}

	// The per-craft output is the total the client moves divided by the crafts it asked
	// for. Using the client's own numbers keeps the split self-consistent: N crafts x
	// perCraft must equal what the client intended to move.
	total := 0
	for _, a := range outputs {
		switch v := a.(type) {
		case *protocol.PlaceStackRequestAction:
			total += int(v.Count)
		case *protocol.TakeStackRequestAction:
			total += int(v.Count)
		}
	}
	perCraft := total / n
	if perCraft <= 0 {
		return nil, nil, false
	}

	// Destination queue: the client's own output actions, in order, with the room each
	// one still has. A craft's perCraft items are drawn from the front, so the items land
	// in exactly the slots the client predicted, in the same order.
	type dest struct {
		container protocol.FullContainerName
		slot      byte
		room      int
		useTake   bool
	}
	queue := make([]dest, 0, len(outputs))
	for _, a := range outputs {
		switch v := a.(type) {
		case *protocol.PlaceStackRequestAction:
			queue = append(queue, dest{v.Destination.Container, v.Destination.Slot, int(v.Count), false})
		case *protocol.TakeStackRequestAction:
			queue = append(queue, dest{v.Destination.Container, v.Destination.Slot, int(v.Count), true})
		}
	}

	members := make([]int32, 0, n)
	out := make([]protocol.ItemStackRequest, 0, n)
	qi := 0
	for i := 0; i < n; i++ {
		id := alloc()
		members = append(members, id)
		actions := make([]protocol.StackRequestAction, 0, 6)
		actions = append(actions, &protocol.CraftRecipeStackRequestAction{
			RecipeNetworkID: craft.RecipeNetworkID,
			NumberOfCrafts:  1,
		})
		if results != nil {
			cp := *results
			cp.TimesCrafted = 1
			actions = append(actions, &cp)
		}
		if consume != nil {
			cp := *consume
			cp.Count = 1
			actions = append(actions, &cp)
		}
		remaining := perCraft
		for remaining > 0 && qi < len(queue) {
			d := &queue[qi]
			take := remaining
			if take > d.room {
				take = d.room
			}
			if d.useTake {
				t := &protocol.TakeStackRequestAction{}
				t.Count = byte(take)
				t.Source = protocol.StackRequestSlotInfo{
					Container: protocol.FullContainerName{ContainerID: protocol.ContainerCreatedOutput},
					Slot:      50,
					// The placeholder a client uses for "the stack this request creates"
					// is the request ID ITSELF, which is negative (live client:
					// `req=-361 ... net=-361`). Negating it would name a positive stack
					// id the host does not have, and the host kills the session.
					StackNetworkID: id,
				}
				t.Destination = protocol.StackRequestSlotInfo{Container: d.container, Slot: d.slot}
				actions = append(actions, t)
			} else {
				p := &protocol.PlaceStackRequestAction{}
				p.Count = byte(take)
				p.Source = protocol.StackRequestSlotInfo{
					Container: protocol.FullContainerName{ContainerID: protocol.ContainerCreatedOutput},
					Slot:      50,
				}
				p.Destination = protocol.StackRequestSlotInfo{Container: d.container, Slot: d.slot}
				actions = append(actions, p)
			}
			d.room -= take
			remaining -= take
			if d.room == 0 {
				qi++
			}
		}
		if remaining > 0 {
			// The client's own destinations ran out: do not invent one, leave the
			// request unexpanded so the failure stays observable and reversible.
			return nil, nil, false
		}
		out = append(out, protocol.ItemStackRequest{
			RequestID:   id,
			Actions:     actions,
			FilterCause: req.FilterCause,
		})
	}
	return out, members, true
}

// registerSplit records the members of an expanded request so the answers can be folded.
func (s *session) registerSplit(origID int32, members []int32) {
	g := &splitGroup{
		origID:  origID,
		members: make(map[int32]struct{}, len(members)),
		slots:   make(map[splitSlotKey]protocol.StackResponseSlotInfo, 8),
		names:   make(map[splitSlotKey]protocol.FullContainerName, 8),
	}
	for _, m := range members {
		g.members[m] = struct{}{}
	}
	s.splitMu.Lock()
	s.splits[origID] = g
	s.splitMu.Unlock()
}

// foldSplitResponses consumes the host answers that belong to expanded requests and
// returns the packets that should reach the client instead.
//
// Responses for request IDs the relay did not create are passed through untouched, in
// their original order, so nothing else on the session changes behaviour.
func (s *session) foldSplitResponses(pk *packet.ItemStackResponse) (*packet.ItemStackResponse, bool) {
	var (
		passThrough []protocol.ItemStackResponse
		completed   []*splitGroup
	)
	s.splitMu.Lock()
	for _, r := range pk.Responses {
		g := s.groupForMember(r.RequestID)
		if g == nil {
			passThrough = append(passThrough, r)
			continue
		}
		g.seen++
		if !g.statusAt || (r.Status != 0 && g.status == 0) {
			g.status = r.Status
			g.statusAt = true
		}
		for _, ci := range r.ContainerInfo {
			for _, si := range ci.SlotInfo {
				k := splitSlotKey{ci.Container.ContainerID, si.Slot}
				if _, ok := g.slots[k]; !ok {
					g.order = append(g.order, k)
				}
				g.slots[k] = si
				g.names[k] = ci.Container
			}
		}
		if g.seen >= len(g.members) {
			completed = append(completed, g)
		}
	}
	for _, g := range completed {
		delete(s.splits, g.origID)
	}
	s.splitMu.Unlock()

	if len(completed) == 0 && len(passThrough) == len(pk.Responses) {
		return pk, false
	}

	out := make([]protocol.ItemStackResponse, 0, len(passThrough)+len(completed))
	out = append(out, passThrough...)
	for _, g := range completed {
		resp := protocol.ItemStackResponse{Status: g.status, RequestID: g.origID}
		byContainer := make(map[byte]int, 4)
		for _, k := range g.order {
			idx, ok := byContainer[k.container]
			if !ok {
				idx = len(resp.ContainerInfo)
				byContainer[k.container] = idx
				resp.ContainerInfo = append(resp.ContainerInfo, protocol.StackResponseContainerInfo{
					Container: g.names[k],
				})
			}
			resp.ContainerInfo[idx].SlotInfo = append(resp.ContainerInfo[idx].SlotInfo, g.slots[k])
		}
		out = append(out, resp)
	}
	return &packet.ItemStackResponse{Responses: out}, true
}

// groupForMember returns the open group a member request id belongs to. Caller holds splitMu.
func (s *session) groupForMember(id int32) *splitGroup {
	for _, g := range s.splits {
		if _, ok := g.members[id]; ok {
			return g
		}
	}
	return nil
}
