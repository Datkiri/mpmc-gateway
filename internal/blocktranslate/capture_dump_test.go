package blocktranslate

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestDumpCapturedSubChunks(t *testing.T) {
	path := os.Getenv("XV_CAPTURE")
	if path == "" {
		t.Skip("XV_CAPTURE not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	states, err := historicalStates(685)
	if err != nil {
		t.Fatalf("states: %v", err)
	}
	byHash := map[uint32]string{}
	for _, s := range states {
		h, herr := StateHash(s.Name, s.Properties)
		if herr == nil {
			byHash[h] = s.Name
		}
	}
	mp, err := New(685, NativeProtocol, true, nil)
	if err != nil {
		t.Fatalf("mapper: %v", err)
	}
	mapped := func(id uint32) string {
		src, ok := byHash[id]
		if !ok {
			return fmt.Sprintf("?%08x", id)
		}
		out, merr := mp.Map(id)
		if merr != nil {
			return src + "->ERR"
		}
		idx, ok := mp.target.byHash[out]
		if !ok {
			return src + "->?target"
		}
		dst := mp.target.states[idx].Name
		if dst == src {
			return src
		}
		return src + "->" + dst
	}
	off := 0
	rd := func() uint32 {
		var v uint32
		var shift uint
		for {
			b := data[off]
			off++
			v |= uint32(b&0x7f) << shift
			if b&0x80 == 0 {
				return v
			}
			shift += 7
		}
	}
	cache := data[off]
	off++
	dim := rd()
	px, py, pz := rd(), rd(), rd()
	count := binary.LittleEndian.Uint32(data[off:])
	off += 4
	t.Logf("cache=%d dim=%d chunkPos=[%d %d %d] entries=%d", cache, dim, px, py, pz, count)

	for i := 0; i < int(count); i++ {
		ox, oy, oz := int8(data[off]), int8(data[off+1]), int8(data[off+2])
		off += 3
		res := data[off]
		off++
		ln := int(rd())
		payload := data[off : off+ln]
		off += ln
		hm := data[off]
		off++
		if hm == 1 {
			off += 512
		}
		if cache != 0 {
			off += 8
		}
		ver := payload[0]
		layers := payload[1]
		p := 2
		var y int8
		if ver == 9 {
			y = int8(payload[p])
			p++
		}
		var names []string
		for L := 0; L < int(layers); L++ {
			h := payload[p]
			p++
			bits := h >> 1
			if bits == 0 {
				continue
			}
			per := 4096 / (32 / int(bits))
			if 4096%(32/int(bits)) != 0 {
				per++
			}
			p += per * 4
			readZZ := func() int32 {
				var v uint32
				var shift uint
				for {
					b := payload[p]
					p++
					v |= uint32(b&0x7f) << shift
					if b&0x80 == 0 {
						break
					}
					shift += 7
				}
				return int32(v>>1) ^ -int32(v&1)
			}
			n := readZZ()
			for j := int32(0); j < n; j++ {
				id := uint32(readZZ())
				names = append(names, mapped(id))
			}
		}
		t.Logf("idx=%2d off=[%2d %3d %2d] absY=%3d res=%d hm=%d payloadY=%3d ver=%d layers=%d tail=%d\n      %s",
			i, ox, oy, oz, int(py)+int(oy), res, hm, y, ver, layers, len(payload)-p,
			strings.Join(names, " "))
	}
}
