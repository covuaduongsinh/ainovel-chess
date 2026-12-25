package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/store"
)

// SaveFoundationTool lưu thiết lập nền tảng (premise/outline/characters), chỉ dành cho Architect.
type SaveFoundationTool struct {
	store *store.Store
}

func NewSaveFoundationTool(store *store.Store) *SaveFoundationTool {
	return &SaveFoundationTool{store: store}
}

func (t *SaveFoundationTool) Name() string { return "save_foundation" }
func (t *SaveFoundationTool) Description() string {
	return "Lưu thiết lập nền tảng tiểu thuyết (premise/outline/characters/world_rules/compass v.v.). **Đây là điểm vào bền vững của các thiết lập này**: nội dung không được lưu qua công cụ này sẽ không vào store, chỉ xuất Markdown/JSON trong tin nhắn đồng nghĩa với mất dữ liệu. type có thể là premise / outline / layered_outline / characters / world_rules / append_volume / update_compass / complete_book. Khi type là premise, content phải là chuỗi Markdown; các loại khác content ưu tiên truyền trực tiếp mảng hoặc đối tượng JSON. append_volume thêm tập mới (content là VolumeOutline JSON không mang index của tập/cung, số thứ tự do hệ thống sinh; đặt \"final\": true ở cấp ngoài cùng tức là tuyên bố tập thu quan: cả sách khép lại ở tập đó, viết xong mọi chương thì tự hoàn kết, không cần gọi thêm complete_book); update_compass cập nhật hướng kết cục (content là StoryCompass JSON); complete_book tuyên bố hoàn thành toàn bộ cuốn sách (content truyền đối tượng rỗng {}, đẩy thẳng Phase=Complete; công cụ kiểm tra: mọi chương trong dàn ý đã viết xong, không còn hàng viết lại, compass không còn open_threads chưa khép; muốn xác nhận tuyến dài đã khép thì trước hết update_compass xóa sạch open_threads và ghi đĩa, muốn khép sớm thì dùng tập thu quan final của append_volume). append_volume / complete_book bắt buộc kèm tham số reason (một câu lý do phán định theo danh sách kiểm tra hoàn kết, ghi vào kiểm toán phán quyết). scale là tùy chọn, chỉ cho phép short / mid / long."
}
func (t *SaveFoundationTool) Label() string { return "Lưu thiết lập" }

// Công cụ ghi (cập nhật đa miền Outline/Progress/Characters), cấm song song.
func (t *SaveFoundationTool) ReadOnly(_ json.RawMessage) bool        { return false }
func (t *SaveFoundationTool) ConcurrencySafe(_ json.RawMessage) bool { return false }

func (t *SaveFoundationTool) Schema() map[string]any {
	return schema.Object(
		schema.Property("type", schema.Enum("loại thiết lập", "premise", "outline", "layered_outline", "characters", "world_rules", "append_volume", "update_compass", "complete_book")).Required(),
		schema.Property("content", map[string]any{
			"description": "Nội dung. premise truyền chuỗi Markdown; các loại khác truyền trực tiếp mảng hoặc đối tượng JSON, cũng tương thích truyền chuỗi JSON.",
		}).Required(),
		schema.Property("scale", schema.Enum("cấp độ hoạch định", "short", "mid", "long")),
		schema.Property("reason", schema.String("lý do phán định cuối tập (bắt buộc khi append_volume / complete_book): đối chiếu danh sách kiểm tra hoàn kết, một câu nói vì sao viết tiếp tập, tuyên bố thu quan hay hoàn kết")),
	)
}

