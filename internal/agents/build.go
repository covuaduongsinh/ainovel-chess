package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/voocel/agentcore"
	corecontext "github.com/voocel/agentcore/context"
	"github.com/voocel/agentcore/llm"
	"github.com/voocel/agentcore/subagent"
	"github.com/voocel/ainovel-cli/assets"
	"github.com/voocel/ainovel-cli/internal/agents/ctxpack"
	"github.com/voocel/ainovel-cli/internal/agents/guard"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/tools"
)

// agentToRole quy tên subagent về tên role mà ModelSet nhận biết.
// architect_short / architect_long dùng chung một cấu hình role architect.
// Đồng nghĩa với host.agentRoleName; vì build và host không phụ thuộc nhau nên mỗi bên giữ một bản.
func agentToRole(name string) string {
	if strings.HasPrefix(name, "architect_") {
		return "architect"
	}
	return name
}

// promptCacheBase dẫn xuất hash ngắn ổn định từ thư mục sách, làm tiền tố định danh cho prompt cache: cùng một cuốn sách
// dùng chung bucket định tuyến qua các lần khởi động lại tiến trình, và không lộ đường dẫn cục bộ cho provider. Hậu tố role do bên gọi nối vào,
// subagent mỗi lần spawn lại thêm "#seq" (một phiên một khoá).
func promptCacheBase(bookDir string) string {
	sum := sha256.Sum256([]byte(bookDir))
	return "nvl-" + hex.EncodeToString(sum[:6])
}

// subagentMaxRetries là giới hạn retry LLM của mọi Worker.
// Chiến lược backoff: lũy thừa (bị giới hạn bởi maxDelay), ưu tiên tuân theo server Retry-After.
// Công cụ chỉ khởi chạy sau khi tin nhắn Assistant hoàn chỉnh được commit, nên stream-idle / 503 /
// rung mạng ngắn có thể retry an toàn ngay trong Worker, không phát lại tác dụng phụ của công cụ.
const subagentMaxRetries = 7

// cacheControlEphemeral là mức TTL mặc định của điểm ngắt cache tường minh (provider mặc định 5m).
const cacheControlEphemeral = "ephemeral"

// UsageRecorder là callback dùng lượng tùy chọn của BuildWorkers; chữ ký giống OnMessage,
// được gọi mỗi tin nhắn agent, do lớp Host chịu trách nhiệm tổng hợp. task là văn bản nhiệm vụ của lần spawn này,
// đóng vai định danh phiên để việc phát hiện đứt chuỗi cache đặt lại mốc theo phiên.
// nil nghĩa là không theo dõi.
type UsageRecorder func(agentName, task string, msg agentcore.AgentMessage)

// ApplyThinking áp dụng cường độ suy luận của một vai trò cụ thể vào Worker (dùng cho điều chỉnh /model runtime).
// architect → hai subagent architect_*; writer/editor → subagent tương ứng.
// level rỗng = giữ mặc định model/provider. Tên role khác bị bỏ qua.
type ApplyThinking func(role string, level agentcore.ThinkingLevel)

// ParseThinkingLevel chuyển chuỗi cấu hình thành agentcore.ThinkingLevel.
// "" hợp lệ (= không ghi đè/kế thừa); còn lại phải là một trong off/low/medium/high/xhigh/max,
// ngược lại trả error (lúc khởi động thì hạ về rỗng và warn, lúc chạy thì hiển thị error cho người dùng).
func ParseThinkingLevel(s string) (agentcore.ThinkingLevel, error) {
	lv := agentcore.NormalizeThinkingLevel(agentcore.ThinkingLevel(s))
	switch lv {
	case "", agentcore.ThinkingOff, agentcore.ThinkingLow, agentcore.ThinkingMedium,
		agentcore.ThinkingHigh, agentcore.ThinkingXHigh, agentcore.ThinkingMax:
		return lv, nil
	default:
		return "", fmt.Errorf("cường độ suy luận không hợp lệ %q (chọn: off/low/medium/high/xhigh/max)", s)
	}
}

