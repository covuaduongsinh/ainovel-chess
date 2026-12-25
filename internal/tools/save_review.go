package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/store"
)

// SaveReviewTool lưu kết quả thẩm định của Editor.
type SaveReviewTool struct {
	store *store.Store
}

func NewSaveReviewTool(store *store.Store) *SaveReviewTool {
	return &SaveReviewTool{store: store}
}

func (t *SaveReviewTool) Name() string { return "save_review" }
func (t *SaveReviewTool) Description() string {
	return "Lưu kết quả thẩm định và cập nhật trạng thái luồng. verdict là một trong accept/polish/rewrite. " +
		"Editor đưa verdict dựa trên ngữ cảnh đầy đủ, công cụ chỉ kiểm tra sự kiện và cập nhật nguyên tử Progress. " +
		"Trả sự kiện cấu trúc: verdict / affected_chapters / next_flow / next_chapter"
}
func (t *SaveReviewTool) Label() string { return "Lưu thẩm định" }

// Công cụ ghi (đồng thời cập nhật reviews/ và PendingRewrites/Flow của Progress), cấm song song.
func (t *SaveReviewTool) ReadOnly(_ json.RawMessage) bool        { return false }
func (t *SaveReviewTool) ConcurrencySafe(_ json.RawMessage) bool { return false }
func (t *SaveReviewTool) StrictSchema() bool                     { return true }

func (t *SaveReviewTool) Schema() map[string]any {
	issueSchema := schema.Object(
		schema.Property("type", schema.String("chiều của vấn đề; có thể dùng chiều cơ bản trong prompt đánh giá, cũng có thể ghi chiều cụ thể chính xác hơn")).Required(),
		schema.Property("severity", schema.Enum("mức độ nghiêm trọng", "critical", "error", "warning")).Required(),
		schema.Property("description", schema.String("mô tả vấn đề")).Required(),
		schema.Property("evidence", schema.String("bằng chứng: đoạn văn gốc, tình tiết cụ thể hoặc dữ liệu trạng thái")).Required(),
		schema.Property("suggestion", llmcontract.Nullable(schema.String("đề xuất sửa; không cần đề xuất thì để null"))).Required(),
		schema.Property("chapters", schema.Array("các chương thực sự chứa bằng chứng của vấn đề; đánh giá cung phải nằm trong khoảng nhiệm vụ cho", schema.Int("số chương"))).Required(),
		schema.Property("requires_change", schema.Bool("vấn đề này có cần kích hoạt viết lại ngay các chương liệt kê không, do Editor phán đoán theo trải nghiệm đọc tổng thể")).Required(),
	)
	dimensionSchema := schema.Object(
		schema.Property("dimension", schema.String("chiều đánh giá; do nhiệm vụ đánh giá hiện tại và rubric quyết định")).Required(),
		schema.Property("score", schema.Int("điểm (0-100)")).Required(),
		schema.Property("comment", schema.String("kết luận ngắn và bằng chứng của chiều này; chiều nào cũng bắt buộc")).Required(),
	)
	return schema.Object(
		schema.Property("chapter", schema.Int("số chương được thẩm định (thẩm định toàn cục điền số chương mới nhất)")).Required(),
		schema.Property("scope", schema.Enum("phạm vi thẩm định", "chapter", "global", "arc")).Required(),
		schema.Property("dimensions", schema.Array("chấm điểm theo chiều; rubric cơ bản do prompt Editor cung cấp, có thể bổ sung chiều cụ thể hơn theo nhiệm vụ", dimensionSchema)).Required(),
		schema.Property("issues", schema.Array("các vấn đề phát hiện", issueSchema)).Required(),
		schema.Property("contract_status", llmcontract.Nullable(schema.Enum("mức hoàn thành hợp đồng chương; không áp dụng thì null", "met", "partial", "missed"))).Required(),
		schema.Property("contract_misses", schema.Array("các điều khoản contract chưa đạt hoặc vi phạm; không có thì mảng rỗng", schema.String(""))).Required(),
		schema.Property("contract_notes", llmcontract.Nullable(schema.String("ghi chú ngắn về việc thực hiện contract; không có thì null"))).Required(),
		schema.Property("verdict", schema.Enum("kết luận đánh giá; accept chỉ cho phép warning hoặc không có vấn đề, không được đồng thời khai critical/error", "accept", "polish", "rewrite")).Required(),
		schema.Property("summary", schema.String("tóm tắt thẩm định")).Required(),
	)
}

