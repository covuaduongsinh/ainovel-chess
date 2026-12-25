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

	"github.com/voocel/ainovel-cli/internal/diag"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/store"
)

func reviewCheckFixture(t *testing.T, chapters []int) (*store.Store, []byte) {
	t.Helper()
	s := setupArcReviewStore(t)
	for ch := 1; ch <= 4; ch++ {
		title := fmt.Sprintf("Tiêu đề %d", ch)
		content := domain.ChapterText(ch, title, fmt.Sprintf("Nhân vật chính chờ ở chỗ thứ %d, không hành động.", ch))
		if err := s.Drafts.SaveFinalChapter(ch, content); err != nil {
			t.Fatal(err)
		}
		facts := domain.ChapterFacts{Title: title, Summary: "Tóm tắt gốc", KeyEvents: []string{"chờ đợi"}}
		if _, err := s.ChapterRecords.Accept(ch, domain.ChapterOriginGenerated, content, facts, domain.StyleDelta{}); err != nil {
			t.Fatal(err)
		}
		if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: ch, Title: title, Summary: facts.Summary}); err != nil {
			t.Fatal(err)
		}
	}
	r := domain.ReviewEntry{
		Chapter: 4, Scope: "arc", Verdict: "polish", Summary: "cung này thiếu hành động thúc đẩy",
		Dimensions: []domain.DimensionScore{{Dimension: "pacing", Score: 60, Comment: "chờ đi chờ lại"}},
		Issues: []domain.ConsistencyIssue{
			{Type: "pacing", Severity: "error", Description: "thiếu hành động", Evidence: "chờ, không hành động", Chapters: chapters, RequiresChange: true},
			{Type: "aesthetic", Severity: "warning", Description: "điều chỉnh giọng tùy chọn", Evidence: "chờ đợi", Chapters: []int{3}},
		},
	}
	args, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	return s, args
}

func commitReviewChange(t *testing.T, s *store.Store, chapter int, title, body string) {
	t.Helper()
	if err := s.Drafts.SaveDraft(chapter, body); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]any{
		"chapter": chapter, "title": title, "summary": "tóm tắt sau khi sửa", "key_events": []string{"hành động mới"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newTestCommitChapterTool(s).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}
}

