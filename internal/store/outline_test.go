package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
)

func setupLayered(t *testing.T, volumes []domain.VolumeOutline) *Store {
	t.Helper()
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatalf("SaveLayeredOutline: %v", err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatalf("SetLayered: %v", err)
	}
	return s
}

func TestSaveLayeredOutlineRebuildsFlatProjection(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{{Chapter: 1, Title: "tiêu đề lỗi thời"}}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}

	volumes := []domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Theme: "Khởi hành",
		Arcs: []domain.ArcOutline{{
			Index: 1, Title: "Cung một", Goal: "bước vào thế giới mới",
			Chapters: []domain.OutlineEntry{
				{Chapter: 99, Title: "Mới một", CoreEvent: "Khởi hành", Hook: "phát hiện"},
				{Chapter: 100, Title: "Mới hai", CoreEvent: "đi sâu", Hook: "nguy cơ"},
			},
		}},
	}}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatalf("SaveLayeredOutline: %v", err)
	}

	flat, err := s.Outline.LoadOutline()
	if err != nil {
		t.Fatalf("LoadOutline: %v", err)
	}
	if len(flat) != 2 || flat[0].Chapter != 1 || flat[0].Title != "Mới một" || flat[1].Chapter != 2 || flat[1].Title != "Mới hai" {
		t.Fatalf("flat projection = %+v", flat)
	}
	markdown, err := os.ReadFile(filepath.Join(s.Dir(), "outline.md"))
	if err != nil {
		t.Fatalf("read outline.md: %v", err)
	}
	if !strings.Contains(string(markdown), "Mới một") || strings.Contains(string(markdown), "tiêu đề lỗi thời") {
		t.Fatalf("outline.md chưa được dựng lại đồng bộ:\n%s", markdown)
	}
}

func TestCheckArcBoundaryNeedsNewVolume(t *testing.T) {
	// Chỉ có 1 tập 1 cung 1 chương và không Final → phải kích hoạt NeedsNewVolume
	s := setupLayered(t, []domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Theme: "Khởi đầu",
		Arcs: []domain.ArcOutline{{
			Index: 1, Title: "Cung đầu", Goal: "Mục tiêu",
			Chapters: []domain.OutlineEntry{{Title: "Chương một", CoreEvent: "mở màn", Hook: "tiếp tục"}},
		}},
	}})

	b, err := s.Outline.CheckArcBoundary(1) // Chương 1 = chương cuối của cung/tập
	if err != nil {
		t.Fatalf("CheckArcBoundary: %v", err)
	}
	if b == nil {
		t.Fatal("expected boundary, got nil")
	}
	if !b.IsArcEnd || !b.IsVolumeEnd {
		t.Fatalf("expected arc+volume end, got arc=%v vol=%v", b.IsArcEnd, b.IsVolumeEnd)
	}
	if !b.NeedsNewVolume {
		t.Fatal("expected NeedsNewVolume=true")
	}
	if b.NextVolume != 0 || b.NextArc != 0 {
		t.Fatalf("expected no next, got vol=%d arc=%d", b.NextVolume, b.NextArc)
	}
}

func TestCheckArcBoundaryLastVolumeRequiresDecision(t *testing.T) {
	// Chương cuối của tập duy nhất → kích hoạt NeedsNewVolume, để Router cho architect chọn một trong hai:
	// append_volume viết tiếp / complete_book kết thúc.
	s := setupLayered(t, []domain.VolumeOutline{{
		Index: 1, Title: "Tập duy nhất", Theme: "chủ đề",
		Arcs: []domain.ArcOutline{{
			Index: 1, Title: "Cung duy nhất", Goal: "thu tuyến",
			Chapters: []domain.OutlineEntry{{Title: "Chương kết", CoreEvent: "kết cục", Hook: "không"}},
		}},
	}})

	b, err := s.Outline.CheckArcBoundary(1)
	if err != nil {
		t.Fatalf("CheckArcBoundary: %v", err)
	}
	if !b.NeedsNewVolume {
		t.Fatal("expected NeedsNewVolume=true at last expanded chapter")
	}
	if b.HasNextArc() {
		t.Fatal("expected no next arc")
	}
}