func ResolveThinkingForModel(model agentcore.ChatModel, level agentcore.ThinkingLevel) (agentcore.ThinkingLevel, bool) {
	level = agentcore.NormalizeThinkingLevel(level)
	// Với model chat thường không hỗ trợ thinking, off tường minh không phải no-op mà là tham số không hợp lệ.
	if cp, ok := model.(llm.CapabilityProvider); ok && cp.Capabilities().Thinking.Supported == llm.SupportNo {
		return agentcore.ThinkingAuto, level == agentcore.ThinkingAuto
	}
	return llm.ThinkingPolicyFor(model).Resolve(level)
}

func AvailableThinkingForModel(model agentcore.ChatModel) []agentcore.ThinkingLevel {
	if cp, ok := model.(llm.CapabilityProvider); ok && cp.Capabilities().Thinking.Supported == llm.SupportNo {
		return []agentcore.ThinkingLevel{agentcore.ThinkingAuto}
	}
	return llm.ThinkingPolicyFor(model).Available
}

// roleThinking phân giải cường độ suy luận có hiệu lực của một vai trò; giá trị không hợp lệ thì hạ về rỗng (không ghi đè) và warn.
func roleThinking(cfg bootstrap.Config, role string) agentcore.ThinkingLevel {
	lv, err := ParseThinkingLevel(cfg.ResolveReasoningEffort(role))
	if err != nil {
		slog.Warn("bỏ qua cấu hình cường độ suy luận không hợp lệ", "module", "agent", "role", role, "err", err)
		return ""
	}
	return lv
}

func resolvedRoleThinking(model agentcore.ChatModel, cfg bootstrap.Config, role string) agentcore.ThinkingLevel {
	resolved, _ := ResolveThinkingForModel(model, roleThinking(cfg, role))
	return resolved
}

