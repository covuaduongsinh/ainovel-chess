package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/store"
)

func saveReviewTestChapter(t *testing.T, s *store.Store, chapter int) {
	t.Helper()
	content := fmt.Sprintf("Chính văn sẵn có của chương %d.", chapter)
	if err := s.Drafts.SaveFinalChapter(chapter, content); err != nil {
		t.Fatal(err)
	}
	saveTestChapterRecord(t, s, chapter, content)
}

func TestSaveReviewRejectsAcceptWithSeriousIssues(t *testing.T) {
	for _, severity := range []string{"critical", "error", "warning"} {
		t.Run(severity, func(t *testing.T) {
			s := setupArcReviewStore(t)
			before, err := s.Progress.Load()
			if err != nil {
				t.Fatal(err)
			}
			review := domain.ReviewEntry{
				Chapter: 4, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung này",
				Dimensions: []domain.DimensionScore{{Dimension: "consistency", Score: 20, Comment: "đánh giá theo chính văn hiện tại"}},
				Issues:     []domain.ConsistencyIssue{{Type: "consistency", Severity: severity, Description: "mâu thuẫn cần đối chiếu", Evidence: "chính văn chương 3", Chapters: []int{3}}},
			}
			args, err := json.Marshal(review)
			if err != nil {
				t.Fatal(err)
			}
			_, err = NewSaveReviewTool(s).Execute(t.Context(), args)
			if severity == "warning" {
				if err != nil {
					t.Fatalf("warning và điểm thấp không được tự lật accept: %v", err)
				}
			} else {
				if !errors.Is(err, errs.ErrToolArgs) {
					t.Fatalf("accept mâu thuẫn với vấn đề nghiêm trọng, phải yêu cầu sửa đánh giá: %v", err)
				}
				if saved, err := s.World.LoadReview(4); err != nil || saved != nil {
					t.Fatalf("đánh giá mâu thuẫn không được ghi đĩa: %+v %v", saved, err)
				}
			}
			p, err := s.Progress.Load()
			if err != nil || len(p.PendingRewrites) != 0 {
				t.Fatalf("không được thay mô hình mở rộng hàng viết lại hay đổi luồng: %+v %v", p, err)
			}
			if severity != "warning" && !reflect.DeepEqual(p, before) {
				t.Fatalf("trước khi từ chối lưu không được đổi tiến độ gốc: before=%+v after=%+v", before, p)
			}
		})
	}
}

