# ainovel-cli

Engine sáng tác tiểu thuyết dài AI hoàn toàn tự động. Engine xác định (deterministic) chạy trọn cuốn sách, còn mô hình được dùng đúng chỗ tại mỗi vị trí cần phán đoán: Engine định tuyến theo sự kiện để điều khiển ba agent sáng tác tự chủ Architect / Writer / Editor, việc phán quyết ngữ nghĩa đánh thức Arbiter khi cần. Từ một câu yêu cầu đến tiểu thuyết hoàn chỉnh, toàn bộ quá trình không cần can thiệp thủ công.

<p align="center">
  <img src="scripts/sample.gif" alt="ainovel-cli demo" width="800">
  <img src="scripts/novel.png" alt="ainovel-cli bg" width="800">
</p>

## Tính năng

- **Engine xác định + cộng tác đa agent** — Engine điều phối ba agent sáng tác tự chủ Architect / Writer / Editor theo bảng quyết định dựa trên sự kiện, vòng lặp chính không tốn LLM, hành vi kiểm thử vét cạn được
- **Phán quyết ngữ nghĩa kiểm toán được** — Chọn agent quy hoạch, phân loại can thiệp, lối ra khi thất bại... do Arbiter hoàn thành bằng một lần gọi, mỗi phán quyết được ghi đĩa và phát lại được. Càng đơn giản càng ổn định, từ chối biên soạn phức tạp
- **Khôi phục điểm dừng cấp Step** — Sau mỗi lần thực thi công cụ thành công sẽ ghi checkpoint, sau sự cố khôi phục chính xác đến bước plan/draft/check/commit
- **Quy hoạch cuộn hai tầng tập-arc** — Tiểu thuyết dài không còn quy hoạch tất cả chương một lần. Ban đầu chỉ quy hoạch khung xương 2 tập + các chương chi tiết của arc đầu tiên, arc/tập tiếp theo được Architect triển khai khi viết đến nơi, mỗi lần đều tham chiếu tóm tắt nội dung trước và trạng thái nhân vật, quy hoạch xa không rỗng tuếch
- **Đề xuất thông minh các chương liên quan** — Khi viết mỗi chương, tự động đề xuất chương lịch sử liên quan theo bốn chiều: phục bút, nhân vật xuất hiện, thay đổi trạng thái, mối quan hệ; kết hợp đoạn giới thiệu chương tiếp theo, đảm bảo tính liên tục của tiểu thuyết 500+ chương
- **Chiến lược ngữ cảnh thích ứng** — Tự động chuyển đổi toàn lượng / cửa sổ trượt / tóm tắt phân tầng theo tổng số chương, hỗ trợ tiểu thuyết 500+ chương
- **Xét duyệt chất lượng bảy chiều** — Editor xét duyệt theo bảy chiều: nhất quán thiết định, hành vi nhân vật, nhịp độ, mạch lạc tự sự, phục bút, hook, chất lượng thẩm mỹ; chiều thẩm mỹ chia nhỏ thành năm hạng mục: cảm giác miêu tả, thủ pháp tự sự, khả năng phân biệt đối thoại, chất lượng dùng từ, sức lay động cảm xúc; mỗi hạng mục phải trích dẫn nguyên văn làm bằng chứng
- **Can thiệp người dùng thời gian thực** — Chèn ý kiến sửa đổi vào ô nhập liệu bất kỳ lúc nào trong khi viết (không cần tạm dừng), hệ thống tự đánh giá phạm vi ảnh hưởng và viết lại các chương bị ảnh hưởng
- **Duyệt từng chương (tùy chọn)** — Mặc định vẫn hoàn toàn tự động; cần kiểm soát chặt thì dùng `/review on`, mỗi `/next` chỉ cho qua một chương mới, làm lại và khôi phục sự cố không tiêu nhầm lượt cho phép
- **Ba cổng vào TUI + Web + Headless** — Quan sát và can thiệp trên giao diện terminal hoặc trình duyệt, hoặc chạy liên tục không giao diện trên máy chủ, NAS, CI
- **Sản phẩm sau bản thảo** — Xuất MD / TXT / EPUB, chuyển thể thành bộ kịch bản làm video, tạo sách nói, làm truyện tranh
- **Hỗ trợ đa LLM** — Chuyển đổi tùy ý giữa OpenRouter / Anthropic / Gemini / OpenAI / Claude Code và nhiều nhà cung cấp khác

## Kiến trúc

Thiết kế cốt lõi: **tầng sự kiện xác định, tầng ngữ nghĩa tự chủ**. Các chuyển trạng thái liệt kê được do mã xác định thực hiện (Engine + Route); các phán đoán có biên rõ ràng được hỏi hàm LLM khi cần (Arbiter); sáng tác mở giao cho vòng lặp LLM tự chủ (Worker). Một câu: một Engine xác định tuần tự, ba Worker tự chủ, vài hàm Arbiter theo nhu cầu, một tầng sự kiện trên hệ thống tệp.

```
┌─────────────────────────────────────────────────┐
│             Host / Engine (xác định)            │
│  Đọc Store → Route → chạy thẳng Worker → lặp    │
│  Phán quyết khởi động / phân loại can thiệp /   │
│  bế tắc do thất bại → hỏi Arbiter khi cần       │
└────┬──────────┬──────────┬─────────────┬────────┘
     │          │          │             │
 ┌───▼─────┐ ┌──▼──────┐ ┌─▼───────┐ ┌───▼─────┐
 │Architect│ │ Writer  │ │ Editor  │ │ Arbiter │
 │(vòng LLM)│ │(vòng LLM)│ │(vòng LLM)│ │(hàm LLM)│
 └───┬─────┘ └──┬──────┘ └─┬───────┘ └─────────┘
     └──────────┼──────────┘
                │ Gọi công cụ (IO + checkpoint)
┌───────────────▼─────────────────────────────────┐
│                     Store                       │
│  Progress / Checkpoint / Outline / Drafts / ... │
└─────────────────────────────────────────────────┘
```

- **Engine** — Mỗi vòng đọc sự kiện từ Store, phân phối Worker theo bảng quyết định Route, thi hành quyết định, không tham gia phán đoán văn chương; khôi phục sự cố = đọc store chạy tiếp, không có phiên hội thoại nào phải khôi phục
- **Arbiter** — Phán quyết ngữ nghĩa được đánh thức khi cần (chọn agent quy hoạch, phân loại can thiệp người dùng, lối ra khi thất bại/bế tắc), sự kiện vào, quyết định có cấu trúc ra, mỗi phán quyết được ghi đĩa để kiểm toán và phát lại
- **Workers** — Architect / Writer / Editor mỗi agent là một vòng lặp sáng tác tự chủ với context độc lập, cộng tác qua các artifact trong Store
- **Tools** — IO nguyên tử theo từng tệp + phát lại lũy đẳng; việc nộp chương dùng Saga bền vững + checkpoint, chỉ trả JSON sự kiện, không kèm lệnh

### Nhiệm vụ của từng agent

| Agent | Nhiệm vụ | Công cụ |
|--------|------|------|
| **Arbiter** | Phán quyết ngữ nghĩa: chọn agent quy hoạch khi khởi động, phân loại can thiệp người dùng, lối ra khi thất bại/bế tắc | Không (một lần gọi LLM, xuất quyết định có cấu trúc) |
| **Architect** | Tạo tên sách, giới thiệu, tiền đề, dàn ý, hồ sơ nhân vật, quy tắc thế giới | `novel_context` `save_book` `save_foundation` |
| **Writer** | Tự chủ hoàn thành một chương: lên ý tưởng, viết, tự xét và nộp | `novel_context` `read_chapter` `plan_chapter` `draft_chapter` `check_consistency` `commit_chapter` |
| **Editor** | Đọc bản gốc, xét duyệt ở hai tầng cấu trúc và thẩm mỹ | `novel_context` `read_chapter` `save_review` `save_arc_summary` `save_volume_summary` |

### Luồng viết

```
Yêu cầu người dùng → Arbiter chọn agent quy hoạch → Architect quy hoạch khung + arc đầu → Writer viết từng chương → Editor xét duyệt cấp arc
                          (ghi phán quyết)                                                        ↑                      │
                                                                                                  ├── viết lại/đánh bóng ◄┘
                                                                                                  │
                                                                                   Architect triển khai arc/tập tiếp theo
                                                                                  (tham chiếu tóm tắt trước + ảnh chụp nhân vật)
```

"Bước tiếp theo giao cho ai" ở mỗi bước đều do bảng quyết định Route của Engine suy ra từ sự kiện trong Store (được khóa bằng test vét cạn hàng vạn tổ hợp), không tốn một lần gọi LLM nào.

Writer hoàn thành mỗi chương theo thứ tự cố định (nội dung viết hoàn toàn tự chủ, thứ tự gọi công cụ nghiêm ngặt):

