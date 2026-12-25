package host

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/host/imp"
	"github.com/voocel/ainovel-cli/internal/store"
)

// newFlagTestHost tao mot Host toi thieu, du de dieu khien may trang thai co cocreating va guard dong thoi.
// emitEvent dùng kênh không chặn, chỉ cần đệm events, không cần observer.
// Nhánh đang chạy của PauseForCoCreate sẽ gọi Abort của Engine (dùng lại đường tạm dừng Esc đã kiểm chứng),
// không test đơn vị ở đây; chỗ này chỉ phủ trạng thái không chạy và logic cờ/guard.
func newFlagTestHost(lc lifecycle, cocreating bool) *Host {
	return &Host{
		lifecycle:  lc,
		cocreating: cocreating,
		engine:     &engine{}, // acquireExclusive kiểm tra engine.isRunning() (cổng chặn trong cửa sổ đang dừng)
		events:     make(chan Event, 16),
	}
}

func TestPauseForCoCreate_NonRunningSetsFlag(t *testing.T) {
	h := newFlagTestHost(lifecycleIdle, false)
	if !h.PauseForCoCreate() {
		t.Fatal("Trang thai idle nen cho phep vao dong sang tao giai doan")
	}
	if !h.cocreating {
		t.Error("Sau khi vao, cocreating nen la true")
	}
	if h.lifecycle != lifecycleIdle {
		t.Errorf("Vao khi khong chay khong nen thay doi lifecycle, got %s", h.lifecycle)
	}
}

func TestPauseForCoCreate_RejectsCompleted(t *testing.T) {
	h := newFlagTestHost(lifecycleCompleted, false)
	if h.PauseForCoCreate() {
		t.Error("Sau khi ca cuon sach hoan thanh khong nen cho phep vao dong sang tao giai doan")
	}
	if h.cocreating {
		t.Error("Sau khi tu choi khong nen dat cocreating")
	}
}

func TestPauseForCoCreate_RejectsReentrant(t *testing.T) {
	h := newFlagTestHost(lifecyclePaused, true)
	if h.PauseForCoCreate() {
		t.Error("Da trong dong sang tao nen tu choi tai nhap")
	}
}

func TestCancelCoCreate_ClearsFlag(t *testing.T) {
	h := newFlagTestHost(lifecyclePaused, true)
	h.CancelCoCreate()
	if h.cocreating {
		t.Error("Sau khi huy, cocreating nen duoc xoa")
	}
	if h.lifecycle != lifecyclePaused {
		t.Errorf("Huy khong nen thay doi lifecycle, got %s", h.lifecycle)
	}
}

func TestCancelCoCreate_NoopWhenNotCocreating(t *testing.T) {
	h := newFlagTestHost(lifecycleRunning, false)
	h.CancelCoCreate() // Khong nen panic, khong nen thay doi trang thai
	if h.cocreating || h.lifecycle != lifecycleRunning {
		t.Error("CancelCoCreate khi khong trong dong sang tao nen la no-op")
	}
}

func TestResumeFromCoCreate_RejectsEmptyDraft(t *testing.T) {
	h := newFlagTestHost(lifecyclePaused, true)
	if err := h.ResumeFromCoCreate("   "); err == nil {
		t.Fatal("Draft rong nen bao loi")
	}
	if !h.cocreating {
		t.Error("Draft rong tra ve truoc khi xoa co, cocreating nen giu true")
	}
}

func TestResumeFromCoCreate_RejectsWhenNotCocreating(t *testing.T) {
	h := newFlagTestHost(lifecyclePaused, false)
	err := h.ResumeFromCoCreate("## Hướng đi tiếp theo\n- Bước vào tập 2")
	if err == nil || !strings.Contains(err.Error(), "not in co-create") {
		t.Fatalf("Khi khong trong dong sang tao nen bao not in co-create, got %v", err)
	}
}

