package main

// Crafting probe. A real client cannot craft unless the server's CraftingData
// is usable: every recipe input must carry an item NAME, because the client
// binds the recipe book to item icons and validates the grid against those
// descriptors. A nameless descriptor makes the book empty and lets a nameless
// 2x2 recipe match an empty grid.
//
// This file turns clientclone into a measurement instrument for exactly that:
//   - it captures CraftingData and reports how many recipe inputs are nameless,
//   - it captures ItemStackResponse so a craft attempt has a verdict,
//   - it sends a real ItemStackRequest (CraftRecipe or AutoCraftRecipe).
//
// Measured 2026-11-25 against a 1.21.0 host behind the relay: the host sent
// 2639 recipes and every input descriptor was nameless, so the recipe book was
// empty and the only "matching" recipe was minecraft:WorkBench_recipeId_from_oak
// against an empty 2x2 grid (output nid=58 = crafting table).

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// stackFilterCauseNone is the FilterCause a request with no filtered text sends.
//
// The value 0 is not a measurement result — it is what a real client sends, because
// FilterCauseServerChatPublic == 0 and a stack request never carries filtered text.
//
// ★ The justification previously recorded here was wrong and has been removed. It claimed
// 1.21.0 reads FilterCause as a varint and that cause 0 was "accepted" while 1 and 2 were
// "rejected", on a sweep that scored "no PacketViolationWarning" as acceptance. That
// oracle is a false negative: BDS 1.21.0 answers a request it cannot decode by dropping
// the player with no warning at all, so a dead socket scored as accepted. The 685 adapter
// writes Int32, matching v1_21_20 and every newer sibling.
const stackFilterCauseNone = 0

// botGridSlot is the crafting-grid cell the bot fills.
//
// ★ MEASURED 2026-12-02 from a real client session (relay log 20:06:55-20:06:59):
// the player dragged a stack onto the grid and the host confirmed it with
// `ctr=13 s31=64(nid=265)`, then crafted it with `Consume(n=1 ctr=13 slot=31)`.
// Slot 31 is the FOURTH cell of the 2x2 grid, i.e. the grid is 28..31 and this is
// the cell the host actually accepted traffic for. Earlier probes used 28 and 29
// from inference; this one is observed.
const botGridSlot = 31

// hotbarContainer / inventoryContainer are the two containers a real client
// addresses for the player's own 36 slots.
//
// ★ MEASURED 2026-12-02: the same session moved a stack with
// `Place(n=64 ctr=28 slot=8 -> ctr=29 slot=27)` and the host answered status=0.
// Container 28 is ContainerHotBar and 29 is ContainerInventory — NOT the combined
// window 12. Every harness request built against 12 came back 49
// FailedToValidateSrcSlot, which is what made the bot look unusable for inventory
// work when only the container id was wrong.
const (
	hotbarContainer    = protocol.ContainerHotBar
	inventoryContainer = protocol.ContainerInventory
)

// invSlot resolves a 0..35 player slot to the container a stack request must name.
// Slots 0..8 are the hotbar; 9..35 are the backpack, and the host accepts the same
// 0..35 numbering inside ContainerInventory.
func invSlot(slot byte) (container byte, inner byte) {
	if slot < 9 {
		return hotbarContainer, slot
	}
	return inventoryContainer, slot
}

// gridNet returns the stack network id the host last announced for a crafting-grid
// cell. 0 means "never observed", which is also what a probe should send then.
func (s *session) gridNet(slot byte) int32 {
	key := uint16(protocol.ContainerCraftingInput)<<8 | uint16(slot)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.craft.nets[key]
}

// freeInventorySlot returns the first unoccupied player slot, preferring the
// backpack so a craft result never lands on a hotbar slot the harness is using as
// a source. A Place whose destination is the source slot is answered 48, which
// reads like an envelope failure and is not one.
func (s *session) freeInventorySlot() byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	for slot := byte(9); slot < 36; slot++ {
		if _, occupied := s.craft.slots[slot]; !occupied {
			return slot
		}
	}
	for slot := byte(0); slot < 36; slot++ {
		if _, occupied := s.craft.slots[slot]; !occupied {
			return slot
		}
	}
	return 14
}

// recipeView is one captured recipe, flattened for picking and reporting.
type recipeView struct {
	NetworkID uint32
	Kind      string // "shaped" | "shapeless"
	RecipeID  string
	Width     int32
	Height    int32
	Inputs    []string // resolved item names, "" when the descriptor was nameless
	InputNIDs []int32  // wire network IDs as they arrived (0 when not a default descriptor)
	Outputs   []string
	OutNIDs   []int32
	OutCounts []uint16
}

func (r recipeView) String() string {
	return fmt.Sprintf("%s id=%q %dx%d nid=%d in=%v out=%v",
		r.Kind, r.RecipeID, r.Width, r.Height, r.NetworkID, r.Inputs, r.Outputs)
}

// namelessInputs counts inputs whose descriptor arrived without a name. A
// non-zero count means the client cannot bind this recipe to an item.
func (r recipeView) namelessInputs() int {
	n := 0
	for _, s := range r.Inputs {
		if s == "" {
			n++
		}
	}
	return n
}

// craftProbe holds everything the craft command needs to make a decision.
type craftProbe struct {
	recipes      []recipeView
	craftingData int
	totalRecipes int

	requestsSent  uint64
	statuses      map[uint8]uint64
	lastStatus    uint8
	lastRequestID int32
	lastStatusTxt string
	responses     uint64

	// inventory is the last InventoryContent snapshot, networkID -> total count.
	inventory map[int32]int32
	// slots holds the live per-slot view of the main inventory, which is what a
	// stack request must reference (StackNetworkID is per-stack, not per-item).
	slots map[byte]slotItem
	// nets is the stack network id the HOST reported for a (container, slot) pair,
	// keyed as container<<8|slot. ItemStackResponse echoes every slot a request
	// touched, and that echo is the only authoritative source for stacks the client
	// created by moving something — e.g. the cursor stack between two Places.
	nets map[uint16]int32
	// giveSeen counts item deliveries observed after a /give, so the probe can
	// tell "the command never ran" apart from "the command ran but the client
	// did not notice the update".
	giveSeen uint64
	// invSnapshots counts InventoryContent packets, so a give_seen of 0 can be
	// read against how many chances the probe had to see one. The first
	// snapshot is the join sync and never counts as a delivery.
	invSnapshots uint64

	// creative is the CreativeContent table: name -> entry. On an offline BDS
	// every player is a "member" (permissions.json rejects an entry without an
	// XUID), so /give is unreachable and CraftCreative is the only way this
	// probe can put a known item in the inventory.
	creative map[string]creativeEntry
	// createdOut is the stack the host just created in ContainerCreatedOutput.
	// Both CraftCreative and recipe-book auto-crafting land there, so a second
	// request has to move it into the inventory.
	createdOut slotItem
	created    bool
}

