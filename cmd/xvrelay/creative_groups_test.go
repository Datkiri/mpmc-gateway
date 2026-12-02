package main

import (
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// runtimeIDsByName returns the target-era runtime ID of every item identifier.
func runtimeIDsByName(t *testing.T) map[string]int32 {
	t.Helper()
	items, err := blocktranslate.NativeItems()
	if err != nil {
		t.Fatalf("target item table: %v", err)
	}
	out := make(map[string]int32, len(items))
	for _, entry := range items {
		if _, seen := out[entry.Name]; !seen {
			out[entry.Name] = int32(entry.RuntimeID)
		}
	}
	return out
}

// TestFillCreativeGroupsGivesEveryItemATab is the regression for the empty creative
// screen: a 1.21.0 host sends a flat list, so the relay used to hand the 1.26.60
// client `Groups == nil` with every `GroupIndex == 0`. The client buckets items by
// group, so the whole grid rendered empty.
func TestFillCreativeGroupsGivesEveryItemATab(t *testing.T) {
	ids := runtimeIDsByName(t)
	logID, ok := ids["minecraft:oak_log"]
	if !ok {
		t.Fatal("minecraft:oak_log is absent from the target item table")
	}
	tableID, ok := ids["minecraft:crafting_table"]
	if !ok {
		t.Fatal("minecraft:crafting_table is absent from the target item table")
	}

	content := &packet.CreativeContent{
		Items: []protocol.CreativeItem{
			{CreativeItemNetworkID: 1, Item: protocol.ItemStack{
				ItemType: protocol.ItemType{NetworkID: logID}, Count: 1}},
			{CreativeItemNetworkID: 2, Item: protocol.ItemStack{
				ItemType: protocol.ItemType{NetworkID: tableID}, Count: 1}},
		},
	}

	fillCreativeGroups(content)

	if len(content.Groups) == 0 {
		t.Fatal("no creative groups were injected; the client would render an empty grid")
	}
	// The snapshot carries BOTH named tabs and unnamed sub-groups (vanilla uses the
	// latter as containers the UI never draws as a tab), so an empty name is normal.
	// What must hold is that the named tabs exist at all — otherwise the client has
	// nothing to put the grid under.
	named := 0
	for _, group := range content.Groups {
		if group.Name != "" {
			named++
		}
	}
	if named < 8 {
		t.Errorf("only %d of %d injected groups are named; the tab strip would be empty",
			named, len(content.Groups))
	}
	for i, item := range content.Items {
		if int(item.GroupIndex) >= len(content.Groups) {
			t.Errorf("item %d points at group %d, but only %d groups were sent",
				i, item.GroupIndex, len(content.Groups))
		}
	}
	// Both items exist in the target snapshot, so both must land in a real tab.
	// Group 0 is a legitimate destination, so compare against the snapshot rather
	// than assuming a non-zero index.
	inventory, err := blocktranslate.Creative()
	if err != nil {
		t.Fatal(err)
	}
	for i, item := range content.Items {
		want, ok := inventory.GroupIndexFor(item.Item.NetworkID, item.Item.MetadataValue)
		if !ok {
			t.Errorf("item %d (%d) has no group in the target snapshot", i, item.Item.NetworkID)
			continue
		}
		if item.GroupIndex != want {
			t.Errorf("item %d group = %d, want %d", i, item.GroupIndex, want)
		}
	}
}

// TestFillCreativeGroupsIsANoOpWhenTheHostSpeaksGroups makes sure a host that does
// provide a group table keeps it: replacing it would renumber every item against a
// different list.
func TestFillCreativeGroupsIsANoOpWhenTheHostSpeaksGroups(t *testing.T) {
	original := []protocol.CreativeGroup{{Category: 1, Name: "itemGroup.name.all"}}
	content := &packet.CreativeContent{
		Groups: original,
		Items: []protocol.CreativeItem{{Item: protocol.ItemStack{
			ItemType: protocol.ItemType{NetworkID: 1}, Count: 1}}},
	}

	fillCreativeGroups(content)

	if len(content.Groups) != 1 || content.Groups[0].Name != "itemGroup.name.all" {
		t.Fatalf("the host's own group table was replaced: %+v", content.Groups)
	}
	if content.Items[0].GroupIndex != 0 {
		t.Errorf("the host's group index was rewritten to %d", content.Items[0].GroupIndex)
	}
}

// TestFillCreativeGroupsIgnoresTheEmptyPlaceholder keeps the relay's H->C gate
// packet untouched: the host sends a 2-byte CreativeContent as "world data not
// ready", and attaching a group table to it would be meaningless.
func TestFillCreativeGroupsIgnoresTheEmptyPlaceholder(t *testing.T) {
	content := &packet.CreativeContent{}
	fillCreativeGroups(content)
	if len(content.Groups) != 0 {
		t.Fatalf("the empty placeholder gained %d groups", len(content.Groups))
	}
}
