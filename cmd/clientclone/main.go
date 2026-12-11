// Command clientclone is a terminal-only, command-driven Bedrock client.
//
// It exists to test a relay (or a BDS directly) without a real game client and
// without a GUI. It is the "custom headless client" counterpart to Cinnabar's
// Go core (core/cmd/bedrock-core + core/proxy/local_bds_live_test.go): that
// project is licensed PolyForm Noncommercial, so no code is copied here —
// clientclone uses this repository's own gophertunnel-2193 codecs and only
// reuses the measured client behavior (see behave.go).
//
// Drive it with one JSON command per line, from -script or stdin:
//
//	{"cmd":"join","addr":"127.0.0.1:19164","proto":1001}
//	{"cmd":"wait","ms":3000}
//	{"cmd":"chat","message":"hello"}
//	{"cmd":"assert","metric":"packet_LevelChunk","op":">","value":0}
//	{"cmd":"dump"}
//	{"cmd":"quit"}
//
// Every command answers with one JSON line. The final JSON report (with -json)
// contains assertions that fail when the session is broken.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"bedrock-cross-version-relay/internal/blocktranslate"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	v1_20_0 "github.com/shawtymarco/go-multiversion/protocols/v1_20_0"
	v1_20_10 "github.com/shawtymarco/go-multiversion/protocols/v1_20_10"
	v1_20_30 "github.com/shawtymarco/go-multiversion/protocols/v1_20_30"
	v1_20_40 "github.com/shawtymarco/go-multiversion/protocols/v1_20_40"
	v1_20_50 "github.com/shawtymarco/go-multiversion/protocols/v1_20_50"
	v1_20_60 "github.com/shawtymarco/go-multiversion/protocols/v1_20_60"
	v1_20_70 "github.com/shawtymarco/go-multiversion/protocols/v1_20_70"
	v1_20_80 "github.com/shawtymarco/go-multiversion/protocols/v1_20_80"
	v1_21_0 "github.com/shawtymarco/go-multiversion/protocols/v1_21_0"
	v1_21_100 "github.com/shawtymarco/go-multiversion/protocols/v1_21_100"
	v1_21_110 "github.com/shawtymarco/go-multiversion/protocols/v1_21_110"
	v1_21_120 "github.com/shawtymarco/go-multiversion/protocols/v1_21_120"
	v1_21_130 "github.com/shawtymarco/go-multiversion/protocols/v1_21_130"
	v1_21_20 "github.com/shawtymarco/go-multiversion/protocols/v1_21_20"
	v1_21_30 "github.com/shawtymarco/go-multiversion/protocols/v1_21_30"
	v1_21_40 "github.com/shawtymarco/go-multiversion/protocols/v1_21_40"
	v1_21_50 "github.com/shawtymarco/go-multiversion/protocols/v1_21_50"
	v1_21_60 "github.com/shawtymarco/go-multiversion/protocols/v1_21_60"
	v1_21_70 "github.com/shawtymarco/go-multiversion/protocols/v1_21_70"
	v1_21_80 "github.com/shawtymarco/go-multiversion/protocols/v1_21_80"
	v1_21_90 "github.com/shawtymarco/go-multiversion/protocols/v1_21_90"
	v1_26_0 "github.com/shawtymarco/go-multiversion/protocols/v1_26_0"
	v1_26_10 "github.com/shawtymarco/go-multiversion/protocols/v1_26_10"
	v1_26_20 "github.com/shawtymarco/go-multiversion/protocols/v1_26_20"
	v1_26_30 "github.com/shawtymarco/go-multiversion/protocols/v1_26_30"
	v1_26_44 "github.com/shawtymarco/go-multiversion/protocols/v1_26_44"
	v1_26_45 "github.com/shawtymarco/go-multiversion/protocols/v1_26_45"
	v1_26_50 "github.com/shawtymarco/go-multiversion/protocols/v1_26_50"
)

