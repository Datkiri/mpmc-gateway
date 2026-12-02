package main

// Headless, terminal-only Bedrock client behavior. The reactions below mirror
// what a real client must do after DoSpawnContext(): gophertunnel stops
// auto-handling packets once loggedIn is true (conn.go:687), so the client must
// echo latency, answer forms, request sub-chunks and keep sending movement
// input itself. The exact shapes were measured on a real host and written up
// in reverse-engineering/TPBOT-CLIENT-PROFILE.md.

import (
	"bedrock-cross-version-relay/internal/versioncodec"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

const (
	inputPeriod = 50 * time.Millisecond  // 20 Hz, one PlayerAuthInput per tick
	chunkPeriod = 100 * time.Millisecond // batched SubChunkRequest flushes
	readSlice   = 200 * time.Millisecond
)

// errorCounter captures gophertunnel's internal decode errors. ReadPacket()
// logs a failed decode and silently retries, so without this hook a corrupted
// relayed packet would be invisible to a self-check.
type errorCounter struct {
	mu    sync.Mutex
	count uint64
	last  string
}

func (h *errorCounter) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelError
}
func (h *errorCounter) Handle(_ context.Context, r slog.Record) error {
	// Only count packet read/decode failures. gophertunnel logs those as
	// "read packet: ..." and then silently retries, so this is the only way a
	// self-check can see a corrupted relayed packet.
	if !strings.Contains(r.Message, "read packet:") && !strings.Contains(strings.ToLower(r.Message), "decode") {
		return nil
	}
	h.mu.Lock()
	h.count++
	h.last = r.Message
	h.mu.Unlock()
	return nil
}
func (h *errorCounter) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *errorCounter) WithGroup(_ string) slog.Handler      { return h }
func (h *errorCounter) snapshot() (uint64, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.count, h.last
}

type chunkKey struct {
	x, z, dim int32
}

// packetTraceEntry records one raw packet header seen by gophertunnel's
// PacketFunc. parseData() calls it for incoming packets, WritePacket() for
// outgoing ones; src/dst let us tell them apart. This is how the self-check
// names the exact packet that fails to decode instead of only counting errors.
type packetTraceEntry struct {
	id      uint32
	length  int
	hex     string
	raw     []byte
	src     string
	dst     string
	inbound bool
}

func addrString(a net.Addr) string {
	if a == nil {
		return ""
	}
	return a.String()
}

type session struct {
	cfg  config
	name string

	conn       *minecraft.Conn
	codec      minecraft.Protocol
	gd         minecraft.GameData
	errCounter *errorCounter
	// identity is the UUID claimed in the login chain. It is also the UUID a
	// CommandOrigin of type player must carry: BDS resolves the origin through
	// it, so a random per-command UUID cannot be resolved back to the player.
	identity uuid.UUID

	ctx    context.Context
	cancel context.CancelFunc
	dead   chan struct{}
	wg     sync.WaitGroup

	// sendMu serializes application writes with connection shutdown.
	sendMu sync.Mutex
	mu     sync.Mutex
	// World state, updated from server packets.
	pos      mgl32.Vec3
	pitch    float32
	yaw      float32
	headYaw  float32
	dim      int32
	radius   int32
	subLimit int32
	onGround bool
	tick     uint64
	// Command-driven input state.
	wantJump    bool
	sneaking    bool
	sprinting   bool
	hotbarSlot  byte
	pendingChat []string
	// pendingStackReq is an ItemStackRequest waiting to ride inside the next
	// PlayerAuthInput. At 2225 the request is an Optional field of PlayerAuthInput
	// rather than a standalone packet, so this is the faithful modern delivery:
	// the request shares the tick that carries it.
	pendingStackReq *packet.ItemStackRequest
	// pendingItemInteraction is a UseItemTransactionData waiting to ride inside
	// the next PlayerAuthInput behind InputFlagPerformItemInteraction. This is
	// how a vanilla client right-clicks a block to open a furnace / anvil /
	// smithing table / villager trade screen. The relay translates this to the
	// 685 layout in marshalPlayerInventoryAction.
	pendingItemInteraction *protocol.UseItemTransactionData
	// Counters.
	packets        map[string]uint64
	packetsTotal   uint64
	unknownPackets uint64
	sent           map[string]uint64
	sentTotal      uint64
	sendErrors     uint64
	latencyEcho    uint64
	forms          uint64
	chunkRequests  uint64
	authInput      uint64
	chunkQ         []chunkKey
	chunkSeen      map[chunkKey]bool
	// Decode-failure diagnostics.
	packetTrace  []packetTraceEntry
	badPackets   uint64
	lastBadID    uint32
	lastBadLen   int
	lastBadHex   string
	lastBadError string
	// Session facts.
	joined           bool
	spawned          bool
	spawnMS          int64
	start            time.Time
	proto            int32
	addr             string
	direct           bool
	disconnectReason string
	errorText        string

	// Live wire item census (#19). itemsReady is set before the read loop
	// starts, so observeItems() can cheaply check it without taking s.mu.
	items        itemStats
	itemsIndex   itemIndex
	itemsReady   atomic.Bool
	itemLogCount int

	// Crafting probe (craft.go): captured recipes, the last inventory snapshot
	// and the verdicts the server returned for our stack requests.
	craft craftProbe
	// Packet violation reports (host rejected one of our packets).
	violations    uint64
	lastViolation string
	// cmdReqID feeds CommandOrigin.RequestID for /command requests.
}

