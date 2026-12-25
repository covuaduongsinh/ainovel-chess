package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
)

// ErrOutlineChapterNotFound biểu thị chương chưa vào dàn ý hiện tại.
var ErrOutlineChapterNotFound = errors.New("outline chapter not found")

// OutlineStore quản lý tiền đề câu chuyện, dàn ý (phẳng/phân tầng) và la bàn.
type OutlineStore struct{ io *IO }

func NewOutlineStore(io *IO) *OutlineStore { return &OutlineStore{io: io} }

// SavePremise lưu tiền đề câu chuyện vào premise.md.
func (s *OutlineStore) SavePremise(content string) error {
	return s.io.WriteMarkdown("premise.md", content)
}

// LoadPremise đọc premise.md. Trả về chuỗi rỗng nếu không tồn tại.
func (s *OutlineStore) LoadPremise() (string, error) {
	data, err := s.io.ReadFile("premise.md")
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(data), err
}

// SaveOutline lưu đồng thời outline.json và outline.md (ghi nguyên tử).
func (s *OutlineStore) SaveOutline(entries []domain.OutlineEntry) error {
	return s.io.WithWriteLock(func() error {
		return s.saveOutlineUnlocked(entries)
	})
}

func (s *OutlineStore) saveOutlineUnlocked(entries []domain.OutlineEntry) error {
	if err := s.io.WriteJSONUnlocked("outline.json", entries); err != nil {
		return err
	}
	return s.io.WriteMarkdownUnlocked("outline.md", renderOutline(entries))
}

// LoadOutline đọc dàn ý có cấu trúc từ outline.json.
func (s *OutlineStore) LoadOutline() ([]domain.OutlineEntry, error) {
	var entries []domain.OutlineEntry
	if err := s.io.ReadJSON("outline.json", &entries); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return entries, nil
}

// GetChapterOutline lấy mục dàn ý của chương được chỉ định.
func (s *OutlineStore) GetChapterOutline(chapter int) (*domain.OutlineEntry, error) {
	entries, err := s.LoadOutline()
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Chapter == chapter {
			return &entries[i], nil
		}
	}
	return nil, fmt.Errorf("%w: chapter %d", ErrOutlineChapterNotFound, chapter)
}

// SaveLayeredOutline lấy dàn ý phân tầng làm nguồn duy nhất, lưu bản phân tầng và đồng bộ dựng lại bản phẳng dẫn xuất.
// Caller không cần, cũng không nên tự duy trì outline.json/outline.md.
func (s *OutlineStore) SaveLayeredOutline(volumes []domain.VolumeOutline) error {
	return s.io.WithWriteLock(func() error {
		assignLayeredIndexes(volumes)
		return s.saveLayeredViewsUnlocked(volumes)
	})
}

// LoadLayeredOutline đọc dàn ý phân tầng.
func (s *OutlineStore) LoadLayeredOutline() ([]domain.VolumeOutline, error) {
	var volumes []domain.VolumeOutline
	if err := s.io.ReadJSON("layered_outline.json", &volumes); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	repairMissingLayeredIndexes(volumes)
	return volumes, nil
}

// ClearLayeredOutline xóa các tệp dàn ý phân tầng.
func (s *OutlineStore) ClearLayeredOutline() error {
	return s.io.WithWriteLock(func() error {
		if err := s.io.RemoveFileUnlocked("layered_outline.json"); err != nil {
			return err
		}
		return s.io.RemoveFileUnlocked("layered_outline.md")
	})
}

// GetChapterFromLayered tìm kiếm trong dàn ý phân tầng theo số chương toàn cục.
func (s *OutlineStore) GetChapterFromLayered(chapter int) (*domain.OutlineEntry, error) {
	volumes, err := s.LoadLayeredOutline()
	if err != nil {
		return nil, err
	}
	ch := 1
	for _, v := range volumes {
		for _, a := range v.Arcs {
			for i := range a.Chapters {
				if ch == chapter {
					e := a.Chapters[i]
					e.Chapter = ch
					return &e, nil
				}
				ch++
			}
		}
	}
	return nil, fmt.Errorf("%w: chapter %d in layered outline", ErrOutlineChapterNotFound, chapter)
}

