package userrules

import (
	"context"
	"testing"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/rules"
	"github.com/voocel/ainovel-cli/internal/store"
)

// Mô hình nil + thư mục quy tắc rỗng: chuẩn hóa toàn bộ giáng cấp, nhưng ảnh chụp vẫn có thể tạo ra (system_defaults đảm bảo) và lưu xuống đĩa.
// Hai thư mục của LoadOptions{} là chuỗi rỗng, RawFileSources trả về nil, kiểm tra không chạm vào đĩa thật.
func newDegradedService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st := store.NewStore(t.TempDir())
	return NewService(st, nil, rules.LoadOptions{}), st
}

func TestService_Build_DegradesButPersists(t *testing.T) {
	svc, st := newDegradedService(t)

	snap, err := svc.Build(t.Context(), "mỗi chương 1200 chữ, nhân vật chính bình tĩnh kiềm chế")
	if err != nil {
		t.Fatalf("Build không nên báo lỗi (giáng cấp chứ không chặn): %v", err)
	}
	if snap.Status != rules.StatusDegraded {
		t.Fatalf("không có mô hình nên giáng cấp, status=%q", snap.Status)
	}
	// system_defaults luôn đảm bảo đường đáy cơ học.
	if len(snap.Structured.FatigueWords) == 0 || len(snap.Structured.ForbiddenPhrases) == 0 {
		t.Fatalf("nên giữ đường đáy cơ học system_defaults, got %+v", snap.Structured)
	}
	// startup prompt giáng cấp thành raw preferences, văn bản gốc không mất.
	if snap.Preferences == "" {
		t.Fatal("giáng cấp nên ghi văn bản gốc startup prompt vào preferences")
	}

	// Đã lưu xuống đĩa: GetOrBuild đọc lại cùng bản chứ không tạo lại.
	reloaded, err := st.UserRules.Load()
	if err != nil || reloaded == nil {
		t.Fatalf("ảnh chụp nên đã được lưu: err=%v snap=%v", err, reloaded)
	}
	if reloaded.Preferences != snap.Preferences {
		t.Fatal("nội dung lưu không nhất quán với kết quả trả về")
	}
}

func TestService_GetOrBuildInitializesMissingSnapshot(t *testing.T) {
	svc, st := newDegradedService(t)

	if cur, _ := st.UserRules.Load(); cur != nil {
		t.Fatal("ban đầu không nên có ảnh chụp")
	}
	snap, err := svc.GetOrBuild(t.Context())
	if err != nil {
		t.Fatalf("GetOrBuild không nên báo lỗi: %v", err)
	}
	if len(snap.Structured.FatigueWords) == 0 {
		t.Fatal("khởi tạo lười biếng nên chứa system_defaults")
	}
	if cur, _ := st.UserRules.Load(); cur == nil {
		t.Fatal("GetOrBuild nên đồng thời lưu xuống đĩa")
	}
}

func TestService_AddRuntimeRule_PersistsAndReturnsCandidate(t *testing.T) {
	svc, st := newDegradedService(t)

	const text = "ít dùng ẩn dụ sau này"
	merged, cand, err := svc.AddRuntimeRule(t.Context(), text)
	if err != nil {
		t.Fatalf("AddRuntimeRule không nên báo lỗi: %v", err)
	}
	// Ứng viên dùng để phản hồi lại: không có mô hình thì giáng cấp, văn bản gốc vào preferences.
	if !cand.Degraded {
		t.Fatal("không có mô hình, ứng viên lần này nên giáng cấp")
	}
	if cand.Preferences != text {
		t.Fatalf("ứng viên nên giữ văn bản gốc, got %q", cand.Preferences)
	}
	// Ảnh chụp sau khi chồng chứa mục đó và đã được lưu.
	if merged.Preferences == "" {
		t.Fatal("preferences sau khi chồng không nên rỗng")
	}
	reloaded, err := st.UserRules.Load()
	if err != nil || reloaded == nil {
		t.Fatalf("sau khi chồng nên lưu xuống đĩa: err=%v", err)
	}
	if reloaded.Status != rules.StatusDegraded {
		t.Fatalf("chứa nguồn giáng cấp, status nên là degraded, got %q", reloaded.Status)
	}
}

// alwaysRetryableModel luôn trả lỗi retryable: llmretry sẽ lùi dần rồi thử lại mãi,
// chỉ context mới kết thúc được — đúng dạng treo của issue #125.
type alwaysRetryableModel struct{ scriptedModel }

func (m *alwaysRetryableModel) Generate(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	m.calls++
	return nil, retryableTestError{}
}

// Hồi quy issue #125: khi provider liên tục bị giới hạn tốc độ/không khả dụng, Build phải được context kết thúc và giáng cấp,
// không được thử lại vô hạn làm treo luồng mở sách.
func TestService_BuildStopsAtContextDeadline(t *testing.T) {
	st := store.NewStore(t.TempDir())
	svc := NewService(st, &alwaysRetryableModel{}, rules.LoadOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	type result struct {
		snap *rules.Snapshot
		err  error
	}
	done := make(chan result, 1)
	go func() {
		snap, err := svc.Build(ctx, "mỗi chương 1200 chữ, nhân vật chính bình tĩnh kiềm chế")
		done <- result{snap, err}
	}()

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("quá thời gian phải giáng cấp chứ không chặn mở sách: %v", got.err)
		}
		if got.snap.Status != rules.StatusDegraded {
			t.Fatalf("chuẩn hóa quá thời gian phải giáng cấp, status=%q", got.snap.Status)
		}
		if got.snap.Preferences == "" {
			t.Fatal("giáng cấp phải giữ nguyên văn prompt khởi động")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Build không bị context ràng buộc, đã treo (issue #125)")
	}
}
