package main

import (
	"bytes"
	"os"
	"sort"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
)

// TestFitHostTableOffset fits a piecewise-constant offset between the host's item
// IDs and the baked 685 table, using the host's own recipes as samples.
//
// The baked table comes from Dragonfly's item_runtime_ids.nbt, which covers
// 1.21.0-1.21.3 under ONE protocol number (685). Those four releases do not
// share an item table, so the baked IDs drift from any single host by the number
// of entries inserted before each item. That drift is piecewise constant, which
// makes it measurable and therefore correctable.
func TestFitHostTableOffset(t *testing.T) {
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
		table int32
		host  int32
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
			return
		}
		samples = append(samples, sample{name: key, table: tableID, host: out[0].NetworkID})
	}
	for _, r := range pk.ShapedRecipes {
		add(r.RecipeID, r.Output)
	}
	for _, r := range pk.ShapelessRecipes {
		add(r.RecipeID, r.Output)
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].table < samples[j].table })

	// Reject samples whose recipe identifier does not actually name its output:
	// those show up as wild deltas (hundreds of slots away).
	clean := samples[:0]
	for _, s := range samples {
		d := s.host - s.table
		if d > 3 || d < -3 {
			continue
		}
		clean = append(clean, s)
	}
	samples = clean

	// Fit: the offset is a step function of the HOST id. A single sample whose
	// recipe identifier is a red herring must not move a boundary, so each
	// sample's delta is median-filtered over its neighbours before the steps are
	// read off. Without the filter one bad cherry_wood recipe shifted the whole
	// negative half of the table.
	sorted := make([]int32, len(samples))
	for i, s := range samples {
		sorted[i] = s.host - s.table
	}
	smoothed := make([]int32, len(samples))
	const radius = 9
	for i := range samples {
		lo := i - radius
		if lo < 0 {
			lo = 0
		}
		hi := i + radius
		if hi >= len(samples) {
			hi = len(samples) - 1
		}
		window := append([]int32(nil), sorted[lo:hi+1]...)
		sort.Slice(window, func(a, b int) bool { return window[a] < window[b] })
		smoothed[i] = window[len(window)/2]
	}
	type step struct {
		from  int32
		delta int32
	}
	var steps []step
	for i := range samples {
		if i > 0 && smoothed[i] == smoothed[i-1] {
			continue
		}
		steps = append(steps, step{from: samples[i].host, delta: smoothed[i]})
	}
	for _, s := range steps {
		t.Logf("STEP from hostID %-6d delta=%+d", s.from, s.delta)
	}

	deltaAt := func(hostID int32) int32 {
		out := int32(0)
		for _, s := range steps {
			if hostID >= s.from {
				out = s.delta
			}
		}
		return out
	}

	// Validate: correcting each sample by the fitted offset must land on a table
	// entry whose name matches the recipe. tableID = hostID - delta(hostID).
	ok, bad := 0, 0
	for _, s := range samples {
		corrected := s.host - deltaAt(s.host)
		name, found := byID[corrected]
		if found && name == s.name {
			ok++
			continue
		}
		bad++
		if bad <= 12 {
			t.Logf("MISS name=%-40q host=%-5d -> corrected=%-5d table=%q", s.name, s.host, corrected, name)
		}
	}
	t.Logf("VALIDATION: %d/%d samples land on their own name after the fit (%d miss)", ok, ok+bad, bad)
}
