# Kế hoạch hỗ trợ Minecraft Bedrock 1.20.x cho xvrelay + clientclone

Trạng thái: **đề xuất (chưa implement)** — lập theo quy trình Software Workshop: điều tra → tổng hợp → plan → phân việc → kiểm chứng.
Mọi con số protocol ID trong tài liệu này đều lấy từ **source trên đĩa**, không đoán.

---

## 1. Kết luận điều tra (evidence)

### 1.1 Codec 1.20.x đã có sẵn trên đĩa

Thư mục `third_party/go-multiversion-sova/protocols/` đã chứa **8 codec 1.20.x**, mỗi codec có đầy đủ
`New() / NewWithBlockRegistry() / NewWithRegistries() / ConvertToLatest() / ConvertFromLatest()`
và `MapBlockRuntimeID()`:

| Codec | Protocol ID | Version (từ `protocol.go`) | Phạm vi MC |
|---|---:|---|---|
| `v1_20_0`  | 589 | `1.20.0`  | 1.20.0–1.20.1  |
| `v1_20_10` | 594 | `1.20.10` | 1.20.10–1.20.15 |
| `v1_20_30` | 618 | `1.20.30` | 1.20.30–1.20.32 |
| `v1_20_40` | 622 | `1.20.40` | 1.20.40–1.20.41 |
| `v1_20_50` | 630 | `1.20.50` | 1.20.50–1.20.51 |
| `v1_20_60` | 649 | `1.20.60` | 1.20.60–1.20.62 |
| `v1_20_70` | 662 | `1.20.70` | 1.20.70–1.20.73 |
| `v1_20_80` | 671 | `1.20.80` | 1.20.80–1.20.81 |

Nguồn: `protocols/v1_20_*/protocol.go:18-23`. Lưu ý comment dòng 19 trong các file này bị copy-nhầm
("1.21.30-1.21.31") nhưng **giá trị hằng số là đúng** — sửa comment trong Phase 1.

**Đã kiểm chứng 2026-12-03:** cả 8 package build sạch qua module gốc:
`CGO_ENABLED=0 go build -buildvcs=false github.com/shawtymarco/go-multiversion/protocols/v1_20_{0,10,30,40,50,60,70,80}` → exit 0.
⚠️ Đứng từ `third_party/go-multiversion-sova` gọi `go build ./protocols/v1_20_*` **sẽ fail** ở
`v1_26_50/packets.go:390` (`Optional[bool]`), vì khi đó dùng gophertunnel upstream thay vì fork
`third_party/gophertunnel-2225`. Luôn build qua module gốc để áp `replace`.

Snapshot dữ liệu cũng đã có cho cả 8 protocol:
`third_party/go-multiversion-sova/data/v589|v594|v618|v622|v630|v649|v662|v671/data.go`
→ mỗi package có `BlockStates()`, `Items()`, `Creative()`, `Crafting()`, `Furnaces()`, v.v.
(`Items()` trả `map[string]int32` — dạng legacy, KHÁC với `map[string]ItemEntry` của 776+;
 nguồn là `item_runtime_ids.nbt` trong cùng thư mục `data/v*/`).

**Không có oracle cho 1.20.100.** ID 686 bị chiếm bởi 1.21.2–1.21.3 (`sova/README.md:41`);
554/557 là sound ID, không phải protocol ID. Không được tự gán ID cho 1.20.100.

### 1.2 Chỗ chưa hỗ trợ 1.20 (gap analysis)

