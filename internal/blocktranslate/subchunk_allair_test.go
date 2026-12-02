package blocktranslate

import (
	"bytes"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestSubChunkClearsPayloadOnNonSuccessResults pins the fix for the client dying with
// ClientDisconnection-90 / codeword "Block".
//
// The 685 codec writes a BARE length-prefixed payload for every entry, including
// SUCCESS_ALL_AIR. A host answering "nothing here" therefore writes length 0, and the
// fork's reader stores it as Optional[[]byte]{} — PRESENT but empty. 2225 encodes that
// field as OptionalFunc (presence byte + length), so forwarding it verbatim tells the
// client "payload present, 0 bytes" and its sub-chunk parser fails on an empty buffer.
//
// If this test ever fails, do NOT relax the assertion: re-read the comment in network.go
// and confirm against a live session that the client still survives an all-air entry.
func TestSubChunkClearsPayloadOnNonSuccessResults(t *testing.T) {
	mapper, err := New(1001, 2193, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	in := &packet.SubChunk{
		CacheEnabled: false,
		SubChunkEntries: []protocol.SubChunkEntry{
			{
				Offset:     protocol.SubChunkOffset{0, 5, 0},
				Result:     protocol.SubChunkResultSuccessAllAir,
				RawPayload: protocol.Option([]byte{}), // present-but-empty: the wire shape the 685 reader produces
				BlobHash:   protocol.Option(uint64(0)),
			},
			{
				Offset:     protocol.SubChunkOffset{0, 6, 0},
				Result:     protocol.SubChunkResultChunkNotFound,
				RawPayload: protocol.Option([]byte{}),
			},
		},
	}
	out, err := mapper.Translate(in)
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		t.Fatal("packet was dropped; the session would lose the sub-chunk response entirely")
	}
	sc, ok := out.(*packet.SubChunk)
	if !ok {
		t.Fatalf("unexpected type %T", out)
	}
	if len(sc.SubChunkEntries) != 2 {
		t.Fatalf("entry count changed: %d", len(sc.SubChunkEntries))
	}
	for i, e := range sc.SubChunkEntries {
		if _, present := e.RawPayload.Value(); present {
			t.Errorf("entry %d (result %d) still carries a PRESENT payload: the client parses it and fails", i, e.Result)
		}
		if _, present := e.BlobHash.Value(); present {
			t.Errorf("entry %d (result %d) still carries a blob hash", i, e.Result)
		}
	}

	// Wire-level check: 2225 writes offset[3] | result | presence. The presence byte must be 0.
	var buf bytes.Buffer
	w := protocol.NewWriter(&buf, 0)
	sc.SubChunkEntries[0].Marshal(w)
	raw := buf.Bytes()
	if len(raw) < 5 {
		t.Fatalf("entry marshalled to %d bytes: %x", len(raw), raw)
	}
	if got := raw[4]; got != 0 {
		t.Fatalf("payload presence byte = %d, want 0 (0 = absent); raw=%x", got, raw)
	}

	// The input packet must not be mutated: verifyRoundTrip and the audit path re-read it.
	if _, present := in.SubChunkEntries[0].RawPayload.Value(); !present {
		t.Error("input packet was mutated; audit/verify would then report a different packet than was sent")
	}
}