type config struct {
	addr         string
	direct       bool
	proto        int32
	gameVersion  string
	name         string
	script       string
	jsonPath     string
	duration     time.Duration
	spawnTimeout time.Duration
	auto         bool
	verbose      bool
	noInput      bool
	noSubchunk   bool
	inputFlags   bool
	// inputMode is the A/B bisect switch for the client input model: "touch"
	// (default) or "mouse". It must agree between login.ClientData and every
	// PlayerAuthInput tick.
	inputMode  string
	noFail     bool
	legacyAuth bool // use the legacy offline JWT chain required by older BDS builds
	itemLog    int  // max item log lines; 0 = none, <0 = unlimited
	// craftStandalone sends ItemStackRequest as its own packet instead of nesting it
	// in PlayerAuthInput. Kept only as a bisect switch: a 1.26.60 client nests, and a
	// 1.21.0 host kills the standalone form (measured 2026-11-26, RefProbe3/RefNest).
	craftStandalone bool
	// liveItemRegistry resolves wire item runtime IDs against the registry the
	// SERVER declared (GameData.Items) instead of the pinned protocol table.
	// Needed for servers that inject custom items, e.g. Geyser's custom blocks.
	// Default off: BDS/relay runs keep the exact-table assertion unchanged.
	liveItemRegistry bool
	// consoleBridge is the absolute path to a BDS stdin-console sender script.
	// When set, script lines `{"cmd":"console",...}`
	// can stage items/blocks/entities with console permission while the client
	// session is live — player-origin privileged commands are denied to an
	// offline identity on BDS 1.26.60.
	consoleBridge string
	// noAck suppresses InputFlagClientAckServerData. A real client acks server
	// data on essentially every tick; this harness did not, and that omission
	// made every crafting measurement before 2026-11-26 unsound — see the note on
	// inputPacket. Kept as a bisect switch so the old behaviour can be reproduced.
	noAck bool
	// formAuto controls the default reaction to ModalFormRequest. Keep it on
	// for connectivity probes; turn it off with -auto-form=false to drive the
	// form by script `form` commands (needed for paged-list/UI verification).
	formAuto bool
}

// validInputMode is the single source of truth for the -input-mode A/B switch.
func validInputMode(mode string) bool {
	switch mode {
	case "touch", "mouse":
		return true
	}
	return false
}

func codecFor(id int32) (minecraft.Protocol, error) {
	// Keep wire item IDs unchanged for the independent client census.
	switch id {
	case 589:
		return v1_20_0.New(), nil
	case 594:
		return v1_20_10.New(), nil
	case 618:
		return v1_20_30.New(), nil
	case 622:
		return v1_20_40.New(), nil
	case 630:
		return v1_20_50.New(), nil
	case 649:
		return v1_20_60.New(), nil
	case 662:
		return v1_20_70.New(), nil
	case 671:
		return v1_20_80.New(), nil
	case 685:
		return v1_21_0.New(), nil
	case 712:
		return v1_21_20.New(), nil
	case 729:
		return v1_21_30.New(), nil
	case 776:
		return v1_21_60.New(), nil
	case 748:
		return v1_21_40.New(), nil
	case 766:
		return v1_21_50.New(), nil
	case 786:
		return v1_21_70.New(), nil
	case 800:
		return v1_21_80.New(), nil
	case 818:
		return v1_21_90.New(), nil
	case 859:
		return v1_21_120.New(), nil
	case 827:
		return v1_21_100.New(), nil
	case 844:
		return v1_21_110.New(), nil
	case 898:
		return v1_21_130.New(), nil
	case 924:
		return v1_26_0.New(), nil
	case 944:
		return v1_26_10.New(), nil
	case 975:
		return v1_26_20.New(), nil
	case 1001:
		return v1_26_30.New(), nil
	case 2168:
		return v1_26_44.New(), nil
	case 2169:
		return v1_26_45.New(), nil
	case 2193:
		return v1_26_50.New(), nil
	case 2225:
		return minecraft.DefaultProtocol, nil
	default:
		return nil, fmt.Errorf("invalid -proto %d (valid: 589|594|618|622|630|649|662|671|685|712|729|776|748|766|786|800|818|827|844|859|898|924|944|975|1001|2168|2169|2193|2225)", id)
	}
}

// legacyBDSItemTable reports whether this protocol's BDS build declares an
// item table that legitimately differs from the pinned snapshot. Measured live
// on 2026-11-18: 1.21.0.03/1.21.20.03 omit minecraft:debug_stick and
// minecraft:bundle, and 1.21.31/1.21.60.10 omit one of them; the surviving
// items are renumbered by BDS after the omission. The live table is
// authoritative for the client, so exact count/ID equality with the pinned
// snapshot is the wrong assertion for these hosts. Every live name is still a
// known protocol item (verified by diff against blocktranslate.Items).
func legacyBDSItemTable(proto int32) bool {
	switch proto {
	case 685, 712, 729, 776, 818:
		return true
	}
	return false
}