// creativeEntry is one row of the CreativeContent table.
type creativeEntry struct {
	NetworkID uint32
	Name      string
	Count     uint16
}

// slotItem is one main-inventory slot as the server last described it.
type slotItem struct {
	Name           string
	Count          uint16
	StackNetworkID int32
}

func newCraftProbe() craftProbe {
	return craftProbe{
		statuses:  map[uint8]uint64{},
		inventory: map[int32]int32{},
		slots:     map[byte]slotItem{},
		nets:      map[uint16]int32{},
		creative:  map[string]creativeEntry{},
	}
}

// descriptorNameOf renders any ItemDescriptor as a comparable string.
func descriptorNameOf(d protocol.ItemDescriptor) string {
	switch v := d.(type) {
	case *protocol.DefaultItemDescriptor:
		return v.Name
	case *protocol.ItemTagItemDescriptor:
		return "tag:" + v.Tag
	case *protocol.MoLangItemDescriptor:
		return "molang:" + v.Expression
	case nil:
		return ""
	default:
		return fmt.Sprintf("%T", d)
	}
}

// networkIDOf extracts the wire item ID when the descriptor is a default one.
func networkIDOf(d protocol.ItemDescriptor) int32 {
	if v, ok := d.(*protocol.DefaultItemDescriptor); ok {
		return int32(v.MetadataValue)
	}
	return 0
}

func outputsOf(stacks []protocol.ItemStack, names map[int32]string) ([]string, []int32, []uint16) {
	out := make([]string, 0, len(stacks))
	nids := make([]int32, 0, len(stacks))
	counts := make([]uint16, 0, len(stacks))
	for _, st := range stacks {
		name := names[st.NetworkID]
		if name == "" {
			name = fmt.Sprintf("nid=%d", st.NetworkID)
		}
		out = append(out, fmt.Sprintf("%s x%d", name, st.Count))
		nids = append(nids, st.NetworkID)
		counts = append(counts, st.Count)
	}
	return out, nids, counts
}

// outputName strips the " x<count>" suffix that outputsOf appends, so a recipe
// output can be compared against a bare item name.
func outputName(out string) string {
	if i := strings.LastIndex(out, " x"); i > 0 {
		if _, err := strconv.Atoi(out[i+2:]); err == nil {
			return out[:i]
		}
	}
	return out
}

// captureCraftingData records every recipe the server sent. names maps wire
// item IDs to names using the server's own StartGame table, which is the only
// table guaranteed to describe the IDs actually on this wire.
func (s *session) captureCraftingData(pk *packet.CraftingData) {
	names := make(map[int32]string, len(s.gd.Items))
	for _, e := range s.gd.Items {
		names[int32(e.RuntimeID)] = e.Name
	}

	views := make([]recipeView, 0, len(pk.ShapedRecipes)+len(pk.ShapelessRecipes))
	add := func(kind, id string, w, h int32, in []protocol.ItemDescriptorCount, out []protocol.ItemStack, nid uint32) {
		v := recipeView{NetworkID: nid, Kind: kind, RecipeID: id, Width: w, Height: h}
		for _, d := range in {
			name := descriptorNameOf(d.Descriptor)
			if name == "" && d.Count > 0 {
				// Fall back to the wire ID so the report shows WHAT was
				// nameless instead of only that something was.
				if raw := networkIDOf(d.Descriptor); raw != 0 {
					name = names[raw]
					if name == "" {
						name = fmt.Sprintf("nid=%d", raw)
					}
				}
			}
			v.Inputs = append(v.Inputs, name)
			v.InputNIDs = append(v.InputNIDs, networkIDOf(d.Descriptor))
		}
		v.Outputs, v.OutNIDs, v.OutCounts = outputsOf(out, names)
		views = append(views, v)
	}

	for _, r := range pk.ShapedRecipes {
		add("shaped", r.RecipeID, r.Width, r.Height, r.Input, r.Output, r.RecipeNetworkID)
	}
	for _, r := range pk.ShapelessRecipes {
		add("shapeless", r.RecipeID, 0, 0, r.Input, r.Output, r.RecipeNetworkID)
	}

	total := len(pk.ShapedRecipes) + len(pk.ShapelessRecipes) + len(pk.MultiRecipes) +
		len(pk.UserDataShapelessRecipes) + len(pk.ShapedChemistryRecipes) +
		len(pk.ShapelessChemistryRecipes) + len(pk.SmithingTransformRecipes) +
		len(pk.SmithingTrimRecipes) + len(pk.PotionRecipes)

	s.mu.Lock()
	if pk.ClearRecipes {
		s.craft.recipes = s.craft.recipes[:0]
	}
	s.craft.recipes = append(s.craft.recipes, views...)
	s.craft.craftingData++
	s.craft.totalRecipes = total
	s.mu.Unlock()

	// Report the nameless-input census once per CraftingData packet: this is
	// the measurement that decided the H->C fix.
	namelessRecipes, namelessInputs, sample := 0, 0, ""
	for _, v := range views {
		if n := v.namelessInputs(); n > 0 {
			namelessRecipes++
			namelessInputs += n
			if sample == "" {
				sample = v.String()
			}
		}
	}
	fmt.Printf("CRAFT_CRAFTINGDATA recipes=%d shaped=%d shapeless=%d total_on_wire=%d nameless_recipes=%d nameless_inputs=%d\n",
		len(views), len(pk.ShapedRecipes), len(pk.ShapelessRecipes), total, namelessRecipes, namelessInputs)
	if sample != "" {
		fmt.Printf("CRAFT_NAMELESS_SAMPLE %s\n", sample)
	}
}