func newSession(cfg config) *session {
	ctx, cancel := context.WithCancel(context.Background())
	return &session{
		cfg:        cfg,
		name:       cfg.name,
		ctx:        ctx,
		cancel:     cancel,
		dead:       make(chan struct{}),
		errCounter: &errorCounter{},
		packets:    make(map[string]uint64),
		sent:       make(map[string]uint64),
		chunkSeen:  make(map[chunkKey]bool),
		items:      newItemStats(),
		craft:      newCraftProbe(),
		start:      time.Now(),
		hotbarSlot: 0,
	}
}

func packetName(pk packet.Packet) string {
	t := fmt.Sprintf("%T", pk)
	if i := strings.LastIndex(t, "."); i >= 0 {
		t = t[i+1:]
	}
	return strings.TrimPrefix(t, "*")
}

func isDeadline(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(strings.ToLower(err.Error()), "deadline exceeded")
}

func classifyDisconnect(err error) string {
	var de minecraft.DisconnectError
	if errors.As(err, &de) {
		return fmt.Sprintf("host_disconnect: %q", string(de))
	}
	if errors.Is(err, net.ErrClosed) {
		return "transport_closed"
	}
	if strings.Contains(strings.ToLower(err.Error()), "context canceled") {
		return "client_canceled"
	}
	return "read_error: " + err.Error()
}

