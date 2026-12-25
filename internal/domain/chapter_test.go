package domain

import "testing"

// Dòng tiêu đề chương ở đầu chính văn do hệ thống sinh thống nhất: mọi kiểu viết tiêu đề đều bị bỏ, dòng đầu khác thuộc chính văn.
func TestChapterBody(t *testing.T) {
	cases := []struct {
		name, in, title, want string
	}{
		{"plain body untouched", "Hắn nhìn ra cửa sổ.", "Người Về Trong Mưa", "Hắn nhìn ra cửa sổ."},
		{"strip h1 title", "# Chương 1: Người Về Trong Mưa\n\nHắn nhìn ra cửa sổ.", "Người Về Trong Mưa", "Hắn nhìn ra cửa sổ."},
		{"strip h2 with chapter token", "## Chương hai\n\nHắn nhìn ra cửa sổ.", "", "Hắn nhìn ra cửa sổ."},
		{"strip plain chapter heading", "Chương 200 Trên Vạch Ba Trượng\n\nDấu khắc dòng chảy ngược.", "Trên Vạch Ba Trượng", "Dấu khắc dòng chảy ngược."},
		{"strip heading with quote marks", "Chương 186 «Trước Khi Chảy Ngược»\n\nDấu khắc dòng chảy ngược.", "Trước Khi Chảy Ngược", "Dấu khắc dòng chảy ngược."},
		{"strip heading with another title", "Chương 5: Tiêu đề cũ\nChính văn.", "Tiêu đề mới", "Chính văn."},
		{"strip bare title", "Lò Đan Đầu Tiên\n\n    Lửa lò bùng lên.", "Lò Đan Đầu Tiên", "    Lửa lò bùng lên."},
		{"strip h1 matching chapter title", "# Làng Biên Ải\n\nTrời chưa sáng.", "Làng Biên Ải", "Trời chưa sáng."},
		{"keep body even if no header", "Câu đầu chính văn.\nCâu thứ hai.", "", "Câu đầu chính văn.\nCâu thứ hai."},
		{"keep prose starting with chapter word", "Chương trình hôm sau, hắn lật sổ.\nChính văn.", "Sổ", "Chương trình hôm sau, hắn lật sổ.\nChính văn."},
		{"keep non-chapter heading", "# Lời mở đầu\nHắn nhìn ra cửa sổ.", "Làng Biên Ải", "# Lời mở đầu\nHắn nhìn ra cửa sổ."},
		{"keep h1 not matching title", "# Tiểu mục khác\nChính văn.", "Làng Biên Ải", "# Tiểu mục khác\nChính văn."},
		{"strip cjk chapter heading", "第200章 三丈线上\n\n回流的刻点。", "", "回流的刻点。"},
		{"single line header only", "# Chương 1", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ChapterBody(c.in, c.title); got != c.want {
				t.Fatalf("ChapterBody(%q, %q) = %q, want %q", c.in, c.title, got, c.want)
			}
		})
	}
}

// Bản thảo cuối thống nhất viết thành "# Chương N: Tiêu đề" cộng chính văn, chuẩn hoá lặp lại không đổi kết quả.
func TestChapterTextIsCanonical(t *testing.T) {
	got := ChapterText(186, "Trước Khi Chảy Ngược", "Chương 186 «Trước Khi Chảy Ngược»\n\nDấu khắc dòng chảy ngược.")
	if want := "# Chương 186: Trước Khi Chảy Ngược\n\nDấu khắc dòng chảy ngược."; got != want {
		t.Fatalf("ChapterText = %q, want %q", got, want)
	}
	if again := ChapterText(186, "Trước Khi Chảy Ngược", got); again != got {
		t.Fatalf("ChapterText is not idempotent: %q", again)
	}
}