| # | File:line | Vấn đề |
|---|---|---|
| G1 | `cmd/xvrelay/main.go:94-113` | Không import bất kỳ package `v1_20_*`. |
| G2 | `cmd/xvrelay/main.go:1110` | `resolveProto()` whitelist chỉ có `685..975, 1001, 2168, 2169, 2193, 2225` — **không có 589/594/618/622/630/649/662/671**. |
| G3 | `cmd/xvrelay/main.go:1181-1221` | `registryAwareCodec()` switch không có case 1.20 → trả `no registry-aware adapter`. |
| G4 | `cmd/xvrelay/main.go:1418-1444` | `protocolForVersion()` không map version string 1.20.x → auto-probe không xác nhận được. |
| G5 | `internal/blocktranslate/items.go:98-193` | `historicalTargetItems()` không có case 1.20. |
| G6 | `internal/blocktranslate/items.go:276` | Danh sách build item registry chỉ `685..975`. |
| G7 | `internal/blocktranslate/registry.go:306` | Danh sách build block registry chỉ `685..975`. |
| G8 | `cmd/clientclone/main.go:37-56` | Không import `v1_20_*`. |
| G9 | `cmd/clientclone/main.go:93-140` | `codecFor()` không có case 1.20 → `-proto 589` bị từ chối. |
| G10 | `third_party/go-multiversion-sova/multiversion.go:202-275` | `ProtocolsWithRegistries()` chỉ đăng ký 649/662/671; thiếu 589/594/618/622/630. (Relay hiện không dùng hàm này, nhưng consumer khác có thể dùng.) |
| G11 | `cmd/clientclone/behave.go` | Item index (`newItemIndex`) và `legacyBDSItemTable()` chưa biết 1.20. |
| G12 | `docs/clientclone-agent-prompt.md` | Chưa liệt kê protocol 1.20 cho agent sau này. |
| G13 | `cmd/xvrelay/main.go:1287-1301` | `adapterHasRegistry()` không có ID 1.20 ⇒ `clientItemRegistry()` đi nhánh pass-through, gửi sai bảng item cho codec registry-aware 1.20. **Dễ bỏ sót nhất.** |
| G14 | `third_party/go-multiversion-sova/README.md:43-45` | Chỉ liệt kê 3 bản 1.20 (649/662/671), không phản ánh 5 bản cũ. |
| G15 | Toàn bộ `*_test.go` | **0 test** nhắc tới 1.20 ⇒ không có màng lưới an toàn. |

**Đánh giá:** không cần viết codec mới. Công việc là **wiring + registry + test**. Đây là điểm mấu chốt:
đừng tốn công "port 1.20" từ đầu.

### 1.3 Điều kiện kiểm chứng

- **Cập nhật 2026-12-04 17:15**: đã cài 2 BDS 1.20.x từ zip chính thức (Wayback, nguồn
  `minecraft.net` / `minecraft.azureedge.net`), đã khởi động xác nhận `Server started`:
  - `D:/tmp/bds-hosts/1.20.81.01/` — version **1.20.81.01** (protocol **671**), port **19174/19175**,
    `level-name=Rev12081`, `online-mode=false`, `allow-cheats=true`, `enable-lan-visibility=false`.
  - `D:/tmp/bds-hosts/1.20.62.01/` — version **1.20.62.01** (protocol **649**), port **19176/19177**,
    `level-name=Rev12062`, cùng cấu hình.
  - Zip gốc giữ tại `D:/tmp/bds-hosts/bds-1.20.81.01.zip` (SHA256 `1CB688BB…6666`) và
    `bds-1.20.62.01.zip` (SHA256 `73D37304…37D`).
  - Bản 1.20.0.01 (protocol 589) tải bị Wayback trả **429 Too Many Requests**; sẽ thử lại sau.
- Vì có BDS 1.20, giờ test được **cả 2 chiều**:
  - Thuận: client 1.20.x (`clientclone -proto <id>`) → relay → BDS 1.26.60.
  - Ngược: BDS 1.20.x (port 19174 hoặc 19176) → relay → client 2225 (`clientclone -proto 2225`).

---

## 2. Mục tiêu / không mục tiêu

**Mục tiêu**
1. Relay chấp nhận 8 protocol ID 1.20.x ở cả hai chân client/host (chân host chỉ khi có codec + registry).
2. Item table và block palette gửi cho client 1.20.x **đúng protocol của client**, không rơi về table của host.
3. `clientclone` có thể đóng vai client 1.20.x để chạy ma trận tương tác.
4. Có bằng chứng offline (unit/roundtrip) + live smoke chiều thuận cho ít nhất đại diện mỗi nhóm:
   - legacy sớm: **589**
   - giữa: **630**
   - muộn: **671**

**Không mục tiêu (đợt này)**
- Viết codec 1.20 mới, sửa lỗi wire của codec có sẵn (trừ khi test chứng minh lỗi).
- Sửa triệt để `CommandRequest` 77 chiều ngược (lỗi đã biết, chưa có oracle — xem `2026-12-03.md`).
- Sửa craft/container-open không ổn định đã biết.
- Playwright/GUI test.

