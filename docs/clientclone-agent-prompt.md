# PROMPT — Guide for agents using the custom client (`clientclone`)

> Copy the "PROMPT" block below verbatim into the top of a new session/agent so it
> knows how to test the relay with the bot client itself instead of asking the
> user to open real Minecraft.

---

## PROMPT

You are working in `D:/Documents/Muti Player For MCPE/_xver-historical-publish` — a
Bedrock protocol translation relay (2225 / 1.26.60 ↔ 685 / 1.21.0). Your job is to
**measure with the custom client `clientclone` yourself**; do not ask the user to
open the game to test.

### 1. Source layout

| Component | Path |
|---|---|
| Bot client (source) | `_xver-historical-publish/cmd/clientclone/` |
| `main.go` | command-line flags, report, automatic assertion list |
| `commands.go` | the whole JSONL command schema (`type command`) |
| `behave.go` | incoming packet handling, 20 Hz `PlayerAuthInput` loop, chunk queue |
| `craft.go` | builds `ItemStackRequest` for craft / creative / grid |
| `blockclick.go` | `openworkbench`, real block clicks |
| `items.go` | checks item IDs against the target protocol's table |
| Sample scripts | `cmd/clientclone/scripts/*.jsonl` (59 files) |
| Binary | `dist/clientclone.exe` |
| Relay | `cmd/xvrelay/`, binary `dist/xvrelay.exe` |

### 2. Build

```bash
cd "/d/Documents/Muti Player For MCPE/_xver-historical-publish"
CGO_ENABLED=0 go build -buildvcs=false -o dist/clientclone.exe ./cmd/clientclone
CGO_ENABLED=0 go build -buildvcs=false -o dist/xvrelay.exe    ./cmd/xvrelay
```

Always pass `-buildvcs=false`. `-race` requires CGO + gcc; normal builds use
`CGO_ENABLED=0`. On Windows, `dist/xvrelay.exe` and `dist/xvrelay-new.exe` are
two names for the same file — build/sync **both**, and compare `sha256sum`
before restarting a running relay.

### 3. Startup flags

```
-addr <host:port>     relay listener, or BDS when -direct is set
-direct               treat -addr as a real BDS (transport=raknet), no relay
-proto <id>           client protocol: 685 | 1001 | 2168 | 2169 | 2193 | 2225
-game-version <str>   force ClientData.GameVersion (default: version of the chosen codec)
-auto                 JOIN IMMEDIATELY at startup  <- required when the script has no "join" command
-name <name>          display name, <= 16 chars, must not start with a digit
-script <file.jsonl>  script; reads stdin when omitted
-json <file.json>     write the final report to a file
-duration <dur>       auto-quit after this duration (enables the no_early_disconnect assertion)
-spawn-timeout <dur>  timeout for dial + DoSpawn (default 20s)
-item-log <n>         number of ITEM_VISIBLE log lines (0 = off, negative = all)
-live-item-registry   resolve items against the server's GameData (Geyser/custom items)
-legacy-auth          offline JWT chain for older BDS builds (1.21.x / early 1.26.x)
-no-input             disable the PlayerAuthInput loop (bisect)
-no-subchunk          disable SubChunkRequest (bisect)
-no-ack               do not set InputFlagClientAckServerData (bisect)
-input-flags          set jump/sneak/sprint flags in PlayerAuthInput (bisect)
-craft-standalone     send ItemStackRequest as its own packet (bisect)
-nofail               always exit 0 even when assertions fail
-v                    verbose packet logging
```

**Trap #1:** without `-auto` and without a `{"cmd":"join"}` line in the script,
the bot connects to nothing, reports `packets_total=0, spawned=false`, and looks
like a broken relay.

### 4. Script format

One JSON object per line. Each command returns **one JSON line**
(`{"ok":...,"cmd":...,"detail":...}`), so output can be piped from a shell.
Lines starting with `//` are comments.

```jsonl
{"cmd":"wait","ms":12000}
{"cmd":"assert","metric":"spawned","op":"==","value":true}
{"cmd":"dump"}
{"cmd":"quit"}
```