// liveItemsAreKnownProtocolItems checks that every name in the server-declared
// table exists in the pinned protocol catalog. BDS may omit developer items and
// renumber the rest; it must not introduce names this protocol cannot decode.
func liveItemsAreKnownProtocolItems(live, pinned []protocol.ItemEntry) bool {
	known := make(map[string]struct{}, len(pinned))
	for _, e := range pinned {
		known[e.Name] = struct{}{}
	}
	for _, e := range live {
		if _, ok := known[e.Name]; !ok {
			return false
		}
	}
	return true
}

func sameItemIDs(a, b []protocol.ItemEntry) bool {
	if len(a) != len(b) {
		return false
	}
	ids := make(map[string]int16, len(b))
	for _, e := range b {
		ids[e.Name] = e.RuntimeID
	}
	for _, e := range a {
		if id, ok := ids[e.Name]; !ok || id != e.RuntimeID {
			return false
		}
	}
	return true
}

// pinnedItemsPresent is sameItemIDs without the length equality. A server may
// declare extra custom items (Geyser's custom blocks do exactly that); what
// must never happen is a pinned protocol item missing or remapped to a
// different runtime ID. Duplicated names with conflicting IDs are rejected too.
func pinnedItemsPresent(live, pinned []protocol.ItemEntry) bool {
	ids := make(map[string]int16, len(live))
	for _, e := range live {
		if old, seen := ids[e.Name]; seen && old != e.RuntimeID {
			return false
		}
		ids[e.Name] = e.RuntimeID
	}
	for _, e := range pinned {
		if id, ok := ids[e.Name]; !ok || id != e.RuntimeID {
			return false
		}
	}
	return true
}

type assertion struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type report struct {
	Tool              string            `json:"tool"`
	Timestamp         string            `json:"timestamp"`
	Proto             int32             `json:"proto"`
	Addr              string            `json:"addr"`
	Direct            bool              `json:"direct"`
	Name              string            `json:"name"`
	Spawned           bool              `json:"spawned"`
	SpawnMS           int64             `json:"spawn_ms"`
	AliveMS           int64             `json:"alive_ms"`
	GameDataItems     int               `json:"game_data_items"`
	ItemRegistryMatch bool              `json:"item_registry_match"`
	Packets           map[string]uint64 `json:"packets"`
	PacketsTotal      uint64            `json:"packets_total"`
	UnknownPackets    uint64            `json:"unknown_packets"`
	Sent              map[string]uint64 `json:"sent"`
	SentTotal         uint64            `json:"sent_total"`
	SendErrors        uint64            `json:"send_errors"`
	DecodeErrors      uint64            `json:"decode_errors"`
	BadPackets        uint64            `json:"bad_packets"`
	LastBadPacketID   uint32            `json:"last_bad_packet_id"`
	LastBadLen        int               `json:"last_bad_len"`
	LastBadError      string            `json:"last_bad_error,omitempty"`
	LatencyEcho       uint64            `json:"latency_echo"`
	Forms             uint64            `json:"forms"`
	ChunkRequests     uint64            `json:"chunk_requests"`
	AuthInput         uint64            `json:"auth_input"`
	Commands          int               `json:"commands"`
	CommandFailures   int               `json:"command_failures"`
	ScriptAsserts     int               `json:"script_asserts"`
	AssertFailures    int               `json:"assert_failures"`
	ItemsDecoded      uint64            `json:"items_decoded"`
	ItemsVisible      uint64            `json:"items_visible"`
	ItemsLost         uint64            `json:"items_lost"`
	ItemsUnknown      uint64            `json:"items_unknown"`
	ItemsEmptySlots   uint64            `json:"items_empty_slots"`
	ItemsTableSize    int               `json:"items_table_size"`
	ItemsByPacket     map[string]uint64 `json:"items_by_packet,omitempty"`
	ItemsSamples      []string          `json:"items_visible_samples,omitempty"`
	ItemsLostFamilies []string          `json:"items_lost_families,omitempty"`
	QuitReason        string            `json:"quit_reason"`
	Assertions        []assertion       `json:"assertions"`
	DisconnectReason  string            `json:"disconnect_reason"`
	Error             string            `json:"error,omitempty"`
	OK                bool              `json:"ok"`
}

