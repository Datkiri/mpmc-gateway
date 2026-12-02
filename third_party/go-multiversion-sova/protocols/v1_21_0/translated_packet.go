package v1_21_0

import (
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/internal/packetconv"
	"github.com/shawtymarco/go-multiversion/protocols/v1_26_45"
)

type packetMarshal func(*wireIO, packet.Packet)

type translatedPacket struct {
	inner   packet.Packet
	marshal packetMarshal
}

func (pk *translatedPacket) ID() uint32 { return pk.inner.ID() }

func (pk *translatedPacket) Marshal(io protocol.IO) {
	pk.marshal(asWireIO(io), pk.inner)
}

func translatedConstructor(constructor func() packet.Packet, marshal packetMarshal) func() packet.Packet {
	return func() packet.Packet {
		return &translatedPacket{inner: constructor(), marshal: marshal}
	}
}

func translated(pk packet.Packet, marshal packetMarshal) packet.Packet {
	return &translatedPacket{inner: pk, marshal: marshal}
}

func downgradePacket(pk packet.Packet, conn *minecraft.Conn) []packet.Packet {
	switch current := pk.(type) {
	case *packet.Unknown:
		// A raw payload has no typed body to translate. Routing it through the
		// ID-keyed marshaller table panics on the type assertion inside the
		// marshaller (e.g. marshalPlayerAuthInput does raw.(*packet.PlayerAuthInput)),
		// which takes the whole relay down. Pass it through verbatim instead:
		// packet.Unknown.Marshal writes Payload unchanged. Measured 2026-11-26.
		_ = current
		return []packet.Packet{pk}
	case *packet.AddActor:
		cloned := *current
		cloned.EntityLinks = nil
		pk = &cloned
	case *packet.PlayerList:
		var additions, removals []protocol.PlayerListEntry
		for _, entry := range current.Entries {
			if entry.ActionType == protocol.PlayerListActionRemove {
				removals = append(removals, entry)
			} else {
				additions = append(additions, entry)
			}
		}
		if len(additions) != 0 && len(removals) != 0 {
			return append(
				downgradePacket(&packet.PlayerList{Entries: additions}, conn),
				downgradePacket(&packet.PlayerList{Entries: removals}, conn)...,
			)
		}
	case *packet.SetScore:
		var modifications, removals []protocol.ScoreboardEntry
		for _, entry := range current.Entries {
			if entry.IdentityType == protocol.ScoreboardIdentityRemove {
				removals = append(removals, entry)
			} else {
				modifications = append(modifications, entry)
			}
		}
		if len(modifications) != 0 && len(removals) != 0 {
			return append(
				downgradePacket(&packet.SetScore{Entries: modifications}, conn),
				downgradePacket(&packet.SetScore{Entries: removals}, conn)...,
			)
		}
	case *packet.ClientboundUpdateSoundData:
		if !packetconv.StopOnlySoundUpdate(current) {
			return nil
		}
	case *packet.StartGame:
		cloned := *current
		version := Version
		if conn != nil && isStableGameVersion(conn.ClientData().GameVersion) {
			version = conn.ClientData().GameVersion
		}
		cloned.GameVersion, cloned.BaseGameVersion = version, version
		pk = &cloned
	}
	marshal, ok := packetMarshals[pk.ID()]
	if !ok {
		return []packet.Packet{v1_26_45.WrapWirePacket(pk)}
	}
	return []packet.Packet{translated(pk, marshal)}
}

func isStableGameVersion(version string) bool {
	switch version {
	case "1.21.0", "1.21.1", "1.21.2", "1.21.3":
		return true
	default:
		return false
	}
}
