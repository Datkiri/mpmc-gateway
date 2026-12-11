package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/nbt"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"

	"bedrock-cross-version-relay/internal/blocktranslate"
)

// audit.go — measure the terrain payload GOING OUT to the client instead of guessing.
//
// Background: a 1.26.51 client (protocol 2193) spawns and then dies exactly 0.48 s after spawn
// under EVERY configuration tried (log 23:29:56 died at 0.489 s; 23:37:01 died at 0.483 s and
// 0.483 s), while a 1.26.32 client (1001, same host, same relay) plays for 1m24s normally.
// Auditor parses payload independently of the translator and checks IDs using
// the session's negotiated hash/runtime representation. IDs absent from the
// pinned vanilla snapshot may be custom states; this alone cannot prove a crash.

var (
	auditMu     sync.Mutex
	auditSeen   = map[string]int{}
	auditBadIDs int
)

func auditEnabled() bool { return auditOn }

func auditKey(k string) bool {
	auditMu.Lock()
	defer auditMu.Unlock()
	if auditSeen[k] >= 3 {
		return false
	}
	auditSeen[k]++
	return true
}

// subChunkFacts is the parse result of one subchunk payload.
type subChunkFacts struct {
	Version  byte
	Layers   byte
	Y        int8
	Bits     []byte
	Counts   []int
	IDs      []uint32
	Parsed   int
	Total    int
	HasYByte bool
	Err      error
}

// parseSubChunkPayload reads the payload using the real layout:
//
//	u8  version (8 or 9)
//	u8  storage count
//	i8  Y  (ONLY when version == 9)
//	per storage:
//	  u8  header  -> bits = header>>1, bit0 = network palette
//	  u32 x words  (words = ceil(4096 / floor(32/bits)))
//	  varint zigzag palette count
//	  palette count × varint zigzag state ID
//
// Whatever remains after the storages is NBT block-entity data (1.26.30 hosts have it; we cut it).
func parseSubChunkPayload(p []byte) subChunkFacts {
	f := subChunkFacts{Total: len(p)}
	i := 0
	if len(p) < 3 {
		f.Err = fmt.Errorf("too short (%d bytes)", len(p))
		return f
	}
	f.Version = p[i]
	i++
	f.Layers = p[i]
	i++
	if f.Version == 9 {
		if i >= len(p) {
			f.Err = fmt.Errorf("missing Y byte")
			return f
		}
		f.Y = int8(p[i])
		f.HasYByte = true
		i++
	}
	zig := func() (uint32, error) {
		u, n := binary.Uvarint(p[i:])
		if n <= 0 {
			return 0, fmt.Errorf("malformed varint @%d", i)
		}
		i += n
		if u > 0xffffffff {
			return 0, fmt.Errorf("varint overflow @%d", i)
		}
		v := uint32(u)
		return uint32(int32(v>>1) ^ -int32(v&1)), nil
	}
	for l := 0; l < int(f.Layers); l++ {
		if i >= len(p) {
			f.Err = fmt.Errorf("ran out of bytes at layer %d header", l)
			return f
		}
		h := p[i]
		i++
		bits := h >> 1
		f.Bits = append(f.Bits, bits)
		if bits == 127 {
			f.Counts = append(f.Counts, 0)
			continue
		}
		words := 0
		switch bits {
		case 0:
		case 1, 2, 3, 4, 5, 6, 8, 16:
			per := 32 / int(bits)
			words = 4096 / per
			if 4096%per != 0 {
				words++
			}
		default:
			f.Err = fmt.Errorf("bits=%d is not valid", bits)
			return f
		}
		i += words * 4
		if i > len(p) {
			f.Err = fmt.Errorf("packed indices overflow (need %d, have %d)", words*4, len(p)-(i-words*4))
			return f
		}
		count := uint32(1)
		if bits != 0 {
			c, err := zig()
			if err != nil {
				f.Err = err
				return f
			}
			count = c
		}
		f.Counts = append(f.Counts, int(count))
		if count > 1<<bits && bits != 0 {
			f.Err = fmt.Errorf("palette count %d > 2^%d", count, bits)
			return f
		}
		for k := uint32(0); k < count; k++ {
			id, err := zig()
			if err != nil {
				f.Err = err
				return f
			}
			f.IDs = append(f.IDs, id)
		}
	}
	f.Parsed = i
	return f
}