// captureInventory keeps the last main-inventory snapshot so the craft command
// can tell the operator whether the ingredients were actually given.
//
// ★ This is where a /give actually shows up on this host. Measured 2026-11-26:
// after the console printed "Gave Oak Log * 8 to CraftGive2", the client
// received 190 InventoryContent packets and ZERO InventorySlot packets. An
// earlier version of this file asserted the opposite and only counted
// InventorySlot, so give_seen stayed 0 while the item sat in the inventory —
// which sent a whole debugging pass chasing a delivery bug that did not exist.
// Both hooks now count, and the snapshot is diffed against the previous one so
// "arrived" means "new or grown stack", not "a packet of this type arrived".
func (s *session) captureInventory(pk *packet.InventoryContent) {
	// ★ ONLY window 0 is the player's own 36-slot inventory.
	//
	// MEASURED 2026-12-02: a session receives ~190 InventoryContent packets, one per
	// container the server syncs (crafting input, created output, cursor, ...). This
	// function used to accept all of them and REPLACE the slot map with the packet's
	// content, so a later 4-slot crafting-window sync overwrote the 36-slot inventory
	// view with four entries whose indices meant something else entirely. Every stack
	// request then named a slot/stack-network pair the host did not recognise, which
	// is exactly the status=49 that made the harness look broken.
	if pk.WindowID != 0 {
		return
	}
	inv := make(map[int32]int32, len(pk.Content))
	slots := make(map[byte]slotItem, len(pk.Content))
	for i, it := range pk.Content {
		if it.Stack.NetworkID == 0 || it.Stack.Count == 0 {
			continue
		}
		inv[it.Stack.NetworkID] += int32(it.Stack.Count)
		slots[byte(i)] = slotItem{
			Name:           s.itemName(it.Stack.NetworkID),
			Count:          it.Stack.Count,
			StackNetworkID: it.StackNetworkID,
		}
	}

	s.mu.Lock()
	prev := s.craft.slots
	s.craft.inventory = inv
	s.craft.invSnapshots++
	// The first snapshot is the join sync, not a delivery: every slot in it is
	// "new" by definition, so diffing it would invent deliveries that never
	// happened. Only diffs after the sync can mean a give landed.
	synced := s.craft.invSnapshots > 1
	var arrived []slotItem
	if synced {
		for slot, it := range slots {
			old, had := prev[slot]
			// A give into an empty slot is a new slot; a give onto an existing
			// stack either re-stamps the stack network ID (partial move) or just
			// grows the count. Count both, ignore shrinkage (that is a craft).
			if !had || old.StackNetworkID != it.StackNetworkID || it.Count > old.Count {
				arrived = append(arrived, it)
				s.craft.giveSeen++
			}
		}
	}
	if len(slots) > 0 {
		s.craft.slots = slots
	}
	s.mu.Unlock()

	if len(arrived) > 0 {
		for _, it := range arrived {
			fmt.Printf("INV_CONTENT_ITEM window=%d item=%s x%d stackNet=%d\n",
				pk.WindowID, it.Name, it.Count, it.StackNetworkID)
		}
	}
}

// captureInventorySlot records a single-slot update. Not every host uses it:
// see the note on captureInventory, where a measured /give came through as
// InventoryContent instead. Kept because other versions do emit it, and because
// the count-based diff above cannot see a give that merely re-stamps an
// existing stack with the same count.
func (s *session) captureInventorySlot(pk *packet.InventorySlot) {
	// Same window rule as captureInventory: a slot index from any other window would
	// be written into the 0..35 inventory map as if it were an inventory slot.
	if pk.WindowID != 0 {
		return
	}
	name := s.itemName(pk.NewItem.Stack.NetworkID)
	empty := pk.NewItem.Stack.NetworkID == 0 || pk.NewItem.Stack.Count == 0

	s.mu.Lock()
	if empty {
		delete(s.craft.slots, byte(pk.Slot))
	} else {
		s.craft.slots[byte(pk.Slot)] = slotItem{
			Name:           name,
			Count:          pk.NewItem.Stack.Count,
			StackNetworkID: pk.NewItem.StackNetworkID,
		}
		s.craft.giveSeen++
	}
	s.mu.Unlock()

	if !empty {
		fmt.Printf("INV_SLOT slot=%d item=%s x%d stackNet=%d\n",
			pk.Slot, name, pk.NewItem.Stack.Count, pk.NewItem.StackNetworkID)
	}
}

// captureCreativeContent indexes the creative catalogue so `creative` can name
// an item instead of an opaque index.
func (s *session) captureCreativeContent(pk *packet.CreativeContent) {
	s.mu.Lock()
	for _, item := range pk.Items {
		name := s.itemsIndex.byID[item.Item.NetworkID]
		if name == "" {
			continue
		}
		if _, seen := s.craft.creative[name]; seen {
			continue
		}
		s.craft.creative[name] = creativeEntry{
			NetworkID: item.CreativeItemNetworkID,
			Name:      name,
			Count:     item.Item.Count,
		}
	}
	total := len(s.craft.creative)
	s.mu.Unlock()
	// Groups is reported because a modern client renders an empty creative
	// inventory when every item's GroupIndex misses the Groups slice, even
	// when the item list itself is fully populated.
	fmt.Printf("CRAFT_CREATIVE entries=%d groups=%d items_on_wire=%d\n",
		total, len(pk.Groups), len(pk.Items))
}

// creativeLookup resolves "oak_log" or "minecraft:oak_log" to a catalogue row.
func (s *session) creativeLookup(want string) (creativeEntry, error) {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return creativeEntry{}, fmt.Errorf("creative needs an item name")
	}
	if !strings.Contains(want, ":") {
		want = "minecraft:" + want
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.craft.creative) == 0 {
		return creativeEntry{}, fmt.Errorf("no CreativeContent captured; the host is not in creative mode")
	}
	if entry, ok := s.craft.creative[want]; ok {
		return entry, nil
	}
	for name, entry := range s.craft.creative {
		if strings.Contains(name, want) {
			return entry, nil
		}
	}
	return creativeEntry{}, fmt.Errorf("%q is not in the %d-entry creative catalogue", want, len(s.craft.creative))
}

// creativeRequest asks the host to conjure one creative item. The host answers
// with the stack in ContainerCreatedOutput, which collectRequest then moves
// into the inventory.
//
// pad appends that many empty filter strings. FilterStrings is a real field, so
// each one is exactly one byte on the wire; it is a length knob for bisecting
// how many bytes the host expects in this request.
func (s *session) creativeRequest(want string, pad int) (*packet.ItemStackRequest, int32, creativeEntry, error) {
	entry, err := s.creativeLookup(want)
	if err != nil {
		return nil, 0, creativeEntry{}, err
	}
	id := s.nextCraftRequestID()
	action := &protocol.CraftCreativeStackRequestAction{
		CreativeItemNetworkID: entry.NetworkID,
		NumberOfCrafts:        1,
	}
	var filters []string
	if pad > 0 {
		filters = make([]string, pad)
	}
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:     id,
			Actions:       []protocol.StackRequestAction{action},
			FilterStrings: filters,
			FilterCause:   stackFilterCauseNone,
		}},
	}, id, entry, nil
}

