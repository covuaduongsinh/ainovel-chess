package tools

import (
	"fmt"

	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/store"
)

// requireAggregateTarget ràng buộc việc ghi mới dữ liệu tổng hợp của Editor vào đúng hiện vật còn thiếu duy nhất của Router.
// Mục tiêu được suy ra hoàn toàn từ các sự kiện đã ghi đĩa, không dựa vào lời giao việc và không tin số chương/tập/cung do mô hình tự điền;
// việc kết thúc lũy đẳng cho nội dung giống hệt đã ghi đĩa được từng công cụ nhận diện trước khi gọi hàm này.
func requireAggregateTarget(st *store.Store, kind flow.AggregateKind, volume, arc, endChapter int) error {
	state, err := flow.LoadState(st)
	if err != nil {
		return fmt.Errorf("load aggregate state: %w: %w", errs.ErrStoreRead, err)
	}
	if state.ReviewRecheck != nil {
		return fmt.Errorf("phải hoàn tất rà soát lại phần viết lại chính văn hiện tại trước: %w", errs.ErrToolPrecondition)
	}
	due := state.AggregateRefresh
	if due == nil {
		return fmt.Errorf("hiện không có hiện vật %s nào cần xử lý: %w", kind, errs.ErrToolPrecondition)
	}
	targetMismatch := due.Kind != kind
	switch kind {
	case flow.AggregateArcReview, flow.AggregateArcSummary:
		targetMismatch = targetMismatch || due.Volume != volume || due.Arc != arc
	case flow.AggregateVolumeSummary:
		targetMismatch = targetMismatch || due.Volume != volume
	case flow.AggregateGlobalReview:
		// Đánh giá toàn cục không có tọa độ tập/cung, chỉ định vị bằng kind và chương cuối.
	}
	endMismatch := endChapter > 0 && due.EndChapter != endChapter
	if targetMismatch || endMismatch {
		return fmt.Errorf(
			"mục tiêu ghi tổng hợp không khớp: hiện phải xử lý kind=%s volume=%d arc=%d end_chapter=%d, nhận được kind=%s volume=%d arc=%d end_chapter=%d: %w",
			due.Kind, due.Volume, due.Arc, due.EndChapter,
			kind, volume, arc, endChapter, errs.ErrToolConflict,
		)
	}
	return nil
}
