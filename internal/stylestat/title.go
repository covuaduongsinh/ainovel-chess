package stylestat

import (
	"strings"
	"unicode/utf8"
)

// TitleScanBytes giới hạn độ dài quét và giữ lại của tiêu đề dùng cho thống kê, không giới hạn chính văn chương.
const TitleScanBytes = 4096

// TitleFromChapter ưu tiên lấy dòng không rỗng đầu tiên của bản thảo cuối, giữ Markdown và số chương cho thống kê định dạng;
// không có dòng đầu dùng được thì mới lùi về tiêu đề trong tóm tắt. Sao chép độc lập để cache tiêu đề không giữ cả buffer chương.
func TitleFromChapter(text, summaryTitle string) string {
	text = clipTitlePrefix(strings.TrimPrefix(text, "\ufeff"))
	for text != "" {
		line, rest, _ := strings.Cut(text, "\n")
		if title := strings.TrimSpace(line); title != "" {
			return strings.Clone(title)
		}
		text = rest
	}
	return strings.Clone(strings.TrimSpace(clipTitlePrefix(summaryTitle)))
}

func clipTitlePrefix(s string) string {
	if len(s) <= TitleScanBytes {
		return s
	}
	s = s[:TitleScanBytes]
	// Cắt theo UTF-8 tối đa để lại ba byte đuôi chưa trọn.
	for i := 0; i < utf8.UTFMax-1 && len(s) > 0 && !utf8.ValidString(s); i++ {
		s = s[:len(s)-1]
	}
	return s
}
