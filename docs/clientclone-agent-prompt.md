# PROMPT — Hướng dẫn agent dùng custom client (`clientclone`)

> Copy nguyên khối "PROMPT" bên dưới vào đầu một session/agent mới để nó biết cách tự
> kiểm thử relay bằng client bot thay vì bắt người dùng mở Minecraft thật.

---

## PROMPT

Bạn đang làm việc trong `D:/Documents/Muti Player For MCPE/_xver-historical-publish` — một
relay chuyển đổi protocol Bedrock (2225 / 1.26.60 ↔ 685 / 1.21.0). Nhiệm vụ của bạn là
**tự đo bằng custom client `clientclone`**, không yêu cầu người dùng mở game để test.

### 1. Đường dẫn nguồn

| Thành phần | Path |
|---|---|
| Client bot (source) | `_xver-historical-publish/cmd/clientclone/` |
| `main.go` | cờ dòng lệnh, report, danh sách assertion tự động |
| `commands.go` | toàn bộ schema lệnh JSONL (`type command`) |
| `behave.go` | xử lý packet đến, vòng `PlayerAuthInput` 20 Hz, queue chunk |
| `craft.go` | dựng `ItemStackRequest` cho craft / creative / grid |
| `blockclick.go` | `openworkbench`, click block thật |
| `items.go` | đối chiếu item ID với bảng của protocol đích |
| Script mẫu | `cmd/clientclone/scripts/*.jsonl` (59 file) |
| Binary | `dist/clientclone.exe` |
| Relay | `cmd/xvrelay/`, binary `dist/xvrelay.exe` |

### 2. Build

```bash
cd "/d/Documents/Muti Player For MCPE/_xver-historical-publish"
CGO_ENABLED=0 go build -buildvcs=false -o dist/clientclone.exe ./cmd/clientclone
CGO_ENABLED=0 go build -buildvcs=false -o dist/xvrelay.exe    ./cmd/xvrelay
```

Luôn `-buildvcs=false`. `-race` cần CGO + gcc; build thường để `CGO_ENABLED=0`.
Trên Windows, `dist/xvrelay.exe` và `dist/xvrelay-new.exe` là hai tên của cùng một file —
build/đồng bộ **cả hai**, và so `sha256sum` trước khi restart relay đang chạy.

### 3. Cờ khởi động

```
-addr <host:port>     relay listener, hoặc BDS khi có -direct
-direct               coi -addr là BDS thật (transport=raknet), không qua relay
-proto <id>           protocol của client: 685 | 1001 | 2168 | 2169 | 2193 | 2225
-game-version <str>   ép ClientData.GameVersion (mặc định: version của codec đã chọn)
-auto                 JOIN NGAY khi khởi động  ← bắt buộc nếu không có lệnh "join"
-name <tên>           tên hiển thị, <= 16 ký tự, không bắt đầu bằng số
-script <file.jsonl>  kịch bản; không có thì đọc stdin
-json <file.json>     ghi report cuối ra file
-duration <dur>       tự quit sau khoảng thời gian (bật assertion no_early_disconnect)
-spawn-timeout <dur>  timeout cho dial + DoSpawn (mặc định 20s)
-item-log <n>         số dòng log ITEM_VISIBLE (0 = tắt, âm = tất cả)
-live-item-registry   resolve item theo GameData của server (Geyser/custom item)
-legacy-auth          chuỗi JWT offline cho BDS cũ (1.21.x / 1.26.x đầu)
-no-input             tắt vòng PlayerAuthInput (bisect)
-no-subchunk          tắt SubChunkRequest (bisect)
-no-ack               không set InputFlagClientAckServerData (bisect)
-input-flags          set cờ jump/sneak/sprint trong PlayerAuthInput (bisect)
-craft-standalone     gửi ItemStackRequest thành packet riêng (bisect)
-nofail               luôn exit 0 dù assertion fail
-v                    log packet verbose
```

**Bẫy #1:** thiếu `-auto` và script không có `{"cmd":"join"}` ⇒ bot không kết nối gì cả,
report ra `packets_total=0, spawned=false` và trông như relay hỏng.

### 4. Định dạng script

Mỗi dòng một object JSON. Mỗi lệnh trả về **một dòng JSON** (`{"ok":...,"cmd":...,"detail":...}`),
nên có thể pipe từ shell. Dòng bắt đầu bằng `//` là comment.

```jsonl
{"cmd":"wait","ms":12000}
{"cmd":"assert","metric":"spawned","op":"==","value":true}
{"cmd":"dump"}
{"cmd":"quit"}
```

