package bootstrap

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/voocel/agentcore"
)

// rawToolUseID lấy từ log lỗi thật: tool_use id chứa '#', trong khi kiểm tra request chỉ chấp nhận [A-Za-z0-9_-].
const rawToolUseID = "call_3543acedc27c4404bfe7317c#235532d85de245bda8ff64f6a683623a"

var validToolUseIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// TestCreateModelNormalizesInvalidToolUseIDs khóa hành vi của factory mô hình: tool_use id chứa ký tự không hợp lệ
// phải được chuẩn hóa trước khi gửi, và viết lại theo cặp cả hai phía tool_use / tool_result, không thì cả phiên
// sẽ liên tục thất bại ở bước kiểm tra tại chỗ (messages[i]: tool use id "..." is invalid).
func TestCreateModelNormalizesInvalidToolUseIDs(t *testing.T) {
	var (
		mu   sync.Mutex
		body string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw, err := io.ReadAll(r.Body); err == nil {
			mu.Lock()
			body = string(raw)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"stub","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	model, err := createModelFromConfig("stub", "stub-model", ProviderConfig{
		Type:    "openai",
		APIKey:  "stub-key",
		BaseURL: srv.URL,
	}, map[string]agentcore.ChatModel{})
	if err != nil {
		t.Fatalf("createModelFromConfig: %v", err)
	}

	messages := []agentcore.Message{
		agentcore.UserMsg("hi"),
		{
			Role: agentcore.RoleAssistant,
			Content: []agentcore.ContentBlock{
				agentcore.ToolCallBlock(agentcore.ToolCall{
					ID:   rawToolUseID,
					Name: "novel_context",
					Args: json.RawMessage(`{}`),
				}),
			},
		},
		agentcore.ToolResultMsg(rawToolUseID, json.RawMessage(`"ok"`), false),
	}

	if _, err := model.Generate(context.Background(), messages, nil); err != nil {
		t.Fatalf("request chưa được gửi (nếu là tool use id ... is invalid thì chuẩn hóa chưa có hiệu lực): %v", err)
	}

	mu.Lock()
	got := body
	mu.Unlock()
	if got == "" {
		t.Fatal("provider không nhận được thân request")
	}
	if strings.Contains(got, rawToolUseID) {
		t.Fatalf("thân request vẫn mang id không hợp lệ: %s", got)
	}

	var payload struct {
		Messages []struct {
			ToolCalls []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(got), &payload); err != nil {
		t.Fatalf("phân tích thân request thất bại: %v", err)
	}

	var useIDs, resultIDs []string
	for _, m := range payload.Messages {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				useIDs = append(useIDs, tc.ID)
			}
		}
		if m.ToolCallID != "" {
			resultIDs = append(resultIDs, m.ToolCallID)
		}
	}
	if len(useIDs) == 0 || len(resultIDs) == 0 {
		t.Fatalf("thân request thiếu tool_use / tool_result: %s", got)
	}
	for _, id := range append(append([]string{}, useIDs...), resultIDs...) {
		if id == rawToolUseID || !validToolUseIDPattern.MatchString(id) {
			t.Fatalf("tool id vẫn không hợp lệ: %q", id)
		}
	}
	if useIDs[0] != resultIDs[0] {
		t.Fatalf("id của tool_use và tool_result không được viết lại theo cặp: %v / %v", useIDs, resultIDs)
	}
}
