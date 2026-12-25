package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/store"
)

func enterEditWritingPhase(t *testing.T, s *store.Store) {
	t.Helper()
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatalf("UpdatePhase: %v", err)
	}
}

func queueCompletedChapterForEdit(t *testing.T, s *store.Store, chapter int, wordCount int) {
	t.Helper()
	if err := s.Progress.MarkChapterComplete(chapter, wordCount, "mystery", "quest"); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{chapter}, "Kiem tra danh bong"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowPolishing); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}
}

// TestEditChapterAppliesEdit Duong dan binh thuong: drafts da co noi dung, khop duy nhat thay the thanh cong.
func TestEditChapterAppliesEdit(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	if err := s.Drafts.SaveDraft(2, "Anh nam chat ngang tay, khop ngon tay trang bech."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	queueCompletedChapterForEdit(t, s, 2, len([]rune("Anh nam chat ngang tay, khop ngon tay trang bech.")))

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "khop ngon tay trang bech",
		"new_string": "khop ngon tay op trang xanh",
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	got, err := s.Drafts.LoadDraft(2)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if !strings.Contains(got, "khop ngon tay op trang xanh") {
		t.Fatalf("expected draft to contain new text, got %q", got)
	}
	if strings.Contains(got, "khop ngon tay trang bech") {
		t.Fatalf("old text should be replaced, got %q", got)
	}
}

func TestEditChapterRejectsIncompleteChapter(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	original := "Bản nháp chương mới phải ghi đè cả chương."
	if err := s.Drafts.SaveDraft(2, original); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "phải",
		"new_string": "nên",
	})
	_, err := NewEditChapterTool(s).Execute(context.Background(), args)
	if err == nil || !errors.Is(err, errs.ErrToolPrecondition) {
		t.Fatalf("chương chưa hoàn thành phải bị từ chối rõ ràng, got %v", err)
	}
	if !strings.Contains(err.Error(), `draft_chapter(mode="write"`) {
		t.Fatalf("lỗi phải chỉ tới đường ghi đè cả chương cho bản nháp đầu, got %v", err)
	}
	got, loadErr := s.Drafts.LoadDraft(2)
	if loadErr != nil {
		t.Fatalf("LoadDraft: %v", loadErr)
	}
	if got != original {
		t.Fatalf("sau khi từ chối không được sửa bản nháp, got %q", got)
	}
}

// TestEditChapterSeedsFromFinalChapter drafts khong ton tai nhung chapters co → tu dong gieo hat tu chapters.
func TestEditChapterSeedsFromFinalChapter(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)

	// Mo phong chuong 3 da nop va vao hang doi danh bong
	original := "Gio len qua khe cua, mang theo mui dat am uot."
	if err := s.Drafts.SaveFinalChapter(3, original); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(3, len([]rune(original)), "mystery", "quest"); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{3}, "Kiem tra danh bong"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowPolishing); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    3,
		"old_string": "mui dat am uot",
		"new_string": "mui dat va ri set lan lon",
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	// drafts nen duoc gieo hat va chua van ban moi
	draft, err := s.Drafts.LoadDraft(3)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if !strings.Contains(draft, "mui dat va ri set lan lon") {
		t.Fatalf("expected draft seeded + edited, got %q", draft)
	}

	// chapters giu nguyen (edit_chapter khong cham vao ban thao cuoi)
	final, err := s.Drafts.LoadChapterText(3)
	if err != nil {
		t.Fatalf("LoadChapterText: %v", err)
	}
	if final != original {
		t.Fatalf("final chapter must stay untouched, got %q", final)
	}
}

// TestEditChapterRejectsCompletedWithoutQueue Da hoan thanh va khong trong hang doi viet lai → tu choi.
func TestEditChapterRejectsCompletedWithoutQueue(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	original := "Noi dung goc chuong hai."
	if err := s.Drafts.SaveDraft(2, original); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(2, original); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, len([]rune(original)), "mystery", "quest"); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "Noi dung goc",
		"new_string": "Noi dung bi sua doi",
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected rejection for completed chapter not in PendingRewrites")
	}
	if !errors.Is(err, errs.ErrToolPrecondition) {
		t.Fatalf("expected ErrToolPrecondition, got %v", err)
	}
}

// TestEditChapterRejectsAmbiguousMatch Nhieu cho khop va chua bat replace_all → bao loi.
func TestEditChapterRejectsAmbiguousMatch(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	if err := s.Drafts.SaveDraft(2, "Anh cuoi. Co ay cung cuoi."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	queueCompletedChapterForEdit(t, s, 2, len([]rune("Anh cuoi. Co ay cung cuoi.")))

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "cuoi",
		"new_string": "im lang",
	})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("expected rejection for ambiguous match")
	}
}

