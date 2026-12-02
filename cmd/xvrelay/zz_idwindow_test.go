package main

import (
	"testing"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/shawtymarco/go-multiversion/data/v685"
)

// TestIDWindowDiagnostic prints both item tables over the same ID window so a
// name reported by the client can be attributed to the table that produced it.
func TestIDWindowDiagnostic(t *testing.T) {
	native, err := blocktranslate.NativeItems()
	if err != nil {
		t.Fatalf("native item registry: %v", err)
	}
	historical, err := v685.Items()
	if err != nil {
		t.Fatalf("685 item table: %v", err)
	}

	natByID := map[int32]string{}
	for _, e := range native {
		natByID[int32(e.RuntimeID)] = e.Name
	}
	histByID := map[int32]string{}
	for name, id := range historical {
		histByID[id] = name
	}

	for id := int32(628); id <= 646; id++ {
		t.Logf("id=%-5d 2225=%-42q 685=%q", id, natByID[id], histByID[id])
	}
	t.Logf("counts: 2225=%d 685=%d", len(native), len(historical))
}
