package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

func TestSaveFoundationStopsOnCorruptProgress(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta", "progress.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"type": "premise", "content": "# Kiểm thử"})
	if _, err := NewSaveFoundationTool(st).Execute(context.Background(), args); err == nil {
		t.Fatal("progress hỏng thì phải thất bại trước khi ghi premise")
	}
	if _, err := os.Stat(filepath.Join(dir, "premise.md")); !os.IsNotExist(err) {
		t.Fatalf("lời gọi thất bại không được ghi premise, stat err=%v", err)
	}
}

func TestSaveFoundationPersistsPlanningTier(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveFoundationTool(store)
	args, err := json.Marshal(map[string]any{
		"type":    "premise",
		"content": "# Ten Sach Kiem Thu\n\n## The loai va tone\nKiem thu",
		"scale":   "long",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	meta, err := store.RunMeta.Load()
	if err != nil {
		t.Fatalf("LoadRunMeta: %v", err)
	}
	if meta == nil {
		t.Fatal("expected run meta to exist")
	}
	if meta.PlanningTier != domain.PlanningTierLong {
		t.Fatalf("expected planning tier %q, got %q", domain.PlanningTierLong, meta.PlanningTier)
	}
}

func TestSaveFoundationPremiseDoesNotOwnBookMetadata(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := store.Progress.Init(0); err != nil {
		t.Fatalf("Init progress: %v", err)
	}
	if err := store.Book.Save(domain.BookMetadata{Title: "Đêm dài thắp đèn", Synopsis: "Phố cũ tắt đèn, thiếu niên truy tìm sự thật mất tích."}); err != nil {
		t.Fatalf("Save book: %v", err)
	}

	tool := NewSaveFoundationTool(store)
	args, err := json.Marshal(map[string]any{
		"type": "premise",
		"content": `# Dem Dai Dang Den

## The loai va tone
Huyen huyen phuong Dong, sinh ton lanh lung.`,
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	book, err := store.Book.Load()
	if err != nil {
		t.Fatalf("Load book: %v", err)
	}
	if book == nil || book.Title != "Đêm dài thắp đèn" {
		t.Fatalf("premise không được sửa thông tin tác phẩm: %+v", book)
	}
}

func TestSaveFoundationCanRevisePremiseAfterOutline(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := st.Progress.Init(0); err != nil {
		t.Fatalf("Init progress: %v", err)
	}
	if err := st.Progress.UpdatePhase(domain.PhaseOutline); err != nil {
		t.Fatalf("UpdatePhase outline: %v", err)
	}

	args, _ := json.Marshal(map[string]any{
		"type":    "premise",
		"content": "# Tên sách mới\n\nTiền đề truyện đã sửa.",
	})
	if _, err := NewSaveFoundationTool(st).Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	p, err := st.Progress.Load()
	if err != nil {
		t.Fatalf("Load progress: %v", err)
	}
	if p.Phase != domain.PhaseOutline {
		t.Fatalf("phase = %s, want outline", p.Phase)
	}
	if cp := st.Checkpoints.LatestByStep(domain.GlobalScope(), "premise"); cp == nil {
		t.Fatal("premise đã sửa phải sinh checkpoint")
	}
}

func TestSaveFoundationRejectsFullOutlineAfterComplete(t *testing.T) {
	tests := []struct {
		name    string
		typeArg string
		content any
	}{
		{
			name: "flat", typeArg: "outline",
			content: []map[string]any{{"chapter": 1, "title": "Sau khi phủ", "core_event": "thay đổi", "hook": "Tiếp tục", "scenes": []string{}}},
		},
		{
			name: "layered", typeArg: "layered_outline",
			content: []map[string]any{{
				"index": 1, "title": "Tập phủ", "theme": "thay đổi",
				"arcs": []map[string]any{{
					"index": 1, "title": "Cung phủ", "goal": "thay đổi",
					"chapters": []map[string]any{{"title": "Sau khi phủ", "core_event": "thay đổi", "hook": "Tiếp tục", "scenes": []string{}}},
				}},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := store.NewStore(t.TempDir())
			if err := s.Init(); err != nil {
				t.Fatal(err)
			}
			if err := s.Progress.Init(1); err != nil {
				t.Fatal(err)
			}
			if err := s.Outline.SaveOutline([]domain.OutlineEntry{{Chapter: 1, Title: "Tiêu đề gốc"}}); err != nil {
				t.Fatal(err)
			}
			if err := s.Progress.MarkComplete(); err != nil {
				t.Fatal(err)
			}

			args, _ := json.Marshal(map[string]any{"type": tt.typeArg, "content": tt.content})
			if _, err := NewSaveFoundationTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "đã hoàn thành") {
				t.Fatalf("sau khi hoàn kết, phủ toàn lượng phải bị từ chối, err=%v", err)
			}
			outline, err := s.Outline.LoadOutline()
			if err != nil {
				t.Fatal(err)
			}
			if len(outline) != 1 || outline[0].Title != "Tiêu đề gốc" {
				t.Fatalf("lời gọi bị từ chối đã sửa outline: %+v", outline)
			}
			if _, err := os.Stat(filepath.Join(s.Dir(), "layered_outline.json")); tt.typeArg == "layered_outline" && !os.IsNotExist(err) {
				t.Fatalf("lời gọi bị từ chối đã ghi layered_outline.json: %v", err)
			}
		})
	}
}

func TestSaveFoundationOutlineClearsLayeredStateWhenDowngrading(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := store.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	tool := NewSaveFoundationTool(store)

	layeredArgs, err := json.Marshal(map[string]any{
		"type":    "layered_outline",
		"content": `[{"index":1,"title":"Tap mot","theme":"Chu de","arcs":[{"index":1,"title":"Cung mot","goal":"Muc tieu","chapters":[{"chapter":1,"title":"Chuong mot","core_event":"Mo dau","hook":"Tiep tuc"}]}]}]`,
		"scale":   "long",
	})
	if err != nil {
		t.Fatalf("Marshal layered args: %v", err)
	}
	rawResult, err := tool.Execute(context.Background(), layeredArgs)
	if err != nil {
		t.Fatalf("Execute layered outline: %v", err)
	}
	var layeredResult map[string]any
	if err := json.Unmarshal(rawResult, &layeredResult); err != nil {
		t.Fatalf("Unmarshal layered result: %v", err)
	}
	if layeredResult["dynamic_planning"] != true || layeredResult["outlined_chapters"] != float64(1) {
		t.Fatalf("layered result phải báo số chương đã chi tiết hóa: %#v", layeredResult)
	}
	if _, exists := layeredResult["chapters"]; exists {
		t.Fatalf("layered result không được lộ ước lượng dung lượng nội bộ thành chapters: %#v", layeredResult)
	}

	outlineArgs, err := json.Marshal(map[string]any{
		"type":    "outline",
		"content": `[{"chapter":1,"title":"Chuong mot","core_event":"Chuyen sang trung truyen","hook":"Tiep tuc"}]`,
		"scale":   "mid",
	})
	if err != nil {
		t.Fatalf("Marshal outline args: %v", err)
	}
	if _, err := tool.Execute(context.Background(), outlineArgs); err != nil {
		t.Fatalf("Execute outline: %v", err)
	}

	progress, err := store.Progress.Load()
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if progress == nil {
		t.Fatal("expected progress to exist")
	}
	if progress.Layered {
		t.Fatal("expected layered mode to be disabled")
	}
	if progress.CurrentVolume != 0 || progress.CurrentArc != 0 {
		t.Fatalf("expected volume/arc reset, got volume=%d arc=%d", progress.CurrentVolume, progress.CurrentArc)
	}

	volumes, err := store.Outline.LoadLayeredOutline()
	if err != nil {
		t.Fatalf("LoadLayeredOutline: %v", err)
	}
	if len(volumes) != 0 {
		t.Fatalf("expected layered outline cleared, got %d volumes", len(volumes))
	}

	meta, err := store.RunMeta.Load()
	if err != nil {
		t.Fatalf("LoadRunMeta: %v", err)
	}
	if meta == nil {
		t.Fatal("expected run meta to exist")
	}
	if meta.PlanningTier != domain.PlanningTierMid {
		t.Fatalf("expected planning tier %q, got %q", domain.PlanningTierMid, meta.PlanningTier)
	}
}

func TestSaveFoundationAppendVolume(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	tool := NewSaveFoundationTool(s)

	// Tao layered_outline ban dau (tap 1) truoc
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Khoi dau",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung dau", "goal": "Muc tieu",
				"chapters": []map[string]any{{"title": "Chuong mot", "core_event": "Mo dau", "hook": "Tiep tuc"}},
			}},
		}},
		"scale": "long",
	})
	if _, err := tool.Execute(context.Background(), layeredArgs); err != nil {
		t.Fatalf("Execute layered: %v", err)
	}

	// append_volume: them tap 2
	appendArgs, _ := json.Marshal(map[string]any{
		"type":   "append_volume",
		"reason": "tuyến chính còn nhiều tuyến dài chưa khép, cần viết tiếp tập hai",
		"content": map[string]any{
			"index": 2, "title": "Tap hai", "theme": "Nang cap",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung mot", "goal": "Muc tieu",
				"chapters": []map[string]any{{"title": "Chuong moi", "core_event": "Day tien", "hook": "Moc cau"}},
			}},
		},
	})
	res, err := tool.Execute(context.Background(), appendArgs)
	if err != nil {
		t.Fatalf("Execute append_volume: %v", err)
	}
	var result map[string]any
	json.Unmarshal(res, &result)
	if result["volume"] != float64(2) {
		t.Fatalf("expected volume=2, got %v", result["volume"])
	}

	// Xac minh dai cuong co 2 tap
	volumes, _ := s.Outline.LoadLayeredOutline()
	if len(volumes) != 2 {
		t.Fatalf("expected 2 volumes, got %d", len(volumes))
	}
	if volumes[1].Title != "Tap hai" {
		t.Fatalf("expected title 'Tap hai', got %q", volumes[1].Title)
	}

	// Lý do phán định cuối tập phải vào kiểm toán phán quyết
	recs, _ := s.Decisions.Recent(1)
	if len(recs) != 1 || recs[0].Kind != "volume_end" || recs[0].Decider != "architect" {
		t.Fatalf("append_volume phải ghi một kiểm toán phán quyết volume_end, got %+v", recs)
	}
	if recs[0].Reason == "" || !strings.Contains(string(recs[0].Decision), `"append_volume"`) {
		t.Fatalf("bản kiểm toán phải có reason và action, got %+v", recs[0])
	}
}

