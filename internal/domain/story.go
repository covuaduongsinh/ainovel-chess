package domain

import (
	"fmt"
	"strings"
)

// BookMetadata là thông tin tác phẩm hướng đến độc giả và ấn phẩm.
// Thiết định sáng tác thuộc Foundation, tiến độ chạy thuộc Progress, cả hai đều không chứa dữ liệu này.
type BookMetadata struct {
	Title    string `json:"title"`
	Synopsis string `json:"synopsis"`
}

// Normalized trả về giá trị chuẩn hoá có thể lưu bền và so sánh.
func (b BookMetadata) Normalized() BookMetadata {
	b.Title = strings.TrimSpace(b.Title)
	b.Synopsis = strings.TrimSpace(b.Synopsis)
	return b
}

// Validate kiểm tra các trường bắt buộc của thông tin tác phẩm.
func (b BookMetadata) Validate() error {
	b = b.Normalized()
	if b.Title == "" {
		return fmt.Errorf("book title is required")
	}
	if b.Synopsis == "" {
		return fmt.Errorf("book synopsis is required")
	}
	return nil
}

// OutlineEntry mục dàn ý, tương ứng với một chương.
type OutlineEntry struct {
	Chapter   int      `json:"chapter"`
	Title     string   `json:"title"`
	CoreEvent string   `json:"core_event"`
	Hook      string   `json:"hook"`
	Scenes    []string `json:"scenes"`
}

// Character hồ sơ nhân vật.
type Character struct {
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases,omitempty"` // bí danh/danh hiệu/biệt hiệu (ví dụ "cậu bé vô dụng", "anh Viêm")
	Role        string   `json:"role"`
	Description string   `json:"description"`
	Arc         string   `json:"arc"`
	Traits      []string `json:"traits"`
	Tier        string   `json:"tier,omitempty"` // core / important / secondary / decorative (mặc định important)
}

// VolumeOutline dàn ý cấp tập (chế độ phân lớp truyện dài).
type VolumeOutline struct {
	Index int          `json:"index"`
	Title string       `json:"title"`
	Theme string       `json:"theme"`           // xung đột/chủ đề cốt lõi của tập này
	Final bool         `json:"final,omitempty"` // tập kết: toàn sách khép lại ở tập này (architect tuyên bố khi append_volume)
	Arcs  []ArcOutline `json:"arcs"`
}

// IsExpanded kiểm tra tập đã được mở rộng chưa (có cấu trúc cung).
func (v *VolumeOutline) IsExpanded() bool { return len(v.Arcs) > 0 }

// FinaleVolume trả về số thứ tự tập kết đã tuyên bố, chưa tuyên bố thì trả về 0.
// Sự thật kết thúc = "tập cuối cùng mang cờ Final": sau khi tuyên bố toàn sách vào trạng thái thu tuyến (hoạch định thu tuyến,
// viết xong cấu trúc tập cuối là hoàn tất); nếu sau đó lại thêm tập mới không đánh dấu, tập mới thành tập cuối,
// trạng thái thu tuyến tự nhiên được gỡ, nên không cần công cụ thu hồi, trạng thái luôn suy được từ dữ liệu dàn ý.
func FinaleVolume(volumes []VolumeOutline) int {
	if n := len(volumes); n > 0 && volumes[n-1].Final {
		return volumes[n-1].Index
	}
	return 0
}

// StoryCompass la bàn hướng kết thúc, thay thế danh sách tập khung xương cố định.
// Architect có thể cập nhật ở mỗi ranh giới tập, cho phép hướng câu chuyện tiến hóa theo sáng tác.
type StoryCompass struct {
	EndingDirection string   `json:"ending_direction"`          // hướng kết thúc (mô tả theo chủ đề)
	OpenThreads     []string `json:"open_threads,omitempty"`    // mạch dài còn mở (cần thắt lại mới kết thúc được)
	EstimatedScale  string   `json:"estimated_scale,omitempty"` // quy mô ước tính mờ (ví dụ "dự kiến 4-6 tập")
	LastUpdated     int      `json:"last_updated,omitempty"`    // số chương đã hoàn thành khi cập nhật
}

// ArcOutline dàn ý cấp cung.
type ArcOutline struct {
	Index             int            `json:"index"` // số thứ tự cung trong tập
	Title             string         `json:"title"`
	Goal              string         `json:"goal"`                         // mục tiêu cung (mở - phát triển - chuyển - kết)
	EstimatedChapters int            `json:"estimated_chapters,omitempty"` // số chương ước tính của cung khung xương (xóa về 0 sau khi mở rộng)
	Chapters          []OutlineEntry `json:"chapters"`
}

// IsExpanded kiểm tra cung đã được mở rộng chưa (có chương chi tiết).
func (a *ArcOutline) IsExpanded() bool { return len(a.Chapters) > 0 }

// ArcExpansion là bản hoạch định đầy đủ của Architect cho một cung chưa viết tại ranh giới cấu trúc.
// Title/Goal không phải bản sao máy móc của khung xương: mô hình có thể dựa trên chính văn đã hoàn thành để sửa kế hoạch chưa diễn ra.
type ArcExpansion struct {
	Title    string         `json:"title"`
	Goal     string         `json:"goal"`
	Chapters []OutlineEntry `json:"chapters"`
}

// EstimatedChapterCapacity tính ước lượng sức chứa nội bộ của dàn ý phân lớp: cung đã mở rộng theo số chương thực,
// cung khung xương theo EstimatedChapters. Nó chỉ dùng cho chiến lược ngữ cảnh, không phải tổng số chương toàn sách;
// chương đã chi tiết hoá và viết được luôn đến từ FlattenOutline, cấm phơi giá trị này cho người dùng hay mô hình.
func EstimatedChapterCapacity(volumes []VolumeOutline) int {
	n := 0
	for _, v := range volumes {
		for _, a := range v.Arcs {
			if a.IsExpanded() {
				n += len(a.Chapters)
			} else {
				n += a.EstimatedChapters
			}
		}
	}
	return n
}

// FlattenOutline trải phẳng dàn ý phân lớp thành danh sách chương phẳng, giữ số chương toàn cục liên tục.
func FlattenOutline(volumes []VolumeOutline) []OutlineEntry {
	var result []OutlineEntry
	ch := 1
	for _, v := range volumes {
		for _, a := range v.Arcs {
			for _, e := range a.Chapters {
				e.Chapter = ch
				result = append(result, e)
				ch++
			}
		}
	}
	return result
}

// WorldRule mục quy tắc thế giới.
type WorldRule struct {
	Category string `json:"category"` // magic / technology / geography / society / other
	Rule     string `json:"rule"`     // mô tả quy tắc
	Boundary string `json:"boundary"` // ranh giới không được vi phạm
}