func TestCheckArcBoundaryNextArcInSameVolume(t *testing.T) {
	// 2 cung: hết cung 1 phải trỏ sang cung 2, không kích hoạt NeedsNewVolume
	s := setupLayered(t, []domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Theme: "Khởi đầu",
		Arcs: []domain.ArcOutline{
			{Index: 1, Title: "Cung đầu", Goal: "Mục tiêu", Chapters: []domain.OutlineEntry{{Title: "Chương một", CoreEvent: "sự kiện", Hook: "móc"}}},
			{Index: 2, Title: "Cung hai", Goal: "Mục tiêu 2", EstimatedChapters: 10},
		},
	}})

	b, err := s.Outline.CheckArcBoundary(1)
	if err != nil {
		t.Fatalf("CheckArcBoundary: %v", err)
	}
	if !b.IsArcEnd {
		t.Fatal("expected arc end")
	}
	if b.IsVolumeEnd {
		t.Fatal("expected not volume end (second arc exists)")
	}
	if b.NeedsNewVolume {
		t.Fatal("expected NeedsNewVolume=false")
	}
	if b.NextVolume != 1 || b.NextArc != 2 {
		t.Fatalf("expected next vol=1 arc=2, got vol=%d arc=%d", b.NextVolume, b.NextArc)
	}
	if !b.NeedsExpansion {
		t.Fatal("expected NeedsExpansion=true for skeleton arc")
	}
}

func TestCheckArcBoundaryReportsExactArcSpan(t *testing.T) {
	s := setupLayered(t, []domain.VolumeOutline{{
		Index: 1,
		Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "một"}, {Title: "hai"}}},
			{Index: 2, Chapters: []domain.OutlineEntry{{Title: "ba"}, {Title: "bốn"}, {Title: "năm"}}},
		},
	}})

	b, err := s.Outline.CheckArcBoundary(5)
	if err != nil {
		t.Fatalf("CheckArcBoundary: %v", err)
	}
	if b == nil || !b.IsArcEnd || b.StartChapter != 3 || b.EndChapter != 5 {
		t.Fatalf("unexpected arc span: %+v", b)
	}
}

func TestExpandArcCalibratesUnwrittenPlan(t *testing.T) {
	s := setupLayered(t, []domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Theme: "Khởi đầu",
		Arcs: []domain.ArcOutline{
			{Index: 1, Title: "Cung cũ", Goal: "gây ra đoạn tuyệt ngoài kế hoạch", Chapters: []domain.OutlineEntry{{Title: "đoạn tuyệt", CoreEvent: "đồng đội rời nhóm", Hook: "không rõ đi đâu"}}},
			{Index: 2, Title: "Khung xương gốc", Goal: "đồng hành theo kế hoạch cũ", EstimatedChapters: 8},
		},
	}})

	expansion := domain.ArcExpansion{
		Title: "Chia đường truy tìm",
		Goal:  "thừa nhận đoạn tuyệt đã xảy ra, để hai tuyến hành động cùng áp sát một sự thật",
		Chapters: []domain.OutlineEntry{
			{Title: "Hai tấm bản đồ", CoreEvent: "hai đội xuất phát từ hai đầu mối", Hook: "đầu mối chỉ về cùng một nơi"},
			{Title: "Tiếng vọng cách tường", CoreEvent: "hai bên ảnh hưởng lựa chọn của nhau từ xa", Hook: "cái giá tái ngộ lộ ra"},
		},
	}
	p, err := s.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	p.CompletedChapters = []int{1}
	if err := s.Progress.Save(p); err != nil {
		t.Fatal(err)
	}
	position, err := s.ExpandNextArc(expansion)
	if err != nil {
		t.Fatalf("ExpandNextArc: %v", err)
	}
	if position.Volume != 1 || position.Arc != 2 {
		t.Fatalf("unexpected position: %+v", position)
	}

	volumes, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		t.Fatalf("LoadLayeredOutline: %v", err)
	}
	got := volumes[0].Arcs[1]
	if got.Title != expansion.Title || got.Goal != expansion.Goal {
		t.Fatalf("expected calibrated title/goal, got title=%q goal=%q", got.Title, got.Goal)
	}
	if got.EstimatedChapters != 0 || len(got.Chapters) != 2 {
		t.Fatalf("expected expanded arc, got estimated=%d chapters=%d", got.EstimatedChapters, len(got.Chapters))
	}
	flat, err := s.Outline.LoadOutline()
	if err != nil {
		t.Fatalf("LoadOutline: %v", err)
	}
	if len(flat) != 3 || flat[1].Chapter != 2 || flat[2].Chapter != 3 {
		t.Fatalf("expected continuous flattened outline, got %+v", flat)
	}
	progress, err := s.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if progress.TotalChapters != 3 {
		t.Fatalf("expected total chapters 3, got %d", progress.TotalChapters)
	}

	if _, err := s.ExpandNextArc(expansion); err != nil {
		t.Fatalf("same expansion must be idempotent: %v", err)
	}
	// Mô phỏng lần trước mới ghi xong layered JSON, flat outline dẫn xuất và Progress chưa bổ sung.
	if err := os.Remove(filepath.Join(s.Dir(), "outline.json")); err != nil {
		t.Fatalf("remove flat outline: %v", err)
	}
	if err := s.Progress.SetTotalChapters(1); err != nil {
		t.Fatalf("set stale total: %v", err)
	}
	if _, err := s.ExpandNextArc(expansion); err != nil {
		t.Fatalf("idempotent retry should repair derived state: %v", err)
	}
	flat, err = s.Outline.LoadOutline()
	if err != nil || len(flat) != 3 {
		t.Fatalf("flat outline was not repaired: len=%d err=%v", len(flat), err)
	}
	progress, err = s.Progress.Load()
	if err != nil || progress.TotalChapters != 3 {
		t.Fatalf("progress total was not repaired: progress=%+v err=%v", progress, err)
	}
	changed := expansion
	changed.Goal = "sửa cung đã mở rộng sau đó"
	if _, err := s.ExpandNextArc(changed); err == nil {
		t.Fatal("expected a different expansion to reject overwriting the expanded arc")
	}
}