func TestExpandNextArcCalibratesTarget(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(5); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Outline.SaveLayeredOutline([]domain.VolumeOutline{{
		Index: 1, Title: "Tập một", Theme: "lựa chọn",
		Arcs: []domain.ArcOutline{
			{Index: 1, Title: "Cung đã hoàn thành", Goal: "lập đồng minh", Chapters: []domain.OutlineEntry{{Title: "chia rẽ", CoreEvent: "đồng minh bất ngờ đổ vỡ"}}},
			{Index: 2, Title: "Tiêu đề cũ", Goal: "giữ đồng minh", EstimatedChapters: 4},
		},
	}}); err != nil {
		t.Fatalf("SaveLayeredOutline: %v", err)
	}
	// Trước v0.7.9 append_volume cho mô hình bỏ sót index cơ học; công cụ mới xử lý theo vị trí cấu trúc.
	legacy, err := os.ReadFile(filepath.Join(dir, "layered_outline.json"))
	if err != nil {
		t.Fatal(err)
	}
	legacy = []byte(strings.ReplaceAll(string(legacy), `"index": 2`, `"index": 0`))
	if err := os.WriteFile(filepath.Join(dir, "layered_outline.json"), legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := s.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	p.CompletedChapters = []int{1}
	if err := s.Progress.Save(p); err != nil {
		t.Fatal(err)
	}

	tool := NewExpandNextArcTool(s)
	args, _ := json.Marshal(map[string]any{
		"title": "Sau khi tan minh ước",
		"goal":  "để hai bên sau chia rẽ thúc đẩy cùng tuyến chính bằng lựa chọn khác nhau",
		"chapters": []map[string]any{{
			"title": "Mỗi người một ngả", "core_event": "hai bên truy tìm sự thật riêng", "hook": "hai manh mối bất ngờ trùng khớp", "scenes": []string{"chia đường", "truy tìm"},
		}},
	})
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute expand_next_arc: %v", err)
	}
	var facts map[string]any
	if err := json.Unmarshal(result, &facts); err != nil {
		t.Fatalf("Unmarshal result: %v", err)
	}
	if facts["title"] != "Sau khi tan minh ước" || facts["goal"] != "để hai bên sau chia rẽ thúc đẩy cùng tuyến chính bằng lựa chọn khác nhau" {
		t.Fatalf("expected calibrated facts, got %+v", facts)
	}
	volumes, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		t.Fatalf("LoadLayeredOutline: %v", err)
	}
	if got := volumes[0].Arcs[1]; got.Title != "Sau khi tan minh ước" || got.Goal != "để hai bên sau chia rẽ thúc đẩy cùng tuyến chính bằng lựa chọn khác nhau" || len(got.Chapters) != 1 {
		t.Fatalf("unexpected expanded arc: %+v", got)
	}
}