func (t *SaveFoundationTool) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	var a struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Scale   string          `json:"scale"`
		Reason  string          `json:"reason"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid args: %w: %w", errs.ErrToolArgs, err)
	}
	content, err := normalizeFoundationContent(a.Content)
	if err != nil {
		return nil, err
	}
	if a.Scale != "" {
		switch domain.PlanningTier(a.Scale) {
		case domain.PlanningTierShort, domain.PlanningTierMid, domain.PlanningTierLong:
		default:
			return nil, fmt.Errorf("invalid scale %q, expected short/mid/long: %w", a.Scale, errs.ErrToolArgs)
		}
	}

	result := map[string]any{"saved": true, "type": a.Type, "scale": a.Scale}

	// Dàn ý toàn lượng chỉ thuộc giai đoạn quy hoạch. Giai đoạn viết phải dùng thao tác gia số có bảo vệ, sau khi hoàn kết phải mở lại trước;
	// nếu không sẽ vượt qua bảo vệ chương đã hoàn thành, phá vỡ tính nhất quán giữa Progress và sự kiện chương.
	progress, err := t.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("check foundation phase: %w: %w", errs.ErrStoreRead, err)
	}
	if (a.Type == "outline" || a.Type == "layered_outline") && progress != nil {
		switch progress.Phase {
		case domain.PhaseWriting:
			return nil, fmt.Errorf(
				"giai đoạn viết cấm dùng %s để phủ toàn bộ dàn ý. Hãy dùng revise_outline sửa chương chưa diễn ra, expand_next_arc mở rộng cung khung xương kế tiếp, hoặc append_volume thêm tập mới: %w",
				a.Type, errs.ErrToolPrecondition)
		case domain.PhaseComplete:
			return nil, fmt.Errorf(
				"toàn bộ cuốn sách đã hoàn thành, cấm dùng %s để phủ toàn bộ dàn ý. Hãy mở lại tác phẩm trước rồi dùng thao tác sửa dàn ý hoặc viết tiếp có bảo vệ: %w",
				a.Type, errs.ErrToolPrecondition)
		}
	}
	if a.Scale != "" {
		if err := t.store.RunMeta.SetPlanningTier(domain.PlanningTier(a.Scale)); err != nil {
			return nil, fmt.Errorf("save planning tier: %w: %w", errs.ErrStoreWrite, err)
		}
	}

	// Chọn một trong ba ở cuối tập (viết tiếp/thu quan/hoàn kết) là phán đoán ngữ nghĩa nặng nhất cả sách, lý do phải thành sự kiện kiểm toán
	// (decisions.jsonl, cùng dòng với plan_start/intervention), nếu không thì thu quan quá sớm/
	// viết tiếp sai chỗ chỉ có thể lục log phiên để tra. Ảnh chụp sự kiện lấy tiến độ tại thời điểm phán định (trước khi ghi thay đổi).
	volumeEnd := a.Type == "append_volume" || a.Type == "complete_book"
	if volumeEnd && strings.TrimSpace(a.Reason) == "" {
		return nil, fmt.Errorf("%s bắt buộc kèm tham số reason: đối chiếu danh sách kiểm tra hoàn kết, một câu nói vì sao lần này viết tiếp tập, tuyên bố thu quan hay hoàn kết: %w", a.Type, errs.ErrToolArgs)
	}
	var volumeEndFacts json.RawMessage
	if volumeEnd {
		p, err := t.store.Progress.Load()
		if err != nil {
			return nil, fmt.Errorf("load progress for volume-end facts: %w: %w", errs.ErrStoreRead, err)
		}
		if p != nil {
			facts := map[string]any{"completed_chapters": len(p.CompletedChapters)}
			if p.Layered {
				outline, outlineErr := t.store.Outline.LoadOutline()
				if outlineErr != nil {
					return nil, fmt.Errorf("load outlined chapters for volume-end facts: %w: %w", errs.ErrStoreRead, outlineErr)
				}
				facts["dynamic_planning"] = true
				facts["outlined_chapters"] = len(outline)
			} else {
				facts["total_chapters"] = p.TotalChapters
			}
			volumeEndFacts, err = json.Marshal(facts)
			if err != nil {
				return nil, fmt.Errorf("marshal volume-end facts: %w", err)
			}
		}
	}

	decode := func(typeName string, out any) error {
		return decodeFoundationJSON(typeName, content, out)
	}

	switch a.Type {
	case "premise":
		if err := t.store.Outline.SavePremise(content); err != nil {
			return nil, fmt.Errorf("save premise: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.Progress.AdvancePhase(domain.PhasePremise); err != nil {
			return nil, fmt.Errorf("update premise phase: %w: %w", errs.ErrStoreWrite, err)
		}

	case "outline":
		var entries []domain.OutlineEntry
		if err := decode("outline", &entries); err != nil {
			return nil, err
		}
		if err := t.store.Outline.SaveOutline(entries); err != nil {
			return nil, fmt.Errorf("save outline: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.Progress.AdvancePhase(domain.PhaseOutline); err != nil {
			return nil, fmt.Errorf("update outline phase: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.Progress.SetTotalChapters(len(entries)); err != nil {
			return nil, fmt.Errorf("set total chapters: %w: %w", errs.ErrStoreWrite, err)
		}
		if domain.PlanningTier(a.Scale) != domain.PlanningTierLong {
			if err := t.store.Progress.SetLayered(false); err != nil {
				return nil, fmt.Errorf("disable layered mode: %w: %w", errs.ErrStoreWrite, err)
			}
			if err := t.store.Progress.UpdateVolumeArc(0, 0); err != nil {
				return nil, fmt.Errorf("reset volume/arc: %w: %w", errs.ErrStoreWrite, err)
			}
			if err := t.store.Outline.ClearLayeredOutline(); err != nil {
				return nil, fmt.Errorf("clear layered outline: %w: %w", errs.ErrStoreWrite, err)
			}
		}
		result["chapters"] = len(entries)

	case "layered_outline":
		var volumes []domain.VolumeOutline
		if err := decode("layered_outline", &volumes); err != nil {
			return nil, err
		}
		if err := t.store.Outline.SaveLayeredOutline(volumes); err != nil {
			return nil, fmt.Errorf("save layered_outline: %w: %w", errs.ErrStoreWrite, err)
		}
		total := domain.EstimatedChapterCapacity(volumes)
		if err := t.store.Progress.AdvancePhase(domain.PhaseOutline); err != nil {
			return nil, fmt.Errorf("update outline phase: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.Progress.SetTotalChapters(total); err != nil {
			return nil, fmt.Errorf("set total chapters: %w: %w", errs.ErrStoreWrite, err)
		}
		if err := t.store.Progress.SetLayered(true); err != nil {
			return nil, fmt.Errorf("enable layered mode: %w: %w", errs.ErrStoreWrite, err)
		}
		if len(volumes) > 0 && len(volumes[0].Arcs) > 0 {
			if err := t.store.Progress.UpdateVolumeArc(volumes[0].Index, volumes[0].Arcs[0].Index); err != nil {
				return nil, fmt.Errorf("set initial volume/arc: %w: %w", errs.ErrStoreWrite, err)
			}
		}
		result["volumes"] = len(volumes)
		result["dynamic_planning"] = true
		result["outlined_chapters"] = len(domain.FlattenOutline(volumes))

	case "characters":
		var chars []domain.Character
		if err := decode("characters", &chars); err != nil {
			return nil, err
		}
		if err := t.store.Characters.Save(chars); err != nil {
			return nil, fmt.Errorf("save characters: %w: %w", errs.ErrStoreWrite, err)
		}
		result["count"] = len(chars)

	case "world_rules":
		var rules []domain.WorldRule
		if err := decode("world_rules", &rules); err != nil {
			return nil, err
		}
		if err := t.store.World.SaveWorldRules(rules); err != nil {
			return nil, fmt.Errorf("save world_rules: %w: %w", errs.ErrStoreWrite, err)
		}
		result["count"] = len(rules)

	case "append_volume":
		p, err := t.store.Progress.Load()
		if err != nil {
			return nil, fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, err)
		}
		if p != nil && p.Phase == domain.PhaseComplete {
			return nil, fmt.Errorf("toàn bộ cuốn sách đã hoàn thành (phase=complete), không cho phép thêm tập mới: %w", errs.ErrToolPrecondition)
		}
		var vol domain.VolumeOutline
		if err := decode("append_volume", &vol); err != nil {
			return nil, err
		}
		prior, err := t.store.Outline.LoadLayeredOutline()
		if err != nil {
			return nil, fmt.Errorf("load layered outline: %w: %w", errs.ErrStoreRead, err)
		}
		saved, err := t.store.AppendVolume(vol)
		if err != nil {
			return nil, fmt.Errorf("append volume: %w: %w", errs.ErrStoreWrite, err)
		}
		result["volume"] = saved.Index
		if saved.Final {
			result["final_volume"] = true
		} else if domain.FinaleVolume(prior) > 0 {
			// Báo lại sự kiện: trạng thái thu quan đã tuyên bố trước đó được gỡ do thêm tập thường (tập mới thành tập cuối)
			result["finale_released"] = true
		}
		result["arcs"] = len(saved.Arcs)
		chCount := 0
		for _, arc := range saved.Arcs {
			chCount += len(arc.Chapters)
		}
		if chCount > 0 {
			result["chapters"] = chCount
		}
		if err := consumeWriterFeedback(t.store); err != nil {
			return nil, err
		}

	case "complete_book":
		// Điểm vào duy nhất để hoàn thành toàn bộ cuốn sách: đẩy trực tiếp Phase=Complete.
		// Chỉ cho phép ở giai đoạn Writing, ngăn giai đoạn hoạch định gọi nhầm bỏ qua toàn bộ quá trình viết.
		// Từ chối gọi khi có hàng đợi trả lại — đảm bảo PendingRewrites chạy xong mới được kết thúc.
		progress, perr := t.store.Progress.Load()
		if perr != nil {
			return nil, fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, perr)
		}
		if progress == nil {
			return nil, fmt.Errorf("progress chưa khởi tạo: %w", errs.ErrToolPrecondition)
		}
		if progress.Phase != domain.PhaseWriting {
			return nil, fmt.Errorf("complete_book chỉ có thể gọi ở giai đoạn writing (phase hiện tại=%s): %w", progress.Phase, errs.ErrToolPrecondition)
		}
		if len(progress.PendingRewrites) > 0 {
			return nil, fmt.Errorf("còn %d chương trong hàng đợi trả lại, xử lý xong rồi gọi complete_book: %w", len(progress.PendingRewrites), errs.ErrToolPrecondition)
		}
		check, err := t.store.World.LoadPendingReviewRecheck()
		if err != nil {
			return nil, fmt.Errorf("load review recheck: %w: %w", errs.ErrStoreRead, err)
		}
		if check != nil {
			return nil, fmt.Errorf("phần viết lại từ đánh giá chương %d còn chờ rà soát, chưa thể hoàn kết: %w", check.Chapter, errs.ErrToolPrecondition)
		}
		state, err := flow.LoadState(t.store)
		if err != nil {
			return nil, fmt.Errorf("load completion state: %w: %w", errs.ErrStoreRead, err)
		}
		if state.AggregateRefresh != nil {
			return nil, fmt.Errorf("còn hiện vật tổng hợp chờ sinh (%s), chưa thể hoàn kết: %w", state.AggregateRefresh.Kind, errs.ErrToolPrecondition)
		}
		// Kiểm tra tiên quyết hoàn kết liệt kê được phải nằm ở tầng code (tam phân pháp), không thể chỉ dựa vào
		// "danh sách kiểm tra hoàn kết" trong prompt. Sự cố thật: quy hoạch vừa ghi đĩa, phase chuyển writing, mô hình yếu tiện tay
		// gọi nhầm complete_book, 0/68 chương bị đánh dấu hoàn kết.
		if len(progress.CompletedChapters) == 0 {
			return nil, fmt.Errorf("chưa viết chương nào thì không thể hoàn kết; quy hoạch xong hệ thống tự đẩy việc viết, không cần gọi complete_book: %w", errs.ErrToolPrecondition)
		}
		next := progress.NextChapter()
		if progress.Layered {
			outline, outlineErr := t.store.Outline.LoadOutline()
			if outlineErr != nil {
				return nil, fmt.Errorf("load outlined chapters: %w: %w", errs.ErrStoreRead, outlineErr)
			}
			if next <= len(outline) {
				return nil, fmt.Errorf("dàn ý chi tiết hiện tại còn chương chưa viết (chương kế %d/đã chi tiết %d), chưa thể hoàn kết; muốn khép sớm hãy dùng append_volume với \"final\": true ở cấp ngoài cùng của JSON tập để tuyên bố tập thu quan: %w", next, len(outline), errs.ErrToolPrecondition)
			}
		} else if progress.TotalChapters > 0 && next <= progress.TotalChapters {
			return nil, fmt.Errorf("trong dàn ý còn chương chưa viết (chương kế %d/tổng %d), chưa thể hoàn kết; muốn khép sớm hãy dùng append_volume với \"final\": true ở cấp ngoài cùng của JSON tập để tuyên bố tập thu quan: %w", next, progress.TotalChapters, errs.ErrToolPrecondition)
		}
		// Tuyến dài đang hoạt động chưa khép thì không thể hoàn kết: hợp đồng trường OpenThreads chính là "cần khép thì mới kết cục". Đây không phải
		// phán lại ngữ nghĩa: nếu thật sự cho là đã khép hết thì trước hết update_compass xóa sạch open_threads rồi hoàn kết, biến
		// "miễn trừ trong lời bàn" thành hành động ghi đĩa kiểm toán được (thực đo khi viết tiếp sách đã hoàn kết được nhập, architect viện dẫn đủ thứ để lách
		// điều 3 của danh sách hoàn kết rồi hoàn kết luôn, yêu cầu viết tiếp của người dùng bị quy tắc hoàn kết khóa chết).
		compass, err := t.store.Outline.LoadCompass()
		if err != nil {
			return nil, fmt.Errorf("load compass: %w: %w", errs.ErrStoreRead, err)
		}
		if compass != nil && len(compass.OpenThreads) > 0 {
			return nil, fmt.Errorf("compass còn %d tuyến dài đang hoạt động chưa khép (ví dụ: %s), chưa thể hoàn kết. Xác nhận đã khép hết thì trước hết update_compass xóa sạch open_threads rồi gọi complete_book; vẫn cần triển khai thì dùng append_volume (có thể kèm \"final\": true để tuyên bố tập thu quan): %w",
				len(compass.OpenThreads), compass.OpenThreads[0], errs.ErrToolPrecondition)
		}
		if err := t.store.Progress.MarkComplete(); err != nil {
			return nil, fmt.Errorf("mark complete: %w: %w", errs.ErrStoreWrite, err)
		}
		result["book_complete"] = true
		result["phase"] = string(domain.PhaseComplete)

	case "update_compass":
		var compass domain.StoryCompass
		if err := decode("compass", &compass); err != nil {
			return nil, err
		}
		// Lớp công cụ bắt buộc ghi đè LastUpdated bằng số chương đã hoàn thành hiện tại, không tin LLM tự điền.
		// LLM thường quên điền hoặc để 0, sẽ khiến diag.CompassDrift báo nhầm, Router định tuyến sai.
		p, err := t.store.Progress.Load()
		if err != nil {
			return nil, fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, err)
		}
		if p != nil {
			compass.LastUpdated = p.LatestCompleted()
		}
		if err := t.store.Outline.SaveCompass(compass); err != nil {
			return nil, fmt.Errorf("save compass: %w: %w", errs.ErrStoreWrite, err)
		}
		result["ending_direction"] = compass.EndingDirection
		result["last_updated"] = compass.LastUpdated
		if err := consumeWriterFeedback(t.store); err != nil {
			return nil, err
		}

	default:
		return nil, fmt.Errorf("unknown type %q, expected premise/outline/layered_outline/characters/world_rules/append_volume/update_compass/complete_book: %w", a.Type, errs.ErrToolArgs)
	}

	if _, err := t.store.Checkpoints.AppendArtifact(domain.GlobalScope(), a.Type, foundationArtifact(a.Type)); err != nil {
		return nil, fmt.Errorf("checkpoint foundation %s: %w: %w", a.Type, errs.ErrStoreWrite, err)
	}

	if volumeEnd {
		t.recordVolumeEndDecision(a.Type, a.Reason, volumeEndFacts, result)
	}

	// Trả các mục còn chưa xong. Đủ hiện vật ban đầu vẫn còn foundation_audit; chỉ khi
	// audit_foundation cho ready=true với đúng phiên bản đã ghi đĩa mới được vào writing.
	remaining, err := t.store.FoundationMissing()
	if err != nil {
		return nil, fmt.Errorf("load foundation state: %w: %w", errs.ErrStoreRead, err)
	}
	ready := len(remaining) == 0
	result["remaining"] = remaining
	result["foundation_ready"] = ready
	return json.Marshal(result)
}

func foundationArtifact(t string) string {
	switch t {
	case "premise":
		return "premise.md"
	case "outline":
		return "outline.json"
	case "layered_outline", "append_volume":
		return "layered_outline.json"
	case "complete_book":
		return "meta/progress.json"
	case "characters":
		return "characters.json"
	case "world_rules":
		return "world_rules.json"
	case "update_compass":
		return "meta/compass.json"
	default:
		return ""
	}
}

// decodeFoundationJSON phân tích trường content của save_foundation, khi thất bại đính kèm vị trí dòng/cột
// và gợi ý sửa phổ biến nhất, để LLM lần thử tiếp theo có thể định vị trực tiếp thay vì đoán mò.
func decodeFoundationJSON(typeName, content string, out any) error {
	err := json.Unmarshal([]byte(content), out)
	if err == nil {
		return nil
	}
	hint := `Nguyên nhân thường gặp: dấu nháy kép trong giá trị chuỗi chưa được escape thành \", xuống dòng chưa escape thành \n, hoặc thiếu dấu phẩy giữa các trường đối tượng. Vui lòng tạo lại toàn bộ đoạn một lần nữa.`
	if se, ok := err.(*json.SyntaxError); ok {
		line, col := offsetToLineCol(content, int(se.Offset))
		return fmt.Errorf("parse %s JSON (line %d col %d): %w — %s", typeName, line, col, err, hint)
	}
	return fmt.Errorf("parse %s JSON: %w — %s", typeName, err, hint)
}