// join dials a RakNet endpoint (a relay listener, or a BDS with
// transport=raknet via -direct) and finishes the spawn sequence.
func (s *session) join(addr string, direct bool, protoOverride int32, nameOverride string) error {
	s.mu.Lock()
	if s.joined {
		s.mu.Unlock()
		return fmt.Errorf("already joined %s", s.addr)
	}
	s.mu.Unlock()

	if nameOverride != "" {
		s.name = nameOverride
	}
	protoID := s.cfg.proto
	if protoOverride != 0 {
		protoID = protoOverride
	}
	codec, err := codecFor(protoID)
	if err != nil {
		return err
	}
	codec = versioncodec.Client(codec)
	s.codec = codec

	dialCtx, dialCancel := context.WithTimeout(s.ctx, s.cfg.spawnTimeout)
	defer dialCancel()
	profile := clientData(s.name)
	profile.GameVersion = s.cfg.gameVersion
	if profile.GameVersion == "" {
		profile.GameVersion = codec.Ver()
	}
	// The identity UUID is also the player's command-origin UUID. BDS resolves a
	// CommandOrigin through it; a random per-command UUID leaves the origin
	// unresolvable and every command fails as commands.generic.syntax
	// (measured 2026-11-25).
	identity := uuid.New()
	s.identity = identity
	d := minecraft.Dialer{
		Protocol:                   codec,
		ClientData:                 profile,
		IdentityData:               login.IdentityData{DisplayName: s.name, Identity: identity.String()},
		EnableLegacyAuth:           s.cfg.legacyAuth,
		DisconnectOnUnknownPackets: false,
		ErrorLog:                   slog.New(s.errCounter),
	}
	// PacketFunc is invoked by parseData() for inbound packets and by
	// WritePacket() for outbound ones. Keep a bounded ring so a decode error can
	// be attributed to the exact packet ID.
	d.PacketFunc = func(h packet.Header, payload []byte, src, dst net.Addr) {
		// 96 bytes covers every packet this probe constructs by hand
		// (CommandRequest is 38, ItemStackRequest is under 40) so the tail
		// fields — Version, FilterCause — are visible in the trace instead of
		// being cut off at a fixed 32.
		n := len(payload)
		if n > 96 {
			n = 96
		}
		raw := append([]byte(nil), payload...)
		if len(raw) > 65536 {
			raw = raw[:65536]
		}
		s.mu.Lock()
		s.packetTrace = append(s.packetTrace, packetTraceEntry{
			id: h.PacketID, length: len(payload), hex: fmt.Sprintf("%x", payload[:n]), raw: raw,
			src: addrString(src), dst: addrString(dst),
		})
		// Spawn-time packets (CraftingData/CreativeContent) arrive in the first
		// few hundred packets; keep enough history to match them by ID later.
		if len(s.packetTrace) > 8192 {
			s.packetTrace = append([]packetTraceEntry(nil), s.packetTrace[len(s.packetTrace)-4096:]...)
		}
		s.mu.Unlock()
	}

	type dialResult struct {
		conn *minecraft.Conn
		err  error
	}
	ch := make(chan dialResult, 1)
	go func() {
		c, e := d.DialContext(dialCtx, "raknet", addr)
		ch <- dialResult{conn: c, err: e}
	}()
	var conn *minecraft.Conn
	select {
	case r := <-ch:
		conn, err = r.conn, r.err
	case <-time.After(s.cfg.spawnTimeout + 500*time.Millisecond):
		return fmt.Errorf("hard dial timeout: no listener at %s", addr)
	}
	if err != nil {
		return fmt.Errorf("dial %s: %w", addr, err)
	}
	s.conn = conn

	spawnCtx, spawnCancel := context.WithTimeout(s.ctx, s.cfg.spawnTimeout)
	spawnStart := time.Now()
	spawnErr := conn.DoSpawnContext(spawnCtx)
	spawnCancel()
	s.mu.Lock()
	s.spawnMS = time.Since(spawnStart).Milliseconds()
	s.mu.Unlock()
	if spawnErr != nil {
		_ = conn.Close()
		return fmt.Errorf("DoSpawn after %d ms: %w", s.spawnMS, spawnErr)
	}

	s.gd = conn.GameData()

	// Resolve live item IDs against the CLIENT's own protocol table: the relay
	// encodes target-protocol IDs on the wire. Build the index before starting
	// the read loop so observeItems() never sees a half-built map.
	// With -live-item-registry, use the registry the SERVER declared instead:
	// Geyser injects custom items whose runtime IDs are absent from the pinned
	// protocol table, so the pinned table would misreport them as unknown.
	if s.cfg.liveItemRegistry {
		idx := newItemIndexFromEntries(s.gd.Items)
		s.itemsIndex = idx
		s.itemsReady.Store(true)
		fmt.Fprintf(os.Stderr, "clientclone: item index ready proto=%d entries=%d (server-declared live registry)\n",
			protoID, idx.count)
	} else if idx, err := newItemIndex(protoID); err != nil {
		slog.Warn("clientclone: item index unavailable", "proto", protoID, "error", err)
	} else {
		s.itemsIndex = idx
		s.itemsReady.Store(true)
		fmt.Fprintf(os.Stderr, "clientclone: item index ready proto=%d entries=%d (live wire IDs resolve against this table)\n",
			protoID, idx.count)
	}

	s.mu.Lock()
	s.pos = s.gd.PlayerPosition
	s.pitch, s.yaw = s.gd.Pitch, s.gd.Yaw
	s.headYaw = s.gd.Yaw
	s.dim = s.gd.Dimension
	s.radius = s.gd.ChunkRadius
	s.joined = true
	s.spawned = true
	s.start = time.Now()
	s.proto = protoID
	s.addr = addr
	s.direct = direct
	s.disconnectReason = "connected"
	s.mu.Unlock()

	s.startBackground()
	return nil
}

