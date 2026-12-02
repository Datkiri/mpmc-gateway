package v1_21_0

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/mapping"
)

// mapCraftingData translates every item ID a recipe carries into the semantic
// domain named by direction.
//
// ★ BOTH directions need this, and for a long time only the downgrade had it.
// The 685 wire reader converts recipe INGREDIENTS (ItemDescriptorCount) from a
// network ID to a name, so inputs were always usable. It decodes recipe
// RESULTS (ItemStack.NetworkID) verbatim, so on the H→C path every output kept
// its 685 runtime ID and the 1.26.60 client read it as a 2225 runtime ID.
//
// That does not fail loudly: 685 IDs sit a few slots below their 2225
// counterparts, so each result resolved to a DIFFERENT VALID item. Measured
// 2026-11-26 against the 1.21.0 host (see TestCraftingDataUpgradesItemIDsToNative):
//
//	685 stick        (327) -> 2225 327 = minecraft:golden_pickaxe
//	685 gold_ingot   (312) -> 2225 312 = minecraft:wooden_pickaxe
//	685 gold_nugget  (434) -> 2225 434 = minecraft:magma_cream
//	685 charcoal     (309) -> 2225 309 = minecraft:iron_sword
//	685 redstone     (380) -> 2225 380 = minecraft:jungle_boat
//
// which is why the reported symptom was a crafting-table icon where the result
// of a wood log belonged: the recipe matched, the result was the wrong item.
func mapCraftingData(pk *packet.CraftingData, items *mapping.ItemMapper, blocks *mapping.BlockMapper, direction mappingDirection) *packet.CraftingData {
	cloned := *pk
	cloned.ShapedRecipes = filterShapedRecipes(pk.ShapedRecipes, items, blocks, direction)
	cloned.ShapelessRecipes = filterShapelessRecipes(pk.ShapelessRecipes, items, blocks, direction)
	cloned.UserDataShapelessRecipes = filterUserDataRecipes(pk.UserDataShapelessRecipes, items, blocks, direction)
	cloned.SmithingTransformRecipes = filterSmithingTransformRecipes(pk.SmithingTransformRecipes, items, blocks, direction)
	cloned.SmithingTrimRecipes = filterSmithingTrimRecipes(pk.SmithingTrimRecipes, items, direction)
	cloned.PotionRecipes = filterPotionRecipes(pk.PotionRecipes, items, direction)
	cloned.PotionContainerChangeRecipes = filterPotionContainerRecipes(pk.PotionContainerChangeRecipes, items, direction)
	if direction == toTarget {
		// 685 has no representation for these, so they are only dropped on the
		// way down. An upgrade must keep everything the host sent.
		cloned.ShapelessChemistryRecipes = nil
		cloned.ShapedChemistryRecipes = nil
		cloned.MaterialReducers = nil
	}
	cloned.MultiRecipes = append([]protocol.MultiRecipe(nil), pk.MultiRecipes...)
	return &cloned
}

func filterShapedRecipes(recipes []protocol.ShapedRecipe, items *mapping.ItemMapper, blocks *mapping.BlockMapper, direction mappingDirection) []protocol.ShapedRecipe {
	result := make([]protocol.ShapedRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		input, ok := mapDescriptorCounts(recipe.Input, items, direction)
		output, outputOK := mapItemStacks(recipe.Output, items, blocks, direction)
		if !ok || !outputOK {
			continue
		}
		recipe.Input, recipe.Output = input, output
		result = append(result, recipe)
	}
	return result
}

func filterShapelessRecipes(recipes []protocol.ShapelessRecipe, items *mapping.ItemMapper, blocks *mapping.BlockMapper, direction mappingDirection) []protocol.ShapelessRecipe {
	result := make([]protocol.ShapelessRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		input, ok := mapDescriptorCounts(recipe.Input, items, direction)
		output, outputOK := mapItemStacks(recipe.Output, items, blocks, direction)
		if !ok || !outputOK {
			continue
		}
		recipe.Input, recipe.Output = input, output
		result = append(result, recipe)
	}
	return result
}

func filterUserDataRecipes(recipes []protocol.UserDataShapelessRecipe, items *mapping.ItemMapper, blocks *mapping.BlockMapper, direction mappingDirection) []protocol.UserDataShapelessRecipe {
	result := make([]protocol.UserDataShapelessRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		mapped := filterShapelessRecipes([]protocol.ShapelessRecipe{recipe.ShapelessRecipe}, items, blocks, direction)
		if len(mapped) == 1 {
			recipe.ShapelessRecipe = mapped[0]
			result = append(result, recipe)
		}
	}
	return result
}

