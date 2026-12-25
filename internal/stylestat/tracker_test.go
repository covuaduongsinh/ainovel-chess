package stylestat

import (
	"reflect"
	"sort"
	"sync"
	"testing"
)

func TestTrackerMatchesComputeAcrossUpdates(t *testing.T) {
	motto := "Đời này ta không thể đi xa, hãy thay ta ngắm núi biển."
	allChapters := map[int]string{
		1: chapterWith("Ban đêm, đó không phải là chần chừ, mà là sợ hãi. Gió trên đỉnh núi Thanh Vân gấp dần.\n" + motto + "\nCậu đi rồi."),
		2: chapterWith("Sáng sớm, cô im lặng nhìn đỉnh núi Thanh Vân cuộn mây.\n" + motto + "\nTrời sáng dần."),
		3: chapterWith("Lục Cửu Uyên đứng trên đỉnh núi Thanh Vân, ánh mắt lóe lên.\n" + motto + "\nKhông ai trả lời."),
		4: chapterWith("Mọi người nhìn lên đỉnh núi Thanh Vân, cảm thấy mưa gió sắp tới.\nCuối phố vọng lại tiếng chuông.\nCửa mở."),
		5: chapterWith("Một giấc mơ cũ đè lên đỉnh núi Thanh Vân tựa như khói.\nMột cảm giác khó tả lan theo bậc đá.\nĐèn tắt."),
		6: chapterWith("Tim hắn chợt thắt lại, nhưng không ngoảnh đầu.\nĐỉnh núi Thanh Vân vẫn chìm trong mây.\nChuyện còn phải kéo dài."),
	}
	titles := []string{"第一章 风起", "云涌", "第3章 雷动", "暗潮", "归途", "山门"}
	stopwords := []string{"Lục Cửu Uyên"}

	tracker := NewTracker()
	chapters := make(map[int]string)
	for chapter := 1; chapter <= 6; chapter++ {
		chapters[chapter] = allChapters[chapter]
		tracker.Upsert(chapter, allChapters[chapter])
		assertTrackerMatchesCompute(t, tracker, chapters, titles, stopwords)
	}

	chapters[2] = chapterWith("Rạng sáng, tim cô chợt hẫng, tựa như giấc mơ cũ.\nCâu dài viết lại chỉ xuất hiện ở chương này nên không tính là đọc lại.\nGió ngừng.")
	tracker.Upsert(2, chapters[2])
	assertTrackerMatchesCompute(t, tracker, chapters, titles, stopwords)

	delete(chapters, 4)
	tracker.Remove(4)
	assertTrackerMatchesCompute(t, tracker, chapters, titles, stopwords)
}

func TestTrackerSnapshotReturnsIndependentCopy(t *testing.T) {
	tracker := NewTracker()
	for chapter := 1; chapter <= 5; chapter++ {
		tracker.Upsert(chapter, chapterWith("Đó không phải là lùi bước, mà là chờ đợi."))
	}

	first := tracker.Snapshot(nil, nil)
	if first == nil || len(first.Patterns) == 0 {
		t.Fatalf("unexpected first snapshot: %+v", first)
	}
	first.Patterns[0].Total = 999

	second := tracker.Snapshot(nil, nil)
	if second.Patterns[0].Total == 999 {
		t.Fatal("cached snapshot was mutated through caller result")
	}
}

func TestTrackerConcurrentSnapshotAndUpdate(t *testing.T) {
	tracker := NewTracker()
	for chapter := 1; chapter <= 8; chapter++ {
		tracker.Upsert(chapter, chapterWith("Đó không phải là lùi bước, mà là chờ đợi."))
	}

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if worker%2 == 0 {
					tracker.Upsert(8, chapterWith("Đó không phải là lùi bước, mà là chờ đợi."))
				} else {
					_ = tracker.Snapshot([]string{"第一章"}, []string{"林砚"})
				}
			}
		}(worker)
	}
	wg.Wait()
}

func assertTrackerMatchesCompute(
	t *testing.T,
	tracker *Tracker,
	chapters map[int]string,
	titles, stopwords []string,
) {
	t.Helper()
	ids := make([]int, 0, len(chapters))
	for chapter := range chapters {
		ids = append(ids, chapter)
	}
	sort.Ints(ids)
	texts := make([]string, 0, len(ids))
	for _, chapter := range ids {
		texts = append(texts, chapters[chapter])
	}

	want := Compute(Input{Chapters: texts, Titles: titles, Stopwords: stopwords})
	got := tracker.Snapshot(titles, stopwords)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tracker mismatch\n got: %+v\nwant: %+v", got, want)
	}
}
