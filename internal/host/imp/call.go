package imp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/llmretry"
	"github.com/voocel/litellm"
)

// callModel là phụ thuộc tối thiểu của lõi đối với mô hình, tiện tiêm mock khi test.
type callModel interface {
	Generate(ctx context.Context, messages []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error)
}

// errTruncated cho biết mô hình dừng vì độ dài (lỗi dung lượng). Mang văn bản thô để phía gọi quyết định thất bại hay vớt tiền tố (§9.5).
type errTruncated struct {
	Raw string
}

func (e *errTruncated) Error() string {
	return "đầu ra mô hình bị cắt do độ dài (stop=length)"
}

// errSemantic biểu thị lỗi tầng đầu ra không sửa được bằng cách hỏi lại, mang phản hồi thô,
// để runner ghi thống nhất artifact thất bại vào failures/ (§14.2), mọi hàm ngữ nghĩa dùng chung.
type errSemantic struct {
	Raw string
	Err error
}

func (e *errSemantic) Error() string { return e.Err.Error() }
func (e *errSemantic) Unwrap() error { return e.Err }

// callProfile mang tùy chọn thinking và quan sát, dẫn xuất từ ModelRuntime do Host thăm dò.
// Giao thức có cấu trúc do callStructured chọn độc lập dựa trên sự thật về mô hình và Contract tĩnh.
type callProfile struct {
	thinking agentcore.ThinkingLevel
	// notify tùy chọn: hiển thị lại lên giao diện việc lùi thử lại request/hỏi lại do kiểm tra; nil thì im lặng (§14.1).
	// retryAt khác zero = hạn chót lần thử lại kế tiếp, UI đếm ngược từng giây theo đó (sự kiện chỉ mang hạn chót, thời gian còn lại tính lúc render).
	notify func(msg string, retryAt time.Time)
	// progress tùy chọn: hiển thị tiến triển bên trong của giai đoạn dài (phân tách khối N/M, tóm tắt khoảng N/M); nil thì im lặng.
	// Phân tách/tổng hợp gọi mô hình từng khối/từng khoảng bên trong hàm, mỗi khối có thể vài phút, không có nó thì cả đoạn bảng im lặng như bị treo (§14.1).
	progress func(current, total int, msg string)
	// log tùy chọn: log riêng cho việc nhập (logs/import.log); nil thì lùi về logger mặc định.
	log *slog.Logger
}

func (p callProfile) logger() *slog.Logger {
	if p.log != nil {
		return p.log
	}
	return slog.Default()
}

// step hiển thị một dòng tiến độ thường (tiến triển bên trong giai đoạn dài).
func (p callProfile) step(current, total int, format string, args ...any) {
	if p.progress != nil {
		p.progress(current, total, fmt.Sprintf(format, args...))
	}
}

// say hiển thị trạng thái một lần gọi dài. Việc thử lại có thể im lặng vài phút (lùi theo hàm mũ cộng dồn hơn 2 phút),
// không hiển thị thì người dùng sẽ tưởng bị treo.
func (p callProfile) say(format string, args ...any) {
	p.sayRetry(time.Time{}, format, args...)
}

// sayRetry hiển thị một trạng thái kèm hạn chót thử lại để UI đếm ngược.
func (p callProfile) sayRetry(retryAt time.Time, format string, args ...any) {
	if p.notify != nil {
		p.notify(fmt.Sprintf(format, args...), retryAt)
	}
}

