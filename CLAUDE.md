# CLAUDE.md

Hướng dẫn định hướng cho AI agent / người đóng góp khi làm việc trong repo này.
Ngắn gọn có chủ đích — chi tiết nằm ở [README.md](README.md) và [docs/](docs/).

## Dự án là gì

`ainovel-cli` (module `github.com/voocel/ainovel-cli`, thư mục local `ainovel-chess`) là
engine sáng tác **tiểu thuyết dài hoàn toàn tự động**, do LLM điều khiển. Một **Engine** xác định
(Go) đọc sự thật trong store, định tuyến qua `flow/` rồi chạy trực tiếp ba agent **Architect /
Writer / Editor**; các phán định ngữ nghĩa (chọn kiểu quy hoạch, phân loại can thiệp, lối ra khi
thất bại) do **Arbiter** gọi một lần khi cần. Lớp **Host** là vỏ cho ba giao diện.

Đây là một bản **Việt hóa**: toàn bộ chuỗi runtime, comment và tài liệu đều bằng **tiếng
Việt**. Xem lịch sử ở [CHANGELOG.md](CHANGELOG.md).

## Ba entry point & cách chạy

Một binary, ba cổng vào (phân nhánh trong [cmd/ainovel-cli/main.go](cmd/ainovel-cli/main.go),
mã lớp giao diện ở [internal/entry/](internal/entry/)):

```bash
ainovel-cli                                  # TUI (mặc định) — internal/entry/tui
ainovel-cli --web [--port N]                 # Web UI (localhost:8765) — internal/entry/web
ainovel-cli --headless --prompt "..."        # headless/batch — internal/entry/headless
ainovel-cli --headless --prompt-file f.txt   # prompt từ tệp (chỉ với --headless)
ainovel-cli --version | update [ver] | eval  # phụ trợ
```

Lưu ý: `--prompt` / `--prompt-file` **chỉ** dùng được với `--headless`; `--port` chỉ với
`--web`. Chế độ Web có wizard lần đầu ngay trong trình duyệt, không qua setup terminal.

## Build & test

Không có `Makefile` — dùng lệnh Go tiêu chuẩn (Go 1.25.5):

```bash
go build ./cmd/ainovel-cli      # build binary
go build ./...                  # biên dịch toàn bộ (kiểm tra nhanh không vỡ)
go test ./...                   # chạy unit test
go test ./internal/bootstrap/   # test một package
```

> Trên Windows box hiện tại `go test ./...` thỉnh thoảng đỏ ngẫu nhiên với
> `TempDir RemoveAll cleanup: ... directory is not empty` (do môi trường, chạy lại là qua).
> Lỗi assert thì là lỗi thật.

## Bản đồ package (internal/)

| Package | Vai trò |
|---|---|
| `entry/{tui,web,headless}` | Ba cổng vào — đều là consumer mỏng của `host.Host`, không chứa logic sáng tác |
| `host/` | Engine điều phối: vòng chạy, khôi phục, cổng nghiệm thu chương, chiếu sự kiện |
| `flow/` | Định tuyến xác định từ sự thật → agent và nhiệm vụ kế tiếp |
| `arbiter/`, `llmcontract/`, `llmretry/` | Phán định ngữ nghĩa một lần; hợp đồng đầu ra có cấu trúc; thử lại |
| `revision/` | Tiếp nhận chương bị sửa bên ngoài (`/sync`) |
| `agents/` | Dựng agent + đóng gói/nén ngữ cảnh cho tiểu thuyết dài |
| `tools/` | Công cụ nguyên tử cho Architect/Writer/Editor (IO + ghi checkpoint), chỉ trả JSON sự kiện |
| `comicdraw/` | Gói lá thuần đồ hoạ: dựng trang truyện tranh ra PNG + SVG (bong bóng, lồng chữ tiếng Việt) |
| `store/` | Lưu bền vững: progress, checkpoints, drafts, outline, summaries, characters, world, signals |
| `domain/` | Model dữ liệu: Phase, Flow, Progress, Checkpoint, sự kiện, quy tắc chuyển trạng thái |
| `bootstrap/` | Nạp config + setup wizard + tích hợp provider (gồm `claude.go` cho Claude Code) |
| `diag/`, `eval/`, `rules/`, `userrules/`, `models/`, `stylestat/`, `notify/` | Chẩn đoán, đánh giá, quy tắc phong cách, registry model, thống kê văn phong, thông báo |

