package userrules

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/llm"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
)

func TestExtractJSON_StripsCodeFences(t *testing.T) {
	cases := []struct{ in, wantHas string }{
		{"```json\n{\"a\":1}\n```", `"a":1`},
		{"```\n{\"a\":1}\n```", `"a":1`},
		{"giải thích phía trước\n{\"a\":1}\nphía sau", `"a":1`},
		{"{\"a\":1}", `"a":1`},
	}
	for _, c := range cases {
		got := llmcontract.ExtractJSONObject(c.in)
		if got == "" {
			t.Fatalf("extractJSON(%q) trả về rỗng", c.in)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(got), &m); err != nil {
			t.Fatalf("extractJSON(%q)=%q không phải JSON hợp lệ: %v", c.in, got, err)
		}
	}
	if llmcontract.ExtractJSONObject("không có JSON nào cả") != "" {
		t.Fatal("khi không có JSON phải trả về chuỗi rỗng")
	}
}

func TestParseNormalizerJSON_FullOutput(t *testing.T) {
	raw := "```json\n" + `{
  "structured": {
    "genre": "đô thị",
    "forbidden_chars": [],
    "forbidden_phrases": ["ở một mức độ nào đó"],
    "fatigue_words": [{"word": "bỗng nhiên", "max_per_chapter": 2}]
  },
  "preferences": "nhân vật chính bình tĩnh kiềm chế",
  "uncertain": ["ít dùng ẩn dụ: không có ngưỡng"]
}` + "\n```"
	body := llmcontract.ExtractJSONObject(raw)
	if err := llmcontract.ValidateJSON(normalizeContract.Schema, []byte(body)); err != nil {
		t.Fatalf("phải phân tích thành công: %v", err)
	}
	var out normalizerOutput
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("phải giải mã thành công: %v", err)
	}
	cand, err := out.toCandidate("startup_prompt")
	if err != nil {
		t.Fatalf("toCandidate: %v", err)
	}
	if cand.Structured.Genre != "đô thị" {
		t.Fatalf("lỗi phân tích genre: %+v", cand.Structured)
	}
	if len(cand.Structured.ForbiddenPhrases) != 1 || cand.Structured.ForbiddenPhrases[0] != "ở một mức độ nào đó" {
		t.Fatalf("lỗi phân tích forbidden_phrases: %v", cand.Structured.ForbiddenPhrases)
	}
	if cand.Structured.FatigueWords["bỗng nhiên"] != 2 {
		t.Fatalf("mảng fatigue_words phải chuyển thành map: %v", cand.Structured.FatigueWords)
	}
	if cand.Preferences != "nhân vật chính bình tĩnh kiềm chế" {
		t.Fatalf("lỗi phân tích preferences: %q", cand.Preferences)
	}
	if len(cand.Uncertain) != 1 {
		t.Fatalf("uncertain phải có 1 mục, nhận %v", cand.Uncertain)
	}
}

// Kiểm tra mục fatigue: từ rỗng và ngưỡng không phải số nguyên dương đều là lỗi nghiệp vụ có thể phản hồi để sửa.
func TestToCandidateRejectsInvalidFatigueEntries(t *testing.T) {
	bad := normalizerOutput{Structured: normalizerStructured{
		FatigueWords: []fatigueWordEntry{{Word: " ", MaxPerChapter: 2}},
	}}
	if _, err := bad.toCandidate("x"); err == nil {
		t.Fatal("mục có từ rỗng phải báo lỗi")
	}
	bad = normalizerOutput{Structured: normalizerStructured{
		FatigueWords: []fatigueWordEntry{{Word: "bỗng nhiên", MaxPerChapter: 0}},
	}}
	if _, err := bad.toCandidate("x"); err == nil {
		t.Fatal("ngưỡng không phải số nguyên dương phải báo lỗi")
	}
}

func TestParseNormalizerJSON_GarbageFails(t *testing.T) {
	if body := llmcontract.ExtractJSONObject("mô hình chỉ trả về một câu, không có JSON"); body != "" {
		t.Fatal("không có JSON thì phải phân tích thất bại (kích hoạt giáng cấp)")
	}
	if body := llmcontract.ExtractJSONObject("{ không đầy đủ"); body != "" {
		t.Fatal("JSON không đầy đủ phải phân tích thất bại")
	}
}

// Kiểm thử hợp đồng (RFC §11.1): gốc là object, mọi thuộc tính (gồm cả structured lồng nhau và mục fatigue_words) đều required.
func TestNormalizeContractIsStrictReady(t *testing.T) {
	if normalizeContract.Schema["type"] != "object" {
		t.Fatal("gốc phải là object")
	}
	if err := llmcontract.ValidateStrictReady(normalizeContract.Schema); err != nil {
		t.Fatal(err)
	}
}

