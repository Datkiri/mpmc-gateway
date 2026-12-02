package blocktranslate

import (
	"fmt"
	"sort"
	"testing"
)

// TestDumpRealPalette resolves the palette hashes captured from a real 1.21.0
// (685) host against both registries, so a wrong block type is visible as a
// name mismatch instead of a screenshot.
func TestDumpRealPalette(t *testing.T) {
	hashes := []uint32{
		0xf5ac7cfb, 0x3b4268e2, 0xdbf44120, 0x3057fa73,
		0x5b235f1a, 0x11d6055e, 0x9517c79d, 0xa3bfe7b9,
		0x8ed99c8c, 0xac29dcc4, 0xb37decd2, 0x962dac9a,
		0xbad1fce0, 0x87e6536b, 0x843c4b64, 0x14d23319,
	}
	m, err := New(685, NativeProtocol, true, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Logf("src states=%d target states=%d fallbacks=%d skippedCustom=%d",
		len(m.source.states), len(m.target.states), m.fallbacks, m.skippedCustom)
	for _, h := range hashes {
		srcIdx, ok := m.source.byHash[h]
		if !ok {
			t.Logf("%08x  NOT IN 685 REGISTRY", h)
			continue
		}
		srcName := m.source.states[srcIdx].Name
		srcProps := fmtProps(m.source.states[srcIdx].Properties)
		out, err := m.Map(h)
		if err != nil {
			t.Logf("%08x  %s%s  MAP ERROR %v", h, srcName, srcProps, err)
			continue
		}
		dstIdx, ok := m.target.byHash[out]
		if !ok {
			t.Logf("%08x  %s%s -> %08x NOT IN 2225 REGISTRY", h, srcName, srcProps, out)
			continue
		}
		dstName := m.target.states[dstIdx].Name
		dstProps := fmtProps(m.target.states[dstIdx].Properties)
		t.Logf("%08x  %-45s -> %08x  %s%s", h, srcName+srcProps, out, dstName, dstProps)
	}
}

func fmtProps(p map[string]any) string {
	if len(p) == 0 {
		return ""
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := " ["
	for i, k := range keys {
		if i > 0 {
			s += ","
		}
		s += fmt.Sprintf("%s=%v", k, p[k])
	}
	return s + "]"
}