func TestAcquireExclusive(t *testing.T) {
	cases := []struct {
		name       string
		lc         lifecycle
		cocreating bool
		exclusive  string
		wantErr    string // Rong = ky vong cho phep
	}{
		{"running", lifecycleRunning, false, "", "đang chạy"},
		{"cocreating", lifecyclePaused, true, "", "đồng sáng tác giai đoạn"},
		{"busy", lifecycleIdle, false, "nhập tiểu thuyết", "hãy hoàn tất"},
		{"idle free", lifecycleIdle, false, "", ""},
		{"paused free", lifecyclePaused, false, "", ""},
	}
	// Cửa sổ dừng của Abort: lifecycle đã là paused nhưng goroutine engine chưa thoát hẳn, vẫn phải từ chối —
	// nếu không việc nhập sẽ ghi đồng thời cùng store với phần dọn dẹp của engine.
	drain := newFlagTestHost(lifecyclePaused, false)
	drain.engine.running = true
	if err := drain.acquireExclusive("nhập tiểu thuyết"); err == nil {
		t.Fatal("Trong lúc engine rút cạn phải từ chối tác vụ độc quyền")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newFlagTestHost(c.lc, c.cocreating)
			h.exclusive = c.exclusive
			err := h.acquireExclusive("nhập tiểu thuyết")
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("Nen cho phep, got %v", err)
				}
				if h.exclusive != "nhập tiểu thuyết" {
					t.Fatalf("Cho qua thì phải ghi nhận chiếm dụng, got %q", h.exclusive)
				}
				h.releaseExclusive()
				if h.exclusive != "" {
					t.Fatalf("Nhả xong thì chiếm dụng phải rỗng, got %q", h.exclusive)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("Nen chua %q, got %v", c.wantErr, err)
			}
			if !strings.Contains(err.Error(), "nhập tiểu thuyết") {
				t.Errorf("Thong bao loi nen chua action %q, got %v", "nhập tiểu thuyết", err)
			}
		})
	}
}

// TestExclusiveBlocksCreationEntries canh giữ #2: khi tác vụ nền độc quyền (nhập/mô phỏng) đang chạy,
// không chỉ tác vụ nền thứ hai bị chặn mà các lối vào ghi sáng tác (Continue/Resume) và tác vụ nền mới cũng phải bị chặn,
// nếu không Continue sẽ để Arbiter đổi trạng thái trước khi engine bị cổng chặn, và Resume/next có thể cho engine chạy chen.
func TestExclusiveBlocksCreationEntries(t *testing.T) {
	h := newFlagTestHost(lifecycleIdle, false)
	h.exclusive = "nhập tiểu thuyết"
	if _, err := h.ImportFrom(context.Background(), imp.Options{}); err == nil {
		t.Error("Trong lúc có tác vụ độc quyền ImportFrom phải bị từ chối")
	}
	if err := h.Continue("tiep tuc viet"); err == nil {
		t.Error("Trong lúc có tác vụ độc quyền Continue phải bị từ chối (phải chặn trước phán định của Arbiter)")
	}
	if _, err := h.Resume(); err == nil {
		t.Error("Trong lúc có tác vụ độc quyền Resume phải bị từ chối")
	}
}

// TestStageCoCreate_OccupancyBlocksConcurrentEntries kiem tra tat ca diem vao doc quyen trong cua so dong sang tao deu bi chan:
// import/start/resume/continue trong khi cocreating deu nen bi tu choi, bu vao khe chi kiem tra ==running trong khi paused.
func TestStageCoCreate_OccupancyBlocksConcurrentEntries(t *testing.T) {
	h := newFlagTestHost(lifecycleIdle, false)
	if !h.PauseForCoCreate() {
		t.Fatal("Vao dong sang tao giai doan that bai")
	}

	if _, err := h.ImportFrom(context.Background(), imp.Options{}); err == nil {
		t.Error("ImportFrom trong cua so dong sang tao nen bi tu choi")
	}
	if err := h.StartPrepared("viet mot cau chuyen moi"); err == nil {
		t.Error("StartPrepared trong cua so dong sang tao nen bi tu choi")
	}
	if _, err := h.Resume(); err == nil {
		t.Error("Resume trong cua so dong sang tao nen bi tu choi")
	}
	if err := h.Continue("tiep tuc viet"); err == nil {
		t.Error("Continue trong cua so dong sang tao nen bi tu choi")
	}

	// Thoát đồng sáng tác thì gỡ chiếm dụng (ở đây đi đường Cancel; đường can thiệp của Resume thuộc kiểm chứng tích hợp)
	h.CancelCoCreate()
	if h.cocreating {
		t.Fatal("Sau khi thoat co chiem dung nen duoc giai phong")
	}
}

func TestBuildStoryStateSummary_NilStore(t *testing.T) {
	if got := buildStoryStateSummary(nil); got != "" {
		t.Errorf("nil store nen tra ve chuoi rong, got %q", got)
	}
}

