package host

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
)

func testObserver(events *[]Event) *observer {
	return &observer{
		emitEv: func(ev Event) {
			*events = append(*events, ev)
		},
		emitD:               func(string) {},
		emitC:               func() {},
		agents:              make(map[string]*agentState),
		lastThinkingByAgent: make(map[string]string),
		dispatchStarts:      make(map[string]*activeCall),
		modelStarts:         make(map[string]*activeCall),
		toolStarts:          make(map[string]*activeCall),
		streamExtractors:    make(map[string]*agentExtractor),
		retryEvents:         make(map[string]string),
	}
}

func TestObserverSubagentRetryEventsUpdateSameLinePerAgent(t *testing.T) {
	var events []Event
	o := testObserver(&events)

	for i := 1; i <= 2; i++ {
		o.handleToolUpdate(agentcore.Event{
			Type: agentcore.EventToolExecUpdate,
			Progress: &agentcore.ProgressPayload{
				Kind:       agentcore.ProgressRetry,
				Agent:      "writer",
				Attempt:    i,
				MaxRetries: 7,
				Message:    "stream read error: INTERNAL_ERROR; received from peer [network, openai]",
				Meta:       json.RawMessage(`{"retry_delay_ms":2000}`),
			},
		})
	}

	if len(events) != 2 {
		t.Fatalf("events = %d, want 2 raw update events", len(events))
	}
	if events[0].ID == "" || events[1].ID != events[0].ID {
		t.Fatalf("writer retry events should share ID: %+v", events)
	}
	// Summary không nhúng độ trễ tĩnh (UI đếm ngược theo RetryAt); độ trễ mang dưới dạng thời hạn, ảnh chụp tĩnh để lại trong Detail cho log.
	if events[1].Agent != "writer" || !strings.Contains(events[1].Summary, "Thử lại (2/7)") {
		t.Fatalf("event = %+v, want writer retry 2/7 without inline delay", events[1])
	}
	if events[1].RetryAt.IsZero() || !strings.Contains(events[1].Detail, "Thử lại (2/7，sau 2s)") {
		t.Fatalf("event = %+v, want RetryAt deadline + static delay in Detail", events[1])
	}
	if events[1].Kind != "network" {
		t.Fatalf("event kind = %q, want network", events[1].Kind)
	}
}

func TestRetryProgressDelayRequiresReportedDelay(t *testing.T) {
	p := &agentcore.ProgressPayload{Attempt: 3, MaxRetries: 7}
	if got := retryProgressDelay(p); got != 0 {
		t.Fatalf("unreported delay = %s, want 0", got)
	}
	p.Meta = json.RawMessage(`{"retry_delay_ms":4500}`)
	if got := retryProgressDelay(p); got.String() != "4.5s" {
		t.Fatalf("reported delay = %s, want 4.5s", got)
	}
}

func TestErrorKindFromFlattenedMessage(t *testing.T) {
	tests := []struct {
		message string
		want    string
	}{
		{message: "tool argument validation failed: invalid JSON", want: "tool_validation"},
		{message: "bad_response_status_code: Too many concurrent requests [provider, HTTP 500, openai]", want: "overloaded"},
	}
	for _, tt := range tests {
		if got := errorKind(nil, tt.message); got != tt.want {
			t.Fatalf("errorKind(%q) = %q, want %q", tt.message, got, tt.want)
		}
	}
}

func TestObserverDispatchErrorUpdatesSingleEventWithDetail(t *testing.T) {
	var events []Event
	o := testObserver(&events)

	o.dispatchStart("architect_long", "Hoạch định tiểu thuyết dài", "Cần sinh đề cương phân tầng")
	runErr := errors.New("stream read error: INTERNAL_ERROR; received from peer [network, openai]")
	o.dispatchFinish("architect_long", runErr)

	if len(events) != 2 {
		t.Fatalf("start + failed update chỉ được có 2 sự kiện gốc, got %d: %+v", len(events), events)
	}
	start, failed := events[0], events[1]
	if !strings.Contains(start.Detail, "Cần sinh đề cương phân tầng") || !strings.Contains(start.Detail, "Hoạch định tiểu thuyết dài") {
		t.Fatalf("Log bắt đầu DISPATCH phải giữ đủ lý do và nhiệm vụ: %+v", start)
	}
	if failed.ID != start.ID || failed.Category != "DISPATCH" || !failed.Failed || failed.Level != "error" {
		t.Fatalf("Thất bại phải cập nhật tại chỗ DISPATCH: start=%+v failed=%+v", start, failed)
	}
	if failed.Detail != runErr.Error() || failed.Kind != "network" || !strings.Contains(failed.Summary, "INTERNAL_ERROR") {
		t.Fatalf("DISPATCH phải mang lỗi đầy đủ và phân loại: %+v", failed)
	}
}