// LocateChapter xác định tập và cung chứa chương theo số chương toàn cục.
func (s *OutlineStore) LocateChapter(chapter int) (volume, arc int, err error) {
	volumes, err := s.LoadLayeredOutline()
	if err != nil {
		return 0, 0, err
	}
	ch := 1
	for _, v := range volumes {
		for _, a := range v.Arcs {
			for range a.Chapters {
				if ch == chapter {
					return v.Index, a.Index, nil
				}
				ch++
			}
		}
	}
	return 0, 0, fmt.Errorf("%w: chapter %d in layered outline", ErrOutlineChapterNotFound, chapter)
}

// ArcBoundary thông tin ranh giới cung.
type ArcBoundary struct {
	IsArcEnd       bool
	IsVolumeEnd    bool
	Volume         int
	Arc            int
	StartChapter   int
	EndChapter     int
	NextVolume     int
	NextArc        int
	NeedsExpansion bool
	NeedsNewVolume bool // cuối tập và layered_outline hiện tại không có tập tiếp theo
	nextVolumePos  int
	nextArcPos     int
}

// HasNextArc kiểm tra có còn cung tiếp theo không.
func (b *ArcBoundary) HasNextArc() bool {
	return b.NextVolume > 0 || b.NextArc > 0
}

// CheckArcBoundary kiểm tra một chương có phải là chương cuối của cung/tập không.
func (s *OutlineStore) CheckArcBoundary(chapter int) (*ArcBoundary, error) {
	volumes, err := s.LoadLayeredOutline()
	if err != nil || len(volumes) == 0 {
		return nil, err
	}
	return checkArcBoundary(volumes, chapter), nil
}

func checkArcBoundary(volumes []domain.VolumeOutline, chapter int) *ArcBoundary {
	type arcPos struct {
		volIdx, arcIdx int
		volume, arc    int
		chInArc        int
		arcLen         int
		arcStart       int
	}

	ch := 1
	var cur *arcPos
	for vi, v := range volumes {
		for ai, a := range v.Arcs {
			arcStart := ch
			for ci := range a.Chapters {
				if ch == chapter {
					cur = &arcPos{
						volIdx:   vi,
						arcIdx:   ai,
						volume:   v.Index,
						arc:      a.Index,
						chInArc:  ci,
						arcLen:   len(a.Chapters),
						arcStart: arcStart,
					}
				}
				ch++
			}
		}
	}
	if cur == nil {
		return nil
	}

	b := &ArcBoundary{
		Volume:        cur.volume,
		Arc:           cur.arc,
		StartChapter:  cur.arcStart,
		EndChapter:    cur.arcStart + cur.arcLen - 1,
		nextVolumePos: -1,
		nextArcPos:    -1,
	}

	isLastChInArc := cur.chInArc == cur.arcLen-1
	isLastArcInVol := cur.arcIdx == len(volumes[cur.volIdx].Arcs)-1

	// Next*/NeedsExpansion/NeedsNewVolume chỉ có ý nghĩa ở cuối cung, nếu không sẽ khiến coordinator lầm tưởng cần mở rộng cung tiếp theo sớm.
	if !isLastChInArc {
		return b
	}

	b.IsArcEnd = true
	if isLastArcInVol {
		b.IsVolumeEnd = true
	}

	found := false
	for vi := cur.volIdx; vi < len(volumes); vi++ {
		startArc := 0
		if vi == cur.volIdx {
			startArc = cur.arcIdx + 1
		}
		for ai := startArc; ai < len(volumes[vi].Arcs); ai++ {
			b.NextVolume = volumes[vi].Index
			b.NextArc = volumes[vi].Arcs[ai].Index
			b.NeedsExpansion = !volumes[vi].Arcs[ai].IsExpanded()
			b.nextVolumePos = vi
			b.nextArcPos = ai
			found = true
			break
		}
		if found {
			break
		}
	}

	if b.IsVolumeEnd && !found {
		b.NeedsNewVolume = true
	}

	return b
}

