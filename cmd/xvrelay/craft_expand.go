package main

// Multi-craft count fix: 1.26.60 → 685.
//
// ── The symptom (measured live, 2026-12-02 19:42) ─────────────────────────────────
//
// Shift+Click on the crafting output does nothing. The client sends, in ONE request:
//
//	CraftRecipe(id=745 n=16)            <- 16 crafts
//	CraftResults(times=1 [oak_planks x4])
//	Consume(n=16 ctr=13 slot=29)        <- 16 logs out of the crafting grid
//	Place(n=62 ctr=60 slot=50 -> ctr=12 slot=14)
//	Place(n=2  ctr=60 slot=50 -> ctr=12 slot=15)
//
// and the host answers `status=21 ConsumedTooMuchFromSlot` (the requests that follow
// in the same batch then cascade into `status=49 FailedToValidateSrcSlot`, because
// they reference stacks the failed request never created).
//
// ── Why ──────────────────────────────────────────────────────────────────────────
//
// Protocol 685 has NO count on CraftRecipeStackRequestAction. Verified in
// gophertunnel@v1.38.0 (the release whose CurrentProtocol IS 685),
// minecraft/protocol/item_stack.go:409-411:
//
//	func (a *CraftRecipeStackRequestAction) Marshal(r IO) {
//		r.Varuint32(&a.RecipeNetworkID)
//	}
//
// `NumberOfCrafts` was introduced in v1.39.0 (686) and kept by every later version.
// So when the adapter encodes a 16-craft request for a 1.21.0 host the count is not
// on the wire at all. The host validates the request as a SINGLE craft, then compares
// the client's `Consume(16)` against a grid slot that one craft left with 15 items —
// "consumed too much from slot". A one-at-a-time craft works; Shift+Click cannot.
//
// ── The fix ──────────────────────────────────────────────────────────────────────
//
// 685 still has a count on the request, just not on that action:
// CraftResultsDeprecatedStackRequestAction carries `TimesCrafted uint8` and sits
// immediately after CraftRecipe in every craft the vanilla client sends. It is the
// only field in this request shape that can express "how many".
//
// So the rewrite is deliberately minimal — it moves the count into that field and
// changes NOTHING else:
//
//	CraftResults(times=1)  ->  CraftResults(times=16)
//
// Every other action (the Consume count, both Places) already describes the
// 16-craft outcome correctly, and they are the client's own prediction of the
// result, so they must be forwarded untouched.
//
// ★ Why not convert to AutoCraftRecipe. That was the first attempt, and it was
// wrong in two ways. (1) It is a different path: at 685 AutoCraftRecipe means
// "take the ingredients out of the inventory and craft", while a Shift+Click craft
// has them sitting in the GRID, so the host would find nothing to consume.
// (2) It drops the client's Consume/Place actions, which are the client's
// prediction of the outcome; a host that then performs its own placement leaves the
// client's inventory model desynced. Measured with the bot client the same day:
// `AutoCraft(id=745 n=1 ings=1)` against this host answers status=7
// InvalidCraftRequest, while the CraftRecipe shape is accepted for n=1 — i.e. the
// shape kept here is the one already known to work, with only the count added.
//
// Requests with n <= 1 are left completely untouched: single crafts already work,
// and rewriting them would change a path that is not broken.

import (
	"sync/atomic"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// craftRewriteLogged caps the per-session log line so a long shift-click session does
// not bury the rest of the log.
var craftRewriteLogged atomic.Int64

// rewriteMultiCraft applies the count fix to whichever carrier holds the request.
// 1.26.60 nests it in PlayerAuthInput; older clients send it standalone.
func rewriteMultiCraft(pk packet.Packet) (packet.Packet, int) {
	switch p := pk.(type) {
	case *packet.ItemStackRequest:
		if n := rewriteRequestList(p.Requests); n > 0 {
			return p, n
		}
	case *packet.PlayerAuthInput:
		// The nested field is ONE request, not a batch: at 685 bit 36 carries a bare
		// ItemStackRequest (see marshalPlayerAuthInput), so there is no list here.
		req, ok := p.ItemStackRequest.Value()
		if !ok {
			return pk, 0
		}
		if n := rewriteOneRequest(&req); n > 0 {
			p.ItemStackRequest = protocol.Option(req)
			return p, n
		}
	}
	return pk, 0
}

func rewriteRequestList(reqs []protocol.ItemStackRequest) int {
	total := 0
	for i := range reqs {
		total += rewriteOneRequest(&reqs[i])
	}
	return total
}

// rewriteOneRequest returns 1 when it moved a multi-craft count into CraftResults.
func rewriteOneRequest(req *protocol.ItemStackRequest) int {
	for i, a := range req.Actions {
		craft, ok := a.(*protocol.CraftRecipeStackRequestAction)
		if !ok || craft.NumberOfCrafts <= 1 {
			continue
		}
		// CraftResults follows CraftRecipe immediately in the vanilla client's
		// action list. Stop at the next CraftRecipe so a malformed or batched list
		// can never borrow the wrong result record.
		for j := i + 1; j < len(req.Actions); j++ {
			switch next := req.Actions[j].(type) {
			case *protocol.CraftResultsDeprecatedStackRequestAction:
				if next.TimesCrafted == craft.NumberOfCrafts {
					return 0
				}
				next.TimesCrafted = craft.NumberOfCrafts
				return 1
			case *protocol.CraftRecipeStackRequestAction:
				return 0
			}
		}
		// No CraftResults to carry the count: leave the request alone rather than
		// invent an action the client never sent.
		return 0
	}
	return 0
}
