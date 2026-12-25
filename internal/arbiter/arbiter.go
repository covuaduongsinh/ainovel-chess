// Package arbiter là tầng phán định ngữ nghĩa: LLM-as-function được đánh thức khi cần.
//
// Hai mặt phẳng đối xứng (docs/engine-arbiter.md §II):
//
//	Mặt tất định:  flow.LoadState   → flow.Route     → Instruction
//	Mặt ngữ nghĩa: arbiter.Collect* → arbiter.Decide* → XxxDecision
//
// Kỷ luật: Collect gom IO (đọc đủ sự thật từ store); Decide không IO ngoài yêu cầu model do bộ thực thi thống nhất quản lý,
// có thể phát lại offline bằng facts lịch sử; việc thực thi thuộc Engine. Mỗi kịch bản một cặp hàm + kiểu Decision riêng,
// hành động không khớp kịch bản thì kiểu không biểu diễn được; tính hợp lệ còn lại do Validate của từng kiểu từ chối —
// đầu ra của Arbiter cũng không đáng tin như mọi đầu ra LLM, kiểm tra theo sự thật là cửa cuối cùng.
package arbiter

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
)

// decideMaxTokens là trần đầu ra cho một lần phán định; JSON phán định rất nhỏ, phần lớn dành cho ngân sách suy nghĩ của model suy luận
// (cùng lý do với userrules.normalizeMaxTokens).
const decideMaxTokens = 8192

// decide giao hợp đồng kịch bản và kiểm tra nghiệp vụ cho bộ thực thi có cấu trúc thống nhất. Không IO ngoài lời gọi model.
func decide[T any](ctx context.Context, model agentcore.ChatModel, contract llmcontract.Contract, systemPrompt, payload string, validate func(*T) error) (T, error) {
	out, err := llmcontract.Execute(ctx, model, llmcontract.Request[T]{
		Contract:     contract,
		SystemPrompt: systemPrompt,
		Payload:      payload,
		Options:      []agentcore.CallOption{agentcore.WithMaxTokens(decideMaxTokens)},
		Validate:     validate,
		Agent:        "arbiter",
		Hooks: llmcontract.Hooks{
			Resolved: func(res llmcontract.Resolution) {
				slog.Debug("chọn giao thức phán định", "module", "arbiter",
					"contract", contract.Name, "structured_mode", res.Mode,
					"capability_source", res.Source, "provider", res.Provider,
					"model", res.Model, "schema_fingerprint", contract.Fingerprint())
			},
			Correction: func(ev llmcontract.Correction) {
				slog.Warn("đầu ra phán định tự sửa", "module", "arbiter", "attempt", ev.Attempt,
					"layer", ev.Layer, "structured_mode", ev.Mode, "err", ev.Err)
			},
		},
	})
	if err != nil {
		return out, fmt.Errorf("arbiter: %w", err)
	}
	return out, nil
}

// DispatchOp là hành động phân công dùng chung cho các kịch bản.
type DispatchOp struct {
	Agent string `json:"agent"`
	Task  string `json:"task"`
}

// workerNames là các đích phân công hợp lệ (khớp với đăng ký của agents.BuildWorkers). Slice có thứ tự:
// vừa làm schema enum (thứ tự cố định giữ fingerprint ổn định) vừa làm danh sách trắng để kiểm tra.
var workerNames = []string{"architect_long", "architect_short", "writer", "editor"}

func (d *DispatchOp) validate() error {
	if d == nil {
		return nil
	}
	if !slices.Contains(workerNames, d.Agent) {
		return fmt.Errorf("dispatch.agent không hợp lệ: %q", d.Agent)
	}
	if strings.TrimSpace(d.Task) == "" {
		return fmt.Errorf("dispatch.task không được rỗng")
	}
	return nil
}

// dispatchSchema là vị trí schema nullable của DispatchOp: chỉ hành động cần phân công mới đưa đối tượng,
// còn lại là null (chế độ strict mọi trường đều required, ngữ nghĩa tuỳ chọn biểu diễn bằng null).
func dispatchSchema(desc string) map[string]any {
	return llmcontract.Nullable(schema.Object(
		schema.Property("agent", schema.Enum(desc, workerNames...)).Required(),
		schema.Property("task", schema.String("mô tả nhiệm vụ đầy đủ giao cho worker đó")).Required(),
	))
}

// marshalPayload tuần tự hoá gói sự thật; thất bại là lỗi chương trình, phải để lộ — âm thầm bịa sự thật rỗng
// sẽ khiến model phán đoán sai dựa trên đầu vào giả.
func marshalPayload(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", fmt.Errorf("arbiter: tuần tự hoá gói sự thật thất bại: %w", err)
	}
	return string(data), nil
}