func (t *SaveReviewTool) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	var r domain.ReviewEntry
	if err := json.Unmarshal(args, &r); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if r.Chapter <= 0 {
		return nil, fmt.Errorf("chapter must be > 0")
	}
	boundary, err := t.normalizeReviewEntry(&r)
	if err != nil {
		return nil, err
	}
	reviewOutcome, err := reviewFlow(r.Verdict)
	if err != nil {
		return nil, err
	}

	affected := r.AffectedChapters

	progress, err := t.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("load progress: %w", err)
	}
	if progress == nil || !slices.Contains(progress.CompletedChapters, r.Chapter) {
		return nil, fmt.Errorf("review chapter %d must be completed", r.Chapter)
	}
	scope := domain.ChapterScope(r.Chapter)
	artifact := fmt.Sprintf("reviews/%02d.json", r.Chapter)
	var existing *domain.ReviewEntry
	switch r.Scope {
	case "chapter":
		// Nhận diện phát lại của đánh giá đơn chương đã lưu; khi đích ghi chưa phải là tệp vẫn phải lưu bền
		// ý định viết lại mới trước, rồi để SaveReview báo lỗi ghi hiện vật tường minh.
		reviews, err := t.store.World.LoadReviews()
		if err != nil {
			return nil, fmt.Errorf("load chapter review: %w", err)
		}
		for i := range reviews {
			if reviews[i].Chapter == r.Chapter && reviews[i].Scope == "chapter" {
				existing = &reviews[i]
				break
			}
		}
	case "arc":
		scope = domain.ArcScope(boundary.Volume, boundary.Arc)
		existing, err = t.store.World.LoadReview(r.Chapter)
		if err != nil {
			return nil, fmt.Errorf("load arc review: %w", err)
		}
		if existing != nil && existing.Scope != "arc" {
			existing = nil
		}
	case "global":
		artifact = fmt.Sprintf("reviews/%02d-global.json", r.Chapter)
		existing, err = t.store.World.LoadGlobalReview(r.Chapter)
		if err != nil {
			return nil, fmt.Errorf("load global review: %w", err)
		}
	}
	if existing != nil {
		original := *existing
		original.Recheck = nil // Rà soát viết lại do hệ thống đăng ký không đổi danh tính lũy đẳng của đánh giá gốc.
		original.Basis = nil   // Thử lại dùng tiếp ảnh chụp phiên bản đã lưu, không ràng buộc lại với chính văn hiện tại.
		original.RevisedChapters = nil
		if reflect.DeepEqual(original, r) {
			return t.finishReview(r, progress, scope, artifact)
		}
		if r.Scope != "chapter" {
			return nil, fmt.Errorf("đánh giá tổng hợp chương %d đã tồn tại và nội dung khác, từ chối ghi đè: %w", r.Chapter, errs.ErrToolConflict)
		}
	}
	check, err := t.store.World.LoadPendingReviewRecheck()
	if err != nil {
		return nil, fmt.Errorf("load review recheck: %w", err)
	}
	if check != nil && len(progress.PendingRewrites) == 0 {
		return nil, fmt.Errorf("phải dùng save_review_check hoàn tất rà soát định hướng hiện tại trước, không được mở vòng viết lại kế tiếp: %w", errs.ErrToolPrecondition)
	}
	switch r.Scope {
	case "arc":
		if err := requireAggregateTarget(t.store, flow.AggregateArcReview, boundary.Volume, boundary.Arc, r.Chapter); err != nil {
			return nil, err
		}
	case "global":
		if err := requireAggregateTarget(t.store, flow.AggregateGlobalReview, 0, 0, r.Chapter); err != nil {
			return nil, err
		}
	}
	start := r.Chapter
	if r.Scope == "arc" {
		start = boundary.StartChapter
	} else if r.Scope == "global" {
		start = 1
	}
	var chapters []int
	for _, chapter := range progress.CompletedChapters {
		if chapter >= start && chapter <= r.Chapter {
			chapters = append(chapters, chapter)
		}
	}
	r.Basis, err = t.store.ChapterRecords.LoadVersions(chapters)
	if err != nil {
		return nil, fmt.Errorf("capture review basis: %w: %w", errs.ErrStoreRead, err)
	}

	// Áp trạng thái điều khiển nguyên tử trước, rồi mới lưu hiện vật đánh giá. Nếu bước hai thất bại, ý định viết lại vẫn còn;
	// Writer rút xong hàng đợi thì định tuyến giao lại Editor vì thiếu hiện vật đánh giá, không bỏ qua việc đánh giá.
	latest, err := t.store.Progress.ApplyReviewOutcome(reviewOutcome, affected, r.Summary)
	if err != nil {
		return nil, fmt.Errorf("apply review outcome: %w", err)
	}
	if err := t.store.World.SaveReview(r); err != nil {
		return nil, fmt.Errorf("save review: %w", err)
	}

	return t.finishReview(r, latest, scope, artifact)
}

