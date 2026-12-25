package guard

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/store"
)

// subagentMaxConsecutiveBlocks: chặn liên tiếp N lần thì nâng lên thành kết thúc, tránh mô hình yếu lặp chết.
const subagentMaxConsecutiveBlocks = 3

// BlockHook là callback kiểm toán của StopGuard: được gọi đồng bộ mỗi lần chặn/leo thang. Host dùng nó đưa sự thật
// bị chặn lên luồng sự kiện TUI và thông báo ngoài màn hình — nếu không, việc chặn chỉ vào log, người dùng trên giao diện chỉ thấy
// "đứng hình + token tăng nhanh", không biết hệ thống đang tự sửa hay đang chạy không (issue #75).
// Callback không tham gia quyết định của guard. Giá trị reason:
//   - "blocked"    đã tiêm thông điệp thúc giục, model sẽ tiếp tục tiến
//   - "escalated"  chạy không liên tiếp quá hạn, run lượt này kết thúc và trả về tầng trên
//   - "hard_stop"  provider từ chối trả lời (safety/content_filter), kết thúc ngay
type BlockHook func(agent, reason string, consecutive int32)

// hardStopReasons là các lý do từ chối trả lời phía provider không thể khôi phục bằng thông điệp thúc giục. Tiêm
// "phải commit" với chúng vô hiệu, ngược lại mỗi lần lại tốn token của một lời gọi LLM trọn vẹn,
// và cuối cùng sau khi escalate khiến Engine chạy lại cả nhiệm vụ Worker, cộng dồn lãng phí gấp nhiều lần
// (thực đo ch02 đụng safety thì một lần viết chương sinh 3 lần phân lại 17 lời gọi LLM, tỉ lệ trúng
// tụt từ 50% xuống 2.8%).
//
// Lưu ý StopReasonError / StopReasonAborted không cần liệt kê: agentcore khi nhận hai stop reason này ở
// loop.go thì kết thúc run thẳng, không hề gọi StopGuard.
// Ở đây chỉ liệt kê các ngữ nghĩa từ chối trả lời của provider thực sự đi đến StopGuard.
var hardStopReasons = map[agentcore.StopReason]struct{}{
	"safety":         {},
	"content_filter": {},
}