1. `novel_context` — Tải ngữ cảnh (tóm tắt nội dung trước, phục bút, trạng thái nhân vật, quy tắc phong cách, đề xuất chương liên quan)
2. `read_chapter` — Đọc lại nội dung trước để lấy lại giọng văn và nhịp điệu
3. `plan_chapter` — Lên ý tưởng mục tiêu, xung đột, đường cong cảm xúc của chương
4. `draft_chapter` — Viết toàn bộ nội dung chương
5. `check_consistency` — Đối chiếu dữ liệu trạng thái để kiểm tra nhất quán (phải sau draft)
6. `commit_chapter` — Nộp bản cuối, ghi các trường sự kiện (`arc_end` / `next_chapter` / hòm phản hồi...) xuống đĩa, bước tiếp theo do Engine suy ra theo bảng quyết định Route

### Quy tắc chuyển trạng thái

Hệ thống chia trạng thái chạy thành hai tầng:

- **Phase** — Giai đoạn lớn, biểu thị tác phẩm đang ở giai đoạn thiết định, viết hay đã hoàn thành
- **Flow** — Luồng đang hoạt động, biểu thị hệ thống lúc này đang viết bình thường, xét duyệt, viết lại, đánh bóng hay xử lý can thiệp người dùng

#### Phase

`Phase` tuân theo quy tắc "chỉ tiến không lùi":

```text
init -> premise -> outline -> writing -> complete
  \-------> outline ------^
  \--------------> writing
```

Ý nghĩa:

- `init` — Nhiệm vụ đã tạo, chưa hình thành thiết định ổn định
- `premise` — Đã lưu tiền đề câu chuyện
- `outline` — Đã lưu dàn ý, có thể bước vào viết chính thức
- `writing` — Đã bước vào giai đoạn sáng tác chương
- `complete` — Luồng toàn bộ cuốn sách kết thúc

Giải thích quy tắc:

- Cho phép cập nhật đồng trạng thái, ví dụ `writing -> writing`
- Cho phép tiến lên, ví dụ `outline -> writing`
- Không cho phép lùi lại, ví dụ `writing -> premise`, `complete -> writing`

#### Flow

`Flow` chỉ mô tả luồng đang hoạt động trong giai đoạn viết, cho phép chuyển đổi giữa một số workflow:

```text
writing   -> reviewing / rewriting / polishing / steering / writing
reviewing -> writing / rewriting / polishing / steering / reviewing
rewriting -> writing / steering / rewriting
polishing -> writing / steering / polishing
steering  -> writing / reviewing / rewriting / polishing / steering
```

Ý nghĩa:

- `writing` — Tiếp tục chương tiếp theo bình thường
- `reviewing` — Editor đang xét duyệt
- `rewriting` — Xử lý các chương phải viết lại
- `polishing` — Xử lý các chương chỉ cần đánh bóng
- `steering` — Đang đánh giá và xử lý can thiệp người dùng

Giải thích quy tắc:

- Cho phép `writing -> reviewing`, ví dụ kích hoạt xét duyệt sau khi nộp chương
- Cho phép `reviewing -> rewriting/polishing/writing`, do kết quả xét duyệt quyết định
- Cho phép `steering -> writing/reviewing/rewriting/polishing`, do phạm vi ảnh hưởng của can thiệp quyết định
- Không cho phép nhảy bất thường rõ ràng, ví dụ `rewriting -> reviewing`

Các quy tắc này được ràng buộc thống nhất bởi kiểm tra nhẹ trong mã, tránh trạng thái bị lùi hoặc nhảy sang nhánh luồng không hợp lý.

### Quy hoạch cuộn tiểu thuyết dài

Phương án truyền thống quy hoạch tất cả chương một lần, đến 300+ chương thì dàn ý rỗng tuếch, nhịp độ như đang chạy cho xong tiến độ. Hệ thống này dùng **la bàn định hướng + quy hoạch cuộn theo tầm nhìn**, mô phỏng quy trình sáng tác thực tế của tác giả tiểu thuyết mạng:

```
Quy hoạch ban đầu               Khi arc kết thúc                    Khi tập kết thúc
┌──────────────────────┐    ┌───────────────────────┐    ┌───────────────────────┐
│ Hướng kết cục        │    │ Editor xét duyệt arc  │    │ Editor xét duyệt tập  │
│ (la bàn), khởi đầu   │    │ Tóm tắt arc + ảnh     │    │ Tóm tắt tập           │
│ 2 tập, sau theo nhu  │ →  │ chụp nhân vật         │ →  │ Architect tự chủ tạo  │
│ cầu; chương chi tiết │    │ Architect triển khai  │    │ tập tiếp + cập nhật   │
│ arc 1; nhân vật +    │    │ arc tiếp, Writer      │    │ la bàn                │
│ thế giới quan        │    │ viết tiếp             │    │                       │
└──────────────────────┘    └───────────────────────┘    └───────────────────────┘
```

- **La bàn định hướng (Compass)** — Hướng kết cục + các tuyến dài đang hoạt động + ước tính quy mô, Architect cập nhật ở mỗi ranh giới tập, hướng câu chuyện tiến hóa được theo sáng tác
- **Tạo theo nhu cầu** — Viết xong tập hiện tại, Architect tự chủ tạo tập tiếp theo dựa trên nội dung đã viết. Quy hoạch ban đầu tạo 2 tập làm điểm khởi đầu
- **Arc khung xương** — Chỉ có goal + ước tính số chương, đến nơi mới triển khai chương chi tiết
- **Tinh chỉnh dần dần** — Mỗi lần triển khai đều tham chiếu tóm tắt nội dung trước, ảnh chụp nhân vật, quy tắc phong cách, càng viết về sau càng chính xác
- **Mẫu nhịp điệu thông dụng** — Arc trưởng thành-đột phá / đối kháng thi đấu / khám phá-phát hiện / ân oán-xung đột / chuyển tiếp thường ngày, mỗi loại có mật độ tham chiếu và ánh xạ đề tài phù hợp

### Quản lý ngữ cảnh tiểu thuyết dài

Tiểu thuyết 500+ chương dùng tóm tắt ba cấp + đường ống nén bốn cấp + đề xuất thông minh:

```
Tập (Volume) → Tóm tắt tập
└── Arc → Tóm tắt arc + Ảnh chụp nhân vật + Quy tắc phong cách
    └── Chương (Chapter) → Tóm tắt chương (cửa sổ trượt 3 chương gần nhất)
```

- **Tóm tắt phân tầng** — Gần dùng tóm tắt chương, tầm trung dùng tóm tắt arc, xa dùng tóm tắt tập, nén từng tầng không mất thông tin
- **Đề xuất chương liên quan** — Khi viết mỗi chương, tra ngược lịch sử theo bốn chiều: phục bút, nhân vật xuất hiện, thay đổi trạng thái, mối quan hệ; đề xuất Writer đọc lại theo nhu cầu
- **Đoạn giới thiệu chương tiếp** — Tải dàn ý chương tiếp theo, giúp Writer thiết kế hook cuối chương và nối phục bút
- **Phát hiện ranh giới arc** — Tự nhận diện kết thúc arc/tập, kích hoạt xét duyệt, tạo tóm tắt và triển khai arc/tập tiếp theo

#### Đường ống nén ngữ cảnh

Khi hội thoại vượt cửa sổ ngữ cảnh của mô hình, nén dần theo thứ tự chi phí từ thấp đến cao:

```
ToolResultMicrocompact → LightTrim → StoreSummaryCompact → FullSummary
  Dọn kết quả công cụ cũ   Cắt văn bản dài   Nén bằng store, không LLM   LLM tóm tắt dự phòng
```

- **StoreSummaryCompact** — Dành riêng cho Writer, dùng tóm tắt chương, ảnh chụp nhân vật, sổ phục bút có sẵn trong store thay thế trực tiếp tin nhắn cũ, không tốn chi phí LLM
- **FullSummary tùy chỉnh cho tiểu thuyết** — Writer dùng prompt tóm tắt hướng đến tính liên tục tự sự, yêu cầu giữ trạng thái nhân vật, manh mối phục bút, mục chờ sửa sau xét duyệt, điểm neo phong cách
- **Gói khôi phục sau nén** — Sau FullSummary tự chèn kế hoạch chương hiện tại, dàn ý và ảnh chụp nhân vật, tránh Writer "mất trí nhớ"
- **Bộ ngắt mạch** — Nén thất bại liên tiếp thì tự bỏ qua và cảnh báo rõ ràng, dùng chế độ nửa mở, lượt sau tự thử lại
- **Ước tính Token CJK** — Tiếng Trung `runes × 1.5`, không bị ước thấp như `bytes/4` khiến nén kích hoạt trễ
- **Thanh sức khỏe TUI gradient** — Mức dùng ngữ cảnh xanh (<70%) → vàng (70-85%) → đỏ (>85%) hiển thị thời gian thực

## Bắt đầu nhanh