---

## 3. Các phase

### Phase 0 — Khóa phạm vi & baseline (người làm: lead)
- Ghi baseline: `go build ./cmd/...`, `go test ./cmd/...`, `go vet ./cmd/...` với rule `CGO_ENABLED=0 -buildvcs=false`.
- Quyết định danh sách ID đưa vào whitelist: `589,594,618,622,630,649,662,671`.
- **Không** đổi_default proto; giữ 2225.

### Phase 1 — Wiring codec vào relay (worker A, write)
Sửa `cmd/xvrelay/main.go`:
- Thêm 8 import alias `v1_20_0 ... v1_20_80`.
- `resolveProto()` (dòng 1110): mở rộng case để gọi `historicalCodec(id)` cho 8 ID mới.
- `registryAwareCodec()` (dòng 1181): thêm case `589→v1_20_0.NewWithRegistries(reg, items)`, `594→v1_20_10…`, `618→v1_20_30…`, `622→v1_20_40…`, `630→v1_20_50…`, `649→v1_20_60…`, `662→v1_20_70…`, `671→v1_20_80…`.
- `protocolForVersion()`: thêm map version string theo phạm vi bảng 1.1.
- **`adapterHasRegistry()` (dòng 1287-1301): thêm 8 ID vào case registry-aware.** Nếu quên,
  `clientItemRegistry()` sẽ chọn branch pass-through và gửi bảng sai cho codec 1.20.
- Sửa comment sai ở `protocols/v1_20_*/protocol.go:19`.

**Kiểm chứng:** unit test mới `TestResolveProto120` — với mỗi ID, `resolveProto(id)` trả codec có `ID()==id`, `Ver()` đúng; gọi `Packets(false)` / `Packets(true)` không panic.

### Phase 2 — Registry đúng protocol (worker A, write, cùng Phase 1)
Sửa `internal/blocktranslate/items.go`:
- `historicalTargetItems()`: thêm case nhóm `589,594,618,622,630,649,662,671` đọc
  `data/vXXX.Items()` (`map[string]int32`) → `mapping.TargetItem{RuntimeID: v}`.
  **Không** dùng `ItemEntry` resolver của 776+.
- `historicalItemMapper()`: thêm policy resolver cho nhóm này (kiểu legacy, compare với codec tương ứng).
- Dòng 276: thêm 8 ID vào danh sách build.

Sửa `internal/blocktranslate/registry.go`:
- `historicalStates()` thêm case 1.20 đọc `data/vXXX.BlockStates()`.
- Dòng 306: thêm 8 ID vào danh sách build.

**Kiểm chứng:** test mở rộng `internal/blocktranslate/items_test.go` + registry test — mỗi ID 1.20 có
item registry nonempty, block registry nonempty, shield ID được **đo** từ bảng (`minecraft:shield`)
và không hardcode 358/387.

> ⚠️ Rule cũ vẫn áp dụng: `gameDataItemsFor()` phải chạy MỌI session, kể cả same-wire.
> Không được bỏ qua bước này cho 1.20.

### Phase 3 — clientclone đóng vai client 1.20 (worker B, write)
Sửa `cmd/clientclone/main.go`:
- Import 8 codec, thêm case trong `codecFor()` (`New()`, giữ wire ID của protocol — KHÔNG dùng `NewWithRegistries`).
- Cập nhật chuỗi `valid:` ở dòng 139.
- `legacyBDSItemTable()` / item index: thêm 1.20 nếu BDS 1.20 sau này xuất hiện.

**Kiểm chứng:** `go test ./cmd/clientclone`; test `codecFor` cho 8 ID trả `ID()==id`.

### Phase 4 — Bao phủ luồng dữ liệu dễ vỡ (worker A, write)
Rà soát theo ID, không giả định:
- **Chunk sentinel**: `cmd/xvrelay/main.go:829-876` (`normaliseSubChunkLimit`) — xác nhận 1.20 dùng request-mode
  và sentinel `0xFFFFFFFE/FFFFFFFF` như 685. Nếu khác, thêm case riêng; KHÔNG normalize sai.
