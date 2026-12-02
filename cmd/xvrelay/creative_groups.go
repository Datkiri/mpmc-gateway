package main

import (
	"log/slog"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// fillCreativeGroups gives a modern client the group table its creative screen
// needs to lay items out.
//
// ★ The bug this fixes (measured 2026-11-25, 1.21.0 host → 1.26.60 client): the
// creative screen showed its category tab strip over a COMPLETELY EMPTY grid. The
// items were on the wire — the relay logged `CreativeContent=1` and the client
// received it — but the host protocol has no notion of creative groups: the 685
// wire carries a flat list and `marshalCreativeContent` sets `Groups = nil` with
// every `GroupIndex = 0`. A 1.26.60 client buckets items into tabs through
// `CreativeContent.Groups` + `CreativeItem.GroupIndex`, so with no groups every
// item points at a tab that does not exist and nothing is drawn.
//
// The same flat-vs-grouped mismatch is why the host's list cannot simply be
// forwarded: `GroupIndex` has to be resolved against the TARGET-era snapshot, not
// the host's. blocktranslate.Creative holds that snapshot.
//
// A client on a protocol that has no groups is unaffected: the pinned codecs
// write only `Items` and ignore `Groups` entirely.
func fillCreativeGroups(pk packet.Packet) {
	content, ok := pk.(*packet.CreativeContent)
	if !ok || len(content.Items) == 0 || len(content.Groups) > 0 {
		// Nothing to do: not creative content, an empty list (the host's "world data
		// not ready" placeholder), or a host that already speaks groups.
		return
	}
	inventory, err := blocktranslate.Creative()
	if err != nil {
		slog.Warn("xvrelay: creative group table unavailable — the client will show an empty creative grid",
			"error", err)
		return
	}

	content.Groups = inventory.Groups
	assigned := 0
	for i := range content.Items {
		item := &content.Items[i]
		if index, ok := inventory.GroupIndexFor(item.Item.NetworkID, item.Item.MetadataValue); ok {
			item.GroupIndex = index
			assigned++
		}
	}
	slog.Info("xvrelay: ★ creative groups injected",
		"groups", len(content.Groups), "items", len(content.Items), "assigned", assigned,
		"unassigned", len(content.Items)-assigned)
}