// collectRequest moves the stack sitting in ContainerCreatedOutput into the
// first free inventory slot. The source stack network ID is the one the host
// just reported for that container, so this must run after a response.
func (s *session) collectRequest(count byte) (*packet.ItemStackRequest, int32, byte, error) {
	s.mu.Lock()
	if !s.craft.created || s.craft.createdOut.StackNetworkID == 0 {
		s.mu.Unlock()
		return nil, 0, 0, fmt.Errorf("no created-output stack yet; run `creative` (or an auto craft) and wait for its response")
	}
	src := s.craft.createdOut
	dstSlot := byte(255)
	for slot := byte(0); slot < 36; slot++ {
		if _, occupied := s.craft.slots[slot]; !occupied {
			dstSlot = slot
			break
		}
	}
	s.mu.Unlock()
	if dstSlot == 255 {
		return nil, 0, 0, fmt.Errorf("no free inventory slot in 0..35")
	}
	if count == 0 || count > byte(src.Count) {
		count = byte(src.Count)
	}

	take := &protocol.TakeStackRequestAction{}
	take.Count = count
	take.Source = protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: protocol.ContainerCreatedOutput},
		Slot:           0,
		StackNetworkID: src.StackNetworkID,
	}
	dstContainer, dstInner := invSlot(dstSlot)
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: dstContainer},
		Slot:      dstInner,
	}

	id := s.nextCraftRequestID()
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{take},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, dstSlot, nil
}

// gridFillRequest moves up to `count` items from the first occupied inventory
// slot into one cell of the player's own crafting grid.
//
// ★ Why the harness needs this (measured 2026-12-02). A manual-grid craft is not
// a request the host can validate on its own: `CraftRecipe` says only WHICH
// recipe, and at 685 it cannot even say how many. The ingredients have to be
// sitting in ContainerCraftingInput before the request arrives, exactly as a
// player would leave them after dragging a stack onto the grid. Every earlier
// harness run sent craft actions against an EMPTY grid, which is why they all
// came back status=7 InvalidCraftRequest and taught us nothing.
func (s *session) gridFillRequest(count byte, gridSlot byte, srcHint int) (*packet.ItemStackRequest, int32, byte, error) {
	s.mu.Lock()
	srcSlot := byte(255)
	var src slotItem
	if srcHint >= 0 && srcHint < 36 {
		if it, found := s.craft.slots[byte(srcHint)]; found && it.StackNetworkID != 0 && it.Count > 0 {
			srcSlot, src = byte(srcHint), it
		}
	}
	for slot := byte(0); srcSlot == 255 && slot < 36; slot++ {
		if it, found := s.craft.slots[slot]; found && it.StackNetworkID != 0 && it.Count > 0 {
			srcSlot, src = slot, it
			break
		}
	}
	s.mu.Unlock()
	if srcSlot == 255 {
		return nil, 0, 0, fmt.Errorf("no occupied inventory slot to move into the grid; run /give first")
	}
	if count == 0 || count > byte(src.Count) {
		count = byte(src.Count)
	}

	// ★ STEP 1 IS inventory -> CURSOR, not inventory -> grid.
	//
	// MEASURED 2026-12-02: the real client's own path into the grid was two moves —
	// `Place(n=64 ctr=28 slot=8 -> ctr=29 slot=27)` (a plain inventory move) and then
	// `Place(ctr=59 slot=0 -> ctr=13 slot=31)` from the CURSOR into the grid. A direct
	// inventory -> CraftingInput Place makes the host drop the session, which is what
	// every earlier gridfill attempt did. So the harness mirrors the client: lift the
	// stack onto the cursor here, and let `gridtop` drop it into the grid.
	// ★ TAKE for inventory -> cursor. MEASURED 2026-12-02 from the real client:
	// `Take(n=57 ctr=28 slot=8 net=445 -> ctr=59 slot=0)` answered status=0, while
	// the same move sent as a Place answered status=50. Direction matters: a Take
	// pulls a stack OUT of a container onto the cursor, a Place pushes it IN.
	srcContainer, srcInner := invSlot(srcSlot)
	take := &protocol.TakeStackRequestAction{}
	take.Count = count
	take.Source = protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: srcContainer},
		Slot:           srcInner,
		StackNetworkID: src.StackNetworkID,
	}
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerCursor},
		Slot:      0,
	}

	id := s.nextCraftRequestID()
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{take},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, srcSlot, nil
}

// gridPutRequest moves a stack from a player slot STRAIGHT into a crafting-grid cell,
// with no cursor in between.
//
// ★ Why this exists (2026-12-02). The cursor route is blocked: `Take(inv -> ctr=59)`
// answers status=50 FailedToValidateDstSlot for the harness, while the live client got
// status=0 for the same move — and the difference is that the live session tallied
// ContainerOpen=12 (a screen was open, so a cursor existed) against 0 for the harness.
// Interact(OpenInventory) does NOT make a 1.21.0 host send ContainerOpen, so the harness
// cannot manufacture a cursor that way.
//
// The grid, unlike the cursor, is part of the player's own always-present 2x2 crafting
// input, so a direct Place has no screen precondition. An earlier note in this file said
// a direct inventory -> CraftingInput Place "makes the host drop the session"; that was
// measured while captureInventory still accepted every InventoryContent window and
// invSlot did not exist, i.e. while the SOURCE triple was wrong. With the source named
// correctly the host has no reason to reject it, and this probe settles it.
func (s *session) gridPutRequest(srcSlot byte, count byte, gridSlot byte, useTake bool) (*packet.ItemStackRequest, int32, error) {
	s.mu.Lock()
	it, found := s.craft.slots[srcSlot]
	s.mu.Unlock()
	if !found || it.StackNetworkID == 0 || it.Count == 0 {
		return nil, 0, fmt.Errorf("inventory slot %d is not occupied in the harness view", srcSlot)
	}
	if count == 0 || count > byte(it.Count) {
		count = byte(it.Count)
	}
	srcContainer, srcInner := invSlot(srcSlot)
	src := protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: srcContainer},
		Slot:           srcInner,
		StackNetworkID: it.StackNetworkID,
	}
	dst := protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerCraftingInput},
		Slot:      gridSlot,
	}
	id := s.nextCraftRequestID()
	var action protocol.StackRequestAction
	if useTake {
		// TAKE: the inventory slot is the SOURCE and the grid is the DESTINATION. BDS
		// validates Take and Place through different paths — a Place whose destination
		// is the crafting input answers 50 FailedToValidateDstSlot, while the same
		// transfer as a Take is the direction the client uses for every "pull out of a
		// container" move it makes.
		take := &protocol.TakeStackRequestAction{}
		take.Count = count
		take.Source = src
		take.Destination = dst
		action = take
	} else {
		place := &protocol.PlaceStackRequestAction{}
		place.Count = count
		place.Source = src
		place.Destination = dst
		action = place
	}
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{action},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, nil
}

