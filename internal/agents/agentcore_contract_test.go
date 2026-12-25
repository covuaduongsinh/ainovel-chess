package agents

// Kiểm thử hợp đồng agentcore: ghim hành vi framework mà dự án phụ thuộc thành khẳng định thực thi được.
// Mỗi test ghi rõ bên phụ thuộc; phải xanh toàn bộ trước khi nâng agentcore — comment sẽ lỗi thời, test thì không.
// Tất cả chạy qua subagent.Runner.Run — kênh phân công thực tế của Engine.
//
// Các hợp đồng đã ghim:
//  1. Thoát kết thúc qua StopAfterTools/StopAfterToolResult vẫn đi qua StopGuard (StopTriggerAfterTool),
//     guard phủ quyết (InjectMessage) kéo run tiếp tục được — EditorStopGuard nhận biết nhiệm vụ trong guard/subagent_guards.go
//     dựa vào hành vi này để chặn việc thoát sớm "được phân tạo tóm tắt mà chỉ làm thẩm định".
//  2. StopReasonError / StopReasonAborted kết thúc run ngay, không chạm StopGuard —
//     vì vậy hardStopReasons trong guard/subagent_guards.go chỉ cần liệt kê safety/content_filter.
//  3. Provider từ chối (safety v.v., dừng không phải error) chạm StopGuard qua đường end_turn,
//     và info.Message.StopReason giữ nguyên giá trị gốc — việc leo thang ngay của hardStopReasons dựa vào đường này.
//  4. StopGuard trả InjectMessage thì model có thêm một lượt; trả Escalate thì kết thúc ngay,
//     và chuỗi lỗi khớp được bằng errors.Is(err, agentcore.ErrStopGuard) —
//     "không dừng được về mặt vật lý" và leo thang khi quá hạn trong guard/stop_guard.go dựa vào ngữ nghĩa này.
//  5. Lỗi của Runner.Run giữ chuỗi có kiểu: agent chưa đăng ký khớp subagent.ErrUnknownAgent —
//     isDeterministicWorkerError trong host/engine.go dựa vào phân loại này chứ không dựa vào văn bản lỗi.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/subagent"
)

// contractModel là mock model trả phản hồi định sẵn theo thứ tự lời gọi.
type contractModel struct {
	fn  func(i int, msgs []agentcore.Message) (*agentcore.LLMResponse, error)
	idx int64
}

func (m *contractModel) take(msgs []agentcore.Message) (*agentcore.LLMResponse, error) {
	i := int(atomic.AddInt64(&m.idx, 1) - 1)
	return m.fn(i, msgs)
}

func (m *contractModel) calls() int { return int(atomic.LoadInt64(&m.idx)) }

func (m *contractModel) Generate(_ context.Context, msgs []agentcore.Message, _ []agentcore.ToolSpec, _ ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	return m.take(msgs)
}

func (m *contractModel) GenerateStream(_ context.Context, msgs []agentcore.Message, _ []agentcore.ToolSpec, _ ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	resp, err := m.take(msgs)
	if err != nil {
		return nil, err
	}
	ch := make(chan agentcore.StreamEvent, 1)
	ch <- agentcore.StreamEvent{Type: agentcore.StreamEventDone, Message: resp.Message, StopReason: resp.Message.StopReason}
	close(ch)
	return ch, nil
}

func (m *contractModel) SupportsTools() bool { return true }

func assistantText(text string, stop agentcore.StopReason) agentcore.Message {
	return agentcore.Message{
		Role:       agentcore.RoleAssistant,
		Content:    []agentcore.ContentBlock{agentcore.TextBlock(text)},
		StopReason: stop,
	}
}

func assistantToolCall(name string, args string) agentcore.Message {
	return agentcore.Message{
		Role: agentcore.RoleAssistant,
		Content: []agentcore.ContentBlock{agentcore.ToolCallBlock(agentcore.ToolCall{
			ID: "tc-" + name, Name: name, Args: json.RawMessage(args),
		})},
		StopReason: agentcore.StopReasonToolUse,
	}
}

func okTool(name string) agentcore.Tool {
	return agentcore.NewFuncTool(name, "contract test tool", map[string]any{"type": "object"},
		func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`"ok"`), nil
		})
}

// runSubagent chạy một lần phân công đơn với cấu hình cho trước qua Runner.Run (kênh phân công của Engine).
// Trả về lỗi thực thi — StopGuard leo thang kết thúc sẽ lộ ra dưới dạng error (bản thân điều này cũng là hợp đồng),
// ca kỳ vọng kết thúc bình thường tự khẳng định nil.
func runSubagent(t *testing.T, cfg subagent.Config) error {
	t.Helper()
	_, err := subagent.NewRunner(cfg).Run(context.Background(), cfg.Name, "contract")
	return err
}