// snippet nén văn bản nhiều dòng thành một đoạn ngắn một dòng để hiển thị: gộp khoảng trắng, cắt tới max rune.
func snippet(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// briefErr nén lỗi thành văn bản ngắn một dòng để hiển thị (chuỗi lỗi đầy đủ vẫn vào log và artifact thất bại).
// Sự thật có cấu trúc của adapter đặt trước: khi cắt ưu tiên giữ "loại lỗi gì, mã trạng thái nào", message của gateway có thể hy sinh.
func briefErr(err error) string {
	s := err.Error()
	if d := modelErrDetail(err); d != "" {
		s = d + ": " + s
	}
	return snippet(s, 100)
}

// errTypeLabels đổi phân loại lỗi litellm thành nhãn tiếng Việt ngắn đọc hiểu ngay.
var errTypeLabels = map[litellm.ErrorType]string{
	litellm.ErrorTypeAuth:            "xác thực thất bại",
	litellm.ErrorTypeRateLimit:       "bị giới hạn tốc độ",
	litellm.ErrorTypeNetwork:         "lỗi mạng",
	litellm.ErrorTypeValidation:      "tham số request không hợp lệ",
	litellm.ErrorTypeProvider:        "lỗi dịch vụ thượng nguồn",
	litellm.ErrorTypeTimeout:         "quá thời gian",
	litellm.ErrorTypeQuota:           "không đủ hạn mức",
	litellm.ErrorTypeModel:           "mô hình không khả dụng",
	litellm.ErrorTypeInternal:        "lỗi nội bộ",
	litellm.ErrorTypeContextOverflow: "vượt giới hạn ngữ cảnh",
	litellm.ErrorTypeOverloaded:      "thượng nguồn quá tải",
	litellm.ErrorTypeContentFilter:   "bị bộ lọc nội dung chặn",
}

// modelErrDetail trích sự thật có cấu trúc của adapter từ chuỗi lỗi (phân loại lỗi, mã HTTP, provider, mô hình).
// Message của gateway thường chỉ là một câu chung chung "Provider returned error", chỉ dựa vào nó không biết là sai cấu hình,
// sự cố thượng nguồn hay bị giới hạn; litellm vẫn luôn mang theo các sự thật này, chỉ không đưa vào văn bản Error(). Unwrap của adapter agentcore
// cho phép phía gọi biết litellm dùng errors.As lấy lỗi gốc. Lỗi không phải do gọi mô hình thì trả chuỗi rỗng.
func modelErrDetail(err error) string {
	var le *litellm.LiteLLMError
	if !errors.As(err, &le) {
		return ""
	}
	parts := make([]string, 0, 4)
	if label := errTypeLabels[le.Type]; label != "" {
		parts = append(parts, label)
	}
	if le.StatusCode != 0 {
		parts = append(parts, fmt.Sprintf("HTTP %d", le.StatusCode))
	}
	if le.Provider != "" {
		parts = append(parts, le.Provider)
	}
	if le.Model != "" {
		parts = append(parts, le.Model)
	}
	return strings.Join(parts, ", ")
}

// callOptions lắp CallOption cho lần gọi: luôn kèm giới hạn đầu ra; thinking tùy năng lực.
// thinking chỉ gửi khi khác Auto: gửi bất kỳ mức nào (kể cả off) cho mô hình không hỗ trợ thinking đều là tham số không hợp lệ (cùng chiến lược với arbiter).
func (p callProfile) callOptions(maxTokens int) []agentcore.CallOption {
	opts := []agentcore.CallOption{agentcore.WithMaxTokens(maxTokens)}
	if p.thinking != agentcore.ThinkingAuto {
		opts = append(opts, agentcore.WithThinking(p.thinking))
	}
	return opts
}

// callStructured thích ứng bộ thực thi có cấu trúc thống nhất cho tầng nhập, và ánh xạ thất bại chung sang ngữ nghĩa artifact nhập.
func callStructured[T any](ctx context.Context, m callModel, contract llmcontract.Contract, systemPrompt, payload string, maxTokens int, prof callProfile, validate func(*T) error) (T, error) {
	out, err := llmcontract.Execute(ctx, m, llmcontract.Request[T]{
		Contract:     contract,
		SystemPrompt: systemPrompt,
		Payload:      payload,
		Options:      prof.callOptions(maxTokens),
		Validate:     validate,
		Agent:        "import",
		Hooks: llmcontract.Hooks{
			Resolved: func(res llmcontract.Resolution) {
				prof.logger().Debug("imp chọn giao thức có cấu trúc",
					"contract", contract.Name, "structured_mode", res.Mode,
					"capability_source", res.Source, "provider", res.Provider,
					"model", res.Model, "schema_fingerprint", contract.Fingerprint())
			},
			RequestRetry: func(ev llmretry.Event) {
				prof.sayRetry(time.Now().Add(ev.Delay), "Request mô hình thất bại (%s), thử lại lần %d", briefErr(ev.Err), ev.Attempt)
				prof.logger().Warn("imp thử lại request mô hình", "attempt", ev.Attempt, "delay", ev.Delay, "err", ev.Err)
			},
			Correction: func(ev llmcontract.Correction) {
				prof.say("Đầu ra không qua kiểm tra (%s), hỏi lại kèm phản hồi lỗi, lần %d", briefErr(ev.Err), ev.Attempt+1)
				prof.logger().Warn("imp tự sửa đầu ra có cấu trúc", "attempt", ev.Attempt,
					"layer", ev.Layer, "structured_mode", ev.Mode, "err", ev.Err)
			},
		},
	})
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	var failure *llmcontract.Failure
	if !errors.As(err, &failure) {
		return out, fmt.Errorf("imp: %w", err)
	}
	switch failure.Kind {
	case llmcontract.FailureLength:
		return out, &errTruncated{Raw: failure.Raw}
	case llmcontract.FailureSafety, llmcontract.FailureContract, llmcontract.FailureProtocol:
		if failure.Raw != "" {
			return out, &errSemantic{Raw: failure.Raw, Err: fmt.Errorf("imp: %w", failure)}
		}
	case llmcontract.FailureRequest:
		if detail := modelErrDetail(failure); detail != "" {
			return out, fmt.Errorf("imp: gọi mô hình thất bại (%s): %w", detail, failure)
		}
	}
	return out, fmt.Errorf("imp: %w", failure)
}
