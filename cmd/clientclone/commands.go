package main

// Command interface. One JSON object per line, read from -script or stdin.
// Every command answers with one JSON line, so the client can be driven from a
// terminal, a shell pipe, or a test harness without a GUI.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/google/uuid"
	"strings"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

type command struct {
	Cmd     string   `json:"cmd"`
	Addr    string   `json:"addr,omitempty"`
	Direct  *bool    `json:"direct,omitempty"`
	Proto   int32    `json:"proto,omitempty"`
	Name    string   `json:"name,omitempty"`
	MS      int      `json:"ms,omitempty"`
	X       *float32 `json:"x,omitempty"`
	Y       *float32 `json:"y,omitempty"`
	Z       *float32 `json:"z,omitempty"`
	Yaw     *float32 `json:"yaw,omitempty"`
	Pitch   *float32 `json:"pitch,omitempty"`
	On      *bool    `json:"on,omitempty"`
	Slot    *int     `json:"slot,omitempty"`
	Dst     *int     `json:"dst,omitempty"`
	Message string   `json:"message,omitempty"`
	// Version is the CommandRequest command-version. BDS picks its command
	// parser with it, so it must be a plausible current version rather than 0.
	Version string `json:"version,omitempty"`
	// Origin selects the CommandOrigin UUID: "identity" (default), "nil" or
	// "random". BDS resolves a player origin through this UUID.
	Origin   string  `json:"origin,omitempty"`
	FormID   *uint32 `json:"form_id,omitempty"`
	Response string  `json:"response,omitempty"`
	Metric   string  `json:"metric,omitempty"`
	Op       string  `json:"op,omitempty"`
	Value    any     `json:"value,omitempty"`
	// Crafting probe (craft.go).
	Recipe uint32 `json:"recipe,omitempty"` // explicit RecipeNetworkID
	Item   string `json:"item,omitempty"`   // output name substring when recipe is 0
	Mode   string `json:"mode,omitempty"`   // "auto" (default, recipe book) or "craft" (grid)
	Count  int    `json:"count,omitempty"`  // NumberOfCrafts, default 1
	Net    *int32 `json:"net,omitempty"`    // diagnostic override for the source stack network id
	// Consume and Total override the two counts the craft trailer derives from
	// Count, so a sweep can vary ONE of {times, consume, place total} at a time.
	// The live host rejects a 16-craft request with status=21
	// ConsumedTooMuchFromSlot while the grid holds 57, so the rule it applies is
	// not `consume <= slot count` and has to be isolated by measurement.
	Consume *int `json:"consume,omitempty"`
	Total   *int `json:"total,omitempty"`
	Results *int `json:"results,omitempty"`
	// Grid is the crafting-input slot the Consume action names. The 2x2 grid inside the
	// player inventory is 28..31; an open crafting table adds a 3x3 grid at 32..40, and
	// a Consume that names the wrong one is answered by killing the session (measured
	// 2026-12-02: grid filled at 32, Consume naming 31 -> connection died).
	Grid *int `json:"grid,omitempty"`
	// SkipResults drops the CraftResults action from a craft request.
	//
	// gophertunnel's own documentation for CraftResultsDeprecatedStackRequestAction says
	// it is "an additional, deprecated packet sent by the client after crafting... It
	// shouldn't be used." The host has no need for it, and its 685 body is the one action
	// this harness cannot get parsed: measured 2026-12-02, a 0-item list needs 4 extra
	// bytes and a 1-item list survives no padding at all. Dropping it leaves
	// CraftRecipe + Consume + output, which is a complete craft.
	SkipResults *bool `json:"skipresults,omitempty"`
	// Cursor moves the craft output onto the CURSOR instead of a free inventory slot, which
	// is the shape the live client used for the one craft this host answered status=0:
	// `Take(n=4 ctr=60 slot=50 net=-361 -> ctr=59 slot=0)`.
	Cursor *bool `json:"cursor,omitempty"`
	// Stages truncates a craft request to its first N actions, to bisect which action
	// a 1.21.0 host refuses to parse (0 = all four).
	Stages *int `json:"stages,omitempty"`
	// Out selects the output action: "take" (the shape this host is measured to
	// accept) or "place" (what a 1.26.60 client sends). Default take.
	Out string `json:"out,omitempty"`
	// Pad appends that many empty filter strings, one byte each, to bisect the
	// expected length of a hand-built stack request.
	Pad int `json:"pad,omitempty"`
	// Block interaction (blockclick.go): BlockX/Y/Z is the target block,
	// Face is the clicked face, ActionType is a protocol.UseItemAction* value.
	BlockX         *int32  `json:"bx,omitempty"`
	BlockY         *int32  `json:"by,omitempty"`
	BlockZ         *int32  `json:"bz,omitempty"`
	Face           *int32  `json:"face,omitempty"`
	ActionType     *uint32 `json:"action_type,omitempty"`
	BlockRuntimeID *uint32 `json:"block_runtime_id,omitempty"`
	// BlockName is the case-insensitive identifier hint for "clickname". The
	// target position and runtime ID are resolved from the UpdateBlock stream,
	// because relative /setblock staging chooses coordinates on the host.
	BlockName string `json:"block,omitempty"`
	// Generic world interactions (interact.go). Action is the protocol.PlayerAction*
	// id for "playeraction" and a packet.InteractAction* id for "entity". Rx/Ry/Rz
	// is the ResultPosition of a PlayerAction and defaults to BlockX/Y/Z. Entity is
	// the target runtime ID. HeldItem is an item name resolved through GameData.
	// Hotbar is an alias for Slot so scripts can spell the hotbar slot either way.
	Action  *int32  `json:"action,omitempty"`
	ResultX *int32  `json:"rx,omitempty"`
	ResultY *int32  `json:"ry,omitempty"`
	ResultZ *int32  `json:"rz,omitempty"`
	Entity  *uint64 `json:"entity,omitempty"`
	// EntityName selects a target entity by substring of its AddActor EntityType
	// (e.g. "villager"), resolving the runtime ID from packets seen this session.
	// Set this INSTEAD of Entity when the runtime ID is not known ahead of time.
	EntityName string `json:"entity_name,omitempty"`
	HeldItem   string `json:"held_item,omitempty"`
	Hotbar     *int   `json:"hotbar,omitempty"`
	// Slot command: Window is the container ID from ContainerOpen; Src/Dst are
	// explicit source/destination container IDs (they override Window). SrcSlot
	// and DstSlot are indices inside those containers; Op is "take" (default) or
	// "place". Dst (json:"dst") is reused as the destination container ID here,
	// while Slot is the default source slot.
	Window  *int `json:"window,omitempty"`
	Src     *int `json:"src,omitempty"`
	SrcSlot *int `json:"srcslot,omitempty"`
	DstSlot *int `json:"dstslot,omitempty"`
	// TraceID narrows a "trace" command to one packet ID (0 = every packet).
	TraceID uint32 `json:"id,omitempty"`
	// Hex is a raw payload for "raw", sent verbatim as packet "id" (default
	// 147, ItemStackRequest). It bypasses the adapter's marshal completely, so
	// it is the only way to bisect what the host expects byte by byte.
	Hex string `json:"hex,omitempty"`
	// WireID overrides the header packet ID used by "raw" when the adapter ROM
	// renumbers this packet family. The script-level "id" doubles as the trace
	// filter (TraceID), so an adapter whose wire IDs differ from the native
	// model (proto 1001 renumbers ModalFormResponse to 93 while player-skin
	// keeps 101) sends raw packet.Unknown through a type switch keyed by the
	// marshals map, which panics on ID collisions. Sending a real typed packet
	// through ConvertFromLatest avoids that switch entirely.
	WireID *uint32 `json:"wire_id,omitempty"`
	// Full asks "trace" to emit the complete packet payload instead of the
	// first 48 bytes, so attribute values later in an UpdateAttributes list
	// (e.g. minecraft:health) can be decoded by the caller.
	Full bool `json:"full,omitempty"`
}

