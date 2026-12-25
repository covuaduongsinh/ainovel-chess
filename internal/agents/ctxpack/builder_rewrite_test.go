package ctxpack

import (
	"fmt"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

func TestWriterCompactionAndRestoreUseTargetChapterHistory(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	var volumes []domain.VolumeOutline
	for volume := 1; volume <= 4; volume++ {
		v := domain.VolumeOutline{Index: volume}
		for arc := 1; arc <= 3; arc++ {
			a := domain.ArcOutline{Index: arc}
			for range 5 {
				a.Chapters = append(a.Chapters, domain.OutlineEntry{Title: "chương mục tiêu"})
			}
			v.Arcs = append(v.Arcs, a)
			if err := s.Summaries.SaveArcSummary(domain.ArcSummary{Volume: volume, Arc: arc, Summary: fmt.Sprintf("tóm tắt V%dA%d", volume, arc)}); err != nil {
				t.Fatal(err)
			}
		}
		volumes = append(volumes, v)
		if err := s.Summaries.SaveVolumeSummary(domain.VolumeSummary{Volume: volume, Summary: fmt.Sprintf("tóm tắt tập V%d", volume)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Outline.SaveLayeredOutline(volumes); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline(domain.FlattenOutline(volumes)); err != nil {
		t.Fatal(err)
	}
	for _, snap := range []domain.CharacterSnapshot{
		{Volume: 1, Arc: 1, Name: "nhân vật chính", Status: "trạng thái giai đoạn đầu"},
		{Volume: 4, Arc: 3, Name: "nhân vật chính", Status: "trạng thái kết cục tương lai"},
	} {
		if err := s.Characters.SaveSnapshots(snap.Volume, snap.Arc, []domain.CharacterSnapshot{snap}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.World.SaveStyleRules(domain.WritingStyleRules{Volume: 4, Arc: 3, Prose: []string{"quy tắc kết cục tương lai"}}); err != nil {
		t.Fatal(err)
	}
	for _, chapter := range []int{1, 6, 16} {
		t.Run(fmt.Sprint(chapter), func(t *testing.T) {
			if err := s.Progress.Save(&domain.Progress{
				Phase: domain.PhaseWriting, Flow: domain.FlowRewriting, TotalChapters: 60,
				CurrentChapter: 61, CurrentVolume: 4, CurrentArc: 3, Layered: true,
				PendingRewrites: []int{chapter},
			}); err != nil {
				t.Fatal(err)
			}
			if chapter > 1 {
				if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: chapter - 1, Summary: "tiền truyện của chương mục tiêu"}); err != nil {
					t.Fatal(err)
				}
			}
			pack := &WriterRestorePack{}
			pack.Refresh(s)
			if pack.chapter != chapter || strings.Contains(pack.text, "kết cục tương lai") {
				t.Fatalf("trước khi Writer đánh dấu đang làm, gói khôi phục cũng phải tập trung vào đầu hàng làm lại: chapter=%d text=%s", pack.chapter, pack.text)
			}
			builders := map[string]func(*store.Store, int) (string, bool, error){"restore": buildWriterRestoreText}
			if chapter > 1 {
				builders["compact"] = buildWriterStoreSummaryText
			}
			for name, build := range builders {
				text, ok, err := build(s, 7000)
				if err != nil || !ok {
					t.Fatalf("%s: ok=%v err=%v", name, ok, err)
				}
				for _, future := range []string{"kết cục tương lai", "tóm tắt V4A3", "tóm tắt tập V4", `"current_volume":4`, `"current_arc":3`} {
					if strings.Contains(text, future) {
						t.Errorf("%s đã tiêm ngữ cảnh tương lai %q: %s", name, future, text)
					}
				}
				if chapter > 1 && !strings.Contains(text, "trạng thái giai đoạn đầu") {
					t.Errorf("%s thiếu snapshot lịch sử gần nhất: %s", name, text)
				}
				if chapter == 1 && strings.Contains(text, "Snapshot nhân vật") {
					t.Errorf("%s chương đầu không được có snapshot cuối arc: %s", name, text)
				}
				if chapter == 6 && !strings.Contains(text, "tóm tắt V1A1") {
					t.Errorf("%s thiếu tóm tắt arc trước: %s", name, text)
				}
				if chapter == 16 && (!strings.Contains(text, "tóm tắt V1A3") || !strings.Contains(text, "tóm tắt tập V1")) {
					t.Errorf("%s thiếu tóm tắt arc trước hoặc tập trước: %s", name, text)
				}
			}
		})
	}
}