func TestSaveFoundationAppendVolumeAssignsIndexes(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	tool := NewSaveFoundationTool(s)

	// Tap ban dau
	layeredArgs, _ := json.Marshal(map[string]any{
		"type": "layered_outline",
		"content": []map[string]any{{
			"index": 1, "title": "Tap mot", "theme": "Khoi dau",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung dau", "goal": "Muc tieu",
				"chapters": []map[string]any{{"title": "Chuong mot", "core_event": "Mo dau", "hook": "Tiep tuc"}},
			}},
		}},
		"scale": "long",
	})
	tool.Execute(context.Background(), layeredArgs)

	// Số thứ tự cơ học do mô hình đưa bị bỏ qua, store sinh theo thứ tự truyện.
	appendArgs, _ := json.Marshal(map[string]any{
		"type":   "append_volume",
		"reason": "lý do kiểm thử",
		"content": map[string]any{
			"index": 99, "title": "Tập hai", "theme": "x",
			"arcs": []map[string]any{{
				"index": 99, "title": "Cung một", "goal": "Mục tiêu",
				"chapters": []map[string]any{{"title": "Chuong", "core_event": "Su kien", "hook": "Moc cau"}},
			}},
		},
	})
	result, err := tool.Execute(context.Background(), appendArgs)
	if err != nil {
		t.Fatalf("Execute append_volume: %v", err)
	}
	var facts map[string]any
	if err := json.Unmarshal(result, &facts); err != nil {
		t.Fatal(err)
	}
	if facts["volume"] != float64(2) {
		t.Fatalf("expected assigned volume 2, got %+v", facts)
	}
	volumes, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		t.Fatal(err)
	}
	if volumes[1].Index != 2 || volumes[1].Arcs[0].Index != 1 {
		t.Fatalf("unexpected indexes: %+v", volumes[1])
	}
}