// CompletedArcBoundaries trả ranh giới các cung chi tiết đã hoàn thành theo thứ tự câu chuyện.
func (s *OutlineStore) CompletedArcBoundaries(lastCompleted int) ([]ArcBoundary, error) {
	volumes, err := s.LoadLayeredOutline()
	if err != nil {
		return nil, err
	}
	chapter := 1
	var result []ArcBoundary
	for _, volume := range volumes {
		for arcIndex, arc := range volume.Arcs {
			if len(arc.Chapters) == 0 {
				continue
			}
			start := chapter
			end := start + len(arc.Chapters) - 1
			chapter = end + 1
			if end > lastCompleted {
				return result, nil
			}
			result = append(result, ArcBoundary{
				IsArcEnd: true, IsVolumeEnd: arcIndex == len(volume.Arcs)-1,
				Volume: volume.Index, Arc: arc.Index, StartChapter: start, EndChapter: end,
			})
		}
	}
	return result, nil
}

// expandArcAtUnlocked mở rộng cung được chỉ định theo thứ tự câu chuyện, không nhận khoá cấu trúc do mô hình cung cấp.
func (s *OutlineStore) expandArcAtUnlocked(volumes []domain.VolumeOutline, volumePos, arcPos int, expansion domain.ArcExpansion) ([]domain.VolumeOutline, error) {
	if strings.TrimSpace(expansion.Title) == "" {
		return nil, fmt.Errorf("tiêu đề cung không được rỗng")
	}
	if strings.TrimSpace(expansion.Goal) == "" {
		return nil, fmt.Errorf("mục tiêu cung không được rỗng")
	}
	if len(expansion.Chapters) == 0 {
		return nil, fmt.Errorf("mở rộng cung phải có ít nhất một chương")
	}

	if volumePos < 0 || volumePos >= len(volumes) || arcPos < 0 || arcPos >= len(volumes[volumePos].Arcs) {
		return nil, fmt.Errorf("arc position out of range: volume=%d, arc=%d", volumePos+1, arcPos+1)
	}
	arc := &volumes[volumePos].Arcs[arcPos]
	if arc.IsExpanded() {
		current := domain.ArcExpansion{Title: arc.Title, Goal: arc.Goal, Chapters: arc.Chapters}
		if !reflect.DeepEqual(current, expansion) {
			return nil, fmt.Errorf("arc already expanded: volume=%d, arc=%d", volumePos+1, arcPos+1)
		}
	} else {
		arc.Title = expansion.Title
		arc.Goal = expansion.Goal
		arc.Chapters = expansion.Chapters
		arc.EstimatedChapters = 0
	}
	if err := s.saveLayeredViewsUnlocked(volumes); err != nil {
		return nil, err
	}
	return volumes, nil
}

