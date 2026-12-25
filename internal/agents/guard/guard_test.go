package guard

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("init store: %v", err)
	}
	return s
}

// TestSubAgentGuard_HardStopReasonEscalatesImmediately kiểm chứng: khi model trả về
// từ chối phía provider không khôi phục được như safety / content_filter, StopGuard của subagent
// phải Escalate ngay chứ không tiêm thông điệp thúc giục.
//
// Bối cảnh lịch sử: thực đo hy3-preview:free khi viết chương 2 từ chối liên tiếp 8 lần stop_reason='safety';
// logic cũ tiêm lặp "phải commit", model vẫn safety, dồn 3 lần block mới escalate,
// rồi Engine chạy lại writer tổng 3 lần. Mỗi lần là một SubAgent mới → toàn bộ
// tiền tố cache khởi động lạnh. Sau khi sửa, safety lần đầu escalate ngay, Engine tạm dừng luôn như lỗi không khôi phục được.
//
// Lưu ý chỉ test safety / content_filter: StopReasonError / StopReasonAborted đi
// nhánh kết thúc run thẳng trong loop.go của agentcore, không hề gọi StopGuard, liệt kê vào chỉ
// thêm mã chết.
func TestSubAgentGuard_HardStopReasonEscalatesImmediately(t *testing.T) {
	cases := []agentcore.StopReason{
		agentcore.StopReason("safety"),
		agentcore.StopReason("content_filter"),
	}
	for _, sr := range cases {
		t.Run(string(sr), func(t *testing.T) {
			s := newTestStore(t)
			guard := NewWriterStopGuard(s, nil)
			info := agentcore.StopInfo{
				TurnIndex: 1,
				Message:   agentcore.Message{StopReason: sr},
			}
			d := guard(context.Background(), info)
			if !d.Escalate {
				t.Fatalf("stop_reason=%q must escalate immediately, got %#v", sr, d)
			}
			if d.InjectMessage != "" {
				t.Fatalf("stop_reason=%q must not inject any message, got %q", sr, d.InjectMessage)
			}
		})
	}
}

// TestSubAgentGuard_NormalStopStillBlocks bảo đảm việc chặn với stop_reason bình thường
// không bị đường tắt lỗi cứng ảnh hưởng — LLM tự dừng mà chưa commit thì vẫn phải thúc.
func TestSubAgentGuard_NormalStopStillBlocks(t *testing.T) {
	s := newTestStore(t)
	guard := NewWriterStopGuard(s, nil)
	info := agentcore.StopInfo{
		TurnIndex: 1,
		Message:   agentcore.Message{StopReason: agentcore.StopReasonStop},
	}
	d := guard(context.Background(), info)
	if d.Escalate {
		t.Fatal("normal stop must not escalate on first block")
	}
	if d.Allow {
		t.Fatal("normal stop must be blocked when no commit checkpoint exists")
	}
	if d.InjectMessage == "" {
		t.Fatal("normal stop must inject a follow-up message")
	}
}

// TestSubAgentGuard_ProgressBetweenBlocksResetsCounter kiểm chứng: giữa hai lần chặn xuất hiện
// checkpoint mới (model bị thúc rồi draft lại v.v.) thì consecutive đặt lại — leo thang chỉ phạt việc chạy không
// liên tiếp không ra sản phẩm, theo ngữ nghĩa "có tiến triển thì đặt lại" (issue #75).
func TestSubAgentGuard_ProgressBetweenBlocksResetsCounter(t *testing.T) {
	s := newTestStore(t)
	guard := NewWriterStopGuard(s, nil)
	normalStop := agentcore.StopInfo{TurnIndex: 1, Message: agentcore.Message{StopReason: agentcore.StopReasonStop}}

	// Chặn → lưu bản nháp mới (có tiến triển) → chặn lại: lặp quá ngưỡng cũng không được leo thang.
	for i := 0; i < subagentMaxConsecutiveBlocks+2; i++ {
		if d := guard(context.Background(), normalStop); d.Escalate {
			t.Fatalf("escalated at block %d despite progress between blocks", i)
		}
		if _, err := s.Checkpoints.Append(domain.ChapterScope(1), "draft", "drafts/01.draft.md", fmt.Sprintf("d%d", i)); err != nil {
			t.Fatalf("append draft: %v", err)
		}
	}
	// Ngừng tiến triển: chặn chạy không liên tiếp đủ ngưỡng mới leo thang.
	for i := 0; i < subagentMaxConsecutiveBlocks; i++ {
		if d := guard(context.Background(), normalStop); d.Escalate {
			t.Fatalf("escalated too early at idle block %d", i)
		}
	}
	if d := guard(context.Background(), normalStop); !d.Escalate {
		t.Fatal("expected escalate after consecutive no-progress blocks")
	}
}

