package ctxpack

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
	corecontext "github.com/voocel/agentcore/context"
	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

func TestWriterRestoreIncludesOptionalDataWarnings(t *testing.T) {
	s := seededWriterStore(t)
	if err := os.WriteFile(filepath.Join(s.Dir(), "meta", "style_rules.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	text, ok, err := buildWriterRestoreText(s, restoreBudgetTokens)
	if err != nil {
		t.Fatalf("dữ liệu phụ trợ hỏng không được chặn việc khôi phục ngữ cảnh: %v", err)
	}
	if !ok || !strings.Contains(text, "Cảnh báo dữ liệu") || !strings.Contains(text, "style_rules") {
		t.Fatalf("ngữ cảnh khôi phục phải cho model thấy cảnh báo đọc dữ liệu: %q", text)
	}
}

func TestStoreSummaryCompactApplyFallsBackWhenStoreDataInsufficient(t *testing.T) {
	dir := t.TempDir()
	s := storepkg.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Save(&domain.Progress{
		Phase:             domain.PhaseWriting,
		CurrentChapter:    1,
		TotalChapters:     3,
		CompletedChapters: nil,
	}); err != nil {
		t.Fatalf("Save progress: %v", err)
	}

	strategy := NewStoreSummaryCompact(StoreSummaryCompactConfig{Store: s, KeepRecentTokens: 20})
	msgs := []agentcore.AgentMessage{
		agentcore.UserMsg(strings.Repeat("ngữ cảnh cũ", 40)),
		agentcore.Message{
			Role:    agentcore.RoleAssistant,
			Content: []agentcore.ContentBlock{agentcore.TextBlock(strings.Repeat("phản hồi cũ", 40))},
		},
	}

	out, result, err := strategy.Apply(context.Background(), msgs, msgs, corecontext.Budget{
		Tokens:    corecontext.EstimateTotal(msgs),
		Window:    64,
		Threshold: 16,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if result.Applied {
		t.Fatal("expected no-op when persistent memory is insufficient")
	}
	if len(out) != len(msgs) {
		t.Fatalf("expected messages unchanged, got %d", len(out))
	}
}

func TestWriterRestorePackRefreshReusesStoreBuilder(t *testing.T) {
	s := seededWriterStore(t)
	pack := &WriterRestorePack{}
	pack.Refresh(s)

	msg, ok, err := pack.buildMessage(restoreBudgetTokens)
	if err != nil {
		t.Fatalf("buildMessage: %v", err)
	}
	if !ok {
		t.Fatal("expected restore pack message")
	}
	text := msg.TextContent()
	if !strings.Contains(text, "<post-compact-context>") {
		t.Fatalf("expected wrapped restore context, got %q", text)
	}
	if !strings.Contains(text, "Vấn đề thẩm định chờ sửa") {
		t.Fatalf("expected pending review section, got %q", text)
	}
	if !strings.Contains(text, "Kế hoạch chương hiện tại") {
		t.Fatalf("expected chapter plan section, got %q", text)
	}

	if _, _, err := pack.buildMessage(0); err == nil {
		t.Fatal("expected an explicit error when the restore pack does not fit")
	}
}

func seededWriterStore(t *testing.T) *storepkg.Store {
	t.Helper()

	s := storepkg.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Save(&domain.Progress{
		Phase:             domain.PhaseWriting,
		CurrentChapter:    3,
		TotalChapters:     6,
		CompletedChapters: []int{1, 2},
		Flow:              domain.FlowWriting,
	}); err != nil {
		t.Fatalf("Save progress: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Chương 1", CoreEvent: "mở màn"},
		{Chapter: 2, Title: "Chương 2", CoreEvent: "xung đột leo thang"},
		{Chapter: 3, Title: "Chương 3", CoreEvent: "truy tìm manh mối", Scenes: []string{"nhân vật chính điều tra vụ mất tích", "phát hiện manh mối kho cũ"}},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Drafts.SaveChapterPlan(domain.ChapterPlan{
		Chapter:    3,
		Title:      "Chương 3",
		Goal:       "thúc đẩy điều tra vụ mất tích",
		Conflict:   "nhân vật chính và đồng đội bất đồng hướng điều tra",
		Hook:       "phát hiện băng ghi âm nghi ngờ trong kho",
		EmotionArc: "từ nghi ngờ đến căng thẳng",
	}); err != nil {
		t.Fatalf("SaveChapterPlan: %v", err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter:    1,
		Summary:    "nhân vật chính nhận nhiệm vụ, phát hiện vụ mất tích không đơn giản.",
		Characters: []string{"Lâm Lam", "Chu Sách"},
		KeyEvents:  []string{"nhiệm vụ được thành lập"},
	}); err != nil {
		t.Fatalf("SaveSummary 1: %v", err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter:    2,
		Summary:    "hai người truy tìm bến cũ, manh mối chỉ đến kho bỏ hoang.",
		Characters: []string{"Lâm Lam", "Chu Sách", "chú Trần"},
		KeyEvents:  []string{"xung đột bến cũ", "manh mối kho xuất hiện"},
	}); err != nil {
		t.Fatalf("SaveSummary 2: %v", err)
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "tape", Description: "băng ghi âm mà người mất tích để lại", PlantedAt: 2, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}
	if err := s.World.SaveTimeline([]domain.TimelineEvent{
		{Chapter: 2, Time: "ban đêm", Event: "đối đầu tại bến cũ", Characters: []string{"Lâm Lam", "Chu Sách"}},
	}); err != nil {
		t.Fatalf("SaveTimeline: %v", err)
	}
	if err := s.World.SaveStyleRules(domain.WritingStyleRules{
		Prose:  []string{"câu hơi ngắn, giữ cảm giác áp bức"},
		Taboos: []string{"tránh giải thích trực tiếp bí ẩn"},
	}); err != nil {
		t.Fatalf("SaveStyleRules: %v", err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{
		Chapter: 2,
		Scope:   "chapter",
		Verdict: "polish",
		Summary: "Kết thúc Chương 2 dẫn dắt hơi vội, cần bổ sung thêm một nhịp cảm giác áp bức trước kho.",
		Issues: []domain.ConsistencyIssue{
			{
				Type:        "pacing",
				Severity:    "warning",
				Description: "manh mối kho xuất hiện quá nhanh, tích áp huyền bí chưa đủ.",
				Suggestion:  "thêm một đoạn do dự và miêu tả áp bức môi trường trước khi vào kho.",
			},
		},
		ContractMisses: []string{"móc câu cuối chương chưa đủ mạnh"},
	}); err != nil {
		t.Fatalf("Save chapter review: %v", err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{
		Chapter: 2,
		Scope:   "global",
		Verdict: "polish",
		Summary: "Tiết tấu cuối Chương 2 hơi nhanh, manh mối kho cần tích áp thêm một nhịp.",
	}); err != nil {
		t.Fatalf("SaveReview: %v", err)
	}
	return s
}

func toolGroup(id, name, result string) []agentcore.AgentMessage {
	return []agentcore.AgentMessage{
		agentcore.Message{
			Role:    agentcore.RoleAssistant,
			Content: []agentcore.ContentBlock{agentcore.ToolCallBlock(agentcore.ToolCall{ID: id, Name: name, Args: []byte(`{}`)})},
		},
		agentcore.ToolResultMsg(id, []byte(strconv.Quote(result)), false),
	}
}

// Một lần chạy của Writer chỉ có một tin nhắn nhiệm vụ, còn lại toàn là nhóm công cụ: việc nén phải rơi vào bên trong vòng lặp công cụ,
// bản tóm tắt lấy từ sự thật trong store, văn bản nhiệm vụ đi theo bản tóm tắt, nén lần nữa cũng không được mất.
func TestStoreSummaryCompactCompactsToolLoop(t *testing.T) {
	const task = "làm lại chương 3: đoạn kết phải nối tiếp manh mối kho của chương 2\n\nBổ sung: cuối chương để một móc câu"
	strategy := NewStoreSummaryCompact(StoreSummaryCompactConfig{
		Store:              seededWriterStore(t),
		KeepRecentTokens:   600,
		SummaryTokenBudget: 2000,
	})
	msgs := []agentcore.AgentMessage{agentcore.UserMsg(task)}
	for i := 1; i <= 6; i++ {
		msgs = append(msgs, toolGroup("t"+strconv.Itoa(i), "read_chapter", strings.Repeat("a", 1600))...)
	}

	compact := func(in []agentcore.AgentMessage) []agentcore.AgentMessage {
		out, result, err := strategy.Apply(context.Background(), in, in, corecontext.Budget{
			Tokens: corecontext.EstimateTotal(in), Window: 4000, Threshold: 1000,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !result.Applied || result.Info == nil || result.Info.CompactedCount <= 0 {
			t.Fatalf("store summary must apply inside a tool loop, got %+v", result)
		}
		summary, ok := out[0].(corecontext.ContextSummary)
		if !ok || !strings.Contains(summary.Summary, taskHeading+task+"\n\n## ") {
			t.Fatalf("summary must carry the task section verbatim, got %T", out[0])
		}
		for _, want := range []string{"Tóm tắt chương gần đây", "Kế hoạch chương hiện tại", "Phục bút đang hoạt động", "Vấn đề thẩm định chờ sửa", "manh mối kho cần tích áp thêm một nhịp"} {
			if !strings.Contains(summary.Summary, want) {
				t.Fatalf("expected %q in store checkpoint", want)
			}
		}
		if next, ok := out[1].(agentcore.Message); !ok || !next.HasToolCalls() {
			t.Fatalf("kept suffix must start with a tool call, got %T", out[1])
		}
		return out
	}

	first := compact(msgs)
	if len(first) >= len(msgs) {
		t.Fatalf("expected compaction, %d -> %d", len(msgs), len(first))
	}
	compact(append(first, toolGroup("t7", "read_chapter", strings.Repeat("a", 1600))...))

	// Ở giữa đi qua FullSummary: LLM viết lại tóm tắt theo định dạng WriterSummaryPrompt, nhiệm vụ vẫn nằm ở một mục cố định
	llmSummary := corecontext.ContextSummary{Summary: taskHeading + task + "\n\n## Tiến độ hiện tại\nchương 3 đang viết"}
	compact(append([]agentcore.AgentMessage{llmSummary}, msgs[1:]...))
}