// newCheckpointDeltaGuard dựng một StopGuard:
// nếu sau baseline mà chưa xuất hiện checkpoint của step chỉ định thì từ chối end_turn.
// baseline do bên gọi nắm bắt tại thời điểm factory, bảo đảm ngữ nghĩa per-run đúng.
//
// blockMsg nhận tập step checkpoint đã quan sát sau baseline, ghép thông điệp thúc giục theo tiến độ thực tế
// — thông điệp tĩnh gây hiểu lầm khi "chính công cụ bắt buộc cứ báo lỗi" (giục model gọi một
// công cụ đang hỏng, xem #75).
//
// Ngữ nghĩa đếm là "có tiến triển thì đặt lại": giữa hai lần chặn mà xuất hiện
// bất kỳ checkpoint mới nào (draft / check lại v.v.) thì coi là model đang tiến, consecutive về 0;
// chỉ việc chạy không liên tiếp không ra sản phẩm mới cộng dồn và leo thang kết thúc.
func newCheckpointDeltaGuard(st *store.Store, agentName string, requiredSteps []string, blockMsg func(seen map[string]struct{}) string, onBlock BlockHook) agentcore.StopGuard {
	var baseline int64
	if cp := st.Checkpoints.LatestGlobal(); cp != nil {
		baseline = cp.Seq
	}
	need := make(map[string]struct{}, len(requiredSteps))
	for _, s := range requiredSteps {
		need[s] = struct{}{}
	}
	var consecutive atomic.Int32
	var lastBlockSeq atomic.Int64 // Seq checkpoint mới nhất quan sát được ở lần chặn trước; -1 nghĩa là chưa chặn lần nào
	lastBlockSeq.Store(-1)
	return func(_ context.Context, info agentcore.StopInfo) agentcore.StopDecision {
		// Lỗi không khôi phục được: nâng cấp thẳng, không phí một lần thúc giục.
		if _, hard := hardStopReasons[info.Message.StopReason]; hard {
			slog.Error("subagent stop_guard phát hiện dừng máy không khôi phục được, nâng cấp ngay",
				"module", "agent.guard", "agent", agentName,
				"turn", info.TurnIndex, "stop_reason", info.Message.StopReason)
			if onBlock != nil {
				onBlock(agentName, "hard_stop", consecutive.Load())
			}
			return agentcore.StopDecision{Allow: false, Escalate: true}
		}
		// Quét ngược các checkpoint sau baseline, gom các step đã xuất hiện (dùng chung cho phán định cho qua + thông điệp tiến độ).
		// Checkpoint mới ở đuôi, gặp <= baseline là break.
		all := st.Checkpoints.All()
		latestSeq := baseline
		seen := make(map[string]struct{})
		for i := len(all) - 1; i >= 0; i-- {
			cp := all[i]
			if cp.Seq <= baseline {
				break
			}
			if cp.Seq > latestSeq {
				latestSeq = cp.Seq
			}
			seen[cp.Step] = struct{}{}
		}
		for s := range need {
			if _, ok := seen[s]; ok {
				consecutive.Store(0)
				return agentcore.StopDecision{Allow: true}
			}
		}
		// Từ lần chặn trước có sản phẩm mới lưu xuống = model đang tiến (ví dụ bị giục rồi draft lại và thử kết thúc),
		// đặt lại bộ đếm; leo thang chỉ nên phạt việc chạy không chẳng tiến triển, không phải dồn mọi lần chặn của cả run rồi bỏ.
		if prev := lastBlockSeq.Load(); prev >= 0 && latestSeq > prev {
			consecutive.Store(0)
		}
		lastBlockSeq.Store(latestSeq)
		n := consecutive.Add(1)
		if n > subagentMaxConsecutiveBlocks {
			slog.Error("subagent stop_guard chặn liên tiếp quá hạn, nâng lên thành kết thúc",
				"module", "agent.guard", "agent", agentName, "turn", info.TurnIndex, "consecutive", n)
			if onBlock != nil {
				onBlock(agentName, "escalated", n)
			}
			return agentcore.StopDecision{Allow: false, Escalate: true}
		}
		slog.Warn("subagent stop_guard chặn end_turn",
			"module", "agent.guard", "agent", agentName, "turn", info.TurnIndex, "consecutive", n)
		if onBlock != nil {
			onBlock(agentName, "blocked", n)
		}
		return agentcore.StopDecision{Allow: false, InjectMessage: blockMsg(seen)}
	}
}

// staticBlockMsg bọc văn bản cố định thành chữ ký blockMsg (sản phẩm của architect/editor lưu bằng một công cụ,
// không có tiến độ nhiều bước, giục tĩnh là đủ).
func staticBlockMsg(msg string) func(map[string]struct{}) string {
	return func(map[string]struct{}) string { return msg }
}

// NewWriterStopGuard yêu cầu writer lượt này ít nhất sinh một lần commit_chapter thành công.
// Thông điệp thúc giục ghép theo tiến độ step đã lưu: writer là subagent duy nhất có chuỗi công cụ nhiều bước,
// câu tĩnh "phải gọi commit_chapter" sẽ gây hiểu lầm khi thiếu bước trước hoặc chính commit báo lỗi.
func NewWriterStopGuard(st *store.Store, onBlock BlockHook) agentcore.StopGuard {
	return newCheckpointDeltaGuard(st, "writer", []string{"commit"}, writerBlockMsg, onBlock)
}

// writerBlockMsg phán đoán writer kẹt ở bước nào theo các step checkpoint đã xuất hiện trong lượt này.
// Tên step khớp giá trị các công cụ ghi xuống: plan / draft / edit / consistency_check / commit.
func writerBlockMsg(seen map[string]struct{}) string {
	_, hasDraft := seen["draft"]
	_, hasEdit := seen["edit"]
	_, hasCheck := seen["consistency_check"]
	switch {
	case !hasDraft && !hasEdit:
		return "Không được kết thúc: lượt này chưa lưu chính văn nào. Hãy hoàn thành chương theo thứ tự plan_chapter → draft_chapter → check_consistency → commit_chapter; chính văn chỉ xuất trong chat đồng nghĩa với mất, bắt buộc lưu và nộp qua công cụ."
	case !hasCheck:
		return "Không được kết thúc: chính văn đã lưu nhưng chưa thu xếp xong. Hãy gọi check_consistency đối chiếu nhất quán, rồi gọi commit_chapter nộp chương này. draft_chapter / edit_chapter chỉ lưu bản nháp, không tính là hoàn thành."
	default:
		return "Không được kết thúc: chương này chỉ còn thiếu bước nộp commit_chapter. Hãy gọi commit_chapter ngay; nếu nó trả lỗi, xử lý theo thông báo lỗi trước (đối chiếu số chương, bổ sung hành động tiền đề theo gợi ý) rồi nộp lại, đừng kết thúc khi chưa nộp."
	}
}