func filterSmithingTransformRecipes(recipes []protocol.SmithingTransformRecipe, items *mapping.ItemMapper, blocks *mapping.BlockMapper, direction mappingDirection) []protocol.SmithingTransformRecipe {
	result := make([]protocol.SmithingTransformRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		template, okOne := mapDescriptorCount(recipe.Template, items, direction)
		base, okTwo := mapDescriptorCount(recipe.Base, items, direction)
		addition, okThree := mapDescriptorCount(recipe.Addition, items, direction)
		output, okFour := mapItemStack(recipe.Result, items, blocks, direction)
		if !okOne || !okTwo || !okThree || !okFour {
			continue
		}
		recipe.Template, recipe.Base, recipe.Addition, recipe.Result = template, base, addition, output
		result = append(result, recipe)
	}
	return result
}

func filterSmithingTrimRecipes(recipes []protocol.SmithingTrimRecipe, items *mapping.ItemMapper, direction mappingDirection) []protocol.SmithingTrimRecipe {
	result := make([]protocol.SmithingTrimRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		template, okOne := mapDescriptorCount(recipe.Template, items, direction)
		base, okTwo := mapDescriptorCount(recipe.Base, items, direction)
		addition, okThree := mapDescriptorCount(recipe.Addition, items, direction)
		if !okOne || !okTwo || !okThree {
			continue
		}
		recipe.Template, recipe.Base, recipe.Addition = template, base, addition
		result = append(result, recipe)
	}
	return result
}

func filterPotionRecipes(recipes []protocol.PotionRecipe, items *mapping.ItemMapper, direction mappingDirection) []protocol.PotionRecipe {
	result := make([]protocol.PotionRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		input, okOne := mapItemID(recipe.InputPotionID, items, direction)
		reagent, okTwo := mapItemID(recipe.ReagentItemID, items, direction)
		output, okThree := mapItemID(recipe.OutputPotionID, items, direction)
		if !okOne || !okTwo || !okThree {
			continue
		}
		recipe.InputPotionID, recipe.ReagentItemID, recipe.OutputPotionID = input, reagent, output
		result = append(result, recipe)
	}
	return result
}

func filterPotionContainerRecipes(recipes []protocol.PotionContainerChangeRecipe, items *mapping.ItemMapper, direction mappingDirection) []protocol.PotionContainerChangeRecipe {
	result := make([]protocol.PotionContainerChangeRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		input, okOne := mapItemID(recipe.InputItemID, items, direction)
		reagent, okTwo := mapItemID(recipe.ReagentItemID, items, direction)
		output, okThree := mapItemID(recipe.OutputItemID, items, direction)
		if !okOne || !okTwo || !okThree {
			continue
		}
		recipe.InputItemID, recipe.ReagentItemID, recipe.OutputItemID = input, reagent, output
		result = append(result, recipe)
	}
	return result
}

// mapItemID translates one bare item network ID in the given direction.
func mapItemID(id int32, items *mapping.ItemMapper, direction mappingDirection) (int32, bool) {
	if items == nil {
		return 0, false
	}
	if direction == toTarget {
		return items.NativeToTarget(id)
	}
	return items.TargetToNative(id)
}

func mapDescriptorCounts(values []protocol.ItemDescriptorCount, items *mapping.ItemMapper, direction mappingDirection) ([]protocol.ItemDescriptorCount, bool) {
	mapped := make([]protocol.ItemDescriptorCount, len(values))
	for index, value := range values {
		var ok bool
		mapped[index], ok = mapDescriptorCount(value, items, direction)
		if !ok {
			return nil, false
		}
	}
	return mapped, true
}

func mapDescriptorCount(value protocol.ItemDescriptorCount, items *mapping.ItemMapper, direction mappingDirection) (protocol.ItemDescriptorCount, bool) {
	switch descriptor := value.Descriptor.(type) {
	case nil, *protocol.InvalidItemDescriptor, *protocol.ItemTagItemDescriptor, *protocol.MoLangItemDescriptor:
		return value, true
	case *protocol.DefaultItemDescriptor:
		if descriptor.Name == "" {
			return value, true
		}
		// An UPGRADE never drops on an ingredient. The wire reader already turned
		// the 685 network ID into a semantic name, and the client resolves that
		// name against its OWN registry — a name 1.26.60 no longer knows simply
		// matches nothing, which is harmless. Dropping the whole recipe instead
		// cost 42 recipes (2085 -> 2043) for no benefit. Only the OUTPUT is
		// numeric, so only the output has to be proven mappable.
		if direction == toNative {
			return value, true
		}
		// A DOWNGRADE does drop: the 685 wire carries a network ID here, so a
		// name with no 685 counterpart cannot be encoded at all.
		_, ok := items.TargetRuntimeID(descriptor.Name)
		return value, ok
	default:
		return protocol.ItemDescriptorCount{}, false
	}
}

func mapItemStacks(stacks []protocol.ItemStack, items *mapping.ItemMapper, blocks *mapping.BlockMapper, direction mappingDirection) ([]protocol.ItemStack, bool) {
	mapped := make([]protocol.ItemStack, len(stacks))
	for index, stack := range stacks {
		var ok bool
		mapped[index], ok = mapItemStack(stack, items, blocks, direction)
		if !ok {
			return nil, false
		}
	}
	return mapped, true
}
