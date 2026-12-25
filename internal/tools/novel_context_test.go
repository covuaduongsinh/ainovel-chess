package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/rules"
	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/stylestat"
)

func newTestContextTool(st *store.Store, refs References, style string) *ContextTool {
	return NewContextTool(st, refs, style, NewStyleStatsIndex(st))
}

func TestBuildProgressStatusHidesLayeredCapacityEstimate(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Save(&domain.Progress{TotalChapters: 66, Layered: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.Outline.SaveLayeredOutline([]domain.VolumeOutline{{
		Index: 1, Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Mot"}, {Title: "Hai"}}},
			{Index: 2, EstimatedChapters: 64},
		},
	}}); err != nil {
		t.Fatal(err)
	}

	result := map[string]any{}
	newTestContextTool(st, References{}, "default").buildProgressStatus(result, &contextReads{})
	status, ok := result["progress_status"].(map[string]any)
	if !ok {
		t.Fatalf("progress_status = %#v", result["progress_status"])
	}
	if status["dynamic_planning"] != true || status["outlined_chapters"] != 2 {
		t.Fatalf("tiến độ quy hoạch động sai: %#v", status)
	}
	if _, exists := status["total_chapters"]; exists {
		t.Fatalf("ước lượng dung lượng phân tầng không được lộ thành total_chapters: %#v", status)
	}
}

func TestContextToolInjectsStyleStats(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	progress := &domain.Progress{TotalChapters: 10}
	body := "# Chương N\nCậu không phải chần chừ, mà là sợ hãi. Cậu im lặng trong một thoáng, ánh đèn như một lưỡi dao.\nĐêm buông xuống.\nCậu đi rồi."
	for ch := 1; ch <= 6; ch++ {
		if err := st.Drafts.SaveFinalChapter(ch, body); err != nil {
			t.Fatalf("SaveFinalChapter: %v", err)
		}
		if _, err := st.ChapterRecords.Accept(ch, domain.ChapterOriginGenerated, body, domain.ChapterFacts{
			Title: fmt.Sprintf("Chuong %d", ch), Summary: "Tóm tắt", KeyEvents: []string{"Sự kiện"},
		}, domain.StyleDelta{}); err != nil {
			t.Fatalf("Accept: %v", err)
		}
		progress.CompletedChapters = append(progress.CompletedChapters, ch)
	}
	if err := st.Progress.Save(progress); err != nil {
		t.Fatalf("Save progress: %v", err)
	}

	tool := newTestContextTool(st, References{}, "default")
	args, _ := json.Marshal(map[string]any{"chapter": 7})
	raw, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload struct {
		Episodic map[string]json.RawMessage `json:"episodic_memory"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	statsRaw, ok := payload.Episodic["style_stats"]
	if !ok {
		t.Fatalf("expected episodic_memory.style_stats, got keys %v", keysOf(payload.Episodic))
	}
	var stats struct {
		Chapters int `json:"chapters"`
		Patterns []struct {
			Name  string `json:"name"`
			Total int    `json:"total"`
		} `json:"patterns"`
	}
	if err := json.Unmarshal(statsRaw, &stats); err != nil {
		t.Fatalf("Unmarshal stats: %v", err)
	}
	if stats.Chapters != 6 || len(stats.Patterns) == 0 {
		t.Errorf("stats content: %+v", stats)
	}
	if usage, ok := payload.Episodic["_usage"]; !ok || len(usage) == 0 {
		t.Error("expected episodic_memory._usage annotation")
	}
}

func TestContextToolStyleStatsTitleSource(t *testing.T) {
	for _, tc := range []struct {
		name            string
		mixedFinals     bool
		unwrittenPrefix bool
		summaryFallback bool
		withPrefix      int
		withoutPrefix   int
	}{
		{name: "committed headings", mixedFinals: true, withPrefix: 3, withoutPrefix: 3},
		{name: "unwritten outline", unwrittenPrefix: true},
		{name: "summary fallback", summaryFallback: true, withPrefix: 1, withoutPrefix: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := store.NewStore(t.TempDir())
			if err := st.Init(); err != nil {
				t.Fatal(err)
			}
			progress := &domain.Progress{TotalChapters: 8}
			var outline []domain.OutlineEntry
			for ch := 1; ch <= 8; ch++ {
				title := "Gió nổi"
				if tc.unwrittenPrefix && ch > 6 {
					title = "Chương 1 Chưa viết"
				}
				outline = append(outline, domain.OutlineEntry{Chapter: ch, Title: title})
				if ch > 6 {
					continue
				}
				body := "\n  # Gió nổi\nMàn đêm buông."
				if tc.mixedFinals && ch%2 == 0 {
					body = "\n  # Chương 1 Gió nổi\nMàn đêm buông."
				}
				summaryTitle := "Gió nổi"
				if tc.summaryFallback && ch == 6 {
					body = " \n\t"
					summaryTitle = "Chương 1 Khởi đầu"
				}
				if err := st.Drafts.SaveFinalChapter(ch, body); err != nil {
					t.Fatal(err)
				}
				if _, err := st.ChapterRecords.Accept(ch, domain.ChapterOriginGenerated, body, domain.ChapterFacts{
					Title: summaryTitle, Summary: "Tóm tắt", KeyEvents: []string{"Sự kiện"},
				}, domain.StyleDelta{}); err != nil {
					t.Fatal(err)
				}
				if err := st.Summaries.SaveSummary(domain.ChapterSummary{Chapter: ch, Title: summaryTitle}); err != nil {
					t.Fatal(err)
				}
				progress.CompletedChapters = append(progress.CompletedChapters, ch)
			}
			if err := st.Outline.SaveOutline(outline); err != nil {
				t.Fatal(err)
			}
			if err := st.Progress.Save(progress); err != nil {
				t.Fatal(err)
			}
			raw, err := newTestContextTool(st, References{}, "default").Execute(context.Background(), json.RawMessage(`{"chapter":7}`))
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				Episodic struct {
					StyleStats *struct {
						TitleFormats *struct {
							WithPrefix    int `json:"with_prefix"`
							WithoutPrefix int `json:"without_prefix"`
						} `json:"title_formats"`
					} `json:"style_stats"`
				} `json:"episodic_memory"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Episodic.StyleStats == nil {
				t.Fatal("expected style_stats")
			}
			formats := payload.Episodic.StyleStats.TitleFormats
			if tc.withPrefix == 0 {
				if formats != nil {
					t.Fatalf("expected no title_formats, got %+v", formats)
				}
			} else if formats == nil || formats.WithPrefix != tc.withPrefix || formats.WithoutPrefix != tc.withoutPrefix {
				t.Fatalf("title_formats = %+v, want with_prefix=%d without_prefix=%d", formats, tc.withPrefix, tc.withoutPrefix)
			}
		})
	}
}