- **Craft**: 1.20 cũng không có `NumberOfCrafts` như 685 ⇒ dùng lại cơ chế split
  (`cmd/xvrelay/craft_split.go`) cho client 1.20.
- **ItemStackRequest / PlayerAuthInput**: đảm bảo split member đi trên tick của client thật
  (rule đã chứng minh ở 685).
- **ShieldID**: listener seed từ item table đã convert; đo từng protocol, không copy 358/387.
- **Bitset/flag count**: kiểm tra `EntityDataFlagCount` và `InputFlagCount` của 1.20 so với native
  2225; nếu lệch, dùng `resizeBitset` như path 1001 (`main.go:706-710`).
- **CommandRequest 77**: đánh dấu là rủi ro đã biết; không sửa trong đợt này.
- **Khác biệt wire 1.20 so với 1.21 đã được chỉ ra (điều tra viên):**
  - `StartGame`: 1.21 thêm `Hardcore`, `EditorWorldType` bool→varint32, 3 string
    `ServerID/WorldID/ScenarioID` và `adoptHostItems` (`packets_start_game.go:22-30,108-112`);
    1.20 **không có** `calibrate.go`. Phải test riêng, không copy path 1.21.
  - `LevelChunk`: 1.21 ghi thêm `io.Varint32(&pk.Dimension)` (`packets_complex.go:213-216`).
  - `PlayerAuthInput`: nested `ItemStackRequest` bị gate bằng flag (`packets_complex.go:267+`) —
    cùng họ lỗi craft 685→2225 đã biết.
  - **Compression**: 589–630 có `UnprefixedCompression()==true` (`protocol.go:78`), 649+ dùng default.
    Đây là ranh giới tự nhiên để chia đợt test.
  - `packetMarshals` đã đủ (`packet_registry.go:5-96`) — không cần sửa registry packet.

**Kiểm chứng:** golden wire test roundtrip cho mỗi đại diện 589/630/671: encode→decode→encode
bằng codec 1.20, so sánh byte; đối chiếu với `data/v589..v671`. Chạy thêm offline:
`cmd/itemaudit` và `cmd/xvrelay/semantic_coverage_test.go`.

### Phase 5 — Live smoke (worker C, sau Phase 1-4)
Topology **bắt buộc**: `clientclone -proto <589|630|671> --addr 127.0.0.1:19166` → relay
(`-client-proto <id> -host-proto 2225`) → **BDS 1.26.60** (`A Client/bds_1.26.60`, port 19172,
`transport=raknet`, `online-mode=false`).

Thứ tự: BDS báo `Server started` → relay báo `listening` (đợi vài giây) → client join.
Ma trận tối thiểu: join/spawn chunk, chat, hotbar, `playeraction` Jump, `useitem` click-air,
`entity` mouse-over, `slot` inventory→inventory. Dùng script mẫu
`cmd/clientclone/scripts/interaction-primitives.jsonl`.

**Chiều ngược giờ làm được** (đã có BDS 1.20.x): BDS 1.20.81.01 `:19174` hoặc 1.20.62.01 `:19176`
→ relay (`-client-proto 2225 -host-proto <671|649>`) → `clientclone -proto 2225`.
Cần xác minh thực tế cờ `-host-legacy-auth` có cần cho BDS 1.20 hay không (rule cũ: chỉ cần cho 1.21.x);
không giả định — đo bằng log relay.

### Phase 6 — Tài liệu & bàn giao (lead)
- Cập nhật `docs/clientclone-agent-prompt.md` với 8 ID mới.
- Cập nhật `docs/xvrelay-protocol-matrix-2026-10-26.md` (hoặc tạo matrix mới) với cột 1.20.
- Ghi nhật ký `.workbuddy-ai/memory/2026-12-03.md` / ngày tương ứng.

---

## 4. Định nghĩa "xong" (Definition of Done)

- [ ] `CGO_ENABLED=0 go build -buildvcs=false ./cmd/...` pass.
- [ ] `go test -buildvcs=false ./cmd/xvrelay ./cmd/clientclone ./internal/blocktranslate` pass,
      có test mới cho 8 protocol ID.