// BuildWorkers lắp ráp ba Worker (architect_short/long, writer, editor) thành subagent.Runner
// gọi được bằng chương trình. Engine gọi thẳng lối vào có kiểu của nó, không có tầng công cụ LLM
// (docs/engine-rfc.md §1).
// Trả về Runner, WriterRestorePack và ApplyThinking (liên động cường độ suy luận các vai trò khi /model lúc chạy;
// ContextManager của từng Worker tự xây lại qua factory).
// onGuardBlock tùy chọn (nil an toàn): callback kiểm toán khi StopGuard của Worker chặn/leo thang.
func BuildWorkers(
	cfg bootstrap.Config,
	store *store.Store,
	styleStats *tools.StyleStatsIndex,
	models *bootstrap.ModelSet,
	bundle assets.Bundle,
	recordUsage UsageRecorder,
	onGuardBlock guard.BlockHook,
) (*subagent.Runner, *ctxpack.WriterRestorePack, ApplyThinking) {
	// Công cụ dùng chung
	contextTool := tools.NewContextTool(store, bundle.References, cfg.Style, styleStats)
	readChapter := tools.NewReadChapterTool(store)

	architectTools := []agentcore.Tool{
		contextTool,
		tools.NewSaveBookTool(store),
		tools.NewSaveFoundationTool(store),
		tools.NewReviseOutlineTool(store),
		tools.NewResolveOutlineFeedbackTool(store),
		tools.NewAuditFoundationTool(store),
	}
	architectLongTools := append([]agentcore.Tool(nil), architectTools...)
	architectLongTools = append(architectLongTools, tools.NewExpandNextArcTool(store))
	writerTools := []agentcore.Tool{
		contextTool,
		readChapter,
		tools.NewPlanChapterTool(store),
		tools.NewDraftChapterTool(store),
		tools.NewEditChapterTool(store),
		tools.NewCheckConsistencyTool(store),
		tools.NewCommitChapterTool(store, styleStats),
	}
	editorTools := []agentcore.Tool{
		contextTool,
		readChapter,
		tools.NewSaveReviewTool(store),
		tools.NewSaveReviewCheckTool(store),
		tools.NewSaveArcSummaryTool(store),
		tools.NewSaveVolumeSummaryTool(store),
	}

	// Provider failover chỉ ghi log, không thông báo host
	reportFailover := func(ev bootstrap.FailoverEvent) {
		slog.Warn("chuyển provider",
			"module", "agent",
			"role", ev.Role,
			"reason", ev.Reason,
			"from", fmt.Sprintf("%s/%s", ev.FromProvider, ev.FromModel),
			"to", fmt.Sprintf("%s/%s", ev.ToProvider, ev.ToModel),
			"err", ev.Err,
		)
	}

	architectModel := models.ForRoleWithFailover("architect", reportFailover)
	writerModel := models.ForRoleWithFailover("writer", reportFailover)
	editorModel := models.ForRoleWithFailover("editor", reportFailover)

	// ContextManager được factory xây lại mỗi lần gọi, cửa sổ theo động khi swap model (xem factory bên dưới).
	architectProvider, architectModelName, _ := models.CurrentSelection("architect")
	architectContextWindow, architectSource := cfg.ResolveContextWindow(architectProvider, architectModelName)
	bootstrap.LogContextWindowChoice("architect", architectModelName, architectContextWindow, architectSource)

	writerProvider, writerModelName, _ := models.CurrentSelection("writer")
	writerContextWindow, writerSource := cfg.ResolveContextWindow(writerProvider, writerModelName)
	bootstrap.LogContextWindowChoice("writer", writerModelName, writerContextWindow, writerSource)

	editorProvider, editorModelName, _ := models.CurrentSelection("editor")
	editorContextWindow, editorSource := cfg.ResolveContextWindow(editorProvider, editorModelName)
	bootstrap.LogContextWindowChoice("editor", editorModelName, editorContextWindow, editorSource)

	// modelLookup khi ghi session sẽ đính kèm _meta:{provider,model} vào mỗi tin nhắn assistant,
	// cho phép replay không còn phụ thuộc "ModelSet hiện tại" để suy ngược cost lịch sử, chuyển mô hình trong khi chạy vẫn tính chính xác.
	modelLookup := func(agentName string) (string, string) {
		role := agentToRole(agentName)
		provider, name, _ := models.CurrentSelection(role)
		return provider, name
	}
	baseOnMsg := store.Sessions.SubAgentLogger(modelLookup)
	onMsg := func(agentName, task string, msg agentcore.AgentMessage) {
		baseOnMsg(agentName, task, msg)
		if recordUsage != nil {
			recordUsage(agentName, task, msg)
		}
	}

	// Prompt cache: mỗi sách một gốc, mỗi vai một tên, mỗi phiên một khoá (subagent spawn thêm #seq).
	// Họ OpenAI dùng prompt_cache_key để định tuyến theo ái lực; họ Claude dùng điểm ngắt cuộn cache_control
	// (sàn system + đỉnh tin nhắn cuối). Provider không hỗ trợ thì agentcore âm thầm bỏ theo năng lực,
	// Worker luôn giữ ý định cache; tương thích điểm ngắt của OpenAI do client model thực tế xử lý,
	// tránh việc /model hay fallback đổi provider mà vẫn dùng chiến lược lúc khởi động.
	cacheBase := promptCacheBase(store.Dir())

	architectStopGuardFactory := func(_, _ string) agentcore.StopGuard {
		return guard.NewArchitectStopGuard(store, onGuardBlock)
	}
	// ContextManager của Architect / Editor được xây lại mỗi lần chạy theo model hiện tại, cửa sổ theo swap model.
	roleContextFactory := func(profile roleContextProfile) func(agentcore.ChatModel) agentcore.ContextManager {
		return func(model agentcore.ChatModel) agentcore.ContextManager {
			window, _ := models.ResolveContextWindow(bootstrap.ModelProvider(model), bootstrap.ModelName(model))
			return newRoleContextManager(profile, model, window, contextTool.Name())
		}
	}
	architectThinking, _ := ResolveThinkingForModel(architectModel, roleThinking(cfg, "architect"))
	architectShort := subagent.Config{
		Name:                  "architect_short",
		Description:           "Nhà hoạch định truyện ngắn: tạo thiết lập súc tích và đại cương phẳng cho câu chuyện đơn tập, đơn xung đột, mật độ cao",
		Model:                 architectModel,
		SystemPrompt:          bundle.Prompts.ArchitectShort,
		Tools:                 architectTools,
		MaxTurns:              15,
		MaxRetries:            subagentMaxRetries,
		ThinkingLevel:         architectThinking,
		OnMessage:             onMsg,
		CacheLastMessage:      cacheControlEphemeral,
		PromptCacheKey:        cacheBase + "-architect_short",
		ContextManagerFactory: roleContextFactory(architectContextProfile),
		StopAfterToolResult: func(toolName string, result json.RawMessage) bool {
			return foundationReadyResult(toolName, result)
		},
		StopGuardFactory: architectStopGuardFactory,
	}
	architectLong := subagent.Config{
		Name:                  "architect_long",
		Description:           "Nhà hoạch định truyện dài: tạo thiết lập phân lớp và đại cương tập-arc cho câu chuyện serial có thể mở rộng liên tục",
		Model:                 architectModel,
		SystemPrompt:          bundle.Prompts.ArchitectLong,
		Tools:                 architectLongTools,
		MaxTurns:              20,
		MaxRetries:            subagentMaxRetries,
		ThinkingLevel:         architectThinking,
		OnMessage:             onMsg,
		CacheLastMessage:      cacheControlEphemeral,
		PromptCacheKey:        cacheBase + "-architect_long",
		ContextManagerFactory: roleContextFactory(architectContextProfile),
		StopAfterToolResult:   architectLongShouldStopAfterToolResult,
		StopGuardFactory:      architectStopGuardFactory,
	}

	// Đường lắp ráp duy nhất: template giao thức {{VOICE}} được điền đoạn văn phong tại chỗ, rồi nối thêm preset phong cách.
	// eval voice A/B đi cùng hàm này, bảo đảm hai nhánh tương đương (docs/voice-layer.md §3.2).
	writerPrompt := assets.BuildWriterPrompt(bundle.Prompts.Writer, bundle.Voice, bundle.Styles[cfg.Style])

	restore := &ctxpack.WriterRestorePack{}
	restore.Refresh(store)

	writer := subagent.Config{
		Name:             "writer",
		Description:      "Người sáng tác: tự chủ hoàn thành lên ý tưởng, viết, tự đánh giá và nộp một chương",
		Model:            writerModel,
		SystemPrompt:     writerPrompt,
		Tools:            writerTools,
		MaxTurns:         30,
		MaxRetries:       subagentMaxRetries,
		ThinkingLevel:    resolvedRoleThinking(writerModel, cfg, "writer"),
		StopAfterTools:   []string{"commit_chapter"},
		OnMessage:        onMsg,
		CacheLastMessage: cacheControlEphemeral,
		PromptCacheKey:   cacheBase + "-writer",
		StopGuardFactory: func(_, _ string) agentcore.StopGuard {
			return guard.NewWriterStopGuard(store, onGuardBlock)
		},
		ContextManagerFactory: func(model agentcore.ChatModel) agentcore.ContextManager {
			// Mỗi chương xây lại trình quản lý ngữ cảnh theo model writer hiện tại.
			window, _ := models.ResolveContextWindow(bootstrap.ModelProvider(model), bootstrap.ModelName(model))
			return newContextManager(contextManagerConfig{
				Model:         model,
				ContextWindow: window,
				ReserveTokens: bootstrap.CompactReserveTokens(window),
				Agent:         "writer",
				// Chiếu trước khi commit, tránh các lượt sau liên tục viết lại tiền tố yêu cầu.
				CommitProjected: true,
				ToolMicrocompact: &corecontext.ToolResultMicrocompactConfig{
					MinResultTokens: 200,
				},
				ExtraStrategies: []corecontext.Strategy{
					ctxpack.NewStoreSummaryCompact(ctxpack.StoreSummaryCompactConfig{
						Store:            store,
						KeepRecentTokens: 20000,
					}),
				},
				Summary: &corecontext.FullSummaryConfig{
					PostSummaryHooks:    []corecontext.PostSummaryHook{restore.Hook()},
					SystemPrompt:        ctxpack.WriterSummarySystemPrompt,
					SummaryPrompt:       ctxpack.WriterSummaryPrompt,
					UpdateSummaryPrompt: ctxpack.WriterUpdateSummaryPrompt,
					TurnPrefixPrompt:    ctxpack.WriterTurnPrefixPrompt,
				},
			})
		},
	}

	editor := subagent.Config{
		Name:                  "editor",
		Description:           "Người thẩm định: đọc văn gốc, phát hiện vấn đề từ hai góc độ cấu trúc và thẩm mỹ",
		Model:                 editorModel,
		SystemPrompt:          bundle.Prompts.Editor,
		Tools:                 editorTools,
		MaxTurns:              20,
		MaxRetries:            subagentMaxRetries,
		ThinkingLevel:         resolvedRoleThinking(editorModel, cfg, "editor"),
		OnMessage:             onMsg,
		CacheLastMessage:      cacheControlEphemeral,
		PromptCacheKey:        cacheBase + "-editor",
		ContextManagerFactory: roleContextFactory(editorContextProfile),
		// Trúng sản phẩm đầu ra cuối cùng thì dừng. Thoát tại điểm cuối vẫn hỏi StopGuard (kiểm thử hợp đồng TestContract_
		// TerminalToolExitConsultsStopGuard), NewEditorStopGuard nhận biết nhiệm vụ chịu trách nhiệm
		// phủ quyết việc thoát sớm "được phân tạo tóm tắt mà chỉ làm thẩm định", nên save_review dừng cứng được an toàn.
		StopAfterToolResult: func(toolName string, _ json.RawMessage) bool {
			return toolName == "save_review" || toolName == "save_review_check" || toolName == "save_arc_summary" || toolName == "save_volume_summary"
		},
		StopGuardFactory: func(_, task string) agentcore.StopGuard {
			return guard.NewEditorStopGuard(store, task, onGuardBlock)
		},
	}

	runner := subagent.NewRunner(architectShort, architectLong, writer, editor)

	// Liên động cường độ suy luận các vai trò khi chạy (dùng cho điều chỉnh /model).
	applyThinking := func(role string, level agentcore.ThinkingLevel) {
		switch role {
		case "architect":
			level, _ = ResolveThinkingForModel(models.ForRole("architect"), level)
			runner.SetThinkingLevel("architect_short", level)
			runner.SetThinkingLevel("architect_long", level)
		case "writer", "editor":
			level, _ = ResolveThinkingForModel(models.ForRole(role), level)
			runner.SetThinkingLevel(role, level)
		}
	}

	return runner, restore, applyThinking
}

type saveFoundationResult struct {
	Type            string `json:"type"`
	FoundationReady bool   `json:"foundation_ready"`
}

func decodeSaveFoundationResult(toolName string, result json.RawMessage) saveFoundationResult {
	if toolName != "save_foundation" {
		return saveFoundationResult{}
	}
	var r saveFoundationResult
	_ = json.Unmarshal(result, &r)
	return r
}

func architectLongShouldStopAfterToolResult(toolName string, result json.RawMessage) bool {
	if foundationReadyResult(toolName, result) {
		return true
	}
	if toolName == "expand_next_arc" {
		return true
	}
	r := decodeSaveFoundationResult(toolName, result)
	switch r.Type {
	case "complete_book":
		return true
	default:
		return false
	}
}

func foundationReadyResult(toolName string, result json.RawMessage) bool {
	if toolName != "audit_foundation" {
		return false
	}
	var r struct {
		FoundationReady bool `json:"foundation_ready"`
	}
	return json.Unmarshal(result, &r) == nil && r.FoundationReady
}
