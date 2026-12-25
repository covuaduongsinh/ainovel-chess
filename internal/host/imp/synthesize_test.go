package imp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain"
)

func factsN(n int) []ImportedChapterFacts {
	out := make([]ImportedChapterFacts, n)
	for i := 0; i < n; i++ {
		out[i] = ImportedChapterFacts{
			Chapter: i + 1, Title: "Chương " + itoa(i+1), CoreEvent: "Sự kiện", Summary: "Tóm tắt",
			HookType: "mystery", DominantStrand: "quest",
		}
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestValidateStructure(t *testing.T) {
	ok := []ImportedVolumeRange{{Title: "Tập một", Arcs: []ImportedArcRange{{StartChapter: 1, EndChapter: 3}}}}
	if err := validateStructure(ok, 3); err != nil {
		t.Fatalf("cấu trúc hợp lệ phải qua: %v", err)
	}
	gap := []ImportedVolumeRange{{Arcs: []ImportedArcRange{{StartChapter: 1, EndChapter: 2}, {StartChapter: 4, EndChapter: 5}}}}
	if err := validateStructure(gap, 5); err == nil {
		t.Fatal("có khoảng hở phải bị từ chối")
	}
	short := []ImportedVolumeRange{{Arcs: []ImportedArcRange{{StartChapter: 1, EndChapter: 2}}}}
	if err := validateStructure(short, 3); err == nil {
		t.Fatal("không phủ tới N phải bị từ chối")
	}
}

func TestAssembleFoundationHappyClosed(t *testing.T) {
	facts := factsN(3)
	s := &BookSynthesis{
		Synopsis:     "Giới thiệu không tiết lộ",
		Premise:      "# Tiền đề truyện\n\nTiền đề",
		Characters:   []domain.Character{{Name: "Giáp"}},
		PlanningTier: domain.PlanningTierShort,
		StoryStatus:  storyClosed,
		Compass:      domain.StoryCompass{EndingDirection: "Khép lại"},
		Structure:    []ImportedVolumeRange{{Title: "Tập một", Arcs: []ImportedArcRange{{Title: "Cung một", StartChapter: 1, EndChapter: 3}}}},
	}
	f, err := AssembleFoundation(s, facts, true, "book.txt")
	if err != nil {
		t.Fatalf("lắp ráp phải thành công: %v", err)
	}
	if len(domain.FlattenOutline(f.Volumes)) != 3 {
		t.Fatal("số chương sau khi trải phẳng phải là 3")
	}
	if !f.Volumes[len(f.Volumes)-1].Final {
		t.Fatal("khi closed thì tập cuối phải Final")
	}
	if f.Book.Title != "book" || f.Book.Synopsis != "Giới thiệu không tiết lộ" {
		t.Fatalf("lắp thông tin tác phẩm sai: %+v", f.Book)
	}
}

func TestAssembleFoundationTitleMismatch(t *testing.T) {
	facts := factsN(2)
	facts[1].Title = "" // phá tính nhất quán tiêu đề có làm kiểm tra FlattenOutline thất bại? Tiêu đề rỗng nhưng cấu trúc lấy từ facts nên vẫn nhất quán.
	// Dùng chương mà cấu trúc không phủ tới để tạo bất nhất thật: số chương không khớp.
	s := &BookSynthesis{
		Synopsis: "Giới thiệu không tiết lộ", Premise: "# Tiền đề truyện", Characters: []domain.Character{{Name: "Giáp"}},
		PlanningTier: domain.PlanningTierShort, StoryStatus: storyOpen,
		Compass:   domain.StoryCompass{EndingDirection: "x"},
		Structure: []ImportedVolumeRange{{Arcs: []ImportedArcRange{{StartChapter: 1, EndChapter: 1}}}},
	}
	if _, err := AssembleFoundation(s, facts, false, "b.txt"); err == nil {
		t.Fatal("cấu trúc chỉ phủ 1 chương mà sự thật có 2 chương thì phải từ chối")
	}
}

func TestImportedBookTitle(t *testing.T) {
	if got := importedBookTitle("Tiểu thuyết của tôi.txt"); got != "Tiểu thuyết của tôi" {
		t.Fatalf("phải suy tên sách từ tên tệp: %q", got)
	}
}

func TestPlanFactRangesSplits(t *testing.T) {
	facts := factsN(20)
	one := len(compactFact(facts[0]))
	ranges := planFactRanges(facts, one*3) // mỗi khoảng khoảng 3 chương
	if len(ranges) < 2 {
		t.Fatalf("phải chia nhiều khoảng, được %d", len(ranges))
	}
	if ranges[0][0] != 0 || ranges[len(ranges)-1][1] != 20 {
		t.Fatal("các khoảng chưa phủ đủ")
	}
}

// TestToCompactCarriesEvidence canh #6: character/world evidence suy ngược từng chương phải vào dạng xem cô đọng của tổng hợp,
// nếu không bộ tổng hợp chỉ có thể bịa nhân vật chính thức và quy tắc thế giới từ tóm tắt.
func TestToCompactCarriesEvidence(t *testing.T) {
	f := ImportedChapterFacts{
		Chapter: 1, Title: "Chương 1", CoreEvent: "e", Summary: "s",
		CharacterEvidence: []ImportedCharacterFact{{Chapter: 1, Name: "Giáp", Note: "điềm tĩnh"}},
		WorldEvidence:     []ImportedWorldFact{{Chapter: 1, Category: "magic", Fact: "linh khí dồi dào"}},
	}
	cv := toCompact(f)
	if len(cv.CharacterEvidence) != 1 || cv.CharacterEvidence[0].Name != "Giáp" {
		t.Fatalf("character evidence chưa được đưa vào dạng cô đọng: %+v", cv.CharacterEvidence)
	}
	if len(cv.WorldEvidence) != 1 || cv.WorldEvidence[0].Fact != "linh khí dồi dào" {
		t.Fatalf("world evidence chưa được đưa vào dạng cô đọng: %+v", cv.WorldEvidence)
	}
}

// TestSynthesizeRejectsRangeMismatch canh #4: chương đầu/cuối của tóm tắt khoảng ở giai đoạn Map sách dài phải khớp yêu cầu,
// nếu không khi quy nạp sẽ coi khoảng lệch là tóm tắt của khoảng này.
func TestSynthesizeRejectsRangeMismatch(t *testing.T) {
	err := validateRangeDigest(&RangeDigest{StartChapter: 1, EndChapter: 5, Plot: "khoảng lệch"}, 1, 2, "range digest")
	if err == nil {
		t.Fatal("chương đầu/cuối khoảng không khớp yêu cầu phải bị từ chối")
	}
	if !strings.Contains(err.Error(), "phạm vi chương") {
		t.Fatalf("lỗi phải chỉ ra phạm vi khoảng không khớp, được: %v", err)
	}
}

// TestGroupDigestsByBudget canh #3 nhóm quy nạp: tóm tắt khoảng liên tiếp chia nhóm liên tiếp theo ngân sách byte, một tóm tắt vượt ngân sách vẫn thành nhóm riêng.
func TestGroupDigestsByBudget(t *testing.T) {
	ds := []RangeDigest{
		{StartChapter: 1, EndChapter: 5, Plot: strings.Repeat("x", 200)},
		{StartChapter: 6, EndChapter: 10, Plot: strings.Repeat("y", 200)},
		{StartChapter: 11, EndChapter: 15, Plot: strings.Repeat("z", 200)},
		{StartChapter: 16, EndChapter: 20, Plot: strings.Repeat("w", 200)},
	}
	per := len(mustJSON(t, ds[0]))
	groups := groupDigestsByBudget(ds, per*2+10) // mỗi nhóm chứa khoảng 2
	if len(groups) != 2 || len(groups[0]) != 2 || len(groups[1]) != 2 {
		t.Fatalf("phải chia 2 nhóm mỗi nhóm 2, được %v", groups)
	}
	if groups[0][0].StartChapter != 1 || groups[1][1].EndChapter != 20 {
		t.Fatal("chia nhóm không giữ được độ phủ liên tục")
	}
}

// TestReduceToFitMergesUntilBudget canh #3: tổng tóm tắt khoảng vượt ngân sách thì quy nạp từng tầng tới khi chứa được,
// chứ không đi vào lần tổng hợp cuối một cách vô giới hạn.
func TestReduceToFitMergesUntilBudget(t *testing.T) {
	ds := []RangeDigest{
		{StartChapter: 1, EndChapter: 5, Plot: strings.Repeat("x", 200)},
		{StartChapter: 6, EndChapter: 10, Plot: strings.Repeat("y", 200)},
		{StartChapter: 11, EndChapter: 15, Plot: strings.Repeat("z", 200)},
		{StartChapter: 16, EndChapter: 20, Plot: strings.Repeat("w", 200)},
	}
	budget := len(mustJSON(t, ds[0]))*2 + 10
	// Mỗi nhóm quy nạp ra một tóm tắt nhỏ: chương 1-10, chương 11-20.
	m := &mockModel{responses: []string{
		rangeDigestJSON(1, 10, "gộp một"),
		rangeDigestJSON(11, 20, "gộp hai"),
	}}
	out, err := reduceToFit(context.Background(), m, "range", ds, budget, 4096, callProfile{})
	if err != nil {
		t.Fatalf("reduceToFit: %v", err)
	}
	if len(out) != 2 || out[0].StartChapter != 1 || out[0].EndChapter != 10 || out[1].StartChapter != 11 || out[1].EndChapter != 20 {
		t.Fatalf("phải quy nạp thành 2 tóm tắt khoảng liên tiếp, được %+v", out)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSynthesizeDirectWithMock(t *testing.T) {
	facts := factsN(3)
	resp := synthesisFixtureJSON(3, storyOpen)
	m := &mockModel{responses: []string{resp}}
	s, err := Synthesize(context.Background(), m, "sys", "range-sys", &Workspace{dir: t.TempDir()}, facts, 0, 4096, callProfile{})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if s.StoryStatus != storyOpen || len(s.Structure) != 1 {
		t.Fatalf("kết quả tổng hợp không khớp: %+v", s)
	}
	if _, err := AssembleFoundation(s, facts, false, "b.txt"); err != nil {
		t.Fatalf("lắp ráp phải thành công: %v", err)
	}
	_ = agentcore.StopReasonStop
}