- [ ] `go vet ./cmd/xvrelay ./cmd/clientclone` sạch.
- [ ] `resolveProto` + `codecFor` trả codec đúng ID cho 589/594/618/622/630/649/662/671.
- [ ] Item/block registry cho 8 ID nonempty, shield ID đo được từ bảng.
- [ ] Live chiều thuận 649/671 join BDS 1.26.60 thành công qua relay; spawn có chunk (không world rỗng).
- [ ] Live chiều ngược: BDS 1.20.81 (671) / 1.20.62 (649) → relay → clientclone 2225 join được.
- [ ] Ma trận tương tác tối thiểu pass cho 2 đại diện 649/671 (589 ghi rõ chưa có BDS).

---

## 5. Rủi ro & cách xử lý

| Rủi ro | Mức | Xử lý |
|---|---|---|
| Codec 1.20 chưa bao giờ chạy qua relay semantic domain 2225 | Cao | Chạy roundtrip golden test trước khi live; không tin comment "implements" |
| Build submodule `go test` fail ở `v1_26_50/packets.go:390` (`Optional[bool]`) — **đã giải thích**: `sova/go.mod:49` replace sang SovaMC fork, main `go.mod:56` replace sang local 2225. **Đã đo**: build qua module gốc exit 0 ⇒ không phải lỗi codec | Trung | Luôn build/test qua module gốc; không kết luận "codec hỏng" từ standalone build |
| `data/v589..v671.Items()` là `map[string]int32`, khác `ItemEntry` | Cao | Dùng resolver legacy; test `ValidateNativeEntries` |
| Chunk sentinel 1.20 khác 685 | Trung | Đo bằng byte dump; thêm case riêng nếu cần |
| Item `chain`→`iron_chain`, `reeds`→`sugar_cane` resolver | Trung | Soi codec tương ứng, copy resolver của chính codec đó |
| ShieldID sai ⇒ item decoding lệch | Cao | Đo từ bảng target, không hardcode |
| Bản 1.20.0 (589) chưa tải được (Wayback 429) | Trung | 1.20.62 (649) + 1.20.81 (671) đã cover 2 biên compression; thử lại 589 sau |
| Craft multi-craft | Trung | Dùng lại `craft_split.go`, không enable `AutoCraftRecipe` |
| CommandRequest 77 | Thấp (đã biết) | Không đụng đợt này |

---

## 6. Ước lượng (từ điều tra viên, chưa cam kết thời gian)

- **Phase 1–2 + offline test (wiring, item registry, golden roundtrip):** 0.5–1 ngày làm việc.
- **Phase 4 + ma trận offline StartGame/LevelChunk/compression:** 1–2 ngày làm việc.
- **Phase 5 live:** đã có BDS 1.20.81/1.20.62 từ 2026-12-04 ⇒ có thể chạy; ước lượng 0.5–1 ngày cho
  cả 2 chiều (chưa tính thời gian sửa lỗi phát sinh). Bản 589 vẫn thiếu.

## 7. Phân công đề xuất

- **Worker A (implementation, write)**: Phase 1, 2, 4 — `cmd/xvrelay/main.go`, `internal/blocktranslate/*`.
- **Worker B (implementation, write)**: Phase 3 — `cmd/clientclone/main.go` (+ test). Khác file với A ⇒ chạy song song được.
- **Worker C (verification)**: Phase 4 golden test + Phase 5 live smoke — spawn **sau khi** A/B xong.
- **Lead**: Phase 0, synthesize, review, Phase 6.

Quy tắc build nhớ: mọi lệnh Go dùng `-buildvcs=false`; `-race` cần CGO+gcc; build thường `CGO_ENABLED=0`.
Không `rm -rf`; dùng `mv` vào `._trash/`. Không rải script ngoài `C:\Users\Acer\_scratch.py`.

---

## 8. Bổ sung 2026-12-04 — sửa xong lỗi `item_registry` chiều thuận

**Triệu chứng:** client 671 join BDS 1.26.60 qua relay được (spawn, chunk, chat, item decode đều OK,
`unknown=0`) nhưng clientclone báo `[FAIL] item_registry GameData().Items is empty`.

