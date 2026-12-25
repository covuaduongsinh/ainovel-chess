package utils

// ThinkingSep là dấu phân cách giữa đoạn suy nghĩ và phần nội dung chính.
// observer chèn dấu này trước đoạn suy nghĩ, TUI dựa vào đó để đổi kiểu hiển thị.
const ThinkingSep = "\x02"

// TruncateRunes cắt theo rune và thêm dấu ba chấm; trong phạm vi n thì trả nguyên.
func TruncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}
