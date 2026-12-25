package arbiter

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/llm"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

// scriptedModel trả văn bản định sẵn theo thứ tự lời gọi.
type scriptedModel struct {
	outputs        []string
	idx            int64
	lastCfg        agentcore.CallConfig
	lastMsgs       []agentcore.Message
	rejectThinking bool
	cancel         context.CancelFunc
	cancelAt       int
}

func (m *scriptedModel) take() string {
	i := int(atomic.AddInt64(&m.idx, 1) - 1)
	if m.cancel != nil && m.cancelAt > 0 && i+1 >= m.cancelAt {
		m.cancel()
	}
	if i >= len(m.outputs) {
		return m.outputs[len(m.outputs)-1]
	}
	return m.outputs[i]
}

func (m *scriptedModel) Generate(_ context.Context, messages []agentcore.Message, _ []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	m.lastCfg = agentcore.ResolveCallConfig(opts)
	m.lastMsgs = messages
	if m.rejectThinking && m.lastCfg.ThinkingLevel != agentcore.ThinkingAuto {
		return nil, errors.New("thinking is only supported for reasoning chat models")
	}
	return &agentcore.LLMResponse{Message: agentcore.Message{
		Role:    agentcore.RoleAssistant,
		Content: []agentcore.ContentBlock{agentcore.TextBlock(m.take())},
	}}, nil
}

func TestDecidePlanStartDoesNotSendThinkingToChatModel(t *testing.T) {
	m := &scriptedModel{outputs: []string{
		`{"planner":"architect_short","task":"hoạch định truyện ngắn","reason":"độ dài ngắn"}`,
	}, rejectThinking: true}
	if _, err := DecidePlanStart(t.Context(), m, "sys", "viết một truyện ngắn", ""); err != nil {
		t.Fatalf("decide: %v", err)
	}
	if m.lastCfg.ThinkingLevel != agentcore.ThinkingAuto {
		t.Fatalf("Arbiter không được gửi tham số thinking cho model chat thường, got %q", m.lastCfg.ThinkingLevel)
	}
	if m.lastCfg.MaxTokens != decideMaxTokens {
		t.Fatalf("max_tokens = %d, want %d", m.lastCfg.MaxTokens, decideMaxTokens)
	}
}

func TestDecidePromptContractAppendsSchema(t *testing.T) {
	m := &scriptedModel{outputs: []string{
		`{"planner":"architect_short","task":"hoạch định truyện ngắn","reason":"độ dài ngắn"}`,
	}}
	const semanticPrompt = "Chỉ dựa vào yêu cầu để chọn cách hoạch định."
	if _, err := DecidePlanStart(t.Context(), m, semanticPrompt, "viết một truyện ngắn", ""); err != nil {
		t.Fatal(err)
	}
	got := m.lastMsgs[0].TextContent()
	for _, want := range []string{semanticPrompt, "<output-json-schema>", `"planner"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("prompt contract thiếu %q:\n%s", want, got)
		}
	}
}

func (m *scriptedModel) GenerateStream(ctx context.Context, msgs []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	resp, _ := m.Generate(ctx, msgs, tools, opts...)
	ch := make(chan agentcore.StreamEvent, 1)
	ch <- agentcore.StreamEvent{Type: agentcore.StreamEventDone, Message: resp.Message}
	close(ch)
	return ch, nil
}

func (m *scriptedModel) SupportsTools() bool { return true }

type retryableTestError struct {
	retryable bool
}

func (e retryableTestError) Error() string             { return "provider unavailable" }
func (e retryableTestError) Retryable() bool           { return e.retryable }
func (e retryableTestError) RetryAfter() time.Duration { return time.Millisecond }

type failingThenValidModel struct {
	failures int64
	calls    int64
}

func (m *failingThenValidModel) Generate(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	call := atomic.AddInt64(&m.calls, 1)
	if call <= m.failures {
		return nil, retryableTestError{retryable: true}
	}
	return &agentcore.LLMResponse{Message: agentcore.Message{
		Role: agentcore.RoleAssistant,
		Content: []agentcore.ContentBlock{agentcore.TextBlock(
			`{"planner":"architect_short","task":"hoạch định truyện ngắn","reason":"độ dài ngắn"}`)},
	}}, nil
}

func (m *failingThenValidModel) GenerateStream(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	return nil, errors.New("unused")
}

func (m *failingThenValidModel) SupportsTools() bool { return true }

func TestDecidePlanStart_ValidAndFeedbackRetry(t *testing.T) {
	// Đầu ra lần một không hợp lệ (sai planner), lần hai có hàng rào nhưng hợp lệ — thử lại kèm phản hồi và trích JSON đều phải chạy.
	m := &scriptedModel{outputs: []string{
		`{"planner":"writer","task":"x","reason":"r"}`,
		"```json\n{\"planner\":\"architect_short\",\"task\":\"viết truyện ngắn huyền nghi 20 chương……\",\"reason\":\"người dùng yêu cầu rõ truyện ngắn\"}\n```",
	}}
	d, err := DecidePlanStart(context.Background(), m, "sys", "truyện ngắn huyền nghi 20 chương", "suspense")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if d.Planner != "architect_short" || !strings.Contains(d.Task, "huyền nghi") {
		t.Fatalf("phán định sai: %+v", d)
	}
	if got := atomic.LoadInt64(&m.idx); got != 2 {
		t.Fatalf("phải gọi đúng 2 lần (1 không hợp lệ + 1 thử lại thành công), got %d", got)
	}
}

func TestDecide_InvalidOutputContinuesUntilContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &scriptedModel{outputs: []string{"hoàn toàn không phải JSON"}, cancel: cancel, cancelAt: 4}
	if _, err := DecidePlanStart(ctx, m, "sys", "yêu cầu", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("vòng tự sửa phải kết thúc do context, got %v", err)
	}
	if got := atomic.LoadInt64(&m.idx); got != 4 {
		t.Fatalf("trước khi context bị huỷ phải tiếp tục gọi, got %d", got)
	}
}

func TestDecide_RetryableModelErrorReportsSharedProgress(t *testing.T) {
	m := &failingThenValidModel{failures: 8}
	var progress []agentcore.ProgressPayload
	ctx := agentcore.WithToolProgress(context.Background(), func(p agentcore.ProgressPayload) {
		progress = append(progress, p)
	})

	if _, err := DecidePlanStart(ctx, m, "sys", "yêu cầu", ""); err != nil {
		t.Fatalf("decide: %v", err)
	}
	if got := atomic.LoadInt64(&m.calls); got != 9 {
		t.Fatalf("model calls = %d, want 9", got)
	}
	if len(progress) != 8 || progress[7].Kind != agentcore.ProgressRetry || progress[7].Agent != "arbiter" || progress[7].Attempt != 8 || progress[7].MaxRetries != 0 {
		t.Fatalf("progress = %+v", progress)
	}
}

func TestDecide_NonRetryableModelErrorFailsImmediately(t *testing.T) {
	m := &errorModel{err: retryableTestError{retryable: false}}
	if _, err := DecidePlanStart(context.Background(), m, "sys", "yêu cầu", ""); err == nil {
		t.Fatal("non-retryable model error should fail")
	}
	if got := atomic.LoadInt64(&m.calls); got != 1 {
		t.Fatalf("model calls = %d, want 1", got)
	}
}

type errorModel struct {
	err   error
	calls int64
}

func (m *errorModel) Generate(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	atomic.AddInt64(&m.calls, 1)
	return nil, m.err
}

func (m *errorModel) GenerateStream(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	return nil, m.err
}

func (m *errorModel) SupportsTools() bool { return true }