func TestNormalize_NilModelErrors(t *testing.T) {
	// Không có mô hình: trả lỗi rõ ràng, tầng Service giáng cấp thành raw preferences.
	var n *Normalizer = NewNormalizer(nil)
	if _, err := n.Normalize(t.Context(), "startup_prompt", "mỗi chương 1200 chữ, nhân vật chính bình tĩnh"); err == nil {
		t.Fatal("không có mô hình phải trả lỗi")
	}
}

// scriptedModel là ChatModel giả tối giản: trả các phản hồi định sẵn theo thứ tự gọi và ghi lại
// messages của lượt cuối, để khẳng định việc thử lại có phản hồi đã đưa gợi ý sửa vào lượt kế. Hết phản hồi thì lặp lại cái cuối.
type scriptedModel struct {
	replies  []string
	calls    int
	lastMsgs []agentcore.Message
	lastCfg  agentcore.CallConfig
	err      error // khác nil thì Generate luôn trả lỗi này
	cancel   context.CancelFunc
	cancelAt int
}

func (m *scriptedModel) Generate(_ context.Context, messages []agentcore.Message, _ []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	var cfg agentcore.CallConfig
	for _, o := range opts {
		o(&cfg)
	}
	m.lastCfg = cfg
	m.lastMsgs = messages
	m.calls++
	if m.cancel != nil && m.cancelAt > 0 && m.calls >= m.cancelAt {
		m.cancel()
	}
	if m.err != nil {
		return nil, m.err
	}
	i := m.calls - 1
	if i >= len(m.replies) {
		i = len(m.replies) - 1
	}
	return &agentcore.LLMResponse{Message: agentcore.Message{
		Role:    agentcore.RoleAssistant,
		Content: []agentcore.ContentBlock{agentcore.TextBlock(m.replies[i])},
	}}, nil
}

func (m *scriptedModel) GenerateStream(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	return nil, nil
}

func (m *scriptedModel) SupportsTools() bool { return false }

// Thử lại có phản hồi: lượt đầu trả JSON hỏng, lượt hai mới hợp lệ. Normalize phải thành công, và hội thoại lượt hai có mang
// đầu ra hỏng của lượt trước cùng gợi ý sửa (có phản hồi, không phải thử lại mù).
func TestNormalize_FeedbackRetryRecovers(t *testing.T) {
	model := &scriptedModel{replies: []string{
		"đây không phải JSON",
		`{"structured":{"genre":"","forbidden_chars":[],"forbidden_phrases":["ở một mức độ nào đó"],"fatigue_words":[]},"preferences":"","uncertain":[]}`,
	}}
	n := NewNormalizer(model)

	cand, err := n.Normalize(t.Context(), "startup_prompt", "không được viết \"ở một mức độ nào đó\"")
	if err != nil {
		t.Fatalf("lượt hai đã trả JSON hợp lệ, không được thất bại: %v", err)
	}
	if len(cand.Structured.ForbiddenPhrases) != 1 {
		t.Fatalf("phải phân tích ra forbidden_phrases, got %+v", cand.Structured)
	}
	if model.calls != 2 {
		t.Fatalf("phải thành công ở lần thứ 2, thực tế gọi %d lần", model.calls)
	}

	var sawBad, sawHint bool
	for _, msg := range model.lastMsgs {
		text := msg.TextContent()
		if text == "đây không phải JSON" {
			sawBad = true
		}
		if strings.Contains(text, "JSON Schema") && strings.Contains(text, "Lỗi: ") {
			sawHint = true
		}
	}
	if !sawBad || !sawHint {
		t.Errorf("lượt hai phải gộp đầu ra hỏng lượt trước và gợi ý sửa, sawBad=%v sawHint=%v", sawBad, sawHint)
	}
	system := model.lastMsgs[0].TextContent()
	if !strings.Contains(system, "<output-json-schema>") || !strings.Contains(system, `"fatigue_words"`) {
		t.Fatalf("prompt contract phải tự nối schema từ Contract:\n%s", system)
	}
}

// Chuẩn hóa không ghi đè thinking mặc định của mô hình; mô hình chat thường sẽ từ chối off tường minh.
func TestNormalize_LeavesThinkingUnspecifiedAndReservesTokens(t *testing.T) {
	model := &scriptedModel{replies: []string{`{"structured":{"genre":"","forbidden_chars":[],"forbidden_phrases":[],"fatigue_words":[]},"preferences":"x","uncertain":[]}`}}
	n := NewNormalizer(model)

	if _, err := n.Normalize(t.Context(), "startup_prompt", "một quy tắc tùy ý"); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if model.lastCfg.ThinkingLevel != agentcore.ThinkingAuto {
		t.Errorf("không được gửi tham số thinking, got %q", model.lastCfg.ThinkingLevel)
	}
	if model.lastCfg.MaxTokens != normalizeMaxTokens {
		t.Errorf("max_tokens phải là %d, got %d", normalizeMaxTokens, model.lastCfg.MaxTokens)
	}
}

