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
	"github.com/voocel/ainovel-cli/internal/store"
)

func completedLayeredContextBook(t *testing.T) *store.Store {
	t.Helper()
	s := completedBook(t, 60)
	var volumes []domain.VolumeOutline
	for volume := 1; volume <= 4; volume++ {
		v := domain.VolumeOutline{Index: volume, Title: fmt.Sprintf("Tập %d", volume), Final: volume == 4}
		for arc := 1; arc <= 3; arc++ {
			a := domain.ArcOutline{Index: arc, Title: fmt.Sprintf("Cung %d", arc)}
			for range 5 {
				a.Chapters = append(a.Chapters, domain.OutlineEntry{Title: "Chương"})
			}
			v.Arcs = append(v.Arcs, a)
		}
		volumes = append(volumes, v)
		if err := s.Summaries.SaveVolumeSummary(domain.VolumeSummary{Volume: volume, Summary: fmt.Sprintf("Tóm tắt tập %d", volume)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline(domain.FlattenOutline(volumes)); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.SetLayered(true); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.UpdateVolumeArc(4, 3); err != nil {
		t.Fatal(err)
	}
	if err := s.Characters.Save([]domain.Character{{Name: "Lam Nghien", Role: "nhan vat", Description: "thiếu niên tiệm thuốc"}}); err != nil {
		t.Fatal(err)
	}
	for _, snap := range []domain.CharacterSnapshot{
		{Volume: 1, Arc: 1, Name: "Lam Nghien", Status: "Trạng thái giai đoạn đầu"},
		{Volume: 4, Arc: 3, Name: "Lam Nghien", Status: "Trạng thái kết cục"},
	} {
		if err := s.Characters.SaveSnapshots(snap.Volume, snap.Arc, []domain.CharacterSnapshot{snap}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.World.SaveStyleRules(domain.WritingStyleRules{Volume: 4, Arc: 3, Prose: []string{"Chương cuối không tô vẽ"}}); err != nil {
		t.Fatal(err)
	}
	for chapter := 1; chapter <= 60; chapter++ {
		saveTestChapterRecord(t, s, chapter, fmt.Sprintf("nội dung chương %d", chapter))
	}
	if err := ReopenBook(s, []int{1, 31, 32}, "sửa các chương giai đoạn đầu"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContextToolRewriteUsesTargetChapterHistory(t *testing.T) {
	s := completedLayeredContextBook(t)
	tool := newTestContextTool(s, References{}, "default")
	for _, tc := range []struct {
		chapter, volume, arc, index int
		wantSnapshot                bool
	}{
		{1, 1, 1, 1, false},
		{5, 1, 1, 5, false},
		{6, 1, 2, 1, true},
		{16, 2, 1, 1, true},
		{31, 3, 1, 1, true},
		{60, 4, 3, 5, true},
	} {
		t.Run(fmt.Sprint(tc.chapter), func(t *testing.T) {
			raw, err := tool.Execute(context.Background(), json.RawMessage(fmt.Sprintf(`{"chapter":%d}`, tc.chapter)))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Working struct {
					Current domain.OutlineEntry    `json:"current_chapter_outline"`
					Volumes []domain.VolumeSummary `json:"volume_summaries"`
					Finale  string                 `json:"finale"`
				} `json:"working_memory"`
				Episodic struct {
					Position struct {
						Volume int `json:"volume"`
						Arc    int `json:"arc"`
						Index  int `json:"arc_chapter_index"`
					} `json:"position"`
					Snapshots  []domain.CharacterSnapshot `json:"character_snapshots"`
					Characters []domain.Character         `json:"characters"`
				} `json:"episodic_memory"`
				Reference struct {
					Rules *domain.WritingStyleRules `json:"style_rules"`
				} `json:"reference_pack"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			pos := got.Episodic.Position
			if got.Working.Current.Chapter != tc.chapter || pos.Volume != tc.volume || pos.Arc != tc.arc || pos.Index != tc.index {
				t.Errorf("phải định vị theo chương đích: current=%+v position=%+v", got.Working.Current, pos)
			}
			if tc.wantSnapshot {
				if len(got.Episodic.Snapshots) != 1 || got.Episodic.Snapshots[0].Status != "Trạng thái giai đoạn đầu" {
					t.Errorf("phải đọc ảnh chụp gần nhất trước chương đích: %+v", got.Episodic.Snapshots)
				}
			} else if len(got.Episodic.Snapshots) != 0 || len(got.Episodic.Characters) != 1 {
				t.Errorf("không có ảnh chụp lịch sử thì phải dùng thiết lập nhân vật ban đầu: %+v", got.Episodic)
			}
			if got.Reference.Rules != nil {
				t.Errorf("không được coi quy tắc sinh sau khi cung đích kết thúc là quy tắc hiện tại: %+v", got.Reference.Rules)
			}
			if len(got.Working.Volumes) != tc.volume-1 {
				t.Errorf("chỉ được nạp tóm tắt các tập đã kết thúc trước chương đích: %+v", got.Working.Volumes)
			}
			for i, summary := range got.Working.Volumes {
				if summary.Volume != i+1 {
					t.Errorf("tóm tắt tập vượt phạm vi: %+v", summary)
				}
			}
			if (got.Working.Finale != "") != (tc.volume == 4) {
				t.Errorf("quy tắc thu quan phải phán đoán theo tập đích: %q", got.Working.Finale)
			}
		})
	}
}

func TestContextToolRewriteKeepsPriorArcRules(t *testing.T) {
	s := completedLayeredContextBook(t)
	if err := s.World.SaveStyleRules(domain.WritingStyleRules{Volume: 1, Arc: 1, Prose: []string{"Giữ tiết chế"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{"chapter":6}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"style_rules":`) || !strings.Contains(string(raw), "Giữ tiết chế") {
		t.Fatalf("quy tắc rút ra từ cung trước phải tiếp tục kế thừa: %s", raw)
	}
}

func TestContextToolRewriteFallbackReadsOnlyPriorProse(t *testing.T) {
	s := completedLayeredContextBook(t)
	for chapter, marker := range map[int]string{1: "Tiệm thuốc thuở đầu", 59: "Kết cục tương lai"} {
		content := strings.Repeat(marker+" tiếng mưa rơi dưới mái hiên.", 6) + "\n\nLam Nghien nói:\"" + marker + " đây là câu trả lời của tôi.\""
		if err := s.Drafts.SaveFinalChapter(chapter, content); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{"chapter":6}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Reference map[string]json.RawMessage `json:"reference_pack"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"style_anchors", "voice_samples"} {
		if !strings.Contains(string(got.Reference[key]), "Tiệm thuốc thuở đầu") || strings.Contains(string(got.Reference[key]), "Kết cục tương lai") {
			t.Errorf("%s chỉ được dùng chính văn trước chương đích: %s", key, got.Reference[key])
		}
	}
}

func TestContextToolRewriteDoesNotReadFutureAggregates(t *testing.T) {
	s := completedLayeredContextBook(t)
	for _, rel := range []string{"meta/snapshots/v04a03.json", "summaries/vol-v04.json"} {
		if err := os.WriteFile(filepath.Join(s.Dir(), rel), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := newTestContextTool(s, References{}, "default").Execute(context.Background(), json.RawMessage(`{"chapter":6}`)); err != nil {
		t.Fatalf("hiện vật tương lai không thuộc ngữ cảnh chương hiện tại, không được đọc: %v", err)
	}
}
