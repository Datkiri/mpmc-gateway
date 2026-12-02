package main

import (
	"testing"

	v685 "github.com/shawtymarco/go-multiversion/data/v685"
)

// The relay replaces the 685 host's discarded furnace recipes with the
// client-side table and forwards smithing recipes verbatim. If the historical
// snapshot ever loses these, furnace / smithing-table interactions silently
// break with no packet-level error. Pin the data is present.
func TestHistoricalRecipeDataPresent(t *testing.T) {
	c, err := v685.Crafting()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Shaped) < 1000 || len(c.Shapeless) < 1000 {
		t.Errorf("crafting recipes too few: shaped=%d shapeless=%d", len(c.Shaped), len(c.Shapeless))
	}
	f, err := v685.Furnaces()
	if err != nil {
		t.Fatal(err)
	}
	if len(f) < 200 {
		t.Errorf("furnace recipes too few: %d", len(f))
	}
	s, err := v685.Smithing()
	if err != nil {
		t.Fatal(err)
	}
	if len(s) < 5 {
		t.Errorf("smithing recipes too few: %d", len(s))
	}
}