// auditSubChunk logs the structure of each entry in the SubChunk packet sent to the client.
func auditSubChunk(pk *packet.SubChunk, targetProto int32, hashed bool) {
	if !auditEnabled() {
		return
	}
	var regErr error
	slog.Info("xvrelay: AUDIT SubChunk",
		"cache", pk.CacheEnabled, "dim", pk.Dimension, "pos", pk.Position,
		"entries", len(pk.SubChunkEntries), "hashIDs", hashed)
	for idx, e := range pk.SubChunkEntries {
		raw, ok := e.RawPayload.Value()
		line := []any{
			"idx", idx, "off", e.Offset, "result", e.Result,
			"hm", e.HeightMapType, "rhm", e.RenderHeightMapType,
			"payload", len(raw), "has", ok,
		}
		// Abnormally large payload (the column record at offset 24 returned a 1.9 MB entry)
		// ⇒ dump it to disk once for offline analysis instead of guessing from the log.
		if len(raw) > 100_000 {
			line = append(line, "dumped", dumpBigPayload(raw, idx))
		}
		if !ok || e.Result != protocol.SubChunkResultSuccess {
			slog.Info("xvrelay: AUDIT entry", line...)
			continue
		}
		f := parseSubChunkPayload(raw)
		line = append(line, "ver", f.Version, "layers", f.Layers, "y", f.Y,
			"bits", f.Bits, "counts", f.Counts, "parsed", f.Parsed,
			"tail", f.Total-f.Parsed, "ids", len(f.IDs))
		if f.Err != nil {
			slog.Warn("xvrelay: AUDIT entry PARSE ERROR", append(line, "error", f.Err)...)
			continue
		}
		if f.Parsed != f.Total {
			tail := bytes.NewBuffer(raw[f.Parsed:])
			entities := 0
			var tailErr error
			var entitySizes []int
			var entityIDs []string
			for tail.Len() > 0 {
				var entity map[string]any
				start := tail.Len()
				tailErr = nbt.NewDecoderWithEncoding(tail, nbt.NetworkLittleEndian).Decode(&entity)
				if tailErr != nil {
					break
				}
				entities++
				entitySizes = append(entitySizes, start-tail.Len())
				if len(entityIDs) < 4 {
					if s, ok := entity["id"].(string); ok {
						entityIDs = append(entityIDs, s)
					} else {
						entityIDs = append(entityIDs, "<no id>")
					}
				}
			}
			if tailErr != nil {
				slog.Warn("xvrelay: AUDIT invalid block entity NBT", append(line, "error", tailErr)...)
				continue
			}
			line = append(line, "blockEntities", entities,
				"entitySizes", entitySizes, "entityIDs", entityIDs,
				"tailHeadHex", hexHead(raw[f.Parsed:], 48))
		}
		minID, maxID := uint32(0xffffffff), uint32(0)
		bad := 0
		for _, id := range f.IDs {
			if id < minID {
				minID = id
			}
			if id > maxID {
				maxID = id
			}
			found, err := blocktranslate.KnownStateID(targetProto, id, hashed)
			if err != nil {
				regErr = err
			} else if !found {
				bad++
			}
		}
		if len(f.IDs) == 0 {
			minID = 0
		}
		line = append(line, "minID", minID, "maxID", maxID, "badID", bad)
		if bad > 0 || regErr != nil {
			auditMu.Lock()
			auditBadIDs += bad
			auditMu.Unlock()
			slog.Warn("xvrelay: AUDIT palette contains IDs absent from pinned vanilla registry",
				append(line, "registryErr", regErr)...)
		} else {
			slog.Info("xvrelay: AUDIT entry OK", line...)
		}
	}
}

// hexHead returns the hex of the first n bytes — a quick fingerprint for the NBT tail.
func hexHead(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return hex.EncodeToString(b)
}

var bigDumpOnce sync.Once

// dumpBigPayload writes a >100KB SubChunk payload to log/ ONCE for offline analysis.
func dumpBigPayload(raw []byte, idx int) string {
	path := ""
	bigDumpOnce.Do(func() {
		dir := "log"
		path = filepath.Join(dir, fmt.Sprintf("big-subchunk-%s-idx%d.bin", time.Now().Format("150405"), idx))
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			path = "write error: " + err.Error()
		}
	})
	return path
}