func buildReport(s *session, cmdCount, cmdFailures, assertCount, assertFailures int, quitReason string) report {
	snap := s.snapshot()
	num := func(key string) uint64 {
		switch v := snap[key].(type) {
		case uint64:
			return v
		case int64:
			return uint64(v)
		case uint32:
			return uint64(v)
		case int:
			return uint64(v)
		case float64:
			return uint64(v)
		}
		return 0
	}
	r := report{
		Tool:             "clientclone",
		Timestamp:        time.Now().UTC().Format(time.RFC3339Nano),
		Proto:            s.proto,
		Addr:             s.addr,
		Direct:           s.direct,
		Name:             s.name,
		Spawned:          s.spawned,
		SpawnMS:          s.spawnMS,
		AliveMS:          int64(num("alive_ms")),
		GameDataItems:    len(s.gd.Items),
		Packets:          make(map[string]uint64),
		PacketsTotal:     num("packets_total"),
		UnknownPackets:   num("unknown_packets"),
		Sent:             make(map[string]uint64),
		SentTotal:        num("sent_total"),
		SendErrors:       num("send_errors"),
		DecodeErrors:     num("decode_errors"),
		BadPackets:       num("bad_packets"),
		LastBadPacketID:  uint32(num("last_bad_packet_id")),
		LastBadLen:       int(num("last_bad_len")),
		LatencyEcho:      num("latency_echo"),
		Forms:            num("forms"),
		ChunkRequests:    num("chunk_requests"),
		AuthInput:        num("auth_input"),
		Commands:         cmdCount,
		CommandFailures:  cmdFailures,
		ScriptAsserts:    assertCount,
		AssertFailures:   assertFailures,
		QuitReason:       quitReason,
		DisconnectReason: s.disconnectReason,
		Error:            s.errorText,
	}
	if v, ok := snap["last_bad_error"].(string); ok {
		r.LastBadError = v
	}
	s.mu.Lock()
	for k, v := range s.packets {
		r.Packets[k] = v
	}
	for k, v := range s.sent {
		r.Sent[k] = v
	}
	s.mu.Unlock()

	// Live wire item census: these are IDs a real headless client actually
	// decoded, resolved against its own protocol table.
	items := s.itemSummary()
	r.ItemsDecoded, _ = items["items_decoded"].(uint64)
	r.ItemsVisible, _ = items["items_visible"].(uint64)
	r.ItemsLost, _ = items["items_lost"].(uint64)
	r.ItemsUnknown, _ = items["items_unknown"].(uint64)
	r.ItemsEmptySlots, _ = items["items_empty_slots"].(uint64)
	r.ItemsTableSize, _ = items["items_table_size"].(int)
	if v, ok := items["items_by_packet"].(map[string]uint64); ok {
		r.ItemsByPacket = v
	}
	if v, ok := items["items_visible_samples"].([]string); ok {
		r.ItemsSamples = v
	}
	if v, ok := items["items_lost_families"].([]string); ok {
		r.ItemsLostFamilies = v
	}

	add := func(name string, ok bool, detail string) {
		r.Assertions = append(r.Assertions, assertion{Name: name, OK: ok, Detail: detail})
	}

	if !s.joined {
		add("session_started", false, "no join command succeeded; nothing was tested")
		r.OK = false
		return r
	}

	add("spawn", s.spawned, fmt.Sprintf("DoSpawn completed in %d ms", s.spawnMS))

	want, wantErr := blocktranslate.Items(s.proto)
	switch {
	case wantErr != nil:
		add("item_registry", false, fmt.Sprintf("blocktranslate.Items(%d): %v", s.proto, wantErr))
	case len(s.gd.Items) == 0:
		add("item_registry", false, "GameData().Items is empty")
	default:
		match := sameItemIDs(s.gd.Items, want)
		detail := fmt.Sprintf("%d GameData entries vs %d pinned %d entries", len(s.gd.Items), len(want), s.proto)
		if s.cfg.liveItemRegistry {
			// Geyser declares its own custom items on top of the protocol table.
			// Require the whole pinned table to be present with identical IDs;
			// the extras are legitimate server-side additions, not lost items.
			match = pinnedItemsPresent(s.gd.Items, want)
			detail += fmt.Sprintf(" (live-registry mode, %d server custom extras)", len(s.gd.Items)-len(want))
		} else if !match && legacyBDSItemTable(s.proto) {
			// Old BDS builds embed the real item table in StartGame but omit a
			// few developer items and renumber the remainder. versioncodec.Client
			// recovers that table; accept it when every name is a known protocol
			// item rather than demanding equality with a different BDS build.
			if liveItemsAreKnownProtocolItems(s.gd.Items, want) {
				match = true
				detail += " (legacy BDS table: names subset of pinned, BDS renumbered IDs)"
			}
		}
		r.ItemRegistryMatch = match
		add("item_registry", match, detail)
	}

	chunks := num("packet_LevelChunk")
	add("level_chunk", chunks > 0, fmt.Sprintf("LevelChunk=%d (must be > 0)", chunks))
	add("decode_errors", num("decode_errors") == 0,
		fmt.Sprintf("gophertunnel read/decode errors=%d", num("decode_errors")))
	add("send_errors", num("send_errors") == 0,
		fmt.Sprintf("WritePacket errors=%d", num("send_errors")))
	if !s.cfg.noInput {
		add("auth_input", num("auth_input") > 0,
			fmt.Sprintf("PlayerAuthInput sent=%d (must be > 0)", num("auth_input")))
	}
	if s.cfg.duration > 0 {
		early := quitReason == "connection died" || strings.Contains(s.disconnectReason, "host_disconnect") ||
			strings.Contains(s.disconnectReason, "read_error")
		add("no_early_disconnect", !early,
			fmt.Sprintf("quit=%s reason=%s alive_ms=%d duration_ms=%d", quitReason, s.disconnectReason, r.AliveMS, s.cfg.duration.Milliseconds()))
	}
	if num("chunk_requests") > 0 {
		replies := num("packet_SubChunk")
		add("subchunk_replies", replies > 0,
			fmt.Sprintf("sent %d SubChunkRequest, received %d SubChunk", num("chunk_requests"), replies))
	}
	add("command_failures", cmdFailures == 0, fmt.Sprintf("%d of %d CommandRequest(s) failed", cmdFailures, cmdCount))
	if assertCount > 0 {
		add("script_asserts", assertFailures == 0, fmt.Sprintf("%d of %d script assertions failed", assertFailures, assertCount))
	}
	add("items_decoded", r.ItemsDecoded > 0,
		fmt.Sprintf("%d item stacks decoded from the live wire", r.ItemsDecoded))
	add("items_visible", r.ItemsVisible > 0,
		fmt.Sprintf("%d decoded stacks resolved to a named item in the %d-entry table", r.ItemsVisible, r.ItemsTableSize))
	add("items_no_air_loss", r.ItemsLost == 0,
		fmt.Sprintf("%d creative/recipe entries arrived as AIR", r.ItemsLost))
	add("items_no_unknown_id", r.ItemsUnknown == 0,
		fmt.Sprintf("%d stacks carried an ID absent from the client's item table", r.ItemsUnknown))

	r.OK = r.Error == ""
	for _, a := range r.Assertions {
		if !a.OK {
			r.OK = false
		}
	}
	return r
}

