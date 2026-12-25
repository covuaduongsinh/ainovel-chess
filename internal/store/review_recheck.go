package store

import (
	"cmp"
	"slices"

	"github.com/voocel/ainovel-cli/internal/domain"
)

// QueueReviewRecheck đăng ký việc làm lại chính văn trước khi ghi đè bản cuối. Đổi tiêu đề không gọi phương thức này; các sửa đổi
// hàng loạt của cùng một thẩm định gốc gộp thành một lần rà lại, thẩm định đã có kết quả không tự khởi động vòng lặp lại vì sửa thêm về sau.
func (s *WorldStore) QueueReviewRecheck(chapter int) error {
	reviews, err := s.LoadReviewsAffectingChapter(chapter)
	if err != nil {
		return err
	}
	for _, review := range reviews {
		if review.Recheck != nil && (review.Recheck.Result != nil || slices.Contains(review.Recheck.Chapters, chapter)) {
			continue
		}
		requested := false
		for _, issue := range review.Issues {
			if issue.RequiresChange && slices.Contains(issue.Chapters, chapter) {
				requested = true
				break
			}
		}
		if !requested {
			continue
		}
		if review.Recheck == nil {
			review.Recheck = &domain.ReviewRecheck{}
		}
		review.Recheck.Chapters = append(review.Recheck.Chapters, chapter)
		slices.Sort(review.Recheck.Chapters)
		if err := s.SaveReview(review); err != nil {
			return err
		}
	}
	return nil
}

// LoadPendingReviewRecheck chỉ đọc siêu dữ liệu thẩm định đã lưu bền, không đọc lại chính văn toàn sách.
func (s *WorldStore) LoadPendingReviewRecheck() (*domain.ReviewEntry, error) {
	reviews, err := s.LoadReviews()
	if err != nil {
		return nil, err
	}
	slices.SortFunc(reviews, func(a, b domain.ReviewEntry) int {
		if a.Chapter != b.Chapter {
			return a.Chapter - b.Chapter
		}
		return cmp.Compare(a.Scope, b.Scope)
	})
	for i := range reviews {
		r := &reviews[i]
		if r.Recheck != nil && r.Recheck.Result == nil {
			return r, nil
		}
	}
	return nil, nil
}
