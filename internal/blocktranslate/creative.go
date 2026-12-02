package blocktranslate

import (
	"fmt"
	"sync"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	v2225 "github.com/shawtymarco/go-multiversion/data/v2225"
)

// CreativeInventory is the grouped creative inventory a modern client expects.
//
// ★ Why the relay has to build this at all: the 1.21.0 host (protocol 685) sends a
// FLAT creative list — `data/v685.CreativeItem` has only Name/Meta/NBT, there is no
// group field on the wire and no group table in the packet. A 1.26.60 client, on the
// other hand, buckets every creative item into a category tab through
// `CreativeContent.Groups` + `CreativeItem.GroupIndex`.
//
// The pinned adapter reproduces the host faithfully, so it sends
// `Groups == nil` with every item at `GroupIndex == 0`. The client then has no group
// to place any item in, and the creative screen renders its tab strip (which the UI
// draws itself) over a completely EMPTY grid. That is exactly the reported
// "giao diện sáng tạo cũng chả có gì" symptom, and it is an H->C bug: the items were
// delivered, they just had no bucket to land in.
type CreativeInventory struct {
	// Groups is the target-era tab list, with icons resolved to target item stacks.
	Groups []protocol.CreativeGroup
	// groupByName maps an item identifier to its group index, and groupByNameMeta
	// maps "identifier|meta" to the same, for the cases where a variant (a coloured
	// wool, a wood type) belongs to a different group than the base item.
	groupByName     map[string]int32
	groupByNameMeta map[string]int32
	// nameByRuntimeID is the reverse of the target item table, so a relayed stack
	// (which carries only a runtime ID) can be turned back into an identifier.
	nameByRuntimeID map[int32]string
}

var (
	creativeOnce sync.Once
	creativeInv  *CreativeInventory
	creativeErr  error
)

// Creative returns the target-era creative inventory, decoded once and shared.
func Creative() (*CreativeInventory, error) {
	creativeOnce.Do(loadCreative)
	if creativeErr != nil {
		return nil, creativeErr
	}
	return creativeInv, nil
}

func loadCreative() {
	data, err := v2225.Creative()
	if err != nil {
		creativeErr = fmt.Errorf("decode creative inventory: %w", err)
		return
	}
	items, err := NativeItems()
	if err != nil {
		creativeErr = err
		return
	}

	runtimeID := make(map[string]int32, len(items))
	nameByRuntimeID := make(map[int32]string, len(items))
	for _, entry := range items {
		if _, seen := runtimeID[entry.Name]; !seen {
			runtimeID[entry.Name] = int32(entry.RuntimeID)
		}
		nameByRuntimeID[int32(entry.RuntimeID)] = entry.Name
	}

	inv := &CreativeInventory{
		Groups:          make([]protocol.CreativeGroup, 0, len(data.Groups)),
		groupByName:     make(map[string]int32, len(data.Items)),
		groupByNameMeta: make(map[string]int32, len(data.Items)),
		nameByRuntimeID: nameByRuntimeID,
	}
	for _, group := range data.Groups {
		inv.Groups = append(inv.Groups, protocol.CreativeGroup{
			Category: byte(group.Category),
			Name:     group.Name,
			Icon:     creativeStack(runtimeID, group.Icon.Name, group.Icon.Meta),
		})
	}
	for _, item := range data.Items {
		key := fmt.Sprintf("%s|%d", item.Name, item.Meta)
		if _, seen := inv.groupByNameMeta[key]; !seen {
			inv.groupByNameMeta[key] = item.GroupIndex
		}
		if _, seen := inv.groupByName[item.Name]; !seen {
			inv.groupByName[item.Name] = item.GroupIndex
		}
	}
	if len(inv.Groups) == 0 {
		creativeErr = fmt.Errorf("creative inventory snapshot has no groups")
		return
	}
	creativeInv = inv
}

// creativeStack builds the icon stack for a group. A name absent from the item
// table yields a zero stack, which the client renders as an empty icon slot rather
// than failing the whole packet.
func creativeStack(runtimeID map[string]int32, name string, meta int16) protocol.ItemStack {
	id, ok := runtimeID[name]
	if !ok {
		return protocol.ItemStack{}
	}
	return protocol.ItemStack{
		ItemType: protocol.ItemType{NetworkID: id, MetadataValue: uint32(meta)},
		Count:    1,
	}
}

// GroupIndexFor resolves the group a relayed creative stack belongs to. It tries the
// exact name+metadata pair first and falls back to the bare identifier, because the
// host's flat list often omits the metadata that distinguishes variants.
func (c *CreativeInventory) GroupIndexFor(networkID int32, meta uint32) (uint32, bool) {
	if c == nil {
		return 0, false
	}
	name, ok := c.nameByRuntimeID[networkID]
	if !ok {
		return 0, false
	}
	if index, ok := c.groupByNameMeta[fmt.Sprintf("%s|%d", name, meta)]; ok {
		return uint32(index), true
	}
	index, ok := c.groupByName[name]
	return uint32(index), ok
}
