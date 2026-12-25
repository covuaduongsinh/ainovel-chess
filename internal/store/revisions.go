package store

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain"
)

const pendingRevisionPath = "meta/pending_revision.json"

type RevisionStore struct{ io *IO }

func NewRevisionStore(io *IO) *RevisionStore { return &RevisionStore{io: io} }

func (s *RevisionStore) LoadPending() (*domain.PendingRevision, error) {
	var pending domain.PendingRevision
	if err := s.io.ReadJSON(pendingRevisionPath, &pending); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return &pending, nil
}

func (s *RevisionStore) SavePending(pending domain.PendingRevision) error {
	return s.io.WriteJSON(pendingRevisionPath, pending)
}

func (s *RevisionStore) ClearPending() error {
	return s.io.RemoveFile(pendingRevisionPath)
}

// InvalidateChapterAggregates xoá tạo phẩm do mô hình dẫn xuất có phạm vi đầu vào chứa chương đã sửa.
// Phép chiếu cấp chương do revision.Projector dựng lại riêng.
func (s *Store) InvalidateChapterAggregates(fromChapter int) error {
	if fromChapter <= 0 {
		return fmt.Errorf("from chapter must be > 0")
	}
	volumes, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		return fmt.Errorf("đọc dàn ý phân tầng: %w", err)
	}
	chapter := 1
	arcEnds := make(map[[2]int]int)
	for _, volume := range volumes {
		volumeEnd := chapter - 1
		for _, arc := range volume.Arcs {
			if len(arc.Chapters) == 0 {
				continue
			}
			end := chapter + len(arc.Chapters) - 1
			arcEnds[[2]int{volume.Index, arc.Index}] = end
			if end >= fromChapter {
				if err := s.Summaries.io.RemoveFile(fmt.Sprintf("summaries/arc-v%02da%02d.json", volume.Index, arc.Index)); err != nil {
					return err
				}
				if err := s.Characters.io.RemoveFile(fmt.Sprintf("meta/snapshots/v%02da%02d.json", volume.Index, arc.Index)); err != nil {
					return err
				}
				if err := s.World.io.RemoveFile(ArcStyleRulesPath(volume.Index, arc.Index)); err != nil {
					return err
				}
			}
			chapter = end + 1
			volumeEnd = end
		}
		if volumeEnd >= fromChapter {
			if err := s.Summaries.io.RemoveFile(fmt.Sprintf("summaries/vol-v%02d.json", volume.Index)); err != nil {
				return err
			}
		}
	}
	if style, err := s.World.LoadStyleRules(); err != nil {
		return fmt.Errorf("đọc quy tắc viết: %w", err)
	} else if style != nil {
		end, ok := arcEnds[[2]int{style.Volume, style.Arc}]
		if !ok {
			return fmt.Errorf("quy tắc viết tham chiếu cung không xác định V%dA%d", style.Volume, style.Arc)
		}
		if end >= fromChapter {
			if err := s.World.io.RemoveFile("meta/style_rules.json"); err != nil {
				return err
			}
		}
	}
	return s.invalidateReviewsFrom(fromChapter)
}

// InvalidateRewriteAggregates chỉ vô hiệu tạo phẩm dẫn xuất của cung chứa chương làm lại và tập tương ứng.
// Gọi trước khi ghi đè bản cuối, để phát lại PendingCommit hoàn tất được thao tác vô hiệu bị gián đoạn;
// thẩm định gốc giữ làm kết luận lịch sử, ghi phiên bản sau khi sửa, không vì xoá thẩm định mà khởi động lại vòng làm lại.
func (s *Store) InvalidateRewriteAggregates(version domain.ChapterVersion) error {
	boundary, err := s.Outline.CheckArcBoundary(version.Chapter)
	if err != nil {
		return err
	}
	reviews, err := s.World.LoadReviews()
	if err != nil {
		return err
	}
	for _, review := range reviews {
		covered := false
		switch review.Scope {
		case "chapter":
			covered = review.Chapter == version.Chapter
		case "global":
			covered = version.Chapter <= review.Chapter
		case "arc":
			covered = boundary != nil && review.Chapter == boundary.EndChapter
		}
		if !covered {
			continue
		}
		index := slices.IndexFunc(review.RevisedChapters, func(v domain.ChapterVersion) bool { return v.Chapter == version.Chapter })
		if index >= 0 {
			review.RevisedChapters[index] = version
		} else {
			review.RevisedChapters = append(review.RevisedChapters, version)
			slices.SortFunc(review.RevisedChapters, func(a, b domain.ChapterVersion) int { return a.Chapter - b.Chapter })
		}
		if err := s.World.SaveReview(review); err != nil {
			return err
		}
	}
	if boundary == nil {
		return nil // sách không phân tầng không có tạo phẩm dẫn xuất cung/tập.
	}
	for _, path := range []string{
		fmt.Sprintf("summaries/arc-v%02da%02d.json", boundary.Volume, boundary.Arc),
		fmt.Sprintf("summaries/vol-v%02d.json", boundary.Volume),
		fmt.Sprintf("meta/snapshots/v%02da%02d.json", boundary.Volume, boundary.Arc),
		ArcStyleRulesPath(boundary.Volume, boundary.Arc),
	} {
		if err := s.World.io.RemoveFile(path); err != nil {
			return err
		}
	}
	rules, err := s.World.LoadStyleRules()
	if err != nil {
		return err
	}
	if rules != nil && rules.Volume == boundary.Volume && rules.Arc == boundary.Arc {
		return s.World.io.RemoveFile("meta/style_rules.json")
	}
	return nil
}

func (s *Store) invalidateReviewsFrom(fromChapter int) error {
	entries, err := os.ReadDir(s.World.io.path("reviews"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		rel := "reviews/" + entry.Name()
		data, err := s.World.io.ReadFile(rel)
		if err != nil {
			return err
		}
		var review domain.ReviewEntry
		if err := json.Unmarshal(data, &review); err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		if review.Chapter >= fromChapter {
			if err := s.World.io.RemoveFile(rel); err != nil {
				return err
			}
		}
	}
	return nil
}
