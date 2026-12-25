# Kế hoạch: thống kê văn phong cho tiếng Việt (2026-12-25)

## Vấn đề
`internal/stylestat` chỉ nhận chữ Hán (mẫu câu, mở đầu chỉ thời gian, khai thác cụm từ, cắt câu),
nên với văn tiếng Việt `patterns`, `top_phrases`, `opening_time_rate` gần như luôn rỗng.
`writer.md` và `editor.md` lại dựa vào các số này.

## Cách làm
- Chuẩn hoá NFC, chữ thường, tách âm tiết và dấu câu; so mẫu theo ranh giới từ Unicode
  (`\b` của RE2 chỉ hiểu ASCII).
- Tám nhóm mẫu câu giữ nguyên tên, thay regex bằng cách diễn đạt tiếng Việt.
- Cụm từ: 3–6 âm tiết trong cùng một mệnh đề, bỏ cụm bắt đầu/kết thúc bằng hư từ, đại từ; bỏ cụm chứa tên nhân vật.
- Cắt câu thêm `. ! ? …`; câu lặp tính từ 8 từ.
- Kết chương đo theo từ (ngắn ≤ 15 từ); trường `median_runes` đổi thành `median_words`.
- Bỏ qua dòng tiêu đề `Chương N` không có `#` khi tìm đoạn mở đầu.

## Kiểm chứng
Test đỏ rồi xanh; `go test ./...`; chạy thử trên sách thật trong `output/` (chỉ đọc).

## Ngoài phạm vi
Gợi nhớ phục bút, trích thoại, đếm `word_count` theo từ.

## Kết quả

Đã triển khai (nhánh `fix/stylestat-tieng-viet`). `gofmt` và `go vet` sạch; chạy thử trên
11 cuốn 32 chương trong `output/` đều ra số liệu. Còn lại: các cụm cửa miệng gối lên nhau (ví dụ
"bàn tay ba" và "tay ba ngón") vẫn chiếm hai chỗ trong top 8.
