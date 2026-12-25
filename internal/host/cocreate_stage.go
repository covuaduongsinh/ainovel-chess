package host

import (
	"fmt"
	"strings"

	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/utils"
)

// buildStoryStateSummary tổng hợp một đoạn tóm tắt súc tích về hiện trạng câu chuyện, để trợ lý đồng sáng tác giai đoạn hiểu "đã viết được gì".
// Dùng lại điểm truy cập store, chỉ lấy các sự thật cấp cao cần thiết cho lên kế hoạch hướng đi (tiến độ / la bàn / tập gần nhất / nhân vật chính / phục bút đang mở);
// không kéo chính văn, không cấp toàn bộ JSON của novel_context — đồng sáng tác là hội thoại, cần tổng quan đọc được, không phải ngữ cảnh viết.
// Mục nào thiếu thì bỏ qua (best-effort), trả về chuỗi rỗng nghĩa là chưa có tiến độ nào khả dụng.
func buildStoryStateSummary(s *store.Store) string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	var warnings []string
	warn := func(scope string, err error) {
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("đọc %s thất bại: %v", scope, err))
		}
	}

	if book, err := s.Book.Load(); book != nil {
		fmt.Fprintf(&b, "- Tên sách：《%s》\n", book.Title)
	} else {
		warn("book", err)
	}

	if progress, err := s.Progress.Load(); progress != nil {
		fmt.Fprintf(&b, "- Tiến độ：đã hoàn thành %d chương", len(progress.CompletedChapters))
		if progress.Layered {
			outline, outlineErr := s.Outline.LoadOutline()
			if outlineErr != nil {
				warn("outline", outlineErr)
			} else if len(outline) > 0 {
				fmt.Fprintf(&b, " / hiện đã chi tiết hóa %d chương（về sau hoạch định động theo cung）", len(outline))
			}
		} else if progress.TotalChapters > 0 {
			fmt.Fprintf(&b, " / kế hoạch %d chương", progress.TotalChapters)
		}
		fmt.Fprintf(&b, "，khoảng %d chữ，chương tiếp theo là chương %d\n", progress.TotalWordCount, progress.NextChapter())
		if progress.Layered && progress.CurrentVolume > 0 {
			fmt.Fprintf(&b, "- Vị trí hiện tại：Tập %d Cung %d\n", progress.CurrentVolume, progress.CurrentArc)
		}
	} else {
		warn("progress", err)
	}

	if compass, err := s.Outline.LoadCompass(); compass != nil {
		if dir := strings.TrimSpace(compass.EndingDirection); dir != "" {
			fmt.Fprintf(&b, "- Hướng kết thúc：%s\n", dir)
		}
		if compass.EstimatedScale != "" {
			fmt.Fprintf(&b, "- Quy mô ước tính：%s\n", compass.EstimatedScale)
		}
		if len(compass.OpenThreads) > 0 {
			fmt.Fprintf(&b, "- Mạch dài đang mở：%s\n", strings.Join(compass.OpenThreads, "；"))
		}
	} else {
		warn("story_compass", err)
	}

	// Tóm tắt tập gần nhất, để trợ lý biết câu chuyện vừa đi đến đâu
	if vols, err := s.Summaries.LoadAllVolumeSummaries(); len(vols) > 0 {
		last := vols[len(vols)-1]
		fmt.Fprintf(&b, "- Gần đây《%s》：%s\n", last.Title, utils.TruncateRunes(last.Summary, 200))
	} else {
		warn("volume_summaries", err)
	}

	// Nhân vật chính (core/important), tối đa 8 người
	if chars, err := s.Characters.Load(); len(chars) > 0 {
		var names []string
		for _, c := range chars {
			if c.Tier == "secondary" || c.Tier == "decorative" {
				continue
			}
			line := c.Name
			if role := strings.TrimSpace(c.Role); role != "" {
				line += "（" + role + "）"
			}
			names = append(names, line)
			if len(names) >= 8 {
				break
			}
		}
		if len(names) > 0 {
			fmt.Fprintf(&b, "- Nhân vật chính：%s\n", strings.Join(names, "、"))
		}
	} else {
		warn("characters", err)
	}

	// Phục bút chưa thu, tối đa 6 mục
	if fs, err := s.World.LoadActiveForeshadow(); len(fs) > 0 {
		var items []string
		for _, f := range fs {
			items = append(items, utils.TruncateRunes(f.Description, 40))
			if len(items) >= 6 {
				break
			}
		}
		fmt.Fprintf(&b, "- Phục bút chưa thu：%s\n", strings.Join(items, "；"))
	} else {
		warn("foreshadow", err)
	}

	if len(warnings) > 0 {
		fmt.Fprintf(&b, "- Cảnh báo dữ liệu：%s\n", strings.Join(warnings, "；"))
	}

	return strings.TrimSpace(b.String())
}

// stageSystemPrompt tổng hợp system prompt đầy đủ cho đồng sáng tác giai đoạn: prompt giai đoạn + tóm tắt trạng thái câu chuyện hiện tại.
// Tóm tắt được gắn vào cuối như phụ lục dữ liệu (ngăn cách bằng đường kẻ với quy chuẩn định dạng), tương ứng với hướng dẫn "xem tiến độ ở dưới" trong prompt.
func stageSystemPrompt(s *store.Store) string {
	prompt := stageCoCreateSystemPrompt
	if summary := buildStoryStateSummary(s); summary != "" {
		prompt += "\n\n---\n## Trạng thái câu chuyện hiện tại\n（Dưới đây là tóm tắt khách quan nội dung đã viết, để bạn tham chiếu khi lên kế hoạch tiếp theo, không sao chép nguyên văn vào <draft>）\n" + summary
	}
	return prompt
}