func TestInterventionDecision_ValidateAgainst(t *testing.T) {
	writing := InterventionFacts{Phase: string(domain.PhaseWriting), CompletedChapters: 10}
	complete := InterventionFacts{Phase: string(domain.PhaseComplete), CompletedChapters: 10}

	cases := []struct {
		name    string
		d       InterventionDecision
		f       InterventionFacts
		wantErr bool
	}{
		{"quyết định rỗng", InterventionDecision{Reason: "r"}, writing, true},
		{"thiếu reason", InterventionDecision{Answer: "được"}, writing, true},
		{"loại truy vấn", InterventionDecision{Answer: "đã hoàn thành 10 chương", Reason: "truy vấn"}, writing, false},
		{"tổ hợp làm lại", InterventionDecision{
			Hold:     &AdvanceHoldOp{After: domain.AdvanceHoldAfterRewritesDrained, Reason: "viết lại giọng chương 3"},
			Dispatch: &DispatchOp{Agent: "editor", Task: "viết lại chương 3: giọng lạnh đi"},
			Reason:   "sửa chương đã viết",
		}, writing, false},
		{"đích phân công không hợp lệ", InterventionDecision{Dispatch: &DispatchOp{Agent: "coordinator", Task: "x"}, Reason: "r"}, writing, true},
		{"reopen trong giai đoạn viết", InterventionDecision{Reopen: &ReopenOp{Chapters: []int{3}}, Reason: "r"}, writing, true},
		{"reopen sau hoàn sách", InterventionDecision{Reopen: &ReopenOp{Chapters: []int{3}}, Reason: "làm lại"}, complete, false},
		{"reopen sau hoàn sách vượt biên", InterventionDecision{Reopen: &ReopenOp{Chapters: []int{99}}, Reason: "r"}, complete, true},
		{"phân công trực tiếp sau hoàn sách", InterventionDecision{Dispatch: &DispatchOp{Agent: "writer", Task: "x"}, Reason: "r"}, complete, true},
		{"giai đoạn hoạch định cấm writer", InterventionDecision{Dispatch: &DispatchOp{Agent: "writer", Task: "viết chương 1"}, Reason: "r"}, InterventionFacts{Phase: string(domain.PhaseOutline)}, true},
		{"giai đoạn hoạch định cho phép architect", InterventionDecision{Dispatch: &DispatchOp{Agent: "architect_long", Task: "bổ sung dàn ý"}, Reason: "r"}, InterventionFacts{Phase: string(domain.PhaseOutline)}, false},
		{"tạm dừng một lần thiếu điều kiện", InterventionDecision{Hold: &AdvanceHoldOp{Reason: "dừng"}, Reason: "r"}, writing, true},
		{"tạm dừng một lần thiếu tóm tắt", InterventionDecision{Hold: &AdvanceHoldOp{After: domain.AdvanceHoldAtBoundary}, Reason: "r"}, writing, true},
		{"tạm dừng ở chương mục tiêu", InterventionDecision{Hold: &AdvanceHoldOp{After: domain.AdvanceHoldAtChapter, TargetChapter: 15, Reason: "viết đến chương 15"}, Reason: "r"}, writing, false},
		{"chưa điền chương mục tiêu", InterventionDecision{Hold: &AdvanceHoldOp{After: domain.AdvanceHoldAtChapter, Reason: "viết đến chương mục tiêu"}, Reason: "r"}, writing, true},
		{"chương mục tiêu đã hoàn thành", InterventionDecision{Hold: &AdvanceHoldOp{After: domain.AdvanceHoldAtChapter, TargetChapter: 10, Reason: "viết đến chương 10"}, Reason: "r"}, writing, true},
		{"tạm dừng không theo mục tiêu lại kèm chương", InterventionDecision{Hold: &AdvanceHoldOp{After: domain.AdvanceHoldAtBoundary, TargetChapter: 15, Reason: "dừng"}, Reason: "r"}, writing, true},
		{"huỷ tạm dừng một lần", InterventionDecision{Hold: &AdvanceHoldOp{Cancel: true}, Answer: "tiếp tục", Reason: "r"}, writing, false},
		{"đặt tạm dừng một lần sau hoàn sách", InterventionDecision{Hold: &AdvanceHoldOp{After: domain.AdvanceHoldAtBoundary, Reason: "dừng"}, Reason: "r"}, complete, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.d.ValidateAgainst(tc.f)
			if (err != nil) != tc.wantErr {
				t.Fatalf("wantErr=%v got %v", tc.wantErr, err)
			}
		})
	}
}

func TestDecideInterventionAcceptsTargetChapterHold(t *testing.T) {
	m := &scriptedModel{outputs: []string{`{
		"answer":"sẽ viết liên tục đến chương 15 rồi tạm dừng",
		"rules":null,
		"hold":{"cancel":false,"after":"chapter","target_chapter":15,"reason":"viết xong chương 15 thì tạm dừng"},
		"reopen":null,
		"dispatch":null,
		"reason":"người dùng chỉ định điểm dừng cho một lần chạy"
	}`}}
	d, err := DecideIntervention(t.Context(), m, "sys", InterventionFacts{
		Phase: string(domain.PhaseWriting), CompletedChapters: 10, NextChapter: 11,
	}, "viết đến chương 15")
	if err != nil {
		t.Fatal(err)
	}
	if d.Hold == nil || d.Hold.After != domain.AdvanceHoldAtChapter || d.Hold.TargetChapter != 15 {
		t.Fatalf("giải mã hold theo chương mục tiêu sai: %+v", d.Hold)
	}
}

