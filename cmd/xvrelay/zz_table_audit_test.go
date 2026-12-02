package main

import (
	"bytes"
	"os"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/data/v685"
)

// TestRecipeOutputTableAudit cross-checks the baked 685 item table against the
// host's OWN recipe identifiers.
//
// The host never sends item NAMES at 685 — only numeric runtime IDs — so the
// baked table is the only thing that can turn a recipe output ID into a name.
// But every recipe also carries a human-readable RecipeID that names its result
// ("minecraft:chain", "minecraft:Torch_recipeId"). Where the table and the
// recipe ID disagree, the TABLE is what is wrong: the host authored the ID.
//
// Matching is token-based (camel case + underscore split) so "ButtonAcacia"
// agrees with "acacia_button" while "chain" vs "warped_fungus_on_a_stick" does
// not. That keeps the disagreement count meaningful instead of drowning in
// word-order noise.
func TestRecipeOutputTableAudit(t *testing.T) {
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

	type mismatch struct {
		recipeID  string
		outID     int32
		tableName string
	}
	var checked, agreed int
	var bad []mismatch

	visit := func(recipeID string, out []protocol.ItemStack) {
		if len(out) != 1 || recipeID == "" {
			return
		}
		outID := out[0].NetworkID
		tableName, ok := byID[outID]
		if !ok {
			return
		}
		want := tokensOf(normaliseRecipeID(recipeID))
		if len(want) == 0 {
			return
		}
		checked++
		have := tokensOf(tableName)
		if containsAll(have, want) {
			agreed++
			return
		}
		bad = append(bad, mismatch{recipeID: recipeID, outID: outID, tableName: tableName})
	}
	for _, r := range pk.ShapedRecipes {
		visit(r.RecipeID, r.Output)
	}
	for _, r := range pk.ShapelessRecipes {
		visit(r.RecipeID, r.Output)
	}

	sort.Slice(bad, func(i, j int) bool { return bad[i].recipeID < bad[j].recipeID })
	t.Logf("RECIPE/TABLE AGREEMENT: %d/%d recipes agree with the baked 685 table, %d disagree",
		agreed, checked, len(bad))
	for i, m := range bad {
		if i >= 30 {
			t.Logf("... %d more", len(bad)-30)
			break
		}
		t.Logf("DISAGREE recipe=%-44q outID=%-5d table=%q", m.recipeID, m.outID, m.tableName)
	}

	for _, r := range pk.ShapedRecipes {
		if r.RecipeID != "minecraft:chain" {
			continue
		}
		id := r.Output[0].NetworkID
		t.Logf("CHAIN: outID=%d table[%d]=%q table[%d]=%q table[%d]=%q",
			id, id-1, byID[id-1], id, byID[id], id+1, byID[id+1])
	}
}

// normaliseRecipeID reduces a recipe identifier to the words that name its result.
func normaliseRecipeID(id string) string {
	name := strings.TrimPrefix(id, "minecraft:")
	for _, suffix := range []string{"_recipeId", "_from_", "_smithing"} {
		if i := strings.Index(name, suffix); i > 0 {
			name = name[:i]
		}
	}
	return name
}

// tokensOf splits a Bedrock identifier on underscores and camel-case boundaries.
func tokensOf(name string) []string {
	name = strings.TrimPrefix(name, "minecraft:")
	// Split camel case BEFORE lowering, so "ButtonAcacia" yields button + acacia.
	var expanded strings.Builder
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) {
			expanded.WriteByte('_')
		}
		expanded.WriteRune(unicode.ToLower(r))
	}
	var out []string
	for _, part := range strings.Split(expanded.String(), "_") {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func containsAll(have, want []string) bool {
	for _, w := range want {
		if len(w) < 3 {
			continue
		}
		found := false
		for _, h := range have {
			if strings.Contains(h, w) || strings.Contains(w, h) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