func (s *session) startBackground() {
	s.wg.Add(3)
	go s.readLoop()
	if !s.cfg.noInput {
		go s.inputLoop()
	}
	if !s.cfg.noSubchunk {
		go s.chunkLoop()
	}
	if s.cfg.noInput {
		s.wg.Done()
	}
	if s.cfg.noSubchunk {
		s.wg.Done()
	}
}

func (s *session) readLoop() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		default:
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(readSlice))
		before, _ := s.errCounter.snapshot()
		pk, err := s.conn.ReadPacket()
		after, lastErr := s.errCounter.snapshot()
		if after > before {
			s.recordDecodeFailures(after-before, lastErr)
		}
		if err != nil {
			if isDeadline(err) {
				continue
			}
			reason := classifyDisconnect(err)
			s.mu.Lock()
			s.disconnectReason = reason
			s.mu.Unlock()
			// The raw error is printed verbatim: classifyDisconnect() collapses
			// everything that mentions "context canceled" into client_canceled, and
			// that label has already been misread once as "the host kicked us".
			// gophertunnel derives its context from the RakNet conn's (conn.go:239),
			// and RakNet cancels that with a BARE context.Canceled in
			// closeImmediately() — so the cause chain, not the label, is the evidence.
			fmt.Fprintf(os.Stderr, "clientclone: read stopped: %s (raw=%v isCanceled=%v ctxErr=%v)\n",
				reason, err, errors.Is(err, context.Canceled), s.conn.Context().Err())
			select {
			case <-s.dead:
			default:
				close(s.dead)
			}
			return
		}
		s.countPacket(pk)
		s.observeItems(pk)
		s.handle(pk)
	}
}

// recordDecodeFailures attributes a gophertunnel read/decode error to the last
// inbound raw packet header. Without this, ReadPacket() logs and silently drops
// the packet, so a self-check only sees "2 errors" and cannot name the culprit.
func (s *session) recordDecodeFailures(n uint64, last string) {
	s.mu.Lock()
	s.badPackets += n
	s.lastBadError = last
	remote := addrString(s.conn.RemoteAddr())
	// The fork's decode error now carries the real packet ID. PacketFunc logs
	// whole batches as they arrive, so "last inbound" alone can point at a later
	// packet; match on the ID from the error instead.
	idFromErr := uint32(0)
	if i := strings.Index(last, "(ID="); i >= 0 {
		rest := last[i+4:]
		if j := strings.IndexByte(rest, ')'); j > 0 {
			if v, e := strconv.ParseUint(rest[:j], 10, 32); e == nil {
				idFromErr = uint32(v)
			}
		}
	}
	var raw []byte
	for i := len(s.packetTrace) - 1; i >= 0; i-- {
		if e := s.packetTrace[i]; e.id == idFromErr || (idFromErr == 0 && e.src == remote) {
			s.lastBadID, s.lastBadLen, s.lastBadHex = e.id, e.length, e.hex
			raw = e.raw
			break
		}
	}
	if idFromErr != 0 {
		s.lastBadID = idFromErr
	}
	id, length, hex := s.lastBadID, s.lastBadLen, s.lastBadHex
	s.mu.Unlock()
	if len(raw) > 0 {
		path := fmt.Sprintf("dist/badpacket-%d.bin", id)
		if err := os.WriteFile(path, raw, 0644); err == nil {
			fmt.Fprintf(os.Stderr, "clientclone: dumped %d raw payload bytes to %s\n", len(raw), path)
		}
	}
	fmt.Fprintf(os.Stderr, "clientclone: DECODE_ERROR id=%d payload_len=%d hex=%s count=%d err=%s\n", id, length, hex, n, last)
}

