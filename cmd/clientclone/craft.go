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
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
		Slot:      dstSlot,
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
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
		Slot:      0,
	}
	take.Destination = protocol.StackRequestSlotInfo{
		Container: protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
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

func (s *session) craftRequest(r recipeView, mode string, crafts byte) (*packet.ItemStackRequest, int32, error) {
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
		take := &protocol.TakeStackRequestAction{}
		take.Count = 1
		take.Source = protocol.StackRequestSlotInfo{
			Container:      protocol.FullContainerName{ContainerID: protocol.ContainerInventory},
			Slot:           srcSlot,
			StackNetworkID: srcNet,
		}
		take.Destination = protocol.StackRequestSlotInfo{
			Container:      protocol.FullContainerName{ContainerID: protocol.ContainerHotBar},
			Slot:           0,
			StackNetworkID: 0,
		}
		action = take
	case "craft":
		action = &protocol.CraftRecipeStackRequestAction{
			RecipeNetworkID: r.NetworkID,
			NumberOfCrafts:  crafts,
		}
		fullSequence = true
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
		// Consume the ingredient that is sitting in the crafting grid, then
		// place the result into the created-output slot. Both slot IDs are the
		// 685 constants from gophertunnel v1.38.0's container.go.
		consume := &protocol.ConsumeStackRequestAction{}
		consume.Count = 1
		consume.Source = protocol.StackRequestSlotInfo{
			Container:      protocol.FullContainerName{ContainerID: protocol.ContainerCraftingInput},
			Slot:           0,
			StackNetworkID: 0,
		}
		create := &protocol.CreateStackRequestAction{}
		create.ResultsSlot = 0
		actions = append(actions, consume, create)
	}

	return &packet.ItemStackRequest{
		Requests: []protocol.ItemStackRequest{{
			RequestID:   id,
			Actions:     actions,
			FilterCause: stackFilterCauseNone,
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
