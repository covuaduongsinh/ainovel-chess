package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/chapterfacts"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/revision"
	"github.com/voocel/ainovel-cli/internal/rules"
	"github.com/voocel/ainovel-cli/internal/store"
)

// CommitChapterTool nộp chương: tải nội dung → lưu bản cuối → tạo tóm tắt → cập nhật trạng thái → cập nhật tiến độ.
type CommitChapterTool struct {
	store      *store.Store
	styleStats *StyleStatsIndex
}

// NewCommitChapterTool tạo công cụ commit. styleStats phải dùng chung với novel_context,
// bảo đảm sau chương mới, viết lại và khôi phục đều làm mới cùng một chỉ mục thống kê.
func NewCommitChapterTool(store *store.Store, styleStats *StyleStatsIndex) *CommitChapterTool {
	if styleStats == nil {
		panic("tools: NewCommitChapterTool requires StyleStatsIndex")
	}
	return &CommitChapterTool{store: store, styleStats: styleStats}
}

func (t *CommitChapterTool) chapterStyleDelta(chapter int) (domain.StyleDelta, error) {
	record, err := t.store.ChapterRecords.Load(chapter)
	if err != nil || record == nil {
		return domain.StyleDelta{}, err
	}
	return record.StyleDelta, nil
}

// commitOutput nhúng trường mở rộng trên domain.CommitResult, giữ domain package không phụ thuộc rules.
// Vì trường nhúng được JSON marshaler thăng cấp (promoted), kết quả tuần tự hóa tương đương cấu trúc phẳng.
type commitOutput struct {
	domain.CommitResult
	RuleViolations []rules.Violation `json:"rule_violations,omitempty"`
}

// commitArgs là tải cấu trúc đã chuẩn hóa của Saga commit. Lần chạy đầu ghi nó cùng ảnh chụp chính văn vào
// PendingCommit; khôi phục sau sự cố luôn phát lại đúng ý định đã đóng băng này, bỏ qua tham số và bản nháp do Worker mới tạo.
type commitArgs struct {
	Chapter int `json:"chapter"`
	domain.ChapterFacts
}

func (t *CommitChapterTool) Name() string { return "commit_chapter" }
func (t *CommitChapterTool) Description() string {
	return "Nộp bản cuối chương. Tải nội dung bản nháp lưu thành bản cuối, cập nhật dòng thời gian, phục bút, quan hệ, trạng thái nhân vật và tiến độ." +
		"Trả về sự kiện có cấu trúc: next_chapter / review_required / arc_end / volume_end / needs_expansion / book_complete / flow v.v."
}
func (t *CommitChapterTool) Label() string { return "Nộp chương" }

// Công cụ ghi (Saga liên miền có thể khôi phục: tải đầy đủ→bản cuối/trạng thái→tiến độ→checkpoint), cấm chạy đồng thời.
func (t *CommitChapterTool) ReadOnly(_ json.RawMessage) bool        { return false }
func (t *CommitChapterTool) ConcurrencySafe(_ json.RawMessage) bool { return false }
func (t *CommitChapterTool) StrictSchema() bool                     { return true }

func (t *CommitChapterTool) Schema() map[string]any {
	props := []schema.Prop{schema.Property("chapter", schema.Int("số chương")).Required()}
	props = append(props, chapterfacts.Properties(true)...)
	return schema.Object(props...)
}

