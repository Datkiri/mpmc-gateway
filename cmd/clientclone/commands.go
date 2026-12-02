package main

// Command interface. One JSON object per line, read from -script or stdin.
// Every command answers with one JSON line, so the client can be driven from a
// terminal, a shell pipe, or a test harness without a GUI.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"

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
	// TraceID narrows a "trace" command to one packet ID (0 = every packet).
	TraceID uint32 `json:"id,omitempty"`
	// Hex is a raw payload for "raw", sent verbatim as packet "id" (default
	// 147, ItemStackRequest). It bypasses the adapter's marshal completely, so
	// it is the only way to bisect what the host expects byte by byte.
	Hex string `json:"hex,omitempty"`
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
			version = "1"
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
		err := s.send(&packet.CommandRequest{
			CommandLine: line,
			CommandOrigin: protocol.CommandOrigin{
				Origin: protocol.CommandOriginPlayer,
				UUID:   origin,
			},
			Version: version,
		})
		if err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent CommandRequest %q", line))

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

	case "click":
		// Right-click a block the way a vanilla client does, by attaching a
		// UseItemTransactionData to the next PlayerAuthInput tick. This is what
		// opens a furnace / anvil / smithing table / villager trade screen, so
		// the relay's ContainerOpen translation can be exercised end to end.
		return s.blockClick(c.Cmd, c)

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
		if mode != "auto" && mode != "craft" && mode != "control" {
			return errResult(cmd, fmt.Errorf("craft mode must be auto, craft, control or probe"))
		}
		crafts := c.Count
		if crafts <= 0 {
			crafts = 1
		}
		pk, reqID, err := s.craftRequest(r, mode, byte(crafts))
		if err != nil {
			return errResult(cmd, err)
		}
		if err := s.sendStackRequest(pk); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent ItemStackRequest req=%d mode=%s recipe=%d (%s out=%v)",
			reqID, mode, r.NetworkID, r.RecipeID, r.Outputs))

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
		if id == 0 {
			id = 147 // ItemStackRequest
		}
		if err := s.send(&packet.Unknown{PacketID: id, Payload: payload}); err != nil {
			return errResult(cmd, err)
		}
		return okResult(cmd, fmt.Sprintf("sent %d raw bytes as packet %d", len(payload), id))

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
			lines = append(lines, fmt.Sprintf("%s id=%d len=%d hex=%s", dir, e.id, e.length, e.hex))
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
		return errResult(cmd, fmt.Errorf("unknown command %q (join|wait|move|look|jump|sneak|sprint|chat|hotbar|form|recipes|creative|collect|craft|trace|assert|dump|quit)", c.Cmd))
	}
}
