package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/store"
)

func newTestCommitChapterTool(st *store.Store) *CommitChapterTool {
	return NewCommitChapterTool(st, NewStyleStatsIndex(st))
}

func saveTestChapterRecord(t *testing.T, st *store.Store, chapter int, content string) {
	t.Helper()
	if _, err := st.ChapterRecords.Accept(chapter, domain.ChapterOriginGenerated, content, domain.ChapterFacts{
		Title: fmt.Sprintf("Chuong %d", chapter), Summary: "tóm tắt sẵn có", KeyEvents: []string{"sự kiện sẵn có"},
	}, domain.StyleDelta{}); err != nil {
		t.Fatalf("SaveChapterRecord %d: %v", chapter, err)
	}
}

func TestCommitChapterSchemaDescribesFeedbackAsObject(t *testing.T) {
	tool := newTestCommitChapterTool(store.NewStore(t.TempDir()))
	if !tool.StrictSchema() {
		t.Fatal("commit_chapter must use strict schema")
	}
	if err := llmcontract.ValidateStrictReady(tool.Schema()); err != nil {
		t.Fatalf("commit_chapter schema is not strict-ready: %v", err)
	}
	schema := tool.Schema()
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties missing: %#v", schema["properties"])
	}
	feedback, ok := props["feedback"].(map[string]any)
	if !ok {
		t.Fatalf("feedback schema missing: %#v", props["feedback"])
	}
	desc, _ := feedback["description"].(string)
	if !strings.Contains(desc, "JSON object") || !strings.Contains(desc, "JSON dạng chuỗi") {
		t.Fatalf("feedback description should warn against stringified JSON, got %q", desc)
	}
	if got := fmt.Sprint(feedback["type"]); got != "[object null]" {
		t.Fatalf("feedback type = %v, want nullable object", feedback["type"])
	}
}

func TestCommitChapterRejectsUnknownForeshadowReferenceBeforePending(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{
		"chapter": 1, "title": "Chương 1", "summary": "Tiến triển", "characters": []string{"nhan vat"}, "key_events": []string{"Phat hien manh moi"},
		"foreshadow_updates": []map[string]any{{"id": "missing", "action": "resolve"}},
	})
	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "unknown id") {
		t.Fatalf("expected unknown foreshadow rejection, got %v", err)
	}
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending != nil {
		t.Fatalf("invalid args must not create pending commit: pending=%+v err=%v", pending, err)
	}
}

func TestCommitChapterRejectsSkippedNormalChapter(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]any{
		"chapter": 2, "title": "Chương 2", "summary": "bỏ qua chương một", "characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "chỉ được commit chương kế tiếp 1") {
		t.Fatalf("expected skipped chapter rejection, got %v", err)
	}
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending != nil {
		t.Fatalf("rejected commit must not create pending state, pending=%+v err=%v", pending, err)
	}
}

func TestCommitChapterRejectsInvalidNestedFields(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{
		"chapter": 1, "title": "Chương 1", "summary": "Tiến triển", "characters": []string{"nhan vat"}, "key_events": []string{"Phat hien manh moi"},
		"relationship_changes": []map[string]any{{"character_a": "nhan vat", "character_b": "", "relation": "thù địch"}},
	})
	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "relationship_changes[0]") {
		t.Fatalf("expected nested field rejection, got %v", err)
	}
}