func TestReviewCheckBatchesChangesAndDoesNotLoop(t *testing.T) {
	s, originalArgs := reviewCheckFixture(t, []int{3, 4})
	original, err := s.World.LoadReview(4)
	if err != nil {
		t.Fatal(err)
	}
	originalBasis := slices.Clone(original.Basis)
	commitReviewChange(t, s, 3, "Tiêu đề 3", "Nhân vật chính rời ngưỡng cửa, tìm được nhân chứng mới.")
	checkArgs := []byte(`{"chapter":4,"scope":"arc","summary":"hành động vẫn thiếu cái giá","unresolved_issues":[{"issue":1,"evidence":"vẫn chỉ đứng ngoài cửa chờ"}]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(context.Background(), checkArgs); !errors.Is(err, errs.ErrToolPrecondition) {
		t.Fatalf("hàng chưa rút hết không được rà soát sớm: %v", err)
	}
	s = store.NewStore(s.Dir()) // Khởi động lại không được mất lần rà soát đã đăng ký, cũng không được chạy trước phần viết lại còn lại.
	state, err := flow.LoadState(s)
	if err != nil || flow.Route(state).Agent != "writer" {
		t.Fatalf("còn viết lại thì phải giao writer trước: state=%+v err=%v", state, err)
	}
	commitReviewChange(t, s, 4, "Tiêu đề 4", "Nhân vật chính vẫn chỉ đứng ngoài cửa chờ.")
	s = store.NewStore(s.Dir())
	state, err = flow.LoadState(s)
	if err != nil {
		t.Fatal(err)
	}
	if state.ReviewRecheck == nil || !slices.Equal(state.ReviewRecheck.Recheck.Chapters, []int{3, 4}) {
		t.Fatalf("phải gộp cả lô thay đổi chính văn: %+v", state.ReviewRecheck)
	}
	if inst := flow.Route(state); inst == nil || inst.Agent != "editor" || !strings.Contains(inst.Task, "save_review_check") {
		t.Fatalf("phải rà soát trước rồi mới sinh tóm tắt: %+v", inst)
	}
	ctx, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), []byte(`{"chapter":4}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Working struct {
			Recheck struct {
				Chapters []int             `json:"changed_chapters"`
				Issues   []json.RawMessage `json:"issues"`
			} `json:"review_recheck"`
		} `json:"working_memory"`
	}
	if err := json.Unmarshal(ctx, &payload); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(payload.Working.Recheck.Chapters, []int{3, 4}) || len(payload.Working.Recheck.Issues) != 1 {
		t.Fatalf("chỉ được cung cấp chương đã sửa và vấn đề gốc liên quan: %s", ctx)
	}
	// Lời gọi lưu gốc phát lại lũy đẳng được nhưng không được vào hàng lại.
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), originalArgs); err != nil {
		t.Fatalf("phát lại đánh giá gốc không được xung đột với metadata rà soát của hệ thống: %v", err)
	}
	newReview := []byte(`{"chapter":3,"scope":"chapter","verdict":"accept","summary":"đánh giá mới","dimensions":[{"dimension":"pacing","score":80,"comment":"chấp nhận được"}],"issues":[]}`)
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), newReview); !errors.Is(err, errs.ErrToolPrecondition) {
		t.Fatalf("đang chờ rà soát không được mở vòng đánh giá khác: %v", err)
	}
	tool := NewSaveReviewCheckTool(s)
	if err := llmcontract.ValidateStrictReady(tool.Schema()); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"chapter":4,"scope":"arc","summary":"vấn đề ngoài phạm vi","unresolved_issues":[{"issue":2,"evidence":"vấn đề giọng điệu không liên quan"}]}`,
		`{"chapter":4,"scope":"arc","summary":"vấn đề bịa","unresolved_issues":[{"issue":9,"evidence":"đánh giá gốc không có"}]}`,
		`{"chapter":4,"scope":"arc","summary":"không bằng chứng","unresolved_issues":[{"issue":1,"evidence":""}]}`,
		`{"chapter":4,"scope":"arc","summary":"phiên bản giả","unresolved_issues":[],"basis":[]}`,
	} {
		if _, err := tool.Execute(context.Background(), []byte(bad)); !errors.Is(err, errs.ErrToolArgs) {
			t.Fatalf("phải từ chối kết quả rà soát không hợp lệ: %v", err)
		}
	}
	if raw, err := tool.Execute(context.Background(), checkArgs); err != nil || !strings.Contains(string(raw), `"resolved":false`) {
		t.Fatalf("phải giữ đúng các vấn đề chưa giải quyết: raw=%s err=%v", raw, err)
	} else if strings.Contains(string(raw), `"basis"`) {
		t.Fatalf("ảnh chụp phiên bản không được lọt vào kết quả công cụ của mô hình: %s", raw)
	}
	review, err := s.World.LoadReview(4)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(review.Basis, originalBasis) {
		t.Fatalf("rà soát không được ghi đè phiên bản đánh giá gốc: got=%+v want=%+v", review.Basis, originalBasis)
	}
	var checkedBasis []domain.ChapterVersion
	for _, chapter := range []int{3, 4} {
		record, err := s.ChapterRecords.Load(chapter)
		if err != nil {
			t.Fatal(err)
		}
		checkedBasis = append(checkedBasis, domain.ChapterVersion{Chapter: chapter, Revision: record.Revision, ContentSHA256: record.ContentSHA256})
	}
	if !reflect.DeepEqual(review.Recheck.Result.Basis, checkedBasis) || reflect.DeepEqual(checkedBasis, originalBasis) {
		t.Fatalf("rà soát phải ghi phiên bản sau khi sửa: got=%+v original=%+v want=%+v", review.Recheck.Result.Basis, originalBasis, checkedBasis)
	}
	if _, err := tool.Execute(context.Background(), checkArgs); err != nil {
		t.Fatalf("cùng kết quả rà soát phải lũy đẳng: %v", err)
	}
	if _, err := tool.Execute(context.Background(), []byte(`{"chapter":4,"scope":"arc","summary":"đổi lời là đã giải quyết","unresolved_issues":[]}`)); !errors.Is(err, errs.ErrToolConflict) {
		t.Fatalf("không được ghi đè kết luận rà soát: %v", err)
	}
	if err := s.World.QueueReviewRecheck(3); err != nil {
		t.Fatal(err)
	}
	s = store.NewStore(s.Dir())
	state, err = flow.LoadState(s)
	if err != nil || state.ReviewRecheck != nil || len(state.Progress.PendingRewrites) != 0 {
		t.Fatalf("mục chưa giải quyết không được tự sinh rà soát hay viết lại: state=%+v err=%v", state, err)
	}
	var count int
	for _, cp := range s.Checkpoints.All() {
		if cp.Step == "review_check" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("viết lại cả lô chỉ được sinh một lần rà soát: %d", count)
	}
	found := false
	for _, f := range diag.Analyze(s).Findings {
		found = found || f.Rule == "UnresolvedReviewRecheck"
	}
	if !found {
		t.Fatal("mục chưa giải quyết phải thấy được trong chẩn đoán")
	}
	planning, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var next struct {
		Planning struct {
			Review struct {
				Recheck *domain.ReviewRecheck `json:"recheck"`
			} `json:"previous_review"`
		} `json:"planning_memory"`
	}
	if err := json.Unmarshal(planning, &next); err != nil {
		t.Fatal(err)
	}
	if r := next.Planning.Review.Recheck; r == nil || r.Result == nil || len(r.Result.UnresolvedIssues) != 1 {
		t.Fatalf("khi mở rộng cung tự nhiên phải nhận được vấn đề chưa giải quyết của vòng trước: %s", planning)
	} else if r.Result.Basis != nil {
		t.Fatalf("ảnh chụp phiên bản không được chiếm ngữ cảnh mô hình của quy hoạch sau: %s", planning)
	}
	if err := os.Remove(filepath.Join(s.Dir(), store.ChapterRecordPath(3))); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), checkArgs); err != nil {
		t.Fatalf("phát lại rà soát đã lưu không được đọc lại hay ghi đè phiên bản: %v", err)
	}
	review, err = s.World.LoadReview(4)
	if err != nil || !reflect.DeepEqual(review.Recheck.Result.Basis, checkedBasis) {
		t.Fatalf("phát lại rà soát phải giữ ảnh chụp gốc: review=%+v err=%v", review, err)
	}
}

func TestLegacyReviewCheckReplayKeepsMissingBasis(t *testing.T) {
	s, _ := reviewCheckFixture(t, []int{3})
	review, err := s.World.LoadReview(4)
	if err != nil {
		t.Fatal(err)
	}
	review.Basis = nil
	review.Recheck = &domain.ReviewRecheck{
		Chapters: []int{3},
		Result:   &domain.ReviewRecheckResult{Summary: "vấn đề gốc đã giải quyết", UnresolvedIssues: []domain.UnresolvedReviewIssue{}},
	}
	if err := s.World.SaveReview(*review); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Dir(), store.ChapterRecordPath(3))); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"chapter":4,"scope":"arc","summary":"vấn đề gốc đã giải quyết","unresolved_issues":[]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(t.Context(), args); err != nil {
		t.Fatalf("phát lại rà soát cũ không được đòi bịa thêm phiên bản: %v", err)
	}
	review, err = s.World.LoadReview(4)
	if err != nil || review.Basis != nil || review.Recheck.Result.Basis != nil {
		t.Fatalf("đánh giá và rà soát cũ vẫn phải giữ phiên bản không rõ: review=%+v err=%v", review, err)
	}
}

func TestReviewCheckDoesNotSaveResultWithoutBasis(t *testing.T) {
	s, _ := reviewCheckFixture(t, []int{3})
	commitReviewChange(t, s, 3, "Tiêu đề 3", "Nhân vật chính tìm được nhân chứng, phải trả giá.")
	if err := os.Remove(filepath.Join(s.Dir(), store.ChapterRecordPath(3))); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"chapter":4,"scope":"arc","summary":"vấn đề gốc đã giải quyết","unresolved_issues":[]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(t.Context(), args); !errors.Is(err, errs.ErrStoreRead) {
		t.Fatalf("thiếu phiên bản đã tiếp nhận phải báo lỗi rõ: %v", err)
	}
	review, err := s.World.LoadReview(4)
	if err != nil || review.Recheck == nil || review.Recheck.Result != nil {
		t.Fatalf("thu thập phiên bản thất bại không được giả là rà soát xong: review=%+v err=%v", review, err)
	}
}

func TestFurtherRewriteDoesNotRestartCompletedReviewCheck(t *testing.T) {
	s, originalArgs := reviewCheckFixture(t, []int{3})
	commitReviewChange(t, s, 3, "Tiêu đề 3", "Nhân vật chính tìm được nhân chứng, phải trả giá.")
	args := []byte(`{"chapter":4,"scope":"arc","summary":"vấn đề gốc đã giải quyết","unresolved_issues":[]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	before, err := s.World.LoadReview(4)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.UnverifiedChapters()) != 0 {
		t.Fatalf("phiên bản hiện tại đã rà soát xong vấn đề gốc: %+v", before)
	}
	if err := s.Progress.SetPendingRewrites([]int{3}, "sửa tay lần nữa"); err != nil {
		t.Fatal(err)
	}
	commitReviewChange(t, s, 3, "Tiêu đề 3", "Nhân vật chính đi lối khác, để lại bằng chứng.")
	after, err := s.World.LoadReview(4)
	if err != nil || !reflect.DeepEqual(after.Recheck.Result, before.Recheck.Result) || !slices.Equal(after.UnverifiedChapters(), []int{3}) {
		t.Fatalf("sửa lần nữa phải đánh dấu chưa nghiệm thu, không được mạo dùng rà soát cũ: %+v %v", after, err)
	}
	state, err := flow.LoadState(s)
	if err != nil || state.ReviewRecheck != nil || len(state.Progress.PendingRewrites) != 0 {
		t.Fatalf("không được vì sửa lần nữa mà tự mở vòng rà soát hay viết lại thứ hai: %+v %v", state, err)
	}
	if _, err := NewSaveReviewTool(s).Execute(t.Context(), originalArgs); err != nil {
		t.Fatalf("phiên bản viết lại do hệ thống cập nhật không đổi danh tính lũy đẳng của đánh giá gốc: %v", err)
	}
}

