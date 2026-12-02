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

// TestOutputIDNeighbourhood prints every recipe in the capture whose output ID
// falls in the 630..650 window, next to the baked 685 name for that ID.
//
// This is the discriminator for "is the table shifted by one around chain, or is
// the chain recipe the only odd one out": if the host were shifted, the recipe
// that produces warped_fungus_on_a_stick would show ID 639 and the one after it
// 640, and every name would be off by one in a visible, monotone way.
func TestOutputIDNeighbourhood(t *testing.T) {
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

	type row struct {
		recipeID string
		outID    int32
	}
	var rows []row
	add := func(id string, out []protocol.ItemStack) {
		if len(out) != 1 {
			return
		}
		if out[0].NetworkID < 628 || out[0].NetworkID > 652 {
			return
		}
		rows = append(rows, row{recipeID: id, outID: out[0].NetworkID})
	}
	for _, r := range pk.ShapedRecipes {
		add(r.RecipeID, r.Output)
	}
	for _, r := range pk.ShapelessRecipes {
		add(r.RecipeID, r.Output)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].outID < rows[j].outID })
	for _, r := range rows {
		t.Logf("outID=%-5d table=%-38q recipe=%q", r.outID, byID[r.outID], r.recipeID)
	}
	t.Logf("%d recipes in the 628..652 window", len(rows))
}
