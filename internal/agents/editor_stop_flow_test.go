package agents

// Kiểm chứng đầu-cuối hành vi kết hợp của việc dừng cứng save_review + StopGuard nhận biết nhiệm vụ (đấu dây thật
// theo cấu hình editor trong build.go: StopAfterToolResult trúng save_review/save_*_summary,
// StopGuardFactory dùng guard thật, công cụ ghi checkpoint thật).
//
// Kịch bản một (nhiệm vụ tóm tắt mà thẩm định trước): editor được phân tạo tóm tắt cung, nhưng lại gọi save_review trước —
// dừng cứng kích hoạt nhưng guard phủ quyết, sau khi tiêm lời thúc editor đi tới save_arc_summary mới thực sự thoát.
// Đây là tiền đề an toàn để khôi phục dừng cứng save_review, chống hồi quy vòng lặp chết "tóm tắt cung không bao giờ lưu".
//
// Kịch bản hai (nhiệm vụ thẩm định thu xếp trong một bước): editor được phân thẩm định, save_review lưu xong là dừng cứng cho qua,
// không chạy thêm một lượt LLM để thu xếp.

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/subagent"
	"github.com/voocel/ainovel-cli/internal/agents/guard"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

// editorStopAfterToolResult giữ cùng tiêu chí với cấu hình editor trong build.go.
func editorStopAfterToolResult(toolName string, _ json.RawMessage) bool {
	return toolName == "save_review" || toolName == "save_review_check" || toolName == "save_arc_summary" || toolName == "save_volume_summary"
}

func checkpointTool(t *testing.T, st *store.Store, name, step string) agentcore.Tool {
	t.Helper()
	return agentcore.NewFuncTool(name, "fake "+name, map[string]any{"type": "object"},
		func(context.Context, json.RawMessage) (json.RawMessage, error) {
			if _, err := st.Checkpoints.Append(domain.ArcScope(1, 1), step, "artifact", "digest"); err != nil {
				t.Fatalf("append checkpoint %s: %v", step, err)
			}
			return json.RawMessage(`"saved"`), nil
		})
}

func runEditorLike(t *testing.T, st *store.Store, task string, model agentcore.ChatModel, tools []agentcore.Tool) {
	t.Helper()
	cfg := subagent.Config{
		Name:                "editor",
		Description:         "test editor",
		Model:               model,
		SystemPrompt:        "test",
		Tools:               tools,
		MaxTurns:            10,
		StopAfterToolResult: editorStopAfterToolResult,
		StopGuardFactory: func(_, task string) agentcore.StopGuard {
			return guard.NewEditorStopGuard(st, task, nil)
		},
	}
	tool := subagent.NewRunner(cfg).AsTool()
	args, _ := json.Marshal(map[string]string{"agent": "editor", "task": task})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("subagent execute: %v", err)
	}
}

func TestEditorFlow_SummaryTaskSurvivesEarlyReview(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatalf("init store: %v", err)
	}

	var calls atomic.Int32
	model := &contractModel{fn: func(i int, _ []agentcore.Message) (*agentcore.LLMResponse, error) {
		switch i {
		case 0:
			// Đi lệch: nhiệm vụ tóm tắt mà lại thẩm định trước.
			return &agentcore.LLMResponse{Message: assistantToolCall("save_review", `{}`)}, nil
		default:
			// Sau khi guard phủ quyết dừng cứng và tiêm lời thúc, lượt này mới sinh tóm tắt.
			calls.Add(1)
			return &agentcore.LLMResponse{Message: assistantToolCall("save_arc_summary", `{}`)}, nil
		}
	}}

	runEditorLike(t, st, "Sinh tóm tắt cung 1 của tập 1 (save_arc_summary)", model, []agentcore.Tool{
		checkpointTool(t, st, "save_review", "review"),
		checkpointTool(t, st, "save_arc_summary", "arc_summary"),
	})

	if calls.Load() == 0 {
		t.Fatal("sau khi guard phủ quyết dừng cứng save_review, editor phải đi tiếp tới save_arc_summary — nếu run kết thúc ngay sau thẩm định thì việc thoát đã vòng qua guard, vòng lặp chết tóm tắt cung sẽ quay lại")
	}
	all := st.Checkpoints.All()
	var hasSummary bool
	for _, cp := range all {
		if cp.Step == "arc_summary" {
			hasSummary = true
		}
	}
	if !hasSummary {
		t.Fatal("tóm tắt cung cuối cùng phải được lưu")
	}
}

func TestEditorFlow_ReviewTaskStopsAtSaveReview(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatalf("init store: %v", err)
	}

	model := &contractModel{fn: func(i int, _ []agentcore.Message) (*agentcore.LLMResponse, error) {
		if i == 0 {
			return &agentcore.LLMResponse{Message: assistantToolCall("save_review", `{}`)}, nil
		}
		t.Fatal("nhiệm vụ thẩm định phải dừng cứng sau khi save_review lưu xong, model không được có thêm lượt")
		return nil, nil
	}}

	runEditorLike(t, st, "Thẩm định cấp cung cho cung 1 tập 1 (scope=arc)", model, []agentcore.Tool{
		checkpointTool(t, st, "save_review", "review"),
	})

	if got := model.calls(); got != 1 {
		t.Fatalf("nhiệm vụ thẩm định phải thu xếp sau đúng một lời gọi model, got %d", got)
	}
}

func TestEditorFlow_ReviewCheckStopsWithoutExtraTurn(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	model := &contractModel{fn: func(i int, _ []agentcore.Message) (*agentcore.LLMResponse, error) {
		if i > 0 {
			t.Fatal("sau khi kiểm tra lại có trọng tâm lưu xong không được thêm lượt model")
		}
		return &agentcore.LLMResponse{Message: assistantToolCall("save_review_check", `{}`)}, nil
	}}
	runEditorLike(t, st, "kiểm tra lại vấn đề gốc và lưu bằng save_review_check", model, []agentcore.Tool{
		checkpointTool(t, st, "save_review_check", "review_check"),
	})
}