// appendVolumeUnlocked phương thức nội bộ, được gọi trong phối hợp liên miền Store.AppendVolume.
func (s *OutlineStore) appendVolumeUnlocked(vol domain.VolumeOutline) ([]domain.VolumeOutline, domain.VolumeOutline, error) {
	var volumes []domain.VolumeOutline
	if err := s.io.ReadJSONUnlocked("layered_outline.json", &volumes); err != nil {
		return nil, domain.VolumeOutline{}, fmt.Errorf("load layered_outline: %w", err)
	}
	repairMissingLayeredIndexes(volumes)
	// Dàn ý ban đầu thường tạo sẵn các vỏ tập rỗng (chỉ có tiêu đề) làm lộ trình. Tập mới điền vào vỏ rỗng
	// đầu tiên nếu có, nếu không mới nối vào cuối; không thì architect kẹt ở vỏ rỗng mà expand_arc không thấy cung.
	target := len(volumes)
	for i := range volumes {
		if !volumes[i].IsExpanded() {
			target = i
			break
		}
	}
	nextIndex := 1
	if target < len(volumes) {
		nextIndex = volumes[target].Index
	} else if len(volumes) > 0 {
		nextIndex = volumes[len(volumes)-1].Index + 1
	}
	numberVolume(&vol, nextIndex)
	// Bước kế của AppendVolume còn cập nhật Progress. Nếu tiến trình bị ngắt giữa "đã thêm dàn ý, Progress
	// chưa cập nhật", khôi phục sẽ thử lại cùng payload đã lưu; tập cuối (đã có cung) hoàn toàn giống thì coi là bất biến,
	// để lần thử lại cùng tham số bổ sung nốt Progress thay vì thêm trùng.
	if target > 0 && sameVolumePlan(volumes[target-1], vol) {
		vol = volumes[target-1]
	} else {
		if err := validateAppendVolume(vol); err != nil {
			return nil, domain.VolumeOutline{}, err
		}
		if target < len(volumes) {
			volumes[target] = vol
			if vol.Final {
				volumes = volumes[:target+1] // tập kết: bỏ các vỏ rỗng còn lại phía sau
			}
		} else {
			volumes = append(volumes, vol)
		}
	}
	// Dù tập đã tồn tại vẫn ghi lại toàn bộ bản dẫn xuất; lần trước có thể ngắt đúng sau khi layered JSON đã ghi,
	// trước khi flat outline/Markdown được ghi.
	if err := s.saveLayeredViewsUnlocked(volumes); err != nil {
		return nil, domain.VolumeOutline{}, err
	}
	return volumes, vol, nil
}

// saveLayeredViewsUnlocked lấy dàn ý phân tầng làm nguồn duy nhất, dựng lại Markdown và bản phẳng dẫn xuất.
// Caller phải giữ khoá ghi của OutlineStore.
func (s *OutlineStore) saveLayeredViewsUnlocked(volumes []domain.VolumeOutline) error {
	repairMissingLayeredIndexes(volumes)
	if err := s.io.WriteJSONUnlocked("layered_outline.json", volumes); err != nil {
		return err
	}
	if err := s.io.WriteMarkdownUnlocked("layered_outline.md", renderLayeredOutline(volumes)); err != nil {
		return err
	}
	if err := s.saveOutlineUnlocked(domain.FlattenOutline(volumes)); err != nil {
		return err
	}
	return nil
}

func (s *OutlineStore) reviseFlatTailUnlocked(fromChapter int, replacement []domain.OutlineEntry) ([]domain.OutlineEntry, error) {
	var outline []domain.OutlineEntry
	if err := s.io.ReadJSONUnlocked("outline.json", &outline); err != nil {
		return nil, fmt.Errorf("load outline: %w: %w", errs.ErrStoreRead, err)
	}
	if fromChapter > len(outline)+1 {
		return nil, fmt.Errorf("from_chapter=%d vượt quá cuối dàn ý %d: %w",
			fromChapter, len(outline), errs.ErrToolPrecondition)
	}
	updated := append([]domain.OutlineEntry(nil), outline[:fromChapter-1]...)
	updated = append(updated, replacement...)
	if len(updated) == 0 {
		return nil, fmt.Errorf("dàn ý sau khi sửa không được rỗng: %w", errs.ErrToolPrecondition)
	}
	for i := range updated {
		updated[i].Chapter = i + 1
	}
	if err := s.saveOutlineUnlocked(updated); err != nil {
		return nil, fmt.Errorf("save outline: %w: %w", errs.ErrStoreWrite, err)
	}
	return updated, nil
}