func TestObserverSeparatesModelResponseFromToolExecution(t *testing.T) {
	var events []Event
	o := testObserver(&events)

	o.handleWorkerEvent("writer", agentcore.Event{Type: agentcore.EventTurnStart})
	o.handleThinkingProgress(agentcore.Event{Progress: &agentcore.ProgressPayload{
		Agent: "writer", Thinking: "Đang phân tích kế hoạch chương",
	}})
	o.handleSubagentDelta(&agentcore.ProgressPayload{
		Kind:      agentcore.ProgressToolDelta,
		Agent:     "writer",
		Tool:      "draft_chapter",
		DeltaKind: agentcore.DeltaToolCall,
		Delta:     `{"chapter":11,"content":"Chương mười một`,
	})

	if len(events) != 3 {
		t.Fatalf("events = %d, want MODEL start + two state updates", len(events))
	}
	if events[0].Category != "MODEL" || events[0].Summary != "Chờ mô hình" || !events[0].Running() {
		t.Fatalf("model start = %+v", events[0])
	}
	if events[1].ID != events[0].ID || events[1].Summary != "Đang suy nghĩ" {
		t.Fatalf("thinking update = %+v", events[1])
	}
	if events[2].ID != events[0].ID || events[2].Summary != "Sinh draft_chapter" {
		t.Fatalf("generation update = %+v", events[2])
	}
	if len(o.toolStarts) != 0 {
		t.Fatal("Khi đang sinh tham số công cụ thì không được bắt đầu tính giờ TOOL")
	}

	o.handleWorkerEvent("writer", agentcore.Event{
		Type:    agentcore.EventMessageEnd,
		Message: agentcore.Message{Role: agentcore.RoleAssistant},
	})
	o.handleToolUpdate(agentcore.Event{Progress: &agentcore.ProgressPayload{
		Kind: agentcore.ProgressToolStart, Agent: "writer", Tool: "draft_chapter",
		Args: json.RawMessage(`{"chapter":11}`),
	}})
	o.handleToolUpdate(agentcore.Event{Progress: &agentcore.ProgressPayload{
		Kind: agentcore.ProgressToolEnd, Agent: "writer", Tool: "draft_chapter",
	}})

	if len(events) != 6 {
		t.Fatalf("events = %d, want MODEL finish + TOOL start/finish", len(events))
	}
	modelEnd, toolStart, toolEnd := events[3], events[4], events[5]
	if modelEnd.ID != events[0].ID || modelEnd.Summary != "Mô hình phản hồi" || modelEnd.FinishedAt.IsZero() {
		t.Fatalf("model end = %+v", modelEnd)
	}
	if toolStart.Category != "TOOL" || toolStart.Summary != "draft_chapter(chương11)" || !toolStart.Running() {
		t.Fatalf("tool start = %+v", toolStart)
	}
	if toolEnd.ID != toolStart.ID || toolEnd.FinishedAt.IsZero() {
		t.Fatalf("tool end = %+v", toolEnd)
	}
}

func TestObserverToolErrorUpdatesSingleToolEventWithFullDetail(t *testing.T) {
	var events []Event
	o := testObserver(&events)
	fullError := "tool argument validation failed: unexpected end of JSON input\nraw args: " +
		`{"chapter":1,"summary":"` + strings.Repeat("Tần Việt phát hiện manh mối trong tài liệu", 30) + "<TAIL>"

	o.handleToolUpdate(agentcore.Event{
		Type: agentcore.EventToolExecUpdate,
		Progress: &agentcore.ProgressPayload{
			Kind:  agentcore.ProgressToolStart,
			Agent: "writer",
			Tool:  "edit_chapter",
		},
	})
	o.handleToolUpdate(agentcore.Event{
		Type: agentcore.EventToolExecUpdate,
		Progress: &agentcore.ProgressPayload{
			Kind:    agentcore.ProgressToolError,
			Agent:   "writer",
			Tool:    "edit_chapter",
			Message: fullError,
		},
	})

	if len(events) != 2 {
		t.Fatalf("start + failed update chỉ được có 2 sự kiện gốc, got %d: %+v", len(events), events)
	}
	start, failed := events[0], events[1]
	if failed.ID == "" || failed.ID != start.ID || !failed.Failed || failed.Category != "TOOL" || failed.Level != "error" {
		t.Fatalf("Sự kiện thất bại phải cập nhật tại chỗ dòng TOOL: start=%+v failed=%+v", start, failed)
	}
	if !strings.Contains(failed.Summary, "tool argument validation failed") ||
		!strings.Contains(failed.Detail, fullError) || !strings.Contains(failed.Detail, "<TAIL>") {
		t.Fatalf("Sự kiện thất bại phải giữ cả tóm tắt UI lẫn chi tiết log đầy đủ: %+v", failed)
	}
	if len(failed.Summary) >= len(failed.Detail) {
		t.Fatalf("UI Summary phải ngắn hơn Detail đầy đủ: summary=%d detail=%d", len(failed.Summary), len(failed.Detail))
	}
}