### 5. Bảng lệnh

| Lệnh | Field | Ghi chú |
|---|---|---|
| `join` | `addr`,`direct`,`proto`,`name` | thay cho `-auto` |
| `wait` | `ms` | dừng và chờ; chết kết nối thì trả lỗi |
| `move` | `x`,`y`,`z` | đặt vị trí, áp ở `PlayerAuthInput` kế tiếp |
| `look` | `yaw`,`pitch` | |
| `jump` | — | bật cờ nhảy cho tick sau |
| `sneak`,`sprint` | `on` | |
| `chat` | `message` | gửi `Text` |
| `command` | `message`,`version`,`origin` | gửi `CommandRequest`; `origin` = `identity`\|`nil`\|`random` |
| `openworkbench` | — | đặt crafting table + click, **chờ `ContainerOpen`** rồi mới OK |
| `hotbar` | `slot` | |
| `blockid` | — | tra runtime ID của block đã biết |
| `click` | `bx`,`by`,`bz`,`face`,`action_type`,`block_runtime_id` | click block; `block_runtime_id` bắt buộc đúng, 0 = air bị bỏ qua im lặng |
| `form` | `form_id`,`response` | trả `ModalFormResponse` |
| `assert` | `metric`,`op`,`value` | `op`: `==` `!=` `>` `>=` `<` `<=` |
| `recipes` | `item` | tìm `RecipeNetworkID` theo tên output |
| `craft` | xem dưới | dựng request craft đầy đủ |
| `creative` | `item`,`pad` | `CraftCreative` (1 item) |
| `collect` | `count` | Take từ CreatedOutput → inventory |
| `invmove` | `slot`,`dst`,`count`,`net` | Take trong inventory |
| `openinv` | — | `Interact(OpenInventory)` — **không** mở screen thật |
| `gridfill` | `slot`,`count` | inventory → cursor |
| `gridlift` | `slot` | cursor → inventory |
| `cursor` | — | `ServerboundCursorItemDrag` |
| `gridput` | `slot`,`count`,`dst`,`out` | inventory → slot grid; `out` = `take`\|`place` |
| `gridtop` | `slot` | Place cursor → slot grid |
| `raw` | `hex`,`id` | **gửi byte thô** dưới dạng `packet.Unknown`; cách duy nhất bisect từng byte |
| `trace` | `id` | in payload thô của packet (0 = tất cả) |
| `dump` | — | in snapshot hiện tại |
| `quit` | — | đóng và ghi report |

**`craft` — các field:**

```
item      tên output (substring)        recipe  RecipeNetworkID (nếu biết)
mode      "auto" (recipe book) | "craft" (grid, mặc định)
count     NumberOfCrafts (mặc định 1)
consume   số lượng trong action Consume  total  tổng Place
results   số item trong CraftResults (âm = list rỗng)
grid      slot crafting-input mà Consume trỏ tới
skipresults  bỏ action CraftResults
cursor    đưa output lên cursor thay vì slot trống
stages    cắt request còn N action đầu (bisect)
out       "take" (mặc định) | "place"
pad       thêm N filter string rỗng (1 byte mỗi cái)
```

### 6. Assertion tự động

Report cuối tự kiểm: `spawn`, `item_registry`, `level_chunk`, `decode_errors`,
`send_errors`, `auth_input`, `no_early_disconnect` (nếu có `-duration`),
`subchunk_replies`, `command_failures`, `items_decoded`, `items_visible`,
`items_no_air_loss`, `items_no_unknown_id`. `ok=false` nếu bất kỳ cái nào fail.

Metric dùng được trong `assert` (từ `dump`/snapshot): `spawned`, `alive_ms`, `proto`,
`auth_input`, `chunk_requests`, `window_id`, `container_type`, `craft_requests_sent`,
`craft_responses`, `craft_last_status`, `craft_statuses`, `items_visible`,
`items_unknown`, `items_lost`, `item_registry_match`, `packets_*`, `sent_*`,
`position`, `world_name`, `disconnect_reason`.

### 7. Công thức dùng thật

**Smoke test join (chiều bất kỳ):**
```bash
./dist/clientclone.exe -addr 127.0.0.1:<port> -proto <id> -auto \
  -name Smoke -script cmd/clientclone/scripts/rev-join-685.jsonl \
  -json /d/tmp/bot.json -item-log 0
```