// auditLevelChunk logs the LevelChunk shell sent to the client (request-mode or inline).
func auditLevelChunk(pk *packet.LevelChunk, targetProto int32) {
	if !auditEnabled() {
		return
	}
	lim, hasLim := pk.SubChunkLimit.Value()
	k := fmt.Sprintf("lc-%d-%v-%d", pk.SubChunkCount, hasLim, len(pk.RawPayload))
	if !auditKey(k) {
		return
	}
	slog.Info("xvrelay: AUDIT LevelChunk",
		"pos", pk.Position, "dim", pk.Dimension,
		"subChunkCount", pk.SubChunkCount, "limit", lim, "hasLimit", hasLim,
		"cache", pk.CacheEnabled, "blobs", len(pk.BlobHashes),
		"payload", len(pk.RawPayload), "target", targetProto)
}

var auditOn bool

// ── Round-trip check: encode, then decode again with the VERY codec that sends to the client ──
//
// Why: the Windows Event Log has NO crash record around 23:37:21 ⇒ the 1.26.51 client did not
// crash, it DISCONNECTED on purpose. A Bedrock client does that when it receives a packet it
// fails to decode (an ID it knows, a payload it cannot read). The relay encodes with the 2193
// codec so it never sees the error itself — but if decoding again leaves bytes over or short,
// the client is off by exactly the same amount.
//
// This is a real oracle: the same Marshal, run in both directions.

// targetShieldID returns the runtime ID of minecraft:shield in the client's
// protocol table. Protocol adapters append an 8-byte BlockingTick for items
// whose NetworkID equals ShieldID(), so a verify round-trip that hard-codes 0
// is blind to the exact packets a real client fails to decode.
func targetShieldID(proto minecraft.Protocol) int32 {
	// Keep one source of truth with the relay's listener-side seeding.
	return clientShieldID(proto.ID())
}

func verifyRoundTrip(pk packet.Packet, proto minecraft.Protocol) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("decode panic: %v", r)
		}
	}()
	shield := targetShieldID(proto)
	// Mirror the request-mode boundary before testing the target codec. Do not
	// mutate the canonical packet which the real client converter will also use.
	var encoded []packet.Packet
	if chunk, ok := pk.(*packet.LevelChunk); ok && proto.ID() == 1001 {
		encoded = []packet.Packet{legacy1001LevelChunkPacket(chunk)}
	} else {
		if chunk, ok := pk.(*packet.LevelChunk); ok && chunk.SubChunkCount >= 0xfffffffe {
			cloned := *chunk
			cloned.SubChunkCount = 0
			pk = &cloned
		}
		encoded = proto.ConvertFromLatest(pk, nil)
	}
	for _, wire := range encoded {
		var buf bytes.Buffer
		wire.Marshal(proto.NewWriter(&buf, shield))
		raw := buf.Bytes()
		// A sentinel avoids the Reader.ByteSlice zero-length EOF artifact.
		probe := make([]byte, len(raw)+1)
		copy(probe, raw)
		rd := bytes.NewReader(probe)
		ctor := proto.Packets(false)[wire.ID()]
		if ctor == nil {
			return fmt.Errorf("codec%d has no packet%d", proto.ID(), wire.ID())
		}
		clone := ctor()
		clone.Marshal(proto.NewReader(rd, shield, false))
		if rd.Len() != 1 {
			return fmt.Errorf("decode consumed %d/%d bytes (%d left over)", len(raw)+1-rd.Len(), len(raw), 1-rd.Len())
		}
	}
	return nil
}

var verifyOn bool

var (
	verifyMu    sync.Mutex
	verifyFails = map[string]int{}
)

func verifyPacket(pk packet.Packet, proto minecraft.Protocol) bool {
	if !verifyOn {
		return true
	}
	// ★ 5 packets use protocol.IO.Bytes(): they WRITE raw bytes and READ to the end of the
	// buffer ⇒ the round-trip always has exactly the sentinel left over. This is a Go codec
	// artifact, NOT a broken payload (the client parses NBT with its own parser). Skip them so
	// the oracle does not raise false alarms.
	switch pk.(type) {
	case *packet.LevelEventGeneric, *packet.AvailableActorIdentifiers,
		*packet.UpdateEquip, *packet.UpdateTrade, *packet.Unknown:
		return true
	}
	if err := verifyRoundTrip(pk, proto); err != nil {
		name := fmt.Sprintf("%T", pk)
		verifyMu.Lock()
		verifyFails[name]++
		n := verifyFails[name]
		verifyMu.Unlock()
		if n <= 5 {
			slog.Error("xvrelay: VERIFY target codec round-trip failed",
				"type", name, "id", pk.ID(), "error", err, "count", n)
		}
		return false
	}
	return true
}