type result struct {
	OK       bool            `json:"ok"`
	Cmd      string          `json:"cmd"`
	Detail   string          `json:"detail,omitempty"`
	Error    string          `json:"error,omitempty"`
	Quit     bool            `json:"quit,omitempty"`
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
}

func okResult(cmd, detail string) result {
	return result{OK: true, Cmd: cmd, Detail: detail}
}

func errResult(cmd string, err error) result {
	return result{OK: false, Cmd: cmd, Error: err.Error()}
}

func (s *session) requireJoined(cmd string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.joined {
		return fmt.Errorf("%s requires a successful join first", cmd)
	}
	return nil
}

// compare evaluates one assert. Numeric comparisons coerce both sides to
// float64; bool/string use equality or substring matching.
func compare(actual any, op string, want any) (bool, string) {
	asFloat := func(v any) (float64, bool) {
		switch n := v.(type) {
		case float64:
			return n, true
		case float32:
			return float64(n), true
		case int:
			return float64(n), true
		case int32:
			return float64(n), true
		case int64:
			return float64(n), true
		case uint8:
			return float64(n), true
		case uint16:
			return float64(n), true
		case uint32:
			return float64(n), true
		case uint64:
			return float64(n), true
		case json.Number:
			f, err := n.Float64()
			return f, err == nil
		}
		return 0, false
	}
	af, aNum := asFloat(actual)
	wf, wNum := asFloat(want)
	if aNum && wNum {
		switch op {
		case ">":
			return af > wf, fmt.Sprintf("%v %s %v", af, op, wf)
		case ">=":
			return af >= wf, fmt.Sprintf("%v %s %v", af, op, wf)
		case "<":
			return af < wf, fmt.Sprintf("%v %s %v", af, op, wf)
		case "<=":
			return af <= wf, fmt.Sprintf("%v %s %v", af, op, wf)
		case "==", "=", "":
			return af == wf, fmt.Sprintf("%v == %v", af, wf)
		case "!=":
			return af != wf, fmt.Sprintf("%v != %v", af, wf)
		}
	}
	as, aStr := actual.(string)
	ws, wStr := want.(string)
	if op == "contains" && aStr && wStr {
		return strings.Contains(as, ws), fmt.Sprintf("%q contains %q", as, ws)
	}
	switch op {
	case "==", "=", "":
		return fmt.Sprint(actual) == fmt.Sprint(want), fmt.Sprintf("%v == %v", actual, want)
	case "!=":
		return fmt.Sprint(actual) != fmt.Sprint(want), fmt.Sprintf("%v != %v", actual, want)
	default:
		return false, fmt.Sprintf("operator %q not applicable to %T vs %T", op, actual, want)
	}
}

