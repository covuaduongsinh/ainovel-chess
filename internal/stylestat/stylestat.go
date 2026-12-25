// Package stylestat thực hiện thống kê phong cách toàn bộ tác phẩm từ nội dung đã viết, chỉ xuất ra số liệu thực tế.
//
// Động lực: Cửa sổ đánh giá trong arc (~10 chương) tự nhiên mù quáng với các mẫu cố định ở cấp độ toàn tác phẩm ——
// lỗi câu tic trung bình vài chục lần/chương, cấu trúc kết chương đồng nhất, lặp lại xuyên chương —— mỗi chương
// xem riêng đều "bình thường", chỉ thống kê toàn tác phẩm mới lộ ra. Thống kê giao cho code
// (xác định, không ảo giác), phán xét giao cho LLM (editor phán theo số, writer tự tránh dựa vào đó).
// Compute phục vụ đánh giá offline tính một lần toàn bộ; lúc chạy dùng Tracker duy trì tăng dần theo chương.
package stylestat

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/voocel/ainovel-cli/internal/utils"
)

// minChapters số chương tối thiểu để tạo thống kê — ít hơn thì mẫu quá nhỏ, tần số không có ý nghĩa.
const minChapters = 5

// phraseWindow khai thác cụm từ động chỉ xét N chương gần nhất: writer cần tránh "cửa miệng hiện tại".
const phraseWindow = 20

// Input đầu vào thống kê. Chapters theo thứ tự tăng dần của số chương; Stopwords là danh từ riêng như tên nhân vật,
// bỏ qua khi khai thác cụm từ động (tên nhân vật xuất hiện tự nhiên với tần số cao, không phải vấn đề phong cách).
type Input struct {
	Chapters  []string
	Titles    []string // dòng đầu bản thảo cuối của chương đã hoàn thành, giữ Markdown và số chương; thiếu thì lùi về tiêu đề trong tóm tắt
	Stopwords []string
}

// Stats kết quả thống kê phong cách toàn tác phẩm. Tất cả các trường đều là đếm thực tế, không chứa bất kỳ phán xét hay chỉ thị nào.
type Stats struct {
	Chapters          int            `json:"chapters"`
	Patterns          []PatternStat  `json:"patterns,omitempty"`
	TopPhrases        []PhraseStat   `json:"top_phrases,omitempty"`
	RepeatedSentences []SentenceStat `json:"repeated_sentences,omitempty"`
	Ending            EndingStat     `json:"ending"`
	OpeningTimeRate   float64        `json:"opening_time_rate"`
	TitleFormats      *TitleStat     `json:"title_formats,omitempty"`
}

// PatternStat số đếm toàn tác phẩm của lớp mẫu câu cố định (lỗi tic văn phong AI phổ biến).
type PatternStat struct {
	Name       string  `json:"name"`
	Total      int     `json:"total"`
	PerChapter float64 `json:"per_chapter"`
}

// PhraseStat cụm từ tần số cao được khai thác trong phraseWindow chương gần nhất.
type PhraseStat struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
}

// SentenceStat câu dài lặp lại từng chữ xuyên chương (bằng chứng trực tiếp của lặp lại mô tả).
type SentenceStat struct {
	Text     string `json:"text"`
	Chapters int    `json:"chapters"`
	Count    int    `json:"count"`
}

// EndingStat phân bố hình thái dòng cuối chương. Kết ngắn tự nó hợp lệ, nhưng đồng nhất toàn tác phẩm mới là vấn đề.
type EndingStat struct {
	ShortRatio  float64 `json:"short_ratio"`
	MedianWords int     `json:"median_words"`
}

// TitleStat số đếm dùng lẫn tiền tố "Chương N" trong tiêu đề chương (dùng lẫn = dấu vết cơ chế lộ ra trong sản phẩm).
type TitleStat struct {
	WithPrefix    int `json:"with_prefix"`
	WithoutPrefix int `json:"without_prefix"`
}

