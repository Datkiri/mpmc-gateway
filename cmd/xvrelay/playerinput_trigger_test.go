package main

import (
	"reflect"
	"testing"
	"unsafe"

	"bedrock-cross-version-relay/internal/blocktranslate"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// innerPacket unwraps the unexported translatedPacket wire wrapper the 671
// codec returns from ConvertFromLatest so the test can inspect the mapped
// transaction. It returns pk unchanged for unwrapped packets.
func innerPacket(t *testing.T, pk packet.Packet) packet.Packet {
	t.Helper()
	value := reflect.ValueOf(pk)
	if value.Kind() == reflect.Ptr {
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return pk
	}
	field := value.FieldByName("inner")
	if !field.IsValid() || !field.CanAddr() {
		return pk
	}
	inner := reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Interface()
	if unwrapped, ok := inner.(packet.Packet); ok {
		return unwrapped
	}
	return pk
}

// TestUseItemUpgradeInjectsPlayerInput pins the 671->2225 relay fix. The
// 1.20.80 wire has no TriggerType/ClientPrediction fields, so an upgraded
// UseItemTransactionData would otherwise carry 0 (Unknown/Failure). BDS
// 1.26.60 (2225) treats that as an untrusted client prediction and never opens
// the container. ConvertToLatest is the client->host read path, so it must
// claim a player-input trigger; the downgrade must not force those fields.
func TestUseItemUpgradeInjectsPlayerInput(t *testing.T) {
	codec, err := registryAwareCodec(671)
	if err != nil {
		t.Fatalf("registryAwareCodec(671): %v", err)
	}
	registry, err := blocktranslate.New(671, 671, false, nil)
	if err != nil {
		t.Fatalf("blocktranslate.New(671): %v", err)
	}
	blockID, ok := registry.SourceID("minecraft:stone", nil)
	if !ok || blockID == 0 {
		t.Fatalf("minecraft:stone missing from the 671 registry (id=%d ok=%v)", blockID, ok)
	}

	// Client->host upgrade: the 671 click must become a player-input trigger.
	src := &protocol.UseItemTransactionData{
		ActionType:     protocol.UseItemActionClickBlock,
		BlockRuntimeID: blockID,
	}
	out := codec.ConvertToLatest(&packet.InventoryTransaction{TransactionData: src}, nil)
	if len(out) != 1 {
		t.Fatalf("ConvertToLatest returned %d packets, want 1", len(out))
	}
	upgraded, ok := out[0].(*packet.InventoryTransaction)
	if !ok {
		t.Fatalf("upgraded packet = %T, want *packet.InventoryTransaction", out[0])
	}
	use, ok := upgraded.TransactionData.(*protocol.UseItemTransactionData)
	if !ok {
		t.Fatalf("upgraded transaction data = %T, want *protocol.UseItemTransactionData", upgraded.TransactionData)
	}
	if use.TriggerType != protocol.TriggerTypePlayerInput {
		t.Fatalf("TriggerType=%d, want TriggerTypePlayerInput(%d)", use.TriggerType, protocol.TriggerTypePlayerInput)
	}
	if use.ClientPrediction != protocol.ClientPredictionSuccess {
		t.Fatalf("ClientPrediction=%d, want ClientPredictionSuccess(%d)", use.ClientPrediction, protocol.ClientPredictionSuccess)
	}
	if src.TriggerType != protocol.TriggerTypeUnknown || src.ClientPrediction != protocol.ClientPredictionFailure {
		t.Fatalf("source mutated: trigger=%d prediction=%d", src.TriggerType, src.ClientPrediction)
	}

	// Host->client downgrade: the 671 wire carries neither field, so the
	// conversion must leave the values untouched.
	down := &protocol.UseItemTransactionData{
		ActionType:       protocol.UseItemActionClickAir,
		TriggerType:      protocol.TriggerTypeUnknown,
		ClientPrediction: protocol.ClientPredictionFailure,
	}
	back := codec.ConvertFromLatest(&packet.InventoryTransaction{TransactionData: down}, nil)
	if len(back) != 1 {
		t.Fatalf("ConvertFromLatest returned %d packets, want 1", len(back))
	}
	downgraded, ok := innerPacket(t, back[0]).(*packet.InventoryTransaction)
	if !ok {
		t.Fatalf("downgraded packet = %T, want *packet.InventoryTransaction", back[0])
	}
	use, ok = downgraded.TransactionData.(*protocol.UseItemTransactionData)
	if !ok {
		t.Fatalf("downgraded transaction data = %T, want *protocol.UseItemTransactionData", downgraded.TransactionData)
	}
	if use.TriggerType != protocol.TriggerTypeUnknown || use.ClientPrediction != protocol.ClientPredictionFailure {
		t.Fatalf("ConvertFromLatest overwrote fields: trigger=%d prediction=%d", use.TriggerType, use.ClientPrediction)
	}
}