// gridTopRequest is step 2: drop the cursor stack into the crafting grid, naming the
// stack network id the host reported for the cursor in the step-1 response.
func (s *session) gridTopRequest(count byte, gridSlot byte) (*packet.ItemStackRequest, int32, error) {
	key := uint16(protocol.ContainerCursor)<<8 | 0
	s.mu.Lock()
	net, ok := s.craft.nets[key]
	s.mu.Unlock()
	if !ok || net == 0 {
		return nil, 0, fmt.Errorf("no cursor stack yet; run `gridfill` and wait for its response")
	}
	if count == 0 {
		count = 64
	}
	place := &protocol.PlaceStackRequestAction{}
	place.Count = count
	place.Source = protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: protocol.ContainerCursor},
		Slot:           0,
		StackNetworkID: net,
	}
	place.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerCraftingInput},
		Slot:      gridSlot,
	}
	id := s.nextCraftRequestID()
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{place},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, nil
}

// moveRequest is the smallest possible inventory primitive: a Take of `count`
// items from an explicit inventory slot to another explicit inventory slot.
//
// It exists to CALIBRATE the harness. Every craft probe depends on the
// (container, slot, stackNetworkID) triple matching the host's own view, and the
// probes kept coming back 48/49 — "invalid destination" and "failed to validate
// source" — which are statements about the triple, not about crafting. A sweep of
// moveRequest over slots 0..N says exactly which triples the host accepts, so the
// craft probes stop being confounded by the harness.
func (s *session) moveRequest(srcSlot, dstSlot byte, count byte, overrideNet *int32) (*packet.ItemStackRequest, int32, error) {
	s.mu.Lock()
	it, found := s.craft.slots[srcSlot]
	s.mu.Unlock()
	if !found || it.StackNetworkID == 0 {
		return nil, 0, fmt.Errorf("inventory slot %d is not occupied in the harness view (%d slots known)", srcSlot, len(s.craft.slots))
	}
	net := it.StackNetworkID
	if overrideNet != nil {
		// Diagnostic: BDS validates the source against its own stack-net view. If a
		// real net id is rejected with 49 FailedToValidateSrcSlot, the harness's copy
		// of that id is stale; net=0 says "whatever is in that slot" and isolates the
		// id from the (container, slot) pair.
		net = *overrideNet
	}
	if count == 0 || count > byte(it.Count) {
		count = byte(it.Count)
	}
	// ★ PLACE, not TAKE. The only inventory move the real 1.26.60 client made in
	// the captured shift-click craft was `Place(src ctr=60 slot=50 -> dst ctr=12
	// slot=14)`, and every `Take` this harness has ever sent at 685 came back
	// status=49 FailedToValidateSrcSlot. transferStackRequestAction is unexported,
	// so the struct cannot be built with a composite literal, but its promoted
	// fields are assignable.
	place := &protocol.PlaceStackRequestAction{}
	place.Count = count
	srcContainer, srcInner := invSlot(srcSlot)
	dstContainer, dstInner := invSlot(dstSlot)
	place.Source = protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: srcContainer},
		Slot:           srcInner,
		StackNetworkID: net,
	}
	place.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: dstContainer},
		Slot:      dstInner,
	}
	id := s.nextCraftRequestID()
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{place},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, nil
}

// itemName resolves a wire runtime ID against the client's own item table.
func (s *session) itemName(networkID int32) string {
	if networkID == 0 {
		return ""
	}
	if s.itemsReady.Load() {
		if n, ok := s.itemsIndex.byID[networkID]; ok {
			return n
		}
	}
	return fmt.Sprintf("nid=%d", networkID)
}

func statusName(st uint8) string {
	switch st {
	case 0:
		return "OK"
	case 2:
		return "InvalidRequestActionType"
	case 7:
		return "InvalidCraftRequest"
	case 8:
		return "InvalidCraftRequestScreen"
	case 35:
		return "MismatchedRecipeForInputGridItems"
	}
	return fmt.Sprintf("status_%d", st)
}

// captureStackResponse records the verdict of every stack request we sent.
// One ItemStackResponse packet can carry several responses (the client batches
// requests), so every entry is counted, not just the first.
func (s *session) captureStackResponse(pk *packet.ItemStackResponse) {
	type verdict struct {
		reqID  int32
		status uint8
		slots  []string
	}
	verdicts := make([]verdict, 0, len(pk.Responses))
	for _, r := range pk.Responses {
		var slots []string
		for _, ci := range r.ContainerInfo {
			for _, si := range ci.SlotInfo {
				slots = append(slots, fmt.Sprintf("ctr=%d s%d=%d(nid=%d)",
					ci.Container.ContainerID, si.Slot, si.Count, si.StackNetworkID))
			}
		}
		verdicts = append(verdicts, verdict{reqID: r.RequestID, status: r.Status, slots: slots})
	}

	s.mu.Lock()
	for _, v := range verdicts {
		s.craft.responses++
		s.craft.statuses[v.status]++
		s.craft.lastStatus = v.status
		s.craft.lastRequestID = v.reqID
		s.craft.lastStatusTxt = statusName(v.status)
	}
	// Remember the stack the host created, so `collect` can move it into the
	// inventory. Creative and recipe-book auto-crafting both deliver here.
	for _, r := range pk.Responses {
		for _, ci := range r.ContainerInfo {
			for _, si := range ci.SlotInfo {
				// Every slot the response touched is authoritative for that
				// (container, slot): the host just told us which stack net id it
				// now holds there. That is how a two-step move (inventory ->
				// cursor -> grid) can name the cursor stack in its second step.
				key := uint16(ci.Container.ContainerID)<<8 | uint16(si.Slot)
				if si.StackNetworkID == 0 {
					delete(s.craft.nets, key)
				} else {
					s.craft.nets[key] = si.StackNetworkID
				}
			}
			if ci.Container.ContainerID != protocol.ContainerCreatedOutput {
				continue
			}
			for _, si := range ci.SlotInfo {
				if si.Count == 0 || si.StackNetworkID == 0 {
					continue
				}
				// SlotInfo carries the STACK network ID only, not the item
				// type, so the name stays unknown here; the following
				// InventorySlot/InventoryContent update resolves it.
				s.craft.createdOut = slotItem{
					Count:          uint16(si.Count),
					StackNetworkID: si.StackNetworkID,
				}
				s.craft.created = true
			}
		}
	}
	s.mu.Unlock()

	for _, v := range verdicts {
		detail := ""
		if len(v.slots) > 0 {
			detail = " " + strings.Join(v.slots, " ")
		}
		fmt.Printf("CRAFT_RESPONSE req=%d status=%d(%s)%s\n", v.reqID, v.status, statusName(v.status), detail)
	}
}

