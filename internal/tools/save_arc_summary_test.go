package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

func setupArcSummaryStore(t *testing.T) *store.Store {
	t.Helper()
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(4); err != nil {
		t.Fatal(err)
	}
	volumes := []domain.VolumeOutline{{
		Index: 1,
		Arcs: []domain.ArcOutline{
			{Index: 1, Chapters: []domain.OutlineEntry{{Title: "Mot"}, {Title: "Hai"}}},
			{Index: 2, Chapters: []domain.OutlineEntry{{Title: "Ba"}, {Title: "Bốn"}}},
		},
	}}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline(domain.FlattenOutline(volumes)); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatal(err)
	}
	for chapter := 1; chapter <= 4; chapter++ {
		if err := s.Progress.MarkChapterComplete(chapter, 100, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 2, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung một"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: 1, Arc: 1, Title: "Cung mot", Summary: "Hoàn thành", KeyEvents: []string{"Sự kiện"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveReview(domain.ReviewEntry{Chapter: 4, Scope: "arc", Verdict: "accept", Summary: "Đánh giá cung hai"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func validArcSummaryArgs(t *testing.T) []byte {
	t.Helper()
	args, err := json.Marshal(map[string]any{
		"volume":     1,
		"arc":        2,
		"title":      "Vao Nui",
		"summary":    "Nhan vat chinh hoan thanh thu thach vao nui, xac nhan huong truy tim tiep theo.",
		"key_events": []string{"Vuot qua thu thach", "Phat hien manh moi vu an cu"},
		"character_snapshots": []map[string]any{
			{"name": "Tram Uyen", "status": "Con song", "motivation": "Truy tim vu an cu"},
		},
		"style_rules": map[string]any{
			"prose": []string{"Mo ta moi truong uu tien xuc giac va khi giac", "Canh hanh dong dung cau ngan day tien", "Mo ta tam ly khong giai thich ket luan"},
			"dialogue": []map[string]any{
				{"name": "Tram Uyen", "rules": []string{"Doi thoai cuc ngan gon", "Han che dung cau hoi"}},
			},
			"taboos": []string{"Tranh doc thoai dai o cuoi chuong"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func TestSaveArcSummaryPersistsStyleRulesDialogueObjects(t *testing.T) {
	s := setupArcSummaryStore(t)

	tool := NewSaveArcSummaryTool(s)
	if _, err := tool.Execute(context.Background(), validArcSummaryArgs(t)); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	rules, err := s.World.LoadStyleRules()
	if err != nil {
		t.Fatalf("LoadStyleRules: %v", err)
	}
	if rules == nil || len(rules.Dialogue) != 1 {
		t.Fatalf("expected one dialogue rule, got %+v", rules)
	}
	if rules.Dialogue[0].Name != "Tram Uyen" || len(rules.Dialogue[0].Rules) != 2 {
		t.Fatalf("unexpected dialogue rule: %+v", rules.Dialogue[0])
	}
}

func TestSaveArcSummaryWritesCompletionMarkerLast(t *testing.T) {
	s := setupArcSummaryStore(t)
	snapshotPath := filepath.Join(s.Dir(), "meta", "snapshots", "v01a02.json")
	if err := os.MkdirAll(snapshotPath, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := NewSaveArcSummaryTool(s).Execute(context.Background(), validArcSummaryArgs(t)); err == nil || !strings.Contains(err.Error(), "save character snapshots") {
		t.Fatalf("expected snapshot write failure, got %v", err)
	}
	if summary, err := s.Summaries.LoadArcSummary(1, 2); err != nil || summary != nil {
		t.Fatalf("arc summary must remain absent after partial failure, summary=%+v err=%v", summary, err)
	}
}

func TestSaveArcSummaryRetriesCheckpointWithoutOverwriting(t *testing.T) {
	s := setupArcSummaryStore(t)
	checkpointPath := filepath.Join(s.Dir(), "meta", "checkpoints.jsonl")
	if err := os.MkdirAll(checkpointPath, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := NewSaveArcSummaryTool(s)
	args := validArcSummaryArgs(t)

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "checkpoint arc summary") {
		t.Fatalf("expected checkpoint failure, got %v", err)
	}
	if summary, err := s.Summaries.LoadArcSummary(1, 2); err != nil || summary == nil {
		t.Fatalf("semantic summary should already be persisted, summary=%+v err=%v", summary, err)
	}
	if err := os.Remove(checkpointPath); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), args); err != nil {
		t.Fatalf("idempotent checkpoint retry: %v", err)
	}
	if cp := s.Checkpoints.LatestByStep(domain.ArcScope(1, 2), "arc_summary"); cp == nil {
		t.Fatal("checkpoint retry must finish the aggregate write")
	}
}

func TestSaveArcSummaryReplaysLegacyRulesWithoutHistory(t *testing.T) {
	s := setupArcSummaryStore(t)
	tool := NewSaveArcSummaryTool(s)
	args := validArcSummaryArgs(t)
	if _, err := tool.Execute(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	before, err := s.World.LoadStyleRules()
	if err != nil {
		t.Fatal(err)
	}
	// Định dạng cũ chỉ có meta/style_rules.json, không có hiện vật quy tắc lưu theo cung.
	if err := os.Remove(filepath.Join(s.Dir(), store.ArcStyleRulesPath(1, 2))); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), args); err != nil {
		t.Fatalf("quy tắc cũ cũng phải kết thúc lũy đẳng được: %v", err)
	}
	after, err := s.World.LoadArcStyleRules(1, 2)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("bổ sung quy tắc lịch sử không được sửa quy tắc gốc hay dấu thời gian: %+v %v", after, err)
	}
	checkpoints := len(s.Checkpoints.All())
	if err := s.World.SaveArcStyleRules(domain.WritingStyleRules{Volume: 2, Arc: 1, Prose: []string{"Quy tắc giai đoạn sau"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), args); err != nil {
		t.Fatalf("quy tắc tiến lên không được phá phát lại của cung lịch sử: %v", err)
	}
	if len(s.Checkpoints.All()) != checkpoints {
		t.Fatal("quy tắc cung khác tiến lên không được sinh trùng checkpoint cho cùng một cung")
	}
}

func TestSaveArcSummaryRejectsDialogueStringArray(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	tool := NewSaveArcSummaryTool(s)
	args, err := json.Marshal(map[string]any{
		"volume":              1,
		"arc":                 2,
		"title":               "Vao Nui",
		"summary":             "Nhan vat chinh hoan thanh thu thach vao nui, xac nhan huong truy tim tiep theo.",
		"key_events":          []string{"Vuot qua thu thach"},
		"character_snapshots": []map[string]any{},
		"style_rules": map[string]any{
			"prose":    []string{"Mo ta moi truong uu tien xuc giac va khi giac"},
			"dialogue": []string{"Tram Uyen doi thoai cuc ngan gon"},
		},
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if _, err := tool.Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "style_rules.dialogue") {
		t.Fatalf("expected style_rules.dialogue validation error, got %v", err)
	}
}

func TestSaveArcSummaryRequiresStyleRules(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	args := json.RawMessage(`{
		"volume": 1,
		"arc": 2,
		"title": "Vao Nui",
		"summary": "Nhân vật chính hoàn thành thử thách nhập sơn.",
		"key_events": ["Vuot qua thu thach"],
		"character_snapshots": []
	}`)
	if _, err := NewSaveArcSummaryTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "style_rules is required") {
		t.Fatalf("expected missing style_rules error, got %v", err)
	}
}