func (s *OutlineStore) reviseLayeredTailUnlocked(fromChapter int, replacement []domain.OutlineEntry) ([]domain.VolumeOutline, error) {
	var volumes []domain.VolumeOutline
	if err := s.io.ReadJSONUnlocked("layered_outline.json", &volumes); err != nil {
		return nil, fmt.Errorf("load layered_outline: %w: %w", errs.ErrStoreRead, err)
	}
	if err := reviseLayeredTail(volumes, fromChapter, replacement); err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrToolPrecondition, err)
	}
	if err := s.saveLayeredViewsUnlocked(volumes); err != nil {
		return nil, fmt.Errorf("save layered outline: %w: %w", errs.ErrStoreWrite, err)
	}
	return volumes, nil
}

// reviseLayeredTail thay phần đuôi của cung chứa fromChapter tính từ chương đó. Nếu fromChapter nằm đúng
// sau cuối dàn ý phẳng hiện tại thì nối vào cung đã mở rộng cuối cùng.
func reviseLayeredTail(volumes []domain.VolumeOutline, fromChapter int, replacement []domain.OutlineEntry) error {
	chapter := 1
	targetVolume, targetArc, local := -1, -1, -1
	lastVolume, lastArc := -1, -1
	for vi := range volumes {
		for ai := range volumes[vi].Arcs {
			chapters := volumes[vi].Arcs[ai].Chapters
			if len(chapters) == 0 {
				continue
			}
			lastVolume, lastArc = vi, ai
			if fromChapter >= chapter && fromChapter < chapter+len(chapters) {
				targetVolume, targetArc = vi, ai
				local = fromChapter - chapter
				break
			}
			chapter += len(chapters)
		}
		if targetVolume >= 0 {
			break
		}
	}
	if targetVolume < 0 && fromChapter == chapter && lastVolume >= 0 {
		targetVolume, targetArc = lastVolume, lastArc
		local = len(volumes[lastVolume].Arcs[lastArc].Chapters)
	}
	if targetVolume < 0 {
		return fmt.Errorf("from_chapter=%d không nằm trong phạm vi dàn ý đã mở rộng", fromChapter)
	}

	arc := &volumes[targetVolume].Arcs[targetArc]
	updated := append([]domain.OutlineEntry(nil), arc.Chapters[:local]...)
	updated = append(updated, replacement...)
	if len(updated) == 0 {
		return fmt.Errorf("cung đích sau khi sửa không được rỗng")
	}
	arc.Chapters = updated
	arc.EstimatedChapters = 0
	return nil
}

func validateAppendVolume(vol domain.VolumeOutline) error {
	if len(vol.Arcs) == 0 {
		return fmt.Errorf("tập mới phải chứa ít nhất một cung")
	}
	if !vol.Arcs[0].IsExpanded() {
		return fmt.Errorf("cung đầu tiên của tập mới phải chứa các chương chi tiết")
	}
	return nil
}

func assignLayeredIndexes(volumes []domain.VolumeOutline) {
	for i := range volumes {
		numberVolume(&volumes[i], i+1)
	}
}

// repairMissingLayeredIndexes tương thích dàn ý mà bản cũ từng bỏ trống index tùy chọn thành 0.
// Định danh dương giữ nguyên, tránh đổi phạm vi của tóm tắt và checkpoint đã có.
func repairMissingLayeredIndexes(volumes []domain.VolumeOutline) {
	for vi := range volumes {
		if volumes[vi].Index <= 0 {
			volumes[vi].Index = vi + 1
		}
		for ai := range volumes[vi].Arcs {
			if volumes[vi].Arcs[ai].Index <= 0 {
				volumes[vi].Arcs[ai].Index = ai + 1
			}
		}
	}
}

func numberVolume(volume *domain.VolumeOutline, index int) {
	volume.Index = index
	for i := range volume.Arcs {
		volume.Arcs[i].Index = i + 1
	}
}

func sameVolumePlan(a, b domain.VolumeOutline) bool {
	a.Arcs, b.Arcs = slices.Clone(a.Arcs), slices.Clone(b.Arcs)
	numberVolume(&a, 1)
	numberVolume(&b, 1)
	return reflect.DeepEqual(a, b)
}