// pickRecipe selects a recipe to craft. Explicit networkID wins; otherwise the
// first recipe whose output name contains want is used.
func (s *session) pickRecipe(networkID uint32, want string) (recipeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.craft.recipes) == 0 {
		return recipeView{}, fmt.Errorf("no CraftingData captured yet (craftingData=%d)", s.craft.craftingData)
	}
	if networkID != 0 {
		for _, r := range s.craft.recipes {
			if r.NetworkID == networkID {
				return r, nil
			}
		}
		return recipeView{}, fmt.Errorf("recipe nid=%d not in the %d captured recipes", networkID, len(s.craft.recipes))
	}
	want = strings.ToLower(want)
	// Prefer an exact output name. Two traps here, both measured:
	//   - a substring match picks the FIRST recipe whose output merely contains the
	//     wanted name, so "oak_planks" selected minecraft:dark_oak_planks (nid=467);
	//   - Outputs entries carry a " x<count>" suffix (see outputsOf), so an exact
	//     compare never matched anything and the substring path always won.
	// The result was a request for a recipe the player had no ingredients for.
	wantExact := want
	if !strings.Contains(wantExact, ":") {
		wantExact = "minecraft:" + wantExact
	}
	for _, r := range s.craft.recipes {
		for _, o := range r.Outputs {
			if strings.EqualFold(outputName(o), wantExact) {
				return r, nil
			}
		}
	}
	for _, r := range s.craft.recipes {
		for _, o := range r.Outputs {
			if strings.Contains(strings.ToLower(o), want) {
				return r, nil
			}
		}
	}
	return recipeView{}, fmt.Errorf("no recipe outputs %q (captured %d)", want, len(s.craft.recipes))
}

// craftRequest builds the ItemStackRequest a real client sends when the player
// crafts from the recipe book.
//
// mode=auto  -> AutoCraftRecipe: the host pulls the ingredients from the
//
//	inventory itself. This is the recipe-book shift-click path and the one that
//	matches the reported symptom.
//
// mode=craft -> CraftRecipe: the host validates whatever is already in the grid.
// probeRequest builds the smallest semantically-invalid-but-syntactically-
// valid stack request: a Take from an empty inventory slot with stack network
// ID 0. The host must answer it (with any status) if it parsed the envelope.
func (s *session) probeRequest() (*packet.ItemStackRequest, int32, error) {
	take := &protocol.TakeStackRequestAction{}
	take.Count = 1
	take.Source = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: hotbarContainer},
		Slot:      0,
	}
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: hotbarContainer},
		Slot:      1,
	}
	id := s.nextCraftRequestID()
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     []protocol.StackRequestAction{take},
			FilterCause: stackFilterCauseNone,
		}},
	}, id, nil
}

// nextCraftRequestID hands out a fresh ItemStackRequest ID and counts the
// request as sent. The host echoes the ID in its response, which is how the
// probe pairs a verdict with the action that caused it.
//
// ★ MEASURED 2026-11-27: the ID must be NEGATIVE against a 1.21.0 host. A raw
// protocol-685 reference client sending RequestID=1 (varint 02) made BDS drop
// the session with no ItemStackResponse; the very same request with
// RequestID=-1 (varint 01) got `RESPONSE req=-1 status=7` and the session stayed
// alive. Positive IDs are reserved for server-originated requests in BDS's
// server-authoritative inventory mode. The old counter started at 1, which is
// exactly the value that kills the host.
func (s *session) nextCraftRequestID() int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.craft.requestsSent++
	return -int32(s.craft.requestsSent)
}

// craftOverrides carries the three numbers a craft trailer derives from the craft
// count, so a probe can hold all but one constant. 0 means "derive".
//
//   - Consume: the Consume action's Count (items taken out of the grid).
//   - Total:   the Place action's Count (items moved out of CreatedOutput).
//   - Results: CraftResults.ResultItems[i].Count — the client sends the PER-CRAFT
//     output (4 planks), and at 2225 that is unambiguous because
//     CraftRecipe.NumberOfCrafts carries the multiplier. At 685 there is no such
//     field on the wire, so the host may read ResultItems as the TOTAL produced.
//     That single difference is what the sweep tests.
type craftOverrides struct {
	Consume int
	Total   int
	Results int
	// Grid is the crafting-input slot the Consume action names. 0 means botGridSlot
	// (the 2x2 grid cell the live client was measured to use). An open crafting table
	// adds the 3x3 grid at 32..40.
	Grid byte
	// Stages truncates the action list to the first N actions (0 = all). It exists to
	// bisect which action makes a 1.21.0 host close the session: a 1-action Take is
	// accepted, while the 4-action craft kills it with no ItemStackResponse.
	Stages int
	// Pad appends N empty filter strings, each exactly one byte on the wire.
	//
	// The host enforces the exact PlayerAuthInput length, so a body that is a few bytes
	// short kills the session with no other signal. Padding is the only way to measure
	// HOW MANY bytes are missing: sweep N and the surviving length names the shortfall.
	Pad int
	// SkipResults drops the deprecated CraftResults action entirely. See the field of the
	// same name on `command` for why: the host does not need it and its 685 body is the
	// one action this harness could not get parsed.
	SkipResults bool
	// Cursor sends the output move to ContainerCursor slot 0 instead of an inventory slot.
	Cursor bool
	// UseTake switches the output action from Place to Take. The ONLY craft shape
	// this host is known to accept is the single craft captured live at 20:36:09:
	//
	//	CraftRecipe(id) CraftResults(times=1,[planks x4])
	//	Consume(n=1 ctr=13 slot=31 net=445)
	//	Take(n=4 ctr=60 slot=50 net=-361 -> ctr=59 slot=0)     -> status=0
	//
	// i.e. Take, with the source's StackNetworkID set to the request's own
	// (negative) ID — the placeholder a client uses for "the stack this request
	// creates". A Place out of CreatedOutput has never been observed to succeed
	// here, so the harness must be able to send the proven form.
	UseTake bool
}