// TestSaveFoundationAppendVolumeRejectsAfterComplete xac minh khong cho phep append_volume sau khi Phase=Complete.
// Thay the ngu nghia cu "Final tap tu choi them" (truong Final da xoa).
func TestSaveFoundationAppendVolumeRejectsAfterComplete(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Progress.MarkComplete(); err != nil {
		t.Fatalf("MarkComplete: %v", err)
	}

	tool := NewSaveFoundationTool(s)
	appendArgs, _ := json.Marshal(map[string]any{
		"type":   "append_volume",
		"reason": "lý do kiểm thử",
		"content": map[string]any{
			"index": 1, "title": "Thu tiep tuc viet", "theme": "x",
			"arcs": []map[string]any{{
				"index": 1, "title": "Cung", "goal": "g",
				"chapters": []map[string]any{{"title": "Chuong", "core_event": "e", "hook": "h"}},
			}},
		},
	})
	if _, err := tool.Execute(context.Background(), appendArgs); err == nil {
		t.Fatal("expected error when appending after Phase=Complete")
	}
}

func TestSaveFoundationUpdateCompass(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "update_compass",
		"content": map[string]any{
			"ending_direction": "Nhan vat chinh doi mat voi quyet dinh cuoi cung",
			"open_threads":     []string{"Manh moi A", "Moi quan he B"},
			"estimated_scale":  "Du kien 4-6 tap",
		},
	})
	_, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute update_compass: %v", err)
	}

	compass, err := s.Outline.LoadCompass()
	if err != nil {
		t.Fatalf("LoadCompass: %v", err)
	}
	if compass == nil || compass.EndingDirection != "Nhan vat chinh doi mat voi quyet dinh cuoi cung" {
		t.Fatalf("unexpected compass: %+v", compass)
	}
	if len(compass.OpenThreads) != 2 {
		t.Fatalf("expected 2 open threads, got %d", len(compass.OpenThreads))
	}
}

