package host

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

func TestInterventionEmitsFullAnswerAndPersistsDecision(t *testing.T) {
	st := storepkg.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	if err := st.RunMeta.Init("default", "test", "test-model"); err != nil {
		t.Fatal(err)
	}
	answer := strings.Repeat("Đây là phân tích về cuốn sách này. ", 20) + "\n\nHãy dùng /reopen để mở tập mới với đại hạn tám mươi năm."
	payload, err := json.Marshal(map[string]any{
		"answer": answer, "reason": "Trả lời chỉ đọc câu hỏi của người dùng",
		"rules": nil, "hold": nil, "reopen": nil, "dispatch": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	model := &scriptedChatModel{fn: func([]agentcore.Message) agentcore.Message { return testTextMsg(string(payload)) }}
	h := &Host{
		store: st, engine: &engine{}, runCtx: t.Context(), events: make(chan Event, 8),
		models: &bootstrap.ModelSet{Default: bootstrap.NewSwappableModel("test", "test-model", model, nil)},
	}
	if err := h.doIntervention("Phân tích cuốn sách này, nói tiếp theo nên thao tác thế nào", false); err != nil {
		t.Fatal(err)
	}
	found := 0
	for len(h.events) > 0 {
		ev := <-h.events
		if ev.Category != "ANSWER" {
			continue
		}
		found++
		if ev.Agent != "arbiter" || ev.Summary != answer || ev.Detail != answer {
			t.Fatalf("Câu trả lời giao cho UI và log đều phải đầy đủ: %+v", ev)
		}
	}
	if found != 1 {
		t.Fatalf("Phải gửi riêng đúng một câu trả lời đọc được trọn vẹn: %d", found)
	}
	records, err := st.Decisions.Recent(1)
	if err != nil || len(records) != 1 {
		t.Fatalf("Phải giữ nhật ký kiểm toán phán định: %+v %v", records, err)
	}
	var saved struct {
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(records[0].Decision, &saved); err != nil || saved.Answer != answer {
		t.Fatalf("Câu trả lời gốc trong nhật ký kiểm toán không được bị cắt: %q %v", saved.Answer, err)
	}
}