```bash
# Cài đặt một lệnh (macOS / Linux, không cần Go)
curl -fsSL https://raw.githubusercontent.com/voocel/ainovel-cli/main/scripts/install.sh | sh

# Cài đặt phiên bản cụ thể
curl -fsSL https://raw.githubusercontent.com/voocel/ainovel-cli/v1.2.3/scripts/install.sh | sh -s -- v1.2.3

# Hoặc cài qua Go
go install github.com/voocel/ainovel-cli/cmd/ainovel-cli@latest

# Xem phiên bản / Cập nhật lên phiên bản mới nhất
ainovel-cli --version
ainovel-cli update

# Lần chạy đầu tiên tự vào quy trình hướng dẫn (chọn Provider → nhập API Key → Base URL → tên mô hình)
ainovel-cli
```

> Windows hoặc cài thủ công: vào [Releases](https://github.com/voocel/ainovel-cli/releases/latest) tải gói tương ứng nền tảng.
> Script cài đặt tải danh sách SHA256 từ cùng GitHub Release, kiểm tra khớp mới giải nén và cài binary.

### Giao diện Web

Ngoài TUI trên terminal, có thể dùng bàn làm việc trực quan trong trình duyệt (giao diện tiếng Việt). Đây là cổng vào song song với TUI / headless, bên dưới tái sử dụng cùng một engine `host.Host`, không thay đổi logic sáng tác.

```bash
ainovel-cli --web                 # Mặc định lắng nghe 127.0.0.1:8765 và tự mở trình duyệt
ainovel-cli --web --port 9000     # Chỉ định cổng (tự dùng cổng rảnh khi bị chiếm)
```

- **Chỉ máy cục bộ**: cố định bind `127.0.0.1`, không phơi ra ngoài, không cần đăng nhập.
- **Hướng dẫn lần đầu**: khi chưa cấu hình, hoàn thành thiết lập Provider / API Key / mô hình ngay trong trình duyệt.
- **Tính năng**: xem trực tiếp luồng sáng tác, can thiệp (steer), tạm dừng / tiếp tục, xem tiến độ / dàn ý / nhân vật, xuất Markdown/TXT/EPUB (mặc định cả 3), chuyển mô hình và cường độ suy luận, cùng tạo quy hoạch, nhập truyện, hồ sơ hành văn, chẩn đoán, làm video, sách nói, truyện tranh. Một số lệnh (`/review`, `/next`, `/sync`, `/config`, `/start`) hiện dùng trong TUI.
- **Thời gian thực và kết nối lại**: sự kiện, nội dung streaming, trạng thái được đẩy qua SSE; tải lại trang tự khôi phục bằng ảnh chụp nhanh + phát lại.

Mỗi tiểu thuyết cũng được bind vào thư mục khởi động, nhất quán với TUI. Hướng dẫn cho người mới: [docs/huong-dan-su-dung.md](docs/huong-dan-su-dung.md).

### Chế độ Headless

`--headless` không cần TUI, phù hợp chạy liên tục trên máy chủ, NAS, CI hoặc tác vụ nền. Chế độ này không có hướng dẫn cấu hình lần đầu; hãy chạy `ainovel-cli` một lần để cấu hình, hoặc tự tạo `~/.ainovel/config.json`.

```bash
# Khởi động nhiệm vụ mới với một câu yêu cầu
ainovel-cli --headless --prompt "Viết một tiểu thuyết huyền huyễn dài, nhân vật chính khởi đầu từ thị trấn biên giới nhỏ"

# Đọc yêu cầu từ tệp
ainovel-cli --headless --prompt-file prompt.txt

# Khôi phục nhiệm vụ chưa xong trong cùng thư mục
ainovel-cli --headless
```

`--prompt` và `--prompt-file` chỉ dùng được ở chế độ Headless và không được chỉ định cùng lúc. Nội dung streaming của mô hình ghi ra stdout, sự kiện chạy ghi ra stderr, log đầy đủ lưu ở `logs/headless.log` trong thư mục tác phẩm.

### Docker

Ảnh Docker phù hợp chạy tác vụ dài headless trên máy chủ/NAS, cũng có thể dùng `-it` để vào TUI. Nên mount thư mục cấu hình và tác phẩm vào máy chủ:

```bash
mkdir -p config workspace

# TUI
docker run --rm -it \
  -v "$PWD/config:/root/.ainovel" \
  -v "$PWD/workspace:/workspace" \
  ghcr.io/voocel/ainovel-cli:latest

# Headless
docker run --rm \
  -v "$PWD/config:/root/.ainovel" \
  -v "$PWD/workspace:/workspace" \
  ghcr.io/voocel/ainovel-cli:latest \
  --headless --prompt "Viết một tiểu thuyết huyền huyễn dài, nhân vật chính khởi đầu từ thị trấn biên giới nhỏ"
```

Cũng có thể dùng Compose:

```bash
docker compose run --rm ainovel
docker compose run --rm ainovel --headless --prompt "Viết một truyện ngắn huyền bí"
```

Sau khi vào TUI, giai đoạn khởi động hỗ trợ hai kiểu tương tác trước:

- `Bắt đầu nhanh`: một câu đi thẳng vào sáng tác
- `Cùng tạo quy hoạch`: đối thoại nhiều lượt với AI để làm rõ yêu cầu, **bên phải đồng bộ thời gian thực bản nháp lệnh sáng tác đã sắp xếp**; mỗi lượt AI chủ động đưa 1-3 gợi ý dẫn dắt, nhấn liên tiếp phím số để ghép vào ô nhập, sửa rồi gửi, nhấn `Ctrl+S` để bắt đầu sáng tác chính thức

Cả hai chế độ cuối cùng đều hội tụ thành cùng một lệnh sáng tác, rồi vào cùng một engine.

Nếu đã có sẵn thiết định thế giới hoặc dàn ý dài, có thể tạo sách mới trực tiếp từ tệp ở màn hình chào:

```text
/start ./outline.md
```

`/start` lấy toàn văn tệp làm yêu cầu sáng tác ban đầu, giao Architect sắp xếp thành thiết định nội bộ và dàn ý động, không coi nội dung tệp là chương đã hoàn thành. Nhập tiểu thuyết đã có để viết tiếp vẫn dùng `/import`.

### Quản lý nhiều tiểu thuyết

Mỗi tiểu thuyết được bind vào thư mục khởi động, sản phẩm lưu ở `{cwd}/output/novel/`. Đổi thư mục khởi động = đổi tiểu thuyết, `cd` về thư mục cũ khởi động = tự khôi phục từ checkpoint gần nhất. Cấu hình `~/.ainovel/config.json` dùng chung toàn cục, không cần sao chép.

### Tệp cấu hình

Lần chạy đầu tiên, quy trình hướng dẫn tự tạo `~/.ainovel/config.json`. Trong TUI có thể gõ `/config` để thêm hoặc sửa Provider, lưu nhiều model và đặt cửa sổ ngữ cảnh cho từng model; lưu xong có hiệu lực ngay. `/model` dùng để chuyển giữa các model đã lưu.

Cũng có thể tạo tệp cấu hình thủ công, tham chiếu `config.example.jsonc` ở thư mục gốc kho. Quy trình hướng dẫn lần đầu cũng sao chép một bản đến `~/.ainovel/config.example.jsonc` để xem offline.

```jsonc
{
  "provider": "openrouter",
  "model": "google/gemini-2.5-flash",
  "reasoning_effort": "medium",
  "providers": {
    "openrouter": {
      "api_key": "sk-or-v1-xxx",
      "base_url": "https://openrouter.ai/api/v1",
      "models": [
        { "name": "google/gemini-2.5-flash", "context_window": 200000 },
        { "name": "google/gemini-2.5-pro", "context_window": 1000000 }
      ],
      "extra": {
        "user_agent": "my-client/1.0",
        "headers": { "X-Custom-Client": "my-client" }
      }
    }
  },
  "style": "default"
}
```

#### Thứ tự tìm tệp cấu hình (sau ghi đè trước)

1. `~/.ainovel/config.json` — Cấu hình toàn cục
2. `./.ainovel/config.json` — Ghi đè cấp dự án (tùy chọn)

> `.ainovel/` cấp dự án là bản phản chiếu của `~/.ainovel/` toàn cục: cùng cấu trúc, chỉ đổi thư mục gốc từ home sang dự án hiện tại. Cấu hình để ở `./.ainovel/config.json`, quy tắc viết để ở `./.ainovel/rules/*.md` (xem "Khử mùi AI và quy tắc tùy chỉnh" bên dưới). Thư mục này chứa khóa bí mật, đã mặc định thêm vào `.gitignore`.

Quy tắc ghi đè:

- Trường vô hướng theo kiểu sau ghi đè trước, ví dụ `provider`, `model`, `reasoning_effort`, `style`
- `providers` và `roles` hợp nhất theo key, mục cùng tên ghi đè theo từng trường bên trong
- Trường chưa điền kế thừa cấu hình tầng trên, ví dụ cấp dự án chỉ viết `base_url` thì vẫn giữ `api_key` của cấu hình toàn cục
- Không hỗ trợ dùng chuỗi rỗng để xóa giá trị tầng trên; cần xóa thì sửa trực tiếp tệp cấu hình ưu tiên cao hơn

> ⚠️ Giá trị của `provider` (cũng như `roles.*.provider`) là **tên key** trong `providers` — một con trỏ, không phải tên giao thức. Nếu cấp dự án chuyển `provider` sang tài khoản không có trong `providers` toàn cục, phải bổ sung thông tin xác thực (`api_key` / `base_url`) ở cấp dự án, nếu không khi khởi động sẽ báo "chưa cấu hình thông tin xác thực".

`providers.<name>.models` là danh sách đối tượng model tùy chọn: `name` là tên model gửi cho Provider, `context_window` là cửa sổ nén ngữ cảnh riêng của model, `json_schema` là ghi đè ba trạng thái cho đầu ra có cấu trúc gốc (`true` xác nhận hỗ trợ, `false` xác nhận không hỗ trợ, bỏ qua thì theo năng lực của adapter). Proxy tùy chỉnh hoặc nơi năng lực phụ thuộc model cụ thể nên khai rõ. Mảng chuỗi kiểu cũ vẫn đọc được, lần lưu tiếp theo qua `/config` sẽ chuẩn hóa thành danh sách đối tượng. Nếu chưa cấu hình, hệ thống dự phòng về các model cùng Provider đã xuất hiện trong cấu hình.

Cửa sổ ngữ cảnh được phân giải theo thứ tự "giá trị riêng của model → `context_window` cấp trên kiểu cũ → registry model → dự phòng 200K". Nó chỉ ảnh hưởng thời điểm nén cục bộ, không đổi giới hạn request thực của API.

`/config` chỉ để **sửa định nghĩa Provider** (giao thức / API Key / Base URL / kho model), không quyết định "đang dùng model nào" — đổi model và cường độ suy luận hãy dùng `/model`. Danh sách model hỗ trợ `↑↓` chọn dòng, `←→` chọn trường, `Enter` sửa tại chỗ ID model hoặc cửa sổ ngữ cảnh, `Delete` xóa; thêm model mới ngay ở cuối danh sách. Cửa sổ nhập được số nguyên, `128K`, `1M`, để trống nghĩa là tự phân giải. Lưu sẽ **ghi vào tệp cấu hình đang có hiệu lực** — thư mục dự án có `./.ainovel/config.json` thì ghi vào đó, không thì ghi `~/.ainovel/config.json` — và áp dụng nóng ngay. Sửa thường chỉ bổ sung đoạn Provider tương ứng; sửa ID model tường minh thì đồng thời di chuyển các tham chiếu ở cấp trên, vai và fallback trong cùng một lần ghi nguyên tử. Model đang được tham chiếu không xóa trực tiếp được, cần chuyển đi ở `/model` trước. API Key luôn được che khi nhập.

Trong chi tiết Provider, API Key và Base URL sửa được tại chỗ, Key đã có chỉ hiện đầu đuôi đã che; "Kiểm tra kết nối" gửi một request thật tối thiểu bằng bản nháp hiện tại và model đã chọn, có thể tốn chút lượng dùng API, nhưng kết quả không chặn việc lưu và không tự hạ cấp. Các cấu hình nâng cao như `extra`, `extra_body`, `stream_idle_timeout` vẫn sửa trong tệp cấu hình mà giao diện hiển thị.

`reasoning_effort` là cường độ suy luận mặc định, giá trị hợp lệ `off` / `low` / `medium` / `high` / `xhigh` / `max`; bỏ qua hoặc chuỗi rỗng nghĩa là theo mặc định của model/provider. `roles.<role>.reasoning_effort` ghi đè theo vai, chưa cấu hình thì kế thừa cấp trên. Cường độ suy luận có hiệu lực theo "ý định × năng lực": cấu hình lưu **ý định gốc** bạn chọn, lúc gửi mới kẹp theo **năng lực model hiện tại** của vai đó — chuyển sang model yếu hơn chỉ hạ giá trị áp dụng lúc ấy, ý định lưu không đổi, chuyển lại model mạnh sẽ tự khôi phục. Bảng `/model` khi đổi provider, model hoặc cường độ suy luận sẽ ghi vào tệp cấu hình đang có hiệu lực (giống `/config`).

`providers.<name>.api` chỉ có hiệu lực với `type: "openai"` hoặc `openai` tích hợp sẵn, chọn endpoint giao thức OpenAI: `chat` (mặc định, `base_url + /chat/completions`) hoặc `responses` (`base_url + /responses`). Nếu `base_url` đã có đường dẫn (như `/api/v3` của Volcano Ark) thì giữ nguyên; chỉ điền tên miền thì mặc định dùng `/v1` của OpenAI. Proxy loại Codex thường cần đặt `responses`.

`providers.<name>.extra` là cấu hình cấp provider, truyền cho HTTP client bên dưới, hợp để đặt các trường nhận diện proxy như `user_agent`, `headers`, `anthropic_beta`; `providers.<name>.extra_body` mới là tham số mở rộng thân request, đừng nhầm hai thứ.

## Báo cáo chẩn đoán

Gõ `/diag` trong TUI để chẩn đoán các sản phẩm output của tiểu thuyết hiện tại, đưa ra phát hiện và đề xuất cải thiện thực hiện được.

Chẩn đoán gồm bốn chiều:

- **Luồng** — Vòng lặp viết lại bị kẹt, lệnh chuyển hướng chưa tiêu thụ, trạng thái phase/flow bất thường, số chương nhảy cóc
- **Chất lượng** — Điểm thấp kéo dài ở chiều xét duyệt, tỷ lệ thực hiện khế ước, tỷ lệ viết lại, số chữ chương bất thường
- **Quy hoạch** — Phục bút đình trệ, la bàn lỗi thời, dàn ý cạn kiệt, thiếu tóm tắt
- **Ngữ cảnh** — Nhân vật biến mất, khoảng trống dòng thời gian, dữ liệu quan hệ đình trệ

Mỗi phát hiện gồm: mô tả vấn đề, bằng chứng dữ liệu, đề xuất cải thiện (chỉ rõ prompt/flow/config).

`/diag` đồng thời ghi một tệp `meta/diag-export.md` **đã ẩn danh** (bỏ nội dung tiểu thuyết, chỉ giữ khung hành vi như gọi công cụ, chuỗi lỗi, số lần lặp). Khi gặp lỗi vòng lặp / ngắt quãng, dán tệp này vào GitHub issue là đủ.

## Hồ sơ hành văn

Đặt bài tham chiếu vào thư mục `simulate/` ở thư mục khởi động, rồi gõ `/simulate` trong TUI. Hệ thống đọc đệ quy các tệp `.txt`, `.md`, `.markdown`, dùng model architect phân tích ngữ liệu và ghi vào:

```text
output/novel/meta/simulation_profile.json
```

Chạy `/simulate` lần nữa sẽ bỏ qua tệp chưa đổi theo `relative_path + sha256`; không có nội dung mới hay thay đổi thì báo "hồ sơ đã là mới nhất" và không gọi LLM. Đã có hồ sơ mà `simulate/` có bài mới hoặc sửa đổi thì hệ thống tổng hợp tiếp trên hồ sơ gốc.

Cũng có thể nhập hồ sơ đã tạo trước đó, tránh phân tích lại cùng một bộ bài:

```text
/simulate
/importsim ./profile.json
```

`/importsim` chỉ nhận JSON `simulation_profile.v1` do tính năng này tạo, hợp nhất theo dấu vân tay ngữ liệu, nguồn trùng bị bỏ qua. Chỉ nhập hồ sơ từ nguồn tin cậy; nội dung nhập sẽ thành tham chiếu ngữ cảnh cho Agent. Hồ sơ được chèn vào `novel_context` ở dạng compact, Architect, Writer, Editor đều đọc được; mỗi Agent chỉ học cấu trúc, nhịp điệu, hook và thủ pháp thu hút độc giả, không sao chép câu chữ hay thiết định độc quyền.

## Tiếp nhận bản sửa tay

Bạn có thể sửa trực tiếp các chương đã hoàn thành trong `output/novel/chapters/*.md`. Hệ thống nhận biết thay đổi theo SHA-256 của nội dung đã tiếp nhận, không dựa vào thời gian sửa tệp:

```text
/sync --check   # Chỉ liệt kê các chương thay đổi, không gọi model
/sync           # Tiếp nhận thay đổi, dựng lại tóm tắt, dòng thời gian, phục bút, quan hệ, trạng thái và trí nhớ phong cách
```

Khi phát hiện thay đổi chưa tiếp nhận, khôi phục sáng tác, tiếp tục nhập liệu và `/next` đều yêu cầu chạy `/sync` trước, tránh sự kiện cũ tiếp tục dẫn dắt chương mới. `/sync` không sửa văn bản của bạn; model chỉ trích xuất lại sự kiện chương đầy đủ và sở thích phong cách tái sử dụng được từ bản mới, còn phiên bản tệp, chiếu trạng thái và khôi phục sự cố do chương trình xử lý xác định. Xét duyệt, tóm tắt arc/tập và ảnh chụp nhân vật bị ảnh hưởng sẽ hết hiệu lực và được Editor tạo bù; thay đổi tình tiết sẽ giao Architect cập nhật kế hoạch trước khi viết tiếp.

## Nhập

Gõ `/import <đường dẫn tệp>` trong TUI để **biên dịch ngữ nghĩa** một tiểu thuyết đã có vào dự án. Một lần khởi động gắn với một cuốn sách (`output/novel` trong thư mục khởi động), nên thường nhập ngay ở **màn hình chào của một thư mục mới** — đây là cách thứ ba để bắt đầu một cuốn sách, song song với "nhập yêu cầu" và "cùng tạo"; khi engine đang sáng tác thì lệnh bị từ chối. Đường ống chạy theo giai đoạn: chụp nhanh tệp nguồn (ingest) → LLM nhận diện ranh giới chương (segment) → xác nhận phân tách → trích xuất sự kiện từng chương (analyze) → quy nạp phân tầng tiền đề / nhân vật / thế giới quan / dàn ý phân tầng / la bàn (synthesize) → công bố Foundation chính thức và ghi từng chương (publish). Ranh giới chương do model phán quyết theo ngữ nghĩa, không phụ thuộc quy tắc tiêu đề cứng; phía Go chỉ quản tọa độ, kiểm tra độ phủ, tính lũy đẳng và thứ tự.

Luồng điển hình gồm ba bước — nhập, đối chiếu, chờ xong:

```text
/import ~/truyen-cua-toi.txt     # (1) Khởi động: bảng hiện tiến độ, dừng lại sau khi phân tách xong
                                 # (2) Đối chiếu danh sách tiêu đề chương: nhấn y để xác nhận
                                 # (3) Tự chạy phân tích → tổng hợp → công bố, xong dừng ở bước nghiệm thu
```

Phân tách sai? Nhấn Esc đóng bảng, mô tả bằng ngôn ngữ tự nhiên rồi nhận diện lại (sẽ dừng lại để đối chiếu):

```text
/import --guide=Màn chuyển X cũng là chương riêng     # Chỉ dẫn được chứa khoảng trắng, đặt cuối lệnh
```

Các tùy chọn (ba tùy chọn đầu được lưu bền, khôi phục sau sự cố vẫn tuân theo):

```text
/import ~/truyen-cua-toi.txt --yes           # Không người trông: tự chấp nhận phân tách và chạy hết
/import ~/truyen-cua-toi.txt --story=closed  # Trả lời trước khi trạng thái truyện không rõ: đã hết (closed) / còn tiếp (open)
/import ~/truyen-cua-toi.txt --continue      # Nhập xong viết tiếp luôn, không dừng nghiệm thu
/import                                      # Không tham số: khôi phục lần nhập dang dở
```

Điều kiện và khôi phục:

- Chỉ nhập vào **sách trống** (chưa có chương hoàn thành), không hỗ trợ ghép sách khác vào tác phẩm đã có; tệp nguồn là `txt`/`md`, mã hóa UTF-8 / GB18030 (tự nhận diện, không giải mã chắc chắn được thì báo lỗi rõ).
- Sản phẩm mỗi giai đoạn nằm trong workspace `meta/import/` và gắn với dấu vân tay đầu vào: gián đoạn hay thất bại thì chạy lại `/import` chỉ làm phần còn thiếu, không gọi model lặp lại, không cần nhớ "đã đến chương mấy". Còn lần nhập dang dở thì màn hình chào sẽ nhắc tiến độ; trước khi khôi phục xong, engine bị chặn để không viết tiếp trên bán thành phẩm. Phản hồi thô của lần model trả lỗi được giữ ở `meta/import/failures/`.
- Trạng thái truyện bị tổng hợp đánh giá là `uncertain` thì đường ống dừng, chạy lại với `--story=open|closed`.
- Mặc định sau công bố đặt một Hold nghiệm thu, chờ bạn xác nhận mới viết tiếp; `--continue` bỏ Hold này (chế độ review vẫn cần `/next`).
- Ba hàm ngữ nghĩa của nhập có thể chỉ định mức model riêng trong `roles` (xem [Dùng mô hình khác nhau cho từng vai](#dùng-mô-hình-khác-nhau-cho-từng-vai)).

> Bản gốc được lưu nguyên từng chữ thành chương đã hoàn thành, nên nhập phù hợp với "viết tiếp cùng một cuốn sách". Nếu chỉ muốn mượn thiết định để sáng tác mới, hãy bắt đầu một cuốn sách mới như bình thường và mô tả phong cách thiết định trong yêu cầu.

## Xuất

Gõ `/export` trong TUI để hợp nhất và xuất các chương đã hoàn thành. **Mặc định xuất cùng lúc 3 định dạng** — Markdown, TXT và EPUB — vào `{novelDir}/{Tên sách}.{md,txt,epub}`. Xuất là thao tác chỉ đọc, lấy được "sản phẩm giai đoạn hiện tại" bất kỳ lúc nào giữa chừng, không ảnh hưởng engine đang chạy.

Đường dẫn được hiểu là **đường dẫn base** (không có đuôi định dạng):

- **Để trống / không kèm đuôi** → xuất cả **3 tệp** `.md` + `.txt` + `.epub`.
- **Kèm đuôi nhận biết** `.md` / `.txt` / `.epub` → chỉ xuất **đúng 1 định dạng** đó.

```text
/export                            # 3 tệp .md/.txt/.epub tại {novelDir}/{Tên sách}.*
/export ~/anh-sang                 # base không đuôi → 3 tệp ~/anh-sang.md/.txt/.epub
/export ~/anh-sang.md              # đuôi .md  → chỉ Markdown
/export ~/anh-sang.txt             # đuôi .txt → chỉ TXT
/export ~/anh-sang.epub            # đuôi .epub → chỉ EPUB (Apple Books / WeChat Reading / Kindle converter đọc được)
/export from=10 to=30 --overwrite  # Khoảng chương + ghi đè (vẫn ra 3 tệp)
/export from=10 ~/x.epub --overwrite
```

- **MD (Markdown)** — Tiêu đề ATX: tên sách `# Tên sách`, đầu tập `## Tập N — Tiêu đề` (chỉ khi dàn ý phân tầng), mỗi chương `## Chương N — Tiêu đề`; thân chương giữ nguyên văn. Dễ đọc và dễ convert tiếp (pandoc → DOCX/PDF…).
- **TXT** — `《Tên sách》` → phân cách tập → nội dung chương (tiểu thuyết phân tầng tự thêm phân cách tập). Hai loại dữ liệu nội bộ **không vào bản xuất**: premise (bản thiết kế sáng tác, chứa độc giả mục tiêu / vùng cấm viết..., dành cho tác giả và engine) và phân cách arc (với độc giả, arc là cấu trúc nội bộ quá vụn). Trình xuất thống nhất tạo "Chương N Tiêu đề", tiêu đề lặp do writer tự viết trong nội dung bị loại bỏ.
- **EPUB** — Container chuẩn EPUB 3, gồm tên sách, metadata giới thiệu, trang bìa, mục lục và XHTML tách theo chương, định danh dẫn xuất ổn định từ nội dung (xuất lại cùng cuốn sách, trình đọc coi là bản cập nhật). Không kèm ảnh bìa.

Chương chưa hoàn thành trong khoảng sẽ bị bỏ qua và hiển thị trong kết quả, không tính là lỗi. Chi tiết (quy tắc đường dẫn, hợp đồng API Web): [docs/export.md](docs/export.md).

## Chuyển thể video, sách nói, truyện tranh

Ba khả năng làm việc trên dữ liệu sách đã viết, dùng được trong TUI và Web:

| Lệnh TUI | Nút Web | Sản phẩm | Tài liệu |
|---|---|---|---|
| `/video` | **🎬 Làm video** | Định hướng mỹ thuật, hồ sơ nhân vật/đạo cụ, kịch bản, phân cảnh, prompt ảnh/video | [docs/video.md](docs/video.md) |
| `/sachnoi` | **🎧 Sách nói** | Mỗi chương một MP3 qua Vbee TTS, kèm danh sách phát và mục lục (tính phí theo số ký tự — chạy thử `to=1` trước) | [docs/audiobook.md](docs/audiobook.md) |
| `/truyentranh` | **▤ Truyện tranh** | Trang truyện tranh hoàn chỉnh có bong bóng thoại tiếng Việt, đóng gói PDF/CBZ/EPUB | [docs/comic.md](docs/comic.md) |

#### Dùng mô hình khác nhau cho từng vai

Qua trường `roles` để gán model khác nhau cho các agent, vai chưa cấu hình dùng model mặc định:

```jsonc
{
  "provider": "openrouter",
  "model": "google/gemini-2.5-flash",
  "reasoning_effort": "medium",
  "providers": {
    "openrouter": { "api_key": "sk-or-v1-xxx", "base_url": "https://openrouter.ai/api/v1" },
    "anthropic": { "api_key": "sk-ant-xxx" }
  },
  "roles": {
    "writer": { "provider": "anthropic", "model": "claude-sonnet-4", "reasoning_effort": "high" },
    "architect": { "provider": "openrouter", "model": "google/gemini-2.5-pro", "reasoning_effort": "low" }
  }
}
```

Các vai cấu hình được: `architect` / `writer` / `editor`, cùng ba mức cho hàm ngữ nghĩa của đường ống nhập `import_segment` / `import_analyze` / `import_synthesize` (chưa cấu hình thì dùng architect; có thể trỏ bước phân tách mang tính cơ học sang model rẻ hơn). Arbiter dùng chung model default, hiện không mở cấu hình vai riêng. Vai `coordinator` cũ không còn; nếu cấu hình cũ còn khai thì bị bỏ qua kèm cảnh báo.

#### Proxy tùy chỉnh

Chọn Provider bất kỳ rồi điền địa chỉ proxy, hoặc dùng Custom Proxy và chỉ định loại giao thức API. `api_key` của proxy tùy chỉnh là tùy chọn; proxy không cần xác thực thì bỏ qua:

```jsonc
{
  "provider": "my-proxy",
  "model": "gpt-4o",
  "providers": {
    "my-proxy": {
      "type": "openai",
      "base_url": "https://proxy.example.com/v1",
      "extra": {
        "user_agent": "my-client/1.0",
        "headers": { "X-Custom-Client": "my-client" }
      }
    }
  }
}
```

Các Provider được hỗ trợ: `openrouter` / `anthropic` / `gemini` / `openai` / `deepseek` / `qwen` / `glm` / `grok` / `mimo` / `ollama` / `bedrock` / `claude-code` và bất kỳ proxy tùy chỉnh nào.

### Dùng gói thuê bao Claude Code (tự động / tự chọn model)

Có thể dùng chính bộ mô hình trong Claude Code (Opus 4.8, Opus 4.7, Sonnet 4.6, Haiku 4.5) để viết truyện mới và viết tiếp truyện hiện có, với hai chế độ: **tự động chọn** model theo vai, hoặc **tự chọn tay** trong bảng `/model`.

> 📖 Hướng dẫn đầy đủ (thiết lập Meridian, preset, xử lý sự cố): [docs/claude-code.md](docs/claude-code.md).

**Lưu ý xác thực (quan trọng):** engine bên dưới (`litellm`) chỉ xác thực Anthropic bằng `x-api-key`, **không** đăng nhập gói thuê bao trực tiếp trong app được. Có **hai cách hợp lệ**:

- **Dùng thuê bao (qua Agent SDK):** chạy một cầu nối nội bộ đi qua **Claude Agent SDK chính thức** — ví dụ [Meridian](https://github.com/rynfar/meridian): `npm i -g @rynfar/meridian` → `claude login` → `meridian` (mở `http://127.0.0.1:3456`, nói giao thức Anthropic Messages). Usage rút từ **hạn mức Agent SDK** của gói (Pro $20 / Max 5x $100 / Max 20x $200 mỗi tháng, tính theo giá API, có trần). ⚠️ **Không** dùng proxy phát lại token OAuth thẳng lên `api.anthropic.com` — vi phạm điều khoản và đã bị chặn từ 4/2026.
- **Dùng API key (trả theo token):** đặt `base_url = https://api.anthropic.com` và `api_key = sk-ant-...`. Không có trần tháng — hợp cho truyện dài.

1. **Chuẩn bị backend:** khởi động cầu nối Meridian ở `http://127.0.0.1:3456` (đường thuê bao), hoặc chuẩn bị một API key (đường trả theo token).
2. **Thiết lập:** chạy `ainovel-cli` (hoặc `--web`), ở wizard chọn **"Claude Code"**, để Base URL mặc định `http://127.0.0.1:3456` — hoặc đổi thành `https://api.anthropic.com` + điền API key, rồi đồng ý **bật preset tự-chọn cân bằng**. Wizard dựng sẵn provider `claude-code` (type anthropic) kèm danh mục 4 model.
3. **Tự chọn tay:** gõ `/model` (TUI) hoặc mở bảng Mô hình (Web) — 4 model Claude hiện sẵn để đổi theo từng vai.
4. **Tự động chọn (2 preset):** gõ `/model auto` (TUI) hoặc bấm nút **"Tự chọn: Chuẩn / Tiết kiệm"** (Web):

| Vai trò | **Chuẩn** (`/model auto`) | **Tiết kiệm** (`/model auto tietkiem`) |
|---|---|---|
| Writer | `claude-opus-4-8` · high | `claude-sonnet-4-6` · high |
| Architect | `claude-opus-4-8` · high | `claude-sonnet-4-6` · medium |
| Editor | `claude-sonnet-4-6` · medium | `claude-sonnet-4-6` · medium |

Model mặc định (dùng cho Arbiter và hiển thị trên thanh MÔ HÌNH) đổi theo vai Writer của preset.

- **Chuẩn** — chất lượng cao nhất: Opus cho viết prose + dựng thế giới.
- **Tiết kiệm** — bỏ Opus (khoản tốn nhất vì Writer chạy mỗi chương), Writer/Architect/Editor đều dùng Sonnet. Rẻ hơn đáng kể mà prose vẫn ở mức Sonnet — hợp khi hạn mức eo hẹp hoặc viết truyện rất dài.

Mọi thay đổi được ghi vào `~/.ainovel/config.json`. Muốn chỉnh riêng vai nào thì đổi tay trong `/model` (ví dụ đưa Editor lên Opus, hoặc hạ Writer xuống `claude-haiku-4-5`). Để viết tiếp truyện hiện có: `cd` vào thư mục truyện cũ rồi khởi động — engine tự khôi phục và viết tiếp bằng model Claude đã chọn.

Ví dụ khối `providers.claude-code` (tham chiếu `config.example.jsonc`):

```jsonc
{
  "provider": "claude-code",
  "model": "claude-sonnet-4-6",
  "reasoning_effort": "medium",
  "providers": {
    "claude-code": {
      "type": "anthropic",
      "base_url": "http://127.0.0.1:3456",
      "models": ["claude-opus-4-8", "claude-opus-4-7", "claude-sonnet-4-6", "claude-haiku-4-5"]
    }
  },
  "roles": {
    "writer":    { "provider": "claude-code", "model": "claude-opus-4-8",   "reasoning_effort": "high" },
    "architect": { "provider": "claude-code", "model": "claude-opus-4-8",   "reasoning_effort": "high" },
    "editor":    { "provider": "claude-code", "model": "claude-sonnet-4-6", "reasoning_effort": "medium" }
  }
}
```

### Tùy chỉnh proxy Anthropic (nâng cao)

Nếu proxy dùng giao thức Anthropic và chỉ cho client Claude Code truy cập, đặt `type` là `anthropic`, `anthropic_beta` ở tầng trên của `extra`, các HTTP header như Stainless đặt trong `extra.headers`:

```jsonc
{
  "provider": "claude-code-proxy",
  "model": "claude-sonnet-4-6",
  "providers": {
    "claude-code-proxy": {
      "type": "anthropic",
      "api_key": "sk-xxx",
      "base_url": "https://proxy.example.com",
      "extra": {
        "user_agent": "claude-code/2.1.183",
        "anthropic_beta": "claude-code-20250219",
        "headers": {
          "X-Stainless-Lang": "js",
          "X-Stainless-Package-Version": "0.94.0",
          "X-Stainless-Runtime": "node"
        }
      }
    }
  }
}
```

Nếu proxy dùng giao thức OpenAI/NewAPI và chỉ cho client Codex truy cập, đặt `type` là `openai`, dùng `extra.user_agent` ghi đè mặc định `litellm-go/0.1`, và truyền header nhận diện Codex trong `extra.headers`. `Session_id` và `X-Codex-Turn-Metadata` trong ví dụ nên thay bằng giá trị ngẫu nhiên ổn định; chúng tương thích cả mẫu chuyển tiếp Codex của New API lẫn kiểm tra dấu vân tay `x-codex-*` của sub2api:

```jsonc
{
  "provider": "codex-proxy",
  "model": "gpt-5.4",
  "providers": {
    "codex-proxy": {
      "type": "openai",
      "api_key": "sk-xxx",
      "base_url": "https://proxy.example.com/v1",
      "models": [
        { "name": "gpt-5.4", "context_window": 400000 },
        { "name": "gpt-5.4-mini" },
        { "name": "MiniMax-M3", "context_window": 1000000 }
      ],
      "api": "responses",
      "extra": {
        "user_agent": "codex-tui/0.142.3 (Mac OS 26.5.1; arm64) Apple_Terminal/470.2 (codex-tui; 0.142.3)",
        "headers": {
          "Originator": "codex-tui",
          "Session_id": "replace-with-random-session-id",
          "X-Codex-Turn-Metadata": "replace-with-random-turn-metadata"
        }
      }
    }
  }
}
```

Về `api_key`:

- Giao diện được quản lý như `openrouter` / `anthropic` / `gemini` / `openai` / `deepseek` / `qwen` / `glm` / `grok` / `mimo` thường cần `api_key`
- `ollama` và `bedrock` cho phép không điền `api_key`; Bedrock cần cấu hình `region`, `access_key_id`, `secret_access_key` (tùy chọn `session_token`) trong `extra`
- Proxy tùy chỉnh đã chỉ định rõ `type` cho phép không điền `api_key`

Ví dụ cấu hình `ollama` cục bộ:

```jsonc
{
  "provider": "ollama",
  "model": "qwen3:latest",
  "providers": {
    "ollama": {
      "base_url": "http://localhost:11434/v1"
    }
  }
}
```

### Phong cách viết

Chuyển đổi qua trường `style` trong tệp cấu hình:

- `default` — Phong cách thông dụng
- `suspense` — Huyền bí trinh thám
- `fantasy` — Kỳ huyễn tiên hiệp
- `romance` — Ngôn tình

### Khử mùi AI và quy tắc tùy chỉnh

Tích hợp sẵn một baseline khử mùi AI (mặc định xuất xưởng): danh sách đen cơ học (câu mẫu / từ mệt mỏi, có trong mã `rules.SystemDefaults()`, kiểm tra xác định khi commit) + tiêu chí ngữ nghĩa `assets/references/anti-ai-tone.md` (chèn vào writer / editor để tránh và làm bằng chứng).

Muốn chồng thêm sở thích của mình **không cần sửa mã nguồn**: trong thư mục `~/.ainovel/rules/` (toàn cục, đặt `.md` bất kỳ, hợp nhất theo thứ tự từ điển tên tệp) hoặc `./.ainovel/rules/` (riêng cuốn sách này, cùng hình thức), **viết sở thích bằng lời thường là được** (ví dụ: "nhân vật chính đừng viết thành thánh mẫu", "dùng nhiều cảm nhận cơ thể", "mỗi chương khoảng 3000 chữ", "không xuất hiện 'ở một mức độ nào đó'") — không cần định dạng, không cần YAML. Hệ thống dùng model chuẩn hóa các yêu cầu này thành ảnh chụp quy tắc của cuốn sách (khoảng số chữ / từ cấm / ngưỡng từ mệt mỏi và ràng buộc có cấu trúc khác + sở thích phong cách), tự tuân theo khi viết, tự kiểm tra cơ học khi commit; baseline cơ học cho câu mẫu AI và từ mệt mỏi đã tích hợp sẵn, không viết vẫn dùng được, quy tắc gần nhất ghi đè và cộng hưởng với baseline.

### Văn phong tùy chỉnh (Voice Layer)

Tiêu chuẩn viết và tiêu chí khử mùi AI cũng ghi đè trực tiếp được, **không cần sửa mã, không cần biên dịch lại**. Thư mục ghi đè có hai cấp: `<thư mục output>/style/` (riêng cuốn sách, đi theo sách — khôi phục cùng cuốn sách trên máy khác vẫn nạp cùng văn phong) > `~/.ainovel/style/` (toàn cục). Cấu trúc:

```
style/
├── voice.md                          # Phần nối thêm cho tiêu chuẩn viết (giữ bản tích hợp, yêu cầu của bạn nối sau, ưu tiên cao hơn)
├── anti-ai-tone.md                   # Phần nối thêm cho tiêu chí khử mùi AI (tương tự)
├── styles/
│   └── xianxia.md                    # Thêm phong cách riêng (tên tệp là tên phong cách, đặt style: xianxia trong config)
│                                     # (trùng tên bản tích hợp như fantasy.md thì thay thế toàn bộ)
└── genres/
    └── xianxia/
        └── style-references.md       # Tham chiếu đề tài của phong cách đó (thay thế cả tệp)
```

Ghi nhớ nhanh: **văn bản chỉ dẫn (voice / anti-ai-tone) thì nối thêm, preset phong cách (styles / genres) thì thay cả tệp**. Ưu tiên của phần nối thêm là chỉ dẫn cho model; ràng buộc cần cưỡng chế cơ học (từ cấm, số chữ) hãy viết ở thư mục rules phía trên. Thay đổi có hiệu lực sau khi khởi động lại (khôi phục điểm dừng chính xác đến bước, khởi động lại không tốn gì). Prompt giao thức thực thi không mở cho ghi đè — bất biến cộng tác được bảo vệ ở tầng công cụ, nên bạn yên tâm sửa văn phong mà không làm hỏng hệ thống. Chi tiết thiết kế: [docs/voice-layer.md](docs/voice-layer.md).

## Cấu trúc đầu ra

Tất cả dữ liệu sáng tác (chương, dàn ý, nhân vật, tiến độ...) lưu trong thư mục output. Chạy lại sau khi gián đoạn sẽ tự tiếp tục từ tiến độ lần trước. Xóa thư mục output là bắt đầu lại từ đầu.

```
output/{novel_name}/
├── book.md             # Tên sách và giới thiệu (bản đọc được)
├── chapters/           # Bản cuối (Markdown)
│   ├── 01.md
│   └── ...
├── summaries/          # Tóm tắt chương (JSON)
├── drafts/             # Bản nháp chương
├── reviews/            # Báo cáo xét duyệt
├── timeline.jsonl      # Sự kiện dòng thời gian (log nối thêm)
├── timeline.md         # Dòng thời gian bản đọc được
├── premise.md          # Tiền đề câu chuyện
├── outline.json        # Dàn ý chương phẳng (chỉ gồm chương đã triển khai)
├── layered_outline.json # Dàn ý phân tầng (chế độ dài)
├── characters.json     # Hồ sơ nhân vật
├── world_rules.json    # Quy tắc thế giới
├── meta/
│   ├── book.json       # Nguồn sự thật duy nhất về thông tin tác phẩm
│   ├── compass.json    # La bàn định hướng kết cục (chế độ dài)
│   ├── progress.json   # Trạng thái tiến độ
│   ├── foreshadow.json # Sổ phục bút
│   ├── state_changes.jsonl # Log thay đổi trạng thái nhân vật
│   ├── style_rules.json # Quy tắc văn phong (đúc kết ở ranh giới arc)
│   ├── snapshots/      # Ảnh chụp trạng thái nhân vật (truyện dài)
│   └── checkpoints.jsonl # Checkpoint cấp Step (nối thêm sau mỗi công cụ thành công)
```

## Khôi phục điểm dừng

Viết một tiểu thuyết dài có thể mất hàng giờ, thậm chí nhiều ngày; sự cố giữa chừng, mất mạng, Ctrl+C đều thường gặp. Hệ thống **tự khôi phục khi chạy lại trong cùng thư mục**, không cần thao tác thủ công.

### Các tình huống khôi phục

| Thời điểm gián đoạn | Hành vi khôi phục |
|---|---|
| Giai đoạn quy hoạch (đang dựng thế giới quan/dàn ý) | Kiểm tra thiết định đã lưu, tự bổ sung phần còn thiếu |
| Một chương đang viết (có bản nháp chưa nộp) | Viết tiếp từ chương đó, đọc bản nháp đã có |
| Xét duyệt đang tiến hành | Kích hoạt lại xét duyệt của Editor |
| Hàng đợi viết lại/đánh bóng chưa xong | Tiếp tục xử lý các chương chờ viết lại |
| Triển khai arc/tập bị gián đoạn (đã xét duyệt nhưng chưa triển khai arc tiếp) | Tự phát hiện arc/tập khung xương, kích hoạt Architect triển khai |
| Can thiệp người dùng chưa xong | Chèn lại lệnh can thiệp lần trước |
| Gián đoạn khi đang viết bình thường | Tiếp tục từ chương tiếp theo |

### Nguyên lý hoạt động

Mọi sản phẩm sáng tác được lưu bền trong `output/`. Sau mỗi lần công cụ thực thi thành công sẽ ghi checkpoint (`meta/checkpoints.jsonl`). Khi khởi động lại:

1. Đọc `progress.json` + checkpoint gần nhất + tín hiệu chờ xử lý
2. Tạo lệnh khôi phục chính xác đến cấp step (ví dụ: "draft chương 7 đã lưu đĩa, hãy tiếp tục check_consistency")
3. Engine tính lại định tuyến trực tiếp từ store rồi chạy tiếp — không có phiên hội thoại nào phải khôi phục, tính lũy đẳng của checkpoint đảm bảo phân phối lại vẫn an toàn

> Ghi tệp dùng thao tác nguyên tử temp + fsync + rename, mất điện giữa lúc ghi cũng không hỏng dữ liệu đã có.

## Duyệt từng chương

Mặc định hệ thống dùng chế độ `auto`, tự chủ sáng tác liên tục. Khi cần đọc duyệt từng chương và không muốn viết tiếp trong lúc đang đọc, bật cổng duyệt xác định:

```text
/review on   # Bật duyệt từng chương; xong việc hiện tại thì chờ trước chương mới kế tiếp
/next        # Chỉ cho qua chương kế tiếp; xét duyệt và bảo trì cấu trúc arc/tập cần thiết vẫn tự chạy
/review off  # Trở lại tự động; nếu đang dừng thì nhập lệnh tiếp tục để khởi động Engine
```

Lượt cho phép gắn với số chương cụ thể. Chỉ khi trạng thái khôi phục khi nộp đã được xóa sạch và commit checkpoint đã lưu đĩa thì lượt mới bị tiêu, nên sự cố giữa lúc nộp không khiến viết thừa chương. Viết lại, đánh bóng, xét duyệt và bảo trì cấu trúc không phải "chương mới", không bị cổng chặn.

## Can thiệp thời gian thực (Steer)

Trong khi sáng tác có thể chèn ý kiến sửa đổi qua ô nhập liệu bất kỳ lúc nào, **không cần tạm dừng hay khởi động lại**.

### Chế độ TUI

Sau khi khởi động sáng tác, ô nhập dưới cùng tự chuyển sang chế độ can thiệp:

```
❯ Đưa tuyến cảm xúc lên chương 4, tăng thêm cảnh đối đầu giữa nam và nữ chính
```

Nhấn Enter, hệ thống tự:
1. Ghi lệnh can thiệp vào `run.json` (dùng khi khôi phục sự cố)
2. Arbiter phán quyết ngay (câu hỏi được trả lời trong vài giây; thao tác điều khiển được áp an toàn ở ranh giới chương)
3. Thực hiện theo phán quyết: sửa thiết định giao Architect, viết lại chương đã có thì Editor xếp hàng đợi, quy tắc viết được lưu ngay — mỗi phán quyết kiểm toán và phát lại được

### Ví dụ can thiệp

| Lệnh can thiệp | Phản hồi có thể của hệ thống |
|---|---|
| "Đổi nhân vật chính thành nữ" | Sửa thiết định nhân vật, đánh giá các chương đã viết có cần viết lại không |
| "Đưa tuyến cảm xúc lên chương 4" | Điều chỉnh dàn ý, có thể viết lại chương 4 và các chương sau |
| "Thêm một nhân vật phản diện" | Cập nhật hồ sơ nhân vật và quy tắc thế giới, giới thiệu ở các chương sau |
| "Nhịp độ quá chậm, đẩy nhanh tiến độ" | Điều chỉnh mật độ dàn ý các chương sau |
| "Viết đến chương 20" | Sáng tác liên tục đến khi chương 20 nộp ổn định rồi tạm dừng |

## Triết lý thiết kế

> **Tầng sự kiện xác định, tầng ngữ nghĩa tự chủ.** Mô hình được tự do ở nơi không thể kiểm chứng (viết gì, viết thế nào), bị ràng buộc ở nơi kiểm chứng được (thứ tự, tính lũy đẳng, giai đoạn).

### Chia ba, càng đơn giản càng ổn định

- **Chuyển trạng thái liệt kê được thuộc về mã** — "Tiếp theo giao cho ai" là đọc sự kiện tra bảng (hàm thuần `flow.Route`, test vét cạn hàng vạn tổ hợp), tỷ lệ lỗi gần 0, không tốn LLM
- **Phán đoán có biên rõ thuộc về Arbiter** — Chọn agent quy hoạch, phân loại can thiệp, lối ra khi thất bại: sự kiện vào, quyết định có cấu trúc ra, kiểm tra cơ học làm lưới đỡ, mỗi phán quyết ghi đĩa phát lại được
- **Sáng tác mở thuộc về Worker** — Trong một chương Writer hoàn toàn tự chủ; công cụ thất bại trả lỗi có cấu trúc kèm gợi ý lối ra để LLM tự sửa
- **Mã hóa cứng biên giới, không mã hóa cứng phán đoán** — Mã chỉ giữ các bất biến chứng minh được; lựa chọn sáng tác không liệt kê được giao cho model, không lấy từ khóa, ngưỡng điểm hay bảng quy tắc giả làm sự thấu hiểu
- **Công cụ chỉ trả sự kiện** — IO nguyên tử theo tệp + lỗi tường minh + phát lại lũy đẳng; nộp chương dùng Saga bền vững + checkpoint, giá trị trả về là trường JSON sự kiện (`final_verdict` / `pending_rewrites` / `arc_end`), không kèm chuỗi lệnh nào
- **Lan can sự kiện, không phải lan can hành vi** — CheckpointDeltaGuard của Worker chỉ công nhận sản phẩm đã ghi đĩa: chưa nộp mà muốn nghỉ sẽ bị chặn; khi model cư xử đúng thì lan can không tốn gì
- **Từ chối biên soạn phức tạp** — Không task queue, không policy engine. Một vòng lặp tuần tự + một bảng quyết định + vài hàm phán quyết là toàn bộ luồng điều khiển
- **Model càng mạnh lợi ích càng lớn** — Chất lượng sáng tác và phán quyết tăng theo nâng cấp model; vỏ xác định không cần sửa dòng nào

### Vòng kín hoàn toàn tự động

Nhập một câu, đầu ra tiểu thuyết hoàn chỉnh:

```
"Viết một tiểu thuyết huyền bí" → Dựng thế giới quan → Thiết kế nhân vật → Quy hoạch dàn ý
                → Viết từng chương → Xét duyệt chất lượng → Tự động viết lại
                → Tóm tắt cấp arc → Ảnh chụp nhân vật → Thành sách hoàn chỉnh
```

- **Engine điều phối xác định** — Mỗi vòng đọc tầng sự kiện, phân phối theo bảng quyết định, không phiên, không chuyển tiếp; khôi phục sự cố = đọc store chạy tiếp
- **Writer tự chủ sáng tác** — Mỗi chương độc lập hoàn thành vòng kín plan → draft → check → commit
- **Editor tự chủ xét duyệt** — Phân tích vấn đề cấu trúc xuyên chương, đưa ra phán quyết và phạm vi ảnh hưởng
- **Architect tự chủ xây dựng** — Suy ra thiết định hoàn chỉnh từ một câu yêu cầu, tự triển khai quy hoạch tiếp ở ranh giới arc/tập (tham chiếu hòm phản hồi dàn ý Writer ghi lại)
- **Quản lý phục bút tự động** — Cài, thúc đẩy, thu hồi đều do Agent tự theo dõi
- **Điều tiết nhịp độ tự động** — Theo dõi lịch sử tuyến tự sự và loại hook, tránh các chương liên tiếp giống cấu trúc

### Tách sự kiện và lệnh

Công cụ chỉ trả sự kiện, "bước tiếp theo" được Engine tính lại từ tầng sự kiện mỗi vòng:

- `commit_chapter` / `save_review` ghi sự kiện có cấu trúc (`final_verdict` / `pending_rewrites` / `arc_end` / hòm phản hồi dàn ý), không kèm chuỗi `[Hệ thống]` nào
- `flow.Route` đọc `Progress` + `Outline` và các sự kiện khác để suy ra lệnh tiếp theo; mọi thay đổi bảng quyết định phải sửa đặc tả vét cạn trước rồi mới sửa cài đặt
- Quyết định ngữ nghĩa (phán quyết) đều ghi vào `meta/decisions.jsonl`: kiểm toán, phát lại offline, hồi quy A/B

Nhờ vậy lệnh không bị gọi chuỗi nuốt mất, cũng không trôi dạt trong sản phẩm công cụ. Sửa lỗi luồng chỉ cần sửa một nhánh + một dòng đặc tả.

## Ngăn xếp công nghệ

- **Go 1.25** — Ngôn ngữ chính
- **[agentcore](https://github.com/voocel/agentcore)** — Nhân Agent cực giản (tool-calling + streaming)
- **[litellm](https://github.com/voocel/litellm)** — Thích ứng giao diện LLM thống nhất
- **[Bubble Tea](https://github.com/charmbracelet/bubbletea)** — Framework TUI terminal

## Tài liệu thêm

- [CHANGELOG.md](CHANGELOG.md) — nhật ký thay đổi
- [CLAUDE.md](CLAUDE.md) — định hướng cho AI agent / người đóng góp
- [docs/architecture.md](docs/architecture.md) — kiến trúc runtime
- [docs/huong-dan-su-dung.md](docs/huong-dan-su-dung.md) — hướng dẫn người mới (giao diện Web)
- [docs/claude-code.md](docs/claude-code.md) — dùng model Claude qua Claude Code
- [docs/export.md](docs/export.md) — xuất bản thảo đa định dạng (MD / TXT / EPUB)
- [docs/video.md](docs/video.md) · [docs/audiobook.md](docs/audiobook.md) · [docs/comic.md](docs/comic.md) — video, sách nói, truyện tranh
- [docs/](docs/) — quản lý ngữ cảnh, đánh giá, quan sát, nhập truyện, voice layer...

## Giấy phép

MIT

Dự án này tích cực tham gia và công nhận [cộng đồng linux.do](https://linux.do/).