func (s *session) countPacket(pk packet.Packet) {
	name := packetName(pk)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packetsTotal++
	s.packets[name]++
	if _, ok := pk.(*packet.Unknown); ok {
		s.unknownPackets++
	}
}

func (s *session) send(pk packet.Packet) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.conn == nil {
		return errors.New("not joined")
	}
	name := packetName(pk)
	s.mu.Lock()
	s.sentTotal++
	s.sent[name]++
	s.mu.Unlock()
	if err := s.conn.WritePacket(pk); err != nil {
		s.mu.Lock()
		s.sendErrors++
		s.mu.Unlock()
		return err
	}
	return nil
}

// handle implements the post-spawn reactions of a real client.
func (s *session) handle(pk packet.Packet) {
	switch p := pk.(type) {
	case *packet.NetworkStackLatency:
		if p.NeedsResponse {
			if s.send(&packet.NetworkStackLatency{Timestamp: p.Timestamp}) == nil {
				s.mu.Lock()
				s.latencyEcho++
				s.mu.Unlock()
			}
		}
	case *packet.ModalFormRequest:
		if s.send(&packet.ModalFormResponse{
			FormID:       p.FormID,
			ResponseData: protocol.Option([]byte("null")),
		}) == nil {
			s.mu.Lock()
			s.forms++
			s.mu.Unlock()
		}
	case *packet.LevelChunk:
		if limit, ok := p.SubChunkLimit.Value(); ok && p.SubChunkCount == 0 {
			s.mu.Lock()
			s.subLimit = limit
			key := chunkKey{p.Position.X(), p.Position.Z(), p.Dimension}
			if !s.chunkSeen[key] {
				s.chunkSeen[key] = true
				s.chunkQ = append(s.chunkQ, key)
			}
			s.mu.Unlock()
		}
	case *packet.ChunkRadiusUpdated:
		s.mu.Lock()
		s.radius = p.ChunkRadius
		s.mu.Unlock()
	case *packet.ChangeDimension:
		s.mu.Lock()
		s.dim, s.pos = p.Dimension, p.Position
		s.mu.Unlock()
		_ = s.send(&packet.PlayerAction{
			EntityRuntimeID: s.gd.EntityRuntimeID,
			ActionType:      protocol.PlayerActionDimensionChangeDone,
		})
	case *packet.Respawn:
		if p.State == packet.RespawnStateReadyToSpawn {
			s.mu.Lock()
			s.pos = p.Position
			s.mu.Unlock()
			_ = s.send(&packet.Respawn{
				Position:        p.Position,
				State:           packet.RespawnStateClientReadyToSpawn,
				EntityRuntimeID: s.gd.EntityRuntimeID,
			})
		}
	case *packet.MovePlayer:
		if p.EntityRuntimeID == s.gd.EntityRuntimeID {
			s.mu.Lock()
			s.pos, s.pitch, s.yaw, s.onGround = p.Position, p.Pitch, p.Yaw, p.OnGround
			s.mu.Unlock()
		}
	case *packet.CorrectPlayerMovePrediction:
		s.mu.Lock()
		s.pos, s.onGround = p.Position, p.OnGround
		s.mu.Unlock()
	case *packet.CraftingData:
		s.captureCraftingData(p)
	case *packet.CreativeContent:
		s.captureCreativeContent(p)
	case *packet.InventoryContent:
		s.captureInventory(p)
	case *packet.InventorySlot:
		s.captureInventorySlot(p)
	case *packet.ItemStackResponse:
		s.captureStackResponse(p)
	case *packet.PacketViolationWarning:
		// The host uses this to tell us it could not parse a packet we sent.
		// It is the only signal that names the offending packet ID before the
		// connection is terminated, so surface it loudly.
		s.mu.Lock()
		s.violations++
		s.lastViolation = fmt.Sprintf("type=%d severity=%d packetID=%d ctx=%q",
			p.Type, p.Severity, p.PacketID, p.ViolationContext)
		// The offending packet is the last one we wrote, and the connection is
		// about to die, so print the raw payloads now: without this the bytes
		// that were rejected are gone before any command can ask for them.
		//
		// Match on the ID the host named and on the outbound direction only.
		// The trace also carries inbound packets, so a plain tail of the last
		// few entries is dominated by PlayerAuthInput and the warning itself.
		remote := addrString(s.conn.RemoteAddr())
		var hits []string
		for i := len(s.packetTrace) - 1; i >= 0 && len(hits) < 3; i-- {
			e := s.packetTrace[i]
			if e.id != uint32(p.PacketID) || e.dst != remote {
				continue
			}
			hits = append(hits, fmt.Sprintf("len=%d hex=%s", e.length, e.hex))
		}
		var tail []string
		for i := len(s.packetTrace) - 1; i >= 0 && len(tail) < 3; i-- {
			e := s.packetTrace[i]
			tail = append(tail, fmt.Sprintf("id=%d len=%d", e.id, e.length))
		}
		s.mu.Unlock()
		for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
			tail[i], tail[j] = tail[j], tail[i]
		}
		fmt.Printf("PACKET_VIOLATION type=%d severity=%d packetID=%d ctx=%q\n",
			p.Type, p.Severity, p.PacketID, p.ViolationContext)
		if len(hits) == 0 {
			fmt.Printf("PACKET_VIOLATION_SENT id=%d not found among traced outbound packets; last=%s\n",
				p.PacketID, strings.Join(tail, " "))
		} else {
			fmt.Printf("PACKET_VIOLATION_SENT id=%d copies=%d newest=%s\n",
				p.PacketID, len(hits), hits[0])
		}
	case *packet.Text:
		// Server chat and command feedback. Command errors arrive here as
		// system/translation text, which is the only way to see WHY a /command
		// was refused.
		msg := p.Message
		if p.TextType == packet.TextTypeTranslation && len(p.Parameters) > 0 {
			msg = p.Message + " " + strings.Join(p.Parameters, " ")
		}
		if msg != "" {
			fmt.Printf("SERVER_TEXT type=%d msg=%q\n", p.TextType, msg)
		}
	case *packet.CommandOutput:
		// The Parameters slice is the interesting part on failure: for
		// commands.generic.unknown it carries the token BDS could not resolve,
		// which separates "the line was mangled" from "this origin may not run
		// that command".
		var msgs []string
		for _, m := range p.OutputMessages {
			msg := m.Message
			if len(m.Parameters) > 0 {
				msg += " [" + strings.Join(m.Parameters, ", ") + "]"
			}
			msgs = append(msgs, msg)
		}
		fmt.Printf("COMMAND_OUTPUT success=%d type=%d msgs=%q\n",
			p.SuccessCount, p.OutputType, strings.Join(msgs, " | "))
	}
}

