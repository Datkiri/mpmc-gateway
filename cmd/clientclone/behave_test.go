package main

import (
	"testing"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestRequestModeChunkIsQueued pins the gate that decides "this LevelChunk is a shell, ask
// for its sub-chunks".
//
// Measured 2026-12-03, reverse direction (1.21.0 client -> 1.26.60 host behind the relay):
// the client reported LevelChunk=67, SubChunkRequest=0, SubChunk=0 — it spawned into an
// empty world and every other assertion still passed. The 685 codec folds SubChunkLimit into
// SubChunkCount as 0xFFFFFFFE/0xFFFFFFFF and leaves that sentinel in SubChunkCount after
// reading, so a gate of `SubChunkCount == 0` never matched. After the fix the same run
// reported sent 201 SubChunkRequest, received 201 SubChunk.
// TestJumpArcStartsWithoutOnGround pins the live root-cause fix: BDS 1.26.60
// never reports OnGround=true to this client, so the arc must start from the
// jump command alone and anchor to the current host s.pos.Y.
func TestJumpArcStartsWithoutOnGround(t *testing.T) {
	s := newSession(config{})
	s.onGround = false
	s.pos = mgl32.Vec3{4, 70, -2}
	base := s.pos.Y()

	s.mu.Lock()
	firstTick, airborne := s.advanceJumpArc(true)
	firstOffset := s.jumpOffset
	s.mu.Unlock()
	if !firstTick || !airborne || firstOffset <= 0 {
		t.Fatalf("take-off with onGround=false: first=%t airborne=%t offset=%v", firstTick, airborne, firstOffset)
	}
	if s.pos.Y() != base {
		t.Fatalf("s.pos was mutated: Y=%v, want %v", s.pos.Y(), base)
	}

	landed := false
	for i := 0; i < jumpMaxTicks+2; i++ {
		s.mu.Lock()
		firstTick, airborne = s.advanceJumpArc(false)
		offset := s.jumpOffset
		s.mu.Unlock()
		if firstTick {
			t.Fatalf("StartJumping repeated on arc tick %d", i+2)
		}
		if offset == 0 && !airborne {
			landed = true
			break
		}
	}
	if !landed {
		t.Fatal("arc did not return to zero with onGround=false")
	}
	if got := s.currentInputPosition().Y(); got != base {
		t.Fatalf("input position Y=%v after landing, want %v", got, base)
	}
}

// TestJumpArcOffsetReturnsToGround pins the local jump arc introduced so a
// jump command produces a real vertical delta on the wire. The host stays
// authoritative for s.pos: only the outgoing PlayerAuthInput Y is offset.
func TestJumpArcOffsetReturnsToGround(t *testing.T) {
	s := newSession(config{inputFlags: true})
	s.onGround = true
	s.pos = mgl32.Vec3{1, 64, 2}
	base := s.pos.Y()

	s.wantJump = true
	first := s.inputPacket()
	if first.Position.Y() <= base {
		t.Fatalf("take-off Y=%v, want > host Y=%v", first.Position.Y(), base)
	}
	if !first.InputData.Load(packet.InputFlagStartJumping) {
		t.Fatal("take-off tick must set StartJumping")
	}
	if first.InputData.Load(packet.InputFlagVerticalCollision) {
		t.Fatal("airborne tick must clear VerticalCollision")
	}
	if got := s.currentInputPosition().Y(); got != first.Position.Y() {
		t.Fatalf("currentInputPosition Y=%v, want input tick Y=%v", got, first.Position.Y())
	}
	if s.pos.Y() != base {
		t.Fatalf("inputPacket mutated s.pos: Y=%v, want %v", s.pos.Y(), base)
	}

	peak := first.Position.Y()
	landed := false
	for i := 0; i < jumpMaxTicks+2; i++ {
		pk := s.inputPacket()
		if pk.InputData.Load(packet.InputFlagStartJumping) {
			t.Fatalf("StartJumping repeated on arc tick %d", i+2)
		}
		if pk.Position.Y() > peak {
			peak = pk.Position.Y()
		}
		if pk.Position.Y() == base {
			landed = true
			break
		}
	}
	if !landed {
		t.Fatalf("jump arc never returned to ground: peak=%v base=%v", peak, base)
	}
	if got := s.currentInputPosition().Y(); got != base {
		t.Fatalf("currentInputPosition Y=%v after landing, want %v", got, base)
	}
	if s.jumpTicksLeft != 0 || s.jumpVy != 0 {
		t.Fatalf("arc state not cleared: ticks=%d vy=%v", s.jumpTicksLeft, s.jumpVy)
	}
}

// TestJumpFlagWithoutInputFlags guards the correction that -input-flags is
// OFF by default: StartJumping must still reach the host on exactly one tick.
func TestJumpFlagWithoutInputFlags(t *testing.T) {
	s := newSession(config{})
	s.onGround = true
	s.pos = mgl32.Vec3{1, 64, 2}
	s.wantJump = true
	first := s.inputPacket()
	if !first.InputData.Load(packet.InputFlagStartJumping) {
		t.Fatal("StartJumping missing on take-off tick with inputFlags off")
	}
	if first.InputData.Load(packet.InputFlagVerticalCollision) {
		t.Fatal("airborne tick must clear VerticalCollision on the base flags")
	}
	if !first.InputData.Load(packet.InputFlagClientAckServerData) {
		t.Fatal("base flags must carry ClientAckServerData")
	}
	next := s.inputPacket()
	if next.InputData.Load(packet.InputFlagStartJumping) {
		t.Fatal("StartJumping repeated on the tick after take-off")
	}
}

// TestInputFlagsPreserveAck guards the replacement flag set: s.cfg.inputFlags
// builds a fresh InputData, which used to silently drop the server-data ack
// that gates BDS's ItemStackRequest queue.
func TestInputFlagsPreserveAck(t *testing.T) {
	cases := []struct {
		name       string
		inputFlags bool
		noAck      bool
		wantAck    bool
	}{
		{"default", false, false, true},
		{"input flags on", true, false, true},
		{"input flags on, no-ack", true, true, false},
		{"no-ack", false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSession(config{inputFlags: c.inputFlags, noAck: c.noAck})
			s.onGround, s.wantJump = true, true
			first := s.inputPacket()
			if got := first.InputData.Load(packet.InputFlagClientAckServerData); got != c.wantAck {
				t.Fatalf("ClientAckServerData=%t, want %t", got, c.wantAck)
			}
			// Jump/ground flags must reach the host even when -input-flags is
			// off: StartJumping on take-off, no VerticalCollision while airborne.
			if !first.InputData.Load(packet.InputFlagStartJumping) {
				t.Fatal("StartJumping missing on take-off tick")
			}
			if first.InputData.Load(packet.InputFlagVerticalCollision) {
				t.Fatal("VerticalCollision set while airborne")
			}
			grounded := false
			for i := 0; i < jumpMaxTicks+2; i++ {
				pk := s.inputPacket()
				if !pk.InputData.Load(packet.InputFlagVerticalCollision) {
					continue
				}
				grounded = true
				if pk.InputData.Load(packet.InputFlagStartJumping) {
					t.Fatal("StartJumping repeated after take-off")
				}
				if got := pk.InputData.Load(packet.InputFlagClientAckServerData); got != c.wantAck {
					t.Fatalf("grounded tick ClientAckServerData=%t, want %t", got, c.wantAck)
				}
				break
			}
			if !grounded {
				t.Fatal("VerticalCollision never set after the arc landed")
			}
		})
	}
}

