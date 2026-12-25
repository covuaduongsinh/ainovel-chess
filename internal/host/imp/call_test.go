package imp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/litellm"
)

// flakyModel trả lỗi thử lại được trong fails lần đầu, sau đó phản hồi theo mockModel.
type flakyModel struct {
	mockModel
	fails int
}

func (f *flakyModel) Generate(ctx context.Context, msgs []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	if f.fails > 0 {
		f.fails--
		return nil, fastRetryErr{}
	}
	return f.mockModel.Generate(ctx, msgs, tools, opts...)
}

// fastRetryErr thử lại được và lùi cực ngắn (RetryAfter trúng RetryHinter), đảm bảo test chạy nhanh.
type fastRetryErr struct{}

func (fastRetryErr) Error() string             { return "rate limited" }
func (fastRetryErr) Retryable() bool           { return true }
func (fastRetryErr) RetryAfter() time.Duration { return time.Millisecond }

// TestCallStructuredNotifiesRetries canh khả năng nhìn thấy việc thử lại: lùi thử lại request và hỏi lại do kiểm tra đều phải được hiển thị,
// nếu không lùi theo hàm mũ có thể im lặng vài phút, người dùng tưởng việc nhập bị treo (vấn đề trong ảnh chụp: 3 phút không tiếng động rồi mới báo lỗi).
// Lùi thử lại request còn phải mang hạn chót retryAt khác zero: UI đếm ngược dựa vào đó; hỏi lại do kiểm tra xảy ra tức thì nên retryAt bằng zero.
func TestCallStructuredNotifiesRetries(t *testing.T) {
	m := &flakyModel{mockModel: mockModel{responses: []string{"không phải JSON", `{"boundaries":[]}`}}, fails: 2}
	var notes []string
	var retries, reasks int
	prof := callProfile{notify: func(s string, retryAt time.Time) {
		notes = append(notes, s)
		if !retryAt.IsZero() {
			retries++
		}
		if strings.Contains(s, "hỏi lại") {
			reasks++
		}
	}}
	if _, err := callStructured[boundaryBatch](context.Background(), m, segmentContract, "sys", "p", 100, prof, nil); err != nil {
		t.Fatalf("cuối cùng phải thành công: %v", err)
	}
	if retries != 2 || reasks != 1 {
		t.Fatalf("phải hiển thị 2 lần lùi thử lại kèm hạn chót + 1 lần hỏi lại, được %d/%d: %v", retries, reasks, notes)
	}
}

// TestBriefErrIncludesAdapterFacts canh khả năng chẩn đoán của thông báo lỗi: message của gateway có thể chỉ là một câu
// "Provider returned error", hiển thị phải bổ sung sự thật có cấu trúc litellm mang theo (phân loại/mã HTTP/provider/mô hình),
// và sự thật đứng trước: khi cắt ưu tiên giữ chúng; lỗi không phải của adapter giữ nguyên.
func TestBriefErrIncludesAdapterFacts(t *testing.T) {
	le := &litellm.LiteLLMError{
		Type: litellm.ErrorTypeProvider, StatusCode: 502,
		Provider: "openai", Model: "gpt-x", Message: "Provider returned error",
	}
	got := briefErr(fmt.Errorf("bọc ngoài: %w", le))
	for _, want := range []string{"lỗi dịch vụ thượng nguồn", "HTTP 502", "openai", "gpt-x", "Provider returned error"} {
		if !strings.Contains(got, want) {
			t.Fatalf("thông báo phải chứa %q, được %q", want, got)
		}
	}
	if !strings.HasPrefix(got, "lỗi dịch vụ thượng nguồn") {
		t.Fatalf("sự thật có cấu trúc phải đứng trước, được %q", got)
	}
	if got := briefErr(errors.New("lỗi thường")); got != "lỗi thường" {
		t.Fatalf("lỗi không phải của adapter phải giữ nguyên, được %q", got)
	}
}

// TestCallStructuredCancelIsNotSemanticFailure canh ngữ nghĩa hủy: người dùng hủy (Esc) không phải thất bại ngữ nghĩa,
// không được bọc thành errSemantic "N lần thử": sẽ dẫn sai hướng điều tra và ghi thêm một artifact failures/ gây hiểu lầm.
func TestCallStructuredCancelIsNotSemanticFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := &mockModel{responses: []string{"đầu ra rác"}}
	_, err := callStructured[boundaryBatch](ctx, m, segmentContract, "sys", "p", 100, callProfile{}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("phải trả context.Canceled, được %v", err)
	}
	var se *errSemantic
	if errors.As(err, &se) {
		t.Fatal("hủy không được bọc thành thất bại ngữ nghĩa")
	}
}

// TestCallStructuredCarriesRawOnSemanticFailure canh §14.2: khi tầng đầu ra vi phạm hợp đồng,
// lỗi phải mang theo phản hồi thô để runner ghi thống nhất artifact thất bại vào failures/.
func TestCallStructuredCarriesRawOnSemanticFailure(t *testing.T) {
	m := &nativeImportModel{mockModel: &mockModel{responses: []string{"đầu ra rác not json"}}}
	_, err := callStructured[boundaryBatch](context.Background(), m, segmentContract, "sys", "payload", 100, callProfile{}, nil)
	var se *errSemantic
	if !errors.As(err, &se) {
		t.Fatalf("phải trả errSemantic, được %T: %v", err, err)
	}
	var failure *llmcontract.Failure
	if se.Raw != "đầu ra rác not json" || !errors.As(se, &failure) || failure.Kind != llmcontract.FailureContract {
		t.Fatalf("Raw phải mang phản hồi thô của lần cuối, được %q", se.Raw)
	}
}

func TestCallStructuredCarriesRawOnProtocolFailure(t *testing.T) {
	m := &nativeImportModel{mockModel: &mockModel{
		responses: []string{"upstream malformed output"},
		stops:     []agentcore.StopReason{agentcore.StopReasonError},
	}}
	_, err := callStructured[boundaryBatch](context.Background(), m, segmentContract, "sys", "payload", 100, callProfile{}, nil)
	var se *errSemantic
	if !errors.As(err, &se) || se.Raw != "upstream malformed output" || !strings.Contains(se.Error(), "stop_reason=error") {
		t.Fatalf("lỗi giao thức phải mang phản hồi thô, được %T: %v", err, err)
	}
}