// inputPacket builds one PlayerAuthInput tick.
//
// ★ InputFlagClientAckServerData IS SET on every tick, because a real client sets it on
// essentially every tick. This harness used to leave InputData completely empty, and that
// single omission invalidated every crafting measurement made with it:
//
//   - BDS queues ItemStackRequests and drains the queue on a tick boundary that the client
//     has acknowledged. A client that never acks never gets its queue drained, so the host
//     answers NOTHING — no ItemStackResponse, no Disconnect, no PacketViolationWarning.
//   - That silence was repeatedly misread as "the host rejects this request's encoding",
//     which is what produced the long trail of framing/field-width/RequestID sweeps. The
//     bytes were never the problem; the missing ack was.
//
// The one measurement that always contradicted the encoding story is the control Take
// action, which came back status 0. It was also sent by this harness, so it should have
// been silent too — which is exactly why the ack hypothesis has to be tested by
// measurement rather than assumed. -no-ack reproduces the old behaviour.
//
// Other flags stay off: a zero flag count is valid for every protocol, whereas setting
// newer flag IDs against an older server can trip UnknownEnumOption.
func (s *session) inputPacket() *packet.PlayerAuthInput {
	s.mu.Lock()
	s.tick++
	pitch, yaw, pos, tick := s.pitch, s.yaw, s.pos, s.tick
	jump, sneak, sprint := s.wantJump, s.sneaking, s.sprinting
	s.wantJump = false
	// Take any queued stack request so it rides this tick, exactly as a modern
	// client does.
	queued := s.pendingStackReq
	s.pendingStackReq = nil
	interaction := s.pendingItemInteraction
	s.pendingItemInteraction = nil
	s.mu.Unlock()

	pk := &packet.PlayerAuthInput{
		Pitch:            pitch,
		Yaw:              yaw,
		HeadYaw:          yaw,
		Position:         pos,
		PlayMode:         packet.PlayModeNormal,
		InputMode:        packet.InputModeTouch,
		InteractionModel: packet.InteractionModelTouch,
		InteractPitch:    pitch,
		InteractYaw:      yaw,
		Tick:             tick,
		InputData:        protocol.NewInputFlags(packet.InputFlagCount),
	}
	if !s.cfg.noAck {
		pk.InputData.Set(packet.InputFlagClientAckServerData)
	}
	cy, sy := math.Cos(float64(yaw)), math.Sin(float64(yaw))
	cp, sp := math.Cos(float64(pitch)), math.Sin(float64(pitch))
	pk.CameraOrientation = mgl32.Vec3{float32(-sy * cp), float32(-sp), float32(cy * cp)}

	if s.cfg.inputFlags {
		f := protocol.NewInputFlags(packet.InputFlagCount)
		f.Set(packet.InputFlagVerticalCollision)
		if jump {
			f.Set(packet.InputFlagStartJumping)
		}
		if sneak {
			f.Set(packet.InputFlagSneaking)
			f.Set(packet.InputFlagPersistSneak)
		}
		if sprint {
			f.Set(packet.InputFlagSprinting)
			f.Set(packet.InputFlagStartSprinting)
		}
		pk.InputData = f
	}
	if queued != nil && len(queued.Requests) > 0 {
		// One request per tick. The modern client attaches the request to the tick
		// it was produced on and leaves the input flags alone.
		pk.ItemStackRequest = protocol.Option(queued.Requests[0])
	}
	if interaction != nil {
		pk.InputData.Set(packet.InputFlagPerformItemInteraction)
		pk.ItemInteractionData = protocol.Option(*interaction)
	}
	return pk
}

