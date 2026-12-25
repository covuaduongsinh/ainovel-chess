package tui

import (
	"errors"
	"testing"

	"github.com/charmbracelet/bubbles/textarea"
)

func TestBootstrapExistingBookFailureStaysInWorkbench(t *testing.T) {
	m := Model{mode: modeNew, textarea: textarea.New()}
	next, cmd, handled := m.handleRuntimeMsg(bootstrapMsg{existing: true, err: errors.New("di trú thất bại")})
	if !handled || cmd == nil {
		t.Fatal("khôi phục sách đã có thất bại vẫn phải làm mới bàn làm việc")
	}
	got := next.(Model)
	if got.mode != modeRunning {
		t.Fatalf("khôi phục sách đã có thất bại phải ở lại bàn làm việc, được mode=%v", got.mode)
	}
	if got.err == nil || got.err.Error() != "di trú thất bại" {
		t.Fatalf("bàn làm việc phải hiển thị lỗi gốc, được %v", got.err)
	}
}

// TestBootstrapCompletedBookLandsOnDoneWorkbench giữ điểm đáp khởi động của sách đã hoàn thành: resumeLabel trả nhãn rỗng
// cho complete, hành vi cũ rơi về trang chào — trang chào không nhắc gì tới sách đã có, người dùng tưởng sách mất,
// và chỗ tự nhiên cho /reopen, /export, nhập yêu cầu làm lại đều ở bàn làm việc trạng thái hoàn thành.
func TestBootstrapCompletedBookLandsOnDoneWorkbench(t *testing.T) {
	m := Model{mode: modeNew, textarea: textarea.New()}
	next, cmd, handled := m.handleRuntimeMsg(bootstrapMsg{completed: true})
	if !handled || cmd == nil {
		t.Fatal("completed bootstrap phải được xử lý và trả lệnh")
	}
	got := next.(Model)
	if got.mode != modeDone {
		t.Fatalf("sách đã hoàn thành phải đáp xuống bàn làm việc trạng thái hoàn thành, được mode=%v", got.mode)
	}
	if got.textarea.Placeholder != donePlaceholder {
		t.Fatalf("phải đưa hướng dẫn trạng thái hoàn thành (kèm /reopen), được %q", got.textarea.Placeholder)
	}

	// Đã ở bàn làm việc (như kết thúc trong phiên rồi nhận thêm bootstrap) thì không được chuyển trạng thái lại.
	m = Model{mode: modeRunning, textarea: textarea.New()}
	next, _, _ = m.handleRuntimeMsg(bootstrapMsg{completed: true})
	if next.(Model).mode != modeRunning {
		t.Fatal("không ở trang chào thì completed bootstrap không được chuyển trạng thái")
	}
}