**Nguyên nhân (đo được, không suy diễn):** relay ghi gói `ItemRegistry` (ID 162) **rỗng** cho mọi
client cross-version (`-dumpwire 162` cho thấy payload đúng 1 byte `0x00`). Với 685, clientclone vẫn
có 1601 item vì `internal/versioncodec/client.go` bọc codec bằng `legacyClient`, đọc lại bảng item
nhúng trong `StartGame`. Wrapper này **chỉ nhận 685/712/729/748/766** ⇒ 589–671 không được bọc,
bảng item trong `StartGame` bị codec 1.20 đọc rồi bỏ ⇒ `GameData().Items = 0`.

**Cách sửa (đã áp dụng):**
- `internal/versioncodec/client.go`: `Client()` nhận thêm 589/594/618/622/630/649/662/671;
  `legacyStartGame.Marshal` chọn reader theo protocol ID.
- `internal/versioncodec/legacy_items.go`: thêm `LegacyStartGameItems120(payload, proto)`.
  Khác layout 685 ở 3 điểm đã đo từ source codec: không có 3 string `ServerID/WorldID/ScenarioID`;
  589/594 dùng `bool` cho `EditorWorldType`; 671 có thêm `bool Hardcore` trước `Difficulty`.
- `cmd/xvrelay/versioncodec120_test.go`: test roundtrip cho cả 8 ID — recovered
  1296/1328/1392/1392/1461/1461/1531/1568 item, khớp bảng pinned.

**Live verify (11/11 assertions, `ok=true`):**
| Chiều | Lệnh | Kết quả |
|---|---|---|
| Thuận 1.20.81 (671) | relay `:19172` → client `-proto 671` | `1568 GameData entries vs 1568 pinned 671`, 0 decode/send error, 0 unknown |
| Thuận 1.20.60 (649) | relay `:19172` → client `-proto 649` | `1461 GameData entries vs 1461 pinned 649`, 0 decode/send error, 0 unknown |
| Ngược 1.20.62 (649) | BDS `:19176` → relay `-host-legacy-auth` → client 2225 | `2080 GameData entries`, 303 LevelChunk / 909 SubChunk, 0 unknown |

`-host-legacy-auth` **bắt buộc** cho BDS 1.20 chiều ngược (đã đo: thiếu ⇒ `disconnectionScreen.notAuthenticated`).

Checklist Definition of Done ở trên: các mục build/test/resolveProto/registry/live 649+671 **đã xong**;
ma trận tương tác đầy đủ cho 649/671 và BDS 589 vẫn còn mở.

### Bổ sung 2026-12-04 (18:55) — lệnh slash và harness tương tác

- **CommandRequest 77 đã sửa dứt điểm.** BDS 1.26.60 từ chối mọi lệnh với
  `PacketViolationWarning packetID=77 "Command exceeds maximum size of 512 characters. readNoHeader failed!"`
  — đây là thông báo **boilerplate**, không liên quan tới độ dài lệnh. Theo
  `PrismarineJS/bedrock-protocol/docs/API.md` mục "Running commands": trên 1.26.x
  `Version` phải là chuỗi **`latest`** (chuỗi số bị từ chối); `origin.player_entity_id`
  là `li64` không điều kiện — codec 2225 đã đúng, KHÔNG đổi sang varint/bỏ qua
  (đã thử cả hai, vẫn lỗi).
- Sửa: relay C→H ghi lại `Version="latest"` khi host là 2225; clientclone mặc định
  `latest` cho `-proto 2225`. Đo wire `-dumpc2h 77`: đuôi gói đổi `01 31` → `06 6c6174657374`.
  Live: `/give` thuận 671 cho `CommandOutput=1`, `violations=0`, `ok=true`.
- Log `PacketViolationWarning` của relay trước đây nằm trong `if auditOn` dù comment
  nói ngược lại; đã đưa ra khỏi guard để luôn ghi type/severity/packetID/context.
- `cmd/clientclone/main.go`: `tally()` đếm mọi dòng script ⇒ báo "2 of 12 commands
  failed" sai. Giờ chỉ đếm `command` và tách riêng `assert` (`script_asserts`).
- Codec 671 wire-only (`New()`) panic khi marshal stack request
  (`protocol 671 item mapping is not configured`) — đã thêm fallback tra bảng item
  pinned `v671.Items()` khi `io.runtime == nil` (`protocols/v1_20_80/items.go`).
