package itemcal

import (
	"fmt"
	"testing"
)

// TestFitRecoversInsertionOffsets is the shape of the real 1.21.0 case: the baked
// table has two entries the host does not, so every host ID at or above the first
// insertion is one lower than the table, and two lower above the second.
func TestFitRecoversInsertionOffsets(t *testing.T) {
	const (
		firstInsert  = 610
		secondInsert = 652
		count        = 800
	)
	table := make(map[string]int32, count)
	for id := int32(0); id < count; id++ {
		table[fmt.Sprintf("minecraft:item_%d", id)] = id
	}

	// The host's numbering: skip two table IDs, as if the host never had them.
	hostOf := func(tableID int32) int32 {
		host := tableID
		if tableID >= firstInsert {
			host--
		}
		if tableID >= secondInsert {
			host--
		}
		return host
	}
	var samples []Sample
	for id := int32(0); id < count; id++ {
		if id == firstInsert-1 || id == secondInsert-1 {
			continue // the two entries the host does not have
		}
		samples = append(samples, Sample{
			Name:   fmt.Sprintf("minecraft:item_%d", id),
			HostID: hostOf(id),
		})
	}
	// One mislabelled recipe: its identifier names a different item entirely.
	samples = append(samples, Sample{Name: "minecraft:item_300", HostID: 700})

	calibration, report := Fit(samples, table)
	if report.Ratio() < 0.99 {
		t.Fatalf("fit explains only %.1f%% of samples (%+v)", report.Ratio()*100, report)
	}
	if report.Rejected != 1 {
		t.Fatalf("expected the mislabelled sample to be rejected, got %d rejected", report.Rejected)
	}

	steps := calibration.Steps()
	if len(steps) != 3 {
		t.Fatalf("expected 3 regions, got %d: %+v", len(steps), steps)
	}
	want := []Step{{From: -32768, Delta: 0}, {From: firstInsert - 1, Delta: -1}, {From: secondInsert - 2, Delta: -2}}
	for i, step := range steps {
		if step != want[i] {
			t.Fatalf("region %d = %+v, want %+v (all: %+v)", i, step, want[i], steps)
		}
	}

	// Shifting the table into the host's numbering must be exact.
	shifted := calibration.Shifted(table)
	for name, tableID := range table {
		if tableID == firstInsert-1 || tableID == secondInsert-1 {
			continue
		}
		if got, expect := shifted[name], hostOf(tableID); got != expect {
			t.Fatalf("Shifted[%s] = %d, want %d", name, got, expect)
		}
	}

	// And translating a host ID back must recover the name the host meant.
	byID := make(map[int32]string, len(shifted))
	for name, id := range shifted {
		byID[id] = name
	}
	for _, sample := range samples[:len(samples)-1] {
		if byID[sample.HostID] != sample.Name {
			t.Fatalf("host ID %d resolved to %q, want %q", sample.HostID, byID[sample.HostID], sample.Name)
		}
	}
}

// TestFitWithoutDriftIsANoOp guards the common case: a table that already matches
// the host must not be perturbed by the calibration.
func TestFitWithoutDriftIsANoOp(t *testing.T) {
	table := map[string]int32{"minecraft:torch": 50, "minecraft:stick": 327}
	samples := []Sample{{Name: "minecraft:torch", HostID: 50}, {Name: "minecraft:stick", HostID: 327}}
	calibration, report := Fit(samples, table)
	if report.Ratio() != 1 {
		t.Fatalf("report = %+v, want a perfect fit", report)
	}
	if delta := calibration.Delta(50); delta != 0 {
		t.Fatalf("Delta(50) = %d, want 0", delta)
	}
	shifted := calibration.Shifted(table)
	if shifted["minecraft:torch"] != 50 || shifted["minecraft:stick"] != 327 {
		t.Fatalf("Shifted = %v, want the input unchanged", shifted)
	}
}

// TestNormaliseRecipeName covers the identifier forms Bedrock actually ships.
func TestNormaliseRecipeName(t *testing.T) {
	cases := map[string]string{
		"minecraft:chain":                "chain",
		"minecraft:Torch_recipeId":       "Torch",
		"minecraft:soul_campfire_from_x": "soul_campfire",
		"minecraft:netherite_ingot":      "netherite_ingot",
		"StoneSlab4_stoneBrick_recipeId": "StoneSlab4_stoneBrick",
	}
	for in, want := range cases {
		if got := NormaliseRecipeName(in); got != want {
			t.Fatalf("NormaliseRecipeName(%q) = %q, want %q", in, got, want)
		}
	}
}
