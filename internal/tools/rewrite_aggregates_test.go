package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/voocel/ainovel-cli/internal/diag"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/store"
)

func rewriteAggregatesFixture(t *testing.T) *store.Store {
	t.Helper()
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(8); err != nil {
		t.Fatal(err)
	}
	var volumes []domain.VolumeOutline
	for v := 1; v <= 2; v++ {
		volume := domain.VolumeOutline{Index: v, Title: fmt.Sprintf("Tập %d", v)}
		for a := 1; a <= 2; a++ {
			volume.Arcs = append(volume.Arcs, domain.ArcOutline{Index: a, Chapters: []domain.OutlineEntry{{Title: "Chương trước"}, {Title: "Chương sau"}}})
		}
		volumes = append(volumes, volume)
	}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline(domain.FlattenOutline(volumes)); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatal(err)
	}
	for ch := 1; ch <= 8; ch++ {
		title := fmt.Sprintf("Tiêu đề %d", ch)
		content := domain.ChapterText(ch, title, fmt.Sprintf("Nhân vật chính chờ ở chỗ thứ %d, không hành động.", ch))
		if err := s.Drafts.SaveFinalChapter(ch, content); err != nil {
			t.Fatal(err)
		}
		facts := domain.ChapterFacts{Title: title, Summary: "Tóm tắt cũ", KeyEvents: []string{"chờ đợi"}}
		if _, err := s.ChapterRecords.Accept(ch, domain.ChapterOriginGenerated, content, facts, domain.StyleDelta{}); err != nil {
			t.Fatal(err)
		}
		if err := s.Progress.MarkChapterComplete(ch, domain.WordCount(content), "", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: ch, Title: title, Summary: facts.Summary}); err != nil {
			t.Fatal(err)
		}
	}
	for v := 1; v <= 2; v++ {
		for a := 1; a <= 2; a++ {
			end := (v-1)*4 + a*2
			basis, err := s.ChapterRecords.LoadVersions([]int{end - 1, end})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.World.SaveReview(domain.ReviewEntry{Chapter: end, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung gốc", Basis: basis}); err != nil {
				t.Fatal(err)
			}
			if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: v, Arc: a, Summary: "Tóm tắt cung cũ"}); err != nil {
				t.Fatal(err)
			}
			if err := s.Characters.SaveSnapshots(v, a, []domain.CharacterSnapshot{{Volume: v, Arc: a, Name: "nhan vat", Status: "chờ đợi"}}); err != nil {
				t.Fatal(err)
			}
			if err := s.World.SaveArcStyleRules(domain.WritingStyleRules{Volume: v, Arc: a, Prose: []string{"Quy tắc cũ"}}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Summaries.SaveVolumeSummary(domain.VolumeSummary{Volume: v, Summary: "Tóm tắt tập cũ"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "Nhan vat chinh ve que", OpenThreads: []string{"tuyến dài chưa khép của sách gốc"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.MarkComplete(); err != nil {
		t.Fatal(err)
	}
	return s
}

func rebuiltArcArgs(t *testing.T, volume, arc int) []byte {
	t.Helper()
	var args map[string]any
	if err := json.Unmarshal(validArcSummaryArgs(t), &args); err != nil {
		t.Fatal(err)
	}
	args["volume"], args["arc"] = volume, arc
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func saveRebuiltArc(t *testing.T, s *store.Store, volume, arc int) {
	t.Helper()
	if _, err := NewSaveArcSummaryTool(s).Execute(t.Context(), rebuiltArcArgs(t, volume, arc)); err != nil {
		t.Fatal(err)
	}
}

func saveRebuiltVolume(t *testing.T, s *store.Store, volume int) bool {
	t.Helper()
	args, err := json.Marshal(map[string]any{"volume": volume, "title": "Tập dựng lại", "summary": "tóm tắt tập dựa trên chính văn đã sửa", "key_events": []string{"hành động mới"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := NewSaveVolumeSummaryTool(s).Execute(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		BookComplete bool `json:"book_complete"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result.BookComplete
}

func TestInternalRewriteRefreshesOnlyAffectedAggregatesBeforeCompletion(t *testing.T) {
	s := rewriteAggregatesFixture(t)
	original, err := s.World.LoadReview(2)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 6, Scope: "global", Verdict: "accept", Summary: "đánh giá cũ của sáu chương đầu"}); err != nil {
		t.Fatal(err)
	}
	if err := ReopenBook(s, []int{1, 7, 8}, "sửa hai cung"); err != nil {
		t.Fatal(err)
	}
	commitReviewChange(t, s, 1, "Tiêu đề 1", "Nhân vật chính tìm được nhân chứng, phải trả giá.")
	if summary, err := s.Summaries.LoadArcSummary(1, 1); err != nil || summary != nil {
		t.Fatalf("tóm tắt của cung bị sửa phải vô hiệu: %+v %v", summary, err)
	}
	if summary, err := s.Summaries.LoadVolumeSummary(1); err != nil || summary != nil {
		t.Fatalf("tóm tắt tập chứa nó phải vô hiệu: %+v %v", summary, err)
	}
	if snapshots, err := s.Characters.LoadSnapshots(1, 1); err != nil || len(snapshots) != 0 {
		t.Fatalf("ảnh chụp của cung bị sửa phải vô hiệu: %+v %v", snapshots, err)
	}
	if rules, err := s.World.LoadArcStyleRules(1, 1); err != nil || rules != nil {
		t.Fatalf("quy tắc của cung bị sửa phải vô hiệu: %+v %v", rules, err)
	}
	if rules, err := s.World.LoadStyleRules(); err != nil || rules == nil || rules.Volume != 2 || rules.Arc != 2 {
		t.Fatalf("quy tắc của cung sau phải giữ: %+v %v", rules, err)
	}
	for _, pos := range [][2]int{{1, 2}, {2, 1}, {2, 2}} {
		if summary, err := s.Summaries.LoadArcSummary(pos[0], pos[1]); err != nil || summary == nil {
			t.Fatalf("cung không liên quan phải giữ: %v %+v %v", pos, summary, err)
		}
		if snapshots, err := s.Characters.LoadSnapshots(pos[0], pos[1]); err != nil || len(snapshots) == 0 {
			t.Fatalf("ảnh chụp không liên quan phải giữ: %v %+v %v", pos, snapshots, err)
		}
	}
	commitReviewChange(t, s, 7, "Tiêu đề 7", "Nhân vật chính chấp nhận rủi ro, mang về bằng chứng then chốt.")
	commitReviewChange(t, s, 8, "Tiêu đề 8", "Bằng chứng được công khai, xung đột được giải quyết.")
	if review, err := s.World.LoadGlobalReview(6); err != nil || !slices.Equal(review.UnverifiedChapters(), []int{1}) {
		t.Fatalf("đánh giá toàn cục chỉ ghi các sửa đổi trong phạm vi chốt: %+v %v", review, err)
	}
	s = store.NewStore(s.Dir()) // Sự kiện vô hiệu phải khôi phục được sau khi khởi động lại.
	state, err := flow.LoadState(s)
	if err != nil || state.Progress.Phase != domain.PhaseWriting || len(state.Progress.PendingRewrites) != 0 || state.ReviewRecheck != nil {
		t.Fatalf("rút xong viết lại phải đợi dựng lại tổng hợp: %+v %v", state, err)
	}
	if state.AggregateRefresh == nil || state.AggregateRefresh.Kind != flow.AggregateArcSummary || state.AggregateRefresh.Volume != 1 || state.AggregateRefresh.Arc != 1 {
		t.Fatalf("chỉ dựng lại tóm tắt, không chạy lại đánh giá toàn lượng: %+v", state.AggregateRefresh)
	}
	if complete, err := ReconcileRewrittenBook(s, state.Progress); err != nil || complete {
		t.Fatalf("đánh giá cũ không được làm sách viết lại thiếu tóm tắt hoàn kết sớm: %v %v", complete, err)
	}
	if _, err := NewSaveFoundationTool(s).Execute(t.Context(), []byte(`{"type":"complete_book","content":{},"reason":"đã nộp phần viết lại"}`)); !errors.Is(err, errs.ErrToolPrecondition) {
		t.Fatalf("hoàn kết tường minh cũng không được lách việc dựng lại: %v", err)
	}
	review, err := s.World.LoadReview(2)
	if err != nil || review.Summary != original.Summary || !reflect.DeepEqual(review.Basis, original.Basis) || !slices.Equal(review.UnverifiedChapters(), []int{1}) {
		t.Fatalf("giữ đánh giá lịch sử và nêu rõ thay đổi hiện tại chưa nghiệm thu: %+v %v", review, err)
	}
	if review.RevisedChapters[0].Revision != 2 {
		t.Fatalf("phải ghi phiên bản sau khi sửa: %+v", review.RevisedChapters)
	}
	saveRebuiltArc(t, s, 1, 1)
	if saveRebuiltVolume(t, s, 1) {
		t.Fatal("tập kia còn chờ dựng lại, không được hoàn kết sớm")
	}
	saveRebuiltArc(t, s, 2, 2)
	if !saveRebuiltVolume(t, s, 2) {
		t.Fatal("dựng lại hết phải kết thúc theo cấu trúc đầy đủ, không bị tuyến dài cũ chặn")
	}
	p, err := s.Progress.Load()
	if err != nil || p.Phase != domain.PhaseComplete || p.ReopenedFromComplete {
		t.Fatalf("trạng thái hoàn kết chưa khép: %+v %v", p, err)
	}
	found := false
	for _, finding := range diag.Analyze(s).Findings {
		found = found || finding.Rule == "UnverifiedReviewRevisions"
	}
	if !found {
		t.Fatal("hoàn kết không được giả thay đổi chưa rà soát là đã nghiệm thu lại, chẩn đoán phải thấy")
	}
}

func TestRewriteAggregateInvalidationRecoversAndKeepsLaterRules(t *testing.T) {
	s := rewriteAggregatesFixture(t)
	if err := ReopenBook(s, []int{1}, "bổ sung hành động"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Dir(), "summaries/vol-v01.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(path, "blocker")
	if err := os.WriteFile(blocker, []byte("block"), 0o644); err != nil {
		t.Fatal(err)
	}
	const body = "Nhân vật chính rời ngưỡng cửa, tìm được nhân chứng mới."
	if err := s.Drafts.SaveDraft(1, body); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"chapter":1,"title":"Tiêu đề 1","summary":"tóm tắt sửa đổi đóng băng","key_events":["hành động mới"]}`)
	if _, err := newTestCommitChapterTool(s).Execute(t.Context(), args); !errors.Is(err, errs.ErrStoreWrite) {
		t.Fatalf("vô hiệu thất bại phải báo lỗi rõ: %v", err)
	}
	if record, err := s.ChapterRecords.Load(1); err != nil || record.Revision != 1 {
		t.Fatalf("vô hiệu xong mới được tiếp nhận chính văn mới: %+v %v", record, err)
	}
	if pending, err := s.Signals.LoadPendingCommit(); err != nil || pending == nil || pending.Stage != domain.CommitStageStarted {
		t.Fatalf("phải giữ commit khôi phục được: %+v %v", pending, err)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.Drafts.SaveDraft(1, "Bản nháp ghi đè về sau, không thay được chính văn đóng băng."); err != nil {
		t.Fatal(err)
	}
	s = store.NewStore(s.Dir())
	if _, err := newTestCommitChapterTool(s).Execute(t.Context(), []byte(`{"chapter":1}`)); err != nil {
		t.Fatal(err)
	}
	if record, err := s.ChapterRecords.Load(1); err != nil || record.Revision != 2 || record.Content != domain.ChapterText(1, "Tiêu đề 1", body) {
		t.Fatalf("khôi phục phải dùng đúng phiên bản đóng băng: %+v %v", record, err)
	}
	saveRebuiltArc(t, s, 1, 1)
	if rules, err := s.World.LoadStyleRules(); err != nil || rules == nil || rules.Volume != 2 || rules.Arc != 2 {
		t.Fatalf("dựng lại cung đầu không được ghi đè quy tắc giai đoạn sau: %+v %v", rules, err)
	}
	tool := NewSaveArcSummaryTool(s)
	if _, err := tool.Execute(t.Context(), rebuiltArcArgs(t, 1, 1)); err != nil {
		t.Fatalf("cung lịch sử cũng phải phát lại lũy đẳng được: %v", err)
	}
	var different map[string]any
	if err := json.Unmarshal(rebuiltArcArgs(t, 1, 1), &different); err != nil {
		t.Fatal(err)
	}
	different["style_rules"].(map[string]any)["prose"] = []string{"quy tắc khác"}
	changedArgs, err := json.Marshal(different)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), changedArgs); !errors.Is(err, errs.ErrToolConflict) {
		t.Fatalf("vòng dựng lại mới xong vẫn phải giữ bảo vệ chống ghi đè: %v", err)
	}
	if !saveRebuiltVolume(t, s, 1) {
		t.Fatal("khôi phục và dựng lại xong phải hoàn kết lại")
	}
}

func TestTitleOnlyRewriteKeepsAggregates(t *testing.T) {
	s := rewriteAggregatesFixture(t)
	if err := ReopenBook(s, []int{1}, "chỉ đổi tiêu đề"); err != nil {
		t.Fatal(err)
	}
	commitReviewChange(t, s, 1, "Tiêu đề mới", "Nhân vật chính chờ ở chỗ thứ 1, không hành động.\r\n\r\n")
	if summary, err := s.Summaries.LoadArcSummary(1, 1); err != nil || summary == nil || summary.Summary != "Tóm tắt cung cũ" {
		t.Fatalf("chỉ sửa tiêu đề không dựng lại tóm tắt: %+v %v", summary, err)
	}
	if review, err := s.World.LoadReview(2); err != nil || len(review.RevisedChapters) != 0 || review.Recheck != nil {
		t.Fatalf("chỉ sửa tiêu đề không giao rà soát: %+v %v", review, err)
	}
	if p, err := s.Progress.Load(); err != nil || p.Phase != domain.PhaseComplete {
		t.Fatalf("chỉ sửa tiêu đề được kết thúc thẳng: %+v %v", p, err)
	}
}