func TestFailureDecision_Validate(t *testing.T) {
	facts := FailureFacts{Kind: "worker_failure", Phase: string(domain.PhaseWriting)}
	ok := FailureDecision{Action: "reroute", Dispatch: &DispatchOp{Agent: "architect_long", Task: "chạy expand_next_arc trước"}, Reason: "lỗi đã chỉ ra lối ra"}
	if err := ok.ValidateAgainst(facts); err != nil {
		t.Fatalf("reroute hợp lệ bị từ chối: %v", err)
	}
	bad := FailureDecision{Action: "reroute", Reason: "r"}
	if err := bad.ValidateAgainst(facts); err == nil {
		t.Fatal("reroute không có dispatch phải bị từ chối")
	}
	if err := (&FailureDecision{Action: "escalate", Reason: "r"}).ValidateAgainst(facts); err == nil {
		t.Fatal("action không hợp lệ phải bị từ chối")
	}
	planning := FailureFacts{Kind: "worker_failure", Phase: string(domain.PhaseOutline)}
	writer := FailureDecision{Action: "reroute", Dispatch: &DispatchOp{Agent: "writer", Task: "viết chương 1"}, Reason: "thử né hoạch định"}
	if err := writer.ValidateAgainst(planning); err == nil {
		t.Fatal("phán định thất bại không được phân công writer trong giai đoạn hoạch định")
	}
}

func TestCollectInterventionFacts(t *testing.T) {
	st := storepkg.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := st.Progress.Init(30); err != nil {
		t.Fatalf("progress: %v", err)
	}
	if err := st.Book.Save(domain.BookMetadata{Title: "Sách thử", Synopsis: "giới thiệu thử"}); err != nil {
		t.Fatalf("book: %v", err)
	}
	if err := st.RunMeta.Init("default", "openrouter", "m"); err != nil {
		t.Fatalf("run meta: %v", err)
	}
	if err := st.RunMeta.SetAdvanceMode(domain.ChapterAdvanceReview); err != nil {
		t.Fatalf("advance mode: %v", err)
	}
	if err := st.RunMeta.SetAdvanceHold(domain.AdvanceHold{After: domain.AdvanceHoldAtChapter, TargetChapter: 20, Reason: "viết đến chương 20"}); err != nil {
		t.Fatalf("advance hold: %v", err)
	}
	if _, err := st.Decisions.Append(storepkg.DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "can thiệp lần trước", Reason: "đã vào hàng đợi"}); err != nil {
		t.Fatalf("append decision: %v", err)
	}

	f, err := CollectInterventionFacts(st)
	if err != nil {
		t.Fatalf("CollectInterventionFacts: %v", err)
	}
	if f.Title != "Sách thử" {
		t.Fatalf("facts phải có tên sách, got %+v", f)
	}
	if len(f.RecentDecisions) != 1 || f.RecentDecisions[0].Input != "can thiệp lần trước" {
		t.Fatalf("thiếu ký ức can thiệp: %+v", f.RecentDecisions)
	}
	if f.AdvanceMode != string(domain.ChapterAdvanceReview) || !f.HasAdvanceHold || f.AdvanceHoldAfter != string(domain.AdvanceHoldAtChapter) || f.AdvanceHoldTargetChapter != 20 {
		t.Fatalf("thiếu sự thật điều khiển tiến độ: %+v", f)
	}
	if len(f.FoundationMissing) == 0 {
		t.Fatal("sách mới phải có mục thiết định nền tảng còn thiếu")
	}

	// /reopen là sự thật liệt kê được, bắt buộc vào facts: sách mở lại đã viết đầy số chương, thiếu nó model sẽ
	// suy từ completed=total ra "đã hoàn tất", phớt lờ phase=writing (sự cố thực tế).
	if err := st.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatalf("phase: %v", err)
	}
	if err := st.Progress.MarkComplete(); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := st.Progress.ReopenContinue(); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	f, err = CollectInterventionFacts(st)
	if err != nil {
		t.Fatalf("CollectInterventionFacts after reopen: %v", err)
	}
	if f.ReopenCount != 1 || f.Phase != string(domain.PhaseWriting) {
		t.Fatalf("thiếu sự thật mở lại: phase=%s reopen_count=%d", f.Phase, f.ReopenCount)
	}
}