Tài sản nhúng (prompt, style, reference) ở [assets/](assets/), nạp qua `embed.FS`.

## Quy ước quan trọng (đọc trước khi sửa)

- **Ngôn ngữ**: giữ **tiếng Việt** cho mọi chuỗi runtime, comment, tài liệu mới. Đừng chèn
  lại tiếng Anh/Trung vào chuỗi hiển thị cho người dùng.
- **Iron rules kiến trúc** (xem [docs/architecture.md](docs/architecture.md)):
  - Tool **chỉ trả sự kiện**, không kèm chuỗi lệnh; bước kế tiếp do `flow/` tính lại từ sự thật.
  - Lịch trình nằm ở Go (Engine + `flow.Route`), LLM không quyết định khi nào dừng.
  - Thêm năng lực cho Web/TUI = **thêm handler gọi phương thức `host.Host`**, KHÔNG nhét
    logic vào package `host`. Web và TUI phải mirror nhau (theo tinh thần khi thêm Web UI).
- **Config**: `~/.ainovel/config.json` (toàn cục) → `./.ainovel/config.json` (dự án);
  không còn cờ `--config` (trừ lệnh `eval`). Giá trị `provider` là **tên key** trỏ vào `providers`, KHÔNG phải tên
  giao thức. Mẫu đầy đủ: [config.example.jsonc](config.example.jsonc).
- **Ghi tệp** dùng temp + fsync + rename (nguyên tử) — giữ nguyên khi đụng tới I/O của store.

## Tài liệu sâu hơn

- [docs/architecture.md](docs/architecture.md) — kiến trúc runtime, Phase/Flow, iron rules
- [docs/engine-arbiter.md](docs/engine-arbiter.md) — Engine + Arbiter
- [docs/plans/](docs/plans/) — **mọi kế hoạch triển khai lưu ở đây** (`YYYY-MM-DD-<chủ-đề>.md`)
- [docs/context-management.md](docs/context-management.md) — nén ngữ cảnh, tóm tắt phân tầng
- [docs/evaluation-system.md](docs/evaluation-system.md) — đánh giá chất lượng 7 chiều
- [docs/observability.md](docs/observability.md) — chẩn đoán & quan sát (`/diag`)
- [docs/refactor-flow-driven.md](docs/refactor-flow-driven.md) — thiết kế Flow Router
- [docs/user-rules-runtime.md](docs/user-rules-runtime.md) — quy tắc người dùng runtime
- [docs/huong-dan-su-dung.md](docs/huong-dan-su-dung.md) — hướng dẫn cho người mới (giao diện Web)
- [docs/claude-code.md](docs/claude-code.md) — dùng model Claude qua Claude Code
- [docs/export.md](docs/export.md) — xuất bản thảo đa định dạng (MD / TXT / EPUB)
- [docs/video.md](docs/video.md) — chuyển thể sách thành sản phẩm làm video (kịch bản / phân cảnh / thiết kế / prompt)
- [docs/audiobook.md](docs/audiobook.md) — tạo sách nói (mỗi chương một MP3) từ chương đã hoàn thành qua Vbee TTS
- [docs/comic.md](docs/comic.md) — làm truyện tranh: dựng trang hoàn chỉnh có bong bóng thoại, xuất PDF/CBZ/EPUB
- [CHANGELOG.md](CHANGELOG.md) — nhật ký thay đổi
