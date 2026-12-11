package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"

	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
)

// ★ WHY THIS TEST EXISTS — the silent-drop bug.
//
// 1.26.60 carries ItemStackRequest as an Optional field of PlayerAuthInput and gates it on
// the Optional being present:
//
//	protocol.OptionalFunc(io, &pk.ItemStackRequest, func(x *protocol.ItemStackRequest) { ... })
//
// 1.21.0 gates the very same field on InputData bit 36 (InputFlagPerformItemStackRequest):
//
//	if pk.InputData&InputFlagPerformItemStackRequest != 0 { protocol.Single(io, &pk.ItemStackRequest) }
//
// So a modern client sends the request with bit 36 CLEAR, and an encoder that keys on the
// flag alone writes neither the request nor the bit: the craft vanishes between client and
// host with no error on either side. That is the exact shape of the reported symptom,
// "crafting does not work and there is no error".
//
// The fix promotes Optional presence into the flag on the write path. This test pins it.

// nestedRequest is the payload a 1.26.60 client attaches when the player crafts.
func nestedRequest() protocol.ItemStackRequest {
	return protocol.ItemStackRequest{
		RequestID: 1,
		Actions: []protocol.StackRequestAction{
			&protocol.CraftCreativeStackRequestAction{CreativeItemNetworkID: 495},
		},
	}
}

// authInputWithRequest builds a 2225 PlayerAuthInput that carries a request while leaving
// the input flags alone, exactly as the real client does.
func authInputWithRequest() *packet.PlayerAuthInput {
	return &packet.PlayerAuthInput{
		Position:         [3]float32{0.5, 70, 0.5},
		InputMode:        packet.InputModeTouch,
		PlayMode:         packet.PlayModeNormal,
		InteractionModel: packet.InteractionModelTouch,
		Tick:             42,
		InputData:        protocol.NewInputFlags(packet.InputFlagCount),
		ItemStackRequest: protocol.Option(nestedRequest()),
	}
}

// legacyAuthInputBytes converts the 2225 tick to 685 and marshals it host-bound.
func legacyAuthInputBytes(t *testing.T, pk *packet.PlayerAuthInput) []byte {
	t.Helper()
	codec := v1_21_0.New()
	converted := codec.ConvertFromLatest(pk, nil)
	if len(converted) != 1 {
		t.Fatalf("converted count=%d, want 1", len(converted))
	}
	var buf bytes.Buffer
	converted[0].Marshal(codec.NewWriter(&buf, 0))
	return buf.Bytes()
}

// TestNestedRequestSurvivesConversion decodes the host-bound bytes back into the 685
// PlayerAuthInput layout and asserts the request fields came through unchanged. It reads
// the bytes rather than the packet object because ConvertFromLatest returns an opaque
// wrapper that only exposes Marshal.
func TestNestedRequestSurvivesConversion(t *testing.T) {
	got := legacyAuthInputBytes(t, authInputWithRequest())
	r := &byteReader{buf: got}

	r.skip(4 + 4 + 12 + 8 + 4) // Pitch, Yaw, Position, MoveVector, HeadYaw
	flags := r.varuint()
	if flags&(1<<36) == 0 {
		t.Fatalf("flag 36 (PerformItemStackRequest) clear in %#x: a 685 host reads past the request", flags)
	}
	r.varuint() // InputMode
	playMode := r.varuint()
	r.varuint() // InteractionModel
	if playMode == 2 {
		r.skip(12) // GazeDirection, only present in PlayModeReality
	}
	r.varuint() // Tick
	r.skip(12)  // Delta

	// ★ MEASURED 2026-11-27: bit 36 carries ONE BARE request — there is NO
	// Varuint32 batch count here. The count belongs to the standalone packet 147
	// only. A native 685 client with the count prefixed made BDS close the
	// socket; without it BDS answered ItemStackResponse and kept the session.
	// The next byte is therefore the RequestID itself (zigzag varint).
	requestID := r.zigzag()
	if requestID != 1 {
		t.Fatalf("RequestID=%d, want 1 (first byte after Delta, no batch count)", requestID)
	}
	if n := r.varuint(); n != 1 {
		t.Fatalf("actions=%d, want 1", n)
	}
	if id := r.byte(); id != 14 {
		t.Fatalf("action id=%d, want 14 (CraftCreative)", id)
	}
	if creativeID := r.varuint(); creativeID != 495 {
		t.Fatalf("creativeItemNetworkID=%d, want 495", creativeID)
	}
	if n := r.varuint(); n != 0 {
		t.Fatalf("filterStrings=%d, want 0", n)
	}
	if cause := r.int32(); cause != 0 {
		t.Fatalf("filterCause=%d, want 0", cause)
	}
	// The payload must end with the 8-byte AnalogueMoveVector that follows the request.
	if rem := r.rest(); len(rem) != 8 {
		t.Fatalf("%d trailing bytes, want 8 (AnalogueMoveVector): %s", len(rem), hex.EncodeToString(rem))
	}
	if err := r.err(); err != nil {
		t.Fatalf("payload truncated: %v", err)
	}
}