func TestCollectInterventionFactsDoesNotExposeLayeredEstimateAsTotal(t *testing.T) {
	st := storepkg.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(66); err != nil {
		t.Fatal(err)
	}
	volumes := []domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Arcs: []domain.ArcOutline{
			{Index: 1, Title: "Cung hiện tại", Chapters: []domain.OutlineEntry{{Title: "một"}, {Title: "hai"}}},
			{Index: 2, Title: "Cung khung", EstimatedChapters: 64},
		},
	}}
	if err := st.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	p, err := st.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	p.Layered = true
	if err := st.Progress.Save(p); err != nil {
		t.Fatal(err)
	}

	facts, err := CollectInterventionFacts(st)
	if err != nil {
		t.Fatal(err)
	}
	if !facts.DynamicPlanning || facts.OutlinedChapters != 2 {
		t.Fatalf("sự thật hoạch định động sai: %+v", facts)
	}
	raw, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "total_chapters") || strings.Contains(string(raw), `:66`) {
		t.Fatalf("ước lượng nội bộ không được vào Arbiter như tổng số chương: %s", raw)
	}
}

func TestExtractJSON(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`: `{"a":1}`,
		"tiền tố ```json\n{\"a\":\"}\"}\n```": `{"a":"}"}`, // dấu ngoặc nhọn trong chuỗi không làm lệch cân bằng
		"không có đối tượng":                  "",
		`{"nested":{"b":2},"c":3} phần đuôi`:  `{"nested":{"b":2},"c":3}`,
	}
	for in, want := range cases {
		if got := llmcontract.ExtractJSONObject(in); got != want {
			t.Errorf("extractJSON(%q) = %q, want %q", in, got, want)
		}
	}
}

// nativeModel là model khai báo hỗ trợ JSON Schema native: decide phải đi nhánh native.
type nativeModel struct {
	*scriptedModel
	stop agentcore.StopReason
}

func (m *nativeModel) Capabilities() llm.Capabilities {
	return llm.Capabilities{
		Provider:   "openai",
		Model:      "gpt-test",
		Structured: llm.StructuredCapabilities{JSONSchema: llm.SupportYes, Strict: llm.SupportYes},
	}
}

func (m *nativeModel) Generate(ctx context.Context, msgs []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	resp, err := m.scriptedModel.Generate(ctx, msgs, tools, opts...)
	if resp != nil && m.stop != "" {
		resp.Message.StopReason = m.stop
	}
	return resp, err
}

// Kiểm thử hợp đồng (RFC §11.1): gốc là object, mọi thuộc tính (kể cả lồng) đều required, dispatch là đối tượng nullable.
func TestContractSchemasAreStrictReady(t *testing.T) {
	for _, c := range []llmcontract.Contract{planStartContract, failureContract, interventionContract} {
		if c.Schema["type"] != "object" {
			t.Fatalf("%s: gốc phải là object", c.Name)
		}
		if err := llmcontract.ValidateStrictReady(c.Schema); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if len(c.Fingerprint()) != 12 {
			t.Fatalf("%s: fingerprint bất thường: %q", c.Name, c.Fingerprint())
		}
	}
	dispatch := failureContract.Schema["properties"].(map[string]any)["dispatch"].(map[string]any)
	types, ok := dispatch["type"].([]string)
	if !ok || !slices.Contains(types, "null") || !slices.Contains(types, "object") {
		t.Fatalf("dispatch phải là đối tượng nullable: %v", dispatch["type"])
	}
	var d FailureDecision
	if err := json.Unmarshal([]byte(`{"action":"retry","dispatch":null,"reason":"lỗi tạm thời"}`), &d); err != nil {
		t.Fatalf("mẫu chứa dispatch:null phải giải mã được: %v", err)
	}
	if err := d.ValidateAgainst(FailureFacts{Phase: "writing"}); err != nil {
		t.Fatalf("mẫu phải qua kiểm tra: %v", err)
	}
}