// JSON hỏng toàn bộ: không có giới hạn số lần cố định, liên tục phản hồi hỏi lại cho tới khi context bị hủy.
func TestNormalize_FeedbackRetryContinuesUntilContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	model := &scriptedModel{replies: []string{"hỏng"}, cancel: cancel, cancelAt: 4}
	n := NewNormalizer(model)

	_, err := n.Normalize(ctx, "startup_prompt", "mỗi chương 1200 chữ")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("vòng tự sửa phải do context kết thúc, nhận %v", err)
	}
	if model.calls != 4 {
		t.Fatalf("trước khi context bị hủy phải gọi liên tục, thực tế %d", model.calls)
	}
}

type terminalTestError struct{}

func (terminalTestError) Error() string   { return "401 authentication failed" }
func (terminalTestError) Retryable() bool { return false }

type retryableTestError struct{}

func (retryableTestError) Error() string             { return "provider unavailable" }
func (retryableTestError) Retryable() bool           { return true }
func (retryableTestError) RetryAfter() time.Duration { return time.Millisecond }

// Lỗi chấm dứt (401…) không được thử lại mù: gọi đúng 1 lần rồi trả lỗi.
func TestNormalize_TerminalErrorStopsImmediately(t *testing.T) {
	model := &scriptedModel{err: terminalTestError{}}
	n := NewNormalizer(model)

	_, err := n.Normalize(t.Context(), "startup_prompt", "quy tắc")
	if err == nil || !errors.As(err, &terminalTestError{}) {
		t.Fatalf("phải lộ ra lỗi chấm dứt: %v", err)
	}
	if model.calls != 1 {
		t.Fatalf("lỗi chấm dứt không được thử lại, thực tế gọi %d lần", model.calls)
	}
}

// Lỗi request retryable do llmretry lùi dần rồi thử lại.
type flakyModel struct {
	scriptedModel
	failures int
}

func (m *flakyModel) Generate(ctx context.Context, msgs []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	if m.scriptedModel.calls < m.failures {
		m.scriptedModel.calls++
		return nil, retryableTestError{}
	}
	return m.scriptedModel.Generate(ctx, msgs, tools, opts...)
}

func TestNormalize_RetryableErrorRecovers(t *testing.T) {
	model := &flakyModel{
		scriptedModel: scriptedModel{replies: []string{`{"structured":{"genre":"","forbidden_chars":[],"forbidden_phrases":[],"fatigue_words":[]},"preferences":"x","uncertain":[]}`}},
		failures:      2,
	}
	n := NewNormalizer(model)
	cand, err := n.Normalize(t.Context(), "startup_prompt", "quy tắc")
	if err != nil || cand.Preferences != "x" {
		t.Fatalf("sau khi lùi dần phải thành công: %+v %v", cand, err)
	}
}

// nativeRulesModel khai báo hỗ trợ JSON Schema gốc.
type nativeRulesModel struct {
	*scriptedModel
}

func (m *nativeRulesModel) Capabilities() llm.Capabilities {
	return llm.Capabilities{
		Provider:   "openai",
		Model:      "gpt-test",
		Structured: llm.StructuredCapabilities{JSONSchema: llm.SupportYes, Strict: llm.SupportYes},
	}
}

func TestNormalize_NativeSendsSchemaAndRejectsFences(t *testing.T) {
	// Chế độ gốc: schema đi vào request; JSON trần thì thành công.
	model := &nativeRulesModel{&scriptedModel{replies: []string{
		`{"structured":{"genre":"","forbidden_chars":[],"forbidden_phrases":[],"fatigue_words":[]},"preferences":"x","uncertain":[]}`,
	}}}
	n := NewNormalizer(model)
	cand, err := n.Normalize(t.Context(), "startup_prompt", "quy tắc")
	if err != nil || cand.Preferences != "x" {
		t.Fatalf("chuẩn hóa native thất bại: %+v %v", cand, err)
	}
	rf := model.lastCfg.ResponseFormat
	if rf == nil || rf.JSONSchema == nil || rf.JSONSchema.Name != "userrules_normalize" {
		t.Fatalf("chế độ native phải gửi schema: %+v", rf)
	}
	if got := model.lastMsgs[0].TextContent(); got != normalizerSystemPrompt {
		t.Fatalf("chế độ native không được tiêm lặp schema vào prompt:\n%s", got)
	}

	// Đầu ra bọc hàng rào = vi phạm hợp đồng: báo lỗi ngay, không đi qua extractJSON, không hỏi lại.
	fenced := &nativeRulesModel{&scriptedModel{replies: []string{
		"```json\n{\"structured\":{},\"preferences\":\"x\",\"uncertain\":[]}\n```",
	}}}
	n = NewNormalizer(fenced)
	_, err = n.Normalize(t.Context(), "startup_prompt", "quy tắc")
	if err == nil || !strings.Contains(err.Error(), "vi phạm hợp đồng") {
		t.Fatalf("kỳ vọng lỗi vi phạm hợp đồng, got %v", err)
	}
	if fenced.calls != 1 {
		t.Fatalf("vi phạm hợp đồng không được hỏi lại, thực tế %d lần", fenced.calls)
	}
}