func TestSaveReviewKeepsExplicitRewriteScopeForSeriousIssues(t *testing.T) {
	s := setupArcReviewStore(t)
	review := domain.ReviewEntry{
		Chapter: 4, Scope: "arc", Verdict: "polish", Summary: "chỉ sửa vấn đề trong phạm vi được phép",
		Dimensions: []domain.DimensionScore{{Dimension: "consistency", Score: 60, Comment: "chỉ chương 3 cần sửa lượt này"}},
		Issues: []domain.ConsistencyIssue{
			{Type: "consistency", Severity: "error", Description: "sửa lượt này", Evidence: "chính văn chương 3", Chapters: []int{3}, RequiresChange: true},
			{Type: "continuity", Severity: "error", Description: "vấn đề ngoài phạm vi lượt này", Evidence: "chính văn chương 4", Chapters: []int{4}},
		},
	}
	args, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSaveReviewTool(s).Execute(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	p, err := s.Progress.Load()
	if err != nil || !slices.Equal(p.PendingRewrites, []int{3}) {
		t.Fatalf("kiểm tra mức nghiêm trọng không được mở rộng phạm vi viết lại mô hình đã chọn: %+v %v", p, err)
	}
}

func TestSaveReviewPersistsContractAssessment(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(3, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	saveReviewTestChapter(t, s, 3)

	tool := NewSaveReviewTool(s)
	if !tool.StrictSchema() {
		t.Fatal("save_review must use strict schema")
	}
	if err := llmcontract.ValidateStrictReady(tool.Schema()); err != nil {
		t.Fatalf("save_review schema is not strict-ready: %v", err)
	}
	args, err := json.Marshal(map[string]any{
		"chapter":    3,
		"scope":      "chapter",
		"dimensions": []map[string]any{{"dimension": "consistency", "score": 85, "verdict": "pass", "comment": "Ve co ban nhat quan"}, {"dimension": "character", "score": 82, "verdict": "pass", "comment": "Nhan vat on dinh"}, {"dimension": "pacing", "score": 78, "verdict": "warning", "comment": "Hoi cham"}, {"dimension": "continuity", "score": 84, "verdict": "pass", "comment": "Mach lac"}, {"dimension": "foreshadow", "score": 80, "verdict": "pass", "comment": "bình thường"}, {"dimension": "hook", "score": 76, "verdict": "warning", "comment": "Moc cau binh thuong"}, {"dimension": "aesthetic", "score": 81, "verdict": "pass", "comment": "Ngon ngu co ban on"}},
		"issues": []map[string]any{{
			"type": "contract", "severity": "error", "description": "thiếu mục hợp đồng", "evidence": "không thấy lời mời thử luyện",
			"suggestion": "bổ sung lời mời", "chapters": []int{3}, "requires_change": true,
		}},
		"contract_status": "partial",
		"contract_misses": []string{"Chua ro rang cai thu thach noi mon"},
		"contract_notes":  "Duong chinh da day tien, nhung hang muc day tien thu hai trong contract chua thuc hien.",
		"verdict":         "polish",
		"summary":         "Chuong nay co ban hoan thanh muc tieu, nhung contract van con thieu sot.",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	review, err := s.World.LoadReview(3)
	if err != nil {
		t.Fatalf("LoadReview: %v", err)
	}
	if review == nil {
		t.Fatal("expected review saved, got nil")
	}
	if review.ContractStatus != "partial" {
		t.Fatalf("unexpected contract status: %q", review.ContractStatus)
	}
	if len(review.ContractMisses) != 1 || review.ContractMisses[0] != "Chua ro rang cai thu thach noi mon" {
		t.Fatalf("unexpected contract misses: %+v", review.ContractMisses)
	}
	if review.Dimension("aesthetic") == nil {
		t.Fatalf("expected aesthetic dimension persisted, got %+v", review.Dimensions)
	}
}

func TestSaveReviewRejectsMissingDimensions(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(3, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter":    3,
		"scope":      "chapter",
		"dimensions": []map[string]any{},
		"issues":     []map[string]any{},
		"verdict":    "accept",
		"summary":    "ok",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "dimensions must contain at least one") {
		t.Fatalf("expected dimensions validation error, got %v", err)
	}
}

func TestSaveReviewRejectsDimensionWithoutComment(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(3, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter": 3,
		"scope":   "chapter",
		"dimensions": []map[string]any{
			{"dimension": "consistency", "score": 85, "comment": "Ve co ban nhat quan"},
			{"dimension": "character", "score": 82, "comment": "Nhan vat on dinh"},
			{"dimension": "pacing", "score": 78},
			{"dimension": "continuity", "score": 84, "comment": "Mach lac"},
			{"dimension": "foreshadow", "score": 80, "comment": "Binh thuong"},
			{"dimension": "hook", "score": 76, "comment": "Moc cau binh thuong"},
			{"dimension": "aesthetic", "score": 81, "comment": "Ngon ngu co ban on"},
		},
		"issues":  []map[string]any{},
		"verdict": "accept",
		"summary": "ok",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "dimension comment is required: pacing") {
		t.Fatalf("expected dimension comment validation error, got %v", err)
	}
}

func TestSaveReviewRejectsIssueOutsideChapterScope(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(80); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	for ch := 1; ch <= 58; ch++ {
		if err := s.Progress.MarkChapterComplete(ch, 3000, "", ""); err != nil {
			t.Fatalf("MarkChapterComplete(%d): %v", ch, err)
		}
	}

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter": 58,
		"scope":   "chapter",
		"dimensions": []map[string]any{
			{"dimension": "consistency", "score": 85, "comment": "Ve co ban nhat quan"},
			{"dimension": "character", "score": 82, "comment": "Nhan vat on dinh"},
			{"dimension": "pacing", "score": 58, "comment": "Nhip do can viet lai"},
			{"dimension": "continuity", "score": 84, "comment": "Mach lac"},
			{"dimension": "foreshadow", "score": 80, "comment": "Binh thuong"},
			{"dimension": "hook", "score": 76, "comment": "Moc cau binh thuong"},
			{"dimension": "aesthetic", "score": 81, "comment": "Ngon ngu co ban on"},
		},
		"issues": []map[string]any{{
			"type": "pacing", "severity": "error", "description": "vấn đề nhịp", "evidence": "Chương 65",
			"suggestion": "điều chỉnh", "chapters": []int{65}, "requires_change": true,
		}},
		"contract_status": "partial",
		"verdict":         "polish",
		"summary":         "Can danh bong chuong 58, khong the cho chuong chua hoan thanh vao hang doi.",
		"contract_misses": []string{"Nhip do vuot qua trach nhiem cua chuong nay"},
		"contract_notes":  "Chi nen xu ly cac chuong da hoan thanh.",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "must reference chapter 58") {
		t.Fatalf("expected out-of-scope affected chapter rejection, got %v", err)
	}
	review, err := s.World.LoadReview(58)
	if err != nil {
		t.Fatalf("LoadReview: %v", err)
	}
	if review != nil {
		t.Fatalf("review should not be saved when pending rewrite validation fails: %+v", review)
	}
	p, _ := s.Progress.Load()
	if p.Flow != domain.FlowWriting && p.Flow != "" {
		t.Fatalf("flow should not enter rewrite/polish, got %s", p.Flow)
	}
	if len(p.PendingRewrites) != 0 {
		t.Fatalf("pending_rewrites should remain empty, got %v", p.PendingRewrites)
	}
}

// TestSaveReviewKeepsModelDefinedDimension kiểm chứng công cụ không còn đóng cứng chiều đánh giá văn học và ngưỡng điểm
// trong Go; Editor được bổ sung mặt đánh giá chính xác hơn theo nhiệm vụ.
func TestSaveReviewKeepsModelDefinedDimension(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(3, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	saveReviewTestChapter(t, s, 3)

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter": 3,
		"scope":   "chapter",
		"dimensions": []map[string]any{{
			"dimension": "dialogue_subtext", "score": 85, "verdict": "warning", "comment": "tầng nghĩa ngầm còn tăng được",
		}},
		"issues":  []map[string]any{},
		"verdict": "accept",
		"summary": "ok",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute should accept model-defined dimension, got %v", err)
	}

	review, err := s.World.LoadReview(3)
	if err != nil || review == nil {
		t.Fatalf("LoadReview: %v", err)
	}
	if d := review.Dimension("dialogue_subtext"); d == nil || d.Verdict != "warning" {
		t.Fatalf("model-defined assessment should be preserved, got %+v", d)
	}
}

func TestSaveReviewRejectsRewriteWithoutActionableIssue(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter": 3,
		"scope":   "chapter",
		"dimensions": []map[string]any{
			{"dimension": "consistency", "score": 85, "verdict": "pass", "comment": "Ve co ban nhat quan"},
			{"dimension": "character", "score": 82, "verdict": "pass", "comment": "Nhan vat on dinh"},
			{"dimension": "pacing", "score": 78, "verdict": "warning", "comment": "Hoi cham"},
			{"dimension": "continuity", "score": 84, "verdict": "pass", "comment": "Mach lac"},
			{"dimension": "foreshadow", "score": 80, "verdict": "pass", "comment": "Binh thuong"},
			{"dimension": "hook", "score": 76, "verdict": "warning", "comment": "Moc cau binh thuong"},
			{"dimension": "aesthetic", "score": 81, "verdict": "pass", "comment": "Ngon ngu co ban on"},
		},
		"issues":  []map[string]any{},
		"verdict": "rewrite",
		"summary": "Can viet lai",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "requires at least one issue") {
		t.Fatalf("expected actionable issue validation error, got %v", err)
	}
}

func TestSaveReviewRejectsIssueWithoutEvidence(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter": 3,
		"scope":   "chapter",
		"dimensions": []map[string]any{
			{"dimension": "consistency", "score": 85, "verdict": "pass", "comment": "Ve co ban nhat quan"},
			{"dimension": "character", "score": 82, "verdict": "pass", "comment": "Nhan vat on dinh"},
			{"dimension": "pacing", "score": 78, "verdict": "warning", "comment": "Hoi cham"},
			{"dimension": "continuity", "score": 84, "verdict": "pass", "comment": "Mach lac"},
			{"dimension": "foreshadow", "score": 80, "verdict": "pass", "comment": "Binh thuong"},
			{"dimension": "hook", "score": 76, "verdict": "warning", "comment": "Moc cau binh thuong"},
			{"dimension": "aesthetic", "score": 81, "verdict": "pass", "comment": "Ngon ngu co ban on"},
		},
		"issues": []map[string]any{
			{"type": "hook", "severity": "warning", "description": "Moc cau cuoi chuong yeu"},
		},
		"verdict": "polish",
		"summary": "Can tang cuong moc cau.",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "issue evidence is required") {
		t.Fatalf("expected issue evidence validation error, got %v", err)
	}
}

// TestSaveReviewDoesNotDirtyQueueOnIllegalFlowTransition chống hồi quy: giữa chừng rút hàng viết lại
// (Flow=rewriting, PendingRewrites=[8,9]) khi đánh giá lại chương đã viết lại ra polish,
// Flow=polishing và rewriting tạo chuyển tiếp không hợp lệ. ApplyReviewOutcome phải kiểm tra và ghi
// trong cùng một khóa ghi, chuyển tiếp không hợp lệ thì hàng giữ nguyên.
func TestSaveReviewDoesNotDirtyQueueOnIllegalFlowTransition(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	for _, ch := range []int{8, 9} {
		if err := s.Progress.MarkChapterComplete(ch, 3000, "", ""); err != nil {
			t.Fatalf("MarkChapterComplete(%d): %v", ch, err)
		}
		saveReviewTestChapter(t, s, ch)
	}
	if err := s.Progress.SetPendingRewrites([]int{8, 9}, "Làm lại"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatalf("SetFlow rewriting: %v", err)
	}

	tool := NewSaveReviewTool(s)
	args, err := json.Marshal(map[string]any{
		"chapter": 8,
		"scope":   "chapter",
		"dimensions": []map[string]any{
			{"dimension": "consistency", "score": 85, "verdict": "pass", "comment": "Ve co ban nhat quan"},
			{"dimension": "character", "score": 82, "verdict": "pass", "comment": "Nhan vat on dinh"},
			{"dimension": "pacing", "score": 78, "verdict": "warning", "comment": "Hoi cham"},
			{"dimension": "continuity", "score": 84, "verdict": "pass", "comment": "Mach lac"},
			{"dimension": "foreshadow", "score": 80, "verdict": "pass", "comment": "Binh thuong"},
			{"dimension": "hook", "score": 76, "verdict": "warning", "comment": "Moc cau binh thuong"},
			{"dimension": "aesthetic", "score": 81, "verdict": "pass", "comment": "Ngon ngu co ban on"},
		},
		"issues": []map[string]any{{
			"type": "contract", "severity": "error", "description": "thiếu mục", "evidence": "hợp đồng chưa hoàn thành",
			"suggestion": "bổ sung", "chapters": []int{8}, "requires_change": true,
		}},
		"contract_status": "partial",
		"contract_misses": []string{"thiếu mục"},
		"contract_notes":  "Đánh giá lại vẫn thiếu mục.",
		"verdict":         "polish",
		"summary":         "Đánh giá lại chương 8 cần trau chuốt.",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "apply review outcome") {
		t.Fatalf("expected illegal flow transition error, got %v", err)
	}

	p, _ := s.Progress.Load()
	if len(p.PendingRewrites) != 2 || p.PendingRewrites[0] != 8 || p.PendingRewrites[1] != 9 {
		t.Fatalf("PendingRewrites không được ghi bẩn, mong [8 9], got %v", p.PendingRewrites)
	}
	if p.Flow != domain.FlowRewriting {
		t.Fatalf("Flow phải giữ rewriting, got %s", p.Flow)
	}
}

func TestSaveReviewKeepsOutcomeWhenReviewArtifactWriteFails(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(3); err != nil {
		t.Fatalf("Progress.Init: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(3, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	saveReviewTestChapter(t, s, 3)
	// Biến đường dẫn tệp đích thành thư mục để ổn định kích hoạt lỗi rename nguyên tử.
	if err := os.MkdirAll(filepath.Join(dir, "reviews", "03.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	args, err := json.Marshal(map[string]any{
		"chapter": 3, "scope": "chapter", "verdict": "polish", "summary": "cần bổ sung chỗ nối",
		"issues": []map[string]any{{
			"type": "continuity", "severity": "error", "description": "nối chưa đủ", "evidence": "mở đầu thiếu tiếp nối",
			"suggestion": "bổ sung chỗ nối", "chapters": []int{3}, "requires_change": true,
		}},
		"dimensions": []map[string]any{
			{"dimension": "consistency", "score": 85, "comment": "Nhat quan"},
			{"dimension": "character", "score": 82, "comment": "On dinh"},
			{"dimension": "pacing", "score": 78, "comment": "hơi nhanh"},
			{"dimension": "continuity", "score": 84, "comment": "Mach lac"},
			{"dimension": "foreshadow", "score": 80, "comment": "Binh thuong"},
			{"dimension": "hook", "score": 76, "comment": "có thể tăng"},
			{"dimension": "aesthetic", "score": 81, "comment": "Ngon ngu on"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "save review") {
		t.Fatalf("expected review write failure, got %v", err)
	}

	p, err := s.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	if p.Flow != domain.FlowPolishing || len(p.PendingRewrites) != 1 || p.PendingRewrites[0] != 3 {
		t.Fatalf("sau khi hiện vật đánh giá thất bại, ý định viết lại phải còn khôi phục được, got flow=%s queue=%v", p.Flow, p.PendingRewrites)
	}
}

func setupArcReviewStore(t *testing.T) *store.Store {
	t.Helper()
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(4); err != nil {
		t.Fatal(err)
	}
	volumes := []domain.VolumeOutline{{
		Index: 1,
		Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Mot"}, {Title: "Hai"}}},
			{Index: 2, Chapters: []domain.OutlineEntry{{Title: "Ba"}, {Title: "Bốn"}}},
		},
	}}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline(domain.FlattenOutline(volumes)); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatal(err)
	}
	for chapter := 1; chapter <= 4; chapter++ {
		if err := s.Progress.MarkChapterComplete(chapter, 100, "", ""); err != nil {
			t.Fatal(err)
		}
		saveReviewTestChapter(t, s, chapter)
	}
	// Cung một đã kết thúc trọn vẹn nên hiện vật duy nhất Router còn thiếu là đánh giá cung hai.
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 2, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung một"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 1, Arc: 1, Title: "Cung mot", Summary: "Hoàn thành", KeyEvents: []string{"Sự kiện"}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func arcReviewArgs(t *testing.T, issueChapter int) []byte {
	t.Helper()
	args, err := json.Marshal(map[string]any{
		"chapter": 4,
		"scope":   "arc",
		"dimensions": []map[string]any{{
			"dimension": "pacing", "score": 70, "comment": "chương ba nhịp lê thê",
		}},
		"issues": []map[string]any{{
			"type": "pacing", "severity": "error", "description": "xung đột vào quá muộn", "evidence": "nửa đầu chương 3 không tiến triển",
			"suggestion": "nén phần dẫn", "chapters": []int{issueChapter}, "requires_change": true,
		}},
		"verdict": "polish",
		"summary": "cung hai cần nén một đoạn dẫn",
	})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func TestSaveReviewRejectsIssueOutsideArcSpan(t *testing.T) {
	s := setupArcReviewStore(t)
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), arcReviewArgs(t, 2)); err == nil || !strings.Contains(err.Error(), "outside 3-4") {
		t.Fatalf("expected arc range rejection, got %v", err)
	}
	if p, _ := s.Progress.Load(); len(p.PendingRewrites) != 0 {
		t.Fatalf("invalid review must not enqueue rewrites: %v", p.PendingRewrites)
	}
}

func TestSaveReviewDerivesAffectedChaptersFromIssues(t *testing.T) {
	s := setupArcReviewStore(t)
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), arcReviewArgs(t, 3)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	review, err := s.World.LoadReview(4)
	if err != nil || review == nil {
		t.Fatalf("LoadReview: %v", err)
	}
	if !slices.Equal(review.AffectedChapters, []int{3}) {
		t.Fatalf("affected chapters must be derived from issues, got %v", review.AffectedChapters)
	}
	if p, _ := s.Progress.Load(); !slices.Equal(p.PendingRewrites, []int{3}) {
		t.Fatalf("rewrite queue = %v, want [3]", p.PendingRewrites)
	}
}

func TestSaveReviewRetriesCheckpointWithoutReapplyingOutcome(t *testing.T) {
	s := setupArcReviewStore(t)
	checkpointPath := filepath.Join(s.Dir(), "meta", "checkpoints.jsonl")
	if err := os.MkdirAll(checkpointPath, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := NewSaveReviewTool(s)
	args := arcReviewArgs(t, 3)

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "checkpoint review") {
		t.Fatalf("expected checkpoint failure, got %v", err)
	}
	if err := os.Remove(checkpointPath); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("idempotent checkpoint retry: %v", err)
	}
	progress, err := s.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(progress.PendingRewrites, []int{3}) {
		t.Fatalf("review outcome must not be duplicated or changed, queue=%v", progress.PendingRewrites)
	}
	if cp := s.Checkpoints.LatestByStep(domain.ArcScope(1, 2), "review"); cp == nil {
		t.Fatal("checkpoint retry must finish the review write")
	}
}

func TestSaveArcReviewCanReplaceChapterReviewAtEndpoint(t *testing.T) {
	s := setupArcReviewStore(t)
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 4, Scope: "chapter", Verdict: "accept", Summary: "Đánh giá riêng chương cuối"}); err != nil {
		t.Fatal(err)
	}

	if _, err := NewSaveReviewTool(s).Execute(context.Background(), arcReviewArgs(t, 3)); err != nil {
		t.Fatalf("arc review should replace chapter-scope artifact at the same endpoint: %v", err)
	}
	review, err := s.World.LoadReview(4)
	if err != nil {
		t.Fatal(err)
	}
	if review == nil || review.Scope != "arc" {
		t.Fatalf("stored review = %+v, want scope=arc", review)
	}
}

func TestSaveReviewRejectsFutureArc(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(4); err != nil {
		t.Fatal(err)
	}
	volumes := []domain.VolumeOutline{{
		Index: 1,
		Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Mot"}, {Title: "Hai"}}},
			{Index: 2, Chapters: []domain.OutlineEntry{{Title: "Ba"}, {Title: "Bốn"}}},
		},
	}}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline(domain.FlattenOutline(volumes)); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatal(err)
	}
	for chapter := 1; chapter <= 2; chapter++ {
		if err := s.Progress.MarkChapterComplete(chapter, 100, "", ""); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := NewSaveReviewTool(s).Execute(context.Background(), arcReviewArgs(t, 3)); err == nil || !strings.Contains(err.Error(), "must be completed") {
		t.Fatalf("expected future arc rejection, got %v", err)
	}
	if review, err := s.World.LoadReview(4); err != nil || review != nil {
		t.Fatalf("future review must not be persisted, review=%+v err=%v", review, err)
	}
}
