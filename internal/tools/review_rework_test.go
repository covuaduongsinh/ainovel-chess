package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
)

func TestSaveReviewPreservesReopenedWorkUntilAllChaptersCommit(t *testing.T) {
	s := completedBook(t, 3)
	for chapter := 1; chapter <= 3; chapter++ {
		content := fmt.Sprintf("Đêm thứ %d, nhân vật chính lên đường.", chapter)
		if err := s.Drafts.SaveFinalChapter(chapter, content); err != nil {
			t.Fatal(err)
		}
		saveTestChapterRecord(t, s, chapter, content)
	}
	if err := ReopenBook(s, []int{3, 1, 2}, "cả ba chương cần sửa"); err != nil {
		t.Fatal(err)
	}
	review, err := json.Marshal(domain.ReviewEntry{
		Chapter: 1, Scope: "chapter", Verdict: "rewrite", Summary: "chương một bổ sung động cơ",
		Dimensions: []domain.DimensionScore{{Dimension: "character", Score: 60, Comment: "động cơ chưa đủ"}},
		Issues: []domain.ConsistencyIssue{{
			Type: "character", Severity: "error", Description: "thiếu động cơ hành động", Evidence: "Buoc len hanh trinh",
			Chapters: []int{1}, RequiresChange: true,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), review); err != nil {
		t.Fatal(err)
	}
	p, err := s.Progress.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.PendingRewrites, []int{3, 1, 2}) {
		t.Fatalf("thêm đánh giá cục bộ làm mất nhiệm vụ viết lại gốc: %v", p.PendingRewrites)
	}

	tool := newTestCommitChapterTool(s)
	for i, chapter := range []int{1, 3, 2} {
		if err := s.Drafts.SaveDraft(chapter, fmt.Sprintf("Đêm thứ %d, nhân vật chính lên đường tìm người thân mất tích.", chapter)); err != nil {
			t.Fatal(err)
		}
		args, err := json.Marshal(map[string]any{
			"chapter": chapter, "title": fmt.Sprintf("Chuong %d", chapter),
			"summary": "Tom tat lam lai", "characters": []string{"nhan vat"}, "key_events": []string{"sự kiện sẵn có"},
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := tool.Execute(context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		var result domain.CommitResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		p, err := s.Progress.Load()
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 && (result.BookComplete || p.Phase != domain.PhaseWriting || len(p.PendingRewrites) != 2-i) {
			t.Fatalf("còn nhiệm vụ viết lại thì không được hoàn kết: result=%+v progress=%+v", result, p)
		}
		if i == 0 {
			for _, pendingChapter := range []int{2, 3} {
				record, err := s.ChapterRecords.Load(pendingChapter)
				if err != nil || record == nil || record.Revision != 1 {
					t.Fatalf("chương chưa xử lý không được coi là đã viết lại: record=%+v err=%v", record, err)
				}
			}
		}
		if i == 2 && (result.BookComplete || p.Phase != domain.PhaseWriting || len(p.PendingRewrites) != 0) {
			t.Fatalf("rút xong viết lại phải đợi một lần rà soát của đánh giá gốc: result=%+v progress=%+v", result, p)
		}
	}
	args := []byte(`{"chapter":1,"scope":"chapter","summary":"đã bổ sung động cơ","unresolved_issues":[]}`)
	if _, err := NewSaveReviewCheckTool(s).Execute(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	p, err = s.Progress.Load()
	if err != nil || p.Phase != domain.PhaseComplete || len(p.PendingRewrites) != 0 {
		t.Fatalf("viết lại và rà soát xong phải hoàn kết bình thường: p=%+v err=%v", p, err)
	}
	if _, err := NewSaveReviewTool(s).Execute(context.Background(), review); err != nil {
		t.Fatal(err)
	}
	p, err = s.Progress.Load()
	if err != nil || len(p.PendingRewrites) != 0 {
		t.Fatalf("phát lại cùng đánh giá chương không được khởi động lại phần đã rà soát: p=%+v err=%v", p, err)
	}
}
