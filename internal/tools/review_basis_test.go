package tools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/store"
)

func basisReviewArgs(t *testing.T, scope string, chapter int) []byte {
	t.Helper()
	args, err := json.Marshal(map[string]any{
		"chapter": chapter, "scope": scope, "verdict": "accept", "summary": "chính văn hiện tại nhất quán",
		"dimensions": []domain.DimensionScore{{Dimension: "consistency", Score: 90, Comment: "đã đối chiếu nguyên văn"}},
		"issues":     []domain.ConsistencyIssue{}, "contract_misses": []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func TestSaveReviewCapturesBasisForItsScope(t *testing.T) {
	for _, tc := range []struct {
		scope    string
		chapter  int
		chapters []int
	}{
		{"chapter", 3, []int{3}},
		{"arc", 4, []int{3, 4}},
		{"global", 5, []int{1, 2, 3, 4, 5}},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			var s *store.Store
			if tc.scope == "arc" {
				s = setupArcReviewStore(t)
			} else {
				s = store.NewStore(t.TempDir())
				if err := s.Init(); err != nil {
					t.Fatal(err)
				}
				if err := s.Progress.Init(8); err != nil {
					t.Fatal(err)
				}
				for ch := 1; ch <= 6; ch++ {
					if err := s.Progress.MarkChapterComplete(ch, 100, "", ""); err != nil {
						t.Fatal(err)
					}
					saveReviewTestChapter(t, s, ch)
				}
			}
			load := func() *domain.ReviewEntry {
				t.Helper()
				var r *domain.ReviewEntry
				var err error
				if tc.scope == "global" {
					r, err = s.World.LoadGlobalReview(tc.chapter)
				} else {
					r, err = s.World.LoadReview(tc.chapter)
				}
				if err != nil || r == nil {
					t.Fatalf("load review: r=%+v err=%v", r, err)
				}
				return r
			}
			tool := NewSaveReviewTool(s)
			args := basisReviewArgs(t, tc.scope, tc.chapter)
			if raw, err := tool.Execute(t.Context(), args); err != nil {
				t.Fatal(err)
			} else {
				var result map[string]json.RawMessage
				if err := json.Unmarshal(raw, &result); err != nil {
					t.Fatal(err)
				}
				if _, exists := result["basis"]; exists {
					t.Fatal("mã băm kiểm toán không được lọt vào kết quả công cụ của mô hình")
				}
				if string(result["affected_chapters"]) != "[]" {
					t.Fatalf("không có chương viết lại thì giá trị trả về vẫn phải là mảng rỗng: %s", raw)
				}
			}
			r := load()
			var expected []domain.ChapterVersion
			for _, chapter := range tc.chapters {
				record, err := s.ChapterRecords.Load(chapter)
				if err != nil {
					t.Fatal(err)
				}
				expected = append(expected, domain.ChapterVersion{Chapter: chapter, Revision: record.Revision, ContentSHA256: record.ContentSHA256})
			}
			if !reflect.DeepEqual(r.Basis, expected) {
				t.Fatalf("ảnh chụp chỉ được gồm khoảng đã đánh giá: got=%+v want=%+v", r.Basis, expected)
			}
			// Chính văn đổi phiên bản thì thử lưu lại không được gắn đánh giá cũ vào chính văn mới.
			chapter := tc.chapters[0]
			record, err := s.ChapterRecords.Load(chapter)
			if err != nil {
				t.Fatal(err)
			}
			updated := record.Content + "\nNhân vật chính hành động mới."
			if err := s.Drafts.SaveFinalChapter(chapter, updated); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ChapterRecords.Accept(chapter, record.Origin, updated, record.Facts, record.StyleDelta); err != nil {
				t.Fatal(err)
			}
			if _, err := tool.Execute(t.Context(), args); err != nil {
				t.Fatalf("phát lại cùng đánh giá không được thất bại vì chính văn đổi phiên bản: %v", err)
			}
			if got := load().Basis; !reflect.DeepEqual(got, expected) {
				t.Fatalf("không được ghi ngược phiên bản của đánh giá gốc: got=%+v want=%+v", got, expected)
			}
			state, err := flow.LoadState(s)
			if err != nil || len(state.Progress.PendingRewrites) != 0 || state.ReviewRecheck != nil {
				t.Fatalf("khác biệt phiên bản không được thêm viết lại hay đánh giá lại: state=%+v err=%v", state, err)
			}
			if tc.scope == "arc" && (!state.HasArcReview || state.AggregateRefresh == nil || state.AggregateRefresh.Kind != flow.AggregateArcSummary) {
				t.Fatalf("ảnh chụp phiên bản không đổi ngữ nghĩa định tuyến của đánh giá sẵn có: %+v", state)
			}
		})
	}
}

func TestSaveReviewRejectsSubmittedVersionMetadata(t *testing.T) {
	for _, field := range []string{"basis", "revised_chapters"} {
		t.Run(field, func(t *testing.T) {
			s := setupArcReviewStore(t)
			args, err := json.Marshal(map[string]any{"chapter": 4, "scope": "arc", "verdict": "accept", "summary": "phiên bản giả", field: []domain.ChapterVersion{}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := NewSaveReviewTool(s).Execute(t.Context(), args); !errors.Is(err, errs.ErrToolArgs) {
				t.Fatalf("phiên bản phải do hệ thống thu thập, không để mô hình chỉ định: %v", err)
			}
			if review, err := s.World.LoadReview(4); err != nil || review != nil {
				t.Fatalf("nguồn giả không được ghi đĩa: review=%+v err=%v", review, err)
			}
		})
	}
}

func TestLegacyReviewReplayKeepsMissingBasis(t *testing.T) {
	s := setupArcReviewStore(t)
	args := basisReviewArgs(t, "arc", 4)
	tool := NewSaveReviewTool(s)
	var legacy domain.ReviewEntry
	if err := json.Unmarshal(args, &legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.normalizeReviewEntry(&legacy); err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveReview(legacy); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Dir(), store.ChapterRecordPath(3))); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), args); err != nil {
		t.Fatalf("phát lại đánh giá cũ không được đòi bịa thêm phiên bản: %v", err)
	}
	r, err := s.World.LoadReview(4)
	if err != nil || r.Basis != nil {
		t.Fatalf("đánh giá cũ vẫn phải giữ phiên bản không rõ: r=%+v err=%v", r, err)
	}
}

func TestSaveReviewDoesNotInventBasisOnReadFailure(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		s := setupArcReviewStore(t)
		path := filepath.Join(s.Dir(), store.ChapterRecordPath(3))
		if corrupt {
			if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := NewSaveReviewTool(s).Execute(t.Context(), arcReviewArgs(t, 3)); !errors.Is(err, errs.ErrStoreRead) {
			t.Fatalf("bản ghi thiếu hoặc hỏng không được bịa ảnh chụp: corrupt=%v err=%v", corrupt, err)
		}
		if r, err := s.World.LoadReview(4); err != nil || r != nil {
			t.Fatalf("đọc thất bại không được lưu đánh giá mới không nguồn: r=%+v err=%v", r, err)
		}
		if p, err := s.Progress.Load(); err != nil || len(p.PendingRewrites) != 0 {
			t.Fatalf("đọc thất bại không được sửa hàng viết lại: p=%+v err=%v", p, err)
		}
	}
}