func TestReviewCheckSupportsGlobalReview(t *testing.T) {
	s := completedBook(t, 5)
	for ch := 1; ch <= 5; ch++ {
		body := fmt.Sprintf("Nhân vật chính chờ ở chỗ thứ %d.", ch)
		if err := s.Drafts.SaveFinalChapter(ch, body); err != nil {
			t.Fatal(err)
		}
		saveTestChapterRecord(t, s, ch, body)
	}
	if err := ReopenBook(s, []int{3}, "bổ sung động cơ"); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"chapter":5,"scope":"global","verdict":"rewrite","summary":"chương ba thiếu động cơ","dimensions":[{"dimension":"character","score":60,"comment":"hành động thiếu động cơ"}],"issues":[{"type":"character","severity":"error","description":"thiếu động cơ","evidence":"chờ đợi","chapters":[3],"requires_change":true}]}`)
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	commitReviewChange(t, s, 3, "Chương 3", "Nhân vật chính lên đường tìm người thân mất tích.")
	checkArgs := []byte(`{"chapter":5,"scope":"global","summary":"đã bổ sung động cơ","unresolved_issues":[]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(context.Background(), checkArgs); err != nil {
		t.Fatal(err)
	}
	r, err := s.World.LoadGlobalReview(5)
	if err != nil || r.Recheck == nil || r.Recheck.Result == nil {
		t.Fatalf("rà soát của đánh giá toàn cục phải lưu trong hiện vật toàn cục gốc: r=%+v err=%v", r, err)
	}
	if other, err := s.World.LoadReview(5); err != nil || other != nil {
		t.Fatalf("không được ghi thành hiện vật đánh giá chương: r=%+v err=%v", other, err)
	}
}

