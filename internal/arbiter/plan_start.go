package arbiter

import (
	"context"
	"fmt"
	"strings"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
)

// PlanStartDecision là phán định khởi động: chọn nhà hoạch định và tạo văn bản nhiệm vụ (mở rộng nếu cần).
type PlanStartDecision struct {
	Planner string `json:"planner"` // architect_long | architect_short
	Task    string `json:"task"`    // nhiệm vụ đầy đủ giao cho nhà hoạch định (gồm yêu cầu đã mở rộng)
	Reason  string `json:"reason"`
}

func (d *PlanStartDecision) Validate() error {
	if d.Planner != "architect_long" && d.Planner != "architect_short" {
		return fmt.Errorf("planner không hợp lệ: %q (chọn architect_long / architect_short)", d.Planner)
	}
	if strings.TrimSpace(d.Task) == "" {
		return fmt.Errorf("task không được rỗng")
	}
	if strings.TrimSpace(d.Reason) == "" {
		return fmt.Errorf("reason không được rỗng")
	}
	return nil
}

// planStartContract nằm sát PlanStartDecision: mọi trường required, planner là enum đóng.
var planStartContract = llmcontract.Contract{
	Name:        "arbiter_plan_start",
	Description: "Phán định khởi động: chọn nhà hoạch định và tạo văn bản nhiệm vụ đầy đủ",
	Schema: schema.Object(
		schema.Property("planner", schema.Enum("nhà hoạch định", "architect_long", "architect_short")).Required(),
		schema.Property("task", schema.String("nhiệm vụ đầy đủ giao cho nhà hoạch định (gồm yêu cầu đã mở rộng)")).Required(),
		schema.Property("reason", schema.String("lý do chọn")).Required(),
	),
}

// planStartPayload là tải người dùng của plan_start (sự thật chính là đầu vào, không có trạng thái store — sách mới).
type planStartPayload struct {
	Requirement string `json:"requirement"`
	Style       string `json:"style,omitempty"`
}

// DecidePlanStart là phán định khởi động: chọn nhà hoạch định theo yêu cầu người dùng; khi yêu cầu quá ngắn (<20 chữ) thì trong task
// tự bổ sung hướng khác biệt hoá, độc giả mục tiêu và điểm tiêu thụ cốt lõi, ít nhất một móc câu phi thường quy.
// Ngữ nghĩa thất bại: trả error → bên gọi báo lỗi tường minh và dừng khởi động (người dùng đang có mặt, báo lỗi hơn là đoán).
func DecidePlanStart(ctx context.Context, model agentcore.ChatModel, systemPrompt, requirement, style string) (PlanStartDecision, error) {
	payload, err := marshalPayload(planStartPayload{Requirement: requirement, Style: style})
	if err != nil {
		return PlanStartDecision{}, err
	}
	return decide(ctx, model, planStartContract, systemPrompt, payload, (*PlanStartDecision).Validate)
}