// resolveBlockIDName is the small hash-vs-index choice used by clickname. With
// StartGame UseBlockNetworkIDHashes, UpdateBlock carries a state hash instead
// of a dense palette index; HashToState is the faithful inverse of StateHash.
// A dense index outside the palette is reported with ok=false (skip), while an
// unknown hash is an error: it is likely a custom resource-pack block.
func resolveBlockIDName(proto int32, id uint32, hashed bool) (name string, ok bool, err error) {
	if hashed {
		name, _, ok = blocktranslate.HashToState(proto, id)
		if !ok {
			return "", false, fmt.Errorf("hash 0x%08x is not in the pinned palette for protocol %d", id, proto)
		}
		return name, true, nil
	}
	reg, err := blocktranslate.NativeRegistry(proto)
	if err != nil {
		return "", false, fmt.Errorf("block registry %d unavailable: %w", proto, err)
	}
	name, _, ok = reg.RuntimeIDToState(id)
	return name, ok, nil
}

// resolveBlockName walks the ordered UpdateBlock log newest-first and returns
// the newest live block whose identifier contains the hint. Entries at a
// position already seen (including air) are skipped: the newer announcement
// supersedes them, exactly as the host's final state does.
func (s *session) resolveBlockName(hint string) (protocol.BlockPos, uint32, error) {
	want := strings.ToLower(strings.TrimSpace(hint))
	if want == "" {
		return protocol.BlockPos{}, 0, fmt.Errorf("clickname needs block (a substring of the block identifier)")
	}
	s.mu.Lock()
	hashed := s.gd.UseBlockNetworkIDHashes
	events := append([]updateBlockEvent(nil), s.blockEvents...)
	proto := s.proto
	if proto == 0 {
		proto = s.cfg.proto
	}
	s.mu.Unlock()
	if proto == 0 {
		proto = blocktranslate.NativeProtocol
	}
	seen := make(map[protocol.BlockPos]bool)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if seen[e.pos] {
			continue
		}
		seen[e.pos] = true
		if e.id == 0 {
			continue // the slot was cleared after this announcement
		}
		name, ok, err := resolveBlockIDName(proto, e.id, hashed)
		if err != nil {
			return protocol.BlockPos{}, 0, err
		}
		if !ok || !strings.Contains(strings.ToLower(name), want) {
			continue
		}
		return e.pos, e.id, nil
	}
	return protocol.BlockPos{}, 0, fmt.Errorf("clickname %q matched no UpdateBlock (run the staged setblock and wait)", hint)
}

// clickNameCommand resolves the newest live UpdateBlock matching the block
// hint and clicks it through the same path as `click`. Relative /setblock
// staging chooses the coordinates on the host, so the script names the block.
func (s *session) clickNameCommand(c command) result {
	const cmd = "clickname"
	if c.BlockX != nil || c.BlockY != nil || c.BlockZ != nil {
		return errResult(cmd, fmt.Errorf("clickname rejects absolute bx/by/bz; the block is resolved from UpdateBlock"))
	}
	s.mu.Lock()
	beforeOpens := s.containerOpens
	s.mu.Unlock()
	pos, runtimeID, err := s.resolveBlockName(c.BlockName)
	if err != nil {
		return errResult(cmd, err)
	}
	bx, by, bz := pos.X(), pos.Y(), pos.Z()
	res := s.blockClick(cmd, command{
		Cmd: cmd, BlockX: &bx, BlockY: &by, BlockZ: &bz,
		BlockRuntimeID: &runtimeID,
		Face:           c.Face, ActionType: c.ActionType,
		HeldItem: c.HeldItem, Hotbar: c.Hotbar,
	})
	if !res.OK {
		return res
	}
	// A queued interaction is not an opened screen (openWorkbench lesson):
	// wait for a NEW ContainerOpen before reporting success.
	if !s.waitNewContainerOpen(beforeOpens, 1500*time.Millisecond) {
		return errResult(cmd, fmt.Errorf("clickname %q clicked (%d,%d,%d) id=%d but the host sent no ContainerOpen",
			c.BlockName, bx, by, bz, runtimeID))
	}
	return okResult(cmd, fmt.Sprintf("opened %s at (%d,%d,%d) runtime_id=%d (ContainerOpen)",
		c.BlockName, bx, by, bz, runtimeID))
}

