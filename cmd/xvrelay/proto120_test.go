package main

import (
	"fmt"
	"testing"
)

// mustNotPanic120 fails the test if fn panics, so a broken packet map in a
// historical 1.20 adapter is reported with the protocol id that caused it.
func mustNotPanic120(t *testing.T, label string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s panicked: %v", label, r)
		}
	}()
	fn()
}

// TestResolveProto120 pins relay-side support for the Minecraft 1.20.x
// adapters: each id must resolve to a registry-aware codec whose ID matches
// and whose packet maps can be built in both directions.
func TestResolveProto120(t *testing.T) {
	for _, id := range []int32{589, 594, 618, 622, 630, 649, 662, 671} {
		t.Run(fmt.Sprintf("id=%d", id), func(t *testing.T) {
			p, ok := resolveProto(id)
			if !ok || p == nil {
				t.Fatalf("resolveProto(%d) = (%v, %v), want a non-nil codec", id, p, ok)
			}
			if got := p.ID(); got != id {
				t.Errorf("resolveProto(%d).ID() = %d, want %d", id, got, id)
			}
			mustNotPanic120(t, fmt.Sprintf("protocol %d Packets(false)", id), func() {
				_ = p.Packets(false)
			})
			mustNotPanic120(t, fmt.Sprintf("protocol %d Packets(true)", id), func() {
				_ = p.Packets(true)
			})
			if !adapterHasRegistry(id) {
				t.Errorf("adapterHasRegistry(%d) = false, want true", id)
			}
		})
	}

	if got := protocolForVersion("1.20.81"); got != 671 {
		t.Errorf("protocolForVersion(\"1.20.81\") = %d, want 671", got)
	}
	if got := protocolForVersion("1.20.62"); got != 649 {
		t.Errorf("protocolForVersion(\"1.20.62\") = %d, want 649", got)
	}
}