func TestSaveFoundationUpdateCompassOverridesLastUpdated(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Save(&domain.Progress{
		Phase:             domain.PhaseWriting,
		CompletedChapters: []int{1, 2, 3, 5, 4}, // thu tu ngau nhien, xac minh lay max chu khong phai len
	}); err != nil {
		t.Fatalf("Save progress: %v", err)
	}

	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "update_compass",
		"content": map[string]any{
			"ending_direction": "Nhan vat chinh doi mat voi quyet dinh cuoi cung",
			"open_threads":     []string{"Manh moi A"},
			"last_updated":     0, // LLM thuong quen dien hoac de 0
		},
	})
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute update_compass: %v", err)
	}

	compass, err := s.Outline.LoadCompass()
	if err != nil {
		t.Fatalf("LoadCompass: %v", err)
	}
	if compass.LastUpdated != 5 {
		t.Fatalf("expected LastUpdated=5 (max of CompletedChapters), got %d", compass.LastUpdated)
	}
}

func TestSaveFoundationUpdateCompassRequiresDirection(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type":    "update_compass",
		"content": map[string]any{"estimated_scale": "3 tap"},
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("expected error when ending_direction is empty")
	}
}

func TestSaveFoundationAcceptsDirectJSONArrayContent(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveFoundationTool(store)
	args, err := json.Marshal(map[string]any{
		"type": "outline",
		"content": []map[string]any{
			{
				"chapter":    1,
				"title":      "Chuong mot",
				"core_event": "Nhan vat chinh xuat hien",
				"hook":       "Tiep tuc",
				"scenes":     []string{"Canh mot", "Canh hai"},
			},
		},
		"scale": "short",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	outline, err := store.Outline.LoadOutline()
	if err != nil {
		t.Fatalf("LoadOutline: %v", err)
	}
	if len(outline) != 1 || outline[0].Title != "Chuong mot" {
		t.Fatalf("unexpected outline: %+v", outline)
	}
}

// completeBookSetup dựng Store tối thiểu đang ở giai đoạn writing, tổng 2 chương, cho loạt test
// complete_book. Kiểm tra tầng công cụ (đều liệt kê được, vào code chứ không vào prompt): progress đã khởi tạo,
// PendingRewrites rỗng, viết xong ít nhất một chương, dàn ý không còn chương chưa viết.
func completeBookSetup(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(2); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhaseWriting)
	return s
}

func TestSaveFoundationCompleteBookPushesPhaseComplete(t *testing.T) {
	s := completeBookSetup(t)
	for ch := 1; ch <= 2; ch++ {
		if err := s.Progress.MarkChapterComplete(ch, 3000, "", ""); err != nil {
			t.Fatalf("MarkChapterComplete(%d): %v", ch, err)
		}
	}
	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "complete_book", "content": map[string]any{},
		"reason": "hai chương dàn ý đã viết hết, mệnh đề kết cục đã trả lời",
	})
	res, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute complete_book: %v", err)
	}
	var result map[string]any
	_ = json.Unmarshal(res, &result)
	if result["book_complete"] != true {
		t.Fatalf("expected book_complete=true, got %+v", result)
	}
	if result["phase"] != string(domain.PhaseComplete) {
		t.Fatalf("expected phase=complete, got %v", result["phase"])
	}
	progress, _ := s.Progress.Load()
	if progress.Phase != domain.PhaseComplete {
		t.Fatalf("expected progress.Phase=complete, got %s", progress.Phase)
	}

	// Lý do phán định hoàn kết phải vào kiểm toán phán quyết (ảnh chụp sự kiện lấy tại thời điểm phán định)
	recs, _ := s.Decisions.Recent(1)
	if len(recs) != 1 || recs[0].Kind != "volume_end" || recs[0].Decider != "architect" {
		t.Fatalf("complete_book phải ghi một kiểm toán phán quyết volume_end, got %+v", recs)
	}
	if recs[0].Reason == "" || !strings.Contains(string(recs[0].Decision), `"complete_book"`) {
		t.Fatalf("bản kiểm toán phải có reason và action, got %+v", recs[0])
	}
	if !strings.Contains(string(recs[0].Facts), `"completed_chapters":2`) {
		t.Fatalf("facts kiểm toán phải có tiến độ lúc phán định, got %s", recs[0].Facts)
	}
}