func TestStyleStatsTitleBoundsOversizedInput(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	heading := "# Chương 1" + strings.Repeat("a", 8000)
	body := heading + "\n" + strings.Repeat("。\n", 8000)
	if err := st.Drafts.SaveFinalChapter(1, body); err != nil {
		t.Fatal(err)
	}
	longSummary := strings.Repeat("a", stylestat.TitleScanBytes) + "Khởi đầu"
	if err := st.Summaries.SaveSummary(domain.ChapterSummary{Chapter: 1, Title: longSummary}); err != nil {
		t.Fatal(err)
	}
	tool := newTestContextTool(st, References{}, "default")
	got := tool.styleStatsTitle(1, &contextReads{})
	if len(got) == 0 || len(got) > stylestat.TitleScanBytes {
		t.Fatalf("final title len=%d, bound=%d", len(got), stylestat.TitleScanBytes)
	}
	if !strings.HasPrefix(got, "# Chương 1") {
		t.Fatalf("oversized final title = %q", got)
	}
	if strings.Contains(got, "Khởi đầu") {
		t.Fatal("summary title overrode a non-empty final heading")
	}

	if err := st.Drafts.SaveFinalChapter(2, " \n\t"); err != nil {
		t.Fatal(err)
	}
	if err := st.Summaries.SaveSummary(domain.ChapterSummary{Chapter: 2, Title: longSummary}); err != nil {
		t.Fatal(err)
	}
	got = tool.styleStatsTitle(2, &contextReads{})
	if len(got) == 0 || len(got) > stylestat.TitleScanBytes {
		t.Fatalf("summary title len=%d, bound=%d", len(got), stylestat.TitleScanBytes)
	}
	if strings.Contains(got, "Khởi đầu") {
		t.Fatal("oversized summary title kept the tail past the scan bound")
	}
}

func TestContextToolWarnsWhenOptionalDataIsCorrupt(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta", "simulation_profile.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := newTestContextTool(st, References{}, "default").Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	warnings, _ := got["_warnings"].([]any)
	if len(warnings) == 0 || !strings.Contains(warnings[0].(string), "simulation_profile") {
		t.Fatalf("dữ liệu tùy chọn hỏng phải cảnh báo tường minh: %+v", got["_warnings"])
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestContextToolRejectsCorruptCoreState(t *testing.T) {
	dir := t.TempDir()
	store := store.NewStore(dir)
	if err := store.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "meta", "progress.json"), []byte("{invalid"), 0o644); err != nil {
		t.Fatalf("write progress.json: %v", err)
	}

	tool := newTestContextTool(store, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	_, err = tool.Execute(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "progress") {
		t.Fatalf("sự kiện cốt lõi hỏng phải dừng lắp ngữ cảnh: %v", err)
	}
}

func TestContextToolChapterModeIncludesWorkingAndReferenceFields(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Outline.SavePremise(`## Đề tài và tông điệu
Thiếu niên truong thanh, thiên ve cang thang ap buc.

## Định vị đề tài
The loai thang cap thieu nien

## Xung đột cốt lõi
Nhan vat chinh phai song sot trong cuoc canh tranh cua tong mon.

## Mục tiêu nhân vật chính
Gia nhap noi mon.

## Hướng kết cục
Tro thanh nguoi cam quan that su.

## Vùng cấm sáng tác
Khong tiet lo su that ve su phu som.

## Điểm bán khác biệt
Ke yeu phan bai.

## Móc câu khác biệt
Moi giai doan phai dung gia cao hon de doi lay su truong thanh.

## Cam kết cốt lõi
Lien tuc hien thuc hoa khung hoang va dot pha.

## Động cơ truyện
Thu thach, tranh gianh tai nguyen va nang cap danh tinh cung day chuyen.

## Bước ngoặt giữa truyện
Nhan vat chinh bi buoc chuyen sang mot con duong tu hanh khac.
`); err != nil {
		t.Fatalf("SavePremise: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Nhap mon", CoreEvent: "Nhan vat chinh gia nhap tong mon", Scenes: []string{"배 su", "The nguyen"}},
		{Chapter: 2, Title: "Thu thach", CoreEvent: "Tham gia ky thi ngoai mon", Scenes: []string{"Tap hop", "Xuat phat"}},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Characters.Save([]domain.Character{
		{Name: "Lam Nghien", Role: "Nhan vat chinh", Description: "Thieu nien tu si", Arc: "Truong thanh", Traits: []string{"Diem tinh"}},
	}); err != nil {
		t.Fatalf("SaveCharacters: %v", err)
	}
	if err := s.World.SaveWorldRules([]domain.WorldRule{
		{Category: "magic", Rule: "Linh khi co the luyen hoa", Boundary: "Nguoi thuong khong the truc tiep dieu khien"},
	}); err != nil {
		t.Fatalf("SaveWorldRules: %v", err)
	}
	if err := s.Progress.Init(2); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter:    1,
		Summary:    "Nhan vat chinh gia nhap tong mon, xac lap muc tieu.",
		Characters: []string{"Lam Nghien"},
		KeyEvents:  []string{"배 su"},
	}); err != nil {
		t.Fatalf("SaveSummary: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(1, "Cuoi chuong mot, de lai huyem han thu thach."); err != nil {
		t.Fatalf("SaveFinalChapter: %v", err)
	}
	if err := s.Drafts.SaveChapterPlan(domain.ChapterPlan{
		Chapter: 2,
		Title:   "Thu thach",
		Goal:    "Vuot qua vong dau",
		Contract: domain.ChapterContract{
			RequiredBeats:    []string{"Phai de nhan vat chinh vuot qua vong dau", "Phai cai thu thach noi mon"},
			ForbiddenMoves:   []string{"Khong duoc tiet lo that su than phan su phu som"},
			ContinuityChecks: []string{"Vet thuong cu canh tay trai nhan vat chinh van chua lanh"},
			EvaluationFocus:  []string{"Uu tien kiem tra nhip do thu thach co le te khong"},
		},
	}); err != nil {
		t.Fatalf("SaveChapterPlan: %v", err)
	}
	if err := s.World.SaveStyleRules(domain.WritingStyleRules{
		Volume: 1,
		Arc:    1,
		Prose:  []string{"Ke chuyen giu su kiem che"},
	}); err != nil {
		t.Fatalf("SaveStyleRules: %v", err)
	}
	if err := s.RunMeta.SetPlanningTier(domain.PlanningTierLong); err != nil {
		t.Fatalf("SetPlanningTier: %v", err)
	}

	tool := newTestContextTool(s, References{
		Consistency:      "Kiem tra nhat quan",
		HookTechniques:   "Ky thuat moc cau",
		QualityChecklist: "Danh sach kiem tra chat luong",
	}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	for _, key := range []string{
		"premise",
		"premise_sections",
		"premise_structure",
		"world_rules",
		"memory_policy",
		"working_memory",
		"episodic_memory",
		"reference_pack",
	} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("expected key %q in chapter context", key)
		}
	}
	if _, ok := payload["outline"]; ok {
		t.Fatal("chapter context must not include the whole outline")
	}
	working := payload["working_memory"].(map[string]any)
	for _, key := range []string{"current_chapter_outline", "recent_summaries", "chapter_plan", "chapter_contract", "previous_tail"} {
		if _, ok := working[key]; !ok {
			t.Fatalf("expected working_memory.%s", key)
		}
	}
	episodic := payload["episodic_memory"].(map[string]any)
	if _, ok := episodic["planning_tier"]; !ok {
		t.Fatal("expected episodic_memory.planning_tier")
	}
	referencePack := payload["reference_pack"].(map[string]any)
	for _, key := range []string{"style_rules", "references"} {
		if _, ok := referencePack[key]; !ok {
			t.Fatalf("expected reference_pack.%s", key)
		}
	}
	for _, key := range []string{"planning_tier", "current_chapter_outline", "recent_summaries", "chapter_plan", "chapter_contract", "previous_tail", "style_rules", "references"} {
		if _, ok := payload[key]; ok {
			t.Fatalf("unexpected top-level memory field %q", key)
		}
	}
}

