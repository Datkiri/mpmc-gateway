# bedrock-cross-version-relay

**Cross-version relay / protocol translator for Minecraft Bedrock Edition LAN worlds.**

<sub>Maintained by **ILwHee** · MIT · contributions welcome · binary name: `xvrelay`</sub>

Let a **1.26.60 client join a 1.26.33 host**, and let a **1.26.33 client join a 1.26.60 host** —
without patching the game, without a modified APK, and without everyone installing the same version.

> **Current status (2026-12)** — the relay now also covers the **1.20.x family**
> (`589` / 1.20.0, `594` / 1.20.10, `618` / 1.20.30, `622` / 1.20.40, `630` / 1.20.50,
> `649` / 1.20.60, `662` / 1.20.70, `671` / 1.20.80) on both legs, plus the
> headless interaction harness (`cmd/clientclone`) with real attack / use-item /
> container / craft primitives and Shift+Click bulk-craft splitting. Forward
> 671→2225 and reverse 649 (BDS 1.20.62) → 2225 have live measurements; see
> [1.20.x support](#120x-support-2026-12) and
> [docs/clientclone-agent-prompt.md](docs/clientclone-agent-prompt.md).
> Remaining live gaps are listed honestly there — container-open on a RakNet
> BDS, the reverse 589 smoke, and verbose content-log triage are still open.

In total **29 protocol IDs** are selectable: the 1.20.x family (`589`–`671`),
the 1.21.x–1.26.x historical families (`685`, `712`, `729`, `748`, `766`, `776`,
`786`, `800`, `818`, `827`, `844`, `859`, `898`, `924`, `944`, `975`), and
`1001` / `2168` / `2169` / `2193` / `2225` (native). The eight 2026-11 historical
families have live custom-client coverage against BDS 1.26.60.6; their
historical-host paths remain experimental. See [Supported versions](#supported-versions)
for the per-protocol scope table.

It works as a small Go proxy: the client connects to the relay using its own protocol, the relay
talks to the LAN world using the host's protocol, and packets are re-encoded and block palettes are
re-mapped in both directions.

```
   Minecraft client            this relay                   LAN world (host)
   version A  ──────────▶  listen :19164  ──────────▶  NetherNet / RakNet
              protocol A                protocol B
```

Keywords: `minecraft bedrock` · `cross-version` · `crossplay` · `protocol translation` · `protocol translator` ·
`LAN relay` · `NetherNet` · `RakNet` · `gophertunnel` · `block palette` · `palette remap` ·
`protocol 2225` / `2193` / `2169` / `2168` / `1001` / `671` / `649` / `589` · `1.26.60` · `1.21.0` · `1.20.80` · `1.20.0` · `proxy` · `Go`

---

## 1.20.x support (2026-12)

The relay now accepts the eight **1.20.x** protocol IDs on both the client and
host legs: `589` (1.20.0), `594` (1.20.10), `618` (1.20.30), `622` (1.20.40),
`630` (1.20.50), `649` (1.20.60), `662` (1.20.70) and `671` (1.20.80).
These codecs already existed in the vendored `go-multiversion-sova` tree —
the work was wiring, per-protocol item/block registries, and tests, not new
codec code. Full investigation, gap list and phase plan:
[docs/bedrock-1-20-support-plan.md](docs/bedrock-1-20-support-plan.md).

Measured so far (headless `clientclone`, live BDS):

| Direction | Topology | Result |
|---|---|---|
| Forward 1.20.81 (671) | `clientclone -proto 671` → relay → BDS 1.26.60 (2225) | 1568 GameData entries vs 1568 pinned 671, 0 decode/send errors, 0 unknown items, 11/11 assertions |
| Forward 1.20.60 (649) | `clientclone -proto 649` → relay → BDS 1.26.60 (2225) | 1461 GameData entries vs 1461 pinned 649, 0 decode/send errors, 0 unknown items |
| Reverse 1.20.62 (649) | BDS 1.20.62 → relay `-host-legacy-auth` → `clientclone -proto 2225` | 2080 GameData entries, 303 LevelChunk / 909 SubChunk, 0 unknown items |

`-host-legacy-auth` is **mandatory** for reverse BDS 1.20 (without it:
`disconnectionScreen.notAuthenticated`). The 1.20 `StartGame` item table is
recovered per protocol (`LegacyStartGameItems120`): no
`ServerID/WorldID/ScenarioID` strings, `bool EditorWorldType` on 589/594, and
an extra `bool Hardcore` before `Difficulty` on 671. Recovered counts match
the pinned tables: 1296 / 1328 / 1392 / 1392 / 1461 / 1461 / 1531 / 1568.

Also fixed in this round:

- **671 `ContainerOpen` wire:** the 671 codec now marshals `TriggerType`,
  `ClientPrediction` and `ClientCooldownState` in inventory transactions
  (previously dropped/forced); the harness sends
  `TriggerTypePlayerInput` + `ClientPredictionSuccess`.
- **Offline identity:** `clientclone` derives a deterministic non-zero XUID
  from the player name, because BDS 1.26.60 silently ignores container
  interactions from an empty-XUID identity.
- **Hashed block resolution:** an unresolvable block hash now errors loudly
  (`hash 0x… is not in the pinned palette for protocol …`) instead of being
  silently skipped.
- **Interaction harness:** real `PlayerAction`, `UseItem` (block/entity/air),
  `Interact`, slot-request, hotbar-switch and attack (`SwingArm`) primitives,
  doubled by 2×2 / 3×3 craft-grid and container scripts under
  `cmd/clientclone/scripts/`. See
  [docs/clientclone-agent-prompt.md](docs/clientclone-agent-prompt.md) for the
  command schema, flags, and the measured trap list.
- **Shift+Click bulk craft:** split into repeated single crafts in
  `cmd/xvrelay/craft_split.go` (685 has no `NumberOfCrafts`; the count lives
  in `CraftResults.TimesCrafted`).

Still open (do not claim otherwise): live `ContainerOpen` confirmation on a
RakNet-capable BDS 1.26.60 (the locally installed 1.26.60.6 build is
NetherNet-only), the reverse 589 smoke (needs a `server.properties` RakNet
lab for BDS 1.20.0.01), and verbose content-log triage for texture / Molang /
sound / missing-icon reports.

## Why

Minecraft Bedrock bumps its network protocol with almost every minor release, and clients refuse to
join a world that speaks a different one. On Java Edition the community solved this years ago with
proxy-side translation (ViaVersion and friends). On Bedrock the same idea is much less common,
because Bedrock is not a single protocol on top of TCP: it is RakNet or NetherNet for transport,
a compressed packet stream on top, and — the hard part — **versioned registries** (block palettes,
item IDs, recipes) that must agree between client and server for terrain and inventory to make sense.

This project is an experiment in doing exactly that, out in the open:

- translate the **packet stream** between two Bedrock protocols, both directions;
- translate **block palettes** in `SubChunk` (v8/v9), inline `LevelChunk`, `UpdateBlock`,
  `UpdateBlockSynced`, `UpdateSubChunkBlocks`, and the reverse direction for clicked/broken blocks;
- translate the **item registry** using pinned tables for every selectable
  family (29 protocol IDs, `589`–`2225`);
  see [Block and item translation](#block-and-item-translation);
- keep everything else as close to "just forward the bytes" as possible, so behaviour stays
  predictable and failures are visible in the log instead of silently corrupting the world.

## Native 1.26.33 → BDS 1.26.60 verification (2026-11-17)

The user confirmed successful play with the native Bedrock 1.26.33 client through the LAN relay into BDS 1.26.60.6. This is a manual play confirmation for that path, not a complete gameplay regression or proof for every protocol pair.

The fixes use the measured ServerData v5 advertisement for protocol 1001, remove the duplicate `candidate:` prefix from inline SDP candidates, keep a dedicated ingress signaling socket from also binding the client's UDP 7551, and normalize `ResourcePackStack.BaseGameVersion` to the negotiated client version. Only the incompatible built-in texture pack UUID `d34cfa4b-2ad1-453d-a0db-668b429a3ea0` at version `1.26.40` is removed for protocol 1001; custom packs remain intact. The selfcheck identity-aware dial path retains the discovered network ID.

The existing `joiner_new.exe` custom client also discovered the v5 card, completed ICE/DTLS and login using protocol 1001 / version 1.26.33, spawned, and stayed connected for 20 seconds. Local evidence: `D:/tmp/xver-custom1001-native-ice.log` and `D:/tmp/xver-native-ice-server.log`; these runtime logs are not shipped in the source repository. The tested local relay artifact is `D:/tmp/xver-native-ice-fixed.exe`, SHA-256 `743c4d94cd74a11111ce29bb67f2bd136599e903783ef7c568d5d9e6d0c751f8`.

Test topology: native/custom client → LAN signaling UDP 8555 (broadcast destination UDP 7551) → NetherNet ingress → xver → RakNet `127.0.0.1:19132` → BDS 1.26.60.6. The isolated lab BDS uses `online-mode=false`; this does not change the raw mpmc tunnel or its gateway licensing boundary.

## Historical client expansion (2026-11-17)

Eight historical adapters were integrated with native-2225 semantic block/item registries. Both custom clients now accept exact login versions through `-game-version`. Protocols 748/766 recover the item identity table from received `StartGame` bytes, because the pinned readers otherwise discard it; component definitions are merged without replacing observed wire IDs.

The final relay build was tested serially on `127.0.0.1:19165`, forwarding to the existing BDS 1.26.60.6 on `127.0.0.1:19132`. Fourteen five-second sessions covered all thirteen families selectable **at that time** (2026-11-17; the 1.20.x family and the 685–859 families were added later — see [1.20.x support](#120x-support-2026-12)). Every row spawned, received **385 LevelChunk packets**, matched its pinned item identity table, sent **99–100 PlayerAuthInput packets**, and reported **zero decode/send errors, zero observed AIR-loss entries and zero unknown item IDs**.

| Protocol | Exact client version tested | Item table | Stacks decoded / visible |
| --- | --- | --- | --- |
| 748 | 1.21.40 | 1749 | 3513 / 3414 |
| 748 | 1.21.44 | 1749 | 3514 / 3414 |
| 766 | 1.21.51 | 1789 | 3585 / 3484 |
| 827 | 1.21.102 | 1836 | 4054 / 3952 |
| 844 | 1.21.114 | 1888 | 4145 / 4043 |
| 898 | 1.21.132 | 1905 | 4180 / 4078 |
| 924 | 1.26.3 | 1905 | 4180 / 4078 |
| 944 | 1.26.14 | 1907 | 4183 / 4081 |
| 975 | 1.26.23 | 1941 | 4281 / 4179 |
| 1001 | 1.26.36 | 1933 | 4296 / 4194 |
| 2168 | 1.26.44 | 1976 | 4730 / 4628 |
| 2169 | 1.26.45 | 1976 | 4730 / 4628 |
| 2193 | 1.26.52 | 2076 | 4909 / 4807 |
| 2225 | 1.26.60 | 2080 | 6828 / 6726 |

A further twenty exact-version sessions covered every remaining recognized alias in the eight new historical families. Eighteen passed on the first run. `1.26.2` and `1.26.11` each spawned with correct registries/chunks but recorded one send error at quit; both passed a separate 3.5-second retest with zero decode/send errors. Preserve that first-run failure rather than treating all twenty initial sessions as clean. All 29 historical aliases therefore have a successful custom-client session. A follow-up found a client lifecycle race: `stop` could close the connection while an input tick still entered `WritePacket`. Application writes now serialize with shutdown and check cancellation before touching the connection or counters. Cancellation regressions and the full suite pass. Twenty additional two-second sessions alternating `1.26.2` and `1.26.11` passed with zero send/decode errors; eighteen received 385 chunks and two received 253 and 296 within the observation window. The original failed reports remain preserved; they did not record the failing write's exact timing, so this is evidence for the lifecycle fix rather than a retrospective trace of those two failures. Evidence: `D:/tmp/xver-shutdown-fixed-matrix.json` and per-session `.json/.log` files.

Local evidence: `D:/tmp/xver-final-census-matrix.json`, `D:/tmp/xver-final-alias-matrix.json`, `D:/tmp/xver-final-alias-retry-<version>.json` and per-session `.json/.log` files. Runtime reports and BDS binaries are not shipped. The full root test suite and the relay, selfcheck and clientclone builds passed before this matrix.

The host hash-guard build was also exercised with the independent `cmd/clientclone` against native BDS 1.26.60.6: all 13 selectable client protocols spawned, each received **385 LevelChunk packets**, decoded live item stacks, and reported **zero send errors and zero decode errors**. The raw reports are in `D:/tmp/xver-hostguard-live-<protocol>.json` and the aggregate is `D:/tmp/xver-hostguard-live-matrix-fixed-launcher.json`.

A full host × client cross-matrix then ran the same independent client against **two real BDS hosts**: native BDS 1.26.60.6 (protocol 2225) and BDS 1.26.33.1 (protocol 1001). All **26 of 26** pairings spawned, decoded live item stacks, and reported **zero send errors, zero decode errors and zero failed assertions**. The 2225 host delivered **385 `LevelChunk` packets** per session; the 1001 host delivered **323**. This is the first live coverage of a historical-protocol host through the new host-side guard. It still does not prove rendered terrain correctness, accepted movement, placement/breaking, inventory mutation or entity interaction. Aggregate: `D:/tmp/xver-matrix-all-hosts-results.json`; per-session reports `D:/tmp/xver-matrix-<host>-c<protocol>.json`.

The 1.26.33.1 test BDS was configured with `transport=nethernet`, so its UDP 19132 is a NetherNet signalling socket and does not answer RakNet dials: all 13 sessions initially timed out at dial before reaching any codec. Switching that test BDS to `transport=raknet` produced the 13/13 results above; its original `server.properties` was restored afterward. This is a host configuration constraint, not a codec defect, and the failed first run is preserved in `D:/tmp/xver-matrix-bds-1.26.33-relay.log` and `D:/tmp/xver-matrix-full-results.json`.

### Full 13-host × 13-client matrix (2026-11-18)

Ten previously missing BDS versions were downloaded from Mojang's archived Windows server zips (index: `bedrock-server-downloads.json`) and installed under `D:/tmp/bds-hosts/`, each on a unique RakNet port with `online-mode=false`. The relay was then run once per host protocol and all 13 selectable client protocols were connected against it: **169 pairings**. Aggregate: `D:/tmp/xver-allmatrix-results.json`; per-session reports `D:/tmp/xver-allmatrix-<host>-c<client>.json`; console `D:/tmp/xver-allmatrix-console.log`.

| Host protocol | BDS version | Passing client pairs | Note |
| --- | --- | --- | --- |
| `748` | 1.21.40.03 | 12/13 | needs `-host-legacy-auth`; only client `2225` fails `items_no_unknown_id` (49) |
| `766` | 1.21.50.10 | 12/13 | legacy auth; only client `2225` fails `items_no_unknown_id` (49) |
| `827` | 1.21.100.7 | 0/13 | BDS sends `DisconnectReasonBadPacket` (90) at Login |
| `844` | 1.21.111.1 | 0/13 | same Login reject as `827` |
| `898` | 1.21.130.4 | 0/13 | same Login reject as `827` |
| `924` | 1.26.0.2 | 0/13 | same Login reject as `827` |
| `944` | 1.26.10.4 | 0/13 | same Login reject as `827` |
| `975` | 1.26.20.5 | 0/13 | same Login reject as `827` |
| `1001` | 1.26.33.1 | 13/13 | modern auth |
| `2168` | 1.26.40.8 | 12/13 | only client `2225` fails `items_no_unknown_id` (1) |
| `2169` | 1.26.45.1 | 12/13 | only client `2225` fails `items_no_unknown_id` (1) |
| `2193` | 1.26.51.1 | 13/13 | modern auth |
| `2225` | 1.26.60.6 | 13/13 | native |

Total: **87 of 169 pairings pass** (baseline before the follow-up below). The six mid-generation host builds (protocols 827–975) reject the vendored 2225 gophertunnel Login with `DisconnectReasonBadPacket` (reason code 90, empty message) before any relay codec runs. This was confirmed with a debug client that logs the raw reason code: `D:/tmp/xver-dbg827-*.log`, decode via `packet.DisconnectReasonBadPacket == 90`. Both modern and legacy offline JWT chains were tried, plus a matching 1.21.102.1 rebuild and a protocol brute force (748…2225) — every attempt returns reason 90 or `server/client outdated`. This is a genuine host-side limitation of those BDS builds against the pinned login encoder, not a block/palette translation result. It is source-proven and needs a separate login-encoding fix; do not claim those six hosts work.

### Follow-up (2026-11-18): extended 1.21 coverage and login fix

The earlier claim that Mojang deleted 1.21.0/1.21.20/1.21.60 BDS archives was **wrong** — the patch-number format was guessed (`.1`/`.2`) instead of read from the source. The BedrockBuilds archive (`pipeprince/bedrockbuilds`, `data/db.json`) gives the real versions: **1.21.0.03**, **1.21.20.03**, **1.21.60.10**, all still `200` on Mojang's CDN. All three were downloaded and host-tested.

The dependency was replaced (via a local `replace`) with a vendored, compatibility-patched copy of `SovaMC/go-multiversion` (`a1542cd`), which supplies adapters for eight previously missing families: **685** (1.21.0), **712** (1.21.20), **729** (1.21.30/31), **776** (1.21.60), **786** (1.21.70), **800** (1.21.80), **818** (1.21.90), **859** (1.21.120). Item/block registries, protocol lists and probe order were extended accordingly; historical command-argument ordinals were corrected from captured real-host wire data and old ordinal aliases kept where needed to avoid regressions.

The gophertunnel offline-login dummy chain (`request.go:408`, `chain{""}`) was replaced with the same real self-signed chain the legacy branch uses; modern-auth Login now reaches hosts 827/844/898/924/944/975 instead of reason 90.

Verification (all with `go test -buildvcs=false ./...` green):
- Direct custom-client sessions: `ok:true` on **712, 800, 827, 924, 975** (protocol 685/776/786/729/818/859 still spawn but fail item-registry or decode assertions). Logs: `D:/tmp/xver-final-verify*-console.log`.
- Full 13×13 relay matrix replay (`D:/tmp/xver-allmatrix-final2-results.json`): **87 ok=true, zero regressions** versus the `D:/tmp/xver-allmatrix-results.json` baseline.

The merge gate agreed by the eight-agent debate — no regression on the five verified families plus at least one new family `ok:true` — is met. Scope remains login/spawn, delivered chunks, received item identities and packet writes; no gameplay (movement, placement, breaking, inventory, entities) was verified. Do not infer all-pairs compatibility.

The passing pairs still only verify login/spawn, delivered chunks, received item identities and packet writes — not gameplay effects. For historical hosts that need it, the relay flag `-host-legacy-auth` and the client flag `-legacy-auth` switch to the legacy offline JWT chain; both default off.

These measurements cover login/spawn, delivered chunks, received item identities and packet writes. They do not establish rendered terrain correctness, accepted movement, successful placement/breaking, inventory mutation or entity interaction. Zero observed AIR loss also does not mean every native item exists in the older game: unsupported entries can be omitted before reaching the client.

Historical-host conversion remains **experimental**. A host-side codec guard now protects hashed gameplay block IDs in both directions while leaving numeric palette translation enabled. Regression tests cover `UpdateBlock` in hashed/numeric modes across twelve non-native families, plus optional storage stacks and falling-block variant metadata in both directions with positive/negative hashes. They check item-ID translation and input restoration; a panic-path test checks restoration without modifying shared metadata. `StartGame` uses its own hash-mode flag before connection data is populated, and the protocol-1001 host fixes remain nested inside the guard. These are codec tests. The live custom-client sessions above now cover the original seven host protocols (748, 766, 1001, 2168, 2169, 2193, 2225) plus the follow-up families listed above; they verify only login/spawn, delivered chunks, received item identities and packet writes — not gameplay effects. Legacy host item tables, incomplete incoming semantic mappings, stack-request craft-result serialization and opaque chunk payloads still need validation. Do not infer all-pairs compatibility.

There is no verified `1.26.7x` adapter in the pinned dependency. Early/intermediate `1.21.x` families absent from the table remain unsupported. `1.21.42` is excluded by the pinned adapter. Broad ranges requested by the user are only partially covered by the explicit aliases below.

## Supported versions

Protocol IDs, not marketing versions — a build can share a protocol ID and still differ in registries.

| Protocol | Recognized version aliases | Scope |
| --- | --- | --- |
| `589` | 1.20.0 – 1.20.1 | 1.20 client + host (reverse live smoke pending) |
| `594` | 1.20.10 – 1.20.15 | 1.20 client + host |
| `618` | 1.20.30 – 1.20.32 | 1.20 client + host |
| `622` | 1.20.40 – 1.20.41 | 1.20 client + host |
| `630` | 1.20.50 – 1.20.51 | 1.20 client + host |
| `649` | 1.20.60 – 1.20.62 | 1.20 client + host (live measured both directions) |
| `662` | 1.20.70 – 1.20.73 | 1.20 client + host |
| `671` | 1.20.80 – 1.20.81 | 1.20 client + host (live measured forward) |
| `685` | 1.21.0 | historical client; host experimental |
| `712` | 1.21.20 | historical client; host experimental |
| `729` | 1.21.30 – 1.21.31 | historical client; host experimental |
| `748` | 1.21.40, 1.21.41, 1.21.43, 1.21.44 | historical client; host experimental |
| `766` | 1.21.50 – 1.21.51 | historical client; host experimental |
| `776` | 1.21.60 | historical client; host experimental |
| `786` | 1.21.70 | historical client; host experimental |
| `800` | 1.21.80 | historical client; host experimental |
| `818` | 1.21.90 | historical client; host experimental |
| `827` | 1.21.100 – 1.21.102 | historical client; host experimental |
| `844` | 1.21.110 – 1.21.114 | historical client; host experimental |
| `859` | 1.21.120 | historical client; host experimental |
| `898` | 1.21.130 – 1.21.132 | historical client; host experimental |
| `924` | 1.26.0 – 1.26.3 | historical client; host experimental |
| `944` | 1.26.10 – 1.26.14 | historical client; host experimental |
| `975` | 1.26.20, 1.26.21, 1.26.23 | historical client; host experimental |
| `1001` | 1.26.30 – 1.26.36 | client and host; measured paths below |
| `2168` | 1.26.40 – 1.26.44 | client and host; measured paths below |
| `2169` | 1.26.45 | client and host; measured paths below |
| `2193` | 1.26.50 – 1.26.52 | client and host; measured paths below |
| `2225` | 1.26.60 | client and host (**native**) |

`1.26.52` shares protocol `2193` with `1.26.50`/`1.26.51`, but the *version string* is not
interchangeable: a Bedrock client refuses a server whose `GameVersion` is older than its own
(measured: a 1.26.52 client handed `1.26.50` crashes itself after ~0.3 s), so the relay overrides
`StartGame.GameVersion` with the client's real string.

Protocol selection is automatic by default: the relay reads the host's protocol from LAN discovery (`ServerData` v5/v6/v7), and if necessary probes `2225 → 2193 → 2169 → 1001 → 2168 → 975 → 944 → 924 → 898 → 859 → 844 → 827 → 818 → 800 → 786 → 776 → 766 → 748 → 729 → 712 → 685` (`hostProtoProbeOrder` in `cmd/xvrelay/main.go`). Selection availability is not an all-pairs test result; the historical-host paths carry the limitations above. `-client-proto auto` accepts the 21 IDs `685,712,729,748,766,776,786,800,818,827,844,859,898,924,944,975,1001,2168,2169,2193,2225` (`autoClientProtocols`); the 1.20.x IDs (`589`–`671`) are **not** in `auto` and are selected explicitly with `-client-proto` / `-host-proto` (see [Flags](#flags)).

See [1.26.60 / protocol 2225](#12660--protocol-2225) for what "native" means after the upgrade: the
engine still translates the non-native selectable families, but its internal palette/item tables now come from
the 2225 snapshot and the `2193` wire is produced by a frozen `v1_26_50` adapter.

## 1.26.60 / protocol 2225

Added 2026-11-10. **Everything elsewhere in this README that quotes a number, or refers to
"native 2193", describes the 2193-native build measured on 2026-11-05** unless the section was
updated for 2225. Those historical results are kept as-is rather than silently rewritten — in
particular the live-session, benchmark and packet-coverage tables further down. Current code uses
2225 as native. The 2225 work was initially verified offline; a **live BDS 1.26.60.6 session was
run on 2026-11-10** and is recorded in [Live 1.26.60 session](#live-1260-session-2026-11-10)
below. Rendering by a real game client, resource packs and LAN discovery against a 1.26.60 host
remain outside that session's scope.

What changed:

| Layer | Before | Now |
| --- | --- | --- |
| gophertunnel | vendored `third_party/gophertunnel-2193`, `v1.63.0` | `third_party/gophertunnel-2225`, `v1.63.1-0.20261030102901-0e179fc4bb08` (`CurrentProtocol = 2225`, `CurrentVersion = "1.26.60"`); the five local patches (deferredReady + registry-based shieldID seeding in `conn.go`, packet ID in error strings, `ItemType` reader, `SubChunk.Result`, prerelease manifest parsing) were ported over |
| go-multiversion | `v0.0.0-20260927132311` (adapters ≤ `v1_26_45`) | `v0.0.0-20261107121328-f4ba8291d1bd` — adds `protocols/v1_26_50`, `data/v2225`, `data/native2225` |
| go-nethernet | `v1.0.23` | `v1.0.26` (needed for `nethernet.SelfSignedIdentity`, now on the dial path) |
| Native registry | `2193` (22091 states, 2076 items) | `2225` (**23960 states, 2080 items**, `air=18894`) |
| `2193` codec | native / identity | `v1_26_50.NewWithRegistries(native2225, items2225)` — a real adapter |
| `2225` codec | — | `minecraft.DefaultProtocol` (identity) |

Two upstream behaviours needed explicit handling:

1. **Hashed palette.** 2225 block IDs on the wire are `StateHash(name, properties)`, so the dense
   order of `v2225.BlockStates()` is *not* the network ID (measured: **23960/23960** indices differ
   from their hash). `loadRegistry2225()` keeps an explicit `hashes[]` and `byHash` map;
   translation goes through canonical indices. `TestNative2225RegistryPinsData` pins this.
2. **Every adapter packet is wrapped.** The new `v1_26_50` adapter returns
   `*v1_26_50.wirePacket`, so code that type-asserted `*packet.StartGame` after
   `ConvertFromLatest` stopped matching — including the `v1_26_44` adapter's own `StartGame`
   version patch. `unwrapWirePacket()` (plus a post-conversion `GameVersion` override on both the
   raw-forward and normal paths) restores the client's real version string. Tests now decode
   frozen-2193 fixtures through `codec.Packets(false)[IDStartGame]()`, not a plain `StartGame`.

Three regressions found and fixed while making the suite green:

- `TestNetherNetIngressLoopback` timed out: `DialContextNetwork` in 2225 prefers the
  `identityDialer` interface, so the test's `fixedIDNetherNet.DialContext` shim was bypassed and
  the signaling backend was asked to parse `"127.0.0.1:19132"` as a network ID. The shim now also
  overrides `DialContextIdentity`; the loopback passes in **0.63 s**.
- `StartGame.GameVersion` reverted to `1.26.45` on the 2168 path (see above) — fixed by the
  post-conversion override.
- `-client-proto auto` listed `1001,2168,2169` plus the mandatory native codec. With native now
  2225, **1.26.50–52 clients (2193) were rejected by default**. `auto` is now
  `1001,2168,2169,2193,2225`, and `hostProtoProbeOrder` starts with `2225`;
  `TestAutoClientProtocolsCoverEveryCodec` pins both lists.

Measured with `cmd/itemaudit` on the 2225-native build (wire-level, offline):

| Protocol | native sent | visible | lost as AIR | mapper fallbacks |
| --- | --- | --- | --- | --- |
| `1001` | 2080 | 1933 | **147** | 147 |
| `2168` | 2080 | 1976 | **104** | 0 (not exported) |
| `2169` | 2080 | 1976 | **104** | 104 |
| `2193` | 2080 | 2076 | **4** | 0 (not exported) |
| `2225` | 2080 | 2080 | **0** | 0 |

The +4 delta on every older protocol is exactly the four items added in 2225 —
`minecraft:disc_press`, `minecraft:ice_crystal`, `minecraft:icicle`,
`minecraft:frostbite_spawn_egg` — which have no target entry (`NO_TARGET_ENTRY`). `wrong_id=0`
everywhere. This is expected cross-version behaviour, **not** a regression.

Verification: `go build -buildvcs=false ./...`, `go vet`, and `go test -buildvcs=false ./...`
are green on all packages (2026-11-10, re-run after the live session: 7/7 packages).

### Live 1.26.60 session (2026-11-10)

BDS **1.26.60.6** (`Build ID 52886189`, `r/26_u6`, Windows ZIP SHA-256
`21620db4f80d0fe206f21cb08f52f4e5f14252ce865ec49ccfbe0d9f93ce88b0`) was installed at
`A Client/bds_1.26.60` and configured for the direct-host lab (`transport=raknet`,
`online-mode=false`, `allow-list=false`). BDS prints a **misleading** banner —
`"In this release, NetherNet is the only supported transport type"` — but still binds UDP 19132
and accepts a RakNet dial; every session below connected and spawned.

Relay: `-host-raknet 127.0.0.1:19132 -host-proto 2225 -client-proto auto -listen 127.0.0.1:19164`.
The listener reported `protocols="[1001 2168 2169 2193 2225]"`, which live-confirms the
`-client-proto auto` fix. The custom clients are the headless Go clients in this repo
(`cmd/selfcheck`, `cmd/clientclone`) — no GUI game client was used.

**Host 2225 → all five client protocols** (`selfcheck -soak 4–5s`, all `OK=true`, exit 0):

| Client protocol | Version | LevelChunk | SubChunk | GameData items | registry | spawned |
| --- | --- | --- | --- | --- | --- | --- |
| `1001` | 1.26.36 | 929 | 256 | 1933 | true | 0 ms |
| `2168` | 1.26.44 | 929 | 0 | 1976 | true | 0 ms |
| `2169` | 1.26.45 | 970 | 0 | 1976 | true | 0 ms |
| `2193` | 1.26.50 | 721 | 0 | 2076 | true | 0 ms |
| `2225` | 1.26.60 | 929 | 0 | **2080** | true | 0 ms |

**Live wire item census** (`clientclone` + `cmd/clientclone/scripts/bds-items.jsonl`,
all `lost=0 unknown=0 decode_errors=0 bad_packets=0 send_errors=0 ok=true`):

| Client protocol | item table | stacks decoded | stacks visible | lost / unknown |
| --- | --- | --- | --- | --- |
| `1001` | 1933 | 4298 | 4194 | 0 / 0 |
| `2193` | 2076 | 4911 | 4807 | 0 / 0 |
| `2225` | 2080 | 6825 | 6726 | 0 / 0 |

The offline `cmd/itemaudit` prediction of `lost=4` for 2193 and `lost=147` for 1001 counts
native-2225 items that have **no target entry**. On the live wire those entries are omitted by the
adapter rather than delivered as AIR, so the client-side census sees zero AIR stacks and zero
unknown IDs. Neither measurement contradicts the other; they count different things.

**Reverse direction — 1.26.60 as the client.** A second BDS (1.26.33.1, protocol 1001) was run
on UDP 19142 with `enable-lan-visibility=false`, and a second relay on 19165
(`-host-raknet 127.0.0.1:19142 -host-proto 1001 -client-proto auto`). A `2225` client spawned
(921 LevelChunk, `items=2080`, `registry=true`, `OK=true`) and its census decoded 5613 stacks
(5512 visible) with `lost=0 unknown=0 ok=true`. So 1.26.60 works on **both** sides of the
version ladder.

Aggregate relay logs: relay #1 **8/8** sessions spawned, relay #2 **2/2**, `level=ERROR` on
relay #2 = 0. Relay #1 has 2 ERROR lines, both from one dial attempt that BDS rejected because
the previous RakNet session had not yet been released (`receive minecraft ...: ` empty); the
retry succeeded. Warnings are benign: missing host packs (BDS has none), the direct-mode
"world temporarily absent from discovery" notice, and custom blocks dropped for older clients.
`go build -buildvcs=false ./...`, `go vet`, `go test -buildvcs=false ./... -count=1` all green
afterwards.

Still **not** verified: a real 1.26.60 game client rendering terrain/inventory, resource packs,
Xbox-authenticated login, and LAN/NetherNet discovery against a 1.26.60 host.

## Quick start

Requirements: **Go 1.25+**, and a Bedrock world open to LAN on the same machine or network.
The NetherNet and gophertunnel forks the engine needs are vendored in `third_party/`, so the build
needs no extra checkouts.

Prebuilt binaries for six targets are attached to each release: `linux-amd64`, `linux-arm64`,
`linux-arm` (Raspberry Pi), `windows-amd64`, `darwin-amd64`, `darwin-arm64`. They are statically
linked, need no runtime, and are the same bytes `make release` produces.

```bash
# Linux / macOS
./xvrelay-linux-amd64 -version

# Windows
xvrelay-windows-amd64.exe -version
```

Build from source instead:

```bash
go build -buildvcs=false -trimpath -o dist/xvrelay ./cmd/xvrelay
```

Then, with the world already open to LAN:

```bash
# listen on 0.0.0.0:19164, auto-detect the world and both protocols
./dist/xvrelay

# pick a specific world when several are open (level name or NetworkID)
./dist/xvrelay -world "My World"

# force protocols instead of detecting them
./dist/xvrelay -client-proto 2193 -host-proto 1001

# BDS / direct-host lab: skip LAN discovery, dial the server over RakNet
# (requires server.properties: transport=raknet)
./dist/xvrelay -host-raknet 127.0.0.1:19132 -host-proto 1001 -client-proto auto -listen 127.0.0.1:19164

# 1.20.x lab: older client -> relay -> BDS 1.26.60 (forward), and the reverse
# against a real BDS 1.20 host (needs -host-legacy-auth; see "1.20.x support").
./dist/xvrelay -host-raknet 127.0.0.1:19172 -host-proto 2225 -client-proto 671,685 -listen 127.0.0.1:19166 -audit
./dist/xvrelay -host-raknet 127.0.0.1:19176 -host-proto 649 -host-legacy-auth -client-proto 2225 -listen 127.0.0.1:19166

# CONN-002: advertise on LAN and accept clients over NetherNet/WebRTC instead of
# RakNet. -listen is ignored; clients find the relay in the LAN world list.
./dist/xvrelay -host-raknet 127.0.0.1:19132 -host-proto 1001 -listen-nethernet
```

Point the older/newer client at `<relay-ip>:19164` using **Add Server** (RakNet ingress, the
default). With `-listen-nethernet` the relay instead appears as a LAN world on UDP 7551 and is
joined through NetherNet; see "NetherNet ingress (CONN-002)". The relay logs both directions;
`-trace 40` (default) prints the first 40 packet names per direction, `-trace 0` silences it.

For an automated check without a game client, `cmd/selfcheck` is a headless Bedrock client that
spawns through the relay and reports assertions as JSON:

```bash
go build -buildvcs=false -o dist/selfcheck ./cmd/selfcheck
./dist/selfcheck -addr 127.0.0.1:19164 -proto 2193 -soak 10s -json dist/selfcheck-2193.json -v

# CONN-002: join the relay the way a game client selects a LAN world — discover
# its world card on UDP 7551, then dial that network ID over NetherNet/WebRTC.
./dist/selfcheck -lan-join -proto 2193 -soak 10s -json dist/selfcheck-lan-2193.json -v

# exercise the C2H interaction path (place/click blocks, spawn eggs, hotbar):
./dist/selfcheck -addr 127.0.0.1:19164 -proto 1001 -interactions -soak 8s -json dist/selfcheck-interactions.json -v
```

Useful flags: `-proto` (`748|766|827|844|898|924|944|975|1001|2168|2169|2193|2225` — note `selfcheck` stops at `748`; for 1.20.x clients use `clientclone -proto 589..671`), `-reconnect N`, `-soak <duration>`,
`-spawn-timeout`, `-json <path>`, `-v`, `-interactions`. For `-lan-join`: `-lan-addr` (default
`127.0.0.1:7551`), `-network-id` (skip discovery), `-lan-timeout`. `-lan-join` requires the
relay to run with `-listen-nethernet`; `-addr` is ignored. It exits non-zero when any assertion
fails, so it can be wired into CI. The four pre-1.26.60 protocols have been live-tested against a
BDS 1.26.33.1 host and against a real LAN world on another machine; **1.26.60 (2225) is now
live-tested on both host and client sides** against BDS 1.26.60.6 and BDS 1.26.33.1
(see [Live 1.26.60 session](#live-1260-session-2026-11-10)); see
[What is actually verified](#what-is-actually-verified).

Multiple clients of *different* versions can be relayed into the same host at once — spawn capture and
the spawn-prefix gate are per-session, keyed by connection.

## How it works

1. **Discovery** (`internal/lansignal`) binds UDP `7551` and listens for the host's LAN announcement
   packets, which carry the world's NetherNet ID and signalling address. A vanilla client *receives*
   these; it does not send them — that detail is why a naive joiner never sees a world.
2. **Two connections.** The client side is a `minecraft.Listener` speaking the client's protocol; the
   host side is a `Dialer` speaking the host's protocol. gophertunnel converts to/from its native
   protocol on read and write, so the relay translates rather than copies bytes.
3. **Spawn gating.** The host's `StartGame` and the following chunk burst are captured, translated and
   replayed to the client in the right order, with the client's protocol, before the client is allowed
   to see live traffic. This is the part that makes or breaks spawning.
4. **Terrain translation** (`internal/blocktranslate`). Block palettes are pinned, per-protocol
   snapshots (see below); every state in a chunk's palette is mapped by typed-state hash, never by
   ordinal position in a different version's palette.
5. **Steady state.** Packets that need no translation are forwarded as-is. Anything that fails to
   decode/encode closes the session with a log line — the relay never drops a packet and pretends
   the session is healthy.

### Block and item translation

- Canonical palette is the host's or the client's, depending on direction; the target is looked up by
  **typed state hash** (FNV-1a over the little-endian NBT name + states), so an ID that means "grass
  block" in 1.26.33 cannot silently become "grass block" the slab in 1.26.51.
- Vanilla state with no valid mapping on the target version becomes a **visible placeholder**
  (`minecraft:info_update`), counted in the log. It is never turned into air and never silently
  claimed as exact.
- A source ID that is not in the pinned palette at all is a **hard error**, not a guess.
- Item registries are per-protocol as well (`internal/blocktranslate/items.go`): the **native
  `2225`** table (2080 items) is `go-multiversion/data/v2225/vanilla_items.nbt`, the same snapshot
  the `v1_26_50`+ adapters consume. `1001` (1933), `2169` (1976) and `2193` (2076) are built from
  the corresponding `go-multiversion` `vanilla_items.nbt` snapshots via
  `mapping.NewItemMapper(native, target).TargetEntries()`. `2168` shares `2169` because
  `v1_26_44.NewWithRegistries` delegates to `v1_26_45`. The 1.20.x tables (`589`–`671`) are the
  legacy shape instead: `map[string]int32` read from each `data/vXXX.Items()`
  (`item_runtime_ids.nbt`), **not** the 776+ `ItemEntry` resolver — recovered counts
  1296/1328/1392/1392/1461/1461/1531/1568 matching the pinned snapshots. A test asserts each
  table is byte-for-byte the name/ID mapping its registry-aware codec emits;
  `TestNative2225RegistryPinsData` pins all five counts and the hashed 2225 palette.
- Which table goes into `GameData.Items` depends on the client codec. A **registry-aware** codec
  (every non-native family built with `NewWithRegistries` — `589`–`671`, `685`–`975`,
  `1001`, `2168`, `2169`, `2193` in `registryAwareCodec()`) translates
  `ItemRegistry` itself and expects the **native `2225`** table as input — feeding it the client's
  own table makes `ValidateNativeEntries` fail and the packet is dropped. A **registry-less** codec
  (the plain `New()` fallback behind `-map-gameplay-items=false`, and the native `2225` default
  protocol) passes it through, so it must be handed the client's own table.
  `clientItemRegistry()` implements that rule (it also recovers legacy
  `StartGame`-embedded tables via `internal/versioncodec` for 589–766, where the
  pinned reader would otherwise discard them); both branches are tested in `item_registry_test.go`
  and `item_gameplay_test.go`. **`adapterHasRegistry()` must list every 1.20 ID** —
  forgetting one silently sends the wrong table to that codec.
- The registry-aware codecs also translate item runtime IDs **inside gameplay packets**, in both
  directions, not just the advertised registry. Historical offline measurement on the
  **2193-native** build: 259 item names carry different `2193`/`2169` IDs (1717 are identical),
  `minecraft:apple` maps `882 → 878` and back `878 → 882` (`1001` uses `285`), and `plain New()`
  leaves `882` untouched. On the 2225-native build the same remapping applies to
  `1001`/`2168`/`2169`/`2193` (and, via `NewWithRegistries`, to the 1.20.x and 1.21.x
  families); `2225` is the identity control. `item_gameplay_test.go` pins a
  **six-packet smoke subset** (including `ItemRegistry`); `semantic_coverage_test.go` measures the
  real coverage: **10 stack-carrying packet families (8 H2C + 2 C2H) + the `ItemRegistry` table**
  are remapped by the registry-aware adapters. An unknown runtime ID is not dropped but replaced by
  AIR (`hideUnknown=true`). Disable with `-map-gameplay-items=false` to reproduce the old behaviour.
  See [Semantic packet coverage](#semantic-packet-coverage-proto-005).
- `SubChunk` v8 → v9 is upgraded when the target is `2193` **or the native `2225`** (the Y byte
  after the storage count is new in v9); downgrades keep the remaining LevelChunk tail bytes intact.

The three historical palette snapshots are pinned by commit and SHA-256 in
`internal/blocktranslate/data/manifest.json` (Apache-2.0, from [CloudburstMC/Data](https://github.com/CloudburstMC/Data)).
The **native 2225** palette/item snapshots are NOT embedded here: they come from the pinned
`go-multiversion` `data/v2225` package (dragonfly commit `d86aefd9`, SHA-256 recorded in the same
manifest). 2225 wire block IDs are **hashed**, so there is no `network_id` to pin — the loader
computes `StateHash(name, properties)` and rejects collisions. Protocol `2169` shares the `2168`
block schema; a test asserts the full typed-state set matches the pinned `2169` snapshot rather
than reusing the `2168` codec.

### Chunk request mode: `SubChunkLimit` is off by one across the version boundary

A request-mode `LevelChunk` (sentinel `SubChunkCount = 0xFFFFFFFE` / `0xFFFFFFFF`) carries a
single 16-bit number that means **different things** on the two sides of the relay:

| Side | Field | Meaning |
|---|---|---|
| 1.21.0 host (685) | `uint16` after the sentinel | **highest sub-chunk index** the host has data for, counted from the world's bottom sub-chunk (0-based) |
| 1.26.60 client (2225) | `Optional[int32]` (`level_chunk.go:15-17`) | **number of sub-chunks the client will request** in request mode |

The client fetches exactly that many sub-chunks starting at the bottom, so forwarding the host's
value verbatim makes it stop **one sub-chunk short** — and that missing sub-chunk is always the one
holding the column's topmost block. The client then renders the world one layer lower, without its
grass/snow surface, standing on the top face of the last sub-chunk it received.

Measured twice, on 2026-11-25:

- **The client's own requests** mirror the value exactly: `limit=8 → offsets y -4..+3`,
  `limit=9 → -4..+4`, `limit=10 → -4..+5`.
- **The world itself** (`testforblock` at `y = 16*limit - 64`, the first block the client did *not*
  receive): **58 of 58** chunks the relay served had a solid block there — Stone / Dirt / Top Snow /
  Packed Ice / Water — and none was solid one sub-chunk higher. Every chunk was short by exactly
  one, across `limit` 7/8/9/10/11. (`D:\tmp\probe_limits.py`)

Chunks whose surface sits high inside the lost sub-chunk lose visible terrain, while chunks where the
surface is the only block in it lose ~1 block and look almost right — the "some places load, some
don't" symptom. Breaking a block made the spot appear because the resulting `UpdateBlock` put
geometry back into a chunk the client considered complete.

The relay therefore sends `hostLimit + 1`, clamped to the dimension's full column
(overworld 24, nether 8, end 16) and falling back to the full column for the "no limit" sentinel.
See `normaliseSubChunkLimit` in `cmd/xvrelay/main.go`; `subchunk_limit_test.go` pins every branch.
Do **not** "simplify" this back to forwarding the host value — re-run the world probe first.

## Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-listen` | `0.0.0.0:19164` | address the clients connect to (RakNet ingress; ignored with `-listen-nethernet`) |
| `-listen-nethernet` | off | `CONN-002`: accept clients over NetherNet/WebRTC LAN discovery instead of RakNet; the relay advertises on UDP 7551 through `lansignal` |
| `-world` | *(auto)* | level name or NetworkID; empty = the only world found |
| `-timeout` | `20s` | LAN discovery window |
| `-client-proto` | `auto` | force the client-side protocol (`589`/`594`/`618`/`622`/`630`/`649`/`662`/`671`/`685`/`712`/`729`/`748`/`766`/`776`/`786`/`800`/`818`/`827`/`844`/`859`/`898`/`924`/`944`/`975`/`1001`/`2168`/`2169`/`2193`/`2225`); `auto` accepts all supported families |
| `-host-proto` | `auto` | force the host-side protocol (same ID set as `-client-proto`) |
| `-host-legacy-auth` | `false` | use the legacy offline JWT chain needed by older BDS hosts (1.20.x reverse, 1.21.40/1.21.50…) that reject the modern self-signed chain; **mandatory** for reverse BDS 1.20 |
| `-host-raknet` | *(off)* | dial the host directly over RakNet (`host:port`), skipping LAN discovery — for a BDS with `transport=raknet` and the self-check harness |
| `-map-gameplay-items` | `true` | build historical registry-aware codecs (`589`–`671`, `685`–`975`, `1001`/`2168`/`2169`/`2193`) with `NewWithRegistries` so supported item IDs inside gameplay packets are translated; `false` restores plain `New()` for bisect |
| `-dumpc2h <ids>` | *(off)* | log the hex of the given packet IDs in the client→host direction, marshalled with the host codec (e.g. `-dumpc2h 77` for `CommandRequest`, `147` for `ItemStackRequest`); proves whether the old-protocol adapter actually ran |
| `-dumpwire <ids>` | *(off)* | write the payload **sent to the client** for the given packet IDs to `log/wire-<id>-<ts>.bin` for decoding with a real client codec |
| `-dumpsubchunk` / `-dumpstartgame` / `-decodefile` | *(off)* | write one host/client `SubChunk` pair + wire bytes / the client-bound `StartGame` payload to a file; decode a `StartGame` payload from a file and exit |
| `-trace` | `40` | print the first N packet names per direction, `0` = off |
| `-dial-timeout` | `60s` | max time to dial the host, resource-pack download included |
| `-startgame` | `raw` | `raw` = replay the host's original bytes when the wire matches, `rebuild` = re-encode |
| `-identity` | `auto` | send the client's real name + XUID, or `bot` to present as Steve |
| `-noblocktranslate` | off | disable palette translation (keeps chunk framing) — debugging aid |
| `-verify` | off | encode→decode every client-bound packet and drop the broken ones (slower, diagnostic) |
| `-audit` | off | re-parse client-bound chunks and check state IDs against the target registry |
| `-probe` | off | dial the world once and exit, no client needed |
| `-pack-mode` | `skip` | `skip` / `download` / `limit` resource-pack policy (`CONN-005`) |
| `-pack-max-mb` | `8` | per-pack declared-size ceiling in `limit` mode, `0` = none |
| `-pack-budget-mb` | `32` | total accounted pack bytes per dial, `0` = unlimited |
| `-pack-overrun` | `abort` | `abort` cancels the dial when the REAL size breaks a ceiling; `report` only logs |
| `-pack-prefetch` | off | extra host dial before the listener; needs `-pack-mode download\|limit` |

There are also a number of `-strip*` / `-no*` bisect flags (`-stripregs`, `-stripitems`,
`-stripactors`, `-nochunks`, `-nosubchunk`, `-onlyprefix`, `-nopush`, `-dropids`, …). They exist to
isolate a failing packet by elimination, not for normal play. Note that "the client survives with `-X`
off" does **not** prove `X` was the cause — a client that receives no terrain cannot crash on terrain.

## What is actually verified

Honest scope, because "it builds" and "it works" are different claims.

- **1.20.x family (2026-12, measured):** forward `671` and `649` clients
  through the relay into BDS 1.26.60 spawn with the exact GameData counts
  (1568 / 1461) and zero decode/send errors; reverse BDS 1.20.62 (`649`,
  `-host-legacy-auth` mandatory) through the relay into a `2225` client
  spawns with 2080 entries and 303 LevelChunks. All 8 IDs (`589`–`671`) have
  registry roundtrip tests (`TestResolveProto120`, recovered
  1296/1328/1392/1392/1461/1461/1531/1568). Full table in
  [1.20.x support](#120x-support-2026-12). **Not** claimed: live
  `ContainerOpen` on a RakNet BDS, reverse 589 smoke, or verbose
  content-log cleanliness — see Limitations.
- **Wire/model level:** 16 protocol pairs × 8 checks = **128 checks, all passing** after the fixes
  recorded in [`docs/xvrelay-protocol-matrix-2026-10-26.md`](docs/xvrelay-protocol-matrix-2026-10-26.md).
  The checks cover `StartGame` metadata/rules/experiments/permissions, inline `LevelChunk`,
  request-mode `LevelChunk`, `SubChunk` payload and offsets, host chat, the inventory envelope,
  client `SubChunkRequest`, and `UpdateBlock` codec→relay→codec round-tripping.
  `make matrix` prints the per-pair count and writes `dist/matrix.json`; the last run reported
  `checks=8` with no findings for all 16 pairs.
- **Registry level:** every block state in the three pinned palettes is checked for identity mapping,
  and every unsupported state is asserted to produce the visible placeholder. All four item tables
  are checked for unique names/IDs and for matching the registry-aware codecs' output; the
  pass-through codec case and the non-native-input drop are both asserted in
  `cmd/xvrelay/item_registry_test.go`.
- **Gameplay item level (offline):** `cmd/xvrelay/item_gameplay_test.go` asserts bidirectional
  runtime-ID translation for `1001`/`2168`/`2169`, a six-packet smoke subset is not dropped, plain
  `New()` is a pass-through control, unknown IDs become AIR, and `resolveProto()` really returns a
  registry-aware adapter. Measured: 259 differing IDs / 1717 identical IDs among the 1976 shared
  names; 2076 native entries → 1976 emitted. `cmd/xvrelay/semantic_coverage_test.go` then measures
  the **full** item-family coverage: 10 stack-carrying families mapped on all three registry-aware
  codecs, the `ItemRegistry` table emitting `1933`/`1976`/`1976` entries, plus controls.
- **Live wire item census:** `cmd/clientclone` decodes >5,000 item stacks per session from a live
  BDS 1.26.33.1 and resolves every ID against the client's own table; all four protocols reported
  `lost=0 unknown=0 ok=true` (see "Live item census" below). This is the measured replacement for
  the vague "no real client has looked at the inventory" caveat — stacks are decoded, not rendered.
  **Scope measured by `PROTO-005` / re-measured 2026-11-05:** `stacksFrom()` extracts all **8
  host→client** stack-carrying families; the other **2** of the codec's 10 families
  (`InventoryTransaction`, `PlayerAuthInput.ItemInteractionData`) are **client→host** and cannot be
  observed from a client at all. The one-player BDS lab emits only 5–6 of the 8 H2C families
  (`AddPlayer` / `MobArmourEquipment` never occur), so the >5,000 stacks remain a lower bound on
  the wire's item IDs — see "Live item census".
- **Invisible-item audit (offline, wire-level):** `cmd/itemaudit` pushes every native item
  through the real client codec, encodes the packet with that protocol's writer, then decodes it
  with its own packet pool/reader — the same path `Conn.ReadPacket` uses. The numbers below are
  from the **2193-native** build; the current 2225-native numbers are in the
  [1.26.60 section](#12660--protocol-2225). `NetworkID=0` after the
  round trip means the client decodes AIR. Measured 2026-11-05: `1001` → **143** invisible of 2076,
  `2168`/`2169` → **100**, `2193` → **0**, `wrong_id=0` everywhere, and the lost set matches
  `MappingReport().ItemFallbacks` exactly (143 for `1001`, 100 for `2169`; `2168` does not export
  that report, so its wire measurement is the direct evidence). The missing items are the 16-colour
  `concrete_slab` / `concrete_double_slab` / `concrete_stairs` / `wool_slab` / `wool_double_slab` /
  `wool_stairs` families, plus `cushion`, the `poplar` wood set, `photo_item`, `portfolio`,
  `shelf_mushroom` and `straw_bed` on `1001`. `go run ./cmd/itemaudit -json dist/item-audit.json`
  writes the complete name/ID list; `cmd/itemaudit/main_test.go` pins the counts and the
  protocol-1001 `translatedPacket` wire trap. This is still **not** a real client rendering an
  inventory. The Cinnabar desktop app is GUI-based (`make play`), pinned to protocol 2225 and
  licensed PolyForm Noncommercial, so **no code from it is used here**; its Go core
  (`core/cmd/bedrock-core`, `core/proxy/local_bds_live_test.go`) served only as a behavioural
  reference for the separate MIT terminal client `cmd/clientclone` described below.
- **Live self-check (headless):** `cmd/selfcheck` is an independent terminal Bedrock client. It
  dials the relay's RakNet listener, spawns, counts 18 packet families, checks `GameData().Items`
  against the expected table, samples heap/goroutines/`num_gc`, supports `-reconnect` and
  `-soak`, writes a
  JSON report and exits non-zero on a failed assertion. Against a real BDS 1.26.33.1 host
  (`transport=raknet`, reached with `-host-raknet 127.0.0.1:19132 -host-proto 1001`) the final
  uniform run on the fixed binary (`-client-proto auto`, `-soak 4s`) gave all four protocols
  spawning with 921 LevelChunks, `registry=true`, `soak_complete`, `OK=true`, exit 0:
  `1001` 1239 packets / `items=1933`, `2168` 1217 / 1976, `2169` 1304 / 1976,
  `2193` 1654 / 2076. That is four live client→relay→BDS paths, still not all 16 protocol pairs.
- **Live command-driven client (headless):** `cmd/clientclone` is a terminal Bedrock client driven
  by one JSON command per line. It joins the relay (or a BDS directly), spawns, sends 20 Hz
  `PlayerAuthInput`, echoes latency, answers forms, requests subchunks, asserts packet counters and
  writes a JSON report. Against the same BDS 1.26.33.1 it found and then verified the fix for a
  listener-side `shieldID` bug: before the fix `1001` reported `decode_errors=2`,
  `bad_packets=2`, `command_failures=1`, `ok=false` and dropped `CreativeContent`/`CraftingData`
  with `EOF`; after the fix it reports `decode_errors=0`, `packets_total=1252` (was 882),
  `CreativeContent=2`, `CraftingData=1`, `ok=true`, exit 0. All four client protocols then passed
  (`1001` shield 387, `2168`/`2169`/`2193` shield 358; all `spawned=true`, `decode_errors=0`).
  `cmd/xvrelay/item_registry_test.go` pins the shield IDs, the `+8` byte `BlockingTick` delta and
  the round-trip oracle. This is a headless codec-level client, not a rendering game client.
- **Hot-path cost (offline microbenchmarks):** `make bench` measures `ns/op`, `B/op` and
  `allocs/op` for codec conversion, item mapping and chunk translation across all four protocol
  codecs. Measured 2026-11-05: a registry-aware 36-slot `InventoryContent` costs **2.4–2.8 µs**
  (identity `2193` = **15 ns**), a full 2076-item `CreativeContent` once per spawn **~100 µs /
  205 KB**, a ~2 KB sub-chunk rewrite **~1.2 µs / 5.5 KB**, and the per-session block mapper
  build **~660 µs / 609 KB** — which is why it is cached behind `sync.Once`. This is
  **per-operation cost, not process-level CPU or end-to-end latency**; see "Hot-path benchmarks".
- **Concurrency / lifecycle (`CONN-004`, measured 2026-11-05):** `cmd/xvrelay/concurrency_test.go`
  drives **8 real loopback RakNet sessions at once** over `sessions`, `clientGates`,
  `spawnCapture` and `clientGate` atomics, asserting each session resolves its own state, emits
  its own captured prelude bytes, keeps its own packet counter, and leaves both global maps back
  at baseline after cleanup. `CGO_ENABLED=1 go test -race -run TestConcurrent` is clean. Live on
  BDS 1.26.33.1 (`transport=raknet`, `-host-raknet 127.0.0.1:19132 -host-proto 1001`):
  `selfcheck -reconnect 3 -soak 4s` → **4/4 sessions `OK=true`** (1324 / 1217 / 1174 / 1142
  packets, 921 chunks each, `registry=true`, `soak_complete`); **3 concurrent clients** on
  `1001`/`2169`/`2193` → **3/3 `OK=true`**; the same run against a relay **built with `-race`**
  reported **0 `DATA RACE`**. A 25 s soak held goroutines at 5→7→6 with `num_gc` 4→7 then flat.
  Two honest boundaries: (1) `dialHost()` holds `hostProtoMu` for the whole host dial, so the
  three clients spawned ~9 s apart (17:41:59 / 17:42:08 / 17:42:17) — throughput is serialised,
  not racy; (2) `heap_alloc` still grows ~0.04 MB/s in steady state with GC count flat, so a
  small retained-heap trend is **not** ruled out without an hours-long soak.
- **Resource-pack prefetch / cost guard (`CONN-005`, measured 2026-11-05):** `cmd/xvrelay/packs.go`
  wraps the host `minecraft.Protocol` and observes `ResourcePacksInfo` / `ResourcePackDataInfo`
  in `ConvertToLatest` — i.e. **after decode, before** `handlePacket` — so the `DownloadResourcePack`
  callback can decide from real sizes instead of guessing. Ten unit tests (`packs_test.go`) pin the
  policy, budget, lie detection, overrun abort and skipped-pack isolation. Live on BDS 1.26.33.1
  with a minimal `.mcpack` (pack `9f1b0c2e-…`): the host advertised **594 B** but
  `ResourcePackDataInfo` reported **734 B** (`size_lies=1`), the guard reconciled the accounted cost
  to **734 B**, and `-pack-prefetch` stored **1 pack** in `7.97 s`; the relay then logged
  `serving the host's packs to the client count=1` and `selfcheck` spawned with `OK=true`
  (1161 packets, 921 chunks, `registry=true`). With `-pack-budget-mb 0.0006` (629 B, between the
  declared and real sizes), `-pack-overrun abort` cancelled the dial in **35 ms** with exit 1, while
  `-pack-overrun report` let the same dial succeed (`overruns=1`). Default `-pack-mode skip`
  downloaded **0** packs. See "Resource-pack prefetch".
- **Semantic packet coverage (`PROTO-005`, measured 2026-11-05):** `cmd/xvrelay/semantic_coverage_test.go`
  drives the real `resolveProto()` codecs offline with packets built from real registry IDs. Result:
  **10 stack-carrying families (8 H2C + 2 C2H)** are remapped by `1001`/`2168`/`2169` in both directions, the
  **`ItemRegistry`** table emits `1933`/`1976`/`1976` entries, `plain New()` leaves all 10
  untouched, and the `2193` identity codec keeps the native `882` apple ID. `CraftingData` keeps
  **8 of 11** recipe slices (the two chemistry slices and `MaterialReducers` are dropped);
  `ItemStackRequest`/`ItemStackResponse` carry **0** item runtime IDs. Narrow packed-ID cases
  (`LevelEvent` legacy item particle, `ActorEvent` feed) are mapped `882 → 878`. Biome schemas,
  generic entity metadata, spawn-particle payloads, block-entity NBT and actor identifiers are
  forwarded unchanged with **0** item IDs. See "Semantic packet coverage".
- **NetherNet ingress (`CONN-002`, measured 2026-11-05):** `-listen-nethernet` switches the
  client-facing listener from RakNet to NetherNet/WebRTC. `cmd/xvrelay/nethernet_ingress_test.go`
  runs a **full loopback** — two real `lansignal.Signaling` instances, real LAN discovery, real
  ICE/DTLS/SCTP, real `CONNECTREQUEST` → `CONNECTRESPONSE`, Minecraft Login, `StartGame`, and a
  `Text` packet that crosses the WebRTC data channels — in ~2 s, 3/3 consecutive runs.
  `internal/lansignal/pong_test.go` pins that a `CONNECTREQUEST` sender is routable for the answer
  and that gophertunnel's MCPE pong string is converted to binary `ServerData` (the LAN world card
  decoded as `Minecraft Server` / `Gophertunnel` in the loopback log). See "NetherNet ingress".
- **Live two-machine LAN join (measured 2026-11-05):** a real LAN world (`My World` /
  `Datkiri001`, `192.168.1.119:7551`, protocol `2193`, `network_id=15619059520673756992`) ran on
  a **different machine**. The relay ran with `-listen-nethernet` and advertised its own world
  card on UDP 7551; `cmd/selfcheck -lan-join` discovered that card and joined over
  NetherNet/WebRTC, exactly like a game client picking a LAN world. **13/13 sessions** connected,
  dialled the world and spawned (`client connected` = `dial world OK` = `client has spawned` =
  13). Native `2193`: `1251` packets / `921` chunks / `2076` items / `registry=true` /
  `soak_complete` / `OK=true`. `-reconnect 3` → **4/4** `OK=true`. Sequential
  `1001`/`2168`/`2169` → **3/3** `OK=true` (`1201/941/953` packets, `1933/1976/1976` items).
  Relay log after the two fixes below: **`level=ERROR` 0, `dropped 1 packet` 0,
  `non-offer signal` 0**, and `relay write end (destination closed)` 5 times instead of the
  previous WARN storm. See "Live LAN join and the two NetherNet fixes".
- **Live GUI-client interaction translation (measured 2026-11-05):** a real Minecraft GUI client
  (`ILwHee`, protocol `1001`, `1.26.32`) joined a `2193` LAN world through the relay on
  `0.0.0.0:19164` and stayed 6 minutes. Its relay log exposed two silent C→H defects (hashed
  `BlockRuntimeID` transactions dropped at read time, and 130-vs-131 `ActorFlags` bitsets rejected
  at host write) and, after a human re-test, an H→C defect (hashed `UpdateBlock` IDs corrupted by
  the client codec). All three are fixed at the root cause and covered by offline tests plus
  `selfcheck -interactions`. Re-verified with the rebuilt binary: **8/8 sessions** (all four
  protocols + `-reconnect 3`), `level=ERROR` **0**, `dropped 1 packet` **0**,
  `bitset size mismatch` **0**, `client codec returned no packets` **0**, C→H tally `skipped=0`
  with `InventoryTransaction=2` and `ClientMovementPredictionSync=3` per session. See
  "GUI interaction translation (C2H)" and "GUI block-render translation (H→C)".
- **Live:** a real 1.26.51 client spawned and rendered terrain (grass, TNT, chest, player model)
  through a 1.26.33 host. That is one path, not all 16.
- **Not verified:** real Minecraft sessions for every pair, add-ons, required/encrypted resource
  packs, long play sessions, and anything the matrix does not name. Semantic payloads are now
  **measured** rather than lumped together: biome schemas, generic entity metadata,
  `SpawnParticleEffect` payloads, block-entity NBT and actor identifiers are forwarded unchanged;
  only the narrow packed-ID cases named in "Semantic packet coverage" are rewritten. The tests
  prove the invariants they check; they do not promise full gameplay compatibility.

## Verification ledger (2026-11-05)

Each change below was pushed as its own commit. Every listed CI run is `completed/success` on all
four jobs (`test (windows)` plus `build` on ubuntu/macos/windows). This table is the traceability
index; the detailed numbers and boundaries live in the linked sections above.

| Task | Change | Commit / CI | Key measurement |
| --- | --- | --- | --- |
| #19 | Live wire item census + host-1001 `CreativeContent` fix | `f903490` / `41968566411` | BDS 1.26.33.1, 4/4 protocols: `5122/5123/5123/5621` stacks at commit time (re-measured after #26: `5118/5121/5120/5620`), `lost=0 unknown=0 ok=true` on all four; found and fixed 5 unmapped host-1001 creative IDs |
| #20 | Hot-path benchmarks (`RELAY-001`) | `b9738da` / `41970545529` | `ns/op`, `B/op`, `allocs/op` for codec / item / chunk paths; `TestBenchFixtures` makes the fixtures fail CI if they ever stop parsing |
| #21 | Concurrency / reconnect / soak (`CONN-004`) | `5e445b7` / `42014656107` | 8-session loopback isolation, `-reconnect 3` 4/4, 3 concurrent clients 3/3, 25 s soak, `-race` clean on the offline harness and the live relay |
| #22 | Resource-pack prefetch + per-dial cost guard (`CONN-005`) | `7ba352d` / `42018501074` | host size lie `594 B declared` vs `734 B real`; prefetch 1 pack in `7.97 s`; budget abort in `35 ms` vs `report` with `overruns=1`; default skip downloads 0 |
| #23 | Semantic packet coverage audit (`PROTO-005`) | `400932c` / `42022254603` | **10** item-stack families + `ItemRegistry` remapped; `CraftingData` keeps **8 of 11** recipe slices; 5 payload families forwarded unchanged; `ItemStackRequest/Response` carry **0** runtime IDs |
| #24 | NetherNet / WebRTC LAN ingress (`CONN-002`) | `b752d5d` / `42028122424` | full loopback: LAN discovery, `CONNECTREQUEST` → `CONNECTRESPONSE`, ICE/DTLS/SCTP, Login, `StartGame`, `Text` round trip; **3/3** runs at ~2 s each |
| #26 | Census extractor covers all 8 H2C families + direction audit of the 10 codec families | `58691e0` / `42030933432` | `stacksFrom()` now handles **8/8 H2C** families; the other 2 are **C2H** and provably cannot reach a client. Re-measured 4 protocols `5118/5121/5120/5620`, `lost=0 unknown=0 ok=true`; `AddPlayer` / `MobArmourEquipment` never occur in the 1-player lab, so the wider extractor does not inflate the count |
| #27 | Live two-machine LAN join with `selfcheck -lan-join` + two NetherNet fixes | `b0a3fe3` / `42037071018` | Real LAN world on another machine (`192.168.1.119:7551`, `My World`, proto `2193`): **13/13** sessions connected / dialled / spawned; `level=ERROR` **0** (was 8 `non-offer signal`), `dropped 1 packet` **0** (was 592), `relay write end (destination closed)` 5. `-reconnect 3` → 4/4 OK; sequential `1001`/`2168`/`2169` → 3/3 OK. Full `go test -race ./...` clean. Measured upstream constraint: the LAN host accepts only one active NetherNet connection at a time |
| #28–#32 | GUI interaction translation (C2H): hashed `UseItem` IDs, no double-map, 130→131 prediction-sync bitset, `selfcheck -interactions` | `c36079c` / `42048437016` | Real GUI client log (`ILwHee`, `1001` → `2193`, 6 min): 13 `bitset size mismatch` drops → **0**. Re-verified **8/8** sessions (four protocols + `-reconnect 3`), `level=ERROR` **0**, `dropped 1 packet` **0**, `client codec returned no packets` **0**, every C→H tally `skipped=0` with `InventoryTransaction=2` + `ClientMovementPredictionSync=3` + 8 other families. Offline **33/33** codec×family no-drop cases + **3/3** hashed `MobEquipment` value checks. Full `go test -race ./...` clean (also fixed a real `*net.UDPAddr` data race in `TestNetherNetIngressLoopback`) |
| #33–#36 | GUI block-render translation (H→C): hashed `StateHash` IDs corrupted by the client codec | `e950d46` / `42060328231` | Measured stone hash `0x80310e21` → `0x3326` on `1001`, `0x353d` on `2168`/`2169` for `UpdateBlock`, `UpdateBlockSynced`, `UpdateSubChunkBlocks`, `LevelEvent`, `LevelSoundEvent` and nested `ItemStack.BlockRuntimeID`. `scrubHashedBlockIDs` + hashed-aware `adapterMapsBlocks` + **keyed** (not positional) restore after measuring that creative/recipe filtering corrupted 1812/1933 surviving hashes. Offline **39/39** (3 protocols × 13 H→C families) + gate/restore/adapter/alignment tests, creative 2076→1933/1976/1976 with 0 wrong hashes, recipes 8→7. Live **8/8** sessions against the real LAN world: `level=ERROR` 0, `dropped 1 packet` 0, `client codec returned no packets` 0, `bitset size mismatch` 0, unmatched restore 0, all tallies `skipped=0`. Full `go test -race ./...` clean |
| #40–#41 | 1.26.60 / protocol 2225 support (native registry upgrade) | *local working tree, not yet committed / no CI run* | `gophertunnel-2225` fork + `go-multiversion 2026-11-07` + `go-nethernet v1.0.26`. Native 2225: **23960** hashed states, **2080** items, `air=18894`. `cmd/itemaudit` measured `lost=147/104/104/4/0` for `1001/2168/2169/2193/2225`, `wrong_id=0`; the 4 lost items are the 2225 additions. Fixed 3 real regressions: `identityDialer` shim (NetherNet loopback **0.63 s**), wrapped-packet `GameVersion` override, and `-client-proto auto` dropping 2193 clients. Full `go build`/`go vet`/`go test -buildvcs=false ./...` green. **Live BDS 1.26.60.6 (2026-11-10):** host 2225 × clients `1001/2168/2169/2193/2225` → **5/5 spawned** (`items=1933/1976/1976/2076/2080`, `registry=true`, `OK=true`); `clientclone` census `lost=0 unknown=0` for `1001/2193/2225`; reverse direction client 2225 → host 1001 → 2/2 spawned, census `lost=0 unknown=0`. Relay #1 8/8 sessions, relay #2 2/2, 0 code-level ERROR. See [Live 1.26.60 session](#live-1260-session-2026-11-10) |

Only #19, the live parts of #21, #22 and #26 needed the BDS lab; #20, #23, #24 and the #21
loopback harness are fully offline. #27 and #28–#32 were measured against a real LAN world on
another machine (NetherNet and RakNet ingress respectively), not the BDS lab. CI runs `go build`, `go vet` and `go test ./...` (including all new
offline harnesses) but deliberately does **not** run benchmarks or the four opt-in tests gated by
`XVER_MATRIX_REPORT` / `XVER_TERRAIN_CAPTURE` / captured payloads. A full
`CGO_ENABLED=1 go test -race -buildvcs=false ./... -count=1` also passes locally on all six
packages (2026-11-05); race coverage is therefore not limited to the three targeted suites.
`dist/` is ignored, so the repo carries no generated evidence files. The BDS lab is restored to
`transport=nethernet` after every live test.

## Limitations

- **The client must be signed into Xbox Live.** The vendored `2225` fork does not rescue an empty
  `DisplayName`, so an offline client is rejected at login with
  `DisplayName must not be empty`. A real Microsoft account is required on the client side.
- **Real GUI game-client interaction is still user-side verification.** `cmd/selfcheck -interactions`
  is headless: it sends the same 15 C→H packet families a GUI player uses (place/click blocks,
  spawn eggs, hotbar, entity interact) and pins that none is dropped or mis-mapped, but it does not
  render an inventory or move a real avatar. The H→C block-render fix is pinned by offline codec
  tests (**39/39**) plus the creative/recipe alignment regressions (2076→1933/1976/1976 with 0
  wrong hashes), not by a human watching a placed block turn into the right block. The 6-minute
  GUI session that exposed the C→H defects (`ILwHee`, `1001` → `2193`) and the later "render block
  placed/broken" report are measured; a human re-test of every interaction in the real client is
  the remaining manual step. See "GUI interaction translation (C2H)" and "GUI block-render
  translation (H→C)".
- **Windows launch trap (measured, not a code bug):** `Start-Process -FilePath dist/xvrelay`
  resolves to `dist/xvrelay.exe`. If an older `dist/xvrelay.exe` is left beside a freshly built
  extensionless `dist/xvrelay`, the relay silently runs the stale binary and reproduces old bugs
  (13 `bitset size mismatch` drops, missing `InventoryTransaction`). Build/overwrite **both**
  names from the same source, or always pass the explicit `.exe` path, and verify with
  `sha256sum` (both were `6194977…` after the fix).
- **One active upstream connection per LAN world (measured, upstream constraint).** With
  `-listen-nethernet` the relay dials one NetherNet connection into the LAN world **per client
  session**. A real LAN world hosted by a game client accepts only one active connection at a
  time: 2 concurrent `selfcheck -lan-join` clients → 1 succeeded / 1 disconnected after the host
  closed SCTP; 3 concurrent clients → 2 dropped the same way. All sequential sessions pass
  (13/13 connected, dialled and spawned). Single-client use — the intended manual-test scenario —
  is stable. See "Live LAN join and the two NetherNet fixes".
- **Same-wire sessions were broken until 2026-11-05 — now fixed.** A `1001` client into a `1001`
  BDS host used to log `dial world OK hostProto=1001 clientProto=1001` and then go silent for ~41 s
  before disconnecting itself (`StartGame to the client failed ... context canceled`,
  `clientID113=false`). Root cause: `GameData.Items` was only replaced when the client and host
  protocols **differed**, so a same-wire `1001` client inherited the host's 1933-entry table — but
  the `1001` codec is registry-aware and `ConvertFromLatest` **silently drops** any `ItemRegistry`
  that is not the native 2193 table. The client received no item table and never sent
  `RequestChunkRadius` / `SetLocalPlayerAsInitialised`. `-verify` was ruled out (the failure also
  occurred without it), and a direct BDS dial spawned fine, so the wire was never the problem.
  The fix runs `gameDataItemsFor()` for **every** session; `TestSameWireGameDataItemsNeverDropped`
  pins the invariant. Live re-test with the fixed binary: `ItemRegistry replaced ...
  items=2076 hostItems=1933` → `client sent id=69` → `★ client has spawned into the world`,
  921 LevelChunks, `registry=true`, exit 0.
- **1.20.x live gaps (honest, 2026-12):** live `ContainerOpen` confirmation
  needs a RakNet-capable BDS 1.26.60 — the locally installed 1.26.60.6 build
  is NetherNet-only (`transport=nethernet` is the only supported transport in
  that build), and LAN discovery over UDP 7551 does not reliably find a
  same-machine NetherNet BDS. The reverse 589 smoke (BDS 1.20.0.01 on
  RakNet) and verbose content-log triage (texture / Molang / sound /
  missing-icon reports) are likewise still open. The 671
  `TriggerType`/`ClientPrediction` wire fix and the deterministic offline
  XUID are unit-tested (`codec_test.go`, `proto120_test.go`) but not yet
  live-confirmed end-to-end.
- **Terrain, block updates, clicked-block IDs, the advertised item registry and item IDs inside
  gameplay packets** are translated for the registry-aware families
  (`589`–`671`, `685`–`975`, `1001`/`2168`/`2169`/`2193`); the counts and
  live-vs-offline boundaries below were measured first on
  `1001`/`2168`/`2169`/`2193` and are **not** automatically extended to
  1.20.x by that measurement.
  Measured by `semantic_coverage_test.go`: item IDs are remapped in **10 stack-carrying packet
  families** plus the `ItemRegistry` table; recipes are **partially** remapped — `CraftingData`
  keeps 8 of 11 slices, dropping the two Education-Edition chemistry slices and `MaterialReducers`
  (the `2193` identity path keeps all 11). Biome definitions, generic entity metadata,
  `SpawnParticleEffect`, block-entity NBT, `AvailableActorIdentifiers` and arbitrary add-on
  payload semantics are **not** re-mapped: the self-check counts those families but does not
  translate their contents. Exceptions are narrow and measured: a packed item ID in `LevelEvent`'s
  legacy particle event and `ActorEvent`'s feed event, plus block runtime IDs in `LevelEvent`
  destroy/crack particles, `LevelSoundEvent`, `AddActor` falling-block metadata and the
  `UpdateBlock*` family. See "Semantic packet coverage".
- **Gameplay item IDs are live-verified at the wire level, not visually.** `2168`/`2169` previously
  used plain `v1_26_45.New()` codecs with no item mapper, so an `InventoryContent` packet kept the
  host's IDs. They now default to `NewWithRegistries` fed the native `2193` table; a plain codec
  passes a 2076-entry `ItemRegistry` through unchanged while the registry-aware one emits 1976. The
  mapping is asserted offline in `item_gameplay_test.go` (both directions, a six-packet smoke
  subset, no drops, non-native input dropped); `-map-gameplay-items=false` bisects it.
  `cmd/itemaudit` logs **by name** exactly which items become AIR per protocol
  (143 / 100 / 100 / 0).   `cmd/clientclone`
  goes further: it decodes every item stack in the **8 host→client packet families** and resolves
  each ID against that client's own table — all four protocols decoded >5,000 named stacks from a
  live BDS with `lost=0 unknown=0` (see "Live item census" below). The remaining 2 families are
  **client→host** and cannot be seen by a client-side census; they are measured relay-side by
  `semantic_coverage_test.go`. In this one-player lab only 5–6 of the 8 H2C families actually
  occur, so the count is still a lower bound. The honest boundary remains: this is a codec-level
  client that decodes stacks, not a game client rendering an inventory UI.
- **Item runtime IDs are int16 on the wire.** `protocol.ItemInstance` writes `NetworkID` with
  `Int16`: an out-of-range probe `900001` decodes as `-17503` even through the identity `2193`
  codec, while in-range unknown IDs (`20000`) survive unchanged. Custom/add-on item IDs outside
  `[-32768, 32767]` therefore cannot survive the wire at all, independently of the relay.
  `cmd/itemaudit` logs this case separately (`WIRE_INT16_TRUNCATION`) so it is not mistaken for
  a missing item.
- **Listener-side `shieldID` was silently wrong until 2026-11-05 — now fixed.** Protocol adapters
  append an 8-byte `BlockingTick` to every item stack whose `NetworkID == ShieldID()`. A
  listener-side `Conn` never receives an `ItemRegistry` from upstream — the relay raw-forwards it
  as a `packet.Unknown` — so it encoded items with `shieldID=0` while the client decoded with the
  shield ID from the table it received. Native 2193 is `358`, target 1001 is `387`, so seeding from
  `GameData.Items` (the native table) is wrong too. The relay now calls
  `Conn.SetShieldID(clientShieldID(...))` before `StartGame`, and `verifyRoundTrip()` uses the
  same target shield instead of hard-coding `0`. Measured with `cmd/clientclone` on a real BDS:
  before `decode_errors=2` / `packets_total=882` (CreativeContent + CraftingData dropped with
  `EOF`), after `decode_errors=0` / `packets_total=1252`. See the terminal-client section below.
- **Ingress supports RakNet (default) and NetherNet (`-listen-nethernet`).** Without the flag,
  clients reach the relay over RakNet; NetherNet is used for LAN discovery (UDP 7551) and, by
  default, for dialling the host (`DialContextNetwork(... minecraft.NetherNet{...})`). With the
  flag, the relay also **accepts** NetherNet clients: the same `lansignal.Signaling` backs both the
  host dial and the incoming listener. `-host-raknet` replaces the host leg with a plain RakNet
  dial for a BDS configured with `transport=raknet`. This ingress capability does **not** change
  the separate host-side boundary below: a BDS with `transport=nethernet` still does not answer
  our outbound dial, so `-host-raknet` remains the measured workaround.
- **Resource-pack prefetch is opt-in, not disabled.** The old hardcoded `if false` before
  `prefetchHostPacks` is gone. `-pack-prefetch` plus `-pack-mode download|limit` runs one extra host
  dial before the listener so even the first client gets the map's packs. Default is
  `-pack-mode skip` with prefetch off — byte-for-byte the previous behaviour. A per-dial guard
  bounds the cost and aborts on a lying host; see "Resource-pack prefetch". Hosts were observed
  misreporting pack sizes (594 B declared / 734 B real on this lab's minimal pack), which is
  exactly what the guard detects.
- **Custom block states** are only handled when they carry explicit typed state properties with
  hashing enabled; runtime-ID ordering of a custom palette is rejected rather than guessed.
- **Protocol IDs are not a promise.** Two builds can share `2193` and still differ in registry
  contents. Snapshots are pinned per protocol, and previews/future builds are unsupported until
  re-pinned. There is **no oracle/protocol ID for 1.20.100** (`686` belongs to
  1.21.2–1.21.3; `554`/`557` are sound IDs) — never invent an ID for it.
  `selfcheck -proto` stops at `748` (`748|766|827|844|898|924|944|975|1001|2168|2169|2193|2225`);
  use `clientclone -proto 589..671` for 1.20.x clients.
- **This is a LAN-world relay.** Realms, cloud sessions, NAT traversal and matchmaking are out of scope.
- **Partially measured, still open** (2026-11-05):
  - `CONN-002` — **implemented and loopback-measured** (2026-11-05). `-listen-nethernet` accepts
    NetherNet clients via `minecraft.ListenConfig.ListenNetwork(minecraft.NetherNet{...})`; the
    vendored `go-nethernet` *does* ship a full `Listener` + `Signaling` server, contrary to the
    earlier assumption. Measured: real WebRTC/ICE/DTLS/SCTP loopback, real LAN discovery on UDP
    7551, `CONNECTREQUEST` → `CONNECTRESPONSE`, Login, `StartGame`, and a `Text` packet round trip
    (`cmd/xvrelay/nethernet_ingress_test.go`, 3/3 runs). Still **not** verified: a real Minecraft
    game client joining through the LAN list, NetherNet ingress across two physical machines, and
    Xbox Live identity assertions — `AllowAnonymous: true` is set, so offers without an
    `a=identity` assertion are accepted. The older `CONNECTREQUEST` → no `CONNECTRESPONSE` (25 s
    `context deadline exceeded`, `ServerData v5` 47-byte payload / `TransportLayer=2`) measurement
    was a **host-side** dial into a BDS with `transport=nethernet`; that boundary is unchanged.
  - `CONN-004` — short reconnect (`-reconnect 3`, 4/4 OK), 3-client concurrency (3/3 OK),
    `-race` on both the offline harness and the live relay (0 races), and a 25 s soak are now
    **measured** (see "Concurrency / lifecycle"). Still **not** run: a multi-client, hours-long
    soak; `heap_alloc` grows ~0.04 MB/s in steady state with `num_gc` flat, so a small
    retained-heap trend cannot be excluded. Host dials are also serialised by `hostProtoMu`.
  - `CONN-005` — the host-side prefetch and cost guard are **measured** (see "Resource-pack
    prefetch"): one minimal `.mcpack`, real-vs-declared size, budget abort and report, and a
    client that spawned with packs served. Still **not** tested: required / encrypted / addon
    packs, multi-pack stacks, and a real game client rendering the pack's textures. Note that
    `selfcheck`'s `ResourcePackStack/DataInfo/ChunkData` counters read **0/0/0 even with a pack** —
    login-phase pack packets are consumed internally by gophertunnel (`conn.spawn`), so those
    counters cannot observe the client-side pack download at all. That 0/0/0 is a measurement
    blind spot, not evidence that no pack was served.
  - `PROTO-005` — **measured, not open on coverage**: `semantic_coverage_test.go` pins that 10
    stack-carrying families + `ItemRegistry` are remapped, 8/11 `CraftingData` slices survive,
    two packed-ID particle/feed cases are mapped, and five semantic payload families are forwarded
    untouched (see "Semantic packet coverage"). Still **not** solved: biome schema *semantics*,
    general entity metadata / block-entity NBT translation, full particle payload semantics,
    add-on-defined items/behaviours, and a live census that observes all 10 families. The old
    "recipes / biomes / particles are not solved here" claim was too broad; the recipe loss is now
    measured precisely.
  - `RELAY-001` — per-operation `ns/op` / `B/op` / `allocs/op` are now **measured** for the codec,
    item-mapping and chunk-translation hot paths (see "Hot-path benchmarks"). Process-level CPU
    and end-to-end latency percentiles are still **not measured**: that metric is not portable
    across platforms, and a microbenchmark is not a substitute for a soak test.
  - `CONN-003` — the `ServerData` v5/v6/v7 parser is tested against malformed, truncated and
    trailing-byte payloads, but UDP discovery integration and stale-peer eviction are not.
  - The version→protocol table, block palette and item registry invariants, and the 16-pair wire
    matrix are covered offline. Do not read a missing row here as "verified".

## Layout

```
cmd/xvrelay/                 the relay: listener, dialer, spawn gate, translation wiring, bisect flags
cmd/xvrelay/audit.go         re-parse client-bound chunks, check state IDs against the target registry
cmd/xvrelay/host_recipes1001.go  recipe / creative-item / movement-bitset handling for 1001 hosts
cmd/xvrelay/host_creative1001_test.go  pins host-1001 creative IDs -> native 2225 IDs
cmd/xvrelay/item_gameplay_test.go  offline assertions for gameplay item-ID translation
cmd/xvrelay/block_translation.go  H2C palette translation + C2H interaction scrub / no-double-map / prediction-sync bitset resize + H2C hashed StateHash guard (scrubHashedBlockIDs with keyed restore, hashed-aware adapterMapsBlocks)
cmd/xvrelay/block_translation_test.go  offline C2H regression tests (hashed UseItem IDs, wrapper unwrap, 33 codec x family no-drop) + H2C hashed block-ID tests (3 protocols x 13 families, numeric gate, input restore, adapterMapsBlocks, creative/recipe alignment)
cmd/xvrelay/bench_test.go        hot-path benchmarks (codec / item / chunk) + fixture validity test
cmd/xvrelay/concurrency_test.go  8-session loopback concurrency / isolation / leak / race harness
cmd/xvrelay/packs.go        CONN-005 pack policy + per-dial guard + host-Protocol sniff wrapper
cmd/xvrelay/packs_test.go   policy / budget / real-size lie / overrun abort / skipped-pack tests
cmd/xvrelay/semantic_coverage_test.go  PROTO-005 measured item/particle/NBT family coverage (offline)
cmd/xvrelay/nethernet_ingress_test.go  CONN-002 full NetherNet/WebRTC ingress loopback (real ICE + Login + packet)
cmd/xvrelay/relay_deadconn_test.go  connDead() classifies a closed NetherNet/WebRTC destination via its context
cmd/itemaudit/              offline wire-level audit: logs exactly which items become AIR per protocol + JSON report
cmd/selfcheck/              independent headless Bedrock client: spawn, packet counters, assertions, JSON report; -lan-join joins over NetherNet LAN discovery; -interactions sends all 15 C2H gameplay families
cmd/clientclone/            terminal, command-driven Bedrock client (JSON-lines commands, live BDS/relay tests); full agent guide in docs/clientclone-agent-prompt.md
cmd/clientclone/behave.go   incoming packet handling, 20 Hz PlayerAuthInput loop, chunk queue, deterministic offline XUID
cmd/clientclone/commands.go the whole JSONL command schema (join/wait/chat/command/craft/click/attack/…)
cmd/clientclone/craft.go    ItemStackRequest builders for craft / creative / grid flows
cmd/clientclone/blockclick.go  openworkbench + real block clicks (TriggerType/ClientPrediction, held-item resolution)
cmd/clientclone/interact.go PlayerAction / UseItem / Interact / slot-request / hotbar / attack primitives
cmd/clientclone/console.go  optional BDS stdin-console bridge (-console-bridge) for staging items/blocks live
cmd/clientclone/items.go    live wire item census: extract all 8 H2C item-stack families, resolve IDs, ITEM_VISIBLE / ITEM_LOST / ITEM_UNKNOWN_ID
cmd/clientclone/scripts/    measured JSONL test scripts (join/craft/container/interaction suites, forward + reverse)
cmd/xvrelay/craft_split.go  Shift+Click bulk-craft split (685/1.20 have no NumberOfCrafts)
cmd/xvrelay/craft_expand.go craft-request expansion helpers
internal/blocktranslate/  block + item palette translation, pinned data, hash lookup; 1.20 registries in items.go/registry.go
internal/versioncodec/    legacy client-codec wrapper recovering StartGame-embedded item tables (incl. 589–671)
internal/lansignal/       NetherNet LAN discovery on UDP 7551 (world list, signalling address); also the Signaling backend for -listen-nethernet
internal/lansignal/pong_test.go  MCPE-pong -> binary ServerData conversion + CONNECTREQUEST/RESPONSE signalling round trip
internal/lansignal/ingress_test.go  Ingress() keeps outbound-dial signals away from the NetherNet listener
internal/mcport/          Minecraft port detection helpers
java/                     JVM port of the translation layer — status and scope in java/README.md
third_party/              pinned forks of go-nethernet (v1.0.26), gophertunnel (protocol 2225 native) and go-multiversion-sova (incl. the 1.20.x codecs 589–671)
docs/                     protocol matrix, block-translation design notes, research notes, 1.20 support plan + clientclone agent prompt
```

## Building and testing

Pure Go — no CGO, no C compiler, no external services. `CGO_ENABLED=0` is set by the `Makefile` and
matters on machines where a host gcc would otherwise be pulled in and fail on `sys/mman.h`.

On Windows, keep `dist/xvrelay` and `dist/xvrelay.exe` (and the same pair for `selfcheck`) built
from the **same** source: `Start-Process` / `CreateProcess` append `.exe` to an extensionless path,
so a stale `dist/xvrelay.exe` will be executed instead of a freshly rebuilt `dist/xvrelay`. Verify
with `sha256sum dist/xvrelay dist/xvrelay.exe` before restarting a live relay; see "Limitations".

```bash
make build     # host binary -> dist/xvrelay
make test      # go test ./...
make bench     # hot-path benchmarks -> dist/bench.txt (ns/op, B/op, allocs/op)
make vet
make selfcheck # headless self-check client -> dist/selfcheck
make itemaudit # offline invisible-item audit -> dist/itemaudit
make clientclone # terminal, command-driven headless client -> dist/clientclone
make release   # linux/amd64, linux/arm64, linux/arm, windows/amd64, darwin/amd64, darwin/arm64
```

Without `make`:

```bash
export CGO_ENABLED=0
go build -buildvcs=false -trimpath -o dist/xvrelay ./cmd/xvrelay
go vet ./...
go test ./...
```

The concurrency harness can additionally be run under the race detector. This is the one command
that needs CGO and a C compiler (it is not part of `make test`):

```bash
CGO_ENABLED=1 go test -race -buildvcs=false ./cmd/xvrelay -run TestConcurrent -count=1
```

The NetherNet ingress test opens real loopback UDP/WebRTC sockets but needs no BDS, no game client
and no Xbox service. Set `XVER_NNET_DEBUG=1` for the full ICE/Login trace when diagnosing it:

```bash
CGO_ENABLED=0 go test -buildvcs=false ./cmd/xvrelay -run TestNetherNetIngressLoopback -count=1 -v
CGO_ENABLED=0 go test -buildvcs=false ./internal/lansignal -run 'TestPongData|TestSignalingRoundTrips' -v
```

`-buildvcs=false` matters when this tree sits inside another git work tree.

Stamp a version at build time (otherwise `-version` prints `dev`, which is the honest answer for a
working tree):

```bash
go build -trimpath -ldflags "-s -w -X main.buildVersion=1.0.0" -o dist/xvrelay ./cmd/xvrelay
./dist/xvrelay -version     # xvrelay 1.0.0
```

The compatibility matrix test is opt-in and writes a report:

```bash
make matrix        # or: XVER_MATRIX_REPORT=dist/matrix.json go test ./cmd/xvrelay -run TestProtocolCompatibilityMatrix -v
```

A relative report path is resolved against the module root (not the package directory the Go
toolchain runs the test in) and its parent directory is created if missing, so this works in a fresh
clone where `dist/` does not exist yet. The test **skips** when `XVER_MATRIX_REPORT` is unset, so a
plain `go test ./...` does not run it — silence there is not a pass.

### Hot-path benchmarks (`RELAY-001`)

`cmd/xvrelay/bench_test.go` times the three paths the relay actually spends time on — codec
conversion, item mapping and chunk translation — using the **real pinned registries** and **real
packet shapes**, entirely offline (no BDS, no listener, no network). The codecs are the same
adapters `resolveProto` / `registryAwareCodec` return, driven with a nil `*minecraft.Conn`, which is
exactly the offline path `clientVersionProtocol` takes. `TestBenchFixtures` also runs under a plain
`go test ./...`, so a fixture that stops parsing fails CI instead of silently producing a fast,
meaningless benchmark.

```bash
make bench     # or, without make:
CGO_ENABLED=0 go test -buildvcs=false ./cmd/xvrelay -run '^$' -bench . -benchmem -benchtime=200ms -count=3
```

Measured 2026-11-05: `windows/amd64`, Go 1.26.2, Intel Core i5-12450H, `CGO_ENABLED=0`,
`-benchtime=200ms -count=3`. Values are the **median of the three runs**; raw output is written to
`dist/bench.txt`. `ns/op` is one packet (or one operation), and `B/op` / `allocs/op` come from
`-benchmem`. Fixture sizes: `InventoryContent` = 36 slots, `CreativeContent` = 2076 native entries,
sub-chunk = v8 / 1 layer / 4 bits per block / 2048 packed bytes / 16-entry palette.

| Path / case | ns/op | B/op | allocs/op |
| --- | --- | --- | --- |
| `InventoryContent` → `ConvertFromLatest` (H→C), `1001` registry | 2521 | 3416 | 6 |
| `InventoryContent` → `ConvertFromLatest`, `2168` registry | 2785 | 3408 | 6 |
| `InventoryContent` → `ConvertFromLatest`, `2169` registry | 2451 | 3392 | 5 |
| `InventoryContent` → `ConvertFromLatest`, `1001` wire-only | 75 | 72 | 4 |
| `InventoryContent` → `ConvertFromLatest`, `2169` wire-only | 54 | 48 | 3 |
| `InventoryContent` → `ConvertFromLatest`, `2193` identity | 15 | 16 | 1 |
| `InventoryContent` → `ConvertToLatest` (C→H), `1001` registry | 2433 | 3360 | 3 |
| `InventoryContent` → `ConvertToLatest`, `2168` registry | 2419 | 3360 | 3 |
| `InventoryContent` → `ConvertToLatest`, `2169` registry | 2422 | 3360 | 3 |
| `InventoryContent` → `ConvertToLatest`, `1001` wire-only | 16 | 16 | 1 |
| `InventoryContent` → `ConvertToLatest`, `2193` identity | 15 | 16 | 1 |
| `CreativeContent` (2076 items) → `ConvertFromLatest`, `1001` registry | 100066 | 205032 | 7 |
| `CreativeContent` → `ConvertFromLatest`, `2168` registry | 103307 | 205024 | 7 |
| `CreativeContent` → `ConvertFromLatest`, `2169` registry | 103246 | 205008 | 6 |
| `CreativeContent` → `ConvertFromLatest`, `2169` wire-only | 55 | 48 | 3 |
| `CreativeContent` → `ConvertFromLatest`, `2193` identity | 15 | 16 | 1 |
| `mapHostCreative1001` (host-1001 ID fix, 1933 entries) | 151279 | 407024 | 22 |
| item index build (`2193`, 2076 entries) | 76913 | 218528 | 20 |
| `blocktranslate.New(1001→2193)` — once per session | 659506 | 609048 | 149 |
| `Mapper.Map` — single block ID lookup | 4.43 | 0 | 0 |
| `LevelChunk` (inline v8 sub-chunk) translate | 1108 | 4864 | 7 |
| `SubChunk` translate (+ v8→v9 upgrade) | 1215 | 5472 | 8 |
| `UpdateBlock` translate | 33.86 | 40 | 2 |

What the numbers mean: registry-aware conversion costs roughly **160–190×** the identity wire
path (2.4–2.8 µs vs 15 ns), but is still well under 3 µs per 36-slot inventory packet. The
expensive part of a spawn is the one-off full `CreativeContent` remap (~100 µs / 205 KB) and the
`host1001Protocol` creative fix (~151 µs / 407 KB); both happen once, not per tick. The block
mapper build (~660 µs / 609 KB) is likewise once per session, which is why `proto1001` /
`proto2168` / `proto2169` cache it behind `sync.Once`; steady-state chunk translation is ~1.1–1.2 µs
per 2 KB sub-chunk.

Honest boundary: these are **microbenchmarks on synthetic-but-parseable payloads**, not process-level
CPU profiling and not end-to-end latency percentiles. `RELAY-001` now has per-operation numbers
instead of "not measured", but the process-level claim remains deliberately out of scope (it is not
portable across platforms) and a soak test is still needed for tail latency.

### Resource-pack prefetch (`CONN-005`)

The old hardcoded `if false` before `prefetchHostPacks` is gone. Prefetch is now **opt-in** and
guarded, because a host that misreports pack sizes can otherwise hang the dial: `resource.Read()`
failing on a weird manifest version returns early without decrementing `packAmount`, so
`expect(IDResourcePackStack)` never completes and `DialContext` waits out `-dial-timeout`.

```bash
# default: no packs downloaded, no prefetch (previous behaviour)
./dist/xvrelay -host-raknet 127.0.0.1:19132 -host-proto 1001 -listen 127.0.0.1:19164

# bounded prefetch: first client also gets the map's pack
./dist/xvrelay -host-raknet 127.0.0.1:19132 -host-proto 1001 \
  -listen 127.0.0.1:19164 -pack-mode limit -pack-max-mb 8 \
  -pack-budget-mb 32 -pack-overrun abort -pack-prefetch
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-pack-mode` | `skip` | `skip` = refuse every pack; `download` = take all; `limit` = only packs whose **declared** size ≤ `-pack-max-mb` |
| `-pack-max-mb` | `8` | per-pack declared-size ceiling in `limit` mode (`0` = no ceiling) |
| `-pack-budget-mb` | `32` | hard ceiling on total accounted pack bytes **per dial** (`0` = unlimited) |
| `-pack-overrun` | `abort` | `abort` = cancel the host dial; `report` = log and keep downloading |
| `-pack-prefetch` | `false` | one extra host dial before the listener (no-op unless mode is `download`/`limit`) |

How the guard works, with the measured seams in the vendored gophertunnel fork (now 2225-native):

1. `packet.go:74` calls `conn.proto.ConvertToLatest(pk, conn)` for every decoded packet,
   **before** `handlePacket()`. `packSniffProtocol` wraps the host codec there, so it sees
   `ResourcePacksInfo` / `ResourcePackDataInfo` already decoded and cross-version converted.
2. `DownloadResourcePack` has no size argument; the advert table populated in step 1 is what
   lets `decide()` apply `-pack-max-mb` and `-pack-budget-mb` from **declared** sizes.
3. `ResourcePackDataInfo` arrives before the first `ResourcePackChunkRequest` is even sent
   (`conn.go:1313` starts that goroutine after `handleResourcePackDataInfo` returns). It carries
   the **real** compressed size. The guard reconciles the accounted cost, logs a lie, and — if a
   ceiling is now broken — cancels the dial context. `DialContext`'s select has
   `case <-ctx.Done()`, so the wait on spawn ends immediately instead of hanging.
4. DataInfo for a pack that was **not** approved is ignored; those packs consume no bytes.

Live BDS 1.26.33.1 measurement (2026-11-05, `transport=raknet`, one minimal `.mcpack` with UUID
`9f1b0c2e-…`, 674-byte archive):

| Case | Result |
| --- | --- |
| `-pack-mode limit -pack-prefetch` | `advertised=1 (594 B) downloaded=1 skipped=0 size_lies=1 real=734 B accounted=734 B`; prefetch stored **1 pack** in **7.97 s**; relay logged `serving the host's packs to the client count=1`; `selfcheck` `OK=true` (1161 packets, 921 chunks, `registry=true`) |
| `-pack-budget-mb 0.0006 -pack-overrun abort` (629 B, between 594 and 734) | `real accounted total 734 B > -pack-budget-mb 629 B` → dial cancelled in **35 ms**, exit **1**, no hang |
| same budget, `-pack-overrun report` | `overruns=1 policy=report size_lies=1`, `PROBE SUCCEEDED`, exit **0** |
| default `-pack-mode skip` | `downloaded=0 skipped=1 accounted=0 B`, `PROBE SUCCEEDED`, exit **0** |

Honest boundaries: (1) `selfcheck`'s `ResourcePackStack/DataInfo/ChunkData` counters stay
**0/0/0 even with a pack**, because login-phase pack packets are consumed internally by
gophertunnel's `conn.spawn` and never surface on `ReadPacket()` — they cannot prove or disprove
the client-side download. The client-side evidence here is the relay's `FetchResourcePacks` log
plus a successful spawn, not a rendered texture. (2) Only one small, unencrypted, non-required
pack was tested; required/encrypted/addon packs, multi-pack stacks and cache-only packs are not.
(3) `-pack-overrun abort` cancels the dial context; gophertunnel's `DialContext` does not close
the underlying connection on that path, so a host-side goroutine may linger until the transport
disconnects — the same behaviour as the pre-existing `-dial-timeout` path.

### NetherNet ingress (`CONN-002`)

The old note said "NetherNet ingress is not implemented". That confused **two different
directions**. The unimplemented/absent part was always the **host-side** leg: dialling a BDS with
`transport=nethernet` sends `CONNECTREQUEST` and never gets `CONNECTRESPONSE` (25 s timeout). The
**client-facing** leg is a separate question, and the answer is that the vendored libraries already
provide everything needed:

| Piece | Where | What it does |
| --- | --- | --- |
| `nethernet.Signaling` | `third_party/go-nethernet/signal.go` | `Signal` / `Notify` / `Credentials` / `NetworkID` / `PongData` / `Context` |
| `nethernet.ListenConfig.Listen(signaling)` | `third_party/go-nethernet/listener.go` | receives `CONNECTREQUEST` offers, emits `CONNECTRESPONSE`, runs ICE/DTLS/SCTP, `Accept()` returns `net.Conn` |
| `discovery.Listener` | `third_party/go-nethernet/discovery/listener.go` | LAN signalling over UDP 7551 |
| `minecraft.NetherNet.Listen` | `third_party/gophertunnel-2225/minecraft/nethernet.go` | adapts the above to `minecraft.Network` |
| `minecraft.ListenConfig.ListenNetwork` | `third_party/gophertunnel-2225/minecraft/listener.go` | wraps it in the standard `Listener` whose `Accept()` yields `*minecraft.Conn` |

`internal/lansignal.Signaling` already implements `nethernet.Signaling` (it was written to
*discover* LAN worlds and *dial* the host). A single instance can be both halves of a connection:
its `NetworkID()` identifies the relay to clients, `Signal()` routes answers back by peer network
ID, and `Notify()` fans incoming signals out to the inbound listener. So `-listen-nethernet`
reuses the existing `ls` instead of opening a second signalling stack:

```go
listener, err = listenCfg.ListenNetwork(minecraft.NetherNet{
    Signaling: ls.Ingress(), // filtered view: see "Live LAN join and the two NetherNet fixes"
    ListenConfig: nethernet.ListenConfig{AllowAnonymous: true, Log: nnLog},
    Log: nnLog,
}, ls.NetworkID())
```

Everything downstream of `Accept()` is unchanged — it still receives `*minecraft.Conn`, so the
spawn gate, codec wiring and host dial are transport-agnostic. `AllowAnonymous: true` is required
because LAN / self-signed clients send no `a=identity` assertion in their offer; the Minecraft
layer already has `AuthenticationDisabled: true`.

Two supporting fixes were needed in `internal/lansignal`:

| Fix | Why |
| --- | --- |
| `MessagePacket` now calls `record(senderID, addr, nil)` before `deliver()` | `Signal()` resolves a peer by network ID. A client that only ever sent `CONNECTREQUEST` (never a LAN `RequestPacket`) was previously unroutable → `no address known for network ID`. |
| `PongData()` converts a `MCPE;...;` pong string to binary `ServerData` | gophertunnel's listener calls `PongData` every 4 s with a RakNet pong **string**, but a LAN `ResponsePacket` carries **binary** `ServerData`. Without conversion the world card is undecodable. Binary input is still passed through unchanged. |
| `Listen()` allocates network IDs through a process-wide monotonic `atomic.Uint64` seed | `time.Now().UnixNano()` is coarse on Windows: two rapid `Listen()` calls (relay + loopback peer) could receive the **same** network ID, after which each peer discarded the other's packets as "our own broadcast" and `Signal()` could never route the answer back. `pong_test.go` pins 8 rapid instances to distinct IDs. |
| `Ingress()` gives the listener a filtered `Signaling` view; `Signal()` records every OFFER target as a dial target | One `ls` backs **both** the outbound host dial and the inbound listener. `deliver()` broadcasts every received signal to every notifier, so the host's `CONNECTRESPONSE` reached the listener and `go-nethernet` logged `received non-offer signal for a non-existing negotiation` at ERROR level on every join. `dialerNotifier` already filters by connection ID and stays quiet; only the listener needed routing. `internal/lansignal/ingress_test.go` pins that host answers/candidates reach the dialer but not the listener, while client offers still reach the listener. |

Measured 2026-11-05 with `cmd/xvrelay/nethernet_ingress_test.go` (two `lansignal.Signaling`
instances on loopback, real WebRTC, no BDS / game client / Xbox service):

| Step | Result |
| --- | --- |
| LAN discovery | bidirectional in ~2 s (each side records the other's UDP address) |
| `CONNECTREQUEST` → `CONNECTRESPONSE` | delivered through `lansignal.Signal`; sender recorded from the `MessagePacket` alone |
| ICE / DTLS / SCTP | `udp4 host` candidate pair selected, `starting SCTP transport` on both sides |
| Minecraft Login + `StartGame` | `Accept()` yields `*minecraft.Conn`, `RemoteAddr().Network() == "nethernet"` |
| Packet round trip | a `packet.Text` written on the server conn is read back on the client conn |
| Stability | `-count=3` → 3/3 PASS, ~2 s per run |

The loopback logs also confirm the pong fix: the client decodes the relay's `ResponsePacket` as
`Minecraft Server` / `Gophertunnel`. `XVER_NNET_DEBUG=1` prints the full ICE/Login trace.

One gophertunnel quirk is worth recording: `Dialer.DialContextNetwork(ctx, network, address)`
reuses **one** string for both `Network.DialContext` (the NetherNet network ID) and
`ClientData.ServerAddress`, which the listener validates as a resolvable UDP address. A decimal
network ID fails that validation (`ServerAddress must be resolveable as a UDP address`). Real
Bedrock clients send a real `IP:port` in `ServerAddress` and dial the network ID out of band, so
only the loopback dialer needs the `fixedIDNetherNet` shim in the test.

Honest boundaries: (1) the loopback above is two synthetic signalling peers; the **real game
client (GUI)** joining from the LAN world list is still not verified — the live test below uses
the headless `cmd/selfcheck`. (2) `AllowAnonymous: true` means no `Xbox Live identity assertion`
is enforced at the NetherNet layer; the Minecraft layer is `AuthenticationDisabled: true` too.
(3) The **host-side** boundary is unchanged: a BDS with `transport=nethernet` still does not
answer our outbound dial, which is why `-host-raknet` remains the measured workaround.
(4) With `-listen-nethernet` combined with `-host-raknet`, the discovery socket binds UDP 7551
and broadcasts `RequestPacket`s (it is muted/ephemeral in plain direct-host mode), so the relay
is visible on the LAN.

#### Live LAN join and the two NetherNet fixes

Measured 2026-11-05 against a **real LAN world on another machine** (`My World` / `Datkiri001`,
`192.168.1.119:7551`, protocol `2193`, `network_id=15619059520673756992`). Relay:
`./dist/xvrelay -timeout 25s -trace 0 -listen-nethernet`; client:
`./dist/selfcheck -lan-join -proto 2193 -soak 5s`. The relay advertised its own world card
(`network_id=1793885200784033600`) and `selfcheck` discovered it on UDP 7551, then dialled it
over WebRTC instead of RakNet — the same path a game client takes when it picks a LAN world.
`isLocalDiscoveryAddr` accepts the relay's `ResponsePacket` from `192.168.1.219:7551` even when
`127.0.0.1:7551` was probed, while still ignoring the other machine's world card.

Two real defects surfaced only under this live path and were fixed at the root cause:

| Symptom (before) | Root cause | Fix |
| --- | --- | --- |
| `level=ERROR received non-offer signal for a non-existing negotiation` with a `CONNECTRESPONSE` from the host's network ID, once per join | One `lansignal.Signaling` backs both the outbound host dial and the inbound listener; `deliver()` fanned the host's answer out to the listener's notifier, which has no negotiation for that connection ID | `ls.Ingress()` + `dialTargets`: `Signal()` records every OFFER target, and the listener's notifier silently claims signals from those peers. `internal/lansignal/ingress_test.go` |
| `WARN dropped 1 packet, session kept ... nethernet: SCTP transport closed` repeated **592 times** in one relay log after clients disconnected | `connDead()` used only `errors.Is`; go-nethernet reports a closed SCTP transport as a plain `errors.New("nethernet: SCTP transport closed")` that wraps no sentinel, so the H→C loop kept writing into a dead client | `connDead(err, dst)` also checks `dst.Err() != nil`. `minecraft.Conn.ctx` is derived from `nethernet.Conn.Context()` and is canceled on close, so this works for RakNet and NetherNet alike. `cmd/xvrelay/relay_deadconn_test.go` |

After the fixes: **13/13** sessions connected / dialled / spawned, `level=ERROR` **0**,
`dropped 1 packet` **0**, `non-offer signal` **0**, and `relay write end (destination closed)` 5
times (clean termination, no WARN). `-reconnect 3` → 4/4 `OK=true`; sequential
`1001`/`2168`/`2169` → 3/3 `OK=true`. Only two benign WARNs remain: the one-time TOFU private
key generation and `no host packs available to serve the client`.

**Upstream limitation (measured, not a relay bug):** the real LAN world accepts only **one
active NetherNet connection at a time**. With 2 concurrent `selfcheck -lan-join` clients, 1
succeeded and 1 was disconnected after the **host** closed its SCTP transport
(`->15619059520673756992 ... nethernet: SCTP transport closed`); with 3 concurrent clients
(1001/2168/2169), 2 were dropped the same way. All **sequential** runs passed. The relay dials
one host connection per client session by design, so a single client — the intended manual-test
scenario — is stable. Supporting several concurrent clients would require multiplexing all
clients over one host connection, which is a larger architectural change.

### GUI interaction translation (C2H)

Measured 2026-11-05 from a **real Minecraft GUI client** log
(`dist/log/xvrelay-2026-11-05_21-00-09.log`, `ILwHee`, protocol `1001` / `1.26.32`, host `2193`,
6 minutes). `level=ERROR` was already 0, but the C→H tally had `skipped=13` and the log showed
13 `dropped 1 packet` WARNs:

```
dir=C->H type=*packet.ClientMovementPredictionSync id=322
error="panic while encoding *packet.ClientMovementPredictionSync: bitset size mismatch: expected 131, got 130"
```

That log also revealed the *invisible* defect: a packet dropped by the adapter at **read** time
never appears in the relay tally at all, so "no ERROR" is not evidence that translations work.

| Symptom ("place block / click block / spawn egg does nothing") | Root cause | Fix |
| --- | --- | --- |
| Every `UseItem` `InventoryTransaction` / `PlayerAuthInput.ItemInteractionData` vanishes | `UseBlockNetworkIDHashes=true` puts a 32-bit **StateHash** in `BlockRuntimeID`. `NewWithRegistries` assumes numeric runtime IDs, calls `blocks.TargetToNative(hash)`, misses, and `convertGameplayToLatest` returns an **empty slice** — gophertunnel silently drops the packet at read | `scrubInteractionBlocks()` zeroes hashed IDs and forces `ClickAir` while the adapter translates **item** IDs, then restores the original hash/`ActionType` verbatim on the converted packet. It runs on `unwrapWirePacket(pk)` because the 1001/2168/2169 wire pools return a `*translatedPacket` wrapper whose data lives in an unexported `inner` field |
| Clicked/placed block turns into `minecraft:info_update` | The registry-aware client codec already mapped the IDs in `ConvertToLatest`; the C→H loop then ran `reverseBlocks.TranslateInteractions()` on those **native** IDs — a double map | `translateC2HInteractions()` skips the reverse mapper when `adapterHasRegistry(from.Proto().ID())`; wire-only codecs still use it |
| Host rejects movement prediction (`expected 131, got 130`) | A `1001` client sends 130 `ActorFlags`; the native `2193` writer demands `protocol.EntityDataFlagCount` = 131. The relay dropped the packet, so the host rolled the player back | `resizeBitset(..., protocol.EntityDataFlagCount)` in `clientVersionProtocol.ConvertToLatest` (zero-pads the new flag); `host1001Protocol.ConvertFromLatest` does the inverse 131→130 for a `1001` host |

`codecDropLogs` now warns (capped at 5) whenever a client codec returns no packets, so a future
silent read-time drop is visible instead of being mistaken for "no errors".

Offline coverage in `cmd/xvrelay/block_translation_test.go`: 7 targeted tests plus
`TestClientCodecDoesNotDropOtherC2HFamilies` — **33/33** codec×family cases across
`1001`/`2168`/`2169` (`ClientMovementPredictionSync`, `InventoryTransaction`,
`PlayerAuthInput.ItemInteractionData`, `MobEquipment`, `ItemStackRequest`, `Interact`,
`PlayerAction`, `Animate`, `SubChunkRequest`, `SetPlayerInventoryOptions`, `LevelEvent`) and
**3/3** checks that a hashed `MobEquipment.NewItem.Stack.BlockRuntimeID` survives verbatim.

Live harness: `cmd/selfcheck -interactions` sends 15 C→H packets per session (3 prediction sync,
2 `UseItem` `ClickBlock` transactions with a real stone StateHash, 2
`PlayerAuthInput.ItemInteractionData`, and 8 other families). Against the real LAN world with the
rebuilt relay: **8/8 sessions** `OK=true` (four protocols + `-reconnect 3` → 4/4),
`interactions_sent=true` in every JSON report, `level=ERROR` **0**, `dropped 1 packet` **0**,
`bitset size mismatch` **0**, `client codec returned no packets` **0**, and every C→H tally has
`skipped=0` with `ClientMovementPredictionSync=3 InventoryTransaction=2 PlayerAuthInput=2` plus
the 8 other families. Only benign WARNs remain (`no host packs available to serve the client`,
`dropping host custom blocks for a different-version client`).

**Measurement trap (not a code bug):** on Windows, `Start-Process -FilePath dist/xvrelay`
resolves to `dist/xvrelay.exe`, not the extensionless `dist/xvrelay`. A stale `dist/xvrelay.exe`
from an earlier build produced a log that still showed the old `bitset size mismatch` drops and
missing `InventoryTransaction`, which looked like a failed fix. Keep **both** filenames built from
the same source (or always pass the explicit `.exe` path) before restarting the relay; the two
binaries were verified identical with `sha256sum`.

### GUI block-render translation (H→C)

The same GUI client that exposed the C→H defects later reported **"block placed / broken renders
the wrong block"**. That is the *other* direction: with `UseBlockNetworkIDHashes=true` the relay
sends the client dynamic `UpdateBlock` packets whose `NewBlockRuntimeID` is a 32-bit **StateHash**,
not a numeric runtime ID. `NewWithRegistries` is built for numeric IDs, so it calls
`NativeToTarget(hash)`, misses, and substitutes an unrelated numeric ID. Measured offline with
`minecraft:stone` (`0x80310e21`):

| Target protocol | `UpdateBlock.NewBlockRuntimeID` after `ConvertFromLatest` |
| --- | --- |
| `1001` | `0x3326` |
| `2168` / `2169` | `0x353d` |

The corruption is not limited to `UpdateBlock`. The pinned adapters map block IDs in
`UpdateBlockSynced`, `UpdateSubChunkBlocks`, packed `LevelEvent.EventData` (destroy/crack/legacy
block particles), `LevelSoundEvent.ExtraData` and every `ItemStack.BlockRuntimeID` nested in the
item-carrying H→C families. A live tally from the 6-minute GUI session had **104 `UpdateBlock`**,
32 `LevelEvent` and 12 `LevelSoundEvent` — every one of them wrong.

Fix (`cmd/xvrelay/block_translation.go`, `cmd/xvrelay/main.go`):

- `scrubHashedBlockIDs()` hides those IDs from the adapter before `ConvertFromLatest`, then restores
  them **verbatim** on every converted packet. A bounded reflection walker finds every settable
  `*BlockRuntimeID` field (including nested `ItemStack` / `BlockChangeEntry` slices); packed
  `LevelEvent` / `LevelSoundEvent` data is saved and restored separately. Zeroing (rather than
  post-correcting) guarantees `mapLevelEventData` / `MapLevelSoundBlockRuntimeID` never return
  false and drop the packet.
- **Restore is keyed, not positional.** `targetCreativeContent` drops native items with no target
  counterpart (2076 → **1933** on `1001`, **1976** on `2168`/`2169`) and `mapCraftingData` filters
  recipes. A flat `saved[i] -> output[i]` restore therefore shifted from the first dropped element:
  measured **1812/1933** surviving creative items got the wrong `StateHash` from item 121 onward.
  Each field is now keyed by a structural path where `CreativeItemNetworkID` / `RecipeNetworkID`
  replace the slice index; those IDs are deliberately preserved by the pinned adapters. Fixed-length
  lists (inventory slots, recipe outputs, group icons, block-change entries) still use their index.
- The guard is gated on `conn.GameData().UseBlockNetworkIDHashes`; numeric (non-hashed) sessions
  still get the adapter's legitimate numeric mapping. `conn == nil` (unit tests /
  `verifyRoundTrip`) assumes the protocol-independent hashed representation.
- The deferred restore also restores the **input** packet, because `verifyRoundTrip` calls
  `ConvertFromLatest(pk, nil)` and discards its result; without that, the real `WritePacket` would
  send zeros.
- `adapterMapsBlocks(clientProto, pk, hashed)` now returns true for all non-chunk packets in hashed
  mode, so `blocktranslate` no longer replaces unknown pack hashes with the `info_update`
  placeholder. Chunk payloads still go through `blocktranslate` for the v8→v9 / request-mode
  structural rewrite.

Offline coverage: `TestHashedBlockIDsSurviveClientCodec` — **3 protocols × 13 H→C families =
39/39** (`UpdateBlock`, `UpdateBlockSynced`, `UpdateSubChunkBlocks` Blocks/Extra, three
`LevelEvent` variants, `LevelSoundEvent/Place`, `InventoryContent`, `MobEquipment`,
`CreativeContent`, `AddItemActor`, `InventoryTransaction/UseItem`); plus
`TestHashedBlockScrubGate` (numeric mode stays unguarded), `TestHashedBlockScrubRestoresInput`
(verify/dump path) and `TestAdapterMapsBlocksHashed`. The alignment fix is pinned by
`TestHashedBlockRestoreIsAlignmentProof` (a synthetic dropped creative item), and end-to-end by
`TestHashedBlockCreativeContentSurvivesCodec` (all 2076 native items, **1933/1976/1976** survivors
with **0** wrong hashes) and `TestHashedBlockCraftingDataSurvivesCodec` (8 → 7 recipes, hashes
intact by `RecipeNetworkID`).

### Semantic packet coverage (`PROTO-005`)

The old limitation text lumped recipes, biomes, entity metadata, particles and block-entity NBT
together as "separate problems and not solved here". That was too broad.
`cmd/xvrelay/semantic_coverage_test.go` builds packets with **real registry IDs** (looked up by
name, never hard-coded), drives them through the same `resolveProto()` codecs the relay installs,
and reads the resulting `NetworkID` fields back through reflection — necessary because
`go-multiversion` returns packets inside an unexported `translatedPacket` wrapper that cannot be
type-asserted from this package. Entirely offline: no BDS, no listener, no network.

```bash
CGO_ENABLED=0 go test -buildvcs=false ./cmd/xvrelay -run TestSemantic -count=1 -v
```

Measured 2026-11-05. Divergent fixture `minecraft:apple`: native `2193` = **882**, `1001` =
**285**, `2168`/`2169` = **878**. H→C = host→client (`ConvertFromLatest`), C→H = client→host
(`ConvertToLatest`).

| Packet family | Direction | Registry-aware `1001`/`2168`/`2169` | `plain New()` | `2193` identity |
| --- | --- | --- | --- | --- |
| `CreativeContent` | H→C | `882 → 285 / 878` | `882` | `882` |
| `CraftingData` (recipe outputs) | H→C | `882 → 285 / 878` | `882` | `882` |
| `AddPlayer` (`HeldItem`) | H→C | `882 → 285 / 878` | `882` | `882` |
| `AddItemActor` | H→C | `882 → 285 / 878` | `882` | `882` |
| `InventoryContent` | H→C | `882 → 285 / 878` | `882` | `882` |
| `InventorySlot` | H→C | `882 → 285 / 878` | `882` | `882` |
| `MobEquipment` | H→C | `882 → 285 / 878` | `882` | `882` |
| `MobArmourEquipment` (5 slots) | H→C | `882 → 285 / 878` (×5) | `882` | `882` |
| `InventoryTransaction` (actions) | C→H | `285 / 878 → 882` | `285 / 878` | `882` |
| `PlayerAuthInput` (`ItemInteractionData`) | C→H | `285 / 878 → 882` | `285 / 878` | `882` |
| `ItemRegistry` (special case before the switch) | H→C | `2076 → 1933 / 1976 / 1976` entries; non-native input dropped | passthrough | `2076` |

So the codec maps **10 stack-carrying families + the registry table**, not the "six" the older
smoke test covered. `plain New()` (the `-map-gameplay-items=false` path) and the native `2193`
identity codec are pinned as pass-through controls, so the mapping is attributable to
`NewWithRegistries`.

Other measured boundaries:

| Case | Measured result |
| --- | --- |
| `CraftingData` recipe slices | **8 of 11** kept on `1001`/`2168`/`2169`; `ShapelessChemistryRecipes`, `ShapedChemistryRecipes` and `MaterialReducers` are set to `nil` by `mapCraftingData`. The `2193` identity path keeps all 11. `host1001Protocol` decodes those slices from the 1001 wire, but the client codec discards them again. |
| `ItemStackRequest` / `ItemStackResponse` | **0** `NetworkID` fields. They use name-based identifiers and dynamic `StackNetworkID`, so there is no item runtime ID to remap; both pass through unchanged. |
| `LevelEvent` legacy item particle (`0x4000\|14`), `ActorEvent` feed | packed item ID in `EventData` mapped `882 → 878`; `plain New()` keeps `882`. |
| `LevelEvent` destroy/crack block, `LevelSoundEvent`, `AddActor` falling-block variant, `UpdateBlock*` | **block** runtime IDs are mapped (source-verified in `gameplay_transactions.go` / `gameplay_mapping.go`); these belong to the block translation path, not the item census. |
| `BiomeDefinitionList`, `SetActorData`, `SpawnParticleEffect`, `BlockActorData` (NBT), `AvailableActorIdentifiers` | forwarded as **1 packet unchanged**, **0** item runtime IDs. `MapBiomeRuntimeID` is defined on every adapter but is **not part of** the vendored `minecraft.Protocol` interface and has **no call site** in this repo or the pinned `go-multiversion` module — it is a Dragonfly chunk-cache hook, not a relay path. |

Honest boundaries: (1) `cmd/clientclone`'s live wire census now extracts all **8 H2C** families,
but the 2 **C2H** families (`InventoryTransaction`, `PlayerAuthInput.ItemInteractionData`) cannot
reach a client at all — they need a relay/server-side hook. Measured on the one-player BDS lab,
only 5–6 of the 8 H2C families actually occur (`AddPlayer`, `MobArmourEquipment` never appear),
so its >5,000 stacks remain a lower bound. Coverage of all 10 families is therefore pinned
**offline** by `semantic_coverage_test.go`, not claimed from the live census.
(2) A "forwarded unchanged" packet is not a claim that its *semantics* are version-compatible:
biome definitions, entity metadata, NBT and particle expressions may still mean different things
across versions, and add-on-defined content is out of scope. (3) These are offline codec
measurements; they do not replace a live cross-version play session.

### Terminal client clone (headless, command-driven)

`cmd/clientclone` is the custom terminal Bedrock client for testing a relay (or a BDS directly)
without a real game client and without a GUI. It is **not** a copy of Cinnabar: that project is
licensed PolyForm Noncommercial 1.0.0, its desktop app is pinned to protocol `2225`, and
`make play` opens a GUI launcher. Only measured client behaviour was reused (a deterministic
`login.ClientData` with skin, 20 Hz `PlayerAuthInput`, latency echo, resource-pack handshake,
chunk-radius / subchunk requests, form responses, `SetLocalPlayerAsInitialised` via
`DoSpawnContext`). The client speaks to the relay's RakNet listener (or to a BDS with `-direct`)
using this repository's own codecs, now including the full **1.20.x family**
(`589`–`671`: pick with `-proto 671` etc.) alongside `685`–`975`, `1001`,
`2168`, `2169`, `2193` and `2225`.

One JSON command per line, from `-script` or stdin. Every command answers with one JSON line;
`-json` writes a final report whose assertions fail a broken session. The complete
agent-facing guide (flags, command schema, craft fields, measured traps) is
[docs/clientclone-agent-prompt.md](docs/clientclone-agent-prompt.md).

```bash
make clientclone
./dist/xvrelay -host-raknet 127.0.0.1:19132 -host-proto 1001 \
  -listen 0.0.0.0:19164 -client-proto auto -verify
./dist/clientclone -script cmd/clientclone/scripts/bds-smoke.jsonl \
  -duration 12s -json dist/clientclone.json
# or drive the four-protocol matrix without editing the script:
./dist/clientclone -auto -addr 127.0.0.1:19164 -proto 2193 \
  -script cmd/clientclone/scripts/bds-smoke.jsonl -duration 12s
# 1.20 forward smoke: 671 client -> relay -> BDS 1.26.60 (see "1.20.x support")
./dist/clientclone -auto -addr 127.0.0.1:19166 -proto 671 -name Smoke \
  -script cmd/clientclone/scripts/live-120-smoke.jsonl -json dist/bot-671.json -item-log 0
```

Commands: `join`, `wait`, `move`, `look`, `jump`, `sneak`, `sprint`, `chat`, `command`,
`openworkbench`, `hotbar`, `blockid`, `click`, `clickname`, `attack`, `useitem`, `entity`,
`slot`, `form`, `assert`, `recipes`, `craft`, `creative`, `collect`, `invmove`, `openinv`,
`gridfill`, `gridlift`, `cursor`, `gridput`, `gridtop`, `console`, `raw`, `trace`, `dump`,
`quit`. `assert` supports `>`, `>=`, `<`, `<=`, `==`, `!=` and `contains`
against any metric listed by `dump`. `-auto` joins at startup from `-addr` / `-direct` / `-proto`.
Bisect flags: `-no-input`, `-no-subchunk`, `-input-flags`, `-input-mode touch|mouse`,
`-console-bridge <send.ps1>`, `-nofail`, `-v`. `-item-log N` caps the
`ITEM_*` stderr lines (default 24, `0` = off, `<0` = all). `-proto` accepts the
1.20 IDs as wire-only codecs; `-legacy-auth` switches to the legacy offline JWT
chain older BDS builds require.

**Bug this client found and verified (2026-11-05).** On a real BDS 1.26.33.1
(`transport=raknet`) with a `1001` client, the first live run reported `decode_errors=2`,
`bad_packets=2`, `command_failures=1`, `ok=false` and
`read packet: decode packet *v1_26_30.translatedPacket (ID=145): EOF`. The dumped raw payload
decoded cleanly with `shieldID=0` but failed with `387` (15158 bytes left over). Root cause:
protocol adapters append an 8-byte `BlockingTick` to every item stack whose `NetworkID ==
ShieldID()`, and the listener-side `Conn` never receives an `ItemRegistry` from upstream — the
relay raw-forwards it as a `packet.Unknown` — so its `shieldID` stayed `0`. Native 2193 shield is
`358`, target 1001 shield is `387`, so seeding from `GameData.Items` (native) is also wrong. The
relay now calls `Conn.SetShieldID(clientShieldID(...))` before `StartGame`; `verifyRoundTrip()`
uses the same target shield instead of hard-coding `0`; `item_registry_test.go` pins both IDs,
the `+8` byte wire delta and the oracle (an `InventoryContent` shield stack encodes to 38 bytes
with shield `387` and 30 bytes with `0`).

**Live result after the fix** (same BDS, same script): `decode_errors=0`, `bad_packets=0`,
`command_failures=0`, `spawned=true`, `packets_total=1252` (was 882), `CreativeContent=2`
(was 1), `CraftingData=1` (was dropped), `AddItemActor=1`, `ok=true`, exit 0. A four-protocol run
— one session at a time, because this BDS accepts only one direct RakNet host dial at a time —
gave `1001` shield `387`, `2168`/`2169`/`2193` shield `358`, all with `spawned=true`,
`decode_errors=0`, `command_failures=0`, `ok=true`. This is a headless codec-level client: it
does **not** render an inventory and does not replace a real game client.

### Invisible-item audit

`cmd/itemaudit` is offline and needs no BDS, listener, account or GUI client. It logs every item
that becomes AIR (`NetworkID=0`) for each client protocol and writes the full list as JSON:

```bash
make itemaudit                                    # build -> dist/itemaudit
go run ./cmd/itemaudit -limit 20                  # first 20 INVISIBLE lines per protocol
go run ./cmd/itemaudit -proto 2169 -json dist/item-audit.json
go run ./cmd/itemaudit -fail-on-loss             # non-zero exit if anything is invisible (opt-in)
```

Output on the pinned data (2026-11-05): `TOTAL lost=343 target_only=0 protocols=4`, i.e.
`1001` = 143, `2168` = 100, `2169` = 100, `2193` = 0, with `wrong_id=0` for every protocol and
`visible + lost = 2076` in each. The `1001` and `2169` adapters' `MappingReport().ItemFallbacks`
match the measured AIR set exactly (`cross_check="OK: 143 ..."` / `"OK: 100 ..."`); `2168` wraps
`2169` without exporting that report, so its wire measurement is the evidence. `cmd/itemaudit/main_test.go`
runs this as a normal `go test ./...` regression, including the protocol-1001 `translatedPacket`
trap: decoding its `InventoryContent` into a plain latest packet leaves 30219 unread bytes, while
decoding through `codec.Packets(false)` leaves 0.

### Live item census (headless client)

`cmd/clientclone/items.go` answers the question the offline audit cannot: which item stacks did a
real client **actually decode from the live wire**. `stacksFrom()` extracts stacks from **all eight
host→client (H2C) families**: `InventoryContent`, `InventorySlot`, `MobEquipment`, `AddPlayer.HeldItem`,
`MobArmourEquipment` (5 slots), `AddItemActor`, `CreativeContent` and `CraftingData`. Each
`NetworkID` is resolved against `blocktranslate.Items(clientProto)` — the client's own table, not
the native 2193 one. Each stack is logged as `ITEM_VISIBLE` (named item), `ITEM_LOST` (a
creative/recipe entry that arrived as AIR, id 0) or `ITEM_UNKNOWN_ID` (non-zero ID absent from the
table); `items_decoded/visible/lost/unknown/empty_slots`, `items_by_packet` and visible-name samples
go into the JSON report and four new assertions. `AddPlayer` and `MobArmourEquipment` are **not**
consumed by gophertunnel's internal `handlePacket()` switch, so they still reach `ReadPacket()`
even though they arrive near the spawn burst.

```bash
./dist/clientclone -auto -addr 127.0.0.1:19164 -proto 2193 \
  -script cmd/clientclone/scripts/bds-items.jsonl -duration 25s \
  -item-log 8 -json dist/cc-items-2193.json
```

Measured against BDS 1.26.33.1 (`transport=raknet`, relay `-host-raknet 127.0.0.1:19132
-host-proto 1001 -client-proto auto`), one session per protocol (2026-11-05):

| Client proto | stacks decoded | visible | lost | unknown | `ok` |
| --- | --- | --- | --- | --- | --- |
| `1001` | 5118 | 5017 | 0 | 0 | true |
| `2168` | 5121 | 5020 | 0 | 0 | true |
| `2169` | 5120 | 5019 | 0 | 0 | true |
| `2193` | 5620 | 5519 | 0 | 0 | true |

Re-measured 2026-11-05 19:46–19:50 after extending `stacksFrom()` from six to all eight H2C
families (the earlier table at commit `f903490` read `5122/5123/5123/5621`). The small deltas are
session-to-session variation, not new items: `items_by_packet` in this one-player BDS lab contains
only `CreativeContent`, `CraftingData`, `InventoryContent`, `InventorySlot`, `MobEquipment` and
(2193 only) `AddItemActor`. **`AddPlayer` and `MobArmourEquipment` never occur in this world**, so
the wider extractor does not inflate the count — this is measured, not assumed.

**Bug this census found and fixed.** The first `2193` run exposed 5 `CreativeContent` stacks with
IDs `257 / 427 / 716 / 717 / 719` — `copper_spear`, `black_dye` and three pottery sherds. Those
names exist in the native 2193 table with different IDs (`854 / 398 / 689 / 690 / 692`), so the
relay was forwarding **host 1001 IDs unchanged**: the pinned adapter's `convertGameplayToLatest`
has no `CreativeContent` case (its `default` returns the packet untouched), while `CraftingData`
was already handled by `host1001Protocol`. `host1001Protocol.ConvertToLatest` now maps the
converted `CreativeContent` by name through the host `ItemRegistry` into native 2193 IDs. The
mapping must run **after** delegating to the pinned adapter: the incoming packet is an unexported
`translatedPacket` wrapper, and only the converted output is a plain `*packet.CreativeContent`.
Before the fix, `1001`/`2168`/`2169` clients silently dropped those entries in
`targetCreativeContent` (`NativeToTarget` fails on a non-native ID): live `CreativeContent` counts
went `1349 → 1376`, `1369 → 1376`, `1369 → 1376`; the 2193 client went from 5 unknown IDs to 0.
Relay log: `host1001 creative items mapped to native IDs items=1875 mapped=1962 dropped=0
unknown=0`. `host_creative1001_test.go` pins the five IDs and the addon-drop case.

Boundary: this is a headless codec-level client decoding item **stacks**; it still does not render
an inventory UI. The codec remaps **10** stack-carrying families, but only **8 are H2C** —
`stacksFrom()` now handles all 8 of them. The other two (`InventoryTransaction`,
`PlayerAuthInput.ItemInteractionData`) are **client→host** and can never arrive on a client's
`ReadPacket()`; observing them requires a relay/server-side hook, not `clientclone`. So
`items_decoded` is still a lower bound on the wire's item IDs — now because the world/script only
emits a subset of the H2C families (2 of the 8 never occur in this lab) and because C2H traffic is
out of scope for a client, **not** because the extractor is missing cases. See
[Semantic packet coverage](#semantic-packet-coverage-proto-005).

Measured baseline (2026-11-05, CGO disabled): `go build -buildvcs=false ./...`,
`go vet ./...`, `go test -buildvcs=false ./...` all pass, including `cmd/selfcheck`,
`cmd/itemaudit`, `cmd/clientclone` and the five `item_gameplay_test.go` assertions; all six release targets cross-compile
(`linux amd64/arm64/arm`, `windows amd64`, `darwin amd64/arm64`);
`go test -race ./cmd/xvrelay ./internal/blocktranslate` passes with CGO enabled. Four tests are
opt-in and skip by default: `TestProtocolCompatibilityMatrix` (`XVER_MATRIX_REPORT`),
`TestCapturedSubChunkPreservesBlockEntities` (`XVER_TERRAIN_CAPTURE`), and the two dump-dependent
tests in `internal/blocktranslate` (they need a captured host payload). A green CI run is therefore
**not** a claim about those four paths. The live `cmd/selfcheck` matrix is a separate process and
is **not** part of `go test ./...`.

### Platform status

| Target | Status |
| --- | --- |
| `windows/amd64` | built and tested (`go build`, `go vet`, `go test` all green) |
| `linux/amd64` | built and tested under Ubuntu 26.04 LTS (WSL 2), Go 1.27.3 — `go build`, `go vet`, `go test` all green; binary is statically linked |
| `linux/arm64`, `linux/arm`, `darwin/amd64`, `darwin/arm64` | cross-compile cleanly (`CGO_ENABLED=0`); **not executed** — no hardware was available |
| Anything with a real GPU / real client | the relay itself is headless; it never renders |

Only the wire and translation layers are exercised by the test suite. See
[What is actually verified](#what-is-actually-verified) for the boundary between "tested" and
"played".

## Java port

`java/` is a JVM reimplementation of the translation layer, built with nothing but a JDK — no
Maven, no Gradle, dependencies vendored in `java/lib` and pinned by SHA-256.

It is **not a working relay yet**, and it says so at the top of
[`java/README.md`](java/README.md). What it does have is the part that had to be exact before
anything else: `StateHash` reproduces `internal/blocktranslate/hash.go` byte for byte, so all
56 503 pinned block states hash identically on both sides, and `BlockMapper` maps them with the
same two-pass rules as the Go relay.

```bash
make java-check     # or: cd java && ./build.sh check
```

```
1001 -> 2193  states=16913  exact=16329  reduced=72    fallback=512   (96.97% exact)
2168 -> 2193  states=17499  exact=16906  reduced=73    fallback=520   (97.03% exact)
2193 -> 1001  states=22091  exact=16329  reduced=3712  fallback=2050  (90.72% exact)
2193 -> 2168  states=22091  exact=16906  reduced=3768  fallback=1417  (93.59% exact)
```

LAN discovery, RakNet, NetherNet transport, the spawn gate and chunk translation are **not
written** on the Java side. Those layers are where the compatibility risk actually lives, and
shipping them untested against a real client would be worse than not shipping them. The Go relay
is the tested implementation.

## Related work

Different scope, similar problem space — worth reading if you are going down this road:
[ViaBedrock](https://github.com/RaphiMC/ViaBedrock) (Java↔Bedrock),
[Geyser](https://github.com/GeyserMC/Geyser) (Java↔Bedrock),
[gophertunnel](https://github.com/Sandertv/gophertunnel) and
[go-nethernet](https://github.com/df-mc/go-nethernet) (the Go Bedrock stack this is built on),
[CloudburstMC/Data](https://github.com/CloudburstMC/Data) (pinned registries).

## License

**MIT** — see [LICENSE](LICENSE). Copyright (c) 2026 **ILwHee**.

MIT is chosen deliberately: you may use, copy, modify, merge, publish, distribute, sublicense and
sell copies of this code, and you may ship modified versions under your own name — you only have to
keep the copyright notice and the permission notice. Fork it, port it, rewrite it, put it inside a
commercial product. No permission needed, no CLA, no strings.

`third_party/` keeps its upstream licenses (both MIT), and the pinned palette data is Apache-2.0;
see `third_party/*/LICENSE` and `internal/blocktranslate/data/LICENSE.Cloudburst`.

Contributions are the point of this repo — see [CONTRIBUTING.md](CONTRIBUTING.md) for what is easy
to pick up, how to run the checks, and the one rule that matters (measure, do not guess).

Not affiliated with Mojang or Microsoft. "Minecraft" is a trademark of Mojang Synergies AB.
