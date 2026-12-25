package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/utils"
)

// References tài liệu tham khảo nhúng kèm.
type References struct {
	// V0
	ChapterGuide      string
	HookTechniques    string
	QualityChecklist  string
	OutlineTemplate   string
	CharacterTemplate string
	ChapterTemplate   string
	// V1
	Consistency      string
	ContentExpansion string
	DialogueWriting  string
	// V2
	StyleReference   string // tham khảo bổ sung về phong cách (có thể để trống)
	LongformPlanning string // tham khảo hoạch định truyện dài chung
	Differentiation  string // tham khảo thiết kế khác biệt hóa chung
	ArcTemplates     string // mẫu cung theo thể loại (tải theo style, có thể để trống)
	AntiAITone       string // kho tiêu chí loại bỏ giọng AI (writer/editor dùng chung, tiêm xuyên suốt)
}

// ContextTool tổng hợp ngữ cảnh cần thiết cho chương hiện tại.
type ContextTool struct {
	store      *store.Store
	refs       References
	style      string
	styleStats *StyleStatsIndex
}

type contextReads struct {
	warnings []string
	seen     map[string]struct{}
	err      error
}

func (r *contextReads) warn(scope string, err error) {
	if err == nil || os.IsNotExist(err) {
		return
	}
	msg := fmt.Sprintf("%s đọc thất bại: %v", scope, err)
	if r.seen == nil {
		r.seen = make(map[string]struct{})
	}
	if _, ok := r.seen[msg]; ok {
		return
	}
	r.seen[msg] = struct{}{}
	r.warnings = append(r.warnings, msg)
}

func (r *contextReads) require(scope string, err error) {
	if r.err != nil || err == nil || os.IsNotExist(err) || errors.Is(err, store.ErrOutlineChapterNotFound) {
		return
	}
	r.err = fmt.Errorf("đọc %s thất bại: %w", scope, err)
}

func (r *contextReads) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// NewContextTool tạo công cụ ngữ cảnh. styleStats phải dùng chung với commit_chapter,
// nếu không sau khi viết lại chương thì ngữ cảnh vẫn đọc thống kê cũ.
// user_rules được tiêm bởi buildUserRules đọc thẳng từ bản chụp (meta/user_rules.json), không còn phụ thuộc vào tùy chọn tải.
func NewContextTool(
	store *store.Store,
	refs References,
	style string,
	styleStats *StyleStatsIndex,
) *ContextTool {
	if styleStats == nil {
		panic("tools: NewContextTool requires StyleStatsIndex")
	}
	return &ContextTool{store: store, refs: refs, style: style, styleStats: styleStats}
}

func (t *ContextTool) Name() string { return "novel_context" }
func (t *ContextTool) Description() string {
	return "Lấy trạng thái hiện tại của tiểu thuyết và ngữ cảnh sáng tác. " +
		"Không truyền chapter: trả progress_status (các trường tiến độ phase/flow/next_chapter/pending_rewrites v.v.) + tổng quan quy hoạch rút gọn, dùng để quyết định bước tiếp theo; " +
		"Architect truyện dài có thể truyền volume + arc để đọc tập trung một cung: cung đã mở rộng gồm chi tiết chương, cung khung xương gồm title/goal/estimated_chapters. " +
		"Truyền chapter=N: bổ sung trả về ngữ cảnh viết như tóm tắt trước đó, phục bút, trạng thái nhân vật, quy tắc phong cách của chương đó"
}
func (t *ContextTool) Label() string { return "Tải ngữ cảnh" }

// Công cụ chỉ đọc, có thể lên lịch song song.
func (t *ContextTool) ReadOnly(_ json.RawMessage) bool        { return true }
func (t *ContextTool) ConcurrencySafe(_ json.RawMessage) bool { return true }

func (t *ContextTool) Schema() map[string]any {
	return schema.Object(
		schema.Property("chapter", schema.Int("số chương. Không truyền thì trả trạng thái tiến độ và thiết lập nền tảng (Architect dùng); truyền thì trả thêm ngữ cảnh viết của chương đó (Writer/Editor dùng)")),
		schema.Property("volume", schema.Int("tùy chọn cho Architect truyện dài: số thứ tự tập cần đọc tập trung; cung đã mở rộng trả chi tiết chương, cung khung xương trả mục tiêu quy hoạch; phải truyền cùng arc, không dùng cùng chapter")),
		schema.Property("arc", schema.Int("tùy chọn cho Architect truyện dài: số thứ tự cung trong tập cần đọc tập trung; cung đã mở rộng trả chi tiết chương, cung khung xương trả mục tiêu quy hoạch; phải truyền cùng volume, không dùng cùng chapter")),
	)
}

