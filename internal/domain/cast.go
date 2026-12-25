package domain

import (
	"slices"
	"strings"
)

// CastEntry là thông tin nhân vật phụ được chiếu từ các bản ghi tiếp nhận chương.
//
// Tách rời khỏi Character (characters.json, hồ sơ cốt lõi do Architect duy trì):
//   - CastEntry được tính xác định từ ChapterRecord, ghi lại "nhân vật phụ có tên đã xuất hiện"
//   - Character được Architect thiết kế rõ ràng, ghi lại cung nhân cách/đặc điểm/tier của nhân vật chính và nhân vật phụ quan trọng
//
// Khi trùng tên thì Character là chuẩn, tránh trùng lặp.
type CastEntry struct {
	Name             string `json:"name"`
	BriefRole        string `json:"brief_role,omitempty"` // định vị một câu (Writer điền lần đầu xuất hiện, có thể bổ sung sau; không bị ghi đè)
	FirstSeenChapter int    `json:"first_seen_chapter"`
	LastSeenChapter  int    `json:"last_seen_chapter"`
	// AppearanceCount dẫn xuất từ len(AppearanceChapters).
	AppearanceCount    int   `json:"appearance_count"`
	AppearanceChapters []int `json:"appearance_chapters"`
}

// CastIntro là khai báo giới thiệu của Writer về nhân vật mới xuất hiện khi commit_chapter.
// Phép chiếu dùng phần giới thiệu không rỗng sớm nhất của nhân vật đó.
type CastIntro struct {
	Name      string `json:"name"`
	BriefRole string `json:"brief_role"`
}

// ProjectCast dựng lại góc nhìn nhân vật phụ từ các bản ghi tiếp nhận. Thứ tự đầu vào của records không ảnh hưởng kết quả.
func ProjectCast(records []ChapterRecord, characters []Character) []CastEntry {
	records = slices.Clone(records)
	slices.SortFunc(records, func(a, b ChapterRecord) int { return a.Chapter - b.Chapter })

	core := make(map[string]bool)
	for _, character := range characters {
		core[character.Name] = true
		for _, alias := range character.Aliases {
			core[alias] = true
		}
	}

	entries := make(map[string]*CastEntry)
	for _, record := range records {
		intros := make(map[string]string)
		for _, intro := range record.Facts.CastIntros {
			intros[intro.Name] = intro.BriefRole
		}
		seen := make(map[string]bool)
		for _, name := range record.Facts.Characters {
			if name == "" || core[name] || seen[name] {
				continue
			}
			seen[name] = true
			entry := entries[name]
			if entry == nil {
				entry = &CastEntry{Name: name, BriefRole: intros[name], FirstSeenChapter: record.Chapter}
				entries[name] = entry
			} else if entry.BriefRole == "" {
				entry.BriefRole = intros[name]
			}
			entry.LastSeenChapter = record.Chapter
			entry.AppearanceChapters = append(entry.AppearanceChapters, record.Chapter)
			entry.AppearanceCount = len(entry.AppearanceChapters)
		}
	}

	out := make([]CastEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, *entry)
	}
	slices.SortFunc(out, func(a, b CastEntry) int {
		if a.FirstSeenChapter != b.FirstSeenChapter {
			return a.FirstSeenChapter - b.FirstSeenChapter
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// RecentCast trả về limit nhân vật phụ hoạt động gần đây nhất, không sửa đầu vào.
func RecentCast(entries []CastEntry, limit int) []CastEntry {
	if limit <= 0 {
		return nil
	}
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b CastEntry) int {
		if a.LastSeenChapter != b.LastSeenChapter {
			return b.LastSeenChapter - a.LastSeenChapter
		}
		if a.AppearanceCount != b.AppearanceCount {
			return b.AppearanceCount - a.AppearanceCount
		}
		return strings.Compare(a.Name, b.Name)
	})
	return entries[:min(limit, len(entries))]
}