// sendStackRequest delivers an ItemStackRequest the way the client's protocol does.
// At 2225 the request is an Optional field of PlayerAuthInput, so it is queued for the
// next tick; sending it standalone is what an older client did, and a 1.21.0 host
// answers the standalone form by closing the connection without a Disconnect packet
// (measured 2026-11-26: RefProbe3 and RefNest both died ~30 ms after the request).
func (s *session) sendStackRequest(pk *packet.ItemStackRequest) error {
	if s.cfg.craftStandalone {
		return s.send(pk)
	}
	s.mu.Lock()
	s.pendingStackReq = pk
	s.mu.Unlock()
	// Give the 20 Hz input loop a tick to carry it, so the caller's next read sees
	// the response if one is coming.
	time.Sleep(inputPeriod + 20*time.Millisecond)
	return nil
}

func (s *session) inputLoop() {
	defer s.wg.Done()
	t := time.NewTicker(inputPeriod)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			if s.send(s.inputPacket()) == nil {
				s.mu.Lock()
				s.authInput++
				s.mu.Unlock()
			}
		}
	}
}

// dimRange is the requested sub-chunk column. Overworld 1.26 is -64..320;
// nether/end are smaller. Values are chunk indices, not block coordinates.
func dimRange(dim int32) (minY, height int32) {
	switch dim {
	case packet.DimensionNether:
		return 0, 128
	case packet.DimensionEnd:
		return 0, 256
	default:
		return -64, 384
	}
}