// craftRequest builds the craft request for the given mode.
//
// ov exists so a probe can hold every field but ONE constant and vary that one. The
// live 1.21.0 host answers a 16-craft Shift+Click with `status=21
// ConsumedTooMuchFromSlot` even though the grid slot holds 57 and the client only
// consumes 16, so the rule the host applies is not the obvious
// `consume <= slot count`. Two candidate rules survive:
//
//	H1  the host performs ONE craft per request, so consume must be 1;
//	H2  the host checks consume against ResultItems.Count (the declared output),
//	    which the client sent as the per-craft 4 — so consume must be <= 4.
//
// `craft {count:1, consume:2}` separates them: H1 answers 21, H2 answers 0.
func (s *session) craftRequest(r recipeView, mode string, crafts byte, ov craftOverrides) (*packet.ItemStackRequest, int32, error) {
	if crafts == 0 {
		crafts = 1
	}
	id := s.nextCraftRequestID()

	// ★ gophertunnel v1.38.0 (protocol 685) documents CraftRecipeStackRequestAction
	// as "the FIRST action sent, before the Consume and Create item stack request
	// actions". Sending it alone is an incomplete craft: BDS acknowledges the
	// request but answers InvalidCraftRequest (status 7). Build the full
	// three-action sequence for both recipe-book paths.
	var action protocol.StackRequestAction
	fullSequence := false
	switch mode {
	case "control":
		// Control probe: a plain Take from a REAL occupied inventory slot into
		// the hotbar. This is the action shape the host is known to accept at
		// 685 (a real 1.26.60 client got status=0 for it through the relay), so
		// a failure here isolates the bug to the ItemStackRequest HEADER rather
		// than to any craft-specific body.
		//
		// The stack network ID must be the one the server last announced for
		// that slot: a request naming a stack the host does not know is
		// semantically invalid, and the host may terminate the connection
		// instead of answering (measured 2026-11-25).
		//
		// transferStackRequestAction is unexported, so the struct cannot be
		// built with a composite literal here; the promoted exported fields are
		// still assignable.
		var srcSlot byte
		var srcNet int32
		var ok bool
		for slot := byte(0); slot < 36 && !ok; slot++ {
			if it, found := s.craft.slots[slot]; found && it.StackNetworkID != 0 {
				srcSlot, srcNet, ok = slot, it.StackNetworkID, true
			}
		}
		if !ok {
			return nil, 0, fmt.Errorf("control needs at least one occupied inventory slot with a stack network ID (got %d slots); run /give first", len(s.craft.slots))
		}
		// ★ The destination must NOT be the source slot. The first version of this
		// probe took from inventory slot 0 into hotbar slot 0 — the same slot, since
		// hotbar 0 IS inventory 0 — and the host answered status=48, which reads
		// like an envelope failure but is just "move onto itself". Pick the first
		// FREE slot in 0..35 instead, and fall back to the next index when every
		// slot is taken.
		dstSlot := byte(255)
		s.mu.Lock()
		for slot := byte(0); slot < 36; slot++ {
			if _, occupied := s.craft.slots[slot]; !occupied {
				dstSlot = slot
				break
			}
		}
		s.mu.Unlock()
		if dstSlot == 255 || dstSlot == srcSlot {
			dstSlot = (srcSlot + 1) % 36
		}
		take := &protocol.TakeStackRequestAction{}
		take.Count = 1
		srcContainer, srcInner := invSlot(srcSlot)
		dstContainer, dstInner := invSlot(dstSlot)
		take.Source = protocol.StackRequestSlotInfo{
			Container:      protocol.FullContainerName{ContainerID: srcContainer},
			Slot:           srcInner,
			StackNetworkID: srcNet,
		}
		take.Destination = protocol.StackRequestSlotInfo{
			Container:      protocol.FullContainerName{ContainerID: dstContainer},
			Slot:           dstInner,
			StackNetworkID: 0,
		}
		action = take
	case "craft":
		action = &protocol.CraftRecipeStackRequestAction{
			RecipeNetworkID: r.NetworkID,
			NumberOfCrafts:  crafts,
		}
		fullSequence = true
	case "auto1":
		// AutoCraftRecipe ALONE, with no Consume/Create behind it.
		//
		// ★ Why this mode exists (2026-12-02). `auto` appends a Consume of
		// ContainerCraftingInput slot 0 and a Create of results slot 0. On a
		// recipe-book craft the GRID IS EMPTY — the server fills it itself from
		// the inventory — so those two trailing actions name a slot that holds
		// nothing, and the host answers status=7 (InvalidCraftRequest) no matter
		// how correct the AutoCraft body is. That makes `auto` unable to tell
		// "the body is wrong" apart from "the trailer is wrong".
		//
		// The two recipe-book paths are NOT the same shape:
		//   CraftRecipe     (manual grid) -> CraftRecipe + Consume + Create
		//   CraftRecipeAuto (recipe book) -> AutoCraftRecipe alone; the server
		//                                    consumes and creates on its own
		// so this mode is the one that matches what a real client sends when a
		// player shift-clicks a recipe. If `auto1` returns status 0 and `auto`
		// returns 7, the wire body was always fine and only the harness trailer
		// was wrong.
		ings := make([]protocol.ItemDescriptorCount, 0, len(r.Inputs))
		for i, name := range r.Inputs {
			if name == "" || strings.HasPrefix(name, "nid=") || strings.HasPrefix(name, "tag:") {
				continue
			}
			var nid int32
			if i < len(r.InputNIDs) {
				nid = r.InputNIDs[i]
			}
			ings = append(ings, protocol.ItemDescriptorCount{
				Descriptor: &protocol.DefaultItemDescriptor{Name: name, MetadataValue: nid},
				Count:      1,
			})
		}
		action = &protocol.AutoCraftRecipeStackRequestAction{
			RecipeNetworkID: r.NetworkID,
			NumberOfCrafts:  crafts,
			Ingredients:     ings,
		}
		fullSequence = false
	default:
		ings := make([]protocol.ItemDescriptorCount, 0, len(r.Inputs))
		for i, name := range r.Inputs {
			if name == "" || strings.HasPrefix(name, "nid=") || strings.HasPrefix(name, "tag:") {
				// A nameless or tag descriptor cannot be handed back to the
				// host as a concrete ingredient; the host would have to
				// resolve it, which is exactly what it cannot do here.
				continue
			}
			var nid int32
			if i < len(r.InputNIDs) {
				nid = r.InputNIDs[i]
			}
			ings = append(ings, protocol.ItemDescriptorCount{
				Descriptor: &protocol.DefaultItemDescriptor{Name: name, MetadataValue: nid},
				Count:      1,
			})
		}
		action = &protocol.AutoCraftRecipeStackRequestAction{
			RecipeNetworkID: r.NetworkID,
			NumberOfCrafts:  crafts,
			Ingredients:     ings,
		}
		fullSequence = true
	}

	actions := []protocol.StackRequestAction{action}
	if fullSequence {
		// The vanilla client's manual-grid craft is FIVE actions. Captured live on
		// 2026-12-02 for a 16-craft Shift+Click:
		//
		//	CraftRecipe(id) -> CraftResults(times=1,[oak_planks x4])
		//	-> Consume(n=16, ctr=13 slot=29)
		//	-> Place(n=62, ctr=60 slot=50 -> ctr=12 slot=14) -> Place(n=2, ...)
		//
		// ★ The previous trailer here was Consume(1, ctr=13 slot=0) + Create(0): a
		// slot that does not exist (the 2x2 grid starts at 28) and a count that only
		// describes a single craft. That is why every `craft` probe answered status=7
		// regardless of what the craft action said — the harness, not the relay.
		results := &protocol.CraftResultsDeprecatedStackRequestAction{TimesCrafted: 1}
		perCraft := 0
		for i, out := range r.Outputs {
			name := outputName(out)
			if name == "" {
				continue
			}
			var n uint16 = 1
			if i < len(r.OutCounts) {
				n = r.OutCounts[i]
			}
			perCraft += int(n)
			results.ResultItems = append(results.ResultItems, protocol.StackRequestItem{
				Identifier: name,
				Count:      n,
			})
		}
		// H2: declare the TOTAL produced instead of the per-craft output.
		if ov.Results > 0 && len(results.ResultItems) > 0 {
			results.ResultItems[0].Count = uint16(ov.Results)
			perCraft = ov.Results
			for i := 1; i < len(results.ResultItems); i++ {
				perCraft += int(results.ResultItems[i].Count)
			}
		}
		// ★ results=-1 sends the CraftResults action with an EMPTY item list.
		//
		// This is a bisect knob, not a shape a client ever sends. The host enforces the
		// exact PlayerAuthInput length, so it cannot distinguish "one item encoded
		// wrongly" from "the action id itself is wrong" by looking at statuses alone —
		// both kill the session. An empty list removes the item bytes from the equation:
		// if stages=2 still dies with no items, the fault is the action id or the
		// TimesCrafted byte, and the item encoding is exonerated.
		if ov.Results < 0 {
			results.ResultItems = nil
		}
		// ★ The source stack id must be the one the host announced for the grid
		// cell. The live client sent `Consume(n=16 ctr=13 slot=31 net=445)` and
		// the host's previous response had said `ctr=13 s31=57(nid=445)`, so the
		// id was never the problem there — but a harness that sends net=0 is
		// asking the host to guess, and then a 21 cannot be attributed to the
		// count. Name the real id whenever one has been observed.
		gridSlot := ov.Grid
		if gridSlot == 0 {
			gridSlot = botGridSlot
		}
		gridNet := s.gridNet(gridSlot)
		// ★ Never build a Consume that names StackNetworkID=0. BDS 1.26.60
		// answers that ItemStackRequest with PACKET_VIOLATION packetID=144
		// "expected a valid ItemStackRequestId" and drops the session
		// (measured 2026-12-04 live: the grid-32 craft with gridNet=0 killed
		// the matrix run). The host must first announce the grid stack via
		// InventoryContent, which happens only after a screen is open. Failing
		// here keeps the session alive and names the real precondition.
		if gridNet == 0 {
			return nil, 0, fmt.Errorf("crafting grid slot %d has no StackNetworkID: open a screen and fill the grid before crafting (BDS violates packet 144 on net=0)", gridSlot)
		}
		consumeCount := int(crafts)
		if ov.Consume > 0 {
			consumeCount = ov.Consume
		}
		consume := &protocol.ConsumeStackRequestAction{}
		consume.Count = byte(consumeCount)
		consume.Source = protocol.StackRequestSlotInfo{
			Container:      protocol.FullContainerName{ContainerID: protocol.ContainerCraftingInput},
			Slot:           gridSlot,
			StackNetworkID: gridNet,
		}
		total := int(crafts) * perCraft
		if ov.Results > 0 {
			// perCraft now holds the declared TOTAL, not a per-craft figure, so
			// multiplying by crafts again would ask to move times² items.
			total = perCraft
		}
		if ov.Total > 0 {
			total = ov.Total
		}
		if total > 255 {
			total = 255
		}
		place := &protocol.PlaceStackRequestAction{}
		place.Count = byte(total)
		place.Source = protocol.StackRequestSlotInfo{
			Container: protocol.FullContainerName{ContainerID: protocol.ContainerCreatedOutput},
			Slot:      50, // the 3x3 crafting result inside the created-output container
		}
		destContainer, destInner := invSlot(s.freeInventorySlot())
		if ov.Cursor {
			destContainer, destInner = protocol.ContainerCursor, 0
		}
		place.Destination = protocol.StackRequestSlotInfo{
			Container: protocol.FullContainerName{ContainerID: destContainer},
			Slot:      destInner,
		}
		if ov.UseTake {
			// The proven shape (see craftOverrides.UseTake): the source names the
			// request's own id as the stack network id.
			//
			// ★ It is the ID ITSELF, not its negation. The live client's single craft was
			// `req=-361 ... Take(n=4 ctr=60 slot=50 net=-361 -> ctr=59 slot=0)` — the
			// placeholder is the negative request id. Sending `-id` (+361) makes the host
			// read a POSITIVE stack id, which names a real stack it does not have, and it
			// kills the session instead of answering (measured 2026-12-02 21:39: the
			// craft below died with `net=2` in the Take).
			take := &protocol.TakeStackRequestAction{}
			take.Count = place.Count
			take.Source = place.Source
			take.Source.StackNetworkID = id
			take.Destination = place.Destination
			if ov.SkipResults {
				actions = append(actions, consume, take)
			} else {
				actions = append(actions, results, consume, take)
			}
		} else {
			if ov.SkipResults {
				actions = append(actions, consume, place)
			} else {
				actions = append(actions, results, consume, place)
			}
		}
	}

	if ov.Stages > 0 && ov.Stages < len(actions) {
		actions = actions[:ov.Stages]
	}

	var filters []string
	if ov.Pad > 0 {
		// Each empty string is one varuint32 length byte on the wire, so Pad is an exact
		// byte-count knob for the length sweep.
		filters = make([]string, ov.Pad)
	}
	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:     id,
			Actions:       actions,
			FilterStrings: filters,
			FilterCause:   stackFilterCauseNone,
		}},
	}, id, nil
}