// patternDefs các mẫu câu phong cách AI phổ biến trong văn tiếng Việt, so trên văn bản đã qua normalizeText
// (chữ thường, dấu câu tách riêng). Đếm là gần đúng (regex không phân tích cú pháp), mục đích là so sánh
// baseline dọc theo chính tác phẩm, độ chính xác tuyệt đối không quan trọng.
var patternDefs = []struct {
	name string
	re   *regexp.Regexp
}{
	{"Câu chỉnh sửa 'không phải… mà là…'", regexp.MustCompile(`(?:không|chẳng|chả) phải [^.]{1,90}? mà(?: là)?`)},
	{"Lượng từ thời gian 'X hơi thở/X thoáng'", regexp.MustCompile(`(?:một|vài|mấy|nửa) (?:nhịp thở|hơi thở|thoáng|khoảnh khắc|tích tắc|nháy mắt)|trong chốc lát|thoáng chốc`)},
	{"So sánh 'như một/như thể/tựa như/tựa'", regexp.MustCompile(`như (?:một|thể|là một)|tựa (?:như|hồ|một)|giống như|hệt như|chẳng khác (?:nào|gì)`)},
	{"Nhịp im lặng 'im lặng/không nói/không quay đầu'", regexp.MustCompile(`im lặng|lặng thinh|không (?:nói|đáp) (?:gì|một lời|lời nào)|không (?:ngoảnh|quay) (?:đầu|lại)`)},
	{"Mẫu thần thái 'ánh mắt loé/khoé môi nhếch/cắn môi'", regexp.MustCompile(`(?:ánh mắt|đáy mắt) [^.,]{0,30}?(?:lóe|loé)|(?:khóe|khoé) (?:môi|miệng) [^.,]{0,30}?(?:nhếch|cong)|nhếch (?:môi|mép)|cắn (?:nhẹ |chặt )?môi|đồng tử [^.,]{0,20}?co|mắt [^.,]{0,20}?đỏ hoe|không thể tin (?:nổi|được)|nheo mắt`)},
	{"Phản ứng cơ thể 'tim thắt lại/người run/hít ngụm khí lạnh'", regexp.MustCompile(`(?:tim|lòng) [^.,]{0,20}?(?:thắt|hẫng|đập thình thịch)|(?:người|toàn thân|sống lưng) [^.,]{0,20}?(?:run|cứng đờ|lạnh toát)|hít (?:một )?(?:ngụm|hơi) (?:khí lạnh|thật sâu)|lạnh sống lưng|nín thở`)},
	{"Dấu hiệu suy nghĩ 'thầm nghĩ/nhận ra/cảm thấy'", regexp.MustCompile(`thầm nghĩ|nhận ra|cảm thấy|tự nhủ|chợt hiểu`)},
	{"Sáo ngữ trừu tượng 'một cảm giác khó tả/ý nghĩa nằm ở'", regexp.MustCompile(`(?:cảm giác|nỗi|điều gì đó) [^.,]{0,30}?(?:khó tả|không tên|khó gọi tên|không gọi được tên)|khó (?:có thể )?diễn tả|ý nghĩa [^.]{0,40}?nằm ở|(?:điều|thứ) [^.,]{0,30}?(?:thật sự|thực sự) [^.,]{0,30}?là`)},
}

var (
	sentenceSplit = regexp.MustCompile(`[.!?…\n。！？]+`)
	openingTimeRe = regexp.MustCompile(`đêm|sáng sớm|sáng hôm|rạng sáng|bình minh|hoàng hôn|chiều tà|buổi (?:sáng|tối)|trời (?:vừa |còn chưa )?(?:sáng|tối)|tỉnh (?:dậy|giấc)|thức (?:dậy|giấc)|nắng sớm`)
	titlePrefixRe = regexp.MustCompile(`^#{0,6}\s*(?:(?i:chương)\s*\d+|第\s*[零〇一二三四五六七八九十百千万两\d]+\s*章)`)
)

// Ngưỡng đo theo từ (âm tiết cách nhau bằng dấu cách).
const (
	shortEndingWords      = 15 // dòng cuối không vượt quá số từ này được tính là "kết ngắn"
	repeatedSentenceWords = 8  // câu ngắn hơn lặp lại là chuyện bình thường, không thống kê
)