func TestContextToolArchitectModeIncludesPlanningAndFoundation(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(6); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatalf("SetLayered: %v", err)
	}
	if err := s.Progress.UpdateVolumeArc(1, 1); err != nil {
		t.Fatalf("UpdateVolumeArc: %v", err)
	}
	if err := s.Outline.SavePremise(`## Đề tài và tông điệu
Phieu luu quan chung, thiên ve su thi lanh lung.

## Định vị đề tài
Phieu luu quan chung truyen dai

## Xung đột cốt lõi
Moi nguoi phai tim trat tu moi trong trat tu cu lien tuc mat kiem soat.

## Mục tiêu nhân vật chính
Cham den trai tim cua su that.

## Hướng kết cục
Vach tran su that co dai va tai thiet trat tu.

## Vùng cấm sáng tác
Khong ket thuc bang thiet lap roi tren troi roi xuong.

## Điểm bán khác biệt
Quan he quan chung day tien trinh.

## Móc câu khác biệt
Moi tap deu thay doi cau truc quan he doi ngu.

## Cam kết cốt lõi
Lien tuc cung cap su kham pha, hy sinh va lua chon.

## Động cơ truyện
Tien trinh hanh trinh, dieu tra su that va quan he doi ngu cung thuc day.

## Tuyến quan hệ/trưởng thành
Doi ngu tu khong tin tuong nhau den chia re roi tai hop.

## Lộ trình thăng cấp
Tu su kien dia phuong tien den khung hoang cap the gioi.

## Bước ngoặt giữa truyện
Su that khong phai ke thu, ma chinh trat tu co van de.

## Mệnh đề kết cục
Trat tu nen do ai dinh nghia.
`); err != nil {
		t.Fatalf("SavePremise: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Diem khoi dau", CoreEvent: "Hanh trinh bat dau"},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Characters.Save([]domain.Character{
		{Name: "Tram Dieu", Role: "Nhan vat chinh", Description: "Kiem khach lang thang", Arc: "Tim su that", Traits: []string{"Nhay ben"}},
	}); err != nil {
		t.Fatalf("SaveCharacters: %v", err)
	}
	if err := s.World.SaveWorldRules([]domain.WorldRule{
		{Category: "society", Rule: "Thanh bang nhan nhit", Boundary: "Hoang quyen khong truc tiep quan li bien dia"},
	}); err != nil {
		t.Fatalf("SaveWorldRules: %v", err)
	}
	if err := s.Outline.SaveLayeredOutline([]domain.VolumeOutline{
		{
			Index: 1, Title: "Tap mot", Theme: "Buoc len hanh trinh",
			Arcs: []domain.ArcOutline{
				{Index: 1, Title: "Len duong", Goal: "Xay dung doi ngu", Chapters: []domain.OutlineEntry{{Chapter: 1, Title: "Diem khoi dau"}}},
				{Index: 2, Title: "Suong mu", Goal: "Tiep can bi mat", EstimatedChapters: 5},
			},
		},
	}); err != nil {
		t.Fatalf("SaveLayeredOutline: %v", err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{
		Volume: 1, Arc: 1, Title: "Len duong", Summary: "Đội được lập nhưng rạn nứt vì bất đồng về sự thật.", KeyEvents: []string{"Lập đội", "Bất đồng nảy sinh"},
	}); err != nil {
		t.Fatalf("SaveArcSummary: %v", err)
	}
	if err := s.Outline.SaveCompass(domain.StoryCompass{
		EndingDirection: "Vach tran su that co dai",
		EstimatedScale:  "Du kien 3 tap",
	}); err != nil {
		t.Fatalf("SaveCompass: %v", err)
	}
	if err := s.World.SaveStyleRules(domain.WritingStyleRules{
		Volume: 1,
		Arc:    1,
		Prose:  []string{"Giu su lanh lung kiem che"},
	}); err != nil {
		t.Fatalf("SaveStyleRules: %v", err)
	}
	if err := s.RunMeta.SetPlanningTier(domain.PlanningTierLong); err != nil {
		t.Fatalf("SetPlanningTier: %v", err)
	}

	tool := newTestContextTool(s, References{
		OutlineTemplate:   "Mau dan y",
		CharacterTemplate: "Mau nhan vat",
		LongformPlanning:  "Ke hoach truyen dai",
	}, "default")
	args, err := json.Marshal(map[string]any{})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	for _, key := range []string{"memory_policy", "planning_memory", "foundation_memory", "reference_pack"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("expected key %q in architect context", key)
		}
	}
	planning := payload["planning_memory"].(map[string]any)
	for _, key := range []string{"planning_tier", "layered_outline", "skeleton_arcs", "arc_summaries", "compass"} {
		if _, ok := planning[key]; !ok {
			t.Fatalf("expected planning_memory.%s", key)
		}
	}
	foundation := payload["foundation_memory"].(map[string]any)
	for _, key := range []string{"premise", "premise_sections", "premise_structure", "characters", "foundation_status"} {
		if _, ok := foundation[key]; !ok {
			t.Fatalf("expected foundation_memory.%s", key)
		}
	}
	referencePack := payload["reference_pack"].(map[string]any)
	for _, key := range []string{"style_rules", "references"} {
		if _, ok := referencePack[key]; !ok {
			t.Fatalf("expected reference_pack.%s", key)
		}
	}
	for _, key := range []string{"planning_tier", "layered_outline", "skeleton_arcs", "arc_summaries", "compass", "premise", "premise_sections", "premise_structure", "characters", "foundation_status", "style_rules", "references"} {
		if _, ok := payload[key]; ok {
			t.Fatalf("unexpected top-level memory field %q", key)
		}
	}
}