// TestWriterStopGuard_StageAwareBlockMessage kiểm chứng thông điệp thúc giục ghép theo step đã lưu:
// câu tĩnh "phải gọi commit_chapter" gây hiểu lầm cho model khi thiếu bước trước hoặc commit báo lỗi (issue #75).
func TestWriterStopGuard_StageAwareBlockMessage(t *testing.T) {
	s := newTestStore(t)
	guard := NewWriterStopGuard(s, nil)
	normalStop := agentcore.StopInfo{TurnIndex: 1, Message: agentcore.Message{StopReason: agentcore.StopReasonStop}}

	// Chưa có sản phẩm nào: phải dẫn qua toàn bộ quy trình, không thúc commit ngay.
	d := guard(context.Background(), normalStop)
	if !strings.Contains(d.InjectMessage, "draft_chapter") || !strings.Contains(d.InjectMessage, "plan_chapter") {
		t.Fatalf("no-draft message should walk through the protocol, got %q", d.InjectMessage)
	}

	// Bản nháp đã lưu: phải thúc check_consistency để thu xếp.
	if _, err := s.Checkpoints.Append(domain.ChapterScope(1), "draft", "drafts/01.draft.md", "d1"); err != nil {
		t.Fatalf("append draft: %v", err)
	}
	d = guard(context.Background(), normalStop)
	if !strings.Contains(d.InjectMessage, "check_consistency") {
		t.Fatalf("draft-only message should point to check_consistency, got %q", d.InjectMessage)
	}

	// Nháp + kiểm tra nhất quán đã xong: chỉ còn nộp, và phải chừa lối ra cho ca commit báo lỗi.
	if _, err := s.Checkpoints.Append(domain.ChapterScope(1), "consistency_check", "meta/checks/01.json", "c1"); err != nil {
		t.Fatalf("append consistency_check: %v", err)
	}
	d = guard(context.Background(), normalStop)
	if !strings.Contains(d.InjectMessage, "commit_chapter") || !strings.Contains(d.InjectMessage, "lỗi") {
		t.Fatalf("ready-to-commit message should mention commit and error handling, got %q", d.InjectMessage)
	}
}

// TestSubAgentGuard_BlockHookReceivesAgentAndReason kiểm chứng callback kiểm toán nhận đúng
// tên agent và chuỗi reason — Host dựa vào đó đưa việc chặn lên TUI.
func TestSubAgentGuard_BlockHookReceivesAgentAndReason(t *testing.T) {
	s := newTestStore(t)
	var agents, reasons []string
	guard := NewWriterStopGuard(s, func(agent, reason string, _ int32) {
		agents = append(agents, agent)
		reasons = append(reasons, reason)
	})
	normalStop := agentcore.StopInfo{TurnIndex: 1, Message: agentcore.Message{StopReason: agentcore.StopReasonStop}}

	for i := 0; i < subagentMaxConsecutiveBlocks+1; i++ {
		guard(context.Background(), normalStop)
	}
	if len(reasons) != subagentMaxConsecutiveBlocks+1 {
		t.Fatalf("hook called %d times, want %d", len(reasons), subagentMaxConsecutiveBlocks+1)
	}
	for i, agent := range agents {
		if agent != "writer" {
			t.Fatalf("hook call %d: agent = %q, want writer", i, agent)
		}
	}
	for i := 0; i < subagentMaxConsecutiveBlocks; i++ {
		if reasons[i] != "blocked" {
			t.Fatalf("reason[%d] = %q, want blocked", i, reasons[i])
		}
	}
	if last := reasons[len(reasons)-1]; last != "escalated" {
		t.Fatalf("last reason = %q, want escalated", last)
	}

	// hard_stop cũng phải báo lên.
	var hardReasons []string
	hardGuard := NewWriterStopGuard(s, func(_, reason string, _ int32) {
		hardReasons = append(hardReasons, reason)
	})
	hardGuard(context.Background(), agentcore.StopInfo{
		TurnIndex: 1,
		Message:   agentcore.Message{StopReason: agentcore.StopReason("safety")},
	})
	if len(hardReasons) != 1 || hardReasons[0] != "hard_stop" {
		t.Fatalf("hard stop hook reasons = %v, want [hard_stop]", hardReasons)
	}
}