**So relay với host thật (cô lập lỗi relay vs lỗi codec):**
chạy đúng script đó hai lần, một lần qua relay, một lần `-direct -addr <bds>`.
Hai bên cùng fail ⇒ lỗi codec. Chỉ bên relay fail ⇒ lỗi relay.

**Bisect từng byte:** dùng `{"cmd":"raw","hex":"...","id":77}`. Payload đi thẳng ra socket,
không qua marshal. Đây là cách duy nhất chứng minh host muốn byte gì.

**Trace packet 2 chiều:** `-dumpc2h <ids>` trên relay (hex phía host) và
`{"cmd":"trace","id":<id>}` trên bot (payload đã gửi).

### 8. Bẫy đã đo được — đừng đoán lại

1. **`ItemStackRequest` standalone giết session ở host 685.** Request phải nằm trong
   `PlayerAuthInput`. Vì vậy `craft-standalone` chỉ là cờ bisect, mặc định tắt.
2. **`PlayerAuthInput` bị host 685 kiểm tra độ dài CHÍNH XÁC.** Thiếu/thừa 1 byte là mất kết nối.
3. **685 không có `NumberOfCrafts`** trong `CraftRecipe` (chỉ từ 686). `CraftResults.TimesCrafted`
   là field duy nhất còn mang được count.
4. **`CraftResults` là action deprecated**; bỏ nó vẫn là một craft hợp lệ (`skipresults`).
5. **Container ID:** hotbar=28, inventory=29, CraftingInput=13, Cursor=59, CreatedOutput=60
   (slot kết quả 50). Grid 2×2 = 28..31, grid 3×3 = 32..40. **12** chỉ là window của
   `InventoryContent` — dùng 12 là sai.
6. **Craft 3×3 cần screen thật.** Không có `ContainerOpen` thì host trả 50
   `FailedToValidateDstSlot`. `openinv` chỉ gửi `Interact(OpenInventory)` — đủ để container
   của người chơi được coi là đang mở (cursor 59 + grid 28..31 dùng được), **không** tạo
   screen crafting table. `openworkbench` phải chờ `ContainerOpen` rồi mới báo OK —
   click ở y=78 im lặng, y=80 mới mở.
7. **Click block cần `BlockRuntimeID` thật.** id 0 (air) bị bỏ qua không báo lỗi.
8. **Request-mode chunk:** codec 685 giữ sentinel `0xFFFFFFFE`/`0xFFFFFFFF` trong
   `SubChunkCount` sau khi đọc. Gate "chunk rỗng" phải là
   `SubChunkCount == 0 || SubChunkCount >= 0xFFFFFFFE`, **không** chỉ `== 0`.
   **Đừng sửa trong codec** — `xvrelay/main.go` dùng chính sentinel đó cho
   `normaliseSubChunkLimit()` (+1 sub-chunk chống lỗi terrain).
9. **Verdict craft của BDS 1.21.0.03 không tất định.** Cùng một request lúc trả `status=7`,
   lúc drop. Không được suy ra "thiếu byte" chỉ từ status.
10. **`/command` chết ở chiều 685-client → 2225-host** (packet 77, violation
    "Command exceeds maximum size of 512 characters"). Đã loại trừ relay và đã thử 10 layout.
    Chiều ngược lại (2225-client → 685-host) chạy bình thường.
11. **Bash:** `"$VAR$00"` biến `$00` thành positional parameter ⇒ hex rác. Luôn đặt tên
    `${Z1}` cho các byte literal.

### 9. Cách báo cáo kết quả

- Trích **số đo** (`packets=`, `SubChunk=`, `items=`, `status=`), không nói "có vẻ chạy".
- Tách rõ **đã kiểm chứng** và **chưa kiểm chứng**.
- Một assertion pass không có nghĩa là đúng: lần chạy đầu ở chiều ngược đã pass 11/11
  trong khi client nhìn vào world rỗng (`SubChunk=0`). Luôn đọc cả `SubChunk` và
  `items_visible`, đừng chỉ đọc `ok=true`.
- Kết luận "không thể" phải kèm số đo; đo được thì đừng viết "bất khả".

---

## Ghi chú cho người dùng prompt

- File này cố tình chỉ chứa thứ **đã đo**, không chứa suy đoán. Nếu agent tìm ra bẫy mới,
  thêm vào mục 8 kèm ngày và số đo.
- Phần lớn bẫy ở mục 8 đến từ việc tin vào `ok=true` hoặc tin vào thông báo lỗi generic của BDS.