func TestContextToolArchitectModeIncludesFlatOutline(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{{Chapter: 1, Title: "Mo dau"}}); err != nil {
		t.Fatal(err)
	}

	raw, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	planning := payload["planning_memory"].(map[string]any)
	if _, ok := planning["outline"]; !ok {
		t.Fatal("expected planning_memory.outline")
	}
	if _, ok := payload["outline"]; ok {
		t.Fatal("unexpected top-level outline")
	}
}

func TestProjectLayeredOutlineKeepsOnlyFocusedArcDetails(t *testing.T) {
	volumes := []domain.VolumeOutline{{
		Index: 1,
		Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Mot"}, {Title: "Hai"}}},
			{Index: 2, Chapters: []domain.OutlineEntry{{Title: "Ba"}, {Title: "Bốn"}}},
		},
	}}

	projected, detailIncluded := projectLayeredOutlineForPlanning(volumes, 2, 1, 2)
	if !detailIncluded {
		t.Fatal("expected focused arc details")
	}
	if got := projected[0].Arcs[0]; got.Status != "completed" || len(got.Chapters) != 0 || !got.ChaptersOmitted || got.StartChapter != 1 || got.EndChapter != 2 {
		t.Fatalf("completed arc projection = %+v", got)
	}
	if got := projected[0].Arcs[1]; got.Status != "expanded" || len(got.Chapters) != 2 || got.StartChapter != 3 || got.EndChapter != 4 {
		t.Fatalf("future arc projection = %+v", got)
	}
}

func TestContextToolLongLayeredPlanningProjectsFocusedArc(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	volumes := make([]domain.VolumeOutline, 10)
	chapter := 0
	for vi := range volumes {
		volumes[vi] = domain.VolumeOutline{Index: vi + 1, Title: fmt.Sprintf("Tập %d", vi+1), Theme: strings.Repeat("Chủ đề", 10)}
		for ai := 0; ai < 10; ai++ {
			arc := domain.ArcOutline{Index: ai + 1, Title: fmt.Sprintf("Cung %d", ai+1), Goal: strings.Repeat("Mục tiêu", 20)}
			for ci := 0; ci < 5; ci++ {
				chapter++
				arc.Chapters = append(arc.Chapters, domain.OutlineEntry{
					Title: fmt.Sprintf("Chuong %d", chapter), CoreEvent: strings.Repeat("sự kiện then chốt", 30),
					Hook: strings.Repeat("hồi hộp", 20), Scenes: []string{strings.Repeat("cảnh", 20)},
				})
			}
			volumes[vi].Arcs = append(volumes[vi].Arcs, arc)
		}
	}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	completed := make([]int, 297)
	for i := range completed {
		completed[i] = i + 1
	}
	if err := s.Progress.Save(&domain.Progress{
		Phase: domain.PhaseWriting, Layered: true, CompletedChapters: completed,
		CurrentVolume: 6, CurrentArc: 10,
	}); err != nil {
		t.Fatal(err)
	}

	raw, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		PlanningMemory struct {
			LayeredOutline []planningVolumeOutline `json:"layered_outline"`
		} `json:"planning_memory"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	current := payload.PlanningMemory.LayeredOutline[5].Arcs[9]
	if len(current.Chapters) != 5 {
		t.Fatalf("current arc chapters = %d, want 5", len(current.Chapters))
	}
	future := payload.PlanningMemory.LayeredOutline[6].Arcs[0]
	if len(future.Chapters) != 0 || !future.ChaptersOmitted {
		t.Fatalf("future arc projection = %+v", future)
	}

	focusedRaw, err := newTestContextTool(s, References{}, "default").Execute(
		context.Background(),
		json.RawMessage(`{"volume":7,"arc":1}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	var focusedPayload struct {
		PlanningMemory struct {
			LayeredOutline []planningVolumeOutline `json:"layered_outline"`
		} `json:"planning_memory"`
	}
	if err := json.Unmarshal(focusedRaw, &focusedPayload); err != nil {
		t.Fatal(err)
	}
	focused := focusedPayload.PlanningMemory.LayeredOutline[6].Arcs[0]
	if len(focused.Chapters) != 5 || focused.ChaptersOmitted {
		t.Fatalf("focused arc projection = %+v", focused)
	}
}

