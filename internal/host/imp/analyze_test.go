package imp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
)

// TestDiscardAnalysesAfter canh #4a: dọn artifact phân tích cũ vượt tiền tố còn mới,
// đảm bảo "phân tích lại chương nào là vô hiệu toàn bộ phân tích sau nó", tránh ledger cũ bị tái dùng theo các chương sau.
func TestDiscardAnalysesAfter(t *testing.T) {
	ws := OpenWorkspace(t.TempDir())
	for c := 1; c <= 5; c++ {
		if err := writeArtifact(ws, analysisPath(c), "d", ChapterAnalysisPayload{Facts: ImportedChapterFacts{Chapter: c}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := discardAnalysesAfter(ws, 2, 5); err != nil {
		t.Fatalf("dọn không được thất bại: %v", err)
	}
	for c := 1; c <= 2; c++ {
		if !ws.has(analysisPath(c)) {
			t.Fatalf("chương %d thuộc tiền tố còn mới phải được giữ", c)
		}
	}
	for c := 3; c <= 5; c++ {
		if ws.has(analysisPath(c)) {
			t.Fatalf("chương %d vượt tiền tố còn mới phải bị dọn", c)
		}
	}
}

// analyzeFixture dựng một phân tách gồm n chương với chính văn rất ngắn, dùng cho test chia lô/phân tích.
func analyzeFixture(t *testing.T, n int) ([]byte, *Segmentation) {
	t.Helper()
	var b strings.Builder
	for c := 1; c <= n; c++ {
		b.WriteString("Chương ")
		b.WriteString(strings.Repeat("I", 1))
		b.WriteString("\nNội dung\n")
	}
	norm := []byte(b.String())
	units := buildSourceUnits(norm, 0)
	var ds []BoundaryDecision
	for i := 0; i < len(units); i += 2 { // cứ 2 dòng một chương (dòng tiêu đề + dòng chính văn)
		ds = append(ds, BoundaryDecision{UnitID: units[i].ID, Kind: kindChapter, Title: units[i].Text})
	}
	seg, err := resolveSegmentation(norm, units, ds)
	if err != nil {
		t.Fatalf("phân tách fixture thất bại: %v", err)
	}
	if len(seg.Chapters) != n {
		t.Fatalf("số chương fixture %d != %d", len(seg.Chapters), n)
	}
	return norm, seg
}

func TestPlanBatchOutputBudgetCaps(t *testing.T) {
	_, seg := analyzeFixture(t, 10)
	// Đầu vào rộng rãi nhưng ngân sách đầu ra nhìn thấy chỉ đủ 2 chương (canh độ mịn lô #83, §20.4.2).
	b := AnalyzeBudget{ContextBytes: 1 << 20, MaxOutputTokens: 250, PerChapterOutput: 100, PromptOverhead: 0}
	end := planBatch(seg.Chapters, 0, 0, b)
	if end != 2 {
		t.Fatalf("ngân sách đầu ra phải giới hạn lô ở 2 chương, được end=%d", end)
	}
}

func TestPlanBatchInputBudgetCaps(t *testing.T) {
	_, seg := analyzeFixture(t, 10)
	// Đầu ra rộng rãi nhưng ngân sách byte đầu vào chỉ đủ khoảng 1 chương.
	one := chapterBytes(seg.Chapters, 0)
	b := AnalyzeBudget{ContextBytes: one + 1, MaxOutputTokens: 1 << 20, PerChapterOutput: 1, PromptOverhead: 0}
	end := planBatch(seg.Chapters, 0, 0, b)
	if end != 1 {
		t.Fatalf("ngân sách đầu vào phải giới hạn lô ở 1 chương, được end=%d", end)
	}
}

func factsJSON(chapter int, title string) string {
	f := map[string]any{
		"chapter": chapter, "title": title, "summary": "Tóm tắt", "core_event": "Sự kiện cốt lõi",
		"key_events": []string{"Sự kiện"}, "hook": nil, "scenes": []string{}, "characters": []string{},
		"character_evidence": []any{}, "world_evidence": []any{}, "timeline_events": []any{},
		"foreshadow_updates": []any{}, "relationship_changes": []any{}, "state_changes": []any{},
		"hook_type": "mystery", "dominant_strand": "quest",
	}
	data, _ := json.Marshal(f)
	return string(data)
}

func TestValidateBatchRejections(t *testing.T) {
	_, seg := analyzeFixture(t, 2)
	// Số lượng không khớp
	bad := &AnalysisBatchResult{Chapters: []ImportedChapterFacts{{Chapter: 1}}}
	if err := validateBatch(bad, seg, 0, 2); err == nil {
		t.Fatal("số lượng không khớp phải bị từ chối")
	}
	// hook_type không hợp lệ
	var f ImportedChapterFacts
	_ = json.Unmarshal([]byte(factsJSON(1, seg.Chapters[0].Title)), &f)
	f.HookType = "bogus"
	if err := validateBatch(&AnalysisBatchResult{Chapters: []ImportedChapterFacts{f}}, seg, 0, 1); err == nil {
		t.Fatal("hook_type không hợp lệ phải bị từ chối")
	}
	// Biến thể hoa thường của enum: qua kiểm tra và chuẩn hóa tại chỗ thành chữ thường: commit_chapter không kiểm lại enum,
	// biến thể đi thẳng vào trạng thái chính thức sẽ bị logic tiêu thụ theo chuỗi chính xác coi là loại không rõ.
	_ = json.Unmarshal([]byte(factsJSON(1, seg.Chapters[0].Title)), &f)
	f.HookType, f.DominantStrand = "Crisis", "QUEST"
	got := &AnalysisBatchResult{Chapters: []ImportedChapterFacts{f}}
	if err := validateBatch(got, seg, 0, 1); err != nil {
		t.Fatalf("biến thể hoa thường phải qua kiểm tra: %v", err)
	}
	if got.Chapters[0].HookType != "crisis" || got.Chapters[0].DominantStrand != "quest" {
		t.Fatalf("enum phải được chuẩn hóa chữ thường khi lưu: %+v", got.Chapters[0])
	}
}

func TestAnalyzeNextPersistsWithRebatchOnTruncation(t *testing.T) {
	norm, seg := analyzeFixture(t, 2)
	book := t.TempDir()
	ws := &Workspace{dir: book}
	// Lô đầu 2 chương bị cắt: chương 1 đầy đủ, chương 2 dở → vớt tiền tố liên tục chương 1 (§9.5).
	truncated := `{"chapters":[` + factsJSON(1, seg.Chapters[0].Title) + `,{"chapter":2,"summary":"bị cắt`
	m := &mockModel{
		responses: []string{truncated},
		stops:     []agentcore.StopReason{agentcore.StopReasonLength},
	}
	budget := AnalyzeBudget{ContextBytes: 1 << 20, MaxOutputTokens: 1000, PerChapterOutput: 10, PromptOverhead: 0}
	done, err := AnalyzeNext(context.Background(), m, "sys", ws, norm, seg, "segid", "v1", budget, callProfile{})
	if err != nil {
		t.Fatalf("AnalyzeNext: %v", err)
	}
	if done != 1 {
		t.Fatalf("bị cắt phải vớt được tiền tố liên tục chương 1, được %d", done)
	}
	if !ws.has(analysisPath(1)) || ws.has(analysisPath(2)) {
		t.Fatal("chỉ được lưu chương 1")
	}
	if analyzedChapters(ws, seg, norm, "segid", "v1") != 1 {
		t.Fatal("số chương đã phân tích phải là 1")
	}
	// failures/ phải lưu phản hồi thô và trạng thái vớt (§14.2).
	if !ws.has("failures/last-response.txt") || !ws.has("failures/last.json") {
		t.Fatal("phải lưu phản hồi thô và metadata của lần thất bại")
	}
}

func TestSalvagePrefixContiguous(t *testing.T) {
	_, seg := analyzeFixture(t, 3)
	// 2 chương đầu đầy đủ, chương 3 bị cắt.
	raw := `{"chapters":[` +
		factsJSON(1, seg.Chapters[0].Title) + `,` +
		factsJSON(2, seg.Chapters[1].Title) + `,` +
		`{"chapter":3,"summary":"bị cắt`
	got := salvagePrefix(raw, seg, 0)
	if len(got) != 2 {
		t.Fatalf("phải vớt được tiền tố liên tục 2 chương đầu, được %d", len(got))
	}
	if got[0].Chapter != 1 || got[1].Chapter != 2 {
		t.Fatal("số chương tiền tố không liên tục")
	}
}

func TestSalvagePrefixStopsAtGap(t *testing.T) {
	_, seg := analyzeFixture(t, 3)
	// Sau chương 1 nhảy thẳng sang chương 3 → việc vớt dừng ở chỗ nhảy số, chỉ trả chương 1.
	raw := `{"chapters":[` + factsJSON(1, seg.Chapters[0].Title) + `,` + factsJSON(3, seg.Chapters[2].Title) + `]}`
	got := salvagePrefix(raw, seg, 0)
	if len(got) != 1 {
		t.Fatalf("phải dừng ở chỗ nhảy số, được %d", len(got))
	}
}

// TestAnalyzedChaptersInvalidatesOnUpstreamChange kiểm chứng danh tính phân tách hoặc phiên bản prompt đổi làm phân tích đã lưu mất hiệu lực (bất biến 1).
// Đây là cốt lõi để cơ chế InputDigest thực sự có tác dụng: sửa thượng nguồn là vô hiệu hạ nguồn, chứ không chỉ xem tệp có tồn tại.
func TestAnalyzedChaptersInvalidatesOnUpstreamChange(t *testing.T) {
	norm, seg := analyzeFixture(t, 2)
	ws := &Workspace{dir: t.TempDir()}
	m := &mockModel{responses: []string{
		`{"chapters":[` + factsJSON(1, seg.Chapters[0].Title) + `,` + factsJSON(2, seg.Chapters[1].Title) + `]}`,
	}}
	budget := AnalyzeBudget{ContextBytes: 1 << 20, MaxOutputTokens: 1 << 20, PerChapterOutput: 10, PromptOverhead: 0}
	if _, err := AnalyzeNext(context.Background(), m, "sys", ws, norm, seg, "segid-A", "v1", budget, callProfile{}); err != nil {
		t.Fatalf("AnalyzeNext: %v", err)
	}
	if got := analyzedChapters(ws, seg, norm, "segid-A", "v1"); got != 2 {
		t.Fatalf("cùng danh tính/phiên bản phải nhận 2 chương, được %d", got)
	}
	if got := analyzedChapters(ws, seg, norm, "segid-B", "v1"); got != 0 {
		t.Fatalf("danh tính phân tách đổi phải vô hiệu toàn bộ phân tích, được %d", got)
	}
	if got := analyzedChapters(ws, seg, norm, "segid-A", "v2"); got != 0 {
		t.Fatalf("phiên bản prompt đổi phải vô hiệu toàn bộ phân tích, được %d", got)
	}
}