// Compute tính thống kê phong cách toàn tác phẩm; trả về nil khi số chương không đủ.
func Compute(in Input) *Stats {
	n := len(in.Chapters)
	if n < minChapters {
		return nil
	}
	normalized := normalizeText(strings.Join(in.Chapters, "\n"))

	s := &Stats{Chapters: n}
	for _, def := range patternDefs {
		total := countMatches(def.re, normalized)
		if total == 0 {
			continue
		}
		s.Patterns = append(s.Patterns, PatternStat{
			Name:       def.name,
			Total:      total,
			PerChapter: round1(float64(total) / float64(n)),
		})
	}
	s.TopPhrases = minePhrases(recentWindow(in.Chapters), in.Stopwords)
	s.RepeatedSentences = repeatedSentences(in.Chapters)
	s.Ending = endingShape(in.Chapters)
	s.OpeningTimeRate = openingTimeRate(in.Chapters)
	s.TitleFormats = titleFormats(in.Titles)
	return s
}

func recentWindow(chapters []string) []string {
	if len(chapters) <= phraseWindow {
		return chapters
	}
	return chapters[len(chapters)-phraseWindow:]
}

// minePhrases khai thác cụm 3–6 từ tần số cao trong cửa sổ, không vượt qua dấu câu (cụm 2 từ tiếng Việt
// phần lớn là từ ghép thông thường nên bỏ). Lọc: hư từ/đại từ ở đầu hoặc cuối, trúng danh từ riêng;
// loại trùng: bỏ những cụm là đoạn con của cụm đã chọn.
func minePhrases(chapters []string, stopwords []string) []PhraseStat {
	tokens := strings.Fields(normalizeText(strings.Join(chapters, "\n")))
	threshold := max(8, len(chapters)/2)
	names := nameWords(stopwords)

	counts := make(map[string]int)
	start := 0
	for i := 0; i <= len(tokens); i++ {
		if i < len(tokens) && tokens[i] != "." && tokens[i] != "," {
			continue
		}
		segment := tokens[start:i]
		start = i + 1
		for size := 3; size <= 6; size++ {
			for j := 0; j+size <= len(segment); j++ {
				if gram := segment[j : j+size]; validGram(gram, names) {
					counts[strings.Join(gram, " ")]++
				}
			}
		}
	}

	type cand struct {
		text  string
		count int
	}
	var cands []cand
	for g, c := range counts {
		if c >= threshold {
			cands = append(cands, cand{g, c})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].count != cands[j].count {
			return cands[i].count > cands[j].count
		}
		// Cùng tần số ưu tiên cụm dài hơn (thông tin nhiều hơn), sau đó sắp theo thứ tự từ điển để ổn định
		if len(cands[i].text) != len(cands[j].text) {
			return len(cands[i].text) > len(cands[j].text)
		}
		return cands[i].text < cands[j].text
	})

	var out []PhraseStat
	for _, c := range cands {
		if len(out) >= 8 {
			break
		}
		dup := false
		for _, picked := range out {
			a, b := " "+picked.Text+" ", " "+c.text+" "
			if strings.Contains(a, b) || strings.Contains(b, a) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, PhraseStat{Text: c.text, Count: c.count})
		}
	}
	return out
}

// gramEdgeStop cụm bắt đầu hoặc kết thúc bằng hư từ/đại từ này không phải cụm từ phong cách, bỏ qua.
var gramEdgeStop = wordSet("và của là thì mà đã đang sẽ bị được cho với ở cũng vẫn rằng những các " +
	"cậu hắn anh cô ông bà nó họ tôi ta em chị này đó ấy kia")

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, w := range strings.Fields(normalizeText(words)) {
		set[w] = true
	}
	return set
}

func validGram(gram []string, names map[string]bool) bool {
	if gramEdgeStop[gram[0]] || gramEdgeStop[gram[len(gram)-1]] {
		return false
	}
	for _, w := range gram {
		if names[w] {
			return false
		}
	}
	return true
}