func TestAppendVolumeValidation(t *testing.T) {
	s := setupLayered(t, []domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Theme: "Khởi đầu",
		Arcs: []domain.ArcOutline{{
			Index: 1, Title: "Cung đầu", Goal: "Mục tiêu",
			Chapters: []domain.OutlineEntry{{Title: "Chương", CoreEvent: "sự kiện", Hook: "móc"}},
		}},
	}})

	validVol := domain.VolumeOutline{
		Index: 2, Title: "Tập hai", Theme: "Nâng cấp",
		Arcs: []domain.ArcOutline{{
			Index: 1, Title: "Cung một", Goal: "Mục tiêu",
			Chapters: []domain.OutlineEntry{{Title: "Chương mới", CoreEvent: "tiến triển", Hook: "móc"}},
		}},
	}

	// Thêm bình thường phải thành công
	if _, err := s.AppendVolume(validVol); err != nil {
		t.Fatalf("AppendVolume valid: %v", err)
	}

	// Số thứ tự tập/cung do hệ thống sinh, không tin Index caller đưa vào.
	saved, err := s.AppendVolume(domain.VolumeOutline{
		Index: 99, Title: "Tập ba", Theme: "x",
		Arcs: []domain.ArcOutline{{Index: 99, Title: "Cung", Goal: "g", Chapters: []domain.OutlineEntry{{Title: "ch", CoreEvent: "e", Hook: "h"}}}},
	})
	if err != nil {
		t.Fatalf("AppendVolume numbered: %v", err)
	}
	if saved.Index != 3 || saved.Arcs[0].Index != 1 {
		t.Fatalf("unexpected system numbering: %+v", saved)
	}

	// Không có cung → thất bại
	if _, err := s.AppendVolume(domain.VolumeOutline{Title: "Rỗng", Theme: "x"}); err == nil {
		t.Fatal("expected error for volume with no arcs")
	}

	// Cung đầu không có chương → thất bại
	if _, err := s.AppendVolume(domain.VolumeOutline{
		Title: "Khung xương", Theme: "x",
		Arcs: []domain.ArcOutline{{Title: "Cung", Goal: "g", EstimatedChapters: 10}},
	}); err == nil {
		t.Fatal("expected error for first arc without chapters")
	}
}

// Lưu ý: ngữ nghĩa từ chối append dựa trên tập Final đã đưa xuống lớp save_foundation (từ chối khi Phase=Complete),
// xem save_foundation_test.go::TestSaveFoundationAppendVolumeRejectsAfterComplete.
// Lớp store chỉ giữ kiểm tra cấu trúc nội dung, số thứ tự máy móc do chính nó sinh.

func TestSaveAndLoadCompass(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// direction rỗng phải thất bại
	if err := s.Outline.SaveCompass(domain.StoryCompass{EstimatedScale: "3 tập"}); err == nil {
		t.Fatal("expected error for empty ending_direction")
	}

	// Lưu bình thường
	compass := domain.StoryCompass{
		EndingDirection: "nhân vật chính đối mặt lựa chọn cuối cùng",
		OpenThreads:     []string{"manh mối A", "quan hệ B"},
		EstimatedScale:  "dự kiến 4-6 tập",
		LastUpdated:     12,
	}
	if err := s.Outline.SaveCompass(compass); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}

	loaded, err := s.Outline.LoadCompass()
	if err != nil {
		t.Fatalf("LoadCompass: %v", err)
	}
	if loaded == nil {
		t.Fatal("expected compass, got nil")
	}
	if loaded.EndingDirection != "nhân vật chính đối mặt lựa chọn cuối cùng" {
		t.Fatalf("expected direction %q, got %q", "nhân vật chính đối mặt lựa chọn cuối cùng", loaded.EndingDirection)
	}
	if len(loaded.OpenThreads) != 2 {
		t.Fatalf("expected 2 threads, got %d", len(loaded.OpenThreads))
	}
}