func offsetToLineCol(s string, offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(s) {
		offset = len(s)
	}
	line, col := 1, 1
	for i := 0; i < offset; i++ {
		if s[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

func normalizeFoundationContent(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", fmt.Errorf("content is required: %w", errs.ErrToolArgs)
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}

	if !json.Valid(raw) {
		return "", fmt.Errorf("invalid content: expected Markdown string or valid JSON value: %w", errs.ErrToolArgs)
	}
	return string(raw), nil
}

// recordVolumeEndDecision ghi lý do phán định một trong ba ở cuối tập (viết tiếp/thu quan/hoàn kết) vào kiểm toán phán quyết.
// best-effort: thay đổi cấu trúc đã ghi đĩa, kiểm toán thất bại chỉ cảnh báo không rollback; báo lỗi sẽ khiến mô hình thử lại thao tác đã xong
// (thêm tập trùng).
func (t *SaveFoundationTool) recordVolumeEndDecision(action, reason string, facts json.RawMessage, result map[string]any) {
	decision := map[string]any{"action": action}
	if v, ok := result["volume"]; ok {
		decision["volume"] = v
	}
	if _, ok := result["final_volume"]; ok {
		decision["final"] = true
	}
	raw, err := json.Marshal(decision)
	if err != nil {
		slog.Error("tuần tự hóa phán quyết cuối tập thất bại", "module", "tools", "action", action, "err", err)
		return
	}
	if _, err := t.store.Decisions.Append(store.DecisionRecord{
		Kind:     "volume_end",
		Decider:  "architect",
		Facts:    facts,
		Decision: raw,
		Reason:   reason,
	}); err != nil {
		slog.Error("ghi đĩa kiểm toán phán quyết cuối tập thất bại", "module", "tools", "action", action, "err", err)
	}
}

// consumeWriterFeedback xóa phản hồi quy hoạch đã xử lý sau khi thao tác cấu trúc thành công.
func consumeWriterFeedback(st *store.Store) error {
	if err := st.Outline.ClearOutlineFeedback(); err != nil {
		return fmt.Errorf("clear outline feedback: %w: %w", errs.ErrStoreWrite, err)
	}
	return nil
}