func (s *session) exec(c command) result {
	cmd := strings.ToLower(strings.TrimSpace(c.Cmd))
	switch cmd {
	case "join":
		addr := c.Addr
		if addr == "" {
			addr = s.cfg.addr
		}
		if addr == "" {
			return errResult(cmd, fmt.Errorf("join needs an addr (command field or -addr/-direct)"))
		}
		direct := s.cfg.direct
		if c.Direct != nil {
			direct = *c.Direct
		}
		if err := s.join(addr, direct, c.Proto, c.Name); err != nil {
			s.mu.Lock()
			s.errorText = err.Error()
			s.mu.Unlock()
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("joined %s proto=%d spawn_ms=%d direct=%t",
			addr, s.proto, s.spawnMS, direct))

	case "wait":
		if c.MS <= 0 {
			return errResult(cmd, fmt.Errorf("wait needs ms > 0"))
		}
		t := time.NewTimer(time.Duration(c.MS) * time.Millisecond)
		defer t.Stop()
		select {
		case <-t.C:
			return okResult(cmd, fmt.Sprintf("waited %d ms", c.MS))
		case <-s.dead:
			return errResult(cmd, fmt.Errorf("connection died during wait"))
		case <-s.ctx.Done():
			return errResult(cmd, fmt.Errorf("stopped during wait"))
		}

	case "move":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		s.mu.Lock()
		if c.X != nil {
			s.pos[0] = *c.X
		}
		if c.Y != nil {
			s.pos[1] = *c.Y
		}
		if c.Z != nil {
			s.pos[2] = *c.Z
		}
		p := []float32{s.pos.X(), s.pos.Y(), s.pos.Z()}
		s.mu.Unlock()
		return okResult(cmd, fmt.Sprintf("position=%v (applied on next PlayerAuthInput)", p))

	case "look":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		s.mu.Lock()
		if c.Yaw != nil {
			s.yaw = *c.Yaw
			s.headYaw = *c.Yaw
		}
		if c.Pitch != nil {
			s.pitch = *c.Pitch
		}
		yaw, pitch := s.yaw, s.pitch
		s.mu.Unlock()
		return okResult(cmd, fmt.Sprintf("yaw=%.3f pitch=%.3f", yaw, pitch))

	case "jump":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		s.mu.Lock()
		s.wantJump = true
		s.mu.Unlock()
		return okResult(cmd, "jump queued for the next PlayerAuthInput")

	case "sneak", "sprint":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		on := true
		if c.On != nil {
			on = *c.On
		}
		s.mu.Lock()
		if cmd == "sneak" {
			s.sneaking = on
		} else {
			s.sprinting = on
		}
		s.mu.Unlock()
		return okResult(cmd, fmt.Sprintf("%s=%t", cmd, on))

	case "chat":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		if c.Message == "" {
			return errResult(cmd, fmt.Errorf("chat needs a message"))
		}
		err := s.send(&packet.Text{
			TextType:   packet.TextTypeChat,
			SourceName: s.name,
			Message:    c.Message,
		})
		if err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent chat %q", c.Message))

	case "command":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		if c.Message == "" {
			return errResult(cmd, fmt.Errorf("command needs a message (with or without the leading /)"))
		}
		line := c.Message
		// The CommandLine is the raw entered line WITHOUT the leading slash:
		// with it, BDS parses an empty command name and answers
		// commands.generic.syntax (measured 2026-11-25, direct at 685 and
		// through the relay at 2225 alike).
		line = strings.TrimPrefix(line, "/")
		// Slash commands go through CommandRequest, not Text: modern Bedrock
		// treats a leading '/' in Text as plain chat, so /give silently did
		// nothing until this was added (measured 2026-11-25).
		//
		// RequestID must stay empty for a player origin: the field is only used
		// by websocket origins, and a non-empty value makes BDS answer
		// commands.generic.syntax instead of running the command.
		//
		// The origin UUID must be the login identity: BDS resolves a player
		// origin back to the connecting player through it.
		version := c.Version
		if version == "" {
			// 1.26.x (native 2225) requires the literal string "latest"; a numeric
			// string is rejected with a boilerplate packet-77 violation. Older
			// codecs (671/685) parse Version as a varint and need a number here.
			if s.cfg.proto == 2225 {
				version = "latest"
			} else {
				version = "1"
			}
		}
		origin := s.identity
		switch strings.ToLower(strings.TrimSpace(c.Origin)) {
		case "", "identity":
		case "nil":
			origin = uuid.Nil
		case "random":
			origin = uuid.New()
		default:
			return errResult(cmd, fmt.Errorf("origin must be identity, nil or random"))
		}
		err := s.runCommand(line, origin, version)
		if err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent CommandRequest %q", line))

	case "openworkbench":
		// Place a crafting table and OPEN it, retrying until the host announces the new
		// block. This exists because every stack request whose destination is a crafting
		// grid or the cursor answers 50 FailedToValidateDstSlot until a screen is open,
		// and a screen only opens when a click echoes the block's real runtime ID.
		//
		// The bot's own s.pos is NOT the position the server resolves `~` against (it is
		// off by a block after the spawn fall), so the table is placed with a relative
		// command and the position is read back from the UpdateBlock the host sends.
		pos, err := s.openWorkbench()
		if err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("opened workbench at (%d,%d,%d)", pos.X(), pos.Y(), pos.Z()))

	case "hotbar":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		if c.Slot == nil || *c.Slot < 0 || *c.Slot > 8 {
			return errResult(cmd, fmt.Errorf("hotbar needs slot in 0..8"))
		}
		slot := byte(*c.Slot)
		err := s.send(&packet.MobEquipment{
			EntityRuntimeID: s.gd.EntityRuntimeID,
			NewItem:         protocol.ItemInstance{},
			InventorySlot:   slot,
			HotBarSlot:      slot,
			WindowID:        0,
		})
		if err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("hotbar slot=%d", slot))

	case "blockid":
		// What `/setblock` produced: every position whose runtime ID is known, highest
		// first, so the operator can see which block is the one just placed.
		s.mu.Lock()
		type row struct {
			pos protocol.BlockPos
			id  uint32
		}
		rows := make([]row, 0, len(s.blocks))
		for pos, id := range s.blocks {
			rows = append(rows, row{pos, id})
		}
		s.mu.Unlock()
		if len(rows) == 0 {
			return errResult(cmd, fmt.Errorf("no UpdateBlock seen yet; run a /setblock first"))
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].pos.Y() > rows[j].pos.Y() })
		parts := make([]string, 0, len(rows))
		for _, r := range rows {
			parts = append(parts, fmt.Sprintf("(%d,%d,%d)=%d", r.pos.X(), r.pos.Y(), r.pos.Z(), r.id))
		}
		return okResult(cmd, strings.Join(parts, " "))

	case "click":
		// Right-click a block the way a vanilla client does, by attaching a
		// UseItemTransactionData to the next PlayerAuthInput tick. This is what
		// opens a furnace / anvil / smithing table / villager trade screen, so
		// the relay's ContainerOpen translation can be exercised end to end.
		return s.blockClick(c.Cmd, c)

	case "clickname":
		return s.clickNameCommand(c)

	case "playeraction":
		return s.playerActionCommand(c)

	case "useitem":
		return s.useItemCommand(c)

	case "useitemstandalone":
		return s.useItemStandaloneCommand(c)

	case "entity":
		return s.entityCommand(c)

	case "attack":
		return s.attackCommand(c)

	case "useentity":
		return s.useEntityCommand(c)

	case "entities":
		// Runtime IDs of every entity the host announced with AddActor/AddPlayer.
		// A script can target one with {"cmd":"entity","entity_name":"villager"}
		// instead of hardcoding an ID that is only valid for one session.
		s.mu.Lock()
		rows := make([]string, 0, len(s.entities))
		for _, e := range s.entities {
			rows = append(rows, fmt.Sprintf("%s rid=%d pos=(%.1f,%.1f,%.1f)",
				e.kind, e.runtimeID, e.pos.X(), e.pos.Y(), e.pos.Z()))
		}
		s.mu.Unlock()
		if len(rows) == 0 {
			return errResult(cmd, fmt.Errorf("no AddActor/AddPlayer seen yet"))
		}
		return okResult(cmd, strings.Join(rows, " | "))

	case "console":
		return s.runConsoleCommand(c.Message)

	case "slot":
		return s.slotCommand(c)

	case "form":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		if c.FormID == nil {
			return errResult(cmd, fmt.Errorf("form needs form_id"))
		}
		response := c.Response
		if response == "" {
			response = "null"
		}
		err := s.send(&packet.ModalFormResponse{
			FormID:       *c.FormID,
			ResponseData: protocol.Option([]byte(response)),
		})
		if err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("form %d answered with %s", *c.FormID, response))

	case "assert":
		if c.Metric == "" {
			return errResult(cmd, fmt.Errorf("assert needs a metric"))
		}
		snap := s.snapshot()
		actual, found := snap[c.Metric]
		if !found {
			// Packet counters are exposed as packet_<Name>/sent_<Name>.
			return errResult(cmd, fmt.Errorf("unknown metric %q (use dump to list metrics)", c.Metric))
		}
		pass, detail := compare(actual, c.Op, c.Value)
		if !pass {
			return result{OK: false, Cmd: cmd,
				Error: fmt.Sprintf("assert FAILED: %s = %v, want %s %v (%s)", c.Metric, actual, c.Op, c.Value, detail)}
		}
		return okResult(cmd, fmt.Sprintf("assert %s: %s", c.Metric, detail))

	case "recipes":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		s.mu.Lock()
		total := len(s.craft.recipes)
		want := strings.ToLower(c.Item)
		limit := 20
		var lines []string
		nameless := 0
		for _, r := range s.craft.recipes {
			if r.namelessInputs() > 0 {
				nameless++
			}
			if want != "" {
				hit := false
				for _, o := range r.Outputs {
					if strings.Contains(strings.ToLower(o), want) {
						hit = true
						break
					}
				}
				if !hit {
					continue
				}
			}
			if len(lines) < limit {
				lines = append(lines, r.String())
			}
		}
		s.mu.Unlock()
		detail := fmt.Sprintf("%d captured recipes (%d with nameless inputs)", total, nameless)
		if want != "" {
			detail = fmt.Sprintf("%d recipes matching %q: %s", len(lines), want, strings.Join(lines, " | "))
		}
		return okResult(cmd, detail)

	case "craft":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		mode := strings.ToLower(strings.TrimSpace(c.Mode))
		if mode == "" {
			mode = "auto"
		}
		// "zero" sends a request with NO actions at all. It is the only neutral
		// probe in this harness: it names no slot, no stack, no recipe and no
		// creative index, so nothing about it can be semantically invalid. If the
		// host terminates the session even for this, the problem is the ENVELOPE
		// (where/how the request is carried), not the content. If it answers —
		// even with a non-zero status — the envelope is right and only the action
		// bodies are in question. Measured 2026-11-26: every content-bearing
		// request (CraftCreative with the host's own creative index, CraftRecipe
		// with the host's own recipe id) killed the session at 1.21.0.03,
		// 1.21.20.03 AND 1.26.45.01, while a request-free session survived 9 s.
		if mode == "zero" {
			reqID := s.nextCraftRequestID()
			pk := &packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{
				RequestID:   reqID,
				FilterCause: stackFilterCauseNone,
			}}}
			if err := s.sendStackRequest(pk); err != nil {
				return errResult(cmd, err)
			}
			return okResult(cmd, fmt.Sprintf("sent ItemStackRequest req=%d mode=zero (0 actions)", reqID))
		}
		// "probe" validates the request HEADER with an action the host is known
		// to parse (Take), so it needs no recipe and no ingredients: any answer
		// at all — even a non-zero status — proves the envelope is right and
		// that only the craft action's body is in question.
		if mode == "probe" {
			pk, reqID, err := s.probeRequest()
			if err != nil {
				return errResult(cmd, err)
			}
			if err := s.sendStackRequest(pk); err != nil {
				return errResult(cmd, err)
			}
			return okResult(cmd, fmt.Sprintf("sent ItemStackRequest req=%d mode=probe (Take, empty slot)", reqID))
		}
		r, err := s.pickRecipe(c.Recipe, c.Item)
		if err != nil {
			return errResult(cmd, err)
		}
		if mode != "auto" && mode != "auto1" && mode != "craft" && mode != "control" {
			return errResult(cmd, fmt.Errorf("craft mode must be auto, auto1, craft, control or probe"))
		}
		crafts := c.Count
		if crafts <= 0 {
			crafts = 1
		}
		consumeOverride, totalOverride, resultsOverride := 0, 0, 0
		if c.Consume != nil {
			consumeOverride = *c.Consume
		}
		if c.Total != nil {
			totalOverride = *c.Total
		}
		if c.Results != nil {
			resultsOverride = *c.Results
		}
		ov := craftOverrides{Consume: consumeOverride, Total: totalOverride, Results: resultsOverride, UseTake: true}
		if strings.EqualFold(strings.TrimSpace(c.Out), "place") {
			ov.UseTake = false
		}
		if c.Grid != nil {
			ov.Grid = byte(*c.Grid)
		}
		if c.Stages != nil {
			ov.Stages = *c.Stages
		}
		if c.Pad > 0 {
			ov.Pad = c.Pad
		}
		if c.SkipResults != nil {
			ov.SkipResults = *c.SkipResults
		}
		if c.Cursor != nil {
			ov.Cursor = *c.Cursor
		}
		pk, reqID, err := s.craftRequest(r, mode, byte(crafts), ov)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		grid := ov.Grid
		if grid == 0 {
			grid = botGridSlot
		}
		return okResult(cmd, fmt.Sprintf("sent ItemStackRequest req=%d mode=%s recipe=%d (%s out=%v times=%d consume=%d total=%d results=%d grid=%d gridNet=%d)",
			reqID, mode, r.NetworkID, r.RecipeID, r.Outputs, crafts, consumeOverride, totalOverride, resultsOverride, grid, s.gridNet(grid)))

	case "creative":
		// Item source for an offline BDS: /give needs an operator, and
		// permissions.json refuses an entry without an XUID, which offline mode
		// never has (measured 2026-11-25). Creative mode is reachable from
		// server.properties instead, and CraftCreative needs no permission.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		pk, reqID, entry, err := s.creativeRequest(c.Item, c.Pad)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent CraftCreative req=%d %s creativeID=%d x%d",
			reqID, entry.Name, entry.NetworkID, entry.Count))

	case "collect":
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		pk, reqID, slot, err := s.collectRequest(byte(c.Count))
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent Take from created-output req=%d -> inventory slot %d", reqID, slot))

	case "invmove":
		// Calibration primitive: a plain inventory-to-inventory Take with explicit
		// slots, so the (container, slot, stackNetworkID) triple can be swept and
		// the slot mapping proved instead of assumed.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		src := byte(0)
		if c.Slot != nil {
			src = byte(*c.Slot)
		}
		dst := byte(10)
		if c.Dst != nil {
			dst = byte(*c.Dst)
		}
		pk, reqID, err := s.moveRequest(src, dst, byte(c.Count), c.Net)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent Take inventory[%d] -> inventory[%d] req=%d", src, dst, reqID))

	case "openinv":
		// ★ MEASURED 2026-12-02: the bot could not touch the cursor or the crafting
		// grid until it announced that the inventory screen was open. A real client
		// sends Interact(OpenInventory) the moment the player taps the inventory
		// button, and the host then treats the player's own container as open, which
		// is what makes cursor (59) and CraftingInput (13) slots addressable.
		// Without it: Place(inventory -> cursor) answers status=50 and
		// Place(inventory -> grid) drops the session.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		if err := s.send(&packet.Interact{
			ActionType:            packet.InteractActionOpenInventory,
			TargetEntityRuntimeID: 0,
		}); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, "sent Interact(OpenInventory)")

	case "gridfill":
		// Put a stack into the player's own crafting grid so a manual-grid craft
		// has something to consume. Without this every craft probe ran against an
		// empty grid and the host answered status=7 for that reason alone.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		gridSlot := byte(botGridSlot)
		if c.Slot != nil {
			gridSlot = byte(*c.Slot)
		}
		pk, reqID, srcSlot, err := s.gridFillRequest(byte(c.Count), gridSlot, -1)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent Take inventory[%d] -> cursor req=%d", srcSlot, reqID))

	case "gridlift":
		// Step 1 of the grid fill with an EXPLICIT source slot, byte for byte the
		// move the live client made from a cold start (2026-12-02 20:34:55):
		//
		//	Take(n=64 ctr=29 slot=13 net=445 -> ctr=59 slot=0)   -> status=0
		//
		// `gridfill` picks the first occupied slot, which is the hotbar; the live
		// client used a backpack slot (container 29, slot 13). This command exists
		// so a sweep can reproduce the accepted triple exactly instead of hoping
		// the auto-pick lands on it.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		srcHint := -1
		if c.Slot != nil {
			srcHint = *c.Slot
		}
		pk, reqID, srcSlot, err := s.gridFillRequest(byte(c.Count), botGridSlot, srcHint)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent Take inventory[%d] -> cursor req=%d", srcSlot, reqID))

	case "cursor":
		// Signal the start (count=0) or end (count=1) of a cursor drag.
		//
		// ★ Why this exists (2026-12-02). Every harness request whose DESTINATION is the
		// cursor (ctr=59) answers status=50 FailedToValidateDstSlot, while the live
		// client's identical Take answered 0 — and the live session tallied
		// ServerboundCursorItemDrag=10 against 0 for the harness. This packet is the
		// client's "I am dragging a stack on the cursor" declaration; a host that never
		// sees it has no reason to consider the cursor a legal slot. ContainerOpen is
		// the other candidate (12 in the live session, 0 for the harness), but
		// Interact(OpenInventory) does not produce one, so the drag flag is the
		// mechanism the harness can actually exercise.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		state := uint8(packet.CursorItemDragStart)
		if c.Count == 1 {
			state = packet.CursorItemDragStop
		}
		if err := s.send(&packet.ServerboundCursorItemDrag{State: state}); err != nil {
			return errResult(cmd, err)
		}
		name := "start"
		if state == packet.CursorItemDragStop {
			name = "stop"
		}
		return okResult(cmd, fmt.Sprintf("sent ServerboundCursorItemDrag(%s)", name))

	case "gridput":
		// Direct inventory -> crafting grid, no cursor. See gridPutRequest for why the
		// cursor route is unusable from the harness.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		srcSlot := byte(0)
		if c.Slot != nil {
			srcSlot = byte(*c.Slot)
		}
		gridSlot := byte(botGridSlot)
		if c.Dst != nil {
			gridSlot = byte(*c.Dst)
		}
		useTake := c.Out == "take"
		pk, reqID, err := s.gridPutRequest(srcSlot, byte(c.Count), gridSlot, useTake)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		verb := "Place"
		if useTake {
			verb = "Take"
		}
		return okResult(cmd, fmt.Sprintf("sent %s inventory[%d] -> crafting grid slot %d req=%d", verb, srcSlot, gridSlot, reqID))

	case "gridtop":
		// Step 2 of the grid fill: cursor -> crafting grid, which is the move the real
		// client actually made (`Place(ctr=59 slot=0 -> ctr=13 slot=31)`).
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		gridSlot := byte(botGridSlot)
		if c.Slot != nil {
			gridSlot = byte(*c.Slot)
		}
		pk, reqID, err := s.gridTopRequest(byte(c.Count), gridSlot)
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent Place cursor -> crafting grid slot %d req=%d", gridSlot, reqID))

	case "raw":
		// Byte-level bisect of a packet the adapter encodes wrong. Sent as
		// packet.Unknown so nothing between here and the socket rewrites the
		// payload: whatever hex is in the script is exactly what the host
		// parses.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		payload, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(c.Hex), "0x"))
		if err != nil {
			return errResult(cmd, fmt.Errorf("hex: %w", err))
		}
		id := c.TraceID
		if c.WireID != nil {
			id = *c.WireID
		}
		if id == 0 {
			id = 147 // ItemStackRequest
		}
		if err := s.send(&packet.Unknown{PacketID: id, Payload: payload}); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent %d raw bytes as packet %d", len(payload), id))

	case "formraw":
		// Typed-packet form response through ConvertFromLatest. With no
		// "response" (or "cancel") it sends a native UserClosed cancel;
		// otherwise ResponseData is the response string verbatim. This is
		// the path unaffected by the proto-1001 ID-collision panic that
		// packet.Unknown raw sends hit.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		var formID uint32
		if c.FormID == nil {
			s.mu.Lock()
			if !s.hasLastForm {
				s.mu.Unlock()
				return errResult(cmd, fmt.Errorf("formraw needs form_id or a received form"))
			}
			formID = s.lastFormID
			s.mu.Unlock()
		} else {
			formID = *c.FormID
		}
		pk := &packet.ModalFormResponse{FormID: formID}
		cancelled := false
		if c.Response == "" || c.Response == "cancel" {
			pk.CancelReason = protocol.Option(uint8(packet.ModalFormCancelReasonUserClosed))
			cancelled = true
		} else {
			pk.ResponseData = protocol.Option([]byte(c.Response))
		}
		if err := s.send(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("formraw %d sent (response %q cancelled=%v)", formID, c.Response, cancelled))

	case "trace":
		// Raw payloads as gophertunnel wrote them, newest last. The only way to
		// tell "the adapter encoded it wrong" from "the adapter was never
		// asked": the hex here is post-ConvertFromLatest, so a bare action id
		// (no variant varuint32) proves the 1.21.0 marshal ran.
		if err := s.requireJoined(cmd); err != nil {
			return errResult(cmd, err)
		}
		limit := c.Count
		if limit <= 0 {
			limit = 8
		}
		s.mu.Lock()
		remote := ""
		if s.conn != nil {
			remote = s.conn.RemoteAddr().String()
		}
		var lines []string
		for i := len(s.packetTrace) - 1; i >= 0 && len(lines) < limit; i-- {
			e := s.packetTrace[i]
			if c.TraceID != 0 && e.id != c.TraceID {
				continue
			}
			dir := "in"
			if e.dst == remote && e.dst != "" {
				dir = "out"
			}
			hx := e.hex
			if c.Full {
				hx = fmt.Sprintf("%x", e.raw)
			}
			lines = append(lines, fmt.Sprintf("%s id=%d len=%d hex=%s", dir, e.id, e.length, hx))
		}
		s.mu.Unlock()
		for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
			lines[i], lines[j] = lines[j], lines[i]
		}
		if len(lines) == 0 {
			return okResult(cmd, "no packets traced yet")
		}
		return okResult(cmd, strings.Join(lines, " | "))

	case "dump":
		return result{OK: true, Cmd: cmd, Snapshot: s.snapshotJSON()}

	case "quit":
		return result{OK: true, Cmd: cmd, Quit: true, Detail: "shutting down"}

	default:
		return errResult(cmd, fmt.Errorf("unknown command %q (join|wait|move|look|jump|sneak|sprint|chat|hotbar|click|playeraction|useitem|entity|attack|entities|console|slot|form|recipes|creative|collect|craft|trace|assert|dump|quit)", c.Cmd))
	}
}
