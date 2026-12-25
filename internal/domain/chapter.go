package domain

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ReviewInterval khoảng cách thẩm định toàn cục (kích hoạt mỗi N chương).
const ReviewInterval = 5

// ShouldReview dựa trên số chương đã hoàn thành để xác định có cần thẩm định toàn cục không (chế độ truyện ngắn/truyện vừa).
func ShouldReview(completedCount int) (bool, string) {
	if completedCount > 0 && completedCount%ReviewInterval == 0 {
		return true, fmt.Sprintf("Đã hoàn thành %d chương, kích hoạt thẩm định toàn cục", completedCount)
	}
	return false, ""
}

// ShouldArcReview trong chế độ truyện dài, xác định có cần thẩm định cấp cung/tập không.
func ShouldArcReview(isArcEnd, isVolumeEnd bool, volume, arc int) (bool, string) {
	if isVolumeEnd {
		return true, fmt.Sprintf("Tập %d cung %d kết thúc (tập kết thúc), kích hoạt thẩm định cấp cung+tập", volume, arc)
	}
	if isArcEnd {
		return true, fmt.Sprintf("Tập %d cung %d kết thúc, kích hoạt thẩm định cấp cung", volume, arc)
	}
	return false, ""
}

// WordCount tính số chữ theo rune.
func WordCount(content string) int {
	return utf8.RuneCountInString(content)
}

// chapterHeadingRe khớp dòng tiêu đề mở đầu "Chương N" (hoặc 第 N 章 của văn bản CJK khi nhập), có thể kèm dấu thăng Markdown.
var chapterHeadingRe = regexp.MustCompile(`(?i)^(#{1,6}\s*)?(chương\s+([0-9]+|[IVXLC]+|một|hai|ba|bốn|năm|sáu|bảy|tám|chín|mười)($|[\s:：.,\-–—《»«"”])|第\s*[0-9零〇一二三四五六七八九十百千两]+\s*章)`)

// ChapterBody bỏ dòng tiêu đề chương ở đầu chính văn. Tiêu đề writer viết vào chính văn có định dạng không thống nhất ("Chương N: Tiêu đề",
// "Chương N «Tiêu đề»", "# Tiêu đề" hoặc chỉ có tiêu đề), số chương và tiêu đề do hệ thống sinh thống nhất theo title được nộp.
// Chỉ bỏ khi dòng đầu là "Chương N…" (có thể kèm #), hoặc sau khi bỏ # và dấu nháy kép thì đúng bằng tiêu đề chương; dòng đầu khác (như # Lời mở đầu) thuộc chính văn.
func ChapterBody(content, title string) string {
	content = strings.TrimLeft(content, "\r\n")
	first, rest, _ := strings.Cut(content, "\n")
	first = strings.TrimSpace(first)
	bare := strings.Trim(strings.TrimSpace(strings.TrimLeft(first, "#")), "《》«»\"“”")
	if !chapterHeadingRe.MatchString(first) && (title == "" || bare != strings.TrimSpace(title)) {
		return content
	}
	return strings.TrimLeft(rest, "\r\n")
}

// ChapterText là định dạng thống nhất của bản thảo cuối: "# Chương N: Tiêu đề" cộng chính văn đã bỏ dòng tiêu đề gốc.
func ChapterText(chapter int, title, content string) string {
	return fmt.Sprintf("# Chương %d: %s\n\n%s", chapter, strings.TrimSpace(title), ChapterBody(content, title))
}
