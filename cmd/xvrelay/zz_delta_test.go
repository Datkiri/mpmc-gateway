package main

import (
	"bytes"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
)

// TestOutputIDDelta measures, over every recipe whose identifier names its own
// output exactly, the difference between the ID the host put on the wire and the
// ID the baked 685 table assigns to that name.
//
// A delta that is 0 below some boundary and -1 above it means the baked table has
// ONE extra entry inserted at that boundary: every name above it is then off by
// one, which is exactly the "recipe results are the wrong item" family of bugs.
// A histogram makes that visible instead of arguing about single items.
func TestOutputIDDelta(t *testing.T) {
	path := `D:\Documents\Muti Player For MCPE\_xver-historical-publish\dist\log\wire-52-193753.bin`
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("capture not available: %v", err)
	}
	var pk packet.CraftingData
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("decode panicked: %v", r)
			}
		}()
		pk.Marshal(protocol.NewReader(bytes.NewBuffer(data), 0, false))
	}()

	historical, err := v685.Items()
	if err != nil {
		t.Fatalf("685 item table: %v", err)
	}
	byID := make(map[int32]string, len(historical))
	for name, id := range historical {
		byID[id] = name
	}

	type sample struct {
		name  string
		outID int32
		table int32
	}
	var samples []sample
	add := func(recipeID string, out []protocol.ItemStack) {
		if len(out) != 1 {
			return
		}
		name := normaliseRecipeID(recipeID)
		if name == "" {
			return
		}
		key := "minecraft:" + name
		tableID, ok := historical[key]
		if !ok {
			// Try the raw identifier too (many recipes are "minecraft:Name").
			key = recipeID
			tableID, ok = historical[key]
			if !ok {
				return
			}
		}
		samples = append(samples, sample{name: key, outID: out[0].NetworkID, table: tableID})
	}
	for _, r := range pk.ShapedRecipes {
		add(r.RecipeID, r.Output)
	}
	for _, r := range pk.ShapelessRecipes {
		add(r.RecipeID, r.Output)
	}

	histogram := map[int32]int{}
	for _, s := range samples {
		histogram[s.outID-s.table]++
	}
	keys := make([]int, 0, len(histogram))
	for d := range histogram {
		keys = append(keys, int(d))
	}
	sort.Ints(keys)
	for _, d := range keys {
		t.Logf("DELTA %+d : %d recipes", d, histogram[int32(d)])
	}

	// Where does the delta first become non-zero?
	sort.Slice(samples, func(i, j int) bool { return samples[i].table < samples[j].table })
	for _, s := range samples {
		if s.outID != s.table {
			t.Logf("FIRST DIVERGENCE: name=%q table=%d host=%d (delta %+d) table[%d]=%q",
				s.name, s.table, s.outID, s.outID-s.table, s.outID, byID[s.outID])
			break
		}
	}
	t.Logf("%d recipes name their own output; %d have a non-zero delta", len(samples), len(samples)-histogram[0])
	for _, s := range samples {
		if s.outID == s.table {
			continue
		}
		if s.outID-s.table < -3 {
			continue
		}
		t.Logf("OFF  %-44q table=%-6d host=%-6d delta=%+d  hostID resolves to %q",
			s.name, s.table, s.outID, s.outID-s.table, byID[s.outID])
	}
	_ = strings.TrimPrefix
}
