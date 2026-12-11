# Plan: Minecraft Bedrock 1.20.x support for xvrelay + clientclone

Status: **proposal (not yet implemented)** — written following the Software
Workshop process: investigate -> synthesize -> plan -> assign -> verify.
Every protocol ID in this document comes from **source on disk**, never guessed.

---

## 1. Investigation findings (evidence)

### 1.1 The 1.20.x codecs already exist on disk

The directory `third_party/go-multiversion-sova/protocols/` already contains
**8 codecs for 1.20.x**, each with the full
`New() / NewWithBlockRegistry() / NewWithRegistries() / ConvertToLatest() / ConvertFromLatest()`
surface and `MapBlockRuntimeID()`:

| Codec | Protocol ID | Version (from `protocol.go`) | MC range |
|---|---:|---|---|
| `v1_20_0`  | 589 | `1.20.0`  | 1.20.0–1.20.1  |
| `v1_20_10` | 594 | `1.20.10` | 1.20.10–1.20.15 |
| `v1_20_30` | 618 | `1.20.30` | 1.20.30–1.20.32 |
| `v1_20_40` | 622 | `1.20.40` | 1.20.40–1.20.41 |
| `v1_20_50` | 630 | `1.20.50` | 1.20.50–1.20.51 |
| `v1_20_60` | 649 | `1.20.60` | 1.20.60–1.20.62 |
| `v1_20_70` | 662 | `1.20.70` | 1.20.70–1.20.73 |
| `v1_20_80` | 671 | `1.20.80` | 1.20.80–1.20.81 |

Source: `protocols/v1_20_*/protocol.go:18-23`. Note the comment on line 19 of
these files was copy-pasted wrongly ("1.21.30-1.21.31") but **the constant
values are correct** — fix the comment in Phase 1.

**Verified 2026-12-03:** all 8 packages build cleanly through the root module:
`CGO_ENABLED=0 go build -buildvcs=false github.com/shawtymarco/go-multiversion/protocols/v1_20_{0,10,30,40,50,60,70,80}` → exit 0.
Warning: building from inside `third_party/go-multiversion-sova` with
`go build ./protocols/v1_20_*` **fails** at
`v1_26_50/packets.go:390` (`Optional[bool]`), because that path uses the
upstream gophertunnel instead of the fork in `third_party/gophertunnel-2225`.
Always build through the root module so the `replace` directives apply.

Data snapshots also exist for all 8 protocols:
`third_party/go-multiversion-sova/data/v589|v594|v618|v622|v630|v649|v662|v671/data.go`
→ each package exposes `BlockStates()`, `Items()`, `Creative()`, `Crafting()`,
`Furnaces()`, etc. (`Items()` returns `map[string]int32` — the legacy shape,
**different** from the `map[string]ItemEntry` of 776+; the source is
`item_runtime_ids.nbt` in the same `data/v*/` directory).

**There is no oracle for 1.20.100.** ID 686 belongs to 1.21.2–1.21.3
(`sova/README.md:41`); 554/557 are sound IDs, not protocol IDs. Never invent an
ID for 1.20.100.

### 1.2 Where 1.20 is not yet supported (gap analysis)

| # | File:line | Problem |
|---|---|---|
| G1 | `cmd/xvrelay/main.go:94-113` | Imports no `v1_20_*` package at all. |
| G2 | `cmd/xvrelay/main.go:1110` | The `resolveProto()` whitelist only has `685..975, 1001, 2168, 2169, 2193, 2225` — **no 589/594/618/622/630/649/662/671**. |
| G3 | `cmd/xvrelay/main.go:1181-1221` | The `registryAwareCodec()` switch has no 1.20 case → returns `no registry-aware adapter`. |
| G4 | `cmd/xvrelay/main.go:1418-1444` | `protocolForVersion()` does not map 1.20.x version strings → auto-probe cannot confirm them. |
| G5 | `internal/blocktranslate/items.go:98-193` | `historicalTargetItems()` has no 1.20 case. |
| G6 | `internal/blocktranslate/items.go:276` | The item-registry build list is only `685..975`. |
| G7 | `internal/blocktranslate/registry.go:306` | The block-registry build list is only `685..975`. |
| G8 | `cmd/clientclone/main.go:37-56` | Imports no `v1_20_*`. |
| G9 | `cmd/clientclone/main.go:93-140` | `codecFor()` has no 1.20 case → `-proto 589` is rejected. |
| G10 | `third_party/go-multiversion-sova/multiversion.go:202-275` | `ProtocolsWithRegistries()` only registers 649/662/671; 589/594/618/622/630 are missing. (The relay does not currently use this function, but other consumers may.) |
| G11 | `cmd/clientclone/behave.go` | The item index (`newItemIndex`) and `legacyBDSItemTable()` do not know 1.20 yet. |
| G12 | `docs/clientclone-agent-prompt.md` | Does not list the 1.20 protocols for future agents. |
| G13 | `cmd/xvrelay/main.go:1287-1301` | `adapterHasRegistry()` has no 1.20 IDs ⇒ `clientItemRegistry()` takes the pass-through branch and sends the wrong item table to a registry-aware 1.20 codec. **The easiest one to miss.** |
| G14 | `third_party/go-multiversion-sova/README.md:43-45` | Only lists 3 of the 1.20 releases (649/662/671), not the 5 older ones. |
| G15 | All `*_test.go` | **0 tests** mention 1.20 ⇒ there is no safety net. |

