package v1_21_0

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func marshalUpdateAttributes685(io *wireIO, raw packet.Packet) {
	pk := raw.(*packet.UpdateAttributes)
	io.ActorRuntimeID(&pk.EntityRuntimeID)
	protocol.FuncIOSlice(io.directional(), &pk.Attributes, func(raw protocol.IO, attribute *protocol.Attribute) {
		legacy := asWireIO(raw)
		legacy.Float32(&attribute.Min)
		legacy.Float32(&attribute.Max)
		legacy.Float32(&attribute.Value)
		legacy.Float32(&attribute.Default)
		legacy.String(&attribute.Name)
		protocol.Slice(legacy.directional(), &attribute.Modifiers)
		if legacy.reading {
			// ★ The 685 wire carries Min/Max/Value/Default only — it has NO DefaultMin/DefaultMax.
			// Leaving the pair at Go's zero value hands the modern client an attribute whose
			// default range is [0, 0] while Value is e.g. 0.1 (minecraft:movement), i.e. an
			// out-of-range attribute, which the client resolves to 0.
			//
			// Measured 2026-11-25 (1.21.0 host → 1.26.60 client, 1863 audited ticks):
			//   • grounded ticks holding W: 77 froze in place, 67 moved — and every one of those
			//     67 was momentum within 8 ticks of a jump (36 of them exactly 1 tick away);
			//   • airborne ticks holding W: 484/484 moved, accelerating (-0.096 → -0.145/tick);
			//   • Delta on a frozen tick was (0, -0.078, 0): gravity, with NO horizontal term.
			// That is precisely movementSpeed = 0, because ground acceleration scales with the
			// attribute while air acceleration is the fixed 0.02 constant. The user-visible
			// symptom is "walking does nothing, walking + jumping does".
			//
			// Every older adapter in this tree already synthesises the pair (v1_16_100,
			// v1_18_0 and v1_18_10 all do `DefaultMin = Min; DefaultMax = Max`); v1_21_0 simply
			// never received the same treatment.
			attribute.DefaultMin = attribute.Min
			attribute.DefaultMax = attribute.Max
		}
	})
	io.Varuint64(&pk.Tick)
}

func marshalEmote685(io *wireIO, raw packet.Packet) {
	pk := raw.(*packet.Emote)
	io.ActorRuntimeID(&pk.EntityRuntimeID)
	io.String(&pk.EmoteID)
	io.String(&pk.XUID)
	io.String(&pk.PlatformID)
	io.Uint8(&pk.Flags)
}

func marshalEntityLink685(raw protocol.IO, link *protocol.EntityLink) {
	io := asWireIO(raw)
	io.ActorUniqueID(&link.RiddenEntityUniqueID)
	io.ActorUniqueID(&link.RiderEntityUniqueID)
	io.Uint8(&link.Type)
	io.Bool(&link.Immediate)
	io.Bool(&link.RiderInitiated)
}

func marshalSetActorLink685(io *wireIO, raw packet.Packet) {
	marshalEntityLink685(io, &raw.(*packet.SetActorLink).EntityLink)
}

func marshalDisconnect685(io *wireIO, raw packet.Packet) {
	pk := raw.(*packet.Disconnect)
	io.Varint32(&pk.Reason)
	io.Bool(&pk.HideDisconnectionScreen)
	if !pk.HideDisconnectionScreen {
		io.String(&pk.Message)
	}
}

func marshalChangeDimension685(io *wireIO, raw packet.Packet) {
	pk := raw.(*packet.ChangeDimension)
	io.Varint32(&pk.Dimension)
	io.Vec3(&pk.Position)
	io.Bool(&pk.Respawn)
}

func marshalSetTitle685(io *wireIO, raw packet.Packet) {
	pk := raw.(*packet.SetTitle)
	io.Varint32(&pk.ActionType)
	io.String(&pk.Text)
	io.Varint32(&pk.FadeInDuration)
	io.Varint32(&pk.RemainDuration)
	io.Varint32(&pk.FadeOutDuration)
	io.String(&pk.XUID)
	io.String(&pk.PlatformOnlineID)
}

func marshalStopSound685(io *wireIO, raw packet.Packet) {
	pk := raw.(*packet.StopSound)
	io.String(&pk.SoundName)
	io.Bool(&pk.StopAll)
}