// NewArchitectStopGuard yêu cầu architect lượt này ít nhất lưu xuống một sản phẩm hoạch định.
func NewArchitectStopGuard(st *store.Store, onBlock BlockHook) agentcore.StopGuard {
	return newCheckpointDeltaGuard(st, "architect",
		[]string{
			"book", "premise", "outline", "layered_outline", "characters", "world_rules",
			"foundation_audit", "expand_next_arc", "append_volume", "update_compass", "complete_book", "revise_outline", "resolve_outline_feedback",
		},
		staticBlockMsg("Bạn phải gọi save_book, save_foundation, expand_next_arc, revise_outline, resolve_outline_feedback hoặc audit_foundation lưu sản phẩm xuống rồi mới được kết thúc. Chỉ xuất văn bản Markdown/JSON đồng nghĩa với mất dữ liệu."),
		onBlock,
	)
}

// NewEditorStopGuard yêu cầu editor lượt này lưu xuống sản phẩm khớp với "nhiệm vụ" rồi mới được kết thúc.
//
// Nhận biết nhiệm vụ: khi được phân đi sinh tóm tắt, chỉ save_review (phúc tra) không tính là hoàn thành — phải sinh tóm tắt tương ứng.
// Nếu không, editor "được phân sinh tóm tắt cung mà lại phúc tra trước" sẽ thỏa tiêu chí lỏng cũ rồi kết thúc sớm, tóm tắt cung không bao giờ lưu xuống
// (phối với dispatcher khử trùng câm tịt từng gây vòng lặp chết cung bộ khung giữa tập, xem outline-exhaustion-livelock).
// Thoát bằng công cụ kết thúc vẫn hỏi StopGuard (kiểm thử hợp đồng TestContract_TerminalToolExitConsultsStopGuard),
// nên save_review dừng cứng trong build.go là an toàn: trong nhiệm vụ tóm tắt, editor phúc tra trước thì guard này sẽ
// phủ quyết lần thoát đó và thúc giục cho tới khi tóm tắt tương ứng được lưu.
func NewEditorStopGuard(st *store.Store, task string, onBlock BlockHook) agentcore.StopGuard {
	switch {
	case strings.Contains(task, "save_review_check"):
		return newCheckpointDeltaGuard(st, "editor", []string{"review_check"},
			staticBlockMsg("Nhiệm vụ lần này là kiểm tra lại có trọng tâm một lần sau khi làm lại: bắt buộc gọi save_review_check lưu kết luận, không được dùng save_review để mở vòng làm lại mới."), onBlock)
	case strings.Contains(task, "save_volume_summary") || strings.Contains(task, "tóm tắt tập"):
		return newCheckpointDeltaGuard(st, "editor", []string{"volume_summary"},
			staticBlockMsg("Nhiệm vụ lần này là sinh tóm tắt tập: bạn phải gọi save_volume_summary lưu xuống rồi mới được kết thúc, save_review phúc tra không tính là hoàn thành."), onBlock)
	case strings.Contains(task, "save_arc_summary") || strings.Contains(task, "tóm tắt cung"):
		return newCheckpointDeltaGuard(st, "editor", []string{"arc_summary"},
			staticBlockMsg("Nhiệm vụ lần này là sinh tóm tắt cung: bạn phải gọi save_arc_summary lưu xuống rồi mới được kết thúc, save_review phúc tra không tính là hoàn thành."), onBlock)
	default:
		// Thẩm định hoặc nhiệm vụ tạm thời: bất kỳ thẩm định/tóm tắt nào lưu xuống là được (giữ hành vi lỏng sẵn có).
		return newCheckpointDeltaGuard(st, "editor",
			[]string{"review", "arc_summary", "volume_summary"},
			staticBlockMsg("Bạn phải gọi một trong save_review / save_arc_summary / save_volume_summary lưu kết quả xuống rồi mới được kết thúc."), onBlock)
	}
}