func printReport(r report) {
	fmt.Printf("clientclone: proto=%d addr=%s direct=%t spawned=%t spawn_ms=%d alive_ms=%d\n",
		r.Proto, r.Addr, r.Direct, r.Spawned, r.SpawnMS, r.AliveMS)
	fmt.Printf("  packets=%d (LevelChunk=%d SubChunk=%d) items=%d registry_match=%t\n",
		r.PacketsTotal, r.Packets["LevelChunk"], r.Packets["SubChunk"], r.GameDataItems, r.ItemRegistryMatch)
	fmt.Printf("  sent=%d (PlayerAuthInput=%d SubChunkRequest=%d) echo=%d forms=%d errors: send=%d decode=%d\n",
		r.SentTotal, r.Sent["PlayerAuthInput"], r.Sent["SubChunkRequest"], r.LatencyEcho, r.Forms, r.SendErrors, r.DecodeErrors)
	fmt.Printf("  items: decoded=%d visible=%d lost=%d unknown=%d empty_slots=%d table=%d by_packet=%v\n",
		r.ItemsDecoded, r.ItemsVisible, r.ItemsLost, r.ItemsUnknown, r.ItemsEmptySlots, r.ItemsTableSize, r.ItemsByPacket)
	if len(r.ItemsSamples) > 0 {
		fmt.Printf("  items_visible_samples=%v\n", r.ItemsSamples)
	}
	if len(r.ItemsLostFamilies) > 0 {
		fmt.Printf("  items_lost_families=%v\n", r.ItemsLostFamilies)
	}
	if r.BadPackets > 0 {
		fmt.Printf("  DECODE: bad=%d last_id=%d payload_len=%d err=%q\n",
			r.BadPackets, r.LastBadPacketID, r.LastBadLen, r.LastBadError)
	}
	for _, a := range r.Assertions {
		status := "OK  "
		if !a.OK {
			status = "FAIL"
		}
		fmt.Printf("  [%s] %-22s %s\n", status, a.Name, a.Detail)
	}
	fmt.Printf("  quit=%s disconnect=%s ok=%t\n", r.QuitReason, r.DisconnectReason, r.OK)
}