### 5. Command table

| Command | Fields | Notes |
|---|---|---|
| `join` | `addr`,`direct`,`proto`,`name` | alternative to `-auto` |
| `wait` | `ms` | pause and wait; errors when the connection dies |
| `move` | `x`,`y`,`z` | set position, applied at the next `PlayerAuthInput` |
| `look` | `yaw`,`pitch` | |
| `jump` | — | set the jump flag for the next tick |
| `sneak`,`sprint` | `on` | |
| `chat` | `message` | sends `Text` |
| `command` | `message`,`version`,`origin` | sends `CommandRequest`; `origin` = `identity`\|`nil`\|`random` |
| `openworkbench` | — | place crafting table + click, **wait for `ContainerOpen`** before OK |
| `hotbar` | `slot` | |
| `blockid` | — | look up the runtime ID of a known block |
| `click` | `bx`,`by`,`bz`,`face`,`action_type`,`block_runtime_id` | click a block; `block_runtime_id` must be exact, 0 = air is silently skipped |
| `form` | `form_id`,`response` | replies with `ModalFormResponse` |
| `assert` | `metric`,`op`,`value` | `op`: `==` `!=` `>` `>=` `<` `<=` |
| `recipes` | `item` | find `RecipeNetworkID` by output name |
| `craft` | see below | builds a full craft request |
| `creative` | `item`,`pad` | `CraftCreative` (1 item) |
| `collect` | `count` | Take from CreatedOutput into inventory |
| `invmove` | `slot`,`dst`,`count`,`net` | Take inside inventory |
| `openinv` | — | `Interact(OpenInventory)` — does **not** open a real screen |
| `gridfill` | `slot`,`count` | inventory -> cursor |
| `gridlift` | `slot` | cursor -> inventory |
| `cursor` | — | `ServerboundCursorItemDrag` |
| `gridput` | `slot`,`count`,`dst`,`out` | inventory -> grid slot; `out` = `take`\|`place` |
| `gridtop` | `slot` | Place cursor -> grid slot |
| `raw` | `hex`,`id` | **send raw bytes** as `packet.Unknown`; the only way to bisect byte by byte |
| `trace` | `id` | print the raw payload of a packet (0 = all) |
| `dump` | — | print the current snapshot |
| `quit` | — | close and write the report |

**`craft` fields:**

```
item      output name (substring)       recipe  RecipeNetworkID (when known)
mode      "auto" (recipe book) | "craft" (grid, default)
count     NumberOfCrafts (default 1)
consume   amount in the Consume action  total   total Place amount
results   items in CraftResults (negative = empty list)
grid      crafting-input slot that Consume points to
skipresults  omit the CraftResults action
cursor    put output on the cursor instead of an empty slot
stages    truncate the request to the first N actions (bisect)
out       "take" (default) | "place"
pad       append N empty filter strings (1 byte each)
```

### 6. Automatic assertions

The final report self-checks: `spawn`, `item_registry`, `level_chunk`,
`decode_errors`, `send_errors`, `auth_input`, `no_early_disconnect` (when
`-duration` is set), `subchunk_replies`, `command_failures`, `items_decoded`,
`items_visible`, `items_no_air_loss`, `items_no_unknown_id`. `ok=false` if any
of them fails.

Metrics usable in `assert` (from `dump`/snapshot): `spawned`, `alive_ms`,
`proto`, `auth_input`, `chunk_requests`, `window_id`, `container_type`,
`craft_requests_sent`, `craft_responses`, `craft_last_status`, `craft_statuses`,
`items_visible`, `items_unknown`, `items_lost`, `item_registry_match`,
`packets_*`, `sent_*`, `position`, `world_name`, `disconnect_reason`.

### 7. Proven recipes

**Join smoke test (either direction):**
```bash
./dist/clientclone.exe -addr 127.0.0.1:<port> -proto <id> -auto \
  -name Smoke -script cmd/clientclone/scripts/rev-join-685.jsonl \
  -json /d/tmp/bot.json -item-log 0
```