// TestEditorStopGuard_TaskAware kiểm chứng nhận biết nhiệm vụ: khi được phân tạo tóm tắt cung, chỉ save_review (thẩm định lại)
// không tính là hoàn thành, phải sinh arc_summary mới cho qua — bịt điểm khởi đầu vòng lặp chết cung khung giữa tập (Defect C).
func TestEditorStopGuard_TaskAware(t *testing.T) {
	normalStop := agentcore.StopInfo{TurnIndex: 1, Message: agentcore.Message{StopReason: agentcore.StopReasonStop}}
	t.Run("recheck requires its own result", func(t *testing.T) {
		s := newTestStore(t)
		guard := NewEditorStopGuard(s, "kiểm tra lại đợt làm lại, gọi save_review_check", nil)
		if _, err := s.Checkpoints.Append(domain.ChapterScope(5), "review", "reviews/05.json", "d1"); err != nil {
			t.Fatal(err)
		}
		if d := guard(context.Background(), normalStop); d.Allow {
			t.Fatal("lưu lại thẩm định gốc không thay được việc kiểm tra lại có trọng tâm")
		}
		if _, err := s.Checkpoints.Append(domain.ChapterScope(5), "review_check", "reviews/05.json", "d2"); err != nil {
			t.Fatal(err)
		}
		if d := guard(context.Background(), normalStop); !d.Allow {
			t.Fatal("kiểm tra lại có trọng tâm lưu xong phải cho thoát")
		}
	})

	// Nhiệm vụ tóm tắt + chỉ lưu review → phải chặn (review không đáp ứng yêu cầu arc_summary).
	t.Run("summary task blocks on review only", func(t *testing.T) {
		s := newTestStore(t)
		guard := NewEditorStopGuard(s, "Sinh tóm tắt cung 1 của tập 5 (save_arc_summary)", nil)
		if _, err := s.Checkpoints.Append(domain.ArcScope(5, 1), "review", "reviews/v05a01.json", "d1"); err != nil {
			t.Fatalf("append review: %v", err)
		}
		if d := guard(context.Background(), normalStop); d.Allow {
			t.Fatal("summary task must NOT be satisfied by a review checkpoint")
		}
	})

	// Nhiệm vụ tóm tắt + đã lưu arc_summary → cho qua.
	t.Run("summary task allows on arc_summary", func(t *testing.T) {
		s := newTestStore(t)
		guard := NewEditorStopGuard(s, "Sinh tóm tắt cung 1 của tập 5 (save_arc_summary)", nil)
		if _, err := s.Checkpoints.Append(domain.ArcScope(5, 1), "arc_summary", "summaries/arc-v05a01.json", "d1"); err != nil {
			t.Fatalf("append arc_summary: %v", err)
		}
		if d := guard(context.Background(), normalStop); !d.Allow {
			t.Fatal("summary task must be satisfied by an arc_summary checkpoint")
		}
	})

	// Nhiệm vụ thẩm định + đã lưu review → cho qua (hành vi lỏng mặc định không đổi).
	t.Run("review task allows on review", func(t *testing.T) {
		s := newTestStore(t)
		guard := NewEditorStopGuard(s, "Thẩm định cấp cung cho cung 1 tập 5 (scope=arc)", nil)
		if _, err := s.Checkpoints.Append(domain.ArcScope(5, 1), "review", "reviews/v05a01.json", "d1"); err != nil {
			t.Fatalf("append review: %v", err)
		}
		if d := guard(context.Background(), normalStop); !d.Allow {
			t.Fatal("review task must be satisfied by a review checkpoint")
		}
	})
}