func run() int {
	var (
		addr          = flag.String("addr", "", "RakNet endpoint: relay listener, or BDS address when -direct is set")
		direct        = flag.Bool("direct", false, "treat -addr as a direct BDS (transport=raknet), not a relay listener")
		proto         = flag.Int("proto", 2193, "client protocol (589|594|618|622|630|649|662|671|685|712|729|776|748|766|786|800|818|827|844|859|898|924|944|975|1001|2168|2169|2193|2225)")
		gameVersion   = flag.String("game-version", "", "exact ClientData.GameVersion (default: selected codec version)")
		name          = flag.String("name", "ClientClone", "display name (<= 16 chars, no leading digit)")
		script        = flag.String("script", "", "file containing one JSON command per line (default: stdin)")
		jsonPath      = flag.String("json", "", "write the final JSON report to this path")
		duration      = flag.Duration("duration", 0, "auto quit after this long (0 = wait for quit/EOF)")
		spawnTimeout  = flag.Duration("spawn-timeout", 20*time.Second, "timeout for dial + DoSpawn")
		auto          = flag.Bool("auto", false, "join immediately at startup using -addr/-direct")
		verbose       = flag.Bool("v", false, "verbose command/packet logging to stderr")
		noInput       = flag.Bool("no-input", false, "disable the 20 Hz PlayerAuthInput loop (bisect)")
		noSubchunk    = flag.Bool("no-subchunk", false, "disable SubChunkRequest (bisect)")
		inputFlags    = flag.Bool("input-flags", false, "set jump/sneak/sprint flags in PlayerAuthInput (bisect)")
		inputMode     = flag.String("input-mode", "touch", "client input model: touch|mouse (bisect; also sets the login device flags)")
		noFail        = flag.Bool("nofail", false, "always exit 0 even when assertions fail (bisect)")
		legacyAuth    = flag.Bool("legacy-auth", false, "use the legacy offline JWT chain required by older BDS builds (1.21.x / early 1.26.x)")
		itemLog       = flag.Int("item-log", 24, "max ITEM_VISIBLE/ITEM_LOST/ITEM_UNKNOWN_ID log lines (0 = off, <0 = all)")
		liveItems     = flag.Bool("live-item-registry", false, "resolve item IDs against the server's declared GameData (for Geyser/custom-item servers); item_registry then requires the pinned table to be a subset")
		consoleBridge = flag.String("console-bridge", "", "absolute path to a BDS stdin-console sender script (e.g. /path/to/send.ps1); enables script `console` commands")
		standalone    = flag.Bool("craft-standalone", false, "send ItemStackRequest as its own packet instead of nesting it in PlayerAuthInput (bisect; a 1.21.0 host kills the standalone form)")
		noAck         = flag.Bool("no-ack", false, "do NOT set InputFlagClientAckServerData in PlayerAuthInput (bisect; this reproduces the pre-2026-11-26 behaviour, where every craft measurement was confounded)")
	formAuto      = flag.Bool("auto-form", true, "automatically answer every ModalFormRequest with null (set false to drive forms with script 'form' commands)")
	)
	flag.Parse()
	if !validInputMode(*inputMode) {
		fmt.Fprintf(os.Stderr, "clientclone: -input-mode must be touch or mouse, got %q\n", *inputMode)
		return 1
	}

	cfg := config{
		addr:             *addr,
		direct:           *direct,
		proto:            int32(*proto),
		gameVersion:      *gameVersion,
		name:             *name,
		script:           *script,
		jsonPath:         *jsonPath,
		duration:         *duration,
		spawnTimeout:     *spawnTimeout,
		auto:             *auto,
		verbose:          *verbose,
		noInput:          *noInput,
		noSubchunk:       *noSubchunk,
		inputFlags:       *inputFlags,
		inputMode:        *inputMode,
		noFail:           *noFail,
		legacyAuth:       *legacyAuth,
		itemLog:          *itemLog,
		liveItemRegistry: *liveItems,
		consoleBridge:    *consoleBridge,
		craftStandalone:  *standalone,
		noAck:            *noAck,
		formAuto:         *formAuto,
	}
	if cfg.spawnTimeout <= 0 || cfg.duration < 0 {
		fmt.Fprintln(os.Stderr, "clientclone: -spawn-timeout must be > 0 and -duration >= 0")
		return 1
	}
	if _, err := codecFor(cfg.proto); err != nil {
		fmt.Fprintln(os.Stderr, "clientclone:", err)
		return 1
	}
	if cfg.auto && cfg.addr == "" {
		fmt.Fprintln(os.Stderr, "clientclone: -auto needs -addr")
		return 1
	}

	s := newSession(cfg)
	emit := func(res result) {
		b, _ := json.Marshal(res)
		fmt.Println(string(b))
		if cfg.verbose {
			fmt.Fprintf(os.Stderr, "[clientclone] %s ok=%t %s%s\n", res.Cmd, res.OK, res.Detail, res.Error)
		}
	}

	// Only protocol `command` results count as commands; `assert` results are
	// tracked separately. Counting every script line (wait/chat/playeraction/...)
	// used to report bogus "N of M commands failed" when a script ended early.
	cmdCount, cmdFailures, assertCount, assertFailures := 0, 0, 0, 0
	tally := func(res result) {
		switch strings.ToLower(strings.TrimSpace(res.Cmd)) {
		case "command":
			cmdCount++
			if !res.OK {
				cmdFailures++
			}
		case "assert":
			assertCount++
			if !res.OK {
				assertFailures++
			}
		}
	}

	if cfg.auto {
		res := s.exec(command{Cmd: "join"})
		emit(res)
		tally(res)
	}

	var in io.Reader = os.Stdin
	if cfg.script != "" {
		f, err := os.Open(cfg.script)
		if err != nil {
			fmt.Fprintln(os.Stderr, "clientclone: open -script:", err)
			s.stop()
			return 1
		}
		defer f.Close()
		in = f
	}

	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			lines <- strings.TrimSpace(sc.Text())
		}
		if err := sc.Err(); err != nil {
			fmt.Fprintln(os.Stderr, "clientclone: read commands:", err)
		}
	}()

	var deadline <-chan time.Time
	if cfg.duration > 0 {
		t := time.NewTimer(cfg.duration)
		defer t.Stop()
		deadline = t.C
	}

	quitReason := "eof"