**Compare relay vs real host (separate relay faults from codec faults):**
run the exact same script twice, once through the relay and once with
`-direct -addr <bds>`. Both sides fail => codec fault. Only the relay side
fails => relay fault.

**Bisect byte by byte:** use `{"cmd":"raw","hex":"...","id":77}`. The payload
goes straight to the socket, bypassing marshal. This is the only way to prove
what byte sequence the host wants.

**Trace packets in both directions:** `-dumpc2h <ids>` on the relay (host-side
hex) and `{"cmd":"trace","id":<id>}` on the bot (sent payload).

### 8. Measured traps — do not re-guess these

1. **A standalone `ItemStackRequest` kills the session on a 685 host.** The
   request must live inside `PlayerAuthInput`. That is why `-craft-standalone`
   is only a bisect flag and defaults to off.
2. **`PlayerAuthInput` is length-checked EXACTLY by a 685 host.** One byte
   short or one byte long and the connection drops.
3. **685 has no `NumberOfCrafts`** in `CraftRecipe` (only from 686).
   `CraftResults.TimesCrafted` is the only field still carrying the count.
4. **`CraftResults` is a deprecated action**; omitting it is still a valid
   craft (`-skipresults`).
5. **Container IDs:** hotbar=28, inventory=29, CraftingInput=13, Cursor=59,
   CreatedOutput=60 (result slot 50). Grid 2x2 = 28..31, grid 3x3 = 32..40.
   **12** is only the `InventoryContent` window — using 12 is wrong.
6. **3x3 crafting needs a real screen.** Without `ContainerOpen` the host
   returns 50 `FailedToValidateDstSlot`. `openinv` only sends
   `Interact(OpenInventory)` — enough for the player's own container to count
   as open (cursor 59 + grid 28..31 usable), but it does **not** create a
   crafting-table screen. `openworkbench` must wait for `ContainerOpen` before
   reporting OK — a click at y=78 silently does nothing, y=80 opens.
7. **Block clicks need a real `BlockRuntimeID`.** ID 0 (air) is skipped
   silently.
8. **Request-mode chunk:** the 685 codec keeps the `0xFFFFFFFE`/`0xFFFFFFFF`
   sentinels in `SubChunkCount` after reading. The "empty chunk" gate must be
   `SubChunkCount == 0 || SubChunkCount >= 0xFFFFFFFE`, **not** just `== 0`.
   **Do not fix this in the codec** — `xvrelay/main.go` uses that very sentinel
   for `normaliseSubChunkLimit()` (+1 sub-chunk to avoid terrain faults).
9. **BDS 1.21.0.03 craft verdicts are non-deterministic.** The same request
   sometimes returns `status=7`, sometimes it is dropped. Do not infer a
   "missing byte" from a single status.
10. **`/command` dies in the 685-client -> 2225-host direction** (packet 77,
    violation "Command exceeds maximum size of 512 characters"). The relay has
    been ruled out and 10 layouts have been tried. The reverse direction
    (2225-client -> 685-host) works normally.
11. **Bash:** `"$VAR$00"` turns `$00` into a positional parameter => garbage
    hex. Always name byte literals `${Z1}`.

### 9. How to report results

- Quote **measurements** (`packets=`, `SubChunk=`, `items=`, `status=`); never
  say "seems to work".
- Separate **verified** from **unverified** explicitly.
- One passing assertion does not mean correct: the first reverse-direction run
  passed 11/11 while the client was staring at an empty world (`SubChunk=0`).
  Always read `SubChunk` and `items_visible`, never just `ok=true`.
- A claim of "impossible" must carry measurements; if something was measured,
  do not write "impossible".

---

## Notes for the prompt author

- This file intentionally contains only **measured** facts, no guesses. If an
  agent finds a new trap, add it to section 8 with a date and measurements.
- Most traps in section 8 came from trusting `ok=true` or trusting BDS's
  generic error messages.