// TestOutlineFeedbackPool vòng kín bể phản hồi: commit ghi đĩa → đọc được qua khởi động lại → thao tác cấu trúc tiêu thụ rồi xoá.
func TestOutlineFeedbackPool(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := s.Outline.AppendOutlineFeedback(ChapterFeedback{Chapter: 3, Deviation: "tuyến phụ phình to", Suggestion: "cung sau thu tuyến"}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := s.Outline.AppendOutlineFeedback(ChapterFeedback{Chapter: 3, Deviation: "tuyến phụ phình to", Suggestion: "cung sau thu tuyến"}); err != nil {
		t.Fatalf("append duplicate: %v", err)
	}
	if err := s.Outline.AppendOutlineFeedback(ChapterFeedback{Chapter: 4, Suggestion: "phản diện ra sân sớm"}); err != nil {
		t.Fatalf("append2: %v", err)
	}

	// Đọc được qua khởi động lại (instance Store mới) — không phải trạng thái bộ nhớ
	s2 := NewStore(dir)
	fbs, err := s2.Outline.LoadPendingOutlineFeedback()
	if err != nil {
		t.Fatalf("load feedback: %v", err)
	}
	if len(fbs) != 2 || fbs[0].Chapter != 3 || fbs[1].Suggestion != "phản diện ra sân sớm" {
		t.Fatalf("đọc qua khởi động lại thất bại: %+v", fbs)
	}
	for _, fb := range fbs {
		if fb.At == "" {
			t.Fatal("At phải được tự điền")
		}
	}

	if err := s2.Outline.ClearOutlineFeedback(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if left, err := s2.Outline.LoadPendingOutlineFeedback(); err != nil || len(left) != 0 {
		t.Fatalf("sau tiêu thụ phải rỗng: %+v", left)
	}
	// Xoá bất biến
	if err := s2.Outline.ClearOutlineFeedback(); err != nil {
		t.Fatalf("clear idempotent: %v", err)
	}
}

func TestOutlineFeedbackCorruptionIsNotSilentlyConsumed(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	path := filepath.Join(dir, outlineFeedbackFile)
	if err := os.WriteFile(path, []byte("{\n"), 0o644); err != nil {
		t.Fatalf("write corrupt feedback: %v", err)
	}
	if _, err := s.Outline.LoadPendingOutlineFeedback(); err == nil {
		t.Fatal("corrupt feedback must return a read error")
	}
	if err := s.Outline.ClearOutlineFeedback(); err == nil {
		t.Fatal("corrupt feedback must not be cleared as if it had been consumed")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("corrupt feedback should remain for diagnosis: %v", err)
	}
}

func TestAppendVolumeFillsEmptyShell(t *testing.T) {
	// Dàn ý ban đầu tạo sẵn các vỏ tập rỗng (chỉ tiêu đề) làm lộ trình.
	// append_volume trùng Index với một vỏ rỗng phải điền vào chỗ đó, không báo lỗi.
	s := setupLayered(t, []domain.VolumeOutline{
		{
			Index: 1, Title: "Tập một", Theme: "Khởi đầu",
			Arcs: []domain.ArcOutline{{
				Index: 1, Title: "Cung đầu", Goal: "Mục tiêu",
				Chapters: []domain.OutlineEntry{{Title: "Chương", CoreEvent: "Sự kiện", Hook: "Móc"}},
			}},
		},
		{Index: 2, Title: "Quán Cà Phê", Theme: ""},     // vỏ tập rỗng
		{Index: 3, Title: "Sương Mù London", Theme: ""}, // vỏ tập rỗng
	})

	// Điền vào vỏ tập rỗng Index=2 (dù Index không lớn hơn max hiện có là 3) phải thành công.
	if _, err := s.AppendVolume(domain.VolumeOutline{
		Index: 2, Title: "Quán Cà Phê Thành Vienna", Theme: "Vào đời",
		Arcs: []domain.ArcOutline{{
			Index: 1, Title: "Cung một", Goal: "Mục tiêu",
			Chapters: []domain.OutlineEntry{{Title: "Chương mới", CoreEvent: "Tiến triển", Hook: "Móc"}},
		}},
	}); err != nil {
		t.Fatalf("AppendVolume điền vỏ tập rỗng: %v", err)
	}

	volumes, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		t.Fatalf("LoadLayeredOutline: %v", err)
	}
	if len(volumes) != 3 {
		t.Fatalf("mong đợi vẫn 3 tập (điền tại chỗ, không thêm mới), có %d", len(volumes))
	}
	if !volumes[1].IsExpanded() || volumes[1].Theme != "Vào đời" {
		t.Fatalf("tập 2 chưa được điền đúng: expanded=%v theme=%q", volumes[1].IsExpanded(), volumes[1].Theme)
	}
	if volumes[2].IsExpanded() {
		t.Fatal("tập 3 (vỏ rỗng khác) không được đụng tới")
	}
}