func TestReviewCheckSkipsTitleOnlyChanges(t *testing.T) {
	s, _ := reviewCheckFixture(t, []int{3})
	commitReviewChange(t, s, 3, "Tiêu đề mới", "Nhân vật chính chờ ở chỗ thứ 3, không hành động.\r\n\r\n")
	check, err := s.World.LoadPendingReviewRecheck()
	if err != nil || check != nil {
		t.Fatalf("chỉ đổi tiêu đề không được thêm rà soát bằng mô hình: check=%+v err=%v", check, err)
	}
}

func TestReviewCheckBlocksFinaleCompletionUntilResult(t *testing.T) {
	s, _ := reviewCheckFixture(t, []int{3, 4})
	volumes, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		t.Fatal(err)
	}
	volumes[0].Final = true
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	// Giả lập viết lại khi đã có tóm tắt cuối tập: đủ ba hiện vật tổng hợp cũng không được vượt qua lần rà soát này.
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 1, Arc: 2, Title: "Cung cuối", Summary: "Đã khép"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveVolumeSummary(domain.VolumeSummary{Volume: 1, Title: "Tập thu quan", Summary: "Đã hoàn kết"}); err != nil {
		t.Fatal(err)
	}
	commitReviewChange(t, s, 3, "Tiêu đề 3", "Nhân vật chính cuối cùng cũng rời ngưỡng cửa.")
	commitReviewChange(t, s, 4, "Tiêu đề 4", "Nhân vật chính trả giá và đưa ra lựa chọn cuối cùng.")
	if complete, err := ReconcileLayeredCompletion(s); err != nil || complete {
		t.Fatalf("trước khi rà soát không được hoàn kết: complete=%v err=%v", complete, err)
	}
	args := []byte(`{"chapter":4,"scope":"arc","summary":"vấn đề gốc đã giải quyết","unresolved_issues":[]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Progress.Load(); err != nil || p.Phase == domain.PhaseComplete {
		t.Fatalf("sau rà soát vẫn phải đợi dựng lại tóm tắt đã vô hiệu: p=%+v err=%v", p, err)
	}
	saveRebuiltArc(t, s, 1, 2)
	if !saveRebuiltVolume(t, s, 1) {
		t.Fatal("rà soát và dựng lại tổng hợp xong phải hoàn kết")
	}
	p, err := s.Progress.Load()
	if err != nil || p.Phase != domain.PhaseComplete {
		t.Fatalf("rà soát và dựng lại tổng hợp xong phải hoàn kết: p=%+v err=%v", p, err)
	}
}