// Hợp đồng 1: thoát bằng công cụ kết thúc đi qua StopGuard; guard phủ quyết (InjectMessage) thì run tiếp tục.
// Bên phụ thuộc: EditorStopGuard — sau khi trúng công cụ kết thúc như save_review, guard nhận biết nhiệm vụ phải
// có cơ hội kéo lại việc thoát sớm khi "sản phẩm chưa lưu xuống".
func TestContract_TerminalToolExitConsultsStopGuard(t *testing.T) {
	var guardCalls atomic.Int32
	var trigger atomic.Value

	model := &contractModel{fn: func(i int, _ []agentcore.Message) (*agentcore.LLMResponse, error) {
		switch i {
		case 0:
			return &agentcore.LLMResponse{Message: assistantToolCall("finish", `{}`)}, nil
		default:
			// Sau khi guard phủ quyết việc thoát, model phải có thêm một lượt; lượt này kết thúc bình thường.
			return &agentcore.LLMResponse{Message: assistantText("done", agentcore.StopReasonStop)}, nil
		}
	}}

	if err := runSubagent(t, subagent.Config{
		Name:           "editorish",
		Description:    "contract",
		Model:          model,
		SystemPrompt:   "test",
		Tools:          []agentcore.Tool{okTool("finish")},
		MaxTurns:       5,
		StopAfterTools: []string{"finish"},
		StopGuardFactory: func(_, _ string) agentcore.StopGuard {
			return func(_ context.Context, info agentcore.StopInfo) agentcore.StopDecision {
				n := guardCalls.Add(1)
				if n == 1 {
					trigger.Store(info.Trigger)
					return agentcore.StopDecision{Allow: false, InjectMessage: "chưa lưu xuống, tiếp tục"}
				}
				return agentcore.StopDecision{Allow: true}
			}
		},
	}); err != nil {
		t.Fatalf("subagent execute: %v", err)
	}

	if guardCalls.Load() < 2 {
		t.Fatalf("thoát bằng công cụ kết thúc phải chạm StopGuard và tiếp tục sau phủ quyết (kỳ vọng ≥2 lần hỏi), got %d", guardCalls.Load())
	}
	if got := trigger.Load(); got != agentcore.StopTriggerAfterTool {
		t.Fatalf("Trigger của thoát kết thúc phải là StopTriggerAfterTool, got %v", got)
	}
	if model.calls() < 2 {
		t.Fatalf("sau khi guard phủ quyết model phải có thêm lượt, got %d calls", model.calls())
	}
}

// Hợp đồng 2: StopReasonError / StopReasonAborted kết thúc ngay, không chạm StopGuard.
// Bên phụ thuộc: comment của hardStopReasons — chỉ cần xử lý ngữ nghĩa từ chối thực sự đi đến guard.
func TestContract_ErrorAndAbortedStopSkipStopGuard(t *testing.T) {
	for _, stop := range []agentcore.StopReason{agentcore.StopReasonError, agentcore.StopReasonAborted} {
		t.Run(string(stop), func(t *testing.T) {
			var guardCalls atomic.Int32
			model := &contractModel{fn: func(int, []agentcore.Message) (*agentcore.LLMResponse, error) {
				return &agentcore.LLMResponse{Message: assistantText("dead", stop)}, nil
			}}
			_ = runSubagent(t, subagent.Config{
				Name: "dying", Description: "contract", Model: model,
				SystemPrompt: "test", MaxTurns: 5,
				StopGuardFactory: func(_, _ string) agentcore.StopGuard {
					return func(context.Context, agentcore.StopInfo) agentcore.StopDecision {
						guardCalls.Add(1)
						return agentcore.StopDecision{Allow: true}
					}
				},
			}) // ngữ nghĩa error khi dừng error/aborted do tầng subagent định nghĩa, ở đây chỉ quan tâm guard có bị chạm không
			if guardCalls.Load() != 0 {
				t.Fatalf("dừng %s không được chạm StopGuard, got %d lần hỏi", stop, guardCalls.Load())
			}
		})
	}
}