// byteReader is a minimal cursor over the host-bound payload. It records the first
// out-of-range read instead of panicking so a truncated payload fails with a message.
type byteReader struct {
	buf []byte
	off int
	bad error
}

func (r *byteReader) err() error { return r.bad }

func (r *byteReader) take(n int) []byte {
	if r.bad != nil {
		return make([]byte, n)
	}
	if r.off+n > len(r.buf) {
		r.bad = errShortPayload
		return make([]byte, n)
	}
	out := r.buf[r.off : r.off+n]
	r.off += n
	return out
}

var errShortPayload = errors.New("short payload")

func (r *byteReader) skip(n int) { r.take(n) }

func (r *byteReader) byte() byte {
	b := r.take(1)
	return b[0]
}

func (r *byteReader) varuint() uint64 {
	var v uint64
	var shift uint
	for {
		c := r.byte()
		v |= uint64(c&0x7f) << shift
		if c&0x80 == 0 {
			return v
		}
		shift += 7
	}
}

func (r *byteReader) zigzag() int32 {
	v := r.varuint()
	return int32(v>>1) ^ -int32(v&1)
}

func (r *byteReader) int32() int32 {
	b := r.take(4)
	return int32(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24)
}

func (r *byteReader) rest() []byte {
	if r.bad != nil {
		return nil
	}
	return r.buf[r.off:]
}

// TestNestedRequestOnWire pins the host-bound bytes. The 685 PlayerAuthInput layout puts the
// flags varuint64 at a fixed offset: Pitch(4) Yaw(4) Position(12) MoveVector(8) HeadYaw(4).
func TestNestedRequestOnWire(t *testing.T) {
	got := legacyAuthInputBytes(t, authInputWithRequest())

	const flagsOffset = 4 + 4 + 12 + 8 + 4
	// 2^36 as a varuint64: five continuation groups of 0, then 0x02.
	wantFlags := []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x02}
	if len(got) < flagsOffset+len(wantFlags) {
		t.Fatalf("payload too short: %d bytes", len(got))
	}
	if !bytes.Equal(got[flagsOffset:flagsOffset+len(wantFlags)], wantFlags) {
		t.Fatalf("input flags at offset %d = %s, want %s (bit 36 = PerformItemStackRequest)",
			flagsOffset,
			hex.EncodeToString(got[flagsOffset:flagsOffset+len(wantFlags)]),
			hex.EncodeToString(wantFlags))
	}

	// RequestID 1 is a VARINT (zigzag 1 => 0x02), then one action (0x01), action id
	// 14 (0x0e), creativeItemNetworkID 495 (0xef 0x03), no filter strings (0x00),
	// filterCause 0 (00 00 00 00). The int32 form this used to assert (01 00 00 00)
	// is the bug that made crafting fail: see marshalItemStackRequest.
	wantReq := []byte{0x02, 0x01, 0x0e, 0xef, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00}
	if n := bytes.Count(got, wantReq); n != 1 {
		t.Fatalf("request body appears %d times, want 1\n got=%s", n, hex.EncodeToString(got))
	}

	// The payload must end with the 8-byte AnalogueMoveVector that follows the request.
	if len(got) < 8 || !bytes.Equal(got[len(got)-8:], make([]byte, 8)) {
		t.Fatalf("payload does not end with an empty AnalogueMoveVector: %s", hex.EncodeToString(got))
	}
}

// TestNoRequestLeavesFlagClear is the control: a tick with no request must not set bit 36,
// otherwise every ordinary movement packet would claim to carry a stack request and the host
// would try to parse one out of the movement bytes.
func TestNoRequestLeavesFlagClear(t *testing.T) {
	pk := authInputWithRequest()
	pk.ItemStackRequest = protocol.Optional[protocol.ItemStackRequest]{}

	got := legacyAuthInputBytes(t, pk)
	const flagsOffset = 4 + 4 + 12 + 8 + 4
	wantFlags := []byte{0x00} // zero flags is a single varuint64 group
	if !bytes.Equal(got[flagsOffset:flagsOffset+1], wantFlags) {
		t.Fatalf("input flags = %s, want 00 (no request ⇒ no flag 36)",
			hex.EncodeToString(got[flagsOffset:flagsOffset+1]))
	}
	if bytes.Contains(got, []byte{0x0e}) {
		t.Logf("note: 0x0e present incidentally in %s", hex.EncodeToString(got))
	}
}