func TestContextToolReadsFocusedPlanningScope(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	tool := newTestContextTool(s, References{}, "default")
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"volume":1}`)); err == nil || !strings.Contains(err.Error(), "provided together") {
		t.Fatalf("expected paired planning scope error, got %v", err)
	}
	if err := s.Outline.SaveLayeredOutline([]domain.VolumeOutline{{Index: 1, Arcs: []domain.ArcOutline{
		{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Mở màn"}}},
		{Index: 2, Title: "Sóng ngầm", Goal: "tìm ra thế lực sau màn", EstimatedChapters: 6},
	}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Save(&domain.Progress{CompletedChapters: []int{1}, CurrentVolume: 1, CurrentArc: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"volume":2,"arc":1}`)); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing planning scope error, got %v", err)
	}
	skeletonRaw, err := tool.Execute(context.Background(), json.RawMessage(`{"volume":1,"arc":2}`))
	if err != nil {
		t.Fatalf("focused skeleton arc: %v", err)
	}
	var skeletonPayload struct {
		PlanningMemory struct {
			LayeredOutline []planningVolumeOutline `json:"layered_outline"`
		} `json:"planning_memory"`
	}
	if err := json.Unmarshal(skeletonRaw, &skeletonPayload); err != nil {
		t.Fatal(err)
	}
	prior := skeletonPayload.PlanningMemory.LayeredOutline[0].Arcs[0]
	if len(prior.Chapters) != 0 || !prior.ChaptersOmitted {
		t.Fatalf("unfocused prior arc = %+v", prior)
	}
	skeleton := skeletonPayload.PlanningMemory.LayeredOutline[0].Arcs[1]
	if skeleton.Status != "skeleton" || skeleton.Title != "Sóng ngầm" || skeleton.Goal != "tìm ra thế lực sau màn" || skeleton.EstimatedChapters != 6 || len(skeleton.Chapters) != 0 {
		t.Fatalf("focused skeleton = %+v", skeleton)
	}

	if err := s.Outline.SaveLayeredOutline([]domain.VolumeOutline{{
		Index: 1,
		Arcs: []domain.ArcOutline{{
			Index:    1,
			Chapters: []domain.OutlineEntry{{Title: "Mot"}, {Title: "Hai"}},
		}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Save(&domain.Progress{CompletedChapters: []int{1, 2}, CurrentVolume: 1, CurrentArc: 1}); err != nil {
		t.Fatal(err)
	}
	raw, err := tool.Execute(context.Background(), json.RawMessage(`{"volume":1,"arc":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		PlanningMemory struct {
			LayeredOutline []planningVolumeOutline `json:"layered_outline"`
			OutlineDetail  map[string]int          `json:"outline_detail"`
		} `json:"planning_memory"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	focused := payload.PlanningMemory.LayeredOutline[0].Arcs[0]
	if focused.Status != "completed" || len(focused.Chapters) != 2 || focused.ChaptersOmitted {
		t.Fatalf("completed focused arc projection = %+v", focused)
	}
	if payload.PlanningMemory.OutlineDetail["volume"] != 1 || payload.PlanningMemory.OutlineDetail["arc"] != 1 {
		t.Fatalf("outline detail = %+v", payload.PlanningMemory.OutlineDetail)
	}

	if err := s.Outline.ClearLayeredOutline(); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"volume":1,"arc":1}`)); err == nil || !strings.Contains(err.Error(), "requires a layered outline") {
		t.Fatalf("expected flat outline planning scope error, got %v", err)
	}
}

func TestContextToolWriterDoesNotIncludeWholeOutline(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	outline := make([]domain.OutlineEntry, 200)
	for i := range outline {
		outline[i] = domain.OutlineEntry{
			Chapter: i + 1, Title: fmt.Sprintf("Chuong %d", i+1),
			CoreEvent: strings.Repeat("Sự kiện", 20), Hook: strings.Repeat("hồi hộp", 10),
		}
	}
	if err := s.Outline.SaveOutline(outline); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Save(&domain.Progress{Phase: domain.PhaseWriting, TotalChapters: 200}); err != nil {
		t.Fatal(err)
	}

	raw, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{"chapter":100}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["outline"]; ok {
		t.Fatal("writer payload must not include the whole outline")
	}
	working := payload["working_memory"].(map[string]any)
	if _, ok := working["current_chapter_outline"]; !ok {
		t.Fatal("writer payload must retain the current chapter outline")
	}
	window, ok := working["outline_window"].([]any)
	if !ok || len(window) != domain.ReviewInterval {
		t.Fatalf("writer outline window = %T/%d, want %d entries", working["outline_window"], len(window), domain.ReviewInterval)
	}
}

func TestContextToolSelectedMemoryRecallsStoryThreadsAndReviewLessons(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Loi moi", CoreEvent: "Truong lao bi mat dua ra loi moi thu thach noi mon", Scenes: []string{"Dam thoai bi mat", "De lai loi moi thu thach"}},
		{Chapter: 2, Title: "Dem truoc thu thach", CoreEvent: "Lam Nghien chuan bi hoi dap loi moi thu thach noi mon", Hook: "Ai la nguoi dung sau thuc day cuoc thu thach nay", Scenes: []string{"Sap xep manh moi", "Quyet dinh nhan loi"}},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Progress.Init(8); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "trial_invite", Description: "Muc dich that su cua loi moi thu thach noi mon", PlantedAt: 1, Status: "planted"},
		{ID: "trial_mastermind", Description: "Ai la nguoi dung sau thuc day cuoc thu thach nay", PlantedAt: 1, Status: "planted"},
		{ID: "trial_rules", Description: "Bia khac con sot lai trong hang da bi phong kin", PlantedAt: 1, Status: "planted"},
		{ID: "outer_disciple", Description: "Mon no cu cua de tu ben ngoai", PlantedAt: 1, Status: "planted"},
		{ID: "elder_token", Description: "Nguon goc the bai trong tay truong boi", PlantedAt: 1, Status: "planted"},
		{ID: "hidden_gate", Description: "Canh cua bi mat phia sau buc tuong da", PlantedAt: 1, Status: "planted"},
		{ID: "trial_bet", Description: "Nguoi dieu phoi cuoc dat cuoc an ngam", PlantedAt: 1, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}
	if err := s.Drafts.SaveChapterPlan(domain.ChapterPlan{
		Chapter: 2,
		Title:   "Dem truoc thu thach",
		Goal:    "Quyet dinh co hoi dap loi moi hay khong",
		Contract: domain.ChapterContract{
			PayoffPoints: []string{"Hoi dap loi moi thu thach noi mon"},
			HookGoal:     "Tung ra cau hoi ai dung sau thuc day thu thach",
		},
	}); err != nil {
		t.Fatalf("SaveChapterPlan: %v", err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{
		Chapter:        1,
		Scope:          "chapter",
		Verdict:        "polish",
		Summary:        "Tuyen chinh da khoi dong, nhung phuc but chua ro rang.",
		ContractStatus: "partial",
		ContractMisses: []string{"Chua ro rang cai thu thach noi mon"},
		Issues: []domain.ConsistencyIssue{
			{Type: "hook", Severity: "warning", Description: "Moc cau cuoi chuong chua cu the"},
		},
	}); err != nil {
		t.Fatalf("SaveReview: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload struct {
		Selected struct {
			StoryThreads  []domain.RecallItem `json:"story_threads"`
			ReviewLessons []domain.RecallItem `json:"review_lessons"`
		} `json:"selected_memory"`
		Summary string `json:"_loading_summary"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(payload.Selected.StoryThreads) == 0 {
		t.Fatal("expected story thread recall items")
	}
	if len(payload.Selected.ReviewLessons) == 0 {
		t.Fatal("expected review lesson recall items")
	}
	if !containsRecallSummary(payload.Selected.StoryThreads, "cua loi moi") {
		t.Fatalf("expected story thread recall to mention invite, got %+v", payload.Selected.StoryThreads)
	}
	if !containsRecallSummary(payload.Selected.StoryThreads, "nguoi dung sau thuc day") {
		t.Fatalf("expected story thread recall to mention trial mastermind, got %+v", payload.Selected.StoryThreads)
	}
	if containsRecallSummary(payload.Selected.StoryThreads, "Bia khac con sot") {
		t.Fatalf("expected weak-overlap foreshadow to stay out, got %+v", payload.Selected.StoryThreads)
	}
	if containsRecallSummary(payload.Selected.StoryThreads, "de xuat xem lai chuong") {
		t.Fatalf("expected related_chapters not to be duplicated into story_threads, got %+v", payload.Selected.StoryThreads)
	}
	if !containsRecallSummary(payload.Selected.ReviewLessons, "thiếu contract") {
		t.Fatalf("expected review lesson recall to mention contract miss, got %+v", payload.Selected.ReviewLessons)
	}
	if !strings.Contains(payload.Summary, "goiLaiCotTruyen:") || !strings.Contains(payload.Summary, "goiLaiThamDinh:") {
		t.Fatalf("expected loading summary to report selected memory, got %q", payload.Summary)
	}
}

// Phuc but treo lau chua thu du khong lien quan den tu khoa chuong hien tai van nen duoc bo sung vao story_threads--
// day chinh la diem mu cua goi lai theo lien quan (tuyen treo mot minh qua lau ma khong khop tu khoa o chuong nay).
// Phuc but cai gan day (tuoi < nguong) khong nen bi nhan lam "chua thu".
func TestContextToolSelectedMemorySurfacesAgingForeshadow(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	// Chu de chuong hien tai khong lien quan den bat ky phuc but nao, dam bao goi lai theo lien quan rong, chi con bo sung theo tuoi gio hieu luc.
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 50, Title: "Dich benh", CoreEvent: "Lam Nghien chua tri benh nhan dich benh tai y quan phia nam thanh", Scenes: []string{"Sac thuoc", "Phong toa duong pho"}},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Progress.Init(60); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	// 6 muc du nguong goi lai; hai muc dau tuoi >=30 (treo lau), bon muc sau tuoi <30 (gan day).
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "ancient_seal", Description: "Vet nut cua con dau co dai", PlantedAt: 3, Status: "planted"},
		{ID: "lost_bloodline", Description: "Nguon goc huyet mach mat tich cua nhan vat chinh", PlantedAt: 5, Status: "advanced"},
		{ID: "market_feud", Description: "Cai co o cho dem qua", PlantedAt: 47, Status: "planted"},
		{ID: "rumor_a", Description: "Tin don gan day A", PlantedAt: 48, Status: "planted"},
		{ID: "rumor_b", Description: "Tin don gan day B", PlantedAt: 48, Status: "planted"},
		{ID: "rumor_c", Description: "Tin don gan day C", PlantedAt: 49, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 50})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload struct {
		Selected struct {
			StoryThreads []domain.RecallItem `json:"story_threads"`
		} `json:"selected_memory"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	// Hai phuc but treo lau nen duoc bo sung, kem chu thich tuoi "chua thu".
	if !containsRecallSummary(payload.Selected.StoryThreads, "Vet nut cua con dau co dai") {
		t.Fatalf("expected aging foreshadow to surface despite no relevance, got %+v", payload.Selected.StoryThreads)
	}
	if !containsRecallSummary(payload.Selected.StoryThreads, "huyet mach mat tich") {
		t.Fatalf("expected second aging foreshadow to surface, got %+v", payload.Selected.StoryThreads)
	}
	if !containsRecallSummary(payload.Selected.StoryThreads, "chưa thu") {
		t.Fatalf("expected aging item to carry overdue annotation, got %+v", payload.Selected.StoryThreads)
	}
	// Phuc but gan day (tuoi <30 va khong lien quan) khong nen duoc bo sung.
	if containsRecallSummary(payload.Selected.StoryThreads, "Cai co o cho dem qua") {
		t.Fatalf("recent foreshadow must not be labeled overdue, got %+v", payload.Selected.StoryThreads)
	}
}

func TestContextToolSelectedMemoryIncludesGlobalReviewLessons(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Mo dau", CoreEvent: "Cau chuyen bat dau"},
		{Chapter: 2, Title: "Day tien", CoreEvent: "Tuyen chinh tiep tuc tien trien"},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Progress.Init(6); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{
		Chapter: 1,
		Scope:   "global",
		Verdict: "polish",
		Summary: "Toan cuon tien trien dat yeu cau, nhung bieu dat muc tieu nhan vat van chua on dinh.",
		Issues: []domain.ConsistencyIssue{
			{Type: "character", Severity: "warning", Description: "muc tieu nhan vat chinh"},
		},
	}); err != nil {
		t.Fatalf("SaveReview(global): %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload struct {
		Selected struct {
			ReviewLessons []domain.RecallItem `json:"review_lessons"`
		} `json:"selected_memory"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !containsRecallSummary(payload.Selected.ReviewLessons, "muc tieu nhan vat chinh") {
		t.Fatalf("expected global review lesson to be recalled, got %+v", payload.Selected.ReviewLessons)
	}
}

func TestContextToolKeepsFullForeshadowWhenRecallNotTriggered(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Mo man", CoreEvent: "Cau chuyen mo man"},
		{Chapter: 2, Title: "Day tien", CoreEvent: "Tiep tuc tien trien"},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Progress.Init(4); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "small_1", Description: "Phuc but nho thu nhat", PlantedAt: 1, Status: "planted"},
		{ID: "small_2", Description: "Phuc but nho thu hai", PlantedAt: 1, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	episodic := payload["episodic_memory"].(map[string]any)
	if _, ok := episodic["foreshadow_ledger"]; !ok {
		t.Fatal("expected full foreshadow ledger to remain when selected recall is not triggered")
	}
	if _, ok := payload["selected_memory"]; ok {
		t.Fatalf("expected no selected_memory for small foreshadow sets, got %+v", payload["selected_memory"])
	}
}

func TestContextToolFallsBackToFullForeshadowWhenSelectionIsTooSparse(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Loi moi", CoreEvent: "Truong lao bi mat dua ra loi moi thu thach noi mon"},
		{Chapter: 2, Title: "Dem truoc thu thach", CoreEvent: "Lam Nghien chuan bi hoi dap loi moi thu thach noi mon", Scenes: []string{"Sap xep manh moi", "Quyet dinh nhan loi"}},
	}); err != nil {
		t.Fatalf("SaveOutline: %v", err)
	}
	if err := s.Progress.Init(8); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "trial_invite", Description: "Muc dich that su cua loi moi thu thach noi mon", PlantedAt: 1, Status: "planted"},
		{ID: "trial_rules", Description: "Bia khac con sot lai trong hang da bi phong kin", PlantedAt: 1, Status: "planted"},
		{ID: "outer_disciple", Description: "Mon no cu cua de tu ben ngoai", PlantedAt: 1, Status: "planted"},
		{ID: "elder_token", Description: "Nguon goc the bai trong tay truong boi", PlantedAt: 1, Status: "planted"},
		{ID: "hidden_gate", Description: "Canh cua bi mat phia sau buc tuong da", PlantedAt: 1, Status: "planted"},
		{ID: "trial_bet", Description: "Nguoi dieu phoi cuoc dat cuoc an ngam", PlantedAt: 1, Status: "planted"},
	}); err != nil {
		t.Fatalf("SaveForeshadowLedger: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	episodic := payload["episodic_memory"].(map[string]any)
	if _, ok := episodic["foreshadow_ledger"]; !ok {
		t.Fatal("expected full foreshadow ledger when selection is too sparse")
	}
	if selected, ok := payload["selected_memory"].(map[string]any); ok {
		if _, exists := selected["story_threads"]; exists {
			t.Fatalf("expected sparse story_threads to fall back to full ledger, got %+v", selected["story_threads"])
		}
	}
}

func containsRecallSummary(items []domain.RecallItem, want string) bool {
	for _, item := range items {
		if strings.Contains(item.Summary, want) {
			return true
		}
	}
	return false
}

func TestContextToolInjectsRewriteBriefForPendingRewriteChapter(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(3); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}
	if err := s.Progress.MarkChapterComplete(2, 3000, "", ""); err != nil {
		t.Fatalf("MarkChapterComplete: %v", err)
	}
	if _, err := s.ChapterRecords.Accept(2, domain.ChapterOriginGenerated, "nội dung", domain.ChapterFacts{
		Title: "Chương 2", Summary: "Tóm tắt", KeyEvents: []string{"Sự kiện"},
	}, domain.StyleDelta{}); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if err := s.Progress.SetPendingRewrites([]int{2}, "Nhip do le te, can nen la nua dau"); err != nil {
		t.Fatalf("SetPendingRewrites: %v", err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{
		Chapter: 2,
		Scope:   "chapter",
		Verdict: "rewrite",
		Summary: "Nua dau trai qua dai, xung dot mai khong xuat hien.",
		Issues: []domain.ConsistencyIssue{
			{Type: "pacing", Severity: "error", Description: "2000 chu dau khong co tien trien"},
		},
		ContractMisses: []string{"Chua thuc hien canh mo dau thu thach"},
	}); err != nil {
		t.Fatalf("SaveReview: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	working := payload["working_memory"].(map[string]any)
	brief, ok := working["rewrite_brief"].(map[string]any)
	if !ok {
		t.Fatalf("expected working_memory.rewrite_brief, got %T", working["rewrite_brief"])
	}
	if got := brief["reason"]; got != "Nhip do le te, can nen la nua dau" {
		t.Fatalf("expected rewrite reason, got %v", got)
	}
	if got, _ := brief["review_summary"].(string); !strings.Contains(got, "trai qua dai") {
		t.Fatalf("expected review summary from chapter review, got %v", brief["review_summary"])
	}
	if issues, _ := brief["issues"].([]any); len(issues) == 0 {
		t.Fatalf("expected review issues in rewrite_brief, got %v", brief["issues"])
	}
	if misses, _ := brief["contract_misses"].([]any); len(misses) == 0 {
		t.Fatalf("expected contract misses in rewrite_brief, got %v", brief["contract_misses"])
	}
}

func TestContextToolOmitsRewriteBriefForNormalChapter(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(3); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	args, err := json.Marshal(map[string]any{"chapter": 2})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	working := payload["working_memory"].(map[string]any)
	if _, ok := working["rewrite_brief"]; ok {
		t.Fatal("expected no rewrite_brief for chapter outside PendingRewrites")
	}
}

func TestContextToolLoadsArcReviewAffectingEarlierChapter(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(4); err != nil {
		t.Fatal(err)
	}
	for chapter := 1; chapter <= 4; chapter++ {
		if err := s.Progress.MarkChapterComplete(chapter, 100, "", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ChapterRecords.Accept(chapter, domain.ChapterOriginGenerated, "nội dung", domain.ChapterFacts{
			Title: fmt.Sprintf("Chuong %d", chapter), Summary: "Tóm tắt", KeyEvents: []string{"Sự kiện"},
		}, domain.StyleDelta{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Progress.SetPendingRewrites([]int{3}, "viết lại theo đánh giá cung"); err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{
		Chapter: 4, Scope: "arc", Verdict: "polish", Summary: "cung hai cần nén nhịp", AffectedChapters: []int{3},
		Issues: []domain.ConsistencyIssue{{
			Type: "pacing", Severity: "error", Description: "chương 3 dẫn dắt quá dài", Evidence: "xung đột đến muộn",
			Chapters: []int{3}, RequiresChange: true,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	result, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{"chapter":3}`))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatal(err)
	}
	working := payload["working_memory"].(map[string]any)
	brief, _ := working["rewrite_brief"].(map[string]any)
	if brief == nil || !strings.Contains(fmt.Sprint(brief["review_summary"]), "cung hai") {
		t.Fatalf("expected arc review handoff for chapter 3, got %#v", brief)
	}
}

func TestContextToolDoesNotInjectUserDirectives(t *testing.T) {
	// save_directive da duoc xoa: novel_context khong con tiem working_memory.user_directives nua,
	// cac yeu cau viet lau dai duoc thong nhat qua user_rules. Khoa cung dieu nay, ngan hoi quy.
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := s.Progress.Init(3); err != nil {
		t.Fatalf("InitProgress: %v", err)
	}

	tool := newTestContextTool(s, References{}, "default")
	for name, chapter := range map[string]int{"writer": 1, "architect": 0} {
		args, _ := json.Marshal(map[string]any{"chapter": chapter})
		result, err := tool.Execute(context.Background(), args)
		if err != nil {
			t.Fatalf("[%s] Execute: %v", name, err)
		}
		var payload map[string]any
		if err := json.Unmarshal(result, &payload); err != nil {
			t.Fatalf("[%s] Unmarshal: %v", name, err)
		}
		working, ok := payload["working_memory"].(map[string]any)
		if !ok {
			t.Fatalf("[%s] missing working_memory", name)
		}
		if _, exists := working["user_directives"]; exists {
			t.Errorf("[%s] working_memory khong nen con user_directives (da thong nhat vao user_rules)", name)
		}
		// user_rules van nen duoc tiem on dinh
		if _, ok := working["user_rules"].(map[string]any); !ok {
			t.Errorf("[%s] working_memory.user_rules nen duoc tiem on dinh", name)
		}
	}
}

func TestContextToolComputesRuleViolationsFromAcceptedContent(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := st.Progress.Save(&domain.Progress{TotalChapters: 3, Phase: domain.PhaseWriting}); err != nil {
		t.Fatalf("progress: %v", err)
	}
	snap := rules.BuildSnapshot([]rules.Candidate{{
		Source: "test", Structured: rules.Structured{ForbiddenPhrases: []string{"ạ"}},
	}})
	if err := st.UserRules.Save(&snap); err != nil {
		t.Fatalf("save rules: %v", err)
	}
	if _, err := st.ChapterRecords.Accept(2, domain.ChapterOriginGenerated, "Ừ, ạ.", domain.ChapterFacts{
		Title: "Chương 2", Summary: "ngoảnh lại", KeyEvents: []string{"ngoảnh lại"},
	}, domain.StyleDelta{}); err != nil {
		t.Fatalf("accept chapter: %v", err)
	}

	tool := newTestContextTool(st, References{}, "default")
	args, _ := json.Marshal(map[string]any{"chapter": 2})
	raw, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	vs, ok := result["rule_violations"].([]any)
	if !ok || len(vs) != 1 {
		t.Fatalf("rule_violations phải được bơm vào ngữ cảnh chương, got %v", result["rule_violations"])
	}

	// Quy tắc đổi thì cùng chính văn đã tiếp nhận phải tính lại ngay theo quy tắc mới, không giữ kết quả cũ.
	updated := rules.BuildSnapshot([]rules.Candidate{{Source: "test"}})
	if err := st.UserRules.Save(&updated); err != nil {
		t.Fatalf("update rules: %v", err)
	}
	raw3, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("Execute updated rules: %v", err)
	}
	var result3 map[string]any
	_ = json.Unmarshal(raw3, &result3)
	if _, has := result3["rule_violations"]; has {
		t.Fatal("sau khi cập nhật quy tắc không được sót rule_violations cũ")
	}
}