// TestSaveFoundationCompleteBookRejectsZeroChapters tái hiện sự cố thật: quy hoạch vừa ghi đĩa,
// phase tự chuyển writing, mô hình yếu tiện tay gọi nhầm complete_book; chưa viết chương nào phải từ chối,
// nếu không cả sách bị bỏ qua (0/68 chương bị đánh dấu hoàn kết).
func TestSaveFoundationCompleteBookRejectsZeroChapters(t *testing.T) {
	s := completeBookSetup(t)
	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "complete_book", "content": map[string]any{},
		"reason": "lý do kiểm thử",
	})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("complete_book khi chưa viết chương nào phải bị từ chối")
	}
	progress, _ := s.Progress.Load()
	if progress.Phase != domain.PhaseWriting {
		t.Fatalf("phase phải giữ writing, got %s", progress.Phase)
	}
}

// TestSaveFoundationCompleteBookRejectsOpenThreads canh phòng tuyến tầng công cụ "tuyến dài chưa khép thì không hoàn kết":
// hợp đồng OpenThreads là "cần khép mới kết cục", nhưng thực đo architect miễn trừ tuyến chưa khép trong lời bàn thành
// "tác giả cố ý bỏ ngỏ" rồi hoàn kết luôn (cảnh viết tiếp sách nhập đã hoàn kết, yêu cầu viết tiếp bị khóa chết). Miễn trừ phải
// ghi đĩa tường minh: update_compass xóa sạch open_threads rồi mới hoàn kết.
func TestSaveFoundationCompleteBookRejectsOpenThreads(t *testing.T) {
	s := completeBookSetup(t)
	for ch := 1; ch <= 2; ch++ {
		if err := s.Progress.MarkChapterComplete(ch, 3000, "", ""); err != nil {
			t.Fatalf("MarkChapterComplete(%d): %v", ch, err)
		}
	}
	if err := s.Outline.SaveCompass(domain.StoryCompass{
		EndingDirection: "kết cục tiềm năng", OpenThreads: []string{"hướng đi của đại hạn tám mươi năm", "khả năng tái ngộ sau tinh biến"},
	}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "complete_book", "content": map[string]any{}, "reason": "tuyến chính đã khép",
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "open_threads") {
		t.Fatalf("open_threads không rỗng phải từ chối hoàn kết và chỉ sang update_compass, nhận:%v", err)
	}
	if p, _ := s.Progress.Load(); p.Phase != domain.PhaseWriting {
		t.Fatalf("phase phải giữ writing, nhận %s", p.Phase)
	}
	// Ghi đĩa việc khép tường minh (update_compass xóa sạch open_threads) rồi mới cho qua.
	if err := s.Outline.SaveCompass(domain.StoryCompass{EndingDirection: "kết cục đã đạt"}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("xóa sạch tuyến dài rồi phải cho hoàn kết:%v", err)
	}
}