func (t *SaveReviewTool) finishReview(
	r domain.ReviewEntry,
	progress *domain.Progress,
	scope domain.Scope,
	artifact string,
) (json.RawMessage, error) {
	if _, err := t.store.Checkpoints.AppendArtifact(scope, "review", artifact); err != nil {
		return nil, fmt.Errorf("checkpoint review: %w", err)
	}

	// Dùng ảnh chụp Progress do cập nhật nguyên tử trả về làm sự kiện, tránh đọc lần hai tạo thêm cửa sổ lỗi.
	nextFlow := string(domain.FlowWriting)
	nextChapter := 0
	if progress != nil {
		nextFlow = string(progress.Flow)
		nextChapter = progress.NextChapter()
	}
	affected := r.AffectedChapters
	if affected == nil {
		affected = []int{}
	}

	return json.Marshal(map[string]any{
		"saved":             true,
		"chapter":           r.Chapter,
		"scope":             r.Scope,
		"verdict":           r.Verdict,
		"affected_chapters": affected,
		"issues":            len(r.Issues),
		"next_flow":         nextFlow,
		"next_chapter":      nextChapter,
	})
}

func (t *SaveReviewTool) normalizeReviewEntry(r *domain.ReviewEntry) (*store.ArcBoundary, error) {
	if r.Basis != nil {
		return nil, fmt.Errorf("basis is captured by the system; do not submit it: %w", errs.ErrToolArgs)
	}
	if r.RevisedChapters != nil {
		return nil, fmt.Errorf("revised_chapters is maintained by the system; do not submit it: %w", errs.ErrToolArgs)
	}
	if r.Recheck != nil {
		return nil, fmt.Errorf("recheck is maintained by the system; use save_review_check for its result")
	}
	switch r.Scope {
	case "chapter", "global", "arc":
	default:
		return nil, fmt.Errorf("invalid review scope: %q", r.Scope)
	}
	if len(r.AffectedChapters) > 0 {
		return nil, fmt.Errorf("affected_chapters is derived from issues[].chapters; do not submit it")
	}
	if strings.TrimSpace(r.Summary) == "" {
		return nil, fmt.Errorf("summary is required")
	}
	if r.ContractStatus != "" && r.ContractStatus != "met" && r.ContractStatus != "partial" && r.ContractStatus != "missed" {
		return nil, fmt.Errorf("invalid contract_status: %q", r.ContractStatus)
	}
	for _, miss := range r.ContractMisses {
		if strings.TrimSpace(miss) == "" {
			return nil, fmt.Errorf("contract_misses cannot contain empty entries")
		}
	}
	if len(r.ContractMisses) == 0 {
		r.ContractMisses = nil // mảng rỗng omitempty sau vòng đi về thành nil, giữ danh tính ổn định khi thử lưu lại.
	}
	var boundary *store.ArcBoundary
	if r.Scope == "arc" {
		var err error
		boundary, err = t.store.Outline.CheckArcBoundary(r.Chapter)
		if err != nil {
			return nil, fmt.Errorf("check arc scope: %w", err)
		}
		if boundary == nil || !boundary.IsArcEnd || boundary.EndChapter != r.Chapter {
			return nil, fmt.Errorf("arc review chapter must be an arc endpoint")
		}
	}

	affectedSet := make(map[int]struct{})
	for i := range r.Issues {
		issue := &r.Issues[i]
		if strings.TrimSpace(issue.Description) == "" {
			return nil, fmt.Errorf("issue description is required")
		}
		if strings.TrimSpace(issue.Evidence) == "" {
			return nil, fmt.Errorf("issue evidence is required")
		}
		switch issue.Severity {
		case "critical", "error", "warning":
		default:
			return nil, fmt.Errorf("invalid issue severity: %q", issue.Severity)
		}
		if len(issue.Chapters) == 0 && r.Scope == "chapter" {
			issue.Chapters = []int{r.Chapter}
		}
		if len(issue.Chapters) == 0 {
			return nil, fmt.Errorf("issue chapters are required when scope=%s", r.Scope)
		}
		issue.Chapters = uniqueSortedChapters(issue.Chapters)
		for _, chapter := range issue.Chapters {
			switch r.Scope {
			case "chapter":
				if chapter != r.Chapter {
					return nil, fmt.Errorf("chapter review issue must reference chapter %d, got %d", r.Chapter, chapter)
				}
			case "global":
				if chapter <= 0 || chapter > r.Chapter {
					return nil, fmt.Errorf("global review issue chapter %d outside 1-%d", chapter, r.Chapter)
				}
			case "arc":
				if chapter < boundary.StartChapter || chapter > boundary.EndChapter {
					return nil, fmt.Errorf("arc review issue chapter %d outside %d-%d", chapter, boundary.StartChapter, boundary.EndChapter)
				}
			}
			if issue.RequiresChange {
				affectedSet[chapter] = struct{}{}
			}
		}
	}
	if err := validateDimensions(r.Dimensions); err != nil {
		return nil, err
	}
	var derived []int
	for chapter := range affectedSet {
		derived = append(derived, chapter)
	}
	slices.Sort(derived)
	if r.Verdict == "accept" && (r.CriticalCount() > 0 || r.ErrorCount() > 0) {
		return nil, fmt.Errorf("verdict=accept cannot contain critical/error issues; correct the severity or verdict: %w", errs.ErrToolArgs)
	}
	if r.Verdict == "accept" && len(derived) > 0 {
		return nil, fmt.Errorf("accept review cannot contain issues with requires_change=true")
	}
	if (r.Verdict == "rewrite" || r.Verdict == "polish") && len(derived) == 0 {
		return nil, fmt.Errorf("verdict=%s requires at least one issue with requires_change=true", r.Verdict)
	}
	r.AffectedChapters = derived
	return boundary, nil
}