func TestBuildStoryStateSummary_Populated(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(100); err != nil {
		t.Fatal(err)
	}
	if err := st.Book.Save(domain.BookMetadata{Title: "Bài thơ bóng tối", Synopsis: "Cậu thiếu niên truy tìm chiếc bóng thất lạc."}); err != nil {
		t.Fatal(err)
	}
	p, _ := st.Progress.Load()
	p.CompletedChapters = []int{1, 2, 3}
	p.TotalWordCount = 12000
	if err := st.Progress.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := st.Outline.SaveCompass(domain.StoryCompass{
		EndingDirection: "Nhân vật chính leo đến đỉnh tuyệt đối",
		OpenThreads:     []string{"Mối thù huyết môn phái chưa trả"},
		EstimatedScale:  "Dự kiến 4-6 tập",
	}); err != nil {
		t.Fatal(err)
	}

	got := buildStoryStateSummary(st)
	for _, want := range []string{"Bài thơ bóng tối", "đã hoàn thành 3 chương", "chương tiếp theo là chương 4", "Nhân vật chính leo đến đỉnh tuyệt đối", "Mối thù huyết môn phái chưa trả", "Dự kiến 4-6 tập"} {
		if !strings.Contains(got, want) {
			t.Errorf("Tom tat nen chua %q, thuc te:\n%s", want, got)
		}
	}
}

func TestBuildStoryStateSummaryUsesDynamicPlanningWording(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(66); err != nil {
		t.Fatal(err)
	}
	if err := st.Outline.SaveLayeredOutline([]domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Một"}, {Title: "Hai"}}},
			{Index: 2, EstimatedChapters: 64},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	p, err := st.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	p.Layered = true
	if err := st.Progress.Save(p); err != nil {
		t.Fatal(err)
	}

	got := buildStoryStateSummary(st)
	if !strings.Contains(got, "hiện đã chi tiết hóa 2 chương（về sau hoạch định động theo cung）") {
		t.Fatalf("Sai cách tính trong tóm tắt hoạch định động:\n%s", got)
	}
	if strings.Contains(got, "66") || strings.Contains(got, "kế hoạch 2 chương") {
		t.Fatalf("Tóm tắt hoạch định động không được ám chỉ tổng số chương cố định:\n%s", got)
	}
}

// Nhập thất bại để lại vùng làm việc rồi mở sách mới: phải báo nguyên nhân thật trước khi đặt lại tiến độ và phán định khởi động,
// chứ không phải tốn một lần gọi mô hình, đổi trạng thái rồi mới báo "Engine đang chạy".
func TestStartPreparedRefusesUnfinishedImportFirst(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(st.Dir(), "meta", "import"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := newFlagTestHost(lifecycleIdle, false)
	h.store = st

	err := h.StartPrepared("viết một câu chuyện mới")
	if err == nil || !strings.Contains(err.Error(), "nhập") {
		t.Fatalf("Phải báo lần nhập chưa hoàn tất, got %v", err)
	}
	if progress, err := st.Progress.Load(); err != nil || progress != nil {
		t.Fatalf("Trước khi bị từ chối không được khởi tạo tiến độ: progress=%+v err=%v", progress, err)
	}
}

// TestStartingBlocksCreationEntries: trong cửa sổ khởi động lạnh lifecycle vẫn là idle, cờ starting phải tự nó
// chặn mọi lối vào ghi sáng tác, nếu không bấm "Bắt đầu" hai lần sẽ khởi động trùng.
func TestStartingBlocksCreationEntries(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	h := newFlagTestHost(lifecycleIdle, false)
	h.store = st
	h.starting = true
	if err := h.StartPrepared("viết một câu chuyện mới"); err == nil {
		t.Error("Đang khởi động thì StartPrepared phải bị từ chối")
	}
	if !h.starting {
		t.Error("Lần khởi động bị từ chối không được gỡ cờ starting của lần đang chạy")
	}
	if _, err := h.Resume(); err == nil {
		t.Error("Đang khởi động thì Resume phải bị từ chối")
	}
	if err := h.Continue("viết tiếp"); err == nil {
		t.Error("Đang khởi động thì Continue phải bị từ chối")
	}
	if err := h.acquireExclusive("làm truyện tranh"); err == nil {
		t.Error("Đang khởi động thì tác vụ độc quyền phải bị từ chối")
	}
	if progress, _ := st.Progress.Load(); progress != nil {
		t.Errorf("Lần khởi động bị từ chối không được khởi tạo tiến độ: %+v", progress)
	}
}