loop:
	for {
		select {
		case line, open := <-lines:
			if !open {
				break loop
			}
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
				continue
			}
			var c command
			if err := json.Unmarshal([]byte(line), &c); err != nil {
				res := errResult("?", fmt.Errorf("bad command line %q: %w", line, err))
				emit(res)
				tally(res)
				continue
			}
			res := s.exec(c)
			emit(res)
			tally(res)
			if res.Quit {
				quitReason = "quit command"
				break loop
			}
		case <-deadline:
			quitReason = "duration elapsed"
			break loop
		case <-s.dead:
			quitReason = "connection died"
			break loop
		case <-s.ctx.Done():
			quitReason = "stopped"
			break loop
		}
	}

	s.stop()
	r := buildReport(s, cmdCount, cmdFailures, assertCount, assertFailures, quitReason)
	if cfg.jsonPath != "" {
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "clientclone: marshal report:", err)
			return 1
		}
		if err := os.WriteFile(cfg.jsonPath, append(data, '\n'), 0644); err != nil {
			fmt.Fprintln(os.Stderr, "clientclone: write report:", err)
			return 1
		}
		fmt.Printf("clientclone: report written to %s\n", cfg.jsonPath)
	}
	printReport(r)
	if !r.OK && !cfg.noFail {
		return 1
	}
	return 0
}

func main() { os.Exit(run()) }
