package tools

import (
	"fmt"
	"slices"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/store"
)

// ReopenBook mở lại sách đã hoàn kết vào trạng thái viết lại, do Engine gọi tại ranh giới hành động can thiệp.
// Sau khi hoàn thành, completePhaseGate chặn cứng mọi phân công subagent, người dùng không thể trả lại chương đã viết.
// Hàm này không đi qua subagent, gọi được ở giai đoạn complete: chuyển nguyên tử phase về writing, đưa chương đích vào
// chương đích vào PendingRewrites, flow=rewriting, sau đó Flow Router theo hàng đợi trả lại sẵn có phân writer viết lại từng chương,
// hàng đợi rút xong, hoàn tất một lần rà soát và dựng lại tổng hợp bị ảnh hưởng thì tự kết thúc lại.
func ReopenBook(s *store.Store, chapters []int, reason string) error {
	if len(chapters) == 0 {
		return fmt.Errorf("chapters không được để trống, cần chỉ rõ các chương cần trả lại: %w", errs.ErrToolArgs)
	}

	progress, err := s.Progress.Load()
	if err != nil {
		return fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, err)
	}
	if progress == nil {
		return fmt.Errorf("progress chưa được khởi tạo: %w", errs.ErrToolPrecondition)
	}
	// Chỉ có thể trả lại chương đã viết; số chương không nằm trong tập đã hoàn thành thuộc tiếp tục viết/vượt giới hạn, từ chối rõ ràng hướng dẫn người dùng đi điều chỉnh dung lượng.
	var invalid []int
	for _, ch := range chapters {
		if !slices.Contains(progress.CompletedChapters, ch) {
			invalid = append(invalid, ch)
		}
	}
	if len(invalid) > 0 {
		return fmt.Errorf("chương %v chưa viết xong, reopen chỉ có thể trả lại chương đã hoàn thành (thêm/mở rộng tình tiết hãy dùng điều chỉnh dung lượng): %w", invalid, errs.ErrToolPrecondition)
	}

	// Kiểm tra tiền điều kiện phase trong store.Reopen (chỉ complete mới có thể gọi).
	if err := s.Progress.Reopen(chapters, reason); err != nil {
		return fmt.Errorf("reopen: %w: %w", errs.ErrStoreWrite, err)
	}

	// checkpoint: đối xứng với complete_book (GlobalScope + meta/progress.json).
	if _, err := s.Checkpoints.AppendArtifact(domain.GlobalScope(), "reopen", "meta/progress.json"); err != nil {
		return fmt.Errorf("checkpoint reopen: %w: %w", errs.ErrStoreWrite, err)
	}
	return nil
}