// SaveCompass lưu la bàn hướng kết thúc.
func (s *OutlineStore) SaveCompass(compass domain.StoryCompass) error {
	if compass.EndingDirection == "" {
		return fmt.Errorf("ending_direction không được rỗng")
	}
	return s.io.WriteJSON("meta/compass.json", compass)
}

// LoadCompass đọc la bàn hướng kết thúc.
func (s *OutlineStore) LoadCompass() (*domain.StoryCompass, error) {
	var c domain.StoryCompass
	if err := s.io.ReadJSON("meta/compass.json", &c); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return &c, nil
}

// SaveFoundationAudit lưu rà soát ngữ nghĩa của Architect về thiết định nền tảng hiện tại.
func (s *OutlineStore) SaveFoundationAudit(a domain.FoundationAudit) error {
	return s.io.WriteJSON("meta/foundation_audit.json", a)
}

// LoadFoundationAudit đọc lần rà soát ngữ nghĩa thiết định nền tảng gần nhất.
func (s *OutlineStore) LoadFoundationAudit() (*domain.FoundationAudit, error) {
	var a domain.FoundationAudit
	if err := s.io.ReadJSON("meta/foundation_audit.json", &a); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return &a, nil
}

func renderLayeredOutline(volumes []domain.VolumeOutline) string {
	var b strings.Builder
	b.WriteString("# Dàn ý phân tầng\n\n")
	ch := 1
	for _, v := range volumes {
		fmt.Fprintf(&b, "## Tập %d: %s\n\n", v.Index, v.Title)
		fmt.Fprintf(&b, "**Chủ đề**: %s\n\n", v.Theme)
		for _, a := range v.Arcs {
			fmt.Fprintf(&b, "### Cung %d: %s\n\n", a.Index, a.Title)
			fmt.Fprintf(&b, "**Mục tiêu**: %s\n\n", a.Goal)
			if !a.IsExpanded() {
				fmt.Fprintf(&b, "*(chờ mở rộng, ước tính %d chương)*\n\n", a.EstimatedChapters)
				continue
			}
			for _, e := range a.Chapters {
				fmt.Fprintf(&b, "#### Chương %d: %s\n\n", ch, e.Title)
				fmt.Fprintf(&b, "**Sự kiện cốt lõi**: %s\n\n", e.CoreEvent)
				if e.Hook != "" {
					fmt.Fprintf(&b, "**Móc thu hút**: %s\n\n", e.Hook)
				}
				ch++
			}
		}
	}
	return b.String()
}