// craftSummary renders the craft counters for `dump`/`assert`.
func (s *session) craftSummary() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	statuses := make(map[string]uint64, len(s.craft.statuses))
	keys := make([]int, 0, len(s.craft.statuses))
	for k := range s.craft.statuses {
		keys = append(keys, int(k))
	}
	sort.Ints(keys)
	for _, k := range keys {
		statuses[fmt.Sprintf("%d_%s", k, statusName(uint8(k)))] = s.craft.statuses[uint8(k)]
	}
	nameless := 0
	for _, r := range s.craft.recipes {
		if r.namelessInputs() > 0 {
			nameless++
		}
	}
	return map[string]any{
		"craft_recipes":         len(s.craft.recipes),
		"craft_recipes_total":   s.craft.totalRecipes,
		"craft_crafting_data":   s.craft.craftingData,
		"craft_nameless":        nameless,
		"craft_requests_sent":   s.craft.requestsSent,
		"craft_responses":       s.craft.responses,
		"craft_last_status":     s.craft.lastStatus,
		"craft_last_status_txt": s.craft.lastStatusTxt,
		"craft_statuses":        statuses,
		"inventory_stacks":      len(s.craft.inventory),
		"inventory_slots":       len(s.craft.slots),
		"give_seen":             s.craft.giveSeen,
		"inv_snapshots":         s.craft.invSnapshots,
	}
}
