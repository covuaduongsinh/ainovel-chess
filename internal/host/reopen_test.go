package host

import (
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

// TestHostReopen canh giữ lối mở lại cấp người dùng /reopen: hoàn kết là quyết định nặng, mở lại chỉ do người dùng
// chủ động — chưa hoàn kết thì từ chối, đang chạy thì từ chối; mở lại thành công thì lùi phase về writing, hướng viết tiếp kèm theo được ghi thành
// can thiệp chờ xử lý (PendingSteer), khi khôi phục sẽ qua Arbiter phán định rồi tiêm vào trước khi chạy tiếp.
func TestHostReopen(t *testing.T) {
	st := storepkg.NewStore(t.TempDir())
	h := &Host{store: st, events: make(chan Event, 8)}

	if err := st.Progress.Init(2); err != nil {
		t.Fatal(err)
	}
	if err := h.Reopen(""); err == nil {
		t.Fatal("Sách chưa hoàn kết phải từ chối mở lại")
	}

	_ = st.Progress.UpdatePhase(domain.PhaseWriting)
	if err := st.Progress.MarkComplete(); err != nil {
		t.Fatal(err)
	}
	if err := h.Reopen("Mở tập mới với đại hạn tám mươi năm"); err != nil {
		t.Fatalf("Mở lại sách đã hoàn kết phải thành công: %v", err)
	}
	p, _ := st.Progress.Load()
	if p.Phase != domain.PhaseWriting {
		t.Fatalf("Sau khi mở lại phase phải là writing, got %s", p.Phase)
	}
	if len(p.PendingRewrites) != 0 || p.ReopenedFromComplete {
		t.Fatalf("Mở lại để viết tiếp không được mang ngữ nghĩa làm lại: %+v", p)
	}
	// Bộ đếm mở lại phải ghi đĩa: digest của progress khi hoàn kết lại mới khác lần trước — checkpoint cùng digest
	// bị khử trùng idempotent, hoàn kết lại giống hệt từng byte thì không có checkpoint mới, StopGuard sẽ phán nhầm lần hoàn thành thành công là chạy không rồi kết thúc.
	if p.ReopenCount != 1 {
		t.Fatalf("Bộ đếm mở lại phải là 1, got %d", p.ReopenCount)
	}
	meta, _ := st.RunMeta.Load()
	if meta == nil || !strings.Contains(meta.PendingSteer, "đại hạn tám mươi năm") {
		t.Fatalf("Hướng viết tiếp phải được ghi thành can thiệp chờ xử lý, got %+v", meta)
	}

	running := &Host{store: st, lifecycle: lifecycleRunning, events: make(chan Event, 1)}
	if err := running.Reopen(""); err == nil {
		t.Fatal("Engine đang chạy phải từ chối mở lại")
	}
}