func (t *ContextTool) Execute(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	var a struct {
		Chapter int `json:"chapter"`
		Volume  int `json:"volume"`
		Arc     int `json:"arc"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	if a.Chapter < 0 || a.Volume < 0 || a.Arc < 0 {
		return nil, fmt.Errorf("chapter, volume and arc must be >= 0")
	}
	if a.Chapter > 0 && (a.Volume > 0 || a.Arc > 0) {
		return nil, fmt.Errorf("chapter cannot be combined with volume or arc")
	}
	if (a.Volume > 0) != (a.Arc > 0) {
		return nil, fmt.Errorf("volume and arc must be provided together")
	}

	result := make(map[string]any)
	reads := &contextReads{}

	if a.Chapter > 0 {
		// Đường Writer: tải toàn bộ dữ liệu cơ bản + ngữ cảnh chương
		t.buildBaseContext(result, reads)
		seed := newChapterContextEnvelope()
		state := t.prepareChapterContext(a.Chapter, &seed, reads)
		seed.apply(result)
		t.buildChapterContext(result, state, reads)
		// episodic là ghi nhớ về những gì đã viết vào chính văn, không phải chất liệu chờ viết.
		if epi, ok := result["episodic_memory"].(map[string]any); ok && len(epi) > 0 {
			epi["_usage"] = "Container này là ghi chú sự kiện đã viết vào chính văn (dùng để đối chiếu nhất quán và kết nối); kể lại nguyên xi nội dung này trong chính văn chương mới là lỗi lặp lại"
		}
		t.buildReviewRecheck(result, a.Chapter, reads)
	} else {
		// Đường Architect: chỉ trả trạng thái + dữ liệu cấu trúc, không nạp toàn văn
		t.buildProgressStatus(result, reads)
		t.buildArchitectContext(result, reads, a.Volume, a.Arc)
	}

	// Tiêm working_memory.user_rules (đường canonical). Đường architect vốn không có working_memory,
	// buildUserRules tạo container chỉ chứa user_rules khi cần. Khi bản chụp thiếu thì lui về mặc định tích hợp,
	// luôn xuất cấu trúc ổn định, tránh LLM thấy user_rules=null mà đi vào nhánh ngoại lệ.
	if a.Chapter > 0 {
		t.buildSimulationProfile(result, "working_memory", reads)
	} else {
		t.buildSimulationProfile(result, "planning_memory", reads)
	}

	userRules := t.buildUserRules(result, reads)
	if a.Chapter > 0 {
		t.buildRuleViolations(result, a.Chapter, userRules, reads)
	}
	t.buildDossier(result)

	if reads.err != nil {
		return nil, reads.err
	}
	if len(reads.warnings) > 0 {
		result["_warnings"] = reads.warnings
	}

	// Tầng công cụ chỉ chọn lọc ngữ nghĩa theo nhiệm vụ; kích thước ngữ cảnh do mỗi Worker quản lý theo cửa sổ mô hình thực tế.
	result["_loading_summary"] = buildLoadingSummary(result, a.Chapter)

	data, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("marshal context payload: %w", err)
	}
	return data, nil
}

func (t *ContextTool) buildReviewRecheck(result map[string]any, chapter int, reads *contextReads) {
	progress, err := t.store.Progress.Load()
	reads.require("review_recheck_progress", err)
	if err != nil || progress == nil || len(progress.PendingRewrites) > 0 {
		return
	}
	review, err := t.store.World.LoadPendingReviewRecheck()
	reads.require("review_recheck", err)
	if err != nil || review == nil || review.Chapter != chapter {
		return
	}
	issues := []map[string]any{}
	for i, issue := range review.Issues {
		if review.RecheckIssue(i + 1) {
			issues = append(issues, map[string]any{"number": i + 1, "issue": issue})
		}
	}
	working := result["working_memory"].(map[string]any)
	working["review_recheck"] = map[string]any{
		"chapter": review.Chapter, "scope": review.Scope,
		"changed_chapters": review.Recheck.Chapters, "issues": issues,
		"original_summary": review.Summary,
	}
}

// buildLoadingSummary thống kê lượng dữ liệu từng mục trong result đã được tổng hợp, tạo ra một dòng tóm tắt dễ đọc.
func buildLoadingSummary(result map[string]any, chapter int) string {
	var parts []string
	working, _ := result["working_memory"].(map[string]any)
	episodic, _ := result["episodic_memory"].(map[string]any)
	planning, _ := result["planning_memory"].(map[string]any)
	foundation, _ := result["foundation_memory"].(map[string]any)
	referencePack, _ := result["reference_pack"].(map[string]any)

	if chapter > 0 {
		parts = append(parts, fmt.Sprintf("ch=%d", chapter))
		if tier, ok := episodic["planning_tier"].(domain.PlanningTier); ok && tier != "" {
			parts = append(parts, fmt.Sprintf("tier=%s", tier))
		}
	} else {
		parts = append(parts, "architect")
		if tier, ok := planning["planning_tier"].(domain.PlanningTier); ok && tier != "" {
			parts = append(parts, fmt.Sprintf("tier=%s", tier))
		}
	}

	if pos, ok := episodic["position"].(map[string]any); ok {
		parts = append(parts, fmt.Sprintf("V%dA%d", pos["volume"], pos["arc"]))
	}

	var items []string

	if n := firstSliceLen(episodic["character_snapshots"], foundation["character_snapshots"]); n > 0 {
		items = append(items, fmt.Sprintf("nv:%d(ảnh chụp)", n))
	} else if n := firstSliceLen(episodic["characters"], foundation["characters"]); n > 0 {
		items = append(items, fmt.Sprintf("nv:%d", n))
	}

	if len(working) > 0 {
		items = append(items, fmt.Sprintf("bmLam:%d", len(working)))
	}
	if len(episodic) > 0 {
		items = append(items, fmt.Sprintf("bmTinhTiet:%d", len(episodic)))
	}
	if len(planning) > 0 {
		items = append(items, fmt.Sprintf("bmHoachDinh:%d", len(planning)))
	}
	if len(foundation) > 0 {
		items = append(items, fmt.Sprintf("bmNenTang:%d", len(foundation)))
	}

	if n := firstSliceLen(working["volume_summaries"], planning["volume_summaries"]); n > 0 {
		items = append(items, fmt.Sprintf("ttTap:%d", n))
	}
	if n := firstSliceLen(working["arc_summaries"], planning["arc_summaries"]); n > 0 {
		items = append(items, fmt.Sprintf("ttCung:%d", n))
	}
	if n := sliceLen(working["recent_summaries"]); n > 0 {
		items = append(items, fmt.Sprintf("ttChuong:%d", n))
	}

	if n := sliceLen(planning["layered_outline"]); n > 0 {
		items = append(items, fmt.Sprintf("danY:%dtap", n))
	}

	if n := sliceLen(working["timeline"]); n > 0 {
		items = append(items, fmt.Sprintf("tgian:%d", n))
	}
	if n := firstSliceLen(episodic["foreshadow_ledger"], foundation["foreshadow_ledger"]); n > 0 {
		items = append(items, fmt.Sprintf("phucBut:%d", n))
	}
	if n := sliceLen(episodic["relationship_state"]); n > 0 {
		items = append(items, fmt.Sprintf("quanHe:%d", n))
	}
	if n := sliceLen(episodic["recent_state_changes"]); n > 0 {
		items = append(items, fmt.Sprintf("ttThayDoi:%d", n))
	}
	if _, ok := working["previous_tail"]; ok {
		items = append(items, "duoiChuongTruoc:ok")
	}
	if _, ok := referencePack["style_rules"]; ok {
		items = append(items, "quyTacPhong:ok")
	}
	if n := sliceLen(episodic["related_chapters"]); n > 0 {
		items = append(items, fmt.Sprintf("chuongLienQuan:%d", n))
	}
	if selected, ok := result["selected_memory"].(map[string]any); ok && len(selected) > 0 {
		if n := sliceLen(selected["story_threads"]); n > 0 {
			items = append(items, fmt.Sprintf("goiLaiCotTruyen:%d", n))
		}
		if n := sliceLen(selected["review_lessons"]); n > 0 {
			items = append(items, fmt.Sprintf("goiLaiThamDinh:%d", n))
		}
	}

	if refs, ok := referencePack["references"].(map[string]string); ok && len(refs) > 0 {
		items = append(items, fmt.Sprintf("thamKhao:%dmuc", len(refs)))
	}
	if len(referencePack) > 0 {
		items = append(items, fmt.Sprintf("goiTK:%d", len(referencePack)))
	}
	if _, ok := result["memory_policy"]; ok {
		items = append(items, "chiLuocBM:ok")
	}
	if _, ok := working["simulation_profile"]; ok {
		items = append(items, "hoaSiMo:ok")
	} else if _, ok := planning["simulation_profile"]; ok {
		items = append(items, "hoaSiMo:ok")
	}
	if warnings, ok := result["_warnings"].([]string); ok && len(warnings) > 0 {
		items = append(items, fmt.Sprintf("canhBao:%d", len(warnings)))
	}
	if len(items) > 0 {
		parts = append(parts, strings.Join(items, " "))
	}
	return strings.Join(parts, " | ")
}

// sliceLen cố gắng lấy độ dài slice từ kiểu any.
func sliceLen(v any) int {
	switch s := v.(type) {
	case []domain.ChapterSummary:
		return len(s)
	case []domain.ArcSummary:
		return len(s)
	case []domain.VolumeSummary:
		return len(s)
	case []domain.CharacterSnapshot:
		return len(s)
	case []domain.TimelineEvent:
		return len(s)
	case []domain.ForeshadowEntry:
		return len(s)
	case []domain.RelationshipEntry:
		return len(s)
	case []domain.StateChange:
		return len(s)
	case []domain.VolumeOutline:
		return len(s)
	case []domain.Character:
		return len(s)
	case []domain.RelatedChapter:
		return len(s)
	case []domain.RecallItem:
		return len(s)
	case []planningVolumeOutline:
		return len(s)
	default:
		return 0
	}
}

func firstSliceLen(values ...any) int {
	for _, value := range values {
		if n := sliceLen(value); n > 0 {
			return n
		}
	}
	return 0
}

// loadFilteredCharacters lọc nhân vật theo Tier và sự xuất hiện trong cảnh.
// core/important luôn được trả về; secondary/decorative chỉ trả về khi dàn ý chương hiện tại đề cập đến.
func (t *ContextTool) loadFilteredCharacters(result map[string]any, chapter int, reads *contextReads) {
	chars, err := t.store.Characters.Load()
	if err != nil {
		reads.require("characters", err)
		return
	}
	if len(chars) == 0 {
		return
	}

	// lấy mô tả cảnh của dàn ý chương hiện tại để khớp nhân vật phụ
	entry, err := t.store.Outline.GetChapterOutline(chapter)
	if err != nil {
		reads.require("current_chapter_outline", err)
		result["characters"] = chars
		return
	}
	if entry == nil {
		result["characters"] = chars
		return
	}
	sceneText := strings.Join(entry.Scenes, " ") + " " + entry.CoreEvent + " " + entry.Title

	var filtered []domain.Character
	for _, c := range chars {
		switch c.Tier {
		case "secondary", "decorative":
			if matchCharacter(sceneText, c) {
				filtered = append(filtered, c)
			}
		default: // core, important, hoặc chưa đặt
			filtered = append(filtered, c)
		}
	}
	result["characters"] = filtered
}

// matchCharacter kiểm tra xem văn bản cảnh có chứa tên chính thức hoặc bất kỳ bí danh nào của nhân vật không.
func matchCharacter(text string, c domain.Character) bool {
	if strings.Contains(text, c.Name) {
		return true
	}
	for _, alias := range c.Aliases {
		if strings.Contains(text, alias) {
			return true
		}
	}
	return false
}

// loadLayeredSummaries tải tóm tắt phân tầng: tóm tắt tập + tóm tắt cung trong tập hiện tại + tóm tắt chương trong cung.
func (t *ContextTool) loadLayeredSummaries(result map[string]any, chapter, summaryWindow int, reads *contextReads) {
	vol, arc, err := t.store.Outline.LocateChapter(chapter)
	if err != nil {
		reads.require("layered_outline_position", err)
		return
	}

	// 1. Chỉ lấy tóm tắt các tập trước tập đích; khi viết lại có thể cả sách đã hoàn thành, không được vì thế mà bơm tập tương lai.
	var volSummaries []domain.VolumeSummary
	for volume := 1; volume < vol; volume++ {
		summary, err := t.store.Summaries.LoadVolumeSummary(volume)
		reads.require("volume_summaries", err)
		if summary != nil {
			volSummaries = append(volSummaries, *summary)
		}
	}
	if len(volSummaries) > 0 {
		result["volume_summaries"] = volSummaries
	}

	// 2. tóm tắt cung của các cung đã hoàn thành trong tập hiện tại (không gồm cung hiện tại)
	if arcSummaries, err := t.store.Summaries.LoadArcSummaries(vol); err == nil && len(arcSummaries) > 0 {
		var prior []domain.ArcSummary
		for _, s := range arcSummaries {
			if s.Arc < arc {
				prior = append(prior, s)
			}
		}
		if len(prior) > 0 {
			result["arc_summaries"] = prior
		}
	} else {
		reads.require("arc_summaries", err)
	}

	// 3. tóm tắt N chương gần nhất trong cung hiện tại
	if summaries, err := t.store.Summaries.LoadRecentSummaries(chapter, summaryWindow); err == nil && len(summaries) > 0 {
		result["recent_summaries"] = summaries
	} else {
		reads.require("recent_summaries", err)
	}
}

// loadLayeredCharacters ưu tiên ảnh chụp gần nhất trước chương đích, thiếu thì lùi về thiết lập gốc + lọc theo Tier.
func (t *ContextTool) loadLayeredCharacters(result map[string]any, chapter int, reads *contextReads) {
	snapshots, err := t.store.Characters.LoadSnapshotsBefore(chapter)
	if err == nil && len(snapshots) > 0 {
		result["character_snapshots"] = snapshots
		// đồng thời giữ lại nhân vật core/important trong thiết định gốc (ảnh chụp có thể chưa có nhân vật mới xuất hiện)
		t.loadFilteredCharacters(result, chapter, reads)
		return
	}
	reads.require("character_snapshots", err)
	// không có ảnh chụp thì lui về thiết định gốc
	t.loadFilteredCharacters(result, chapter, reads)
}

// writerReferences trả về tài liệu tham khảo viết lách. Chương 1 trả về toàn bộ, các chương sau cắt bớt các mẫu không còn cần.
func (t *ContextTool) writerReferences(chapter int) map[string]string {
	refs := map[string]string{}
	add := func(k, v string) {
		if v != "" {
			refs[k] = v
		}
	}
	// tải theo tiến độ: luôn giữ tham khảo cốt lõi, 3 chương đầu tải thêm hướng dẫn viết đầy đủ
	add("consistency", t.refs.Consistency)
	add("hook_techniques", t.refs.HookTechniques)
	add("quality_checklist", t.refs.QualityChecklist)
	add("anti_ai_tone", t.refs.AntiAITone) // tiêu chí loại bỏ giọng AI tiêm xuyên suốt, không cắt theo chương
	if chapter <= 3 {
		add("chapter_guide", t.refs.ChapterGuide)
		add("dialogue_writing", t.refs.DialogueWriting)
		add("style_reference", t.refs.StyleReference)
	}

	// tham khảo bổ sung chỉ tải ở chương đầu tiên
	if chapter <= 1 {
		add("chapter_template", t.refs.ChapterTemplate)
		add("content_expansion", t.refs.ContentExpansion)
	}
	return refs
}

func (t *ContextTool) architectReferences() map[string]string {
	refs := map[string]string{}
	add := func(k, v string) {
		if v != "" {
			refs[k] = v
		}
	}
	add("outline_template", t.refs.OutlineTemplate)
	add("character_template", t.refs.CharacterTemplate)
	add("longform_planning", t.refs.LongformPlanning)
	add("differentiation", t.refs.Differentiation)
	add("style_reference", t.refs.StyleReference)
	add("arc_templates", t.refs.ArcTemplates)
	add("anti_ai_tone", t.refs.AntiAITone) // loại giọng AI cho dàn ý architect; cũng xử lý editor đi theo đường Chapter=0
	return refs
}

// foundationStatus kiểm tra tính đầy đủ của thiết định cơ bản, trả về danh sách các mục còn thiếu.
// Dùng chung logic phán định store.FoundationMissing với công cụ save_foundation, đảm bảo
// ready/missing mà LLM thấy trong novel_context luôn nhất quán với foundation_ready
// mà save_foundation trả về (các chi tiết như compass bắt buộc cho truyện dài không bị lệch).
func (t *ContextTool) foundationStatus() (map[string]any, error) {
	missing, err := t.store.FoundationMissing()
	if err != nil {
		return nil, err
	}
	status := map[string]any{"ready": len(missing) == 0}
	if len(missing) > 0 {
		status["missing"] = missing
	}
	if len(missing) == 1 && missing[0] == "foundation_audit" {
		fingerprint, err := t.store.FoundationFingerprint()
		if err != nil {
			return nil, err
		}
		status["fingerprint"] = fingerprint
	}
	if audit, err := t.store.Outline.LoadFoundationAudit(); err != nil {
		return nil, err
	} else if audit != nil && !audit.Ready {
		status["last_audit"] = audit
	}
	return status, nil
}

// buildRelatedChapters tra cứu ngược các chương lịch sử liên quan đến chương hiện tại dựa trên dữ liệu cấu trúc.
// Đề xuất từ 4 chiều: phục bút, xuất hiện nhân vật, thay đổi trạng thái và quan hệ; sau khi lọc trùng trả về tối đa 5 mục.
// Tất cả dữ liệu được truyền qua tham số, không thực hiện IO bổ sung.
func (t *ContextTool) buildRelatedChapters(
	chapter int,
	entry *domain.OutlineEntry,
	foreshadow []domain.ForeshadowEntry,
	relationships []domain.RelationshipEntry,
	stateChanges []domain.StateChange,
	reads *contextReads,
) []domain.RelatedChapter {
	const recentWindow = 10
	const maxResults = 5

	seen := make(map[int]struct{})
	var results []domain.RelatedChapter
	add := func(ch int, reason string) {
		if ch <= 0 || ch >= chapter {
			return
		}
		// các chương gần đây quá gần, không đề xuất
		if ch > chapter-recentWindow {
			return
		}
		if _, ok := seen[ch]; ok {
			return
		}
		seen[ch] = struct{}{}
		results = append(results, domain.RelatedChapter{Chapter: ch, Reason: reason})
	}

	// ghép văn bản dàn ý để khớp từ khóa
	outlineText := entry.Title + " " + entry.CoreEvent
	for _, s := range entry.Scenes {
		outlineText += " " + s
	}

	// 1. tra ngược phục bút: mô tả phục bút đang hoạt động có liên quan đến dàn ý chương hiện tại không
	for _, f := range foreshadow {
		if strings.Contains(outlineText, f.ID) || containsAny(outlineText, strings.Fields(f.Description)) {
			add(f.PlantedAt, fmt.Sprintf("chương cài phục bút %s(%s)", f.ID, utils.TruncateRunes(f.Description, 15)))
		}
		if len(results) >= maxResults {
			break
		}
	}

	// 2. tra ngược xuất hiện nhân vật: duyệt một lần theo lô, IO từ O(số nhân vật×số chương) xuống O(số chương)
	chars, err := t.store.Characters.Load()
	if err != nil {
		reads.warn("related_chapters.characters", err)
	}
	outlineChars := matchOutlineCharacters(outlineText, chars)
	if len(outlineChars) > 0 {
		appearances, err := t.store.Summaries.FindCharacterAppearances(outlineChars, chapter, recentWindow)
		if err != nil {
			reads.warn("related_chapters.summaries", err)
		}
		for _, name := range outlineChars {
			if len(results) >= maxResults {
				break
			}
			if ch, ok := appearances[name]; ok {
				add(ch, fmt.Sprintf("chương xuất hiện cuối của '%s'", name))
			}
		}
	}

	// 3. tra ngược thay đổi trạng thái: thao tác trên slice đã tải, IO bằng 0
	for _, name := range outlineChars {
		if len(results) >= maxResults {
			break
		}
		ch := findLastStateChange(stateChanges, name, chapter)
		if ch > 0 && ch <= chapter-recentWindow {
			add(ch, fmt.Sprintf("chương thay đổi trạng thái của '%s'", name))
		}
	}

	// 4. tra ngược quan hệ: biến đổi quan hệ gần nhất giữa các cặp nhân vật trong chương hiện tại
	if len(relationships) > 0 && len(outlineChars) >= 2 {
		charSet := make(map[string]struct{}, len(outlineChars))
		for _, c := range outlineChars {
			charSet[c] = struct{}{}
		}
		for _, r := range relationships {
			if len(results) >= maxResults {
				break
			}
			_, aIn := charSet[r.CharacterA]
			_, bIn := charSet[r.CharacterB]
			if aIn && bIn {
				add(r.Chapter, fmt.Sprintf("biến đổi quan hệ %s-%s", r.CharacterA, r.CharacterB))
			}
		}
	}

	return results
}

// findLastStateChange tìm số chương của lần thay đổi gần nhất của thực thể trong danh sách thay đổi trạng thái đã tải.
func findLastStateChange(changes []domain.StateChange, entity string, currentChapter int) int {
	for i := len(changes) - 1; i >= 0; i-- {
		if changes[i].Entity == entity && changes[i].Chapter < currentChapter {
			return changes[i].Chapter
		}
	}
	return 0
}

// matchOutlineCharacters khớp tên nhân vật xuất hiện từ văn bản dàn ý.
func matchOutlineCharacters(text string, chars []domain.Character) []string {
	var matched []string
	for _, c := range chars {
		if strings.Contains(text, c.Name) {
			matched = append(matched, c.Name)
			continue
		}
		for _, alias := range c.Aliases {
			if strings.Contains(text, alias) {
				matched = append(matched, c.Name)
				break
			}
		}
	}
	return matched
}

// containsAny kiểm tra text có chứa bất kỳ từ nào trong words không (ít nhất 2 ký tự mới khớp, tránh nhiễu).
func containsAny(text string, words []string) bool {
	for _, w := range words {
		if len([]rune(w)) >= 2 && strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func (t *ContextTool) selectStoryThreads(state contextBuildState) []domain.RecallItem {
	if state.currentEntry == nil {
		return nil
	}
	if len(state.foreshadow) < storyThreadRecallThreshold {
		return nil
	}

	const maxThreads = 5
	var items []domain.RecallItem
	seen := make(map[string]struct{})
	picked := make(map[string]struct{}) // ID phục bút đã chọn, dùng để lọc trùng khi bổ sung theo tuổi
	add := func(item domain.RecallItem) {
		key := item.Kind + "|" + item.Key + "|" + item.Summary
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		picked[item.Key] = struct{}{}
		items = append(items, item)
	}

	// 1. gợi nhớ theo liên quan: phục bút trùng từ khóa focus của chương hiện tại.
	focusTerms := recallFocusTerms(state.currentEntry, state.chapterPlan)
	focusText := strings.Join(focusTerms, " ")
	for _, entry := range state.foreshadow {
		if !matchesRecallTerms(entry.ID+" "+entry.Description, focusTerms) && !strings.Contains(focusText, entry.ID) {
			continue
		}
		add(domain.RecallItem{
			Kind:    "story_thread",
			Key:     entry.ID,
			Chapter: entry.PlantedAt,
			Reason:  "chương hiện tại có thể cần kế thừa phục bút hiện có",
			Summary: fmt.Sprintf("Phục bút %q cài ở chương %d: %s", entry.ID, entry.PlantedAt, utils.TruncateRunes(entry.Description, 30)),
		})
		if len(items) >= maxThreads {
			return items
		}
	}

	// 2. bổ sung theo tuổi: phục bút không liên quan đến chương hiện tại nhưng treo lâu chưa thu (ưu tiên cũ nhất), bổ sung vào chỗ còn thiếu.
	//    Bù điểm mù tự nhiên của gợi nhớ theo liên quan — những tuyến treo một mình quá lâu mà không khớp từ khóa ở chương này.
	for _, entry := range agingForeshadow(state.foreshadow, state.chapter, picked) {
		add(domain.RecallItem{
			Kind:    "story_thread",
			Key:     entry.ID,
			Chapter: entry.PlantedAt,
			Reason:  "phục bút treo lâu chưa thu, chú ý đẩy tiến hoặc thu hồi đúng lúc",
			Summary: fmt.Sprintf("Phục bút %q cài chương %d, đã %d chương chưa thu: %s", entry.ID, entry.PlantedAt, state.chapter-entry.PlantedAt, utils.TruncateRunes(entry.Description, 30)),
		})
		if len(items) >= maxThreads {
			break
		}
	}

	return items
}

// agingForeshadow trả về các phục bút chưa thu có tuổi ≥ foreshadowAgingChapters, sắp xếp ưu tiên cũ nhất trước,
// bỏ qua những mục đã được gợi nhớ theo liên quan chọn vào picked. Tham số all đã là danh sách active (chưa thu), không cần lọc trạng thái lại.
func agingForeshadow(all []domain.ForeshadowEntry, chapter int, picked map[string]struct{}) []domain.ForeshadowEntry {
	var aging []domain.ForeshadowEntry
	for _, e := range all {
		if _, ok := picked[e.ID]; ok {
			continue
		}
		if e.PlantedAt <= 0 || chapter-e.PlantedAt < foreshadowAgingChapters {
			continue
		}
		aging = append(aging, e)
	}
	sort.SliceStable(aging, func(i, j int) bool {
		return aging[i].PlantedAt < aging[j].PlantedAt
	})
	return aging
}

func (t *ContextTool) selectReviewLessons(chapter int, reads *contextReads) []domain.RecallItem {
	if chapter <= 1 {
		return nil
	}

	var items []domain.RecallItem
	seen := make(map[string]struct{})
	add := func(item domain.RecallItem) {
		key := item.Summary
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		items = append(items, item)
	}

	appendReview := func(review *domain.ReviewEntry) bool {
		if review == nil {
			return false
		}
		for i, miss := range review.ContractMisses {
			add(domain.RecallItem{
				Kind:    "review_lesson",
				Key:     fmt.Sprintf("review-%d-contract-%d", review.Chapter, i),
				Chapter: review.Chapter,
				Reason:  "thẩm định gần đây chỉ ra mục contract bị bỏ sót",
				Summary: fmt.Sprintf("chương %d thiếu contract: %s", review.Chapter, miss),
			})
			if len(items) >= 3 {
				return true
			}
		}
		for i, issue := range review.Issues {
			switch issue.Severity {
			case "", "warning", "error", "critical":
				add(domain.RecallItem{
					Kind:    "review_lesson",
					Key:     fmt.Sprintf("review-%d-issue-%d", review.Chapter, i),
					Chapter: review.Chapter,
					Reason:  "thẩm định gần đây chỉ ra vấn đề cần tránh lặp lại",
					Summary: fmt.Sprintf("nhắc nhở thẩm định chương %d: %s", review.Chapter, utils.TruncateRunes(issue.Description, 36)),
				})
			}
			if len(items) >= 3 {
				return true
			}
		}
		return false
	}

	for ch := chapter - 1; ch >= max(chapter-3, 1); ch-- {
		review, err := t.store.World.LoadReview(ch)
		if err != nil {
			reads.warn("review", err)
			continue
		}
		if appendReview(review) {
			return items
		}
	}

	globalReview, err := t.store.World.LoadLastReview(chapter - 1)
	if err != nil {
		reads.warn("global_review", err)
	} else if appendReview(globalReview) {
		return items
	}
	return items
}

func recallFocusTerms(entry *domain.OutlineEntry, plan *domain.ChapterPlan) []string {
	if entry == nil {
		return nil
	}
	var terms []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" {
			terms = append(terms, v)
		}
	}

	add(entry.Title)
	add(entry.CoreEvent)
	add(entry.Hook)
	for _, scene := range entry.Scenes {
		add(scene)
	}
	if plan != nil {
		add(plan.Goal)
		add(plan.Hook)
		for _, point := range plan.Contract.PayoffPoints {
			add(point)
		}
		add(plan.Contract.HookGoal)
	}
	return terms
}

func matchesRecallTerms(text string, terms []string) bool {
	for _, term := range terms {
		term = strings.TrimSpace(term)
		if len([]rune(term)) < 2 {
			continue
		}
		if strings.Contains(text, term) || strings.Contains(term, text) {
			return true
		}
		if hasMeaningfulOverlap(term, text) {
			return true
		}
	}
	return false
}

func hasMeaningfulOverlap(a, b string) bool {
	ar := []rune(strings.TrimSpace(a))
	br := []rune(strings.TrimSpace(b))
	if len(ar) < 5 || len(br) < 5 {
		return false
	}
	shorter := len(ar)
	if len(br) < shorter {
		shorter = len(br)
	}
	threshold := 5
	switch {
	case shorter >= 12:
		threshold = 7
	case shorter >= 9:
		threshold = 6
	}
	return longestCommonSubstringRunes(ar, br) >= threshold
}

const storyThreadRecallThreshold = 6
const storyThreadRecallMinSelected = 2

// foreshadowAgingChapters: một phục bút kể từ khi cài mà vượt quá số chương này vẫn chưa thu, coi là "treo lâu".
// Loại phục bút này dù không liên quan đến từ khóa chương hiện tại vẫn được bổ sung vào story_threads, tránh bị lãng quên trong truyện dài
// (gợi nhớ theo liên quan tự nhiên chỉ thấy tuyến liên quan đến chương này, không thấy tuyến treo một mình quá lâu).
// Tuổi là sự thật thuần code (chương hiện tại - chương cài), chỉ nêu "đã treo N chương chưa thu", không ra lệnh.
const foreshadowAgingChapters = 30

func longestCommonSubstringRunes(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	prev := make([]int, len(b)+1)
	best := 0
	for i := 1; i <= len(a); i++ {
		curr := make([]int, len(b)+1)
		for j := 1; j <= len(b); j++ {
			if a[i-1] != b[j-1] {
				continue
			}
			curr[j] = prev[j-1] + 1
			if curr[j] > best {
				best = curr[j]
			}
		}
		prev = curr
	}
	return best
}

// truncateRunes cắt bớt chuỗi đến số rune chỉ định.
