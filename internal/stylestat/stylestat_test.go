package stylestat

import (
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func chapterWith(body string) string {
	return "# Tiêu đề\n" + body
}

func repeatChapters(n int, body string) []string {
	chapters := make([]string, n)
	for i := range chapters {
		chapters[i] = chapterWith(body)
	}
	return chapters
}

func patternTotals(s *Stats) map[string]int {
	got := make(map[string]int)
	if s != nil {
		for _, p := range s.Patterns {
			got[p.Name] = p.Total
		}
	}
	return got
}

// Mỗi nhóm mẫu xuất hiện đúng một lần trong một chương.
const allPatternsBody = "Đó không phải là giận dữ, mà là sợ hãi. Cậu chờ trong một thoáng. " +
	"Ngọn đèn như một con mắt. Cả phòng im lặng. Khóe môi ông khẽ nhếch lên. " +
	"Tim cậu chợt thắt lại. Cậu thầm nghĩ về ván cờ. Một cảm giác khó tả dâng lên.\nHết.\n"

func TestComputeBelowMinChapters(t *testing.T) {
	if Compute(Input{Chapters: []string{"a", "b", "c", "d"}}) != nil {
		t.Fatal("below minChapters should return nil")
	}
}

func TestComputePatterns(t *testing.T) {
	s := Compute(Input{Chapters: repeatChapters(6, allPatternsBody)})
	got := patternTotals(s)
	for _, def := range patternDefs {
		if got[def.name] != 6 {
			t.Errorf("%s: got %d want 6", def.name, got[def.name])
		}
	}
	if len(patternDefs) != 8 {
		t.Errorf("want 8 pattern classes, got %d", len(patternDefs))
	}
}

func TestComputePatternsAcceptsDecomposedUnicode(t *testing.T) {
	s := Compute(Input{Chapters: repeatChapters(6, norm.NFD.String(allPatternsBody))})
	if len(patternTotals(s)) != len(patternDefs) {
		t.Fatalf("văn bản dạng NFD phải đếm như NFC: %+v", patternTotals(s))
	}
}

// Khớp theo ranh giới từ tiếng Việt: "nhưng một" không phải ví von "như một".
func TestComputePatternsRespectsWordBoundaries(t *testing.T) {
	s := Compute(Input{Chapters: repeatChapters(6, "Nhưng một hôm trời mưa. Cậu không phải đi học. Mẹ mà biết thì mệt.\n")})
	if got := patternTotals(s); len(got) != 0 {
		t.Fatalf("không được khớp nhầm: %+v", got)
	}
}

func TestComputeTopPhrasesWithStopwords(t *testing.T) {
	line := "Mọi người nhìn lên đỉnh núi Thanh Vân, Lục Cửu Uyên đứng chắp tay.\n"
	s := Compute(Input{Chapters: repeatChapters(10, strings.Repeat(line, 3)), Stopwords: []string{"Lục Cửu Uyên"}})
	var hasMountain bool
	for _, p := range s.TopPhrases {
		if strings.Contains(p.Text, "đỉnh núi thanh vân") {
			hasMountain = true
		}
		for _, bad := range []string{"cửu", "uyên", ","} {
			if strings.Contains(p.Text, bad) {
				t.Errorf("cụm phải loại tên nhân vật và không vượt dấu câu: %q", p.Text)
			}
		}
	}
	if !hasMountain {
		t.Errorf("expected phrase mined, got %+v", s.TopPhrases)
	}
}

func TestComputeRepeatedSentences(t *testing.T) {
	motto := "Đời này ta không thể đi xa, hãy thay ta ngắm núi biển"
	chapters := make([]string, 6)
	for i := range chapters {
		body := "Một ngày bình thường. Không có gì lặp lại cả.\n"
		switch i {
		case 0:
			body += motto + ".\n"
		case 2:
			body += "“" + motto + "!”\n"
		case 4:
			body += "— " + motto + "…\n"
		}
		chapters[i] = chapterWith(body)
	}
	s := Compute(Input{Chapters: chapters})
	if len(s.RepeatedSentences) != 1 {
		t.Fatalf("chỉ câu dài được lặp mới tính: %+v", s.RepeatedSentences)
	}
	got := s.RepeatedSentences[0]
	if got.Chapters != 3 || got.Count != 3 || !strings.HasPrefix(got.Text, "Đời này") {
		t.Errorf("repeated sentence: %+v", got)
	}
}

func TestComputeEndingAndOpening(t *testing.T) {
	short := "Chương 1: Ván cờ\n\nSáng sớm hôm ấy, cậu tỉnh dậy.\nThân bài rất dài.\nCậu đi rồi."
	long := chapterWith("Chuyện giữa trưa.\nThân bài.\nĐây là một câu kết rất dài, dài hơn hẳn ngưỡng mười lăm từ, được viết ra chỉ để kiểm tra trung vị.")
	s := Compute(Input{Chapters: []string{short, short, short, long, long}})
	if s.Ending.ShortRatio != 0.6 {
		t.Errorf("short_ratio: got %v want 0.6", s.Ending.ShortRatio)
	}
	if s.Ending.MedianWords != 3 {
		t.Errorf("median_words: got %v want 3", s.Ending.MedianWords)
	}
	if s.OpeningTimeRate != 0.6 {
		t.Errorf("opening_time_rate: got %v want 0.6", s.OpeningTimeRate)
	}
}

func TestComputeTitleFormats(t *testing.T) {
	chapters := make([]string, 5)
	for i := range chapters {
		chapters[i] = chapterWith("Thân bài.")
	}
	// dùng lẫn → báo cáo
	s := Compute(Input{Chapters: chapters, Titles: []string{"第一章 风起", "云涌", "第3章 雷动"}})
	if s.TitleFormats == nil || s.TitleFormats.WithPrefix != 2 || s.TitleFormats.WithoutPrefix != 1 {
		t.Errorf("title formats: %+v", s.TitleFormats)
	}
	// thống nhất → không báo cáo
	s = Compute(Input{Chapters: chapters, Titles: []string{"风起", "云涌"}})
	if s.TitleFormats != nil {
		t.Errorf("uniform titles should not report: %+v", s.TitleFormats)
	}
}

func TestComputeTitleFormatsAcceptsCanonicalHeading(t *testing.T) {
	titles := []string{"# Chương 1: Gió Nổi", "# Gió Nổi", "Chương 3 Gió Nổi", "Gió Nổi", "### 第两百章 风起", "# Gió Nổi"}
	got := titleFormats(titles)
	if got == nil || got.WithPrefix != 3 || got.WithoutPrefix != 3 {
		t.Fatalf("phải thống kê theo số chương trong chính văn, tương thích tiêu đề Markdown và dấu cách do hệ thống sinh: %+v", got)
	}
	if got := titleFormats([]string{"# Chương 1: Gió Nổi", "Chương 2 Mây Cuộn", "## CHƯƠNG 3: Sấm Động"}); got != nil {
		t.Fatalf("khác dấu cách và cấp Markdown không được báo nhầm là dùng lẫn: %+v", got)
	}
}