func TestCommitChapterRejectsNonPendingRewrite(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := store.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := store.Progress.MarkChapterComplete(2, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := store.Progress.SetPendingRewrites([]int{2}, "Kiem tra viet lai"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := store.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}
	if err := store.Drafts.SaveDraft(3, "Day la noi dung chuong sai."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	tool := newTestCommitChapterTool(store)
	args, err := json.Marshal(map[string]any{
		"chapter":         3,
		"title":           "Chương 3",
		"summary":         "Nop sai",
		"characters":      []string{"Nhan vat chinh"},
		"key_events":      []string{"Nop nham"},
		"timeline_events": []any{},
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("expected commit to be rejected during rewrite flow")
	}

	if _, err := os.Stat(dir + "/chapters/03.md"); !os.IsNotExist(err) {
		t.Fatalf("chapter should not be persisted, stat err=%v", err)
	}

	progress, err := store.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if len(progress.CompletedChapters) != 1 || progress.CompletedChapters[0] != 2 {
		t.Fatalf("completed chapters should only contain original chapter 2, got %v", progress.CompletedChapters)
	}
	if progress.CurrentChapter != 3 {
		t.Fatalf("current chapter should not advance beyond original progress, got %d", progress.CurrentChapter)
	}
}

func TestCommitChapterAllowsPendingRewrite(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := store.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := store.Progress.MarkChapterComplete(2, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := store.Progress.SetPendingRewrites([]int{2}, "Kiem tra viet lai"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := store.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}
	if err := store.Drafts.SaveDraft(2, "Day la noi dung chuong dung can viet lai."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	tool := newTestCommitChapterTool(store)
	args, err := json.Marshal(map[string]any{
		"chapter":         2,
		"title":           "Chương 2",
		"summary":         "Nop dung",
		"characters":      []string{"Nhan vat chinh"},
		"key_events":      []string{"Hoan thanh viet lai"},
		"timeline_events": []any{},
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if _, err := os.Stat(dir + "/chapters/02.md"); err != nil {
		t.Fatalf("chapter should be persisted: %v", err)
	}

	progress, err := store.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if len(progress.CompletedChapters) != 1 || progress.CompletedChapters[0] != 2 {
		t.Fatalf("unexpected completed chapters: %v", progress.CompletedChapters)
	}
	pending, err := store.Signals.LoadPendingCommit()
	if err != nil {
		t.Fatalf("LoadPendingCommit: %v", err)
	}
	if pending != nil {
		t.Fatalf("expected pending commit cleared, got %+v", pending)
	}
}

// TestCommitChapterRewriteKeepsOwnForeshadowPlant khóa issue #112: khi viết lại "chương cài" của phục bút,
// Writer thấy phục bút đã có trong sổ cái nên chỉ ghi advance; bản cũ ghi đè cả bản ghi chương làm plant mất theo,
// Projector phát lại toàn lượng báo "thúc đẩy phục bút không rõ" và khóa chết hàng viết lại. Sự kiện cài phải được giữ.
func TestCommitChapterRewriteKeepsOwnForeshadowPlant(t *testing.T) {
	const foreshadowID = "f_spillway_photo"
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	// Trạng thái ghi đĩa sau lần commit đầu của chương 2: bản ghi có plant, sổ cái đã lập mục.
	if _, err := s.ChapterRecords.Accept(2, domain.ChapterOriginGenerated, "Chính văn bản cũ.", domain.ChapterFacts{
		Title: "Chương 2", Summary: "Cài manh mối", KeyEvents: []string{"Phát hiện ảnh cũ"},
		ForeshadowUpdates: []domain.ForeshadowUpdate{{ID: foreshadowID, Action: "plant", Description: "ảnh cũ ở đường xả lũ"}},
	}, domain.StyleDelta{}); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: foreshadowID, Description: "ảnh cũ ở đường xả lũ", PlantedAt: 2, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "kiểm tra viết lại"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}
	if err := s.Drafts.SaveDraft(2, "Đây là chính văn chương hai sau khi viết lại."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	args, err := json.Marshal(map[string]any{
		"chapter": 2, "title": "Chương 2", "summary": "Cài manh mối sau khi viết lại",
		"characters": []string{"nhan vat"}, "key_events": []string{"Phát hiện lại ảnh cũ"},
		"foreshadow_updates": []map[string]any{{"id": foreshadowID, "action": "advance"}},
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err != nil {
		t.Fatalf("viết lại chương cài phục bút không được thất bại: %v", err)
	}

	record, err := s.ChapterRecords.Load(2)
	if err != nil || record == nil {
		t.Fatalf("Load record: %+v err=%v", record, err)
	}
	var planted bool
	for _, u := range record.Facts.ForeshadowUpdates {
		if u.ID == foreshadowID && u.Action == "plant" {
			planted = true
		}
	}
	if !planted {
		t.Fatalf("sau khi viết lại phải giữ plant của chương này, thực tế %+v", record.Facts.ForeshadowUpdates)
	}

	ledger, err := s.World.LoadForeshadowLedger()
	if err != nil {
		t.Fatalf("LoadForeshadowLedger: %v", err)
	}
	if len(ledger) != 1 || ledger[0].ID != foreshadowID || ledger[0].PlantedAt != 2 {
		t.Fatalf("sổ cái phải giữ sự kiện cài ở chương 2, thực tế %+v", ledger)
	}

	progress, err := s.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if len(progress.PendingRewrites) != 0 {
		t.Fatalf("hàng viết lại phải đã rút hết, thực tế %v", progress.PendingRewrites)
	}
}

func TestCommitChapterRewriteValidatesRecordSetBeforeWriting(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChapterRecords.Accept(1, domain.ChapterOriginGenerated, "Bản cuối chương một.", domain.ChapterFacts{
		Title: "Chương 1", Summary: "Mốc hỏng", KeyEvents: []string{"Thúc đẩy sai"},
		ForeshadowUpdates: []domain.ForeshadowUpdate{{ID: "missing", Action: "advance"}},
	}, domain.StyleDelta{}); err != nil {
		t.Fatal(err)
	}
	oldContent := "Bản cuối cũ của chương hai."
	if _, err := s.ChapterRecords.Accept(2, domain.ChapterOriginGenerated, oldContent, domain.ChapterFacts{
		Title: "Chương 2", Summary: "Tóm tắt gốc", KeyEvents: []string{"Sự kiện gốc"},
	}, domain.StyleDelta{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveFinalChapter(2, oldContent); err != nil {
		t.Fatal(err)
	}
	for _, chapter := range []int{1, 2} {
		if err := s.Progress.MarkChapterComplete(chapter, 3000, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "kiểm thử kiểm tra trước khi ghi"); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveDraft(2, "Chính văn mới của chương hai."); err != nil {
		t.Fatal(err)
	}

	args, err := json.Marshal(map[string]any{
		"chapter": 2, "title": "Chương 2", "summary": "Tóm tắt mới",
		"characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện mới"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = newTestCommitChapterTool(s).Execute(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "đã gỡ đóng băng và không ghi kết quả viết lại") {
		t.Fatalf("expected preflight projection error, got %v", err)
	}
	if strings.Contains(err.Error(), errs.ErrStoreWrite.Error()) {
		t.Fatalf("projection invariant must not be classified as a store write: %v", err)
	}
	final, err := s.Drafts.LoadChapterText(2)
	if err != nil || final != oldContent {
		t.Fatalf("final chapter changed before validation: %q err=%v", final, err)
	}
	record, err := s.ChapterRecords.Load(2)
	if err != nil || record == nil || record.Revision != 1 || record.Content != oldContent {
		t.Fatalf("chapter record changed before validation: %+v err=%v", record, err)
	}
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending != nil {
		t.Fatalf("invalid frozen commit must be cleared: %+v err=%v", pending, err)
	}
}

// TestCommitChapterRewriteRejectsForwardForeshadowReference cùng gốc với ca trên (issue #112):
// sổ cái là phép chiếu toàn sách, khi viết lại chương đầu trong đó còn phục bút do chương sau mới cài. Bản cũ cho qua → Projector
// phát lại theo thứ tự chương báo "thúc đẩy phục bút không rõ", lúc đó bản ghi chương đã bị ghi đè, hàng viết lại khóa chết.
// Phải chặn trước khi ghi đĩa và nói rõ "cài ở chương mấy" thì mô hình mới sửa được.
func TestCommitChapterRewriteRejectsForwardForeshadowReference(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	for _, ch := range []int{2, 7} {
		if _, err := s.ChapterRecords.Accept(ch, domain.ChapterOriginGenerated, "Chính văn bản cũ.", domain.ChapterFacts{
			Title: fmt.Sprintf("Chuong %d", ch), Summary: "Tóm tắt", KeyEvents: []string{"Sự kiện"},
		}, domain.StyleDelta{}); err != nil {
			t.Fatalf("Accept %d: %v", ch, err)
		}
		if err := s.Progress.MarkChapterComplete(ch, 3000, "", ""); err != nil {
			t.Fatalf("MarkChapterComplete %d: %v", ch, err)
		}
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "f_late", Description: "tuyến đến chương bảy mới cài", PlantedAt: 7, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "kiểm tra viết lại"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}
	if err := s.Drafts.SaveDraft(2, "Đây là chính văn chương hai sau khi viết lại."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	args, err := json.Marshal(map[string]any{
		"chapter": 2, "title": "Chương 2", "summary": "s",
		"characters": []string{"nhan vat"}, "key_events": []string{"e"},
		"foreshadow_updates": []map[string]any{{"id": "f_late", "action": "advance"}},
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	_, err = newTestCommitChapterTool(s).Execute(context.Background(), args)
	if err == nil {
		t.Fatal("tham chiếu phục bút do chương sau mới cài phải bị từ chối")
	}
	if !strings.Contains(err.Error(), "được cài ở chương 7") {
		t.Fatalf("lỗi phải chỉ ra chương cài để mô hình tự sửa, thực tế: %v", err)
	}
	// Then chốt: chặn trước khi ghi đĩa; bản ghi chương và hàng viết lại đều không được bị lần thất bại này làm bẩn.
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending != nil {
		t.Fatalf("kiểm tra thất bại không được để lại pending commit: pending=%+v err=%v", pending, err)
	}
	record, err := s.ChapterRecords.Load(2)
	if err != nil || record == nil {
		t.Fatalf("Load record: %+v err=%v", record, err)
	}
	if record.Content != "Chính văn bản cũ." {
		t.Fatalf("kiểm tra thất bại không được ghi đè bản ghi chương, thực tế %q", record.Content)
	}
	p, err := s.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if len(p.PendingRewrites) != 1 || p.PendingRewrites[0] != 2 {
		t.Fatalf("hàng viết lại phải giữ nguyên để thử lại: %v", p.PendingRewrites)
	}
}

func TestCommitChapterClearsInvalidLegacyRewritePending(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatal(err)
	}
	oldContent := "Bản cuối cũ."
	if _, err := s.ChapterRecords.Accept(2, domain.ChapterOriginGenerated, oldContent, domain.ChapterFacts{
		Title: "Chương 2", Summary: "Tóm tắt cũ", KeyEvents: []string{"Sự kiện cũ"},
	}, domain.StyleDelta{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveFinalChapter(2, oldContent); err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{{
		ID: "f_late", Description: "Phục bút về sau", PlantedAt: 7, Status: "planted",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.MarkChapterComplete(2, 3000, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "khôi phục commit đóng băng cũ"); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"chapter": 2, "title": "Chương 2", "summary": "Commit cũ không hợp lệ",
		"characters": []string{"nhan vat"}, "key_events": []string{"thúc đẩy sớm"},
		"foreshadow_updates": []map[string]any{{"id": "f_late", "action": "advance"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Signals.SavePendingCommit(domain.PendingCommit{
		Chapter: 2, Stage: domain.CommitStageStarted, Rewrite: true,
		Payload: payload, DraftContent: "Chính văn đóng băng.",
	}); err != nil {
		t.Fatal(err)
	}

	_, err = newTestCommitChapterTool(s).Execute(context.Background(), payload)
	if err == nil || !strings.Contains(err.Error(), "đã gỡ đóng băng") || !strings.Contains(err.Error(), "được cài ở chương 7") {
		t.Fatalf("expected actionable legacy pending error, got %v", err)
	}
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending != nil {
		t.Fatalf("invalid legacy pending must be cleared: %+v err=%v", pending, err)
	}
	record, err := s.ChapterRecords.Load(2)
	if err != nil || record == nil || record.Revision != 1 || record.Content != oldContent {
		t.Fatalf("clearing pending changed chapter record: %+v err=%v", record, err)
	}
}

func TestCommitChapterRefreshesSharedStyleStatsAfterRewrite(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	completed := []int{1, 2, 3, 4, 5}
	for _, chapter := range completed {
		content := fmt.Sprintf("# Chương %d\nChính văn bình thường.\nCâu chuyện tiếp diễn.", chapter)
		if err := s.Drafts.SaveFinalChapter(chapter, content); err != nil {
			t.Fatal(err)
		}
		saveTestChapterRecord(t, s, chapter, content)
		if err := s.Progress.MarkChapterComplete(chapter, 100, "", ""); err != nil {
			t.Fatal(err)
		}
	}

	styleStats := NewStyleStatsIndex(s)
	before, err := styleStats.Snapshot(completed, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if before == nil {
		t.Fatal("expected initialized style stats")
	}

	if err := s.Progress.SetPendingRewrites([]int{2}, "kiểm thử thống kê văn phong gia số"); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveDraft(2, "# Chương 2\nCậu không phải lùi bước, mà là đang chờ.\nCâu chuyện sau khi viết lại vẫn tiếp diễn."); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"title":      "Chương 2",
		"summary":    "hoàn thành viết lại để kiểm thử thống kê gia số",
		"characters": []string{"Nhan vat chinh"},
		"key_events": []string{"Hoan thanh viet lai"},
	})
	if _, err := NewCommitChapterTool(s, styleStats).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}

	after, err := styleStats.Snapshot(completed, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, pattern := range after.Patterns {
		if strings.HasPrefix(pattern.Name, "Câu chỉnh sửa") && pattern.Total == 1 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("rewrite did not refresh shared style stats: %+v", after.Patterns)
	}
}

func TestCommitChapterRewriteRecoveryUsesFrozenDraft(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatalf("UpdatePhase: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(2, "Bản cuối cũ của chương hai"); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, 100, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "kiểm thử khôi phục viết lại"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowRewriting); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}

	persistedArgs, err := json.Marshal(map[string]any{
		"chapter": 2, "title": "Tiêu đề đóng băng", "summary": "Tóm tắt đóng băng", "characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện đóng băng"},
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if err := s.Signals.SavePendingCommit(domain.PendingCommit{
		Chapter: 2, Stage: domain.CommitStageStarted, Rewrite: true, RewriteMode: "rewrite",
		Payload: persistedArgs, DraftContent: "Chính văn viết lại đã hoàn thành của chương hai",
	}); err != nil {
		t.Fatalf("SavePendingCommit: %v", err)
	}
	if err := s.Drafts.SaveDraft(2, "bản nháp bị ghi đè nhầm sau khi khởi động lại"); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	tool := newTestCommitChapterTool(s)
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"chapter":2,"summary":"tham số mới không được dùng"}`)); err != nil {
		t.Fatalf("Execute recovery: %v", err)
	}
	final, err := s.Drafts.LoadChapterText(2)
	if err != nil {
		t.Fatalf("LoadChapterText: %v", err)
	}
	if final != "Chính văn viết lại đã hoàn thành của chương hai" {
		t.Fatalf("rewrite recovery used overwritten draft: %q", final)
	}
	summary, err := s.Summaries.LoadSummary(2)
	if err != nil {
		t.Fatalf("LoadSummary: %v", err)
	}
	if summary == nil || summary.Summary != "Tóm tắt đóng băng" {
		t.Fatalf("rewrite recovery used regenerated args: %+v", summary)
	}
}

func TestCommitChapterProjectsCastFromRecords(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatalf("UpdatePhase: %v", err)
	}
	// Thiết lập hồ sơ nhân vật cốt lõi (không được lọt vào góc nhìn vai phụ).
	if err := s.Characters.Save([]domain.Character{
		{Name: "Lam Mo", Role: "Nhan vat chinh", Tier: "core"},
		{Name: "Le Thanh Nghien", Role: "Su phu", Tier: "important"},
	}); err != nil {
		t.Fatalf("Save core characters: %v", err)
	}
	if err := s.Drafts.SaveDraft(1, "Noi dung chuong mot, Lam Mo gap chu quan tro Lao Chau va cau boi A Van."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	// Tệp dẫn xuất bản cũ dù hỏng cũng không được tham gia commit hiện tại hay góc nhìn vai phụ.
	if err := os.WriteFile(filepath.Join(dir, "meta", "cast_ledger.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	tool := newTestCommitChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    1,
		"title":      "Chuong mot",
		"summary":    "Lam Mo vao tro",
		"characters": []string{"Lam Mo", "Le Thanh Nghien", "Lao Chau", "A Van"},
		"key_events": []string{"Vao tro"},
		"cast_intros": []any{
			map[string]any{"name": "Lao Chau", "brief_role": "Chu quan tro"},
			map[string]any{"name": "A Van", "brief_role": "Cau boi quan tro"},
		},
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if legacy, err := os.ReadFile(filepath.Join(dir, "meta", "cast_ledger.json")); err != nil || string(legacy) != "{" {
		t.Fatalf("commit không được đọc ghi danh sách vai phụ bản cũ: content=%q err=%v", legacy, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "meta", "rule_violations.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("commit không được tạo tệp dẫn xuất vi phạm cơ học: %v", err)
	}
	summary, err := s.Summaries.LoadSummary(1)
	if err != nil {
		t.Fatal(err)
	}
	if summary == nil || summary.Title != "Chuong mot" {
		t.Fatalf("committed title = %+v", summary)
	}

	entries, err := s.BuildCast([]int{1})
	if err != nil {
		t.Fatalf("BuildCast: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 cast entries (Lão Chu/A Vân), got %d: %+v", len(entries), entries)
	}
	byName := map[string]domain.CastEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if e, ok := byName["Lao Chau"]; !ok || e.BriefRole != "Chu quan tro" || e.FirstSeenChapter != 1 {
		t.Errorf("Lao Chau entry wrong: %+v", e)
	}
	if e, ok := byName["A Van"]; !ok || e.BriefRole != "Cau boi quan tro" || e.AppearanceCount != 1 {
		t.Errorf("A Van entry wrong: %+v", e)
	}
	if _, ok := byName["Lam Mo"]; ok {
		t.Errorf("nhân vật cốt lõi Lâm Mặc không được lọt vào góc nhìn vai phụ")
	}
	if _, ok := byName["Le Thanh Nghien"]; ok {
		t.Errorf("nhân vật cốt lõi Lý Thanh Nghiên không được lọt vào góc nhìn vai phụ")
	}
}

func TestCommitChapterReplayAfterPartialCommitDoesNotDuplicateWorldState(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Drafts.SaveDraft(1, "Noi dung chuong mot, Lam Mo gap bong toi va dot pha."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	timeline := []domain.TimelineEvent{{
		Chapter:    1,
		Time:       "Sang som",
		Event:      "Lam Mo gap bong toi",
		Characters: []string{"Lam Mo"},
	}}
	stateChanges := []domain.StateChange{{
		Chapter:  1,
		Entity:   "Lam Mo",
		Field:    "realm",
		OldValue: "Nguoi thuong",
		NewValue: "Luyen khi ky",
	}}
	foreshadow := []domain.ForeshadowUpdate{{
		ID:          "f1",
		Action:      "plant",
		Description: "Than phan bong toi",
	}}

	// Mo phong commit_chapter da ghi vao trang thai the gioi nhung tien trinh gap su co truoc khi MarkChapterComplete.
	if err := s.World.AppendTimelineEvents(timeline); err != nil {
		t.Fatalf("AppendTimelineEvents seed: %v", err)
	}
	if err := s.World.AppendStateChanges(stateChanges); err != nil {
		t.Fatalf("AppendStateChanges seed: %v", err)
	}
	if err := s.World.UpdateForeshadow(1, foreshadow); err != nil {
		t.Fatalf("UpdateForeshadow seed: %v", err)
	}
	persistedArgs, _ := json.Marshal(map[string]any{
		"chapter":            1,
		"title":              "Chương 1",
		"summary":            "Lam Mo gap bong toi va dot pha",
		"characters":         []string{"Lam Mo"},
		"key_events":         []string{"Gap bong toi", "Dot pha"},
		"timeline_events":    timeline,
		"state_changes":      stateChanges,
		"foreshadow_updates": foreshadow,
	})
	if err := s.Signals.SavePendingCommit(domain.PendingCommit{
		Chapter:      1,
		Stage:        domain.CommitStageStarted,
		Summary:      "Tom tat nua chung",
		Payload:      persistedArgs,
		DraftContent: "Noi dung chuong mot, Lam Mo gap bong toi va dot pha.",
	}); err != nil {
		t.Fatalf("SavePendingCommit: %v", err)
	}
	if err := s.Drafts.SaveDraft(1, "Chính văn bị Worker mới ghi đè sau khi khởi động lại, tuyệt đối không được lẫn vào commit cũ."); err != nil {
		t.Fatalf("overwrite draft: %v", err)
	}

	tool := newTestCommitChapterTool(s)
	// Giả lập Writer sau khi khởi động lại sinh tham số khác; khôi phục phải bỏ qua và dùng persistedArgs.
	args, _ := json.Marshal(map[string]any{
		"chapter":         1,
		"title":           "Tiêu đề sai",
		"summary":         "Tóm tắt mới sai",
		"characters":      []string{"Lâm Mặc"},
		"key_events":      []string{"Sự kiện sai"},
		"timeline_events": []domain.TimelineEvent{{Time: "ban đêm", Event: "Sự kiện mới không được ghi"}},
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute replay: %v", err)
	}

	events, _ := s.World.LoadTimeline()
	if len(events) != 1 {
		t.Fatalf("timeline duplicated after replay, got %d: %+v", len(events), events)
	}
	changes, _ := s.World.LoadStateChanges()
	if len(changes) != 1 {
		t.Fatalf("state changes duplicated after replay, got %d: %+v", len(changes), changes)
	}
	ledger, _ := s.World.LoadForeshadowLedger()
	if len(ledger) != 1 {
		t.Fatalf("foreshadow duplicated after replay, got %d: %+v", len(ledger), ledger)
	}
	pending, _ := s.Signals.LoadPendingCommit()
	if pending != nil {
		t.Fatalf("pending commit should be cleared, got %+v", pending)
	}
	if cp := s.Checkpoints.LatestByStep(domain.ChapterScope(1), "commit"); cp == nil {
		t.Fatal("commit checkpoint should be written")
	}
	final, err := s.Drafts.LoadChapterText(1)
	if err != nil {
		t.Fatalf("LoadChapterText: %v", err)
	}
	if final != "Noi dung chuong mot, Lam Mo gap bong toi va dot pha." {
		t.Fatalf("recovery used overwritten draft: %q", final)
	}
}

func TestCommitChapterRecoversProgressMarkedWindowWithExactOutput(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(2); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatalf("UpdatePhase: %v", err)
	}
	if err := s.Progress.StartChapter(1); err != nil {
		t.Fatalf("StartChapter: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(1, "Bản cuối chương một"); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: 1, Title: "Chương 1", Summary: "Tóm tắt"}); err != nil {
		t.Fatalf("SaveSummary: %v", err)
	}
	if _, err := s.ChapterRecords.Accept(1, domain.ChapterOriginGenerated, "Bản cuối chương một", domain.ChapterFacts{
		Title: "Chương 1", Summary: "Tóm tắt", KeyEvents: []string{"Sự kiện"},
	}, domain.StyleDelta{}); err != nil {
		t.Fatalf("SaveChapterRecord: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(1, 100, "mystery", "quest"); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}

	want := json.RawMessage(`{"chapter":1,"committed":true,"recovered":"exact"}`)
	if err := s.Signals.SavePendingCommit(domain.PendingCommit{
		Chapter: 1,
		Stage:   domain.CommitStageProgressMarked,
		Output:  want,
	}); err != nil {
		t.Fatalf("SavePendingCommit: %v", err)
	}

	tool := newTestCommitChapterTool(s)
	got, err := tool.Execute(context.Background(), json.RawMessage(`{"chapter":1}`))
	if err != nil {
		t.Fatalf("Execute recovery: %v", err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, got); err != nil {
		t.Fatalf("compact recovered output: %v", err)
	}
	if compact.String() != string(want) {
		t.Fatalf("recovered output = %s, want exact document %s", got, want)
	}
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending != nil {
		t.Fatalf("pending commit should be cleared, pending=%+v err=%v", pending, err)
	}
	if cp := s.Checkpoints.LatestByStep(domain.ChapterScope(1), "commit"); cp == nil {
		t.Fatal("commit checkpoint should be repaired")
	}
	p, err := s.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if p.InProgressChapter != 0 {
		t.Fatalf("in-progress chapter should be cleared, got %d", p.InProgressChapter)
	}
}

// TestCommitChapterRejectsPolishWithoutDraftChange xac minh: sau khi chuong da hoan thanh vao hang doi danh bong/viet lai,
// Nếu chính văn và tiêu đề đều không đổi, commit_chapter phải từ chối viết lại rỗng.
// TestCommitChapterNonLayeredRecompletesAfterRework xac minh sach phi phan tang sau khi hoan thanh va reopen de lam lai,
// khi nop chuong xong va hang doi trong co the tu dong quay lai trang thai complete (nhanh phi phan tang sau khi bo sung drain va ket thuc).
func TestCommitChapterNonLayeredRecompletesAfterRework(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(2); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	// Hai chuong viet xong va hoan thanh. Chuong 2 co du drafts/chapters, san sang cho nop lai.
	ch1 := "Chính văn gốc chương một."
	ch2 := "Noi dung goc chuong hai, dung de mo phong ban thao da nop."
	if err := s.Drafts.SaveFinalChapter(1, ch1); err != nil {
		t.Fatalf("SaveFinalChapter(1): %v", err)
	}
	if err := s.Drafts.SaveDraft(2, ch2); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(2, ch2); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	saveTestChapterRecord(t, s, 1, ch1)
	saveTestChapterRecord(t, s, 2, ch2)
	if err := s.Progress.MarkChapterComplete(1, 100, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete(1): %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, len([]rune(ch2)), "", ""); err != nil {
		t.Fatalf("MarkChapterComplete(2): %v", err)
	}
	if err := s.Progress.MarkComplete(); err != nil {
		t.Fatalf("MarkComplete: %v", err)
	}

	// reopen chuong 2 → phase quay ve writing, PendingRewrites=[2], flow=rewriting
	if err := s.Progress.Reopen([]int{2}, "Lam lai"); err != nil {
		t.Fatalf("Reopen: %v", err)
	}

	// Nop lai (ban nhap can khac ban thao cuoi moi duoc chap nhan)
	if err := s.Drafts.SaveDraft(2, ch2+"\n\nDoan them moi sau khi lam lai."); err != nil {
		t.Fatalf("SaveDraft (reworked): %v", err)
	}
	tool := newTestCommitChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"title":      "Chương 2",
		"summary":    "Tom tat sau khi lam lai",
		"characters": []string{"Nhan vat chinh"},
		"key_events": []string{"Don dep"},
	})
	raw, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute rework commit: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if payload["book_complete"] != true {
		t.Errorf("book_complete = %v, want true", payload["book_complete"])
	}

	p, _ := s.Progress.Load()
	if p.Phase != domain.PhaseComplete {
		t.Errorf("phase = %s, want complete (nen tu dong ket lai)", p.Phase)
	}
	if len(p.PendingRewrites) != 0 {
		t.Errorf("PendingRewrites = %v, want empty", p.PendingRewrites)
	}
}

// TestCommitChapterLayeredReopenRecompletesDespiteOpenThread xac minh ket thuc: sach phan tang sau khi reopen
// Sau khi viết lại, dù compass còn tuyến dài chưa khép (viết lại có thể xáo động), dựng lại tổng hợp xong vẫn hoàn kết lại theo "cấu trúc đầy đủ".
// khong bi ket o writing, ngan vong lap viet tran bien gioi cuoi tap cuoi (gia dinh §6.5 / known_outline_exhaustion).
// Phan chung: neu duong dan reopen van dung layeredBookComplete cap chat luong, open thread se tra false,
// book_complete la false, kiem thu se that bai.
func TestCommitChapterLayeredReopenRecompletesDespiteOpenThread(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	// Mot tap mot cung hai chuong, tat ca da trien khai
	foundation := NewSaveFoundationTool(s)
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Chu de",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung mot", "goal": "Muc tieu",
				"chapters": []map[string]any{
					{"title": "Chuong dau", "core_event": "Mo dau", "hook": "Tiep theo"},
					{"title": "Chuong hai", "core_event": "Phat trien", "hook": "Ket thuc"},
				},
			}},
		}},
		"scale": "long",
	})
	if _, err := foundation.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}

	// Hai chuong viet xong luu dia va hoan thanh
	ch2 := "Noi dung goc chuong hai, mo phong ban thao da nop."
	for ch, body := range map[int]string{1: "Noi dung chuong mot.", 2: ch2} {
		if err := s.Drafts.SaveDraft(ch, body); err != nil {
			t.Fatalf("SaveDraft %d: %v", ch, err)
		}
		if err := s.Drafts.SaveFinalChapter(ch, body); err != nil {
			t.Fatalf("SaveFinalChapter %d: %v", ch, err)
		}
		saveTestChapterRecord(t, s, ch, body)
		if err := s.Progress.MarkChapterComplete(ch, len([]rune(body)), "", ""); err != nil {
			t.Fatalf("MarkChapterComplete %d: %v", ch, err)
		}
	}
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 2, Scope: "arc", Verdict: "accept", Summary: "Đánh giá gốc"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 1, Arc: 1, Summary: "Tóm tắt cung cũ"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveVolumeSummary(domain.VolumeSummary{Volume: 1, Summary: "Tóm tắt tập cũ"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.MarkComplete(); err != nil {
		t.Fatalf("MarkComplete: %v", err)
	}

	// Mo phong "lam lai lam xao tron long tuyen": compass van con open thread chua ket
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "Nhan vat chinh ve que", OpenThreads: []string{"Ke thu chua bi tieu diet"}}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}

	// reopen chuong 2 → nop lai (ban nhap can khac ban thao cuoi moi duoc chap nhan)
	if err := s.Progress.Reopen([]int{2}, "Lam lai"); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if err := s.Drafts.SaveDraft(2, ch2+"\n\nDoan them moi sau khi lam lai."); err != nil {
		t.Fatalf("SaveDraft reworked: %v", err)
	}
	tool := newTestCommitChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter": 2, "title": "Chương 2", "summary": "Tom tat lam lai", "characters": []string{"nhan vat"}, "key_events": []string{"Don dep"},
	})
	raw, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute rework commit: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if bc, _ := out["book_complete"].(bool); bc {
		t.Error("rút xong hàng viết lại sau reopen vẫn phải đợi dựng lại hiện vật tổng hợp")
	}
	saveRebuiltArc(t, s, 1, 1)
	if !saveRebuiltVolume(t, s, 1) {
		t.Fatal("dựng lại xong phải hoàn kết lại theo cấu trúc đầy đủ (dù tuyến dài chưa khép)")
	}
	p, _ := s.Progress.Load()
	if p.Phase != domain.PhaseComplete {
		t.Errorf("phase = %s, want complete", p.Phase)
	}
	if p.ReopenedFromComplete {
		t.Error("Sau khi hoan thanh lai ReopenedFromComplete nen duoc xoa")
	}
}

func TestCommitChapterRejectsPolishWithoutDraftChange(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	// Mo phong chuong 2 da hoan thanh binh thuong: noi dung drafts va chapters giong nhau.
	original := "Noi dung goc chuong hai, dung de mo phong ban thao da nop."
	if err := s.Drafts.SaveDraft(2, original); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(2, original); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, len([]rune(original)), "mystery", "quest"); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: 2, Title: "Chương 2", Summary: "Tóm tắt gốc"}); err != nil {
		t.Fatalf("SaveSummary: %v", err)
	}

	// Vao hang doi danh bong: Flow=Polishing, PendingRewrites=[2]
	if err := s.Progress.SetPendingRewrites([]int{2}, "Kiem tra danh bong"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.Progress.SetFlow(domain.FlowPolishing); err != nil {
		t.Fatalf("SetFlow: %v", err)
	}

	tool := newTestCommitChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"title":      "Chương 2",
		"summary":    "Gia vo da danh bong",
		"characters": []string{"Nhan vat chinh"},
		"key_events": []string{"Khong thay doi"},
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected commit to be rejected when drafts equals final content")
	}

	// Viet them mot phien ban ban nhap khac → nen duoc chap nhan
	polished := original + "\n\nDoan them moi sau khi danh bong."
	if err := s.Drafts.SaveDraft(2, polished); err != nil {
		t.Fatalf("SaveDraft (polished): %v", err)
	}
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute after real polish: %v", err)
	}
}

func TestCommitChapterAllowsTitleOnlyRewrite(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatal(err)
	}
	body := "Chính văn không cần sửa, chỉ tiêu đề cần trau chuốt."
	if err := s.Drafts.SaveDraft(2, body); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveFinalChapter(2, body); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: 2, Title: "Tiêu đề cũ", Summary: "Tóm tắt gốc"}); err != nil {
		t.Fatal(err)
	}
	before, err := s.Checkpoints.AppendArtifacts(
		domain.ChapterScope(2), "commit", "chapters/02.md", "summaries/02.json",
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.MarkChapterComplete(2, len([]rune(body)), "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "tối ưu tiêu đề"); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetFlow(domain.FlowPolishing); err != nil {
		t.Fatal(err)
	}

	args, _ := json.Marshal(map[string]any{
		"chapter": 2, "title": "Tiêu đề mới chính xác hơn", "summary": "Tóm tắt gốc",
		"characters": []string{"nhan vat"}, "key_events": []string{"sự kiện sẵn có"},
	})
	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err != nil {
		t.Fatalf("title-only rewrite failed: %v", err)
	}
	summary, err := s.Summaries.LoadSummary(2)
	if err != nil {
		t.Fatal(err)
	}
	if summary == nil || summary.Title != "Tiêu đề mới chính xác hơn" {
		t.Fatalf("committed title = %+v", summary)
	}
	after := s.Checkpoints.LatestByStep(domain.ChapterScope(2), "commit")
	if after == nil || after.Seq <= before.Seq {
		t.Fatalf("title-only rewrite did not produce a new checkpoint: before=%+v after=%+v", before, after)
	}
	final, err := s.Drafts.LoadChapterText(2)
	if err != nil {
		t.Fatal(err)
	}
	// Bản cuối do hệ thống ghi dạng "# Chương N: tiêu đề" kèm chính văn: tiêu đề đổi, chính văn giữ nguyên.
	if want := domain.ChapterText(2, "Tiêu đề mới chính xác hơn", body); final != want {
		t.Fatalf("title-only rewrite final = %q, want %q", final, want)
	}
}

// TestCommitChapterLayeredRejectsOutOfRangeChapter xac minh trong che do phan tang,
// commit voi so chuong vuot ngoai pham vi layered_outline phai that bai cung, khong the su dung slog.Warn cho qua.
// Day la phanh vat ly ngan "writer chay tran sau khi phan quyet sai" (vu "Fan Gu" ch204..347).
func TestCommitChapterLayeredRejectsOutOfRangeChapter(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	// Tao mot layered_outline chi co 1 tap 1 cung 1 chuong
	foundation := NewSaveFoundationTool(s)
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Chu de",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung mot", "goal": "Muc tieu",
				"chapters": []map[string]any{
					{"title": "Chuong dau", "core_event": "Mo dau", "hook": "Tiep theo"},
				},
			}},
		}},
		"scale": "long",
	})
	if _, err := foundation.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhaseWriting)

	// Commit chuong tran bien 2 phai that bai cung
	if err := s.Drafts.SaveDraft(2, "Noi dung chuong tran bien, phai bi chan lai."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	tool := newTestCommitChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter":    2,
		"title":      "Chương 2",
		"summary":    "Chuong tran bien",
		"characters": []string{"Nhan vat chinh"},
		"key_events": []string{"Khong duoc phep"},
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected commit to fail when chapter out of layered outline range")
	}

	// File chuong khong nen duoc luu dia, Progress khong nen tien
	if _, statErr := os.Stat(dir + "/chapters/02.md"); !os.IsNotExist(statErr) {
		t.Fatalf("chapter 2 should not be persisted, stat err=%v", statErr)
	}
	progress, _ := s.Progress.Load()
	if len(progress.CompletedChapters) != 0 {
		t.Fatalf("CompletedChapters should stay empty, got %v", progress.CompletedChapters)
	}
}

// TestCommitChapterLayeredAutoCompletesWhenDone xac minh nen ket thuc xac dinh tinh phan tang:
// Khi toan bo dan y da trien khai va viet xong + khong co cung xuong + khong co viec lam lai + phuc but hoat dong bang khong + long tuyen compass da ket,
// Đánh giá và tóm tắt cung cuối xong thì tự đẩy Phase=Complete, không dựa vào việc architect chủ động gọi complete_book.
// Day la ban sua loi livelock duoc gioi thieu sau khi 9bf26a5 xoa ket thuc tu dong phan tang (mo hinh cuoi tap cuoi khong append
// cung khong complete → writer chay tran vong lap).
func TestCommitChapterLayeredAutoCompletesWhenDone(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	// Mot tap mot cung hai chuong, tat ca da trien khai (khong co cung xuong)
	foundation := NewSaveFoundationTool(s)
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Chu de",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung mot", "goal": "Muc tieu",
				"chapters": []map[string]any{
					{"title": "Chuong dau", "core_event": "Mo dau", "hook": "Tiep theo"},
					{"title": "Chuong hai", "core_event": "Phat trien", "hook": "Ket thuc"},
				},
			}},
		}},
		"scale": "long",
	})
	if _, err := foundation.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}
	// Long tuyen compass da ket (OpenThreads rong)
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "Nhan vat chinh ve que"}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhaseWriting)

	tool := newTestCommitChapterTool(s)
	commit := func(ch int) map[string]any {
		if err := s.Drafts.SaveDraft(ch, fmt.Sprintf("Noi dung chuong %d, dung de kiem thu ket thuc xac dinh tinh.", ch)); err != nil {
			t.Fatalf("SaveDraft %d: %v", ch, err)
		}
		args, _ := json.Marshal(map[string]any{
			"chapter": ch, "title": fmt.Sprintf("Chuong %d", ch), "summary": "Tóm tắt", "characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện"},
		})
		raw, err := tool.Execute(context.Background(), args)
		if err != nil {
			t.Fatalf("Execute ch%d: %v", ch, err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("Unmarshal ch%d: %v", ch, err)
		}
		return out
	}

	// Chuong 1: chua viet xong, khong nen ket thuc
	if bc, _ := commit(1)["book_complete"].(bool); bc {
		t.Fatal("Viet xong chuong 1 khong nen kich hoat ket thuc")
	}
	if p, _ := s.Progress.Load(); p.Phase == domain.PhaseComplete {
		t.Fatal("Viet xong chuong 1 phase khong nen la complete")
	}

	// Chương 2 (chương cuối): vẫn phải đợi đánh giá và tóm tắt, không bỏ qua khâu chất lượng.
	if bc, _ := commit(2)["book_complete"].(bool); bc {
		t.Fatal("viết xong chương cuối không được bỏ qua hiện vật tổng hợp")
	}
	if _, err := NewSaveReviewTool(s).Execute(t.Context(), basisReviewArgs(t, "arc", 2)); err != nil {
		t.Fatal(err)
	}
	saveRebuiltArc(t, s, 1, 1)
	if !saveRebuiltVolume(t, s, 1) {
		t.Fatal("đánh giá và tóm tắt xong hết phải tự hoàn kết")
	}
	if p, _ := s.Progress.Load(); p.Phase != domain.PhaseComplete {
		t.Fatalf("expected phase=complete, got %s", p.Phase)
	}
}

// TestCommitChapterFinaleVolumeCompletesDespiteOpenThreads kiểm chứng toàn chuỗi tập thu quan:
// sau khi đã tuyên bố tập thu quan (append_volume kèm final:true):
//  1. Commit chương cuối chưa hoàn kết: hoàn kết không giành trước bộ ba kết thúc tập (đánh giá cung/tóm tắt cung/tóm tắt tập),
//     kết cục phải qua cửa chất lượng của editor;
//  2. Đủ bộ ba, tóm tắt tập ghi đĩa (điểm kích hoạt save_volume_summary) là hoàn kết, không còn đòi
//     phục bút/tuyến dài cùng về không, nếu không sách bị estimated_scale đánh giá quá cao sẽ mãi không hoàn kết hợp lệ.
//
// Đối chiếu với NoAutoCompleteWithOpenThreads bên dưới: cùng còn tuyến dài, chưa tuyên bố thì không hoàn kết, đã tuyên bố thì hoàn kết.
func TestCommitChapterFinaleVolumeCompletesDespiteOpenThreads(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	foundation := NewSaveFoundationTool(s)
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Chu de",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung mot", "goal": "Muc tieu",
				"chapters": []map[string]any{{"title": "Chuong dau", "core_event": "Mo dau", "hook": "Tiep theo"}},
			}},
		}},
		"scale": "long",
	})
	if _, err := foundation.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}

	// Cuối tập tuyên bố tập thu quan: append_volume kèm final:true
	appendArgs, _ := json.Marshal(map[string]any{
		"type":   "append_volume",
		"reason": "tuyến dài khép được trong một tập, tuyên bố tập thu quan",
		"content": map[string]any{
			"index": 2, "title": "Tập chót", "theme": "Thu kết", "final": true,
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung thu quan", "goal": "thu hồi mọi tuyến dài",
				"chapters": []map[string]any{{"title": "Chương cuối", "core_event": "Hợp", "hook": "Ket thuc"}},
			}},
		},
	})
	raw, err := foundation.Execute(context.Background(), appendArgs)
	if err != nil {
		t.Fatalf("Execute append_volume: %v", err)
	}
	var appendOut map[string]any
	if err := json.Unmarshal(raw, &appendOut); err != nil {
		t.Fatalf("Unmarshal append result: %v", err)
	}
	if appendOut["final_volume"] != true {
		t.Fatalf("append_volume phải trả sự kiện final_volume=true, got %v", appendOut)
	}

	// Tuyến dài chưa khép (chưa tuyên bố thì điều này chặn hoàn kết, xem test đối chiếu)
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "Nhan vat chinh ve que", OpenThreads: []string{"Ke thu chua bi tieu diet"}}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhaseWriting)

	tool := newTestCommitChapterTool(s)
	commit := func(ch int) map[string]any {
		if err := s.Drafts.SaveDraft(ch, fmt.Sprintf("Nội dung chính văn chương %d, dùng kiểm thử hoàn kết tập thu quan.", ch)); err != nil {
			t.Fatalf("SaveDraft %d: %v", ch, err)
		}
		args, _ := json.Marshal(map[string]any{
			"chapter": ch, "title": fmt.Sprintf("Chuong %d", ch), "summary": "Tóm tắt", "characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện"},
		})
		raw, err := tool.Execute(context.Background(), args)
		if err != nil {
			t.Fatalf("Execute ch%d: %v", ch, err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("Unmarshal ch%d: %v", ch, err)
		}
		return out
	}

	// Chương 1 (không phải chương cuối tập chót): không được hoàn kết
	if bc, _ := commit(1)["book_complete"].(bool); bc {
		t.Fatal("tập thu quan chưa viết xong không được hoàn kết")
	}
	// Hiện vật tổng hợp của tập một phải xong trước, tóm tắt cuối tập hai mới là đích hiện tại của Router.
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 1, Scope: "arc", Verdict: "accept", Summary: "Đánh giá tập một"}); err != nil {
		t.Fatalf("SaveReview v1: %v", err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 1, Arc: 1, Title: "Cung một", Summary: "Hoàn thành", KeyEvents: []string{"Mo dau"}}); err != nil {
		t.Fatalf("SaveArcSummary v1: %v", err)
	}
	if err := s.Summaries.SaveVolumeSummary(domain.VolumeSummary{Volume: 1, Title: "Tap mot", Summary: "Hoàn thành", KeyEvents: []string{"Mo dau"}}); err != nil {
		t.Fatalf("SaveVolumeSummary v1: %v", err)
	}
	// Chương 2 (chương cuối tập thu quan): bộ ba chưa đủ, hoàn kết không được giành trước đánh giá/tóm tắt của editor
	if bc, _ := commit(2)["book_complete"].(bool); bc {
		t.Fatal("commit chương cuối khi bộ ba chưa đủ, không được hoàn kết")
	}
	if p, _ := s.Progress.Load(); p.Phase == domain.PhaseComplete {
		t.Fatal("hoàn kết không được xảy ra trước đánh giá và tóm tắt cuối tập")
	}

	// Bộ ba kết thúc tập: sau khi đánh giá cung + tóm tắt cung ghi đĩa, tóm tắt tập (save_volume_summary) là điểm kích hoạt hoàn kết
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 2, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung cuối"}); err != nil {
		t.Fatalf("SaveReview: %v", err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 2, Arc: 1, Title: "Cung thu quan", Summary: "Thu kết", KeyEvents: []string{"kết cục"}}); err != nil {
		t.Fatalf("SaveArcSummary: %v", err)
	}
	volTool := NewSaveVolumeSummaryTool(s)
	volArgs, _ := json.Marshal(map[string]any{
		"volume": 2, "title": "Tập chót", "summary": "khép cả tập", "key_events": []string{"kết cục"},
	})
	volRaw, err := volTool.Execute(context.Background(), volArgs)
	if err != nil {
		t.Fatalf("Execute save_volume_summary: %v", err)
	}
	var volOut map[string]any
	if err := json.Unmarshal(volRaw, &volOut); err != nil {
		t.Fatalf("Unmarshal volume summary result: %v", err)
	}
	if volOut["book_complete"] != true {
		t.Fatalf("tóm tắt tập ghi đĩa phải kích hoạt hoàn kết thu quan và báo book_complete, got %v", volOut)
	}
	if p, _ := s.Progress.Load(); p.Phase != domain.PhaseComplete {
		t.Fatalf("expected phase=complete, got %s", p.Phase)
	}
}

// TestCommitChapterFinaleSkeletonArcBlocksCompletion kiểm chứng cửa cấu trúc của hoàn kết thu quan:
// tập thu quan còn cung khung xương (nội dung quy hoạch chưa viết) thì dù đủ bộ ba cũng không được hoàn kết; đây là
// phòng tuyến duy nhất chống "hoàn kết quá sớm" (điều kiện 2 của layeredStructurallyComplete).
func TestCommitChapterFinaleSkeletonArcBlocksCompletion(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	foundation := NewSaveFoundationTool(s)
	// Tập thu quan: cung một đã mở rộng 1 chương, cung hai vẫn là khung xương
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tập chót", "theme": "Thu kết", "final": true,
			"arcs": []map[string]any{
				{"index": 1, "title": "Cung thu quan", "goal": "thu tuyến",
					"chapters": []map[string]any{{"title": "Chuong dau", "core_event": "Mo dau", "hook": "Tiep theo"}}},
				{"index": 2, "title": "Cung khung xương", "goal": "chờ mở rộng", "estimated_chapters": 5},
			},
		}},
		"scale": "long",
	})
	if _, err := foundation.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "về quê"}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhaseWriting)

	tool := newTestCommitChapterTool(s)
	if err := s.Drafts.SaveDraft(1, "Noi dung chuong mot."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"chapter": 1, "title": "Chương 1", "summary": "Tóm tắt", "characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện"},
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	// Đủ bộ ba cũng không cho qua: cung khung xương nghĩa là nội dung quy hoạch chưa viết
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 1, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung"}); err != nil {
		t.Fatalf("SaveReview: %v", err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 1, Arc: 1, Title: "Cung thu quan", Summary: "s", KeyEvents: []string{"e"}}); err != nil {
		t.Fatalf("SaveArcSummary: %v", err)
	}
	volTool := NewSaveVolumeSummaryTool(s)
	volArgs, _ := json.Marshal(map[string]any{
		"volume": 1, "title": "Tập chót", "summary": "s", "key_events": []string{"e"},
	})
	if _, err := volTool.Execute(context.Background(), volArgs); err == nil || !strings.Contains(err.Error(), "hiện không có hiện vật") {
		t.Fatalf("cung khung xương chưa mở rộng thì tập chưa kết thúc, tóm tắt tập phải bị từ chối, got %v", err)
	}
	if p, _ := s.Progress.Load(); p.Phase == domain.PhaseComplete {
		t.Fatal("cung khung xương chưa mở rộng, phase không được là complete")
	}
}

// TestCommitChapterLayeredNoAutoCompleteWithOpenThreads xac minh tinh bao thu: khi van con long tuyen hoat dong
// du chuong viet day du cung khong tu dong ket thuc, trao quyen phan quyet "co tiep tuc hay khong" cho kien truc su.

// TestCommitChapterLayeredNoAutoCompleteWithOpenThreads xac minh tinh bao thu: khi van con long tuyen hoat dong
// du chuong viet day du cung khong tu dong ket thuc, trao quyen phan quyet "co tiep tuc hay khong" cho kien truc su.
func TestCommitChapterLayeredNoAutoCompleteWithOpenThreads(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	foundation := NewSaveFoundationTool(s)
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Chu de",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung mot", "goal": "Muc tieu",
				"chapters": []map[string]any{{"title": "Chuong dau", "core_event": "Mo dau", "hook": "Tiep theo"}},
			}},
		}},
		"scale": "long",
	})
	if _, err := foundation.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}
	// Van con long tuyen hoat dong chua ket
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "Nhan vat chinh ve que", OpenThreads: []string{"Ke thu chua bi tieu diet"}}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhaseWriting)

	if err := s.Drafts.SaveDraft(1, "Noi dung chuong duy nhat, nhung long tuyen chua ket."); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	tool := newTestCommitChapterTool(s)
	args, _ := json.Marshal(map[string]any{
		"chapter": 1, "title": "Chương 1", "summary": "Tóm tắt", "characters": []string{"nhan vat"}, "key_events": []string{"Sự kiện"},
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if p, _ := s.Progress.Load(); p.Phase == domain.PhaseComplete {
		t.Fatal("Long tuyen hoat dong chua ket khong nen tu dong hoan thanh")
	}
}

// Số chương và tiêu đề của bản cuối do hệ thống ghi thống nhất dạng "# Chương N: tiêu đề" theo title đã commit, dòng tiêu đề sẵn trong bản nháp bị gỡ.
func TestCommitChapterWritesCanonicalHeading(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(10); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveDraft(1, "Chương 1《Đêm mưa》\n\nAnh nhìn ra cửa sổ."); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{
		"chapter": 1, "title": "Người về đêm mưa", "summary": "Tiến triển", "characters": []string{"nhan vat"}, "key_events": []string{"trở về"},
	})
	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	final, err := s.Drafts.LoadChapterText(1)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# Chương 1: Người về đêm mưa\n\nAnh nhìn ra cửa sổ."; final != want {
		t.Fatalf("final = %q, want %q", final, want)
	}
}
