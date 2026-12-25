package domain

import "slices"

// TimelineEvent sự kiện dòng thời gian.
type TimelineEvent struct {
	Chapter    int      `json:"chapter"`
	Time       string   `json:"time"`
	Event      string   `json:"event"`
	Characters []string `json:"characters,omitempty"`
}

// ForeshadowEntry mục phục bút.
type ForeshadowEntry struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	PlantedAt   int    `json:"planted_at"`
	Status      string `json:"status"` // planted / advanced / resolved
	ResolvedAt  int    `json:"resolved_at,omitempty"`
}

// ForeshadowUpdate thao tác cập nhật tăng dần phục bút.
type ForeshadowUpdate struct {
	ID          string `json:"id"`
	Action      string `json:"action"` // plant / advance / resolve
	Description string `json:"description,omitempty"`
}

// RestoreOwnPlants bổ sung lại vào đầu hàng đợi những plant phục bút mà chính chương này đã gieo trong bản ghi cũ
// nhưng bản ghi mới không khai báo lại.
// Chương đã gieo những phục bút nào là sự thật lịch sử của chính nó, viết lại chính văn không đổi điều đó; bỏ mất thì khi
// phát lại toàn bộ bản ghi chương, advance/resolve của chương này và các chương sau sẽ không tìm thấy plant phía trước,
// cả chuỗi báo lỗi.
func RestoreOwnPlants(prev, next []ForeshadowUpdate) []ForeshadowUpdate {
	declared := make(map[string]struct{}, len(next))
	for _, u := range next {
		if u.Action == "plant" {
			declared[u.ID] = struct{}{}
		}
	}
	var restored []ForeshadowUpdate
	for _, u := range prev {
		if u.Action != "plant" {
			continue
		}
		if _, ok := declared[u.ID]; ok {
			continue
		}
		declared[u.ID] = struct{}{}
		restored = append(restored, u)
	}
	if len(restored) == 0 {
		return next
	}
	// plant phải đứng trước advance/resolve cùng chương thì khi phát lại mới dựng được mục trước.
	return append(restored, next...)
}

// RelationshipEntry mục quan hệ nhân vật.
type RelationshipEntry struct {
	CharacterA string `json:"character_a"`
	CharacterB string `json:"character_b"`
	Relation   string `json:"relation"`
	Chapter    int    `json:"chapter"`
}

// ConsistencyIssue vấn đề nhất quán.
type ConsistencyIssue struct {
	Type           string `json:"type"`     // chiều vấn đề cụ thể do mô hình nêu dựa trên rubric
	Severity       string `json:"severity"` // critical / error / warning
	Description    string `json:"description"`
	Evidence       string `json:"evidence,omitempty"` // bằng chứng: đoạn văn gốc, tình tiết cụ thể hoặc dữ liệu trạng thái
	Suggestion     string `json:"suggestion,omitempty"`
	Chapters       []int  `json:"chapters,omitempty"` // bằng chứng thực sự nằm ở những chương nào
	RequiresChange bool   `json:"requires_change"`    // có nên vào ngay hàng đợi làm lại không, do Editor phán định theo ngữ nghĩa
}

// DimensionScore điểm thẩm định theo từng chiều.
type DimensionScore struct {
	Dimension string `json:"dimension"`         // do rubric thẩm định định nghĩa, có thể mở rộng theo tác vụ
	Score     int    `json:"score"`             // 0-100
	Verdict   string `json:"verdict,omitempty"` // tương thích thẩm định cũ; lúc chạy không còn dùng ngưỡng để ghi đè phán đoán của mô hình
	Comment   string `json:"comment,omitempty"` // kết luận tóm tắt cho chiều này
}

