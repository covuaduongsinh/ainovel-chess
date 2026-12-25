package tools

import (
	"fmt"

	"github.com/voocel/ainovel-cli/internal/chapterfacts"
	"github.com/voocel/ainovel-cli/internal/errs"
)

// validateCommitArgs kiểm tra toàn bộ tải ngữ nghĩa mô hình nộp trước khi tạo PendingCommit.
// Lỗi được trả thẳng cho mô hình sửa; không tạo trạng thái bán thành phẩm, cũng không đoán giá trị thiếu.
func (t *CommitChapterTool) validateCommitArgs(a commitArgs) error {
	if err := chapterfacts.Validate(a.ChapterFacts); err != nil {
		return fmt.Errorf("%v: %w", err, errs.ErrToolArgs)
	}

	if len(a.ForeshadowUpdates) > 0 {
		ledger, err := t.store.World.LoadForeshadowLedger()
		if err != nil {
			return fmt.Errorf("load foreshadow ledger: %w: %w", errs.ErrStoreRead, err)
		}
		// Sổ cái là phép chiếu toàn sách, còn Projector phát lại bản ghi chương theo thứ tự chương. Khi viết lại chương đầu, trong sổ
		// còn nằm các phục bút mà chương sau mới cài; cho chúng đi qua thì kiểm tra trước commit ngược với kết luận phát lại,
		// mô hình không có cách sửa và hàng viết lại bị khóa chết. Vì vậy luôn lấy "chương này nhìn thấy được" làm chuẩn.
		plantedAt := make(map[string]int, len(ledger))
		for _, entry := range ledger {
			plantedAt[entry.ID] = entry.PlantedAt
		}
		declared := make(map[string]struct{}, len(a.ForeshadowUpdates))
		for i, update := range a.ForeshadowUpdates {
			switch update.Action {
			case "plant":
				declared[update.ID] = struct{}{}
			case "advance", "resolve":
				if _, ok := declared[update.ID]; ok {
					continue
				}
				at, known := plantedAt[update.ID]
				if !known {
					return fmt.Errorf("foreshadow_updates[%d] references unknown id %q: %w", i, update.ID, errs.ErrToolPrecondition)
				}
				if at > a.Chapter {
					return fmt.Errorf("foreshadow_updates[%d] phục bút %q được cài ở chương %d, không thể thúc đẩy hoặc thu hồi ở chương %d: %w",
						i, update.ID, at, a.Chapter, errs.ErrToolPrecondition)
				}
			}
		}
	}
	return nil
}