func TestDecideNativeSendsSchemaAndDecodesFullOutput(t *testing.T) {
	m := &nativeModel{scriptedModel: &scriptedModel{outputs: []string{
		`{"planner":"architect_short","task":"hoạch định truyện ngắn","reason":"độ dài ngắn"}`,
	}}}
	const semanticPrompt = "Chỉ dựa vào yêu cầu để chọn cách hoạch định."
	d, err := DecidePlanStart(t.Context(), m, semanticPrompt, "viết một truyện ngắn", "")
	if err != nil || d.Planner != "architect_short" {
		t.Fatalf("phán định native thất bại: %+v %v", d, err)
	}
	rf := m.lastCfg.ResponseFormat
	if rf == nil || rf.Type != agentcore.ResponseFormatJSONSchema || rf.JSONSchema == nil {
		t.Fatalf("chế độ native phải gửi response_format: %+v", rf)
	}
	if rf.JSONSchema.Name != "arbiter_plan_start" || rf.JSONSchema.Strict == nil || !*rf.JSONSchema.Strict {
		t.Fatalf("tham số schema không khớp: %+v", rf.JSONSchema)
	}
	if got := m.lastMsgs[0].TextContent(); got != semanticPrompt {
		t.Fatalf("chế độ native không được chèn lặp schema vào prompt:\n%s", got)
	}
}

// Ở chế độ native, giải mã thất bại = provider vi phạm hợp đồng: báo lỗi ngay, không dùng extractJSON cứu, không hỏi lại.
func TestDecideNativeFencedOutputIsContractViolation(t *testing.T) {
	m := &nativeModel{scriptedModel: &scriptedModel{outputs: []string{
		"```json\n{\"planner\":\"architect_short\",\"task\":\"x\",\"reason\":\"y\"}\n```",
	}}}
	_, err := DecidePlanStart(t.Context(), m, "sys", "viết một truyện ngắn", "")
	if err == nil || !strings.Contains(err.Error(), "vi phạm hợp đồng") {
		t.Fatalf("mong đợi lỗi vi phạm hợp đồng, got %v", err)
	}
	if m.idx != 1 {
		t.Fatalf("vi phạm hợp đồng không được hỏi lại, đã gọi %d lần", m.idx)
	}
}

// Ở chế độ native, kiểm tra nghiệp vụ thất bại vẫn hỏi lại kèm phản hồi, và yêu cầu hỏi lại giữ schema.
func TestDecideNativeValidateFailureFeedbackKeepsSchema(t *testing.T) {
	m := &nativeModel{scriptedModel: &scriptedModel{outputs: []string{
		`{"action":"reroute","dispatch":null,"reason":"cần đổi hướng"}`,
		`{"action":"retry","dispatch":null,"reason":"lỗi tạm thời, thử lại được"}`,
	}}}
	d, err := DecideFailure(t.Context(), m, "sys", FailureFacts{Kind: "worker_failure", Phase: "writing"})
	if err != nil || d.Action != "retry" {
		t.Fatalf("hỏi lại kèm phản hồi phải thành công: %+v %v", d, err)
	}
	if m.idx != 2 {
		t.Fatalf("phải gọi đúng hai lần, got %d", m.idx)
	}
	if m.lastCfg.ResponseFormat == nil {
		t.Fatal("yêu cầu hỏi lại bị mất schema")
	}
}

// Chế độ native phân loại lý do kết thúc trước: bị cắt/từ chối/phản hồi rỗng là sự thật lỗi độc lập, không vào vòng hỏi lại.
func TestDecideNativeStopReasonClassification(t *testing.T) {
	cases := []struct {
		name    string
		output  string
		stop    agentcore.StopReason
		wantErr string
	}{
		{"length bị cắt", `{"planner":`, agentcore.StopReasonLength, "bị cắt"},
		{"safety từ chối", `không thể hỗ trợ`, agentcore.StopReasonSafety, "từ chối"},
		{"phản hồi rỗng", ``, agentcore.StopReasonStop, "rỗng"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &nativeModel{scriptedModel: &scriptedModel{outputs: []string{tc.output}}, stop: tc.stop}
			_, err := DecidePlanStart(t.Context(), m, "sys", "viết một truyện ngắn", "")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("mong đợi lỗi %q, got %v", tc.wantErr, err)
			}
			if m.idx != 1 {
				t.Fatalf("lý do kết thúc không được dẫn tới hỏi lại, đã gọi %d lần", m.idx)
			}
		})
	}
}

// marshalPayload thất bại phải lộ ra: âm thầm bịa {} sẽ khiến model phán đoán sai dựa trên sự thật giả.
func TestMarshalPayloadErrors(t *testing.T) {
	if _, err := marshalPayload(func() {}); err == nil {
		t.Fatal("tải không tuần tự hoá được phải báo lỗi")
	}
	s, err := marshalPayload(map[string]int{"a": 1})
	if err != nil || !strings.Contains(s, `"a"`) {
		t.Fatalf("tải bình thường: %q %v", s, err)
	}
}