**Assessment:** no new codec needs to be written. The work is
**wiring + registry + test**. That is the key point: do not spend effort
"porting 1.20" from scratch.

### 1.3 Test conditions

- **Update 2026-12-04 17:15**: two 1.20.x BDS builds were installed from
  official zips (Wayback, sources `minecraft.net` /
  `minecraft.azureedge.net`) and booted successfully (`Server started`):
  - `/path/to/bds-hosts/1.20.81.01/` — version **1.20.81.01** (protocol **671**), ports **19174/19175**,
    `level-name=Rev12081`, `online-mode=false`, `allow-cheats=true`, `enable-lan-visibility=false`.
  - `/path/to/bds-hosts/1.20.62.01/` — version **1.20.62.01** (protocol **649**), ports **19176/19177**,
    `level-name=Rev12062`, same configuration.
  - Original zips kept at `/path/to/bds-hosts/bds-1.20.81.01.zip` (SHA256 `1CB688BB…6666`) and
    `bds-1.20.62.01.zip` (SHA256 `73D37304…37D`).
  - The 1.20.0.01 (protocol 589) download was rejected by Wayback with
    **429 Too Many Requests**; retry later.
- With those BDS builds, **both directions** can now be tested:
  - Forward: 1.20.x client (`clientclone -proto <id>`) → relay → BDS 1.26.60.
  - Reverse: BDS 1.20.x (port 19174 or 19176) → relay → 2225 client (`clientclone -proto 2225`).

---

## 2. Goals / non-goals

**Goals**
1. The relay accepts all 8 1.20.x protocol IDs on both the client and host
   legs (the host leg only when a codec + registry exist).
2. The item table and block palette sent to a 1.20.x client match **the
   client's protocol**, never falling back to the host's table.
3. `clientclone` can play a 1.20.x client to run the interaction matrix.
4. Offline evidence (unit/roundtrip) plus a live forward smoke for at least
   one representative of each group:
   - early legacy: **589**
   - middle: **630**
   - late: **671**

**Non-goals (this round)**
- Writing a new 1.20 codec, or fixing wire bugs in the existing codecs
  (unless a test proves one).
- Fully fixing reverse-direction `CommandRequest` 77 (known bug, no oracle
  yet — see `2026-12-03.md`).
- Fixing the known unstable craft/container-open behaviour.
- Playwright/GUI tests.

---

## 3. Phases

### Phase 0 — Lock scope & baseline (lead)
- Record the baseline: `go build ./cmd/...`, `go test ./cmd/...`,
  `go vet ./cmd/...` under the `CGO_ENABLED=0 -buildvcs=false` rule.
- Decide the whitelist: `589,594,618,622,630,649,662,671`.
- Do **not** change the default proto; keep 2225.

### Phase 1 — Wire the codecs into the relay (worker A, write)
Edit `cmd/xvrelay/main.go`:
- Add 8 import aliases `v1_20_0 ... v1_20_80`.
- `resolveProto()` (line 1110): extend the cases so the 8 new IDs go through `historicalCodec(id)`.
- `registryAwareCodec()` (line 1181): add cases `589→v1_20_0.NewWithRegistries(reg, items)`,
  `594→v1_20_10…`, `618→v1_20_30…`, `622→v1_20_40…`, `630→v1_20_50…`,
  `649→v1_20_60…`, `662→v1_20_70…`, `671→v1_20_80…`.