func uniqueSortedChapters(chapters []int) []int {
	seen := make(map[int]struct{}, len(chapters))
	for _, chapter := range chapters {
		seen[chapter] = struct{}{}
	}
	result := make([]int, 0, len(seen))
	for chapter := range seen {
		result = append(result, chapter)
	}
	slices.Sort(result)
	return result
}

// reviewFlow là điểm ánh xạ duy nhất giữa phán quyết văn học và giao thức bền vững. verdict do Editor quyết;
// ở đây chỉ nhận ba kết quả điều khiển mà Router khôi phục được.
func reviewFlow(verdict string) (domain.FlowState, error) {
	switch verdict {
	case "accept":
		return domain.FlowWriting, nil
	case "polish":
		return domain.FlowPolishing, nil
	case "rewrite":
		return domain.FlowRewriting, nil
	default:
		return "", fmt.Errorf("invalid review verdict: %q", verdict)
	}
}

func validateDimensions(dimensions []domain.DimensionScore) error {
	if len(dimensions) == 0 {
		return fmt.Errorf("dimensions must contain at least one evidence-based assessment")
	}

	seen := make(map[string]struct{}, len(dimensions))
	for _, dim := range dimensions {
		name := strings.TrimSpace(dim.Dimension)
		if name == "" {
			return fmt.Errorf("dimension name is required")
		}
		if _, ok := seen[name]; ok {
			return fmt.Errorf("duplicate dimension: %s", name)
		}
		seen[name] = struct{}{}
		if dim.Score < 0 || dim.Score > 100 {
			return fmt.Errorf("invalid score for %s: %d", dim.Dimension, dim.Score)
		}
		if strings.TrimSpace(dim.Comment) == "" {
			return fmt.Errorf("dimension comment is required: %s", dim.Dimension)
		}
	}
	return nil
}