// ── Movement audit (C→H PlayerAuthInput) ────────────────────────────────────────
//
// Reported symptom, 2026-11-25: "pressing forward normally shows no movement; pressing
// forward AND jump does show movement."
//
// The 685 codec is structurally faithful to 2225 for every field that matters here —
// Pitch/Yaw/Position/MoveVector/HeadYaw/InputMode/PlayMode/InteractionModel/Tick/Delta
// are written in the same order, and the conditional item/block-action blocks are gated
// on the same flags (34/35/36/45, all inside the mask). So the suspicion is NOT field
// order. It is either (a) the input flags above index 52, which marshalInputFlags685
// drops, or (b) the client genuinely reporting a zero MoveVector and relying on a field
// 1.21.0 does not have.
//
// auditAuthInput dumps the client's own decoded view of every tick, so the two cases can
// be told apart from ONE walk-without-jump and ONE walk-with-jump. Flags that the 685
// mask drops are suffixed '!' because they are the ones the host never learns about.

// authInputLogged caps the dump so a long session cannot fill the disk. 20000 ticks is
// ~16 minutes of play at 20/s, so a test can never run out of budget mid-walk.
var authInputLogged atomic.Int64

const authInputLogCap = 20000

// authFlagNames names the flags that matter for movement, plus EVERY flag above
// InputFlagDownRight (52) — exactly the set marshalInputFlags685 cannot carry.
var authFlagNames = map[int]string{
	0: "Ascend", 1: "Descend", 2: "NorthJump", 3: "JumpDown", 4: "SprintDown",
	5: "ChangeHeight", 6: "Jumping", 7: "AutoJumpInWater", 8: "Sneaking", 9: "SneakDown",
	10: "Up", 11: "Down", 12: "Left", 13: "Right", 14: "UpLeft", 15: "UpRight",
	16: "WantUp", 17: "WantDown", 18: "WantDownSlow", 19: "WantUpSlow", 20: "Sprinting",
	23: "SneakToggleDown", 24: "PersistSneak",
	25: "StartSprinting", 26: "StopSprinting", 27: "StartSneaking", 28: "StopSneaking",
	29: "StartSwimming", 30: "StopSwimming", 31: "StartJumping",
	32: "StartGliding", 33: "StopGliding",
	34: "PerformItemInteraction", 35: "PerformBlockActions", 36: "PerformItemStackRequest",
	37: "HandledTeleport", 40: "StartCrawling", 41: "StopCrawling",
	42: "StartFlying", 43: "StopFlying", 44: "ClientAckServerData",
	45: "ClientPredictedVehicle", 49: "HorizontalCollision", 50: "VerticalCollision",
	// ── dropped by the 685 53-bit mask ──
	53: "StartUsingItem!", 54: "CameraRelativeMovement!", 55: "RotControlledByMoveDir!",
	56: "StartSpinAttack!", 57: "StopSpinAttack!", 58: "IsHotbarTouchOnly!",
	59: "JumpReleasedRaw!", 60: "JumpPressedRaw!", 61: "JumpCurrentRaw!",
	62: "SneakReleasedRaw!", 63: "SneakPressedRaw!", 64: "SneakCurrentRaw!",
	65: "InternalUpdate!",
}