- `PlayerAction(action=0 StartBreak)` dạng packet riêng làm BDS 1.26.60 ngắt kết nối
  (Disconnect reason rỗng, không có violation) — dùng primitive `click` thay thế.
  Script mới: `interaction-forward-fast.jsonl`, `interaction-suite-forward-671.jsonl`.
- **Còn mở:** BDS 1.26.60 từ chối `/say` và `/give @s` dù `allow-cheats=true`,
  `default-player-permission-level=owner`, world mới — `/list` thì được ⇒ chính sách
  permission của identity offline, không phải lỗi relay. Ma trận craft/lò/trade vì thế
  chưa chạy trọn được. Stack request bị từ chối với `expected a valid ItemStackRequestId`
  (packet 144) sau khi `openworkbench`/`gridput` lỗi harness — chưa xử lý.

### Bổ sung 2026-12-04 (20:45) — chốt 2 blocker cuối

**1. Permission BDS 1.26.60 = chính sách identity offline (xác nhận bằng đo trực tiếp).**
Client 2225 direct (không relay), `Version="latest"`: `/list`, `/help` `success=1`;
`/time`, `/setblock`, `/say`, `/give`, `/gamemode`, `/summon` → `commands.generic.error.permissions`;
`/give @s`, `/tp @s` → `commands.generic.permission.selector`. Log BDS ghi
`Player connected: <name>, xuid: ` (rỗng). Đã thử gán `IdentityData.XUID` +
`Dialer.KeepXBLIdentityData=true` ⇒ BDS vẫn ghi xuid rỗng (bỏ qua XUID trong token
tự ký); `-legacy-auth` không dial được 1.26.60. Đã revert cả hai. Kết luận: dùng
`CreativeContent`/`CraftCreative` làm nguồn item, không dùng lệnh đặc quyền.

**2. `expected a valid ItemStackRequestId` (packet 144) = StackNetworkID=0, không phải RequestID.**
Giải mã payload trực tiếp 2225 bằng codec 2225: gói **144 là PlayerAuthInput** (147 mới là
ItemStackRequest), `RequestID=-2`, một `TakeStackRequestAction`, Source `ctr29/slot0`
với **`StackNetworkID=0`**. Đổi `"net":1` ⇒ **0 violation**, lặp lại được cả direct lẫn
qua relay ⇒ không phải lỗi dịch của relay. Sửa: `cmd/clientclone/interact.go`
`buildSlotRequest()` từ chối `net==0` tự resolve (vẫn cho override `"net":0` để đo).
Ngoài ra `cmd/xvrelay/craft_split.go` từng ghi một `ItemStackRequest` rỗng
(`p.Requests=nil`) ⇒ BDS cũng violate; giờ gói đó bị **drop** hoàn toàn
(`skipped++; continue` tại `main.go:1886`), có test `TestStandaloneCraftBatchIsDropped`.

Sau 2 sửa: ma trận thuận 671 chạy **0 violation / 0 decode-error / 0 send-error /
không disconnect sớm**, 13/14 assertion đạt; chỉ `craft_responses=0` do người chơi
offline không có item (blocker 1), không phải lỗi codec. Mọi `go test` qua.
Binary mới: xvrelay `c51348e7…`, clientclone `85949887…`. Lab đã tắt, cấu hình
BDS khôi phục (`gamemode=survival`, `transport=nethernet`).

### BDS 1.20.0.01 / 589 đã có (22:10)
Wayback hết 429; zip `bedrock-server-1.20.0.01.zip` (53,989,790 bytes, sha256
`d0bc841437e4c426380621ec1fc7a8f314c2bc59f6bef126a81c83095d9600c2`) giải nén tại
`D:/tmp/bds-hosts/1.20.0.01/`, port **19178/19179**, level `Rev12000`, `online-mode=false`,
`allow-cheats=true`, `enable-lan-visibility=false`. Boot thử: `Version: 1.20.0.01`,
`Server started.` Cả 8 codec 589…671 giờ đều có BDS thật để đo chiều ngược
(589 vẫn cần `-host-legacy-auth`).