func TestRequestModeChunkIsQueued(t *testing.T) {
	cases := []struct {
		name  string
		count uint32
		limit protocol.Optional[int32]
		want  int
	}{
		{"2225 request mode (count 0 + limit)", 0, protocol.Option[int32](9), 1},
		{"685 request mode with a limit", 0xFFFFFFFE, protocol.Option[int32](9), 1},
		{"685 request mode, no limit", 0xFFFFFFFF, protocol.Option[int32](-1), 1},
		{"a chunk that already carries its sub-chunks", 7, protocol.Optional[int32]{}, 0},
		{"count without a limit is not request mode", 0, protocol.Optional[int32]{}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSession(config{})
			s.handle(&packet.LevelChunk{
				Position:      protocol.ChunkPos{3, -7},
				Dimension:     0,
				SubChunkCount: c.count,
				SubChunkLimit: c.limit,
			})
			if got := len(s.chunkQ); got != c.want {
				t.Fatalf("queued %d chunk(s), want %d", got, c.want)
			}
			if c.want == 0 {
				return
			}
			if got := s.chunkQ[0]; got.x != 3 || got.z != -7 || got.dim != 0 {
				t.Fatalf("queued %+v, want chunk (3,-7) dim 0", got)
			}
			// The same chunk announced twice must not double-queue.
			s.handle(&packet.LevelChunk{
				Position:      protocol.ChunkPos{3, -7},
				Dimension:     0,
				SubChunkCount: c.count,
				SubChunkLimit: c.limit,
			})
			if got := len(s.chunkQ); got != 1 {
				t.Fatalf("a repeated announcement queued %d chunk(s), want 1", got)
			}
		})
	}
}