// authFlagList renders the set flags of an InputFlags value as one space-separated string.
func authFlagList(f protocol.InputFlags) string {
	var b strings.Builder
	for i := 0; i < f.Len(); i++ {
		if !f.Load(i) {
			continue
		}
		name, ok := authFlagNames[i]
		if !ok {
			name = "f" + strconv.Itoa(i)
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(name)
	}
	return b.String()
}

func vec2s(v mgl32.Vec2) string { return fmt.Sprintf("%.3f %.3f", v[0], v[1]) }
func vec3s(v mgl32.Vec3) string { return fmt.Sprintf("%.3f %.3f %.3f", v[0], v[1], v[2]) }

// auditAuthInput logs one client PlayerAuthInput tick.
// nestedReqLogged counts stack requests that arrived NESTED inside PlayerAuthInput rather
// than as a standalone ItemStackRequest packet. The two carriers use different marshal
// paths in the adapter, so knowing which one the client picked decides which code path a
// crafting bug lives in.
var nestedReqLogged atomic.Int64

func auditAuthInput(pk *packet.PlayerAuthInput) {
	n := authInputLogged.Add(1)
	if n > authInputLogCap {
		return
	}
	slog.Info("xvrelay: AUDIT authinput",
		"n", n,
		"pos", vec3s(pk.Position),
		"mv", vec2s(pk.MoveVector),
		"amv", vec2s(pk.AnalogueMoveVector),
		"raw", vec2s(pk.RawMoveVector),
		"delta", vec3s(pk.Delta),
		"tick", pk.Tick,
		"im", pk.InputMode, "pm", pk.PlayMode,
		"flags", authFlagList(pk.InputData))

	if req, ok := pk.ItemStackRequest.Value(); ok {
		if m := nestedReqLogged.Add(1); m <= 80 {
			slog.Info("xvrelay: AUDIT stack request NESTED in authinput (C->H)",
				"n", m, "tick", pk.Tick, "requests", stackRequestActions(req))
		}
	}
}

// auditRespawn logs a host Respawn, because a Respawn silently teleports the client back to
// the world spawn — which looks exactly like "walking does not move me".
func auditRespawn(pk *packet.Respawn) {
	if !auditKey("respawn") {
		return
	}
	slog.Info("xvrelay: AUDIT respawn (H->C)",
		"pos", vec3s(pk.Position), "state", pk.State,
		"runtimeID", pk.EntityRuntimeID)
}

// ── Combat audit ────────────────────────────────────────────────────────────────
//
// Reported symptom, 2026-12-02: "jump-attack shows no crit damage". A critical hit
// in Bedrock is decided SERVER-side from the player's simulated vertical velocity, and
// the client announces it with Animate(AnimateActionCriticalHit). So there are exactly
// two places it can break, and they are distinguishable:
//
//   - the host never sees the player airborne  ⇒ the jump flag / Delta.Y did not survive
//     the 2225→685 PlayerAuthInput rewrite, and no crit can ever be computed;
//   - the host sees the jump but the crit animation never arrives ⇒ the Animate action
//     type was renumbered between the two versions.
//
// Logging the jump ticks (flag + Delta.Y) and the Animate action types separates those
// two without guessing. Both are capped, so a long session does not flood the log.
var (
	jumpTicksLogged  atomic.Int64
	animateLogged    atomic.Int64
	animateH2CLogged atomic.Int64
)

func auditJumpTick(pk *packet.PlayerAuthInput) {
	if !pk.InputData.Load(packet.InputFlagJumping) {
		return
	}
	n := jumpTicksLogged.Add(1)
	if n > 24 {
		return
	}
	slog.Info("xvrelay: AUDIT jump tick (C->H)",
		"n", n, "tick", pk.Tick,
		"pos", vec3s(pk.Position),
		"delta", vec3s(pk.Delta),
		"flags", authFlagList(pk.InputData))
}

func animateName(action uint8) string {
	switch action {
	case packet.AnimateActionSwingArm:
		return "SwingArm"
	case packet.AnimateActionStopSleep:
		return "StopSleep"
	case packet.AnimateActionCriticalHit:
		return "CriticalHit"
	case packet.AnimateActionMagicCriticalHit:
		return "MagicCriticalHit"
	}
	return fmt.Sprintf("action_%d", action)
}

func auditAnimate(pk *packet.Animate) {
	n := animateLogged.Add(1)
	if n > 24 {
		return
	}
	slog.Info("xvrelay: AUDIT animate (C->H)",
		"n", n, "action", pk.ActionType, "name", animateName(pk.ActionType),
		"runtimeID", pk.EntityRuntimeID)
}

// auditAnimateH2C logs the host's Animate packets, i.e. the CriticalHit feedback the
// client needs to SHOW a critical hit. C->H only ever carries SwingArm (measured
// 2026-12-02, 73 swings / 0 CriticalHit), so a missing crit can still be a server-side
// damage decision OR a host->client animation that the 1.26.60 client discards. Logging
// both directions separates those two without guessing. Capped like the C->H side.
func auditAnimateH2C(pk *packet.Animate) {
	n := animateH2CLogged.Add(1)
	if n > 24 {
		return
	}
	slog.Info("xvrelay: AUDIT animate (H->C)",
		"n", n, "action", pk.ActionType, "name", animateName(pk.ActionType),
		"runtimeID", pk.EntityRuntimeID)
}


// auditAbilities logs the player's ability layers once. A zero WalkSpeed in the base layer
// makes the client refuse to walk while leaving the jump impulse intact — the exact shape of
// "walking does not move me, walking + jumping does".
func auditAbilities(pk *packet.UpdateAbilities) {
	if !auditKey("abilities") {
		return
	}
	layers := make([]string, 0, len(pk.AbilityData.Layers))
	for _, l := range pk.AbilityData.Layers {
		layers = append(layers, fmt.Sprintf("type=%d walk=%.4f fly=%.4f vfly=%.4f abilities=%#x values=%#x",
			l.Type, l.WalkSpeed, l.FlySpeed, l.VerticalFlySpeed, l.Abilities, l.Values))
	}
	slog.Info("xvrelay: AUDIT abilities (H->C)",
		"uid", pk.AbilityData.EntityUniqueID,
		"layers", strings.Join(layers, " | "))
}

// auditStartGame logs the spawn position the host placed the player at, so a player spawned
// inside a block (which blocks walking but not jumping) can be spotted immediately.
func auditStartGame(pk *packet.StartGame) {
	if !auditKey("startgame") {
		return
	}
	slog.Info("xvrelay: AUDIT startgame (H->C)",
		"pos", vec3s(pk.PlayerPosition),
		"gamemode", pk.PlayerGameMode,
		"worldSpawn", fmt.Sprintf("[%d %d %d]", pk.WorldSpawn[0], pk.WorldSpawn[1], pk.WorldSpawn[2]),
		"rewind", pk.PlayerMovementSettings.RewindHistorySize,
		"saBlockBreaking", pk.PlayerMovementSettings.ServerAuthoritativeBlockBreaking)
}

// movementAttrLogged throttles the minecraft:movement dump.
var movementAttrLogged atomic.Int64

// auditMovementAttr logs every UpdateAttributes entry carrying minecraft:movement, with the
// DefaultMin/DefaultMax range the client will actually receive. A DefaultMax below Value is
// what makes a modern client resolve movementSpeed to 0 — see marshalUpdateAttributes685.
func auditMovementAttr(pk *packet.UpdateAttributes) {
	for _, a := range pk.Attributes {
		if a.Name != "minecraft:movement" {
			continue
		}
		n := movementAttrLogged.Add(1)
		if n > 40 {
			return
		}
		slog.Info("xvrelay: AUDIT movement attr (H->C)",
			"n", n, "runtimeID", pk.EntityRuntimeID,
			"value", a.Value, "min", a.Min, "max", a.Max,
			"default", a.Default, "defaultMin", a.DefaultMin, "defaultMax", a.DefaultMax)
	}
}

// ── Crafting audit ──────────────────────────────────────────────────────────────
//
// Reported symptom, 2026-11-25: "crafting is broken". Crafting is a handshake that can break in
// four places which all look the same in game: the client never sends a request, the
// request arrives unparseable (wire layout), the host rejects it (Status != 0), or the
// host accepts but the client reverts the result. These two hooks separate them.
//
// Root cause found in this session: IDItemStackRequest was missing from the 685
// packetMarshals map, so the packet was encoded with the 1.26.60 layout, which carries an
// extra NumberOfCrafts byte that 1.21.0 does not read. See marshalItemStackRequestPacket.

var (
	craftReqLogged atomic.Int64
	craftResLogged atomic.Int64
)

// auditStackRequest logs the crafting requests the client sends towards the host.
// descriptorName renders an ItemDescriptor as something readable. Recipe filtering happens by
// NAME for inputs, so the name is the field that decides whether a recipe survives.
func descriptorName(d protocol.ItemDescriptor) string {
	switch v := d.(type) {
	case *protocol.DefaultItemDescriptor:
		return v.Name
	case *protocol.ItemTagItemDescriptor:
		return "tag:" + v.Tag
	case *protocol.MoLangItemDescriptor:
		return "molang:" + v.Expression
	case *protocol.InvalidItemDescriptor:
		return fmt.Sprintf("invalid:%+v", *v)
	case nil:
		return "<nil>"
	default:
		return fmt.Sprintf("%T", d)
	}
}

func recipeSummary(r protocol.ShapedRecipe) string {
	var b strings.Builder
	fmt.Fprintf(&b, "shaped id=%q %dx%d nid=%d in=[", r.RecipeID, r.Width, r.Height, r.RecipeNetworkID)
	for _, in := range r.Input {
		fmt.Fprintf(&b, "%s x%d ", descriptorName(in.Descriptor), in.Count)
	}
	b.WriteString("] out=[")
	for _, out := range r.Output {
		fmt.Fprintf(&b, "nid=%d x%d ", out.ItemType.NetworkID, out.Count)
	}
	b.WriteString("]")
	return b.String()
}

func shapelessSummary(r protocol.ShapelessRecipe) string {
	var b strings.Builder
	fmt.Fprintf(&b, "shapeless id=%q nid=%d in=[", r.RecipeID, r.RecipeNetworkID)
	for _, in := range r.Input {
		fmt.Fprintf(&b, "%s x%d ", descriptorName(in.Descriptor), in.Count)
	}
	b.WriteString("] out=[")
	for _, out := range r.Output {
		fmt.Fprintf(&b, "nid=%d x%d ", out.ItemType.NetworkID, out.Count)
	}
	b.WriteString("]")
	return b.String()
}

// craftProbeID is the recipe the client kept asking for in the 18:56 session. Logging that one
// recipe by name turns "the host says the grid does not match" into "the host thinks id 144 is
// <recipe>", which is the fact needed to tell a numbering problem from a grid problem.
const craftProbeID = 144

// auditCraftingData counts what actually reaches the client. "The crafting menu has no
// recipes at all" is a H->C problem: if every family is empty here, the adapter's
// mapCraftingData filter dropped them all and the client has nothing to click.
func auditCraftingData(pk *packet.CraftingData) {
	total := len(pk.ShapedRecipes) + len(pk.ShapelessRecipes) + len(pk.MultiRecipes) +
		len(pk.UserDataShapelessRecipes) + len(pk.SmithingTransformRecipes) +
		len(pk.SmithingTrimRecipes) + len(pk.PotionRecipes)
	slog.Info("xvrelay: AUDIT crafting data (H->C)",
		"shaped", len(pk.ShapedRecipes),
		"shapeless", len(pk.ShapelessRecipes),
		"multi", len(pk.MultiRecipes),
		"userData", len(pk.UserDataShapelessRecipes),
		"shapedChem", len(pk.ShapedChemistryRecipes),
		"shapelessChem", len(pk.ShapelessChemistryRecipes),
		"smithingTransform", len(pk.SmithingTransformRecipes),
		"smithingTrim", len(pk.SmithingTrimRecipes),
		"potion", len(pk.PotionRecipes),
		"potionContainer", len(pk.PotionContainerChangeRecipes),
		"materialReducers", len(pk.MaterialReducers),
		"clear", pk.ClearRecipes,
		"total", total)

	// Show the numbering so a renumbering bug is visible at a glance.
	lo, hi := uint32(0), uint32(0)
	for i, r := range pk.ShapedRecipes {
		if i == 0 || r.RecipeNetworkID < lo {
			lo = r.RecipeNetworkID
		}
		if r.RecipeNetworkID > hi {
			hi = r.RecipeNetworkID
		}
	}
	for _, r := range pk.ShapelessRecipes {
		if lo == 0 || r.RecipeNetworkID < lo {
			lo = r.RecipeNetworkID
		}
		if r.RecipeNetworkID > hi {
			hi = r.RecipeNetworkID
		}
	}
	slog.Info("xvrelay: AUDIT crafting network id range (H->C)", "min", lo, "max", hi)

	for _, r := range pk.ShapedRecipes {
		if r.RecipeNetworkID == craftProbeID {
			slog.Info("xvrelay: AUDIT crafting probe recipe (H->C)", "nid", craftProbeID, "recipe", recipeSummary(r))
		}
	}
	for _, r := range pk.ShapelessRecipes {
		if r.RecipeNetworkID == craftProbeID {
			slog.Info("xvrelay: AUDIT crafting probe recipe (H->C)", "nid", craftProbeID, "recipe", shapelessSummary(r))
		}
	}
}

// stackRequestActions renders the actions of one request so the log shows WHAT the client
// asked for, not merely that something arrived. A wrong-but-parseable action (e.g. a
// CraftRecipe arriving as BeaconPayment) shows up here immediately.
func stackRequestActions(req protocol.ItemStackRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[req=%d actions=%d", req.RequestID, len(req.Actions))
	for _, a := range req.Actions {
		switch v := a.(type) {
		case *protocol.CraftRecipeStackRequestAction:
			fmt.Fprintf(&b, " CraftRecipe(id=%d n=%d)", v.RecipeNetworkID, v.NumberOfCrafts)
		case *protocol.AutoCraftRecipeStackRequestAction:
			// The ingredient descriptors matter: AutoCraftRecipe is the only 685
			// craft action that carries a count, so it is the target of the
			// multi-craft rewrite, and the host validates these descriptors
			// against the recipe. Printing only the count hid that the rewritten
			// request went out with an empty list.
			ings := make([]string, 0, len(v.Ingredients))
			for _, ing := range v.Ingredients {
				name := "?"
				if d, ok := ing.Descriptor.(*protocol.DefaultItemDescriptor); ok {
					name = fmt.Sprintf("%s/%d", d.Name, d.MetadataValue)
				}
				ings = append(ings, fmt.Sprintf("%s x%d", name, ing.Count))
			}
			fmt.Fprintf(&b, " AutoCraft(id=%d n=%d ings=%d[%s])",
				v.RecipeNetworkID, v.NumberOfCrafts, len(v.Ingredients), strings.Join(ings, ","))
		case *protocol.CraftCreativeStackRequestAction:
			fmt.Fprintf(&b, " CraftCreative(id=%d n=%d)", v.CreativeItemNetworkID, v.NumberOfCrafts)
		case *protocol.CraftRecipeOptionalStackRequestAction:
			fmt.Fprintf(&b, " CraftOptional(id=%d filter=%d)", v.RecipeNetworkID, v.FilterStringIndex)
		case *protocol.CraftGrindstoneRecipeStackRequestAction:
			fmt.Fprintf(&b, " CraftGrindstone(id=%d n=%d)", v.RecipeNetworkID, v.NumberOfCrafts)
		case *protocol.CraftResultsDeprecatedStackRequestAction:
			// ★ Printed in full because this action is where a multi-craft hides its
			// result count. 685 carries []ItemStack (network IDs), 2225 carries
			// []StackRequestItem (names), and TimesCrafted is a separate byte that
			// has to stay consistent with CraftRecipe.NumberOfCrafts or the host
			// answers ConsumedTooMuchFromSlot (status 21).
			counts := make([]string, 0, len(v.ResultItems))
			for _, it := range v.ResultItems {
				counts = append(counts, fmt.Sprintf("%s x%d", it.Identifier, it.Count))
			}
			fmt.Fprintf(&b, " CraftResults(times=%d results=[%s])", v.TimesCrafted, strings.Join(counts, ","))
		case *protocol.ConsumeStackRequestAction:
			fmt.Fprintf(&b, " Consume(n=%d ctr=%d slot=%d net=%d)", v.Count,
				v.Source.Container.ContainerID, v.Source.Slot, v.Source.StackNetworkID)
		case *protocol.TakeStackRequestAction:
			fmt.Fprintf(&b, " Take(n=%d ctr=%d slot=%d net=%d -> ctr=%d slot=%d)", v.Count,
				v.Source.Container.ContainerID, v.Source.Slot, v.Source.StackNetworkID,
				v.Destination.Container.ContainerID, v.Destination.Slot)
		case *protocol.PlaceStackRequestAction:
			fmt.Fprintf(&b, " Place(n=%d ctr=%d slot=%d -> ctr=%d slot=%d)", v.Count,
				v.Source.Container.ContainerID, v.Source.Slot,
				v.Destination.Container.ContainerID, v.Destination.Slot)
		case *protocol.CreateStackRequestAction:
			fmt.Fprintf(&b, " Create(slot=%d)", v.ResultsSlot)
		case *protocol.DestroyStackRequestAction:
			fmt.Fprintf(&b, " Destroy(n=%d ctr=%d slot=%d)", v.Count,
				v.Source.Container.ContainerID, v.Source.Slot)
		default:
			fmt.Fprintf(&b, " %T", a)
		}
	}
	b.WriteString("]")
	return b.String()
}

func auditStackRequest(pk *packet.ItemStackRequest) {
	n := craftReqLogged.Add(1)
	if n > 80 {
		return
	}
	var b strings.Builder
	for _, req := range pk.Requests {
		b.WriteString(stackRequestActions(req))
		b.WriteString(" ")
	}
	slog.Info("xvrelay: AUDIT stack request (C->H)", "n", n, "requests", b.String())
}

// auditStackResponse logs the host's verdict: Status 0 is OK, anything else means the host
// rejected the request and the client reverts it — the visible crafting failure.
func auditStackResponse(pk *packet.ItemStackResponse) {
	n := craftResLogged.Add(1)
	if n > 80 {
		return
	}
	var b strings.Builder
	for _, r := range pk.Responses {
		fmt.Fprintf(&b, "[req=%d status=%d", r.RequestID, r.Status)
		for _, c := range r.ContainerInfo {
			fmt.Fprintf(&b, " ctr=%d", c.Container.ContainerID)
			for _, s := range c.SlotInfo {
				fmt.Fprintf(&b, " s%d=%d(nid=%d)", s.Slot, s.Count, s.StackNetworkID)
			}
		}
		b.WriteString("] ")
	}
	slog.Info("xvrelay: AUDIT stack response (H->C)", "n", n, "responses", b.String())
}