// Hợp đồng 3: provider từ chối (safety v.v.) chạm StopGuard qua đường end_turn,
// và info.Message.StopReason giữ nguyên giá trị. Bên phụ thuộc: việc leo thang ngay của hardStopReasons.
func TestContract_SafetyStopReachesStopGuardWithReason(t *testing.T) {
	var seen atomic.Value
	model := &contractModel{fn: func(int, []agentcore.Message) (*agentcore.LLMResponse, error) {
		return &agentcore.LLMResponse{Message: assistantText("refused", agentcore.StopReason("safety"))}, nil
	}}
	err := runSubagent(t, subagent.Config{
		Name: "refused", Description: "contract", Model: model,
		SystemPrompt: "test", MaxTurns: 5,
		StopGuardFactory: func(_, _ string) agentcore.StopGuard {
			return func(_ context.Context, info agentcore.StopInfo) agentcore.StopDecision {
				seen.Store(info.Message.StopReason)
				return agentcore.StopDecision{Allow: false, Escalate: true}
			}
		},
	})
	if got := seen.Load(); got != agentcore.StopReason("safety") {
		t.Fatalf("StopGuard phải thấy stop reason gốc safety, got %v", got)
	}
	if !errors.Is(err, agentcore.ErrStopGuard) {
		t.Fatalf("Escalate phải lộ ra bằng lỗi khớp errors.Is(agentcore.ErrStopGuard), got %v", err)
	}
}

// Hợp đồng 4: khi end_turn, InjectMessage cho model thêm một lượt và nội dung tiêm có mặt;
// Escalate kết thúc ngay, model không bị gọi nữa. Bên phụ thuộc:
// "không dừng được về mặt vật lý + leo thang khi quá hạn liên tiếp" của Worker StopGuard.
func TestContract_StopGuardInjectContinuesEscalateTerminates(t *testing.T) {
	var sawInject atomic.Bool
	model := &contractModel{fn: func(i int, msgs []agentcore.Message) (*agentcore.LLMResponse, error) {
		if i > 0 {
			for _, m := range msgs {
				if strings.Contains(m.TextContent(), "cấm-kết-thúc-hợp-đồng") {
					sawInject.Store(true)
				}
			}
		}
		return &agentcore.LLMResponse{Message: assistantText("try stop", agentcore.StopReasonStop)}, nil
	}}

	var guardCalls atomic.Int32
	err := runSubagent(t, subagent.Config{
		Name: "stubborn", Description: "contract", Model: model,
		SystemPrompt: "test", MaxTurns: 10,
		StopGuardFactory: func(_, _ string) agentcore.StopGuard {
			return func(context.Context, agentcore.StopInfo) agentcore.StopDecision {
				switch guardCalls.Add(1) {
				case 1:
					return agentcore.StopDecision{Allow: false, InjectMessage: "cấm-kết-thúc-hợp-đồng"}
				default:
					return agentcore.StopDecision{Allow: false, Escalate: true}
				}
			}
		},
	})
	if !errors.Is(err, agentcore.ErrStopGuard) {
		t.Fatalf("Escalate phải lộ ra bằng lỗi khớp errors.Is(agentcore.ErrStopGuard), got %v", err)
	}

	if !sawInject.Load() {
		t.Fatal("sau InjectMessage, yêu cầu lượt kế của model phải chứa tin nhắn đã tiêm")
	}
	if guardCalls.Load() != 2 {
		t.Fatalf("kỳ vọng guard được hỏi đúng 2 lần (1 tiêm + 1 leo thang), got %d", guardCalls.Load())
	}
	if model.calls() != 2 {
		t.Fatalf("sau Escalate model không được gọi nữa, kỳ vọng đúng 2 lần, got %d", model.calls())
	}
}

// Hợp đồng 5: lỗi của Runner.Run giữ chuỗi có kiểu — agent chưa đăng ký lộ ra bằng subagent.ErrUnknownAgent.
// Bên phụ thuộc: isDeterministicWorkerError trong host/engine.go (phân loại "thử lại chắc chắn lỗi y vậy →
// tạm dừng ngay" dựa vào errors.Is, không dựa vào khớp văn bản lỗi).
func TestContract_RunUnknownAgentIsTyped(t *testing.T) {
	runner := subagent.NewRunner(subagent.Config{
		Name: "writer", Description: "contract",
		Model: &contractModel{fn: func(int, []agentcore.Message) (*agentcore.LLMResponse, error) {
			return &agentcore.LLMResponse{Message: assistantText("ok", agentcore.StopReasonStop)}, nil
		}},
		SystemPrompt: "test", MaxTurns: 3,
	})
	_, err := runner.Run(context.Background(), "ghost", "contract")
	if !errors.Is(err, subagent.ErrUnknownAgent) {
		t.Fatalf("agent chưa đăng ký phải khớp subagent.ErrUnknownAgent, got %v", err)
	}
}