- `protocolForVersion()`: add the version-string map following table 1.1.
- **`adapterHasRegistry()` (lines 1287-1301): add the 8 IDs to the
  registry-aware case.** If forgotten, `clientItemRegistry()` picks the
  pass-through branch and sends the wrong table to a 1.20 codec.
- Fix the wrong comment at `protocols/v1_20_*/protocol.go:19`.

**Verify:** new unit test `TestResolveProto120` — for each ID,
`resolveProto(id)` returns a codec with `ID()==id` and the right `Ver()`;
calling `Packets(false)` / `Packets(true)` must not panic.

### Phase 2 — Per-protocol registries (worker A, write, same round as Phase 1)
Edit `internal/blocktranslate/items.go`:
- `historicalTargetItems()`: add a case group for `589,594,618,622,630,649,662,671`
  reading `data/vXXX.Items()` (`map[string]int32`) →
  `mapping.TargetItem{RuntimeID: v}`. Do **not** use the 776+ `ItemEntry` resolver.
- `historicalItemMapper()`: add a resolver policy for this group (legacy
  style, compared against the matching codec).
- Line 276: add the 8 IDs to the build list.

Edit `internal/blocktranslate/registry.go`:
- `historicalStates()`: add a 1.20 case reading `data/vXXX.BlockStates()`.
- Line 306: add the 8 IDs to the build list.

**Verify:** extend `internal/blocktranslate/items_test.go` plus the registry
test — every 1.20 ID has a non-empty item registry and block registry, and the
shield ID is **measured** from the table (`minecraft:shield`), never hardcoded
as 358/387.

> Warning, standing rule still applies: `gameDataItemsFor()` must run on
> EVERY session, even same-wire. Never skip this step for 1.20.