// TestSaveFoundationCompleteBookRejectsUnwrittenChapters: khi dàn ý còn chương chưa viết
// thì không được hoàn kết (đường khép sớm chính quy là tập thu quan final).
func TestSaveFoundationCompleteBookRejectsUnwrittenChapters(t *testing.T) {
	s := completeBookSetup(t)
	if err := s.Progress.MarkChapterComplete(1, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "complete_book", "content": map[string]any{},
		"reason": "lý do kiểm thử",
	})
	_, err := tool.Execute(context.Background(), args)
	if err == nil {
		t.Fatal("complete_book khi dàn ý còn chương chưa viết phải bị từ chối")
	}
	if !strings.Contains(err.Error(), "final") {
		t.Fatalf("lời từ chối phải dẫn sang đường tập thu quan final, got %v", err)
	}
	progress, _ := s.Progress.Load()
	if progress.Phase != domain.PhaseWriting {
		t.Fatalf("phase phải giữ writing, got %s", progress.Phase)
	}
}

func TestSaveFoundationCompleteBookRejectsBeforeWriting(t *testing.T) {
	// Goi nham complete_book trong giai doan lap ke hoach phai bi tu choi, neu khong se bo qua toan bo viec viet.
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(0); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	_ = s.Progress.UpdatePhase(domain.PhasePremise)
	_ = s.Progress.UpdatePhase(domain.PhaseOutline)
	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "complete_book", "content": map[string]any{},
		"reason": "lý do kiểm thử",
	})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("expected error when phase != writing")
	}
	progress, _ := s.Progress.Load()
	if progress.Phase != domain.PhaseOutline {
		t.Fatalf("phase should remain outline, got %s", progress.Phase)
	}
}

// TestSaveFoundationVolumeEndRequiresReason: chọn một trong ba ở cuối tập bắt buộc kèm lý do phán định;
// đây là phán đoán ngữ nghĩa nặng nhất cả sách, lý do phải thành sự kiện kiểm toán chứ không tản trong log phiên.
func TestSaveFoundationVolumeEndRequiresReason(t *testing.T) {
	s := completeBookSetup(t)
	tool := NewSaveFoundationTool(s)
	for _, typ := range []string{"append_volume", "complete_book"} {
		args, _ := json.Marshal(map[string]any{
			"type": typ, "content": map[string]any{},
		})
		_, err := tool.Execute(context.Background(), args)
		if err == nil || !strings.Contains(err.Error(), "reason") {
			t.Fatalf("%s thiếu reason phải bị từ chối và lời báo nhắc reason, got %v", typ, err)
		}
	}
	if recs, _ := s.Decisions.Recent(1); len(recs) != 0 {
		t.Fatalf("lời gọi bị từ chối không được sinh bản kiểm toán, got %+v", recs)
	}
}

func TestSaveFoundationCompleteBookRejectsWithPendingRewrites(t *testing.T) {
	s := completeBookSetup(t)
	if err := s.Progress.MarkChapterComplete(2, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "Nhip do chuong cuoi qua nhanh"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	tool := NewSaveFoundationTool(s)
	args, _ := json.Marshal(map[string]any{
		"type": "complete_book", "content": map[string]any{},
		"reason": "lý do kiểm thử",
	})
	if _, err := tool.Execute(context.Background(), args); err == nil {
		t.Fatal("expected error when PendingRewrites non-empty")
	}
	progress, _ := s.Progress.Load()
	if progress.Phase == domain.PhaseComplete {
		t.Fatalf("phase should not be Complete with PendingRewrites: %s", progress.Phase)
	}
}