func renderOutline(entries []domain.OutlineEntry) string {
	var b strings.Builder
	b.WriteString("# Dàn ý\n\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "## Chương %d: %s\n\n", e.Chapter, e.Title)
		fmt.Fprintf(&b, "**Sự kiện cốt lõi**: %s\n\n", e.CoreEvent)
		if e.Hook != "" {
			fmt.Fprintf(&b, "**Móc thu hút**: %s\n\n", e.Hook)
		}
		if len(e.Scenes) > 0 {
			b.WriteString("**Cảnh**:\n")
			for i, sc := range e.Scenes {
				fmt.Fprintf(&b, "%d. %s\n", i+1, sc)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// ── Bể phản hồi dàn ý của Writer ──
//
// feedback (lệch/đề xuất) của commit_chapter được lưu bền ở đây, architect tiêu thụ qua novel_context ở lần thao tác cấu trúc kế tiếp
// (expand_next_arc / append_volume / update_compass) rồi xoá.
// Vòng kín sự thật: công cụ ghi đĩa → tiêm ngữ cảnh → thao tác cấu trúc tiêu thụ (docs/engine-arbiter.md chặn số 1).

// ChapterFeedback một phản hồi dàn ý kèm số chương.
type ChapterFeedback struct {
	Chapter          int      `json:"chapter"`
	StoryChanged     bool     `json:"story_changed,omitempty"`
	ChangeSummary    string   `json:"change_summary,omitempty"`
	Deviation        string   `json:"deviation,omitempty"`
	Suggestion       string   `json:"suggestion,omitempty"`
	DownstreamIssues []string `json:"downstream_issues,omitempty"`
	At               string   `json:"at"`
}

// RequiresImmediateReview phân biệt ảnh hưởng do sửa đổi bên ngoài với phản hồi viết thông thường. Phản hồi thường đợi lần
// thao tác cấu trúc tự nhiên kế tiếp hấp thụ; sửa đổi bên ngoài có thể làm dàn ý sắp viết tiếp mất hiệu lực, phải giao Architect trước.
func (f ChapterFeedback) RequiresImmediateReview() bool {
	return f.StoryChanged || strings.TrimSpace(f.ChangeSummary) != "" || len(f.DownstreamIssues) > 0
}

const outlineFeedbackFile = "meta/outline_feedback.jsonl"
const outlineFeedbackResolutionFile = "meta/outline_feedback_resolution.json"

// AppendOutlineFeedback nối thêm một phản hồi của writer. Cùng chương và nội dung coi là một sự thật,
// để commit sập trước ProgressMarked rồi phát lại không cộng trùng phản hồi kèm theo.
func (s *OutlineStore) AppendOutlineFeedback(fb ChapterFeedback) error {
	return s.io.WithWriteLock(func() error {
		existing, err := s.io.ReadFileUnlocked(outlineFeedbackFile)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		currentFeedback, err := parseOutlineFeedback(existing)
		if err != nil {
			return err
		}
		for _, current := range currentFeedback {
			if current.Chapter == fb.Chapter && current.StoryChanged == fb.StoryChanged &&
				current.ChangeSummary == fb.ChangeSummary && current.Deviation == fb.Deviation &&
				current.Suggestion == fb.Suggestion && reflect.DeepEqual(current.DownstreamIssues, fb.DownstreamIssues) {
				return nil
			}
		}
		if fb.At == "" {
			fb.At = time.Now().Format(time.RFC3339)
		}
		data, err := json.Marshal(fb)
		if err != nil {
			return err
		}
		return s.io.AppendLineUnlocked(outlineFeedbackFile, append(data, '\n'))
	})
}

// LoadPendingOutlineFeedback đọc phản hồi chưa tiêu thụ (cũ→mới). Dòng hỏng trả lỗi tường minh,
// tránh Architect tiếp tục thao tác cấu trúc trên ngữ cảnh thiếu phản hồi rồi xoá tệp gốc.
func (s *OutlineStore) LoadPendingOutlineFeedback() ([]ChapterFeedback, error) {
	s.io.mu.RLock()
	defer s.io.mu.RUnlock()
	data, err := os.ReadFile(s.io.path(outlineFeedbackFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseOutlineFeedback(data)
}

func (s *OutlineStore) SaveOutlineFeedbackResolution(reason string, count int) error {
	return s.io.WriteJSON(outlineFeedbackResolutionFile, struct {
		Reason   string `json:"reason"`
		Resolved int    `json:"resolved"`
		At       string `json:"at"`
	}{Reason: reason, Resolved: count, At: time.Now().Format(time.RFC3339)})
}

func parseOutlineFeedback(data []byte) ([]ChapterFeedback, error) {
	var out []ChapterFeedback
	for lineNo, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var fb ChapterFeedback
		if err := json.Unmarshal([]byte(line), &fb); err != nil {
			return nil, fmt.Errorf("parse %s line %d: %w", outlineFeedbackFile, lineNo+1, err)
		}
		out = append(out, fb)
	}
	return out, nil
}

// ClearOutlineFeedback xoá bể phản hồi (thao tác cấu trúc của architect thành công = phản hồi đã được tham khảo).
func (s *OutlineStore) ClearOutlineFeedback() error {
	s.io.mu.Lock()
	defer s.io.mu.Unlock()
	data, err := os.ReadFile(s.io.path(outlineFeedbackFile))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := parseOutlineFeedback(data); err != nil {
		return err
	}
	err = os.Remove(s.io.path(outlineFeedbackFile))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