// ReviewEntry mục thẩm định của Editor.
type ReviewEntry struct {
	Chapter          int                `json:"chapter"`
	Scope            string             `json:"scope"` // chapter / global / arc
	Issues           []ConsistencyIssue `json:"issues"`
	Dimensions       []DimensionScore   `json:"dimensions,omitempty"`      // điểm theo từng chiều
	ContractStatus   string             `json:"contract_status,omitempty"` // met / partial / missed
	ContractMisses   []string           `json:"contract_misses,omitempty"` // các mục contract chưa đạt
	ContractNotes    string             `json:"contract_notes,omitempty"`  // mô tả tóm tắt về việc thực hiện contract
	Verdict          string             `json:"verdict"`                   // accept / polish / rewrite
	Summary          string             `json:"summary"`
	AffectedChapters []int              `json:"affected_chapters,omitempty"` // số chương cần viết lại/trau chuốt
	Basis            []ChapterVersion   `json:"basis,omitempty"`             // ảnh chụp phiên bản chính văn đã tiếp nhận lúc lưu; thẩm định cũ để trống, không tham gia định tuyến
	RevisedChapters  []ChapterVersion   `json:"revised_chapters,omitempty"`  // phiên bản làm lại chính văn sau thẩm định; kết luận cũ vẫn thuộc bản gốc
	Recheck          *ReviewRecheck     `json:"recheck,omitempty"`           // một lần rà lại có trọng tâm sau khi làm lại chính văn; không sửa thẩm định gốc
}

// ChapterVersion là tham chiếu kiểm toán cho phiên bản chính văn, không sao chép nội dung chương hay kích hoạt đánh giá lại hiệu lực.
type ChapterVersion struct {
	Chapter       int    `json:"chapter"`
	Revision      int    `json:"revision"`
	ContentSHA256 string `json:"content_sha256"`
}

// UnverifiedChapters phân biệt việc chính văn đã làm lại với việc vấn đề gốc đã được rà lại, không dựa vào đó để tự khởi động lại thẩm định.
func (r ReviewEntry) UnverifiedChapters() []int {
	var chapters []int
	for _, version := range r.RevisedChapters {
		if r.Recheck != nil && r.Recheck.Result != nil && slices.Contains(r.Recheck.Result.Basis, version) {
			continue
		}
		chapters = append(chapters, version.Chapter)
	}
	return chapters
}

// ReviewRecheck chỉ ghi lại thay đổi chính văn do chính lần thẩm định này gây ra. Sau khi Result ghi đĩa thì không tự thẩm định lại hay xếp hàng nữa.
type ReviewRecheck struct {
	Chapters []int                `json:"chapters"`
	Result   *ReviewRecheckResult `json:"result,omitempty"`
}

type ReviewRecheckResult struct {
	Summary          string                  `json:"summary"`
	UnresolvedIssues []UnresolvedReviewIssue `json:"unresolved_issues"`
	Basis            []ChapterVersion        `json:"basis,omitempty"` // phiên bản chương đã sửa lúc rà lại, lưu tách với Basis của thẩm định gốc
}

type UnresolvedReviewIssue struct {
	Issue    int    `json:"issue"` // số thứ tự trong issues của thẩm định gốc, bắt đầu từ 1
	Evidence string `json:"evidence"`
}

// RecheckIssue xét vấn đề gốc có thuộc phạm vi rà lại của lần làm lại chính văn này không.
func (r *ReviewEntry) RecheckIssue(number int) bool {
	if r.Recheck == nil || number < 1 || number > len(r.Issues) {
		return false
	}
	issue := r.Issues[number-1]
	if !issue.RequiresChange {
		return false
	}
	for _, ch := range issue.Chapters {
		if slices.Contains(r.Recheck.Chapters, ch) {
			return true
		}
	}
	return false
}

// CriticalCount trả về số lượng vấn đề cấp độ critical.
func (r *ReviewEntry) CriticalCount() int {
	n := 0
	for _, issue := range r.Issues {
		if issue.Severity == "critical" {
			n++
		}
	}
	return n
}

// ErrorCount trả về số lượng vấn đề cấp độ error.
func (r *ReviewEntry) ErrorCount() int {
	n := 0
	for _, issue := range r.Issues {
		if issue.Severity == "error" {
			n++
		}
	}
	return n
}

// Dimension trả về điểm của chiều chỉ định; trả về nil nếu không tồn tại.
func (r *ReviewEntry) Dimension(name string) *DimensionScore {
	if r == nil {
		return nil
	}
	for i := range r.Dimensions {
		if r.Dimensions[i].Dimension == name {
			return &r.Dimensions[i]
		}
	}
	return nil
}