// nameWords tách danh từ riêng thành từng từ: tên nhân vật thường xuất hiện dạng rút gọn trong văn
// ("Uyên" thay cho "Lục Cửu Uyên"). Chỉ lấy từ viết hoa để biệt danh kiểu "cô bé" không lọc mất từ thường;
// thà lọc nghiêm hơn —— thiếu một cụm từ không sao, tên nhân vật lọt vào danh sách cửa miệng mới là nhiễu.
func nameWords(stopwords []string) map[string]bool {
	set := make(map[string]bool)
	for _, name := range stopwords {
		for _, w := range strings.Fields(name) {
			if r, _ := utf8.DecodeRuneInString(w); !unicode.IsUpper(r) {
				continue
			}
			for _, t := range strings.Fields(normalizeText(w)) {
				if !gramEdgeStop[t] {
					set[t] = true
				}
			}
		}
	}
	return set
}

// repeatedSentences tìm các câu ≥8 từ lặp lại từng chữ xuyên ≥3 chương, lấy top 5 theo số lần.
func repeatedSentences(chapters []string) []SentenceStat {
	type rec struct {
		count    int
		chapters map[int]struct{}
	}
	seen := make(map[string]*rec)
	for ci, text := range chapters {
		for sent, count := range chapterSentenceCounts(text) {
			r := seen[sent]
			if r == nil {
				r = &rec{chapters: make(map[int]struct{})}
				seen[sent] = r
			}
			r.count += count
			r.chapters[ci] = struct{}{}
		}
	}

	var out []SentenceStat
	for sent, r := range seen {
		if len(r.chapters) < 3 {
			continue
		}
		out = append(out, SentenceStat{Text: utils.TruncateRunes(sent, 80), Chapters: len(r.chapters), Count: r.count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Text < out[j].Text
	})
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

// trimWrappedQuotes bóc dấu ngoặc bao quanh: cùng một câu thoại có/không có dấu ngoặc mở không nên tính là hai câu.
func trimWrappedQuotes(sentence string) string {
	return strings.Trim(strings.TrimSpace(norm.NFC.String(sentence)), " \t\r\"'“”‘’«»「」『』—–-")
}

func endingShape(chapters []string) EndingStat {
	var lengths []int
	short := 0
	for _, text := range chapters {
		line := lastNonEmptyLine(text)
		if line == "" {
			continue
		}
		n := len(strings.Fields(line))
		lengths = append(lengths, n)
		if n <= shortEndingWords {
			short++
		}
	}
	if len(lengths) == 0 {
		return EndingStat{}
	}
	sort.Ints(lengths)
	return EndingStat{
		ShortRatio:  round2(float64(short) / float64(len(lengths))),
		MedianWords: lengths[len(lengths)/2],
	}
}

func openingTimeRate(chapters []string) float64 {
	hit := 0
	for _, text := range chapters {
		if opensWithTime(text) {
			hit++
		}
	}
	return round2(float64(hit) / float64(len(chapters)))
}

func titleFormats(titles []string) *TitleStat {
	if len(titles) == 0 {
		return nil
	}
	t := &TitleStat{}
	for _, title := range titles {
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		if titlePrefixRe.MatchString(title) {
			t.WithPrefix++
		} else {
			t.WithoutPrefix++
		}
	}
	// Chỉ khi dùng lẫn mới đáng báo cáo; định dạng thống nhất không phải vấn đề theo nghĩa thực tế
	if t.WithPrefix == 0 || t.WithoutPrefix == 0 {
		return nil
	}
	return t
}

func lastNonEmptyLine(text string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func opensWithTime(text string) bool {
	return countMatches(openingTimeRe, normalizeText(firstParagraph(text))) > 0
}

// firstParagraph lấy dòng đầu tiên không rỗng và không phải tiêu đề (dạng Markdown # hoặc "Chương N").
func firstParagraph(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || titlePrefixRe.MatchString(line) {
			continue
		}
		return line
	}
	return ""
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }
func round2(f float64) float64 { return float64(int(f*100+0.5)) / 100 }
