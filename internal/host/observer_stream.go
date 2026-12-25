package host

import (
	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/utils"
)

// handleSubagentDelta phân luồng văn bản và tham số gọi công cụ của subagent:
// - DeltaText trực tiếp xuất như markdown
// - DeltaToolCall chỉ trích trường và xuất cho các công cụ có nội dung dài đã biết (như draft_chapter.content); tham số JSON của các công cụ khác đều bị bỏ
func (o *observer) handleSubagentDelta(p *agentcore.ProgressPayload) {
	if p.DeltaKind != agentcore.DeltaToolCall {
		o.updateModelState(p.Agent, "Sinh phản hồi")
		o.emitStreamDelta(p.Delta, false)
		return
	}
	if p.Tool == "" {
		return // Tên công cụ chưa sẵn sàng, thử lại delta tiếp theo
	}
	o.updateModelState(p.Agent, "Sinh "+p.Tool)

	cur, ok := o.streamExtractors[p.Agent]
	// Sau khi args của cùng lần gọi công cụ đã đóng (hit } cấp đỉnh), vẫn có thể nhận được trailing delta:
	// Một số provider (thực đo với deepseek-v4-flash) chia args một lần thành nhiều chunk,
	// chunk cuối cùng sau `}` còn theo sau bởi khoảng trắng hoặc ký tự lặp. Lúc này nếu xử lý theo "tên công cụ khớp +
	// Done thì xây lại", extractor mới lại emit thêm một lần ✻ header và parse phần đuôi token như args mới.
	// Những delta này là đuôi thừa, bỏ đi là được.
	if ok && cur.tool == p.Tool && cur.ext.Done() {
		return
	}
	// Tên công cụ thay đổi hoặc chưa từng tạo: tạo mới.
	if !ok || cur.tool != p.Tool {
		ext := newToolExtractor(p.Tool)
		if ext == nil {
			delete(o.streamExtractors, p.Agent)
			return
		}
		cur = &agentExtractor{tool: p.Tool, ext: ext}
		o.streamExtractors[p.Agent] = cur
	}
	if emitted := cur.ext.Feed(p.Delta); emitted != "" {
		if !cur.emittedAny {
			cur.emittedAny = true
			// streamClear cho ✻ header của extractor rơi vào điểm bắt đầu round mới, phối hợp
			// kiểm tra HasPrefix("✻") của renderStreamContent để đi đường renderAgentBlock highlight;
			// dùng ensureStreamParagraphBreak chỉ chèn dòng trống không mở round, ✻ vẫn bị
			// thinking/chính văn phía trước bao bọc, rơi vào renderChapterBlock dùng màu mặc định vẽ mất.
			o.streamClear()
			// streamClear đã phòng thủ xóa sạch streamExtractors. cur hiện tại vẫn cần tiếp tục Feed
			// các delta tiếp theo của lần gọi công cụ này, phải lập tức đăng ký lại ngay;
			// nếu không khi delta đoạn tiếp theo đến sẽ tạo extractor mới, parse từ giữa chừng args
			// (vào psBeforeKey tại `{` của object lồng nhau), coi timeline_events.time / foreshadow_updates.id
			// v.v. như trường cấp đỉnh, TUI xuất hiện ✻ header lặp lại.
			o.streamExtractors[p.Agent] = cur
		}
		o.emitStreamDelta(emitted, false)
	}
}

func (o *observer) emitStreamDelta(delta string, thinking bool) {
	if delta == "" {
		return
	}
	if thinking != o.streamThinking {
		o.emitD(utils.ThinkingSep)
		o.streamThinking = thinking
	}
	o.emitD(delta)
	o.streamHasContent = true
	o.streamLastByte = delta[len(delta)-1]
}

// emitFallbackStreamHeader bổ sung một dòng ✻ tiêu đề vào bảng luồng cho các công cụ chưa cấu hình extractor.
// Header của công cụ nội dung dài do extractor xuất theo luồng tham số; các công cụ khác được
// bổ sung khi ProgressToolStart tới.
func (o *observer) emitFallbackStreamHeader(tool string) {
	if _, has := toolDisplays[tool]; has {
		return // Đã có extractor, header do extractor tự xuất
	}
	o.streamClear()
	o.emitStreamDelta(streamHeaderFallback(tool)+"\n", false)
}

// streamHeaderFallback sinh văn bản header luồng cho các công cụ chưa cấu hình extractor,
// để người dùng có thể thấy "đang gọi cái gì" ngay cả với các công cụ đọc nhẹ.
//
// Tiền tố "✻ " là ký hiệu quy ước "khối agent dispatch" — renderStreamContent của TUI khi thấy
// tiền tố này sẽ đi đường renderAgentBlock để render (icon + label highlight + đường kẻ phân cách),
// nếu không sẽ rơi vào đường khối chính văn dùng màu mặc định terminal, header trông như văn bản thường không nổi bật.
func streamHeaderFallback(tool string) string {
	return "✻ " + tool
}

// streamClear thông báo TUI bắt đầu một streamRound mới, đồng thời reset trạng thái liên quan đến ngăn cách đoạn.
// Về mặt logic round mới là "stream rỗng", nếu không lần emit đầu tiên của extractor tiếp theo sẽ bổ sung nhầm dòng trống đầu.
//
// Bắt buộc đặt lại cả streamThinking: emitStreamDelta dùng streamThinking theo dõi xuyên các lần gọi
// xem đoạn trước có phải suy nghĩ không. Vòng mới chưa xuất nội dung nào thì lần emit(thinking=false) kế tiếp
// không nên chèn ThinkingSep nữa. Nếu không, header dự phòng (như ✻ Đọc chương) sẽ bị \x02
// chiếm đầu, HasPrefix("✻") của renderStreamContent không khớp, cả đoạn rơi vào đường chính văn
// rồi lại bị ThinkingSep cắt thành đoạn suy nghĩ, màu tiêu đề bị vẽ thành màu suy nghĩ.
func (o *observer) streamClear() {
	o.emitC()
	o.streamHasContent = false
	o.streamLastByte = 0
	o.streamThinking = false
	// ProgressToolEnd của subagent vòng trước đã delete trước khi kết thúc, đây là phòng thủ xóa sạch.
	if len(o.streamExtractors) > 0 {
		o.streamExtractors = make(map[string]*agentExtractor)
	}
}
