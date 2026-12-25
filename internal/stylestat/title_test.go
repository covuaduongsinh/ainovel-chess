package stylestat

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTitleFromChapter(t *testing.T) {
	for _, tc := range []struct {
		name, text, summary, want string
	}{
		{"ưu tiên bản thảo cuối", "\n  # Chương 1: Gió Nổi  \nchính văn", "Chương 9 Tiêu đề cũ", "# Chương 1: Gió Nổi"},
		{"không bịa số chương", "# Gió Nổi\nchính văn", "Chương 1 Gió Nổi", "# Gió Nổi"},
		{"lùi về tóm tắt", " \n\t", "  Chương 1 Gió Nổi  ", "Chương 1 Gió Nổi"},
		{"đầu vào rỗng", "", "", ""},
		{"BOM và xuống dòng", "\ufeff\r\n# Chương 1: Gió Nổi\r\nchính văn", "Tiêu đề cũ", "# Chương 1: Gió Nổi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TitleFromChapter(tc.text, tc.summary); got != tc.want {
				t.Fatalf("tiêu đề dùng cho thống kê = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTitleFromChapterClipsOnUTF8Boundary(t *testing.T) {
	for _, text := range []bool{false, true} {
		long := "# Chương 1: " + strings.Repeat("ả", TitleScanBytes)
		var got string
		if text {
			got = TitleFromChapter(long+"\nchính văn", "Tiêu đề tóm tắt")
		} else {
			got = TitleFromChapter("", long)
		}
		if len(got) == 0 || len(got) > TitleScanBytes || !utf8.ValidString(got) || !strings.HasPrefix(got, "# Chương 1: ") {
			t.Fatalf("tiêu đề dài phải giữ tiền tố UTF-8 hợp lệ: bytes=%d valid=%v", len(got), utf8.ValidString(got))
		}
	}
}
