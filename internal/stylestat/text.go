package stylestat

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// normalizeText đưa văn bản về dạng so khớp được: NFC, chữ thường, mỗi âm tiết và dấu câu cách nhau đúng một
// dấu cách; dấu kết câu (kể cả xuống dòng) thành ".", dấu ngắt mệnh đề thành ",".
func normalizeText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	inWord := false
	last := ""
	mark := func(m string) {
		inWord = false
		// Gộp dấu liền nhau, dấu kết câu thắng dấu ngắt mệnh đề.
		if last == "." || last == m || b.Len() == 0 {
			return
		}
		b.WriteByte(' ')
		b.WriteString(m)
		last = m
	}
	for _, r := range norm.NFC.String(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			if !inWord && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(unicode.ToLower(r))
			inWord, last = true, ""
		case strings.ContainsRune(".!?…\n", r):
			mark(".")
		case unicode.IsSpace(r):
			inWord = false
		default:
			mark(",")
		}
	}
	return b.String()
}

// countMatches đếm số lần khớp nằm trọn trên ranh giới từ. Không dùng \b vì RE2 chỉ hiểu ranh giới ASCII,
// còn text đã chuẩn hoá thì mọi từ đều được bao bởi dấu cách.
func countMatches(re *regexp.Regexp, text string) int {
	n := 0
	for _, m := range re.FindAllStringIndex(text, -1) {
		if (m[0] == 0 || text[m[0]-1] == ' ') && (m[1] == len(text) || text[m[1]] == ' ') {
			n++
		}
	}
	return n
}