### Phase 3 — clientclone plays a 1.20 client (worker B, write)
Edit `cmd/clientclone/main.go`:
- Import the 8 codecs and add cases in `codecFor()` (`New()`, keeping the
  protocol's wire ID — do NOT use `NewWithRegistries`).
- Update the `valid:` string at line 139.
- `legacyBDSItemTable()` / item index: add 1.20 if/when a 1.20 BDS shows up later.

**Verify:** `go test ./cmd/clientclone`; a `codecFor` test for all 8 IDs
returning `ID()==id`.

### Phase 4 — Cover the fragile data flows (worker A, write)
Audit per ID, never assume:
- **Chunk sentinel**: `cmd/xvrelay/main.go:829-876` (`normaliseSubChunkLimit`) —
  confirm 1.20 uses request-mode with the `0xFFFFFFFE/FFFFFFFF` sentinels like
  685. If different, add a dedicated case; never normalize incorrectly.
- **Craft**: 1.20 also lacks `NumberOfCrafts` like 685 ⇒ reuse the split
  mechanism (`cmd/xvrelay/craft_split.go`) for 1.20 clients.
- **ItemStackRequest / PlayerAuthInput**: make sure split members ride on the
  real client's tick (the rule proven on 685).
- **ShieldID**: the listener seeds from the converted item table; measure per
  protocol, never copy 358/387.
- **Bitset/flag counts**: compare `EntityDataFlagCount` and `InputFlagCount`
  for 1.20 against native 2225; if they differ, use `resizeBitset` like the
  1001 path (`main.go:706-710`).
- **CommandRequest 77**: flag as a known risk; do not fix it this round.
- **1.20 vs 1.21 wire differences already identified (investigator):**
  - `StartGame`: 1.21 adds `Hardcore`, `EditorWorldType` bool→varint32, 3 strings
    `ServerID/WorldID/ScenarioID` and `adoptHostItems` (`packets_start_game.go:22-30,108-112`);
    1.20 has **no** `calibrate.go`. Test it separately; never copy the 1.21 path.
  - `LevelChunk`: 1.21 writes an extra `io.Varint32(&pk.Dimension)` (`packets_complex.go:213-216`).
  - `PlayerAuthInput`: the nested `ItemStackRequest` is gated by a flag
    (`packets_complex.go:267+`) — same craft-bug family as 685→2225, already known.
  - **Compression**: 589–630 have `UnprefixedCompression()==true` (`protocol.go:78`),
    649+ use the default. This is the natural boundary for splitting test rounds.
  - `packetMarshals` is already complete (`packet_registry.go:5-96`) — the
    packet registry needs no changes.

**Verify:** golden wire roundtrip tests for each representative 589/630/671:
encode→decode→encode with the 1.20 codec and compare bytes; cross-check
against `data/v589..v671`. Also run offline: `cmd/itemaudit` and
`cmd/xvrelay/semantic_coverage_test.go`.

### Phase 5 — Live smoke (worker C, after Phases 1–4)
Mandatory topology: `clientclone -proto <589|630|671> --addr 127.0.0.1:19166` → relay
(`-client-proto <id> -host-proto 2225`) → **BDS 1.26.60** (`A Client/bds_1.26.60`, port 19172,
`transport=raknet`, `online-mode=false`).

Order: BDS reports `Server started` → relay reports `listening` (wait a few
seconds) → client joins. Minimum matrix: join/spawn chunks, chat, hotbar,
`playeraction` Jump, `useitem` click-air, `entity` mouse-over, `slot`
inventory→inventory. Use the sample script
`cmd/clientclone/scripts/interaction-primitives.jsonl`.

**The reverse direction now works** (BDS 1.20.x exists): BDS 1.20.81.01 `:19174`
or 1.20.62.01 `:19176` → relay (`-client-proto 2225 -host-proto <671|649>`) →
`clientclone -proto 2225`. Verify by measurement whether the
`-host-legacy-auth` flag is actually needed for BDS 1.20 (standing rule: only
needed for 1.21.x); never assume — measure it from the relay log.

### Phase 6 — Docs & handover (lead)
- Update `docs/clientclone-agent-prompt.md` with the 8 new IDs.
- Update `docs/xvrelay-protocol-matrix-2026-10-26.md` (or create a new matrix)
  with a 1.20 column.
- Write the daily log `.workbuddy-ai/memory/2026-12-03.md` / the matching date.

---

## 4. Definition of Done

- [ ] `CGO_ENABLED=0 go build -buildvcs=false ./cmd/...` passes.
- [ ] `go test -buildvcs=false ./cmd/xvrelay ./cmd/clientclone ./internal/blocktranslate` passes,
      with new tests for all 8 protocol IDs.
- [ ] `go vet ./cmd/xvrelay ./cmd/clientclone` is clean.
- [ ] `resolveProto` + `codecFor` return the correct-ID codec for 589/594/618/622/630/649/662/671.
- [ ] Item/block registries for the 8 IDs are non-empty; shield IDs are measured from the tables.
- [ ] Live forward 649/671 joins BDS 1.26.60 through the relay successfully; spawn has chunks (no empty world).
- [ ] Live reverse: BDS 1.20.81 (671) / 1.20.62 (649) → relay → clientclone 2225 joins.
- [ ] Minimum interaction matrix passes for both representatives 649/671 (589 explicitly noted as having no BDS yet).

---

## 5. Risks & mitigations

| Risk | Level | Mitigation |
|---|---|---|
| The 1.20 codecs have never run through the relay's 2225 semantic domain | High | Run golden roundtrip tests before going live; never trust an "implements" comment |
| Submodule `go test` fails at `v1_26_50/packets.go:390` (`Optional[bool]`) — **already explained**: `sova/go.mod:49` replaces with the SovaMC fork, root `go.mod:56` replaces with the local 2225. **Measured**: building through the root module exits 0 ⇒ not a codec bug | Medium | Always build/test through the root module; never conclude "the codec is broken" from a standalone build |
| `data/v589..v671.Items()` is `map[string]int32`, unlike `ItemEntry` | High | Use the legacy resolver; test `ValidateNativeEntries` |
| The 1.20 chunk sentinel differs from 685 | Medium | Measure with byte dumps; add a dedicated case if needed |
| Item `chain`→`iron_chain`, `reeds`→`sugar_cane` resolver | Medium | Inspect the matching codec and copy that codec's own resolver |
| A wrong ShieldID skews item decoding | High | Measure from the target table; never hardcode |
| The 1.20.0 build (589) could not be downloaded yet (Wayback 429) | Medium | 1.20.62 (649) + 1.20.81 (671) already cover both compression edges; retry 589 later |
| Multi-craft | Medium | Reuse `craft_split.go`; never enable `AutoCraftRecipe` |
| CommandRequest 77 | Low (known) | Leave it alone this round |

---

## 6. Estimates (from the investigator; no time commitment)

- **Phases 1–2 + offline tests (wiring, item registry, golden roundtrip):** 0.5–1 working day.
- **Phase 4 + offline StartGame/LevelChunk/compression matrix:** 1–2 working days.
- **Phase 5 live:** BDS 1.20.81/1.20.62 exist since 2026-12-04 ⇒ runnable; estimate
  0.5–1 day for both directions (excluding time spent fixing newly found bugs).
  Build 589 is still missing.

## 7. Suggested assignments

- **Worker A (implementation, write)**: Phases 1, 2, 4 — `cmd/xvrelay/main.go`, `internal/blocktranslate/*`.
- **Worker B (implementation, write)**: Phase 3 — `cmd/clientclone/main.go` (+ tests). Different files from A ⇒ can run in parallel.
- **Worker C (verification)**: Phase 4 golden tests + Phase 5 live smoke — spawn **after** A/B finish.
- **Lead**: Phase 0, synthesis, review, Phase 6.

Build rules to remember: every Go command uses `-buildvcs=false`; `-race`
needs CGO+gcc; normal builds use `CGO_ENABLED=0`.
Never use `rm -rf`; move things into `._trash/` instead. Do not scatter scripts
outside `C:\Users\Acer\_scratch.py`.

---

## 8. Addendum 2026-12-04 — forward `item_registry` bug fixed

**Symptom:** a 671 client joining BDS 1.26.60 through the relay spawns fine
(chunks, chat, item decode all OK, `unknown=0`) but clientclone reports
`[FAIL] item_registry GameData().Items is empty`.

**Root cause (measured, not inferred):** the relay writes an **empty**
`ItemRegistry` packet (ID 162) for every cross-version client (`-dumpwire 162`
shows a 1-byte payload `0x00`). With 685, clientclone still sees 1601 items
because `internal/versioncodec/client.go` wraps the codec in `legacyClient` and
re-reads the item table embedded in `StartGame`. That wrapper **only accepts
685/712/729/748/766**, so 589–671 were never wrapped, and the 1.20 codec read
then discarded the `StartGame` item table ⇒ `GameData().Items = 0`.

**The fix (applied):**
- `internal/versioncodec/client.go`: `Client()` also accepts
  589/594/618/622/630/649/662/671; `legacyStartGame.Marshal` picks its reader
  by protocol ID.
- `internal/versioncodec/legacy_items.go`: added `LegacyStartGameItems120(payload, proto)`.
  Layout differences from 685 measured in the codec source: no 3 strings
  `ServerID/WorldID/ScenarioID`; 589/594 use `bool` for `EditorWorldType`;
  671 adds a `bool Hardcore` before `Difficulty`.
- `cmd/xvrelay/versioncodec120_test.go`: roundtrip test for all 8 IDs —
  recovered 1296/1328/1392/1392/1461/1461/1531/1568 items, matching the pinned tables.

**Live verify (11/11 assertions, `ok=true`):**
| Direction | Command | Result |
|---|---|---|
| Forward 1.20.81 (671) | relay `:19172` → client `-proto 671` | `1568 GameData entries vs 1568 pinned 671`, 0 decode/send errors, 0 unknown |
| Forward 1.20.60 (649) | relay `:19172` → client `-proto 649` | `1461 GameData entries vs 1461 pinned 649`, 0 decode/send errors, 0 unknown |
| Reverse 1.20.62 (649) | BDS `:19176` → relay `-host-legacy-auth` → client 2225 | `2080 GameData entries`, 303 LevelChunk / 909 SubChunk, 0 unknown |

`-host-legacy-auth` is **mandatory** for BDS 1.20 in the reverse direction
(measured: without it ⇒ `disconnectionScreen.notAuthenticated`).

Definition-of-Done checklist above: the build/test/resolveProto/registry/live
649+671 items are **done**; the full interaction matrix for 649/671 and BDS
589 remain open.

### Addendum 2026-12-04 (18:55) — slash commands and the interaction harness

- **CommandRequest 77 fully fixed.** BDS 1.26.60 rejects every command with
  `PacketViolationWarning packetID=77 "Command exceeds maximum size of 512 characters. readNoHeader failed!"`
  — that message is **boilerplate**, unrelated to the command length. Per
  `PrismarineJS/bedrock-protocol/docs/API.md` ("Running commands"): on 1.26.x
  `Version` must be the string **`latest`** (numeric strings are rejected);
  `origin.player_entity_id` is `li64` unconditionally — the 2225 codec was
  already correct; do NOT switch to varint or skip it (both were tried, both
  still failed).
- Fix: the relay rewrites C→H `Version="latest"` when the host is 2225;
  clientclone defaults to `latest` for `-proto 2225`. Wire measurement
  `-dumpc2h 77`: packet tail changes `01 31` → `06 6c6174657374`.
  Live: forward 671 `/give` gives `CommandOutput=1`, `violations=0`, `ok=true`.
- The relay's `PacketViolationWarning` log used to sit inside `if auditOn`
  even though the comment said otherwise; moved out of the guard so
  type/severity/packetID/context are always logged.
- `cmd/clientclone/main.go`: `tally()` counted every script line ⇒ reported a
  wrong "2 of 12 commands failed". Now it only counts `command` and tracks
  `assert` separately (`script_asserts`).
- The wire-only 671 codec (`New()`) panics when marshaling a stack request
  (`protocol 671 item mapping is not configured`) — added a fallback that
  looks items up in the pinned `v671.Items()` table when `io.runtime == nil`
  (`protocols/v1_20_80/items.go`).
- A standalone `PlayerAction(action=0 StartBreak)` packet makes BDS 1.26.60
  disconnect the client (empty disconnect reason, no violation) — use the
  `click` primitive instead. New scripts:
  `interaction-forward-fast.jsonl`, `interaction-suite-forward-671.jsonl`.
- **Still open:** BDS 1.26.60 refuses `/say` and `/give @s` even with
  `allow-cheats=true`, `default-player-permission-level=owner`, and a fresh
  world — while `/list` works. That is the offline identity's permission
  policy, not a relay bug. The craft/furnace/trade matrix therefore could not
  run to completion. Stack requests were rejected with
  `expected a valid ItemStackRequestId` (packet 144) after a harness-side
  `openworkbench`/`gridput` failure — not yet handled.

### Addendum 2026-12-04 (20:45) — closing the last 2 blockers

**1. BDS 1.26.60 permissions = offline identity policy (confirmed by direct measurement).**
Client 2225 direct (no relay), `Version="latest"`: `/list`, `/help` `success=1`;
`/time`, `/setblock`, `/say`, `/give`, `/gamemode`, `/summon` →
`commands.generic.error.permissions`; `/give @s`, `/tp @s` →
`commands.generic.permission.selector`. The BDS log records
`Player connected: <name>, xuid: ` (empty). Assigning `IdentityData.XUID` +
`Dialer.KeepXBLIdentityData=true` was tried ⇒ BDS still logged an empty xuid
(it ignores the XUID inside a self-signed token); `-legacy-auth` cannot dial
1.26.60 at all. Both were reverted. Conclusion: use
`CreativeContent`/`CraftCreative` as the item source, never privileged commands.

**2. `expected a valid ItemStackRequestId` (packet 144) = StackNetworkID=0, not RequestID.**
Decoding the payload directly with the 2225 codec: packet **144 is
PlayerAuthInput** (147 is ItemStackRequest), `RequestID=-2`, one
`TakeStackRequestAction`, Source `ctr29/slot0` with **`StackNetworkID=0`**.
Setting `"net":1` ⇒ **0 violations**, reproducible both direct and through the
relay ⇒ not a relay translation bug. Fix: `cmd/clientclone/interact.go`
`buildSlotRequest()` refuses auto-resolution when `net==0` (an explicit
`"net":0` override is still allowed for measurement).
Also, `cmd/xvrelay/craft_split.go` used to emit an empty `ItemStackRequest`
(`p.Requests=nil`) ⇒ BDS violated on that too; that packet is now **dropped**
entirely (`skipped++; continue` at `main.go:1886`), with a regression test
`TestStandaloneCraftBatchIsDropped`.

After these 2 fixes: the forward 671 matrix runs with **0 violations / 0
decode errors / 0 send errors / no early disconnect**, 13/14 assertions pass;
only `craft_responses=0` remains, caused by the offline player having no
items (blocker 1), not by a codec bug. Every `go test` passes.
New binaries: xvrelay `c51348e7…`, clientclone `85949887…`. Lab shut down,
BDS configuration restored (`gamemode=survival`, `transport=nethernet`).

### BDS 1.20.0.01 / 589 now available (22:10)
Wayback stopped returning 429; zip `bedrock-server-1.20.0.01.zip`
(53,989,790 bytes, sha256 `d0bc841437e4c426380621ec1fc7a8f314c2bc59f6bef126a81c83095d9600c2`)
extracted at `/path/to/bds-hosts/1.20.0.01/`, ports **19178/19179**, level
`Rev12000`, `online-mode=false`, `allow-cheats=true`,
`enable-lan-visibility=false`. Boot check: `Version: 1.20.0.01`,
`Server started.` All 8 codecs 589…671 now have a real BDS to measure the
reverse direction against (589 still needs `-host-legacy-auth`).