func (t *CommitChapterTool) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	var requested commitArgs
	if err := json.Unmarshal(args, &requested); err != nil {
		return nil, fmt.Errorf("invalid args: %w: %w", errs.ErrToolArgs, err)
	}
	if requested.Chapter <= 0 {
		return nil, fmt.Errorf("chapter must be > 0: %w", errs.ErrToolArgs)
	}
	existingPending, err := t.store.Signals.LoadPendingCommit()
	if err != nil {
		return nil, fmt.Errorf("load pending commit: %w: %w", errs.ErrStoreRead, err)
	}
	if existingPending != nil && existingPending.Chapter != requested.Chapter {
		return nil, fmt.Errorf("tồn tại nộp chương chưa được khôi phục: chương %d (giai đoạn %s), vui lòng khôi phục hoặc nộp lại chương đó trước: %w", existingPending.Chapter, existingPending.Stage, errs.ErrToolConflict)
	}
	if existingPending != nil {
		switch existingPending.Stage {
		case domain.CommitStageStarted, domain.CommitStageStateApplied, domain.CommitStageProgressMarked, domain.CommitStageSignalSaved:
		default:
			return nil, fmt.Errorf("giai đoạn pending commit không hợp lệ: %q: %w", existingPending.Stage, errs.ErrToolConflict)
		}
	}

	a := requested
	if existingPending != nil && existingPending.Stage != domain.CommitStageProgressMarked && existingPending.Stage != domain.CommitStageSignalSaved {
		if len(existingPending.Payload) == 0 {
			return nil, fmt.Errorf("chương %d có commit dang dở từ phiên bản cũ nhưng thiếu payload để phát lại; từ chối ghi đè bằng tham số mới sinh, hãy khôi phục từ checkpoint gần nhất hoặc kiểm tra thủ công meta/pending_commit.json: %w",
				existingPending.Chapter, errs.ErrToolConflict)
		}
		if err := json.Unmarshal(existingPending.Payload, &a); err != nil {
			return nil, fmt.Errorf("decode pending commit payload: %w: %w", errs.ErrStoreRead, err)
		}
		if a.Chapter != existingPending.Chapter {
			return nil, fmt.Errorf("payload pending commit không khớp chương: bản ghi=%d payload=%d: %w", existingPending.Chapter, a.Chapter, errs.ErrToolConflict)
		}
	}

	progress, err := t.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, err)
	}
	if progress == nil {
		return nil, fmt.Errorf("progress chưa khởi tạo: %w", errs.ErrToolPrecondition)
	}
	completed := slices.Contains(progress.CompletedChapters, a.Chapter)
	if existingPending != nil && (existingPending.Stage == domain.CommitStageProgressMarked || existingPending.Stage == domain.CommitStageSignalSaved) {
		if !completed {
			return nil, fmt.Errorf("pending commit đã tới %s nhưng progress chưa đánh dấu chương %d hoàn thành: %w", existingPending.Stage, a.Chapter, errs.ErrToolConflict)
		}
		return t.finishPendingCommit(*existingPending, progress)
	}
	if existingPending == nil || existingPending.Stage == domain.CommitStageStarted {
		if err := t.validateCommitArgs(a); err != nil {
			// Phiên bản cũ có thể đã để lại commit đóng băng trước khi phát hiện sự kiện viết lại không hợp lệ. Giữ tiếp
			// tải bất biến này chỉ khiến mỗi lần thử lại lặp đúng một lỗi, nên gỡ đóng băng một cách tường minh
			// để Writer sửa tham số rồi commit lại; chính văn và bản ghi chương không bị đụng tới ở đây.
			if existingPending != nil && existingPending.Rewrite &&
				(errors.Is(err, errs.ErrToolArgs) || errors.Is(err, errs.ErrToolPrecondition)) {
				if clearErr := t.store.Signals.ClearPendingCommit(); clearErr != nil {
					return nil, fmt.Errorf("kiểm tra commit viết lại thất bại (%v), và dọn commit đóng băng cũng thất bại: %w: %w", err, errs.ErrStoreWrite, clearErr)
				}
				return nil, fmt.Errorf("commit viết lại tồn đọng từ phiên bản cũ không qua được kiểm tra, đã gỡ đóng băng; hãy sửa rồi commit lại: %w", err)
			}
			return nil, err
		}
	}

	if existingPending != nil && existingPending.Rewrite {
		if !completed {
			return nil, fmt.Errorf("commit viết lại yêu cầu chương %d đã có bản cuối: %w", a.Chapter, errs.ErrToolConflict)
		}
		return t.executeRewriteCommit(a, progress, *existingPending, true)
	}
	if existingPending == nil && completed {
		if slices.Contains(progress.PendingRewrites, a.Chapter) {
			content, err := t.validateRewriteDraft(a.Chapter, a.Title, progress)
			if err != nil {
				return nil, err
			}
			payload, err := json.Marshal(a)
			if err != nil {
				return nil, fmt.Errorf("marshal rewrite payload: %w", err)
			}
			now := time.Now().Format(time.RFC3339)
			mode := "rewrite"
			if progress.Flow == domain.FlowPolishing {
				mode = "polish"
			}
			pending := domain.PendingCommit{Chapter: a.Chapter, Stage: domain.CommitStageStarted,
				Rewrite: true, RewriteMode: mode, Payload: payload, DraftContent: content,
				Summary: a.Summary, HookType: a.HookType,
				DominantStrand: a.DominantStrand, StartedAt: now, UpdatedAt: now}
			if err := t.store.Signals.SavePendingCommit(pending); err != nil {
				return nil, fmt.Errorf("save rewrite pending commit: %w: %w", errs.ErrStoreWrite, err)
			}
			return t.executeRewriteCommit(a, progress, pending, false)
		}
		return t.buildSkipResult(a.Chapter, progress)
	}

	// Commit mới phải qua kiểm tra giai đoạn hiện tại/hàng đợi viết lại; PendingCommit thường đã có là giao thức khôi phục,
	// được phép vượt qua khoảng gián đoạn "Progress đã ghi đĩa trước/Phase đã hoàn thành" để kết thúc tiếp.
	if existingPending == nil {
		if err := t.store.Progress.ValidateChapterWork(a.Chapter); err != nil {
			// xung đột hàng đợi giữ nguyên (đã mang phân loại ErrToolConflict); lỗi IO khác quy về Precondition.
			if errors.Is(err, errs.ErrToolConflict) {
				return nil, err
			}
			return nil, fmt.Errorf("chương hiện tại không được phép nộp: %w: %w", errs.ErrToolPrecondition, err)
		}
		if progress.Flow != domain.FlowRewriting && progress.Flow != domain.FlowPolishing {
			expected := progress.NextChapter()
			if a.Chapter != expected {
				return nil, fmt.Errorf("viết tiếp bình thường chỉ được commit chương kế tiếp %d, nhận được chương %d: %w", expected, a.Chapter, errs.ErrToolConflict)
			}
		}
	}

	// chặn vượt biên chế độ phân tầng: phải đứng trước mọi thao tác ghi, nếu không commit vượt biên sẽ làm hỏng
	// file chương, tóm tắt và Progress. boundary tái sử dụng cho bước 6b bên dưới để tính tín hiệu cung/tập.
	var boundary *store.ArcBoundary
	if progress.Layered {
		b, bErr := t.store.Outline.CheckArcBoundary(a.Chapter)
		if bErr != nil {
			return nil, fmt.Errorf("phát hiện biên cung thất bại chapter=%d: %w: %w", a.Chapter, errs.ErrStoreRead, bErr)
		}
		if b == nil {
			return nil, fmt.Errorf(
				"chương %d không nằm trong phạm vi dàn ý phân tầng: trước khi viết phải dùng expand_next_arc để mở rộng cung hoặc append_volume để thêm tập; nếu toàn bộ sách đã kết thúc hãy gọi save_foundation type=complete_book: %w",
				a.Chapter, errs.ErrToolPrecondition)
		}
		boundary = b
	}

	// 1. Đóng băng chính văn chương. Lần commit đầu đọc từ bản nháp và ghi đĩa cùng PendingCommit; khi khôi phục chỉ
	// dùng ảnh chụp này, tránh Worker mới ghi đè draft trước khi thử lại tạo thành "sự kiện cũ + chính văn mới".
	var content string
	if existingPending != nil {
		content = existingPending.DraftContent
		if content == "" {
			return nil, fmt.Errorf("commit dang dở của chương %d thiếu draft_content, không chứng minh được chính văn khôi phục khớp với commit gốc: %w",
				a.Chapter, errs.ErrToolConflict)
		}
	} else {
		var loadErr error
		content, _, loadErr = t.store.Drafts.LoadChapterContent(a.Chapter)
		if loadErr != nil {
			return nil, fmt.Errorf("load chapter content: %w: %w", errs.ErrStoreRead, loadErr)
		}
		if content != "" {
			content = domain.ChapterText(a.Chapter, a.Title, content)
		}
	}
	if content == "" {
		return nil, fmt.Errorf("no content found for chapter %d: %w", a.Chapter, errs.ErrToolPrecondition)
	}
	wordCount := domain.WordCount(content)

	var pending domain.PendingCommit
	if existingPending != nil {
		pending = *existingPending
	} else {
		payload, err := json.Marshal(a)
		if err != nil {
			return nil, fmt.Errorf("marshal commit payload: %w", err)
		}
		now := time.Now().Format(time.RFC3339)
		pending = domain.PendingCommit{
			Chapter: a.Chapter, Stage: domain.CommitStageStarted, Payload: payload, DraftContent: content,
			Summary: a.Summary, HookType: a.HookType, DominantStrand: a.DominantStrand,
			StartedAt: now, UpdatedAt: now,
		}
		if err := t.store.Signals.SavePendingCommit(pending); err != nil {
			return nil, fmt.Errorf("save pending commit: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// StageStarted có thể nghĩa là chưa ghi hiện vật nào, cũng có thể sập giữa chừng khi áp gia số trạng thái; mọi thao tác trong tải đầy đủ
	// đều phải lũy đẳng nên phát lại thống nhất. StageStateApplied thì vào thẳng Progress.
	if pending.Stage == domain.CommitStageStarted {
		// 2. lưu bản cuối
		if err := t.store.Drafts.SaveFinalChapter(a.Chapter, content); err != nil {
			return nil, fmt.Errorf("save final chapter: %w: %w", errs.ErrStoreWrite, err)
		}
		style, err := t.chapterStyleDelta(a.Chapter)
		if err != nil {
			return nil, fmt.Errorf("load chapter style: %w: %w", errs.ErrStoreRead, err)
		}
		if _, err := t.store.ChapterRecords.Accept(a.Chapter, domain.ChapterOriginGenerated, content, a.ChapterFacts, style); err != nil {
			return nil, fmt.Errorf("save chapter record: %w: %w", errs.ErrStoreWrite, err)
		}

		// 3. lưu tóm tắt
		summary := domain.ChapterSummary{
			Chapter: a.Chapter, Title: a.Title, Summary: a.Summary, Characters: a.Characters, KeyEvents: a.KeyEvents,
		}
		if err := t.store.Summaries.SaveSummary(summary); err != nil {
			return nil, fmt.Errorf("save summary: %w: %w", errs.ErrStoreWrite, err)
		}

		// 4. cập nhật gia số trạng thái
		if len(a.TimelineEvents) > 0 {
			for i := range a.TimelineEvents {
				a.TimelineEvents[i].Chapter = a.Chapter
			}
			if err := t.store.World.AppendTimelineEvents(a.TimelineEvents); err != nil {
				return nil, fmt.Errorf("append timeline: %w: %w", errs.ErrStoreWrite, err)
			}
		}
		if len(a.ForeshadowUpdates) > 0 {
			if err := t.store.World.UpdateForeshadow(a.Chapter, a.ForeshadowUpdates); err != nil {
				return nil, fmt.Errorf("update foreshadow: %w: %w", errs.ErrStoreWrite, err)
			}
		}
		if len(a.RelationshipChanges) > 0 {
			for i := range a.RelationshipChanges {
				a.RelationshipChanges[i].Chapter = a.Chapter
			}
			if err := t.store.World.UpdateRelationships(a.RelationshipChanges); err != nil {
				return nil, fmt.Errorf("update relationships: %w: %w", errs.ErrStoreWrite, err)
			}
		}
		if len(a.StateChanges) > 0 {
			for i := range a.StateChanges {
				a.StateChanges[i].Chapter = a.Chapter
			}
			if err := t.store.World.AppendStateChanges(a.StateChanges); err != nil {
				return nil, fmt.Errorf("append state changes: %w: %w", errs.ErrStoreWrite, err)
			}
		}

		pending.Stage = domain.CommitStageStateApplied
		pending.UpdatedAt = time.Now().Format(time.RFC3339)
		if err := t.store.Signals.SavePendingCommit(pending); err != nil {
			return nil, fmt.Errorf("update pending commit stage: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// 5. cập nhật tiến độ
	if !completed {
		if err := t.store.Progress.MarkChapterComplete(a.Chapter, wordCount, a.HookType, a.DominantStrand); err != nil {
			return nil, fmt.Errorf("mark chapter complete: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// 6. xác định có cần thẩm định không
	progress, err = t.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, err)
	}
	completedCount := 0
	if progress != nil {
		completedCount = len(progress.CompletedChapters)
	}

	// 6b. tín hiệu cung/tập chế độ trường thiên: boundary đã kiểm tra trước ở đầu vào, khi Layered đảm bảo khác nil
	var arcEnd, volumeEnd, needsExpansion, needsNewVolume bool
	var vol, arc, nextVol, nextArc int
	if progress != nil && progress.Layered && boundary != nil {
		arcEnd = boundary.IsArcEnd
		volumeEnd = boundary.IsVolumeEnd
		vol = boundary.Volume
		arc = boundary.Arc
		needsExpansion = boundary.NeedsExpansion
		needsNewVolume = boundary.NeedsNewVolume
		nextVol = boundary.NextVolume
		nextArc = boundary.NextArc
		if err := t.store.Progress.UpdateVolumeArc(vol, arc); err != nil {
			return nil, fmt.Errorf("update volume/arc: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	var reviewRequired bool
	var reviewReason string
	if progress != nil && progress.Layered {
		reviewRequired, reviewReason = domain.ShouldArcReview(arcEnd, volumeEnd, vol, arc)
	} else {
		reviewRequired, reviewReason = domain.ShouldReview(completedCount)
	}

	// 7. xây dựng tín hiệu có cấu trúc
	result := domain.CommitResult{
		Chapter:        a.Chapter,
		Committed:      true,
		WordCount:      wordCount,
		NextChapter:    a.Chapter + 1,
		ReviewRequired: reviewRequired,
		ReviewReason:   reviewReason,
		HookType:       a.HookType,
		DominantStrand: a.DominantStrand,
		Feedback:       a.Feedback,
		// (feedback đồng thời được lưu vào bể phản hồi, xem persistFeedback bên dưới; giá trị trả về chỉ là bản soi,
		// architect tiêu thụ sự kiện trong store qua novel_context)
		ArcEnd:         arcEnd,
		VolumeEnd:      volumeEnd,
		Volume:         vol,
		Arc:            arc,
		NeedsExpansion: needsExpansion,
		NeedsNewVolume: needsNewVolume,
		NextVolume:     nextVol,
		NextArc:        nextArc,
	}

	// 8. xác định trạng thái hoàn thành: không phân tầng viết xong chương cuối / phân tầng chương cuối tập cuối → MarkComplete
	bookComplete, err := t.applyCompletion(&result, progress)
	if err != nil {
		return nil, err
	}
	if bookComplete {
		result.BookComplete = true
	}
	latestProgress, err := t.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("load progress after completion: %w: %w", errs.ErrStoreRead, err)
	}
	if latestProgress != nil {
		result.Flow = string(latestProgress.Flow)
	}

	// 8.5 Bể phản hồi là sự kiện bền vững cho quy hoạch tiếp theo, Architect tiêu thụ ở lần thao tác cấu trúc kế tiếp.
	if a.Feedback != nil && (strings.TrimSpace(a.Feedback.Deviation) != "" || strings.TrimSpace(a.Feedback.Suggestion) != "") {
		if err := t.store.Outline.AppendOutlineFeedback(store.ChapterFeedback{
			Chapter: a.Chapter, Deviation: a.Feedback.Deviation, Suggestion: a.Feedback.Suggestion,
		}); err != nil {
			return nil, fmt.Errorf("persist outline feedback: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// Quy tắc cơ học là một phần đầu ra, phải cố định trước ProgressMarked để khi khôi phục trả lại đúng đầu ra đó.
	violations := t.checkRules(content)
	output, err := json.Marshal(commitOutput{CommitResult: result, RuleViolations: violations})
	if err != nil {
		return nil, fmt.Errorf("marshal commit output: %w", err)
	}

	pending.Stage = domain.CommitStageProgressMarked
	pending.Result = &result
	pending.Output = output
	pending.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := t.store.Signals.SavePendingCommit(pending); err != nil {
		return nil, fmt.Errorf("update pending commit result: %w: %w", errs.ErrStoreWrite, err)
	}

	// 9. bổ sung checkpoint. Phải đứng trước xóa pending_commit, đảm bảo
	// pending_commit hiển thị sau khởi động lại luôn có thể chạy lại để bù checkpoint còn thiếu.
	if err := t.appendCommitCheckpoint(a.Chapter); err != nil {
		return nil, fmt.Errorf("checkpoint commit: %w: %w", errs.ErrStoreWrite, err)
	}
	pending.Stage = domain.CommitStageSignalSaved
	pending.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := t.store.Signals.SavePendingCommit(pending); err != nil {
		return nil, fmt.Errorf("update pending commit checkpoint stage: %w: %w", errs.ErrStoreWrite, err)
	}

	// 10. xóa trạng thái trung gian tiến độ
	if err := t.store.Progress.ClearInProgress(); err != nil {
		return nil, fmt.Errorf("clear in-progress: %w: %w", errs.ErrStoreWrite, err)
	}
	if err := t.store.Signals.ClearPendingCommit(); err != nil {
		return nil, fmt.Errorf("clear pending commit: %w: %w", errs.ErrStoreWrite, err)
	}

	t.refreshStyleStats(a.Chapter, content)
	return output, nil
}

// finishPendingCommit kết thúc khoảng gián đoạn ProgressMarked/SignalSaved. Checkpoint được thêm lũy đẳng theo
// digest; chỉ khi checkpoint và dọn trạng thái trung gian đều thành công mới xóa bản ghi khôi phục.
func (t *CommitChapterTool) finishPendingCommit(pending domain.PendingCommit, progress *domain.Progress) (json.RawMessage, error) {
	if pending.Stage == domain.CommitStageProgressMarked {
		if err := t.appendCommitCheckpoint(pending.Chapter); err != nil {
			return nil, fmt.Errorf("checkpoint commit: %w: %w", errs.ErrStoreWrite, err)
		}
		pending.Stage = domain.CommitStageSignalSaved
		pending.UpdatedAt = time.Now().Format(time.RFC3339)
		if err := t.store.Signals.SavePendingCommit(pending); err != nil {
			return nil, fmt.Errorf("update pending commit checkpoint stage: %w: %w", errs.ErrStoreWrite, err)
		}
	}
	if err := t.store.Progress.ClearInProgress(); err != nil {
		return nil, fmt.Errorf("clear in-progress: %w: %w", errs.ErrStoreWrite, err)
	}
	if err := t.store.Signals.ClearPendingCommit(); err != nil {
		return nil, fmt.Errorf("clear pending commit: %w: %w", errs.ErrStoreWrite, err)
	}
	t.refreshStyleStats(pending.Chapter, pending.DraftContent)
	if len(pending.Output) > 0 {
		return append(json.RawMessage(nil), pending.Output...), nil
	}
	if pending.Result != nil {
		return json.Marshal(pending.Result)
	}
	return t.buildSkipResult(pending.Chapter, progress)
}

func (t *CommitChapterTool) validateRewriteDraft(chapter int, title string, progress *domain.Progress) (string, error) {
	content, _, err := t.store.Drafts.LoadChapterContent(chapter)
	if err != nil {
		return "", fmt.Errorf("rewrite: load chapter content: %w: %w", errs.ErrStoreRead, err)
	}
	if content == "" {
		return "", fmt.Errorf("no content found for chapter %d: %w", chapter, errs.ErrToolPrecondition)
	}
	content = domain.ChapterText(chapter, title, content)
	changed, err := t.rewriteChanged(chapter, content, title)
	if err != nil {
		return "", err
	}
	if changed {
		return content, nil
	}
	mode := "viết lại"
	if progress != nil && progress.Flow == domain.FlowPolishing {
		mode = "trau chuốt"
	}
	return "", fmt.Errorf("chính văn và tiêu đề chương %d đều không thay đổi, không phát hiện chỉnh sửa %s: %w",
		chapter, mode, errs.ErrToolPrecondition)
}

func (t *CommitChapterTool) rewriteChanged(chapter int, content, title string) (bool, error) {
	existingFinal, err := t.store.Drafts.LoadChapterText(chapter)
	if err != nil {
		return false, fmt.Errorf("rewrite: load final chapter: %w: %w", errs.ErrStoreRead, err)
	}
	// Chỉ so chính văn: cách viết dòng tiêu đề của bản cuối cũ không đồng nhất, chuẩn hóa định dạng không tính là sửa.
	if domain.ChapterBody(existingFinal, title) != domain.ChapterBody(content, title) {
		return true, nil
	}
	summary, err := t.store.Summaries.LoadSummary(chapter)
	if err != nil {
		return false, fmt.Errorf("rewrite: load chapter summary: %w: %w", errs.ErrStoreRead, err)
	}
	return summary == nil || strings.TrimSpace(summary.Title) != strings.TrimSpace(title), nil
}

func (t *CommitChapterTool) appendCommitCheckpoint(chapter int) error {
	_, err := t.store.Checkpoints.AppendArtifacts(
		domain.ChapterScope(chapter), "commit",
		fmt.Sprintf("chapters/%02d.md", chapter),
		fmt.Sprintf("summaries/%02d.json", chapter),
		store.ChapterRecordPath(chapter),
	)
	return err
}

// checkRules kiểm tra máy móc nội dung chương: Lint đường cơ sở sản phẩm tích hợp sẵn (cơ chế còn lại, luôn thực thi)
// + Check quy tắc người dùng (đọc structured từ ảnh chụp sách; khi thiếu ảnh chụp quay lại mặc định tích hợp, đảm bảo đường cơ sở máy móc luôn có).
func (t *CommitChapterTool) checkRules(text string) []rules.Violation {
	violations := rules.Lint(text)
	structured := rules.SystemDefaults().Structured
	if snap, err := t.store.UserRules.Load(); err == nil && snap != nil {
		structured = snap.Structured
	}
	return append(violations, rules.Check(text, structured)...)
}

// executeRewriteCommit ghi đè bản cuối, bản ghi tiếp nhận và tóm tắt chương theo tải đã đóng băng, dựng lại phép chiếu cấp chương và rút hàng đợi.
// Khi chính văn đổi thì đăng ký rà soát và vô hiệu tổng hợp trước rồi mới ghi đè bản cuối, dùng tiếp giao thức khôi phục sự cố của PendingCommit.
func (t *CommitChapterTool) executeRewriteCommit(a commitArgs, progress *domain.Progress, pending domain.PendingCommit, recovering bool) (json.RawMessage, error) {
	chapter := a.Chapter
	// 1. Chỉ dùng chính văn viết lại đã đóng băng ở lần commit đầu; khôi phục sự cố không được lấy draft bị ghi đè về sau.
	content := pending.DraftContent
	if content == "" {
		return nil, fmt.Errorf("commit viết lại chương %d thiếu draft_content, không thể khôi phục an toàn: %w", chapter, errs.ErrToolConflict)
	}
	wordCount := domain.WordCount(content)

	// 2. Ít nhất chính văn hoặc tiêu đề phải thay đổi; chỉ trau chuốt tiêu đề thì không cần bịa thay đổi chính văn.
	if !recovering {
		changed, err := t.rewriteChanged(chapter, content, a.Title)
		if err != nil {
			return nil, err
		}
		if !changed {
			mode := "viết lại"
			if progress != nil && progress.Flow == domain.FlowPolishing {
				mode = "trau chuốt"
			}
			return nil, fmt.Errorf("chính văn và tiêu đề chương %d đều không thay đổi, không phát hiện chỉnh sửa %s: %w",
				chapter, mode, errs.ErrToolPrecondition)
		}
	}

	if pending.Stage == domain.CommitStageStarted {
		// 3. Dựng tập bản ghi ứng viên đầy đủ và phát lại để kiểm tra trước. Bản cài đặt cũ ghi đè bản ghi rồi mới dựng lại phép chiếu,
		// hễ chuỗi sự kiện không khép kín là để lại tải lỗi trên đĩa, các lần thử sau mãi đọc phải mốc hỏng.
		existing, err := t.store.ChapterRecords.Load(chapter)
		if err != nil {
			return nil, fmt.Errorf("rewrite: load chapter record: %w: %w", errs.ErrStoreRead, err)
		}
		var style domain.StyleDelta
		if existing != nil {
			style = existing.StyleDelta
		}
		candidate, err := t.store.ChapterRecords.Prepare(
			chapter, domain.ChapterOriginGenerated, content, a.ChapterFacts, style,
		)
		if err != nil {
			return nil, fmt.Errorf("rewrite: prepare chapter record: %w: %w", errs.ErrStoreRead, err)
		}
		chapters := slices.Clone(progress.CompletedChapters)
		slices.Sort(chapters)
		records := make([]domain.ChapterRecord, 0, len(chapters))
		for _, completedChapter := range chapters {
			if completedChapter == chapter {
				records = append(records, *candidate)
				continue
			}
			record, err := t.store.ChapterRecords.Load(completedChapter)
			if err != nil {
				return nil, fmt.Errorf("rewrite: load chapter record %d: %w: %w", completedChapter, errs.ErrStoreRead, err)
			}
			if record == nil {
				return nil, fmt.Errorf("rewrite: chương %d thiếu bản ghi tiếp nhận: %w", completedChapter, errs.ErrToolConflict)
			}
			records = append(records, *record)
		}
		if err := revision.ValidateRecords(records); err != nil {
			if clearErr := t.store.Signals.ClearPendingCommit(); clearErr != nil {
				return nil, fmt.Errorf("rewrite: kiểm tra chuỗi sự kiện chương thất bại (%v), và dọn commit đóng băng cũng thất bại: %w: %w", err, errs.ErrStoreWrite, clearErr)
			}
			return nil, fmt.Errorf("rewrite: kiểm tra chuỗi sự kiện chương thất bại, đã gỡ đóng băng và không ghi kết quả viết lại: %w: %w", errs.ErrToolPrecondition, err)
		}

		// Đăng ký ý định rà soát trước khi ghi đè bản cuối. Khi phát lại sau sự cố, nguyên văn có thể đã bị ghi đè nhưng đăng ký đã nằm trên đĩa;
		// nhiều chương sửa của cùng một lần đánh giá chỉ gộp thành một lần rà soát, sửa tiêu đề không kích hoạt kiểm tra bằng mô hình.
		previous, err := t.store.Drafts.LoadChapterText(chapter)
		if err != nil {
			return nil, fmt.Errorf("rewrite: load previous chapter: %w: %w", errs.ErrStoreRead, err)
		}
		previousTitle := a.Title
		if existing != nil {
			previousTitle = existing.Facts.Title
		}
		previousBody := strings.TrimSpace(domain.ChapterBody(domain.NormalizeChapterContent(previous), previousTitle))
		updatedBody := strings.TrimSpace(domain.ChapterBody(domain.NormalizeChapterContent(content), a.Title))
		if previousBody != updatedBody {
			if err := t.store.World.QueueReviewRecheck(chapter); err != nil {
				return nil, fmt.Errorf("rewrite: queue review recheck: %w: %w", errs.ErrStoreWrite, err)
			}
			version := domain.ChapterVersion{Chapter: chapter, Revision: candidate.Revision, ContentSHA256: candidate.ContentSHA256}
			if err := t.store.InvalidateRewriteAggregates(version); err != nil {
				return nil, fmt.Errorf("rewrite: invalidate aggregates: %w: %w", errs.ErrStoreWrite, err)
			}
		}

		// 4. Qua kiểm tra rồi mới ghi đè bản ghi chính thức và bản cuối; cùng một tải đóng băng có thể phát lại an toàn.
		if err := t.store.Drafts.SaveFinalChapter(chapter, content); err != nil {
			return nil, fmt.Errorf("rewrite: save final chapter: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.ChapterRecords.Save(*candidate); err != nil {
			return nil, fmt.Errorf("rewrite: save chapter record: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := revision.NewProjector(t.store).Apply(records); err != nil {
			return nil, fmt.Errorf("rewrite: rebuild chapter projections: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.Summaries.SaveSummary(domain.ChapterSummary{
			Chapter: chapter, Title: a.Title, Summary: a.Summary, Characters: a.Characters, KeyEvents: a.KeyEvents,
		}); err != nil {
			return nil, fmt.Errorf("rewrite: save summary: %w: %w", errs.ErrStoreWrite, err)
		}
		pending.Stage = domain.CommitStageStateApplied
		pending.UpdatedAt = time.Now().Format(time.RFC3339)
		if err := t.store.Signals.SavePendingCommit(pending); err != nil {
			return nil, fmt.Errorf("rewrite: update pending state stage: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// 5. Cập nhật số từ (MarkChapterComplete lũy đẳng với chương đã hoàn thành: replaces word count, slice.Contains chống đưa vào hàng đợi lặp)
	if progress.Phase != domain.PhaseComplete {
		if err := t.store.Progress.MarkChapterComplete(chapter, wordCount, a.HookType, a.DominantStrand); err != nil {
			return nil, fmt.Errorf("rewrite: update word count: %w: %w", errs.ErrStoreWrite, err)
		}

		// 6. Rút hàng đợi chờ xử lý; khi hàng đợi rỗng CompleteRewrite tự chuyển flow về writing
		if err := t.store.Progress.CompleteRewrite(chapter); err != nil {
			return nil, fmt.Errorf("rewrite: complete rewrite: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// 7. đọc ảnh chụp Progress sau khi drain, trả về như sự kiện
	mode := pending.RewriteMode
	if mode == "" {
		mode = "rewrite"
	}
	latest, err := t.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("rewrite: load progress after drain: %w: %w", errs.ErrStoreRead, err)
	}
	remaining := []int{}
	nextChapter := chapter + 1
	flow := string(domain.FlowWriting)
	if latest != nil {
		remaining = append(remaining, latest.PendingRewrites...)
		nextChapter = latest.NextChapter()
		flow = string(latest.Flow)
	}
	drained := len(remaining) == 0

	// Sau khi hàng đợi rỗng mới xét hoàn thành: nộp sau trả công không đi qua đường chính applyCompletion, hoàn thành chỉ có thể kích hoạt ở đây.
	//   - Phân tầng + viết xuôi: phán định tổng layeredComplete (viết xong cấu trúc tập thu quan / chưa tuyên bố thì theo cấp chất lượng),
	//   - Phân tầng + reopen trả công (ReopenedFromComplete): trả công chỉ sửa chương đã có, không tăng giảm cấu trúc, theo cấu trúc hoàn chỉnh
	//     đồng thời rà soát/bảo trì tổng hợp phải xong hết mới hoàn kết lại, không vì tuyến dài cũ kẹt ở cuối tập chót mà viết tiếp vượt biên.
	//   - Không phân tầng: viết đủ TotalChapters là hoàn thành (trả công không tăng giảm số chương, ban đầu đã đủ).
	bookComplete, err := ReconcileRewrittenBook(t.store, latest)
	if err != nil {
		return nil, fmt.Errorf("rewrite: reconcile completion: %w", err)
	}

	// Giống đường chính: rewrite/polish cũng trả kết quả kiểm tra cơ học dựa trên chính văn hiện tại.
	violations := t.checkRules(content)
	output, err := json.Marshal(map[string]any{
		"chapter": chapter, "rewritten": true, "mode": mode, "word_count": wordCount,
		"remaining_queue": remaining, "queue_drained": drained, "next_chapter": nextChapter,
		"flow": flow, "book_complete": bookComplete, "rule_violations": violations,
	})
	if err != nil {
		return nil, fmt.Errorf("rewrite: marshal output: %w", err)
	}
	pending.Stage = domain.CommitStageProgressMarked
	pending.Output = output
	pending.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := t.store.Signals.SavePendingCommit(pending); err != nil {
		return nil, fmt.Errorf("rewrite: update pending progress stage: %w: %w", errs.ErrStoreWrite, err)
	}

	// 8. Sau Checkpoint mới đánh dấu signal_saved, cuối cùng dọn PendingCommit.
	if err := t.appendCommitCheckpoint(chapter); err != nil {
		return nil, fmt.Errorf("rewrite: checkpoint commit: %w: %w", errs.ErrStoreWrite, err)
	}
	pending.Stage = domain.CommitStageSignalSaved
	pending.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := t.store.Signals.SavePendingCommit(pending); err != nil {
		return nil, fmt.Errorf("rewrite: update pending checkpoint stage: %w: %w", errs.ErrStoreWrite, err)
	}
	if err := t.store.Progress.ClearInProgress(); err != nil {
		return nil, fmt.Errorf("rewrite: clear in-progress: %w: %w", errs.ErrStoreWrite, err)
	}
	if err := t.store.Signals.ClearPendingCommit(); err != nil {
		return nil, fmt.Errorf("rewrite: clear pending commit: %w: %w", errs.ErrStoreWrite, err)
	}

	t.refreshStyleStats(chapter, content)
	return output, nil
}

func (t *CommitChapterTool) refreshStyleStats(chapter int, content string) {
	if content == "" {
		var err error
		content, err = t.store.Drafts.LoadChapterText(chapter)
		if err != nil {
			slog.Error("cập nhật chỉ mục thống kê văn phong thất bại", "module", "tools", "chapter", chapter, "err", err)
			return
		}
		if content == "" {
			slog.Error("cập nhật chỉ mục thống kê văn phong thất bại", "module", "tools", "chapter", chapter, "err", errors.New("bản cuối không tồn tại"))
			return
		}
	}
	t.styleStats.ChapterCommitted(chapter, content)
}

// buildSkipResult xây dựng kết quả trả về căn chỉnh với commit thông thường cho "nộp trùng chương đã hoàn thành".
// Điều phối viên dựa vào đó ra quyết định tiếp theo (phân phối writer/editor/architect), không bị ảo giác vì nhận được gợi ý prose.
func (t *CommitChapterTool) buildSkipResult(chapter int, progress *domain.Progress) (json.RawMessage, error) {
	_, wordCount, err := t.store.Drafts.LoadChapterContent(chapter)
	if err != nil {
		return nil, fmt.Errorf("load completed chapter: %w: %w", errs.ErrStoreRead, err)
	}

	result := domain.CommitResult{
		Chapter:     chapter,
		Committed:   true,
		WordCount:   wordCount,
		NextChapter: chapter + 1,
	}

	if progress != nil && progress.Layered {
		boundary, err := t.store.Outline.CheckArcBoundary(chapter)
		if err != nil {
			return nil, fmt.Errorf("check completed chapter boundary: %w: %w", errs.ErrStoreRead, err)
		}
		if boundary != nil {
			result.ArcEnd = boundary.IsArcEnd
			result.VolumeEnd = boundary.IsVolumeEnd
			result.Volume = boundary.Volume
			result.Arc = boundary.Arc
			result.NeedsExpansion = boundary.NeedsExpansion
			result.NeedsNewVolume = boundary.NeedsNewVolume
			result.NextVolume = boundary.NextVolume
			result.NextArc = boundary.NextArc
		}
		result.ReviewRequired, result.ReviewReason = domain.ShouldArcReview(result.ArcEnd, result.VolumeEnd, result.Volume, result.Arc)
	} else if progress != nil {
		result.ReviewRequired, result.ReviewReason = domain.ShouldReview(len(progress.CompletedChapters))
	}

	if progress != nil {
		if progress.Phase == domain.PhaseComplete {
			result.BookComplete = true
		}
		result.Flow = string(progress.Flow)
	}

	return json.Marshal(result)
}

// applyCompletion xác định commit này có làm toàn bộ sách hoàn thành không, nếu có thì MarkComplete và trả về true.
//   - Không phân tầng: viết đủ tổng số chương đã thỏa thuận là hoàn thành.
//   - Phân tầng: kiến trúc sư gọi tường minh save_foundation type=complete_book là đường chính; ở đây thêm một lớp
//     phương án bảo hiểm tất định (xem layeredComplete), ngăn mô hình ở điểm cuối không append_volume cũng không
//     complete_book, gây livelock "writer chạy trần sang chương vượt biên → guard vượt biên chặn → thử lại liên tục"
//     (nguyên nhân gốc của ca 《Phàm Cốt》ch204..347).
func (t *CommitChapterTool) applyCompletion(result *domain.CommitResult, progress *domain.Progress) (bool, error) {
	if progress == nil {
		return false, nil
	}
	if progress.Phase == domain.PhaseComplete {
		return true, nil
	}
	if progress.Layered {
		complete, err := layeredComplete(t.store, progress)
		if err != nil {
			return false, fmt.Errorf("evaluate layered completion: %w: %w", errs.ErrStoreRead, err)
		}
		if complete {
			if err := t.store.Progress.MarkComplete(); err != nil {
				return false, fmt.Errorf("mark book complete: %w: %w", errs.ErrStoreWrite, err)
			}
			return true, nil
		}
		return false, nil
	}
	if progress.TotalChapters > 0 && result.NextChapter > progress.TotalChapters {
		check, err := t.store.World.LoadPendingReviewRecheck()
		if err != nil {
			return false, fmt.Errorf("load review recheck: %w: %w", errs.ErrStoreRead, err)
		}
		if check != nil {
			return false, nil
		}
		if err := t.store.Progress.MarkComplete(); err != nil {
			return false, fmt.Errorf("mark book complete: %w: %w", errs.ErrStoreWrite, err)
		}
		return true, nil
	}
	return false, nil
}

// ── Phán định hoàn kết sách phân tầng (cấp package: hai điểm kích hoạt commit_chapter và save_volume_summary dùng chung) ──
//
// Kiểm tra hoàn kết luôn diễn ra trong công cụ làm "sự kiện cuối cùng được ghi đĩa":
//   - Chưa tuyên bố thu quan: commit chương cuối (cấp chất lượng layeredBookComplete)
//   - Đã tuyên bố thu quan: mảnh ghép cuối của đường chính là bộ ba kết thúc tập (đánh giá→tóm tắt cung→tóm tắt tập),
//     nên điểm kích hoạt ở save_volume_summary; khi rút xong hàng đợi viết lại mà bộ ba đã đủ thì commit kích hoạt.

// layeredStructurallyComplete xác định tiểu thuyết dài phân tầng có "viết xong về cấu trúc": hàng đợi trả công rỗng + không có cung khung xương chờ mở rộng
// + tất cả chương đã mở rộng đều đã viết. Đây là sự kiện chắc chắn về trạng thái cuối, không gồm phán đoán ngữ nghĩa phục bút/tuyến dài — dùng làm lưới an toàn "phòng vòng lặp chết trạng thái cuối" (hoàn thành lại sau khi hàng đợi trả công rỗng).
// vòng lặp chết" (rút xong hàng viết lại thì dựa vào đó hoàn kết lại).
func layeredStructurallyComplete(st *store.Store, progress *domain.Progress) (bool, error) {
	// 1. hàng đợi trả công phải rỗng
	if len(progress.PendingRewrites) > 0 {
		return false, nil
	}
	volumes, err := st.Outline.LoadLayeredOutline()
	if err != nil {
		return false, fmt.Errorf("load layered outline: %w", err)
	}
	if len(volumes) == 0 {
		return false, nil
	}
	// 2. không được còn cung khung xương chờ mở rộng (trong kế hoạch vẫn còn nội dung cần viết)
	for i := range volumes {
		for j := range volumes[i].Arcs {
			if !volumes[i].Arcs[j].IsExpanded() {
				return false, nil
			}
		}
	}
	// 3. tất cả chương đã mở rộng phải được viết xong
	expanded := len(domain.FlattenOutline(volumes))
	return expanded > 0 && len(progress.CompletedChapters) >= expanded, nil
}

// finaleWrapped cho biết bộ ba kết thúc của tập thu quan (đánh giá cung/tóm tắt cung/tóm tắt tập) đã đủ chưa.
// Hoàn kết thu quan không đòi phục bút/tuyến dài về không, nhưng phải đợi cung cuối qua cửa chất lượng biên tập: kết cục là phần quan trọng nhất cả sách,
// hoàn kết không được giành trước đánh giá của editor (có thể đưa vào hàng viết lại) và việc ghi đĩa tóm tắt.
func finaleWrapped(st *store.Store, progress *domain.Progress) (bool, error) {
	last := progress.LatestCompleted()
	if last <= 0 {
		return false, nil
	}
	b, err := st.Outline.CheckArcBoundary(last)
	if err != nil {
		return false, fmt.Errorf("check finale boundary: %w", err)
	}
	if b == nil || !b.IsArcEnd {
		return false, nil
	}
	hasReview, err := st.World.HasArcReview(last)
	if err != nil {
		return false, fmt.Errorf("load finale review: %w", err)
	}
	hasArcSummary, err := st.Summaries.HasArcSummary(b.Volume, b.Arc)
	if err != nil {
		return false, fmt.Errorf("load finale arc summary: %w", err)
	}
	hasVolumeSummary, err := st.Summaries.HasVolumeSummary(b.Volume)
	if err != nil {
		return false, fmt.Errorf("load finale volume summary: %w", err)
	}
	return hasReview && hasArcSummary && hasVolumeSummary, nil
}

// layeredComplete là phán định hoàn kết tổng cho viết xuôi phân tầng:
//   - Đã tuyên bố tập thu quan (tập cuối của layered_outline mang final) → viết xong cấu trúc + đủ bộ ba kết thúc tập
//     là hoàn kết, không còn đòi phục bút/tuyến dài về không. Cả tập thu quan lấy thu tuyến làm mục tiêu (architect khi quy hoạch đã phân tuyến dài/
//     phục bút vào từng cung), sót vài mục là vấn đề chất lượng biên tập, không nên kẹt cả sách ngoài trạng thái cuối, nếu không
//     sách bị estimated_scale đánh giá quá cao sẽ mãi không thể hoàn kết hợp lệ (phía nguyên nhân của ca stop guard ngắt ở 140 chương).
//   - Chưa tuyên bố → layeredBookComplete cấp chất lượng, ngăn mô hình không thu quan cũng không hoàn kết
//     lại kết thúc sớm khi dàn ý cạn.
func layeredComplete(st *store.Store, progress *domain.Progress) (bool, error) {
	state, err := flow.LoadState(st)
	if err != nil {
		return false, fmt.Errorf("load completion state: %w", err)
	}
	if state.ReviewRecheck != nil || state.AggregateRefresh != nil {
		return false, nil
	}
	volumes, err := st.Outline.LoadLayeredOutline()
	if err != nil {
		return false, fmt.Errorf("load layered outline: %w", err)
	}
	if domain.FinaleVolume(volumes) > 0 {
		structurallyComplete, err := layeredStructurallyComplete(st, progress)
		if err != nil || !structurallyComplete {
			return structurallyComplete, err
		}
		return finaleWrapped(st, progress)
	}
	return layeredBookComplete(st, progress)
}

// ReconcileRewrittenBook bổ sung trạng thái hoàn kết khi rút xong hàng viết lại, xong lần rà soát duy nhất và khi Engine khôi phục.
// Còn hiện vật tổng hợp chờ rà soát hoặc chờ dựng lại thì không được kết thúc sách sớm; progress phải là ảnh chụp bền vững hiện tại.
func ReconcileRewrittenBook(st *store.Store, progress *domain.Progress) (bool, error) {
	if progress == nil || len(progress.PendingRewrites) > 0 {
		return false, nil
	}
	if progress.Phase == domain.PhaseComplete {
		return true, nil
	}
	state, err := flow.LoadState(st)
	if err != nil {
		return false, fmt.Errorf("load completion state: %w: %w", errs.ErrStoreRead, err)
	}
	if state.ReviewRecheck != nil || state.AggregateRefresh != nil {
		return false, nil
	}
	complete := false
	switch {
	case progress.Layered && progress.ReopenedFromComplete:
		complete, err = layeredStructurallyComplete(st, progress)
	case progress.Layered:
		complete, err = layeredComplete(st, progress)
	default:
		complete = progress.TotalChapters > 0 && len(progress.CompletedChapters) >= progress.TotalChapters
	}
	if err != nil {
		return false, fmt.Errorf("evaluate completion: %w: %w", errs.ErrStoreRead, err)
	}
	if complete {
		if err := st.Progress.MarkComplete(); err != nil {
			return false, fmt.Errorf("mark complete: %w: %w", errs.ErrStoreWrite, err)
		}
	}
	return complete, nil
}

// ReconcileLayeredCompletion bổ sung trạng thái hoàn kết của sách phân tầng theo sự kiện bền vững hiện tại.
// Đường bình thường của save_volume_summary và khôi phục sự cố của Engine dùng chung lối vào này, tránh trường hợp tóm tắt tập đã ghi đĩa mà
// Progress chưa kịp MarkComplete làm mất vĩnh viễn điểm kích hoạt tự động hoàn kết.
func ReconcileLayeredCompletion(st *store.Store) (bool, error) {
	progress, err := st.Progress.Load()
	if err != nil {
		return false, fmt.Errorf("load progress: %w", err)
	}
	if progress == nil || !progress.Layered {
		return false, nil
	}
	if progress.Phase == domain.PhaseComplete {
		return true, nil
	}
	if progress.Phase != domain.PhaseWriting {
		return false, nil
	}
	return ReconcileRewrittenBook(st, progress)
}

// layeredBookComplete dùng sự kiện khách quan để xác định tiểu thuyết dài phân tầng có thực sự viết xong không, đối chiếu với
// các mục có thể định lượng trong danh sách hoàn thành architect-long.md + sự kiện cấu trúc. Trên cơ sở cấu trúc hoàn chỉnh còn yêu cầu phục bút về không, tuyến dài thu hồi — bất kỳ điều kiện nào không thỏa mãn đều
// nhường cho architect tiếp tục expand_next_arc / append_volume, tuyệt đối không giành kết thúc khi truyện chưa viết xong. Không có compass thì bảo thủ
// phán là chưa hoàn kết. Đây là phán định hoàn kết "cấp chất lượng" khi chưa tuyên bố tập thu quan, nghiêm hơn layeredStructurallyComplete.
func layeredBookComplete(st *store.Store, progress *domain.Progress) (bool, error) {
	structurallyComplete, err := layeredStructurallyComplete(st, progress)
	if err != nil || !structurallyComplete {
		return structurallyComplete, err
	}
	// 4. phục bút hoạt động phải về không (cam kết đã thực hiện)
	active, err := st.World.LoadActiveForeshadow()
	if err != nil {
		return false, fmt.Errorf("load active foreshadow: %w", err)
	}
	if len(active) > 0 {
		return false, nil
	}
	// 5. tuyến dài hoạt động của la bàn phải thu hồi (không có la bàn / tuyến dài chưa rỗng đều trả về kiến trúc sư phán quyết)
	compass, err := st.Outline.LoadCompass()
	if err != nil {
		return false, fmt.Errorf("load compass: %w", err)
	}
	if compass == nil || len(compass.OpenThreads) > 0 {
		return false, nil
	}
	return true, nil
}
