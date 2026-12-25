package store

import (
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
)

func TestBuildCastFromChapterRecords(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Characters.Save([]domain.Character{{Name: "Lâm Mặc", Aliases: []string{"A Mặc"}}}); err != nil {
		t.Fatal(err)
	}

	records := []struct {
		chapter int
		facts   domain.ChapterFacts
	}{
		{2, domain.ChapterFacts{Characters: []string{"Lâm Mặc", "Lão Chu"}}},
		{5, domain.ChapterFacts{
			Characters: []string{"A Mặc", "Lão Chu", "A Vân", "A Vân"},
			CastIntros: []domain.CastIntro{
				{Name: "Lão Chu", BriefRole: "người giữ cổng"},
				{Name: "A Vân", BriefRole: "học trò tiệm thuốc"},
			},
		}},
	}
	for _, record := range records {
		if _, err := s.ChapterRecords.Accept(record.chapter, domain.ChapterOriginGenerated, "chính văn", record.facts, domain.StyleDelta{}); err != nil {
			t.Fatal(err)
		}
	}

	cast, err := s.BuildCast([]int{5, 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(cast) != 2 {
		t.Fatalf("cast = %+v", cast)
	}
	if cast[0].Name != "Lão Chu" || cast[0].BriefRole != "người giữ cổng" || cast[0].AppearanceCount != 2 {
		t.Fatalf("old cast entry = %+v", cast[0])
	}
	if cast[1].Name != "A Vân" || cast[1].BriefRole != "học trò tiệm thuốc" || cast[1].AppearanceCount != 1 {
		t.Fatalf("new cast entry = %+v", cast[1])
	}
	if recent := domain.RecentCast(cast, 1); len(recent) != 1 || recent[0].Name != "Lão Chu" {
		t.Fatalf("recent cast = %+v", recent)
	}
}

func TestBuildCastRequiresCompleteRecordSet(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BuildCast([]int{1}); err == nil {
		t.Fatal("thiếu bản ghi chương đã hoàn thành thì phải báo lỗi")
	}
}