// TestEditChapterReplaceAll Khi replace_all=true tat ca cac cho khop deu bi thay the.
func TestEditChapterReplaceAll(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	if err := s.Drafts.SaveDraft(2, "Anh cuoi. Co ay cung cuoi."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	queueCompletedChapterForEdit(t, s, 2, len([]rune("Anh cuoi. Co ay cung cuoi.")))

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":     2,
		"old_string":  "cuoi",
		"new_string":  "im lang",
		"replace_all": true,
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	got, _ := s.Drafts.LoadDraft(2)
	if strings.Contains(got, "cuoi") {
		t.Fatalf("all occurrences should be replaced, got %q", got)
	}
	if strings.Count(got, "im lang") != 2 {
		t.Fatalf("expected 2 replacements, got %q", got)
	}
}

// TestEditChapterRejectsEmptyOldString old_string rong → tham so khong hop le.
func TestEditChapterRejectsEmptyOldString(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "",
		"new_string": "xxx",
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected rejection for empty old_string")
	}
	if !errors.Is(err, errs.ErrToolArgs) {
		t.Fatalf("expected ErrToolArgs, got %v", err)
	}
}

// TestEditChapterRejectsNoDraftNoFinal drafts va chapters deu khong ton tai → bao loi nhac goi draft_chapter truoc.
func TestEditChapterRejectsNoDraftNoFinal(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	queueCompletedChapterForEdit(t, s, 5, 0)

	tool := NewEditChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    5,
		"old_string": "bat ky",
		"new_string": "thay the",
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected rejection when neither draft nor chapter exists")
	}
	if !errors.Is(err, errs.ErrToolPrecondition) {
		t.Fatalf("expected ErrToolPrecondition, got %v", err)
	}
}

// TestEditChapterWorksWithCommitValidation Toan bo chuoi: edit_chapter → commit_chapter drain hang doi thanh cong.
// Xac minh cong cu moi phoi hop tot voi kiem tra cung drafts khac chapters cua commit_chapter.
func TestEditChapterWorksWithCommitValidation(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)

	original := "Gio len qua khe cua, mang theo mui dat am uot."
	if err := s.Drafts.SaveDraft(2, original); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(2, original); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, len([]rune(original)), "mystery", "quest"); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "Danh bong"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowPolishing); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}

	editTool := NewEditChapterTool(s)
	editArgs, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "mui dat am uot",
		"new_string": "mui dat va ri set lan lon",
	})
	if _, err := editTool.Execute(context.Background(), editArgs); err != nil {
		t.Fatalf("edit_chapter: %v", err)
	}

	commitTool := newTestCommitChapterTool(s)
	commitArgs, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"title":      "Chương 2",
		"summary":    "Tom tat sau danh bong",
		"characters": []string{"Nhan vat chinh"},
		"key_events": []string{"Hoan thanh danh bong"},
	})
	if _, err := commitTool.Execute(context.Background(), commitArgs); err != nil {
		t.Fatalf("commit_chapter after edit: %v", err)
	}

	progress, err := s.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if len(progress.PendingRewrites) != 0 {
		t.Fatalf("expected queue drained, got %v", progress.PendingRewrites)
	}
}

func TestEditChapterRejectsPlanningPhaseBeforeMutation(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	original := "Bản nháp giai đoạn quy hoạch chưa được sửa."
	if err := s.Drafts.SaveDraft(1, original); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	args, err := json.Marshal(map[string]any{
		"chapter": 1, "old_string": "chưa", "new_string": "đã",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if _, err := NewEditChapterTool(s).Execute(context.Background(), args); err == nil {
		t.Fatal("planning phase edit should be rejected")
	}
	got, err := s.Drafts.LoadDraft(1)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if got != original {
		t.Fatalf("planning phase edit mutated draft: %q", got)
	}
}

// TestEditChapterRejectsMultilineOldStringNotInDraft: khi old_string nhiều dòng chỉ khớp dòng đầu và cuối,
// cách neo dòng đầu cuối của agentcore v1.8.3 sẽ thay cả khối chính văn ở giữa; phải từ chối thay vì âm thầm xóa đoạn.
func TestEditChapterRejectsMultilineOldStringNotInDraft(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	enterEditWritingPhase(t, s)
	draft := "Đoạn một.\n\nĐoạn hai.\n\nĐoạn ba.\n\nĐoạn bốn.\n"
	if err := s.Drafts.SaveDraft(2, draft); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	queueCompletedChapterForEdit(t, s, 2, len([]rune(draft)))

	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"old_string": "Đoạn một.\n\nĐoạn giữa dựng lại theo trí nhớ.\n\nĐoạn bốn.",
		"new_string": "Đoạn một.\n\nĐoạn giữa đã viết lại.\n\nĐoạn bốn.",
	})
	if _, err := NewEditChapterTool(s).Execute(context.Background(), args); err == nil {
		t.Fatal("old_string nhiều dòng không xuất hiện nguyên văn thì phải từ chối")
	}
	if got, err := s.Drafts.LoadDraft(2); err != nil || got != draft {
		t.Fatalf("bản nháp không được thay đổi:%q err=%v", got, err)
	}
}