func (s *session) sendChunkRequest(c chunkKey) {
	minY, height := dimRange(c.dim)
	first := minY >> 4
	last := (minY + height - 1) >> 4

	s.mu.Lock()
	cy := int32(math.Floor(float64(s.pos.Y()))) >> 4
	limit := s.subLimit
	s.mu.Unlock()
	if cy < first {
		cy = first
	}
	if cy > last {
		cy = last
	}

	offs := make([]protocol.SubChunkOffset, 0, last-first+1)
	for y := first; y <= last; y++ {
		offs = append(offs, protocol.SubChunkOffset{0, int8(y - cy), 0})
	}
	step := len(offs)
	if limit > 0 && int(limit) < step {
		step = int(limit)
	}
	for i := 0; i < len(offs); i += step {
		end := i + step
		if end > len(offs) {
			end = len(offs)
		}
		if err := s.send(&packet.SubChunkRequest{
			Dimension: c.dim,
			Offsets:   offs[i:end],
			Position:  protocol.SubChunkPos{c.x, cy, c.z},
		}); err != nil {
			return
		}
		s.mu.Lock()
		s.chunkRequests++
		s.mu.Unlock()
	}
}

func (s *session) chunkLoop() {
	defer s.wg.Done()
	t := time.NewTicker(chunkPeriod)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			for i := 0; i < 8; i++ {
				s.mu.Lock()
				if len(s.chunkQ) == 0 {
					s.mu.Unlock()
					break
				}
				c := s.chunkQ[0]
				s.chunkQ = s.chunkQ[1:]
				s.mu.Unlock()
				s.sendChunkRequest(c)
			}
		}
	}
}

// stop cancels background loops and closes the connection exactly once.
func (s *session) stop() {
	s.cancel()
	// Finish an in-flight write before closing. A ready ticker/handler that
	// reaches send later observes cancellation without touching the connection.
	s.sendMu.Lock()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.sendMu.Unlock()
	s.wg.Wait()
}

// snapshot returns the live metric view used by commands and the final report.
func (s *session) snapshot() map[string]any {
	// itemSummary and craftSummary take s.mu themselves, so collect them
	// before locking here.
	itemSnap := s.itemSummary()
	craftSnap := s.craftSummary()
	s.mu.Lock()
	defer s.mu.Unlock()
	decodeErrors, lastDecodeErr := s.errCounter.snapshot()
	m := map[string]any{
		"joined":             s.joined,
		"spawned":            s.spawned,
		"spawn_ms":           s.spawnMS,
		"alive_ms":           time.Since(s.start).Milliseconds(),
		"proto":              s.proto,
		"addr":               s.addr,
		"direct":             s.direct,
		"name":               s.name,
		"game_data_items":    len(s.gd.Items),
		"entity_runtime_id":  s.gd.EntityRuntimeID,
		"world_name":         s.gd.WorldName,
		"base_game_version":  s.gd.BaseGameVersion,
		"chunk_radius":       s.radius,
		"position":           []float32{s.pos.X(), s.pos.Y(), s.pos.Z()},
		"tick":               s.tick,
		"packets_total":      s.packetsTotal,
		"unknown_packets":    s.unknownPackets,
		"sent_total":         s.sentTotal,
		"send_errors":        s.sendErrors,
		"decode_errors":      decodeErrors,
		"bad_packets":        s.badPackets,
		"last_bad_packet_id": s.lastBadID,
		"last_bad_len":       s.lastBadLen,
		"last_bad_hex":       s.lastBadHex,
		"last_bad_error":     s.lastBadError,
		"latency_echo":       s.latencyEcho,
		"forms":              s.forms,
		"chunk_requests":     s.chunkRequests,
		"auth_input":         s.authInput,
		"disconnect_reason":  s.disconnectReason,
		"error":              s.errorText,
		"violations":         s.violations,
		"last_violation":     s.lastViolation,
	}
	for k, v := range s.packets {
		m["packet_"+k] = v
	}
	for k, v := range s.sent {
		m["sent_"+k] = v
	}
	for k, v := range itemSnap {
		m[k] = v
	}
	for k, v := range craftSnap {
		m[k] = v
	}
	if lastDecodeErr != "" {
		m["last_decode_error"] = lastDecodeErr
	}
	return m
}

// snapshotJSON is used by the `dump` command response.
func (s *session) snapshotJSON() json.RawMessage {
	b, _ := json.Marshal(s.snapshot())
	return b
}
