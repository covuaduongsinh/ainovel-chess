# Kế hoạch đồng bộ repo gốc `voocel/ainovel-cli` (2026-12-25)

## Hiện trạng

| Mục | Giá trị |
|---|---|
| Điểm rẽ nhánh | `6342dc3` (2026-06-30) |
| Fork `main` | `aa160d8`, hơn điểm rẽ 28 commit (Việt hoá, Web UI, /video, sách nói, truyện tranh) |
| `upstream/main` | `25bd75c` (2026-11-28), hơn điểm rẽ 101 commit |
| Merge thử | 149 xung đột nội dung, 32 xung đột sửa/xoá |
| Dòng tiếng Trung upstream thêm/sửa | ~8.300 (code 3.320, test 2.994, docs 1.554, assets 360) |

Thay đổi lớn của upstream: Engine + Arbiter thay vòng lặp Coordinator; bỏ `ask_user`; viết lại
`/import`; đồng bộ sửa chương (`internal/revision`); cổng nghiệm thu từng chương; `/reopen`;
`/config` đa model; structured output; khoá thư mục sách; thông báo Windows; kiểm tra phiên bản.

## Phạm vi

- Đồng bộ `upstream/main`. **Không** lấy nhánh `upstream/v1` (nhánh phát triển song song, chưa vào main).
- Giữ toàn bộ tính năng riêng của fork: Web UI, `/video` (adapt), sách nói Vbee, truyện tranh,
  dossier, quản lý dự án, provider Claude Code, launcher `.bat`, xuất MD.
- Giữ quy ước tiếng Việt cho chuỗi runtime, prompt, comment, tài liệu.

## Cách làm

Merge thật (không rebase, không cherry-pick) để lần sau git tự biết điểm chung.

1. Tạo nhánh `sync/upstream-2026-12` từ `main`; `merge.conflictstyle=diff3`, `git merge --no-commit upstream/main`.
2. Xung đột sửa/xoá: xoá theo upstream (fork chỉ dịch các tệp này, không thêm tính năng).
3. Giải xung đột song song theo nhóm tệp tách rời: host; imp/sim/exp; store/domain/revision;
   tools; TUI; assets + tài liệu; phần còn lại (bootstrap, agents, arbiter, flow, diag, rules…).
4. Chuyển tính năng fork sang API mới (Web UI, adapt, tts, comic, dossier; bỏ luồng ask_user trên Web).
5. Rà chữ Hán còn sót; `go build ./...`, `go vet ./...`, `go test ./...`.
6. Review độc lập, sửa lỗi phát hiện.
7. Cập nhật `CHANGELOG.md`, `CLAUDE.md`; commit merge; đẩy nhánh, merge vào `main`, đẩy `origin`.

## Tiêu chí hoàn thành

- `go build ./...` và `go vet ./...` sạch.
- `go test ./...`: không có lỗi mới so với nền trước merge. Nền (trên `main`, do môi trường Windows):
  `TestLoadConfig_ValidMergeWorks`, `TestRun_FallbackFileNameWhenNovelNameEmpty`,
  `TestStopGuard_DefaultBlockMessageWaitsForHost`, `TestCommandChannelEnvAndStdin`, `TestReplaceExecutable`.
- Không còn chữ Hán trong chuỗi hiển thị (trừ chỗ cố ý xử lý văn bản tiếng Trung, ví dụ nhận diện chương khi nhập).
- Web UI khởi động được và các API chính trả lời.

## Rủi ro

- Hằng chuỗi ghép cặp giữa prompt và code Go phải dịch khớp hai phía.
- Dự án sách cũ: upstream có lớp tự di trú dữ liệu; cần kiểm thử, chưa chạy trên sách thật.
- `agentcore` 1.7.7 → 1.8.3 có thể đổi API mà tính năng fork đang dùng.

## Ngoài phạm vi (ghi nhận)

`server.log` và 4 tệp rác của test notify đang được git theo dõi trên `main` — nên gỡ ở một commit riêng.
