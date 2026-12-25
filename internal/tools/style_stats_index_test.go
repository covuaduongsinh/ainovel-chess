package tools

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/stylestat"
)

func TestStyleStatsIndexAppendRewriteAndRemove(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}

	motto := "Đời này ta không thể đi xa, hãy thay ta ngắm núi biển."
	chapters := map[int]string{
		1: "# Gió nổi\nBan đêm, đó không phải là chần chừ, mà là sợ hãi.\n" + motto + "\nCậu đi rồi.",
		2: "# Mây cuộn\nSáng sớm, cô im lặng.\n" + motto + "\nTrời sáng.",
		3: "# Sấm động\nÁnh mắt Lục Cửu Uyên lóe lên.\n" + motto + "\nKhông ai trả lời.",
		4: "# Sóng ngầm\nMọi người cảm thấy mưa gió sắp tới.\nCuối phố vọng lại tiếng chuông.\nCửa mở.",
		5: "# Đường về\nGiấc mơ cũ đè lên đỉnh núi tựa như khói.\nMột cảm giác khó tả lan ra.\nĐèn tắt.",
		6: "# Cổng núi\nTim hắn chợt thắt lại, nhưng không ngoảnh đầu.\nChuyện còn phải kéo dài.",
	}
	for chapter, text := range chapters {
		if err := st.Drafts.SaveFinalChapter(chapter, text); err != nil {
			t.Fatal(err)
		}
	}

	titles := []string{"Chương 1 Gió nổi", "Mây cuộn", "Chương 3 Sấm động", "Sóng ngầm", "Đường về", "Cổng núi"}
	stopwords := []string{"Lục Cửu Uyên"}
	index := NewStyleStatsIndex(st)
	completed := []int{1, 2, 3, 4, 5, 6}
	assertStyleStatsIndexMatchesCompute(t, index, chapters, completed, titles, stopwords)

	chapters[7] = "# Sương tan\nTựa như giấc mơ cũ, hắn không nói gì.\nGió ngừng."
	if err := st.Drafts.SaveFinalChapter(7, chapters[7]); err != nil {
		t.Fatal(err)
	}
	index.ChapterCommitted(7, chapters[7])
	completed = append(completed, 7)
	assertStyleStatsIndexMatchesCompute(t, index, chapters, completed, titles, stopwords)

	chapters[2] = "# Mây cuộn\nRạng sáng, tim cô chợt hẫng.\nCâu dài viết lại chỉ xuất hiện ở chương này nên không tính là đọc lại.\nGió ngừng."
	if err := st.Drafts.SaveFinalChapter(2, chapters[2]); err != nil {
		t.Fatal(err)
	}
	index.ChapterCommitted(2, chapters[2])
	assertStyleStatsIndexMatchesCompute(t, index, chapters, completed, titles, stopwords)

	delete(chapters, 4)
	completed = []int{1, 2, 3, 5, 6, 7}
	assertStyleStatsIndexMatchesCompute(t, index, chapters, completed, titles, stopwords)
}

func TestStyleStatsIndexSurfacesMissingCompletedChapter(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	_, err := NewStyleStatsIndex(st).Snapshot([]int{1}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "chương 1 đã đánh dấu hoàn thành nhưng bản cuối không tồn tại") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStyleStatsDependencyIsRequired(t *testing.T) {
	st := store.NewStore(t.TempDir())
	tests := []struct {
		name string
		new  func()
	}{
		{
			name: "context",
			new: func() {
				NewContextTool(st, References{}, "default", nil)
			},
		},
		{
			name: "commit",
			new: func() {
				NewCommitChapterTool(st, nil)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("nil StyleStatsIndex must fail immediately")
				}
			}()
			tt.new()
		})
	}
}

func assertStyleStatsIndexMatchesCompute(
	t *testing.T,
	index *StyleStatsIndex,
	chapters map[int]string,
	completed []int,
	titles, stopwords []string,
) {
	t.Helper()
	ids := append([]int(nil), completed...)
	sort.Ints(ids)
	texts := make([]string, 0, len(ids))
	for _, chapter := range ids {
		texts = append(texts, chapters[chapter])
	}
	want := stylestat.Compute(stylestat.Input{
		Chapters:  texts,
		Titles:    titles,
		Stopwords: stopwords,
	})
	got, err := index.Snapshot(completed, titles, stopwords)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("index mismatch\n got: %+v\nwant: %+v", got, want)
	}
}
