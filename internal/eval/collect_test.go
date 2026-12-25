package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/stylestat"
	"github.com/voocel/ainovel-cli/internal/tools"
)

func TestCollectReadsStyleUsageAndToolCalls(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	progress := &domain.Progress{
		Phase:             domain.PhaseWriting,
		Flow:              domain.FlowWriting,
		TotalChapters:     5,
		CompletedChapters: []int{3, 1, 5, 2, 4},
	}
	if err := s.Progress.Save(progress); err != nil {
		t.Fatalf("save progress: %v", err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{
		{Chapter: 1, Title: "Chương 1 Nổi gió"},
		{Chapter: 2, Title: "Phá cục"},
		{Chapter: 3, Title: "Chương 3 Nhập cuộc"},
		{Chapter: 4, Title: "Truy hỏi"},
		{Chapter: 5, Title: "Chương 5 Tiếng vọng"},
	}); err != nil {
		t.Fatalf("save outline: %v", err)
	}
	if err := s.Characters.Save([]domain.Character{{Name: "Lâm Mặc", Aliases: []string{"Dược đồng"}}}); err != nil {
		t.Fatalf("save characters: %v", err)
	}
	for ch := 1; ch <= 5; ch++ {
		body := "Không phải gió đã ngừng, mà là tất cả mọi người đều nín thở. Sau một khoảnh khắc im lặng, Lâm Mặc siết chặt túi thuốc."
		text := "# Tiêu đề\n\n" + body
		if ch%2 == 1 {
			text = domain.ChapterText(ch, "Tiêu đề", body)
		}
		if err := s.Drafts.SaveFinalChapter(ch, text); err != nil {
			t.Fatalf("save chapter %d: %v", ch, err)
		}
	}
	if err := s.Usage.Save(domain.UsageState{
		Overall:      domain.AgentUsageTotals{Input: 100, Output: 40, Cost: 0.12},
		MissingUsage: 1,
	}); err != nil {
		t.Fatalf("save usage: %v", err)
	}
	writeSessionLine(t, dir, "meta/sessions/agents/writer-ch01.jsonl", agentcore.Message{
		Role: agentcore.RoleAssistant,
		Content: []agentcore.ContentBlock{
			agentcore.ToolCallBlock(agentcore.ToolCall{Name: "dispatch"}),
			agentcore.ToolCallBlock(agentcore.ToolCall{Name: "novel_context"}),
		},
	})

	col := Collect(dir, nil)
	if len(col.LoadErrors) != 0 {
		t.Fatalf("không được có lỗi đọc: %v", col.LoadErrors)
	}
	if col.Style.Status != "ok" || col.Style.Stats == nil {
		t.Fatalf("stylestat phải tính được, nhận được status=%s stats=%v", col.Style.Status, col.Style.Stats)
	}
	if f := col.Style.Stats.TitleFormats; f == nil || f.WithPrefix != 3 || f.WithoutPrefix != 2 {
		t.Fatalf("tiêu đề bản cuối dùng lẫn lộn phải được phát hiện chính xác: %+v", f)
	}
	if !col.Usage.UsageRecorded || col.Usage.Input != 100 || col.Usage.Output != 40 || col.Usage.CostUSD != 0.12 {
		t.Fatalf("đọc usage không chính xác: %+v", col.Usage)
	}
	if col.ToolCalls != 2 {
		t.Fatalf("tool calls = %d want 2", col.ToolCalls)
	}
}

func TestCollectStyleAgreesWithRuntimeHeadings(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "bản cuối đồng nhất", true: "bản cuối lẫn lộn"}[mixed], func(t *testing.T) {
			s := store.NewStore(t.TempDir())
			if err := s.Init(); err != nil {
				t.Fatal(err)
			}
			var entries []domain.OutlineEntry
			p := &domain.Progress{Phase: domain.PhaseWriting, TotalChapters: 8, CompletedChapters: []int{6, 2, 4, 1, 3, 5}}
			for ch := 1; ch <= 8; ch++ {
				entries = append(entries, domain.OutlineEntry{Chapter: ch, Title: "Chương 9 Tiêu đề kế hoạch chưa dùng"})
				if ch > 6 {
					continue
				}
				body := domain.ChapterText(ch, "Nổi gió", "Đêm buông xuống, anh lên đường tìm người thân mất tích.")
				if mixed && ch%2 == 0 {
					body = "# Nổi gió\n\nĐêm buông xuống, anh lên đường tìm người thân mất tích."
				}
				if err := s.Drafts.SaveFinalChapter(ch, body); err != nil {
					t.Fatal(err)
				}
				facts := domain.ChapterFacts{Title: "Tiêu đề tóm tắt không số chương", Summary: "Nhân vật chính lên đường", KeyEvents: []string{"Xuất phát"}}
				if _, err := s.ChapterRecords.Accept(ch, domain.ChapterOriginGenerated, body, facts, domain.StyleDelta{}); err != nil {
					t.Fatal(err)
				}
				if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: ch, Title: facts.Title, Summary: facts.Summary}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Outline.SaveOutline(entries); err != nil {
				t.Fatal(err)
			}
			if err := s.Progress.Save(p); err != nil {
				t.Fatal(err)
			}
			raw, err := tools.NewContextTool(s, tools.References{}, "default", tools.NewStyleStatsIndex(s)).Execute(t.Context(), json.RawMessage(`{"chapter":7}`))
			if err != nil {
				t.Fatal(err)
			}
			var runtime struct {
				Episodic struct {
					Stats *stylestat.Stats `json:"style_stats"`
				} `json:"episodic_memory"`
			}
			if err := json.Unmarshal(raw, &runtime); err != nil {
				t.Fatal(err)
			}
			offline := Collect(s.Dir(), nil)
			if len(offline.LoadErrors) > 0 || offline.Style.Stats == nil || runtime.Episodic.Stats == nil {
				t.Fatalf("cả hai đường đều phải thống kê đúng các chương đã xong: errors=%v offline=%+v runtime=%+v", offline.LoadErrors, offline.Style, runtime)
			}
			for _, stats := range []*stylestat.Stats{runtime.Episodic.Stats, offline.Style.Stats} {
				if stats.Chapters != 6 {
					t.Fatalf("chương chưa viết không được tính vào thống kê: %+v", stats)
				}
				if mixed {
					if f := stats.TitleFormats; f == nil || f.WithPrefix != 3 || f.WithoutPrefix != 3 {
						t.Fatalf("phải báo theo bản cuối: 3 chương có số chương, 3 chương không: %+v", f)
					}
				} else if stats.TitleFormats != nil {
					t.Fatalf("khi bản cuối đồng nhất không được bị tiêu đề tóm tắt hay kế hoạch gây nhiễu: %+v", stats.TitleFormats)
				}
			}
		})
	}
}

func TestCollectStyleInsufficientSample(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Progress.Save(&domain.Progress{CompletedChapters: []int{1}}); err != nil {
		t.Fatalf("save progress: %v", err)
	}
	if err := s.Drafts.SaveFinalChapter(1, "Chỉ có một chương"); err != nil {
		t.Fatalf("save chapter: %v", err)
	}
	col := Collect(dir, nil)
	if col.Style.Status != "insufficient_sample" {
		t.Fatalf("mẫu một chương phải là insufficient_sample, nhận được %s", col.Style.Status)
	}
}

func TestCollectFailsLoudWhenCompletedChapterMissing(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Progress.Save(&domain.Progress{CompletedChapters: []int{1}}); err != nil {
		t.Fatalf("save progress: %v", err)
	}
	col := Collect(dir, nil)
	if !containsString(col.LoadErrors, "progress đánh dấu đã hoàn thành nhưng bản thảo cuối rỗng") {
		t.Fatalf("thiếu bản thảo cuối phải vào LoadErrors, thực tế %v", col.LoadErrors)
	}
}

func TestChapterTitleDoesNotUsePlannedTitle(t *testing.T) {
	dir := t.TempDir()
	s := store.NewStore(dir)
	if err := s.Outline.SaveLayeredOutline([]domain.VolumeOutline{
		{
			Index: 1,
			Arcs: []domain.ArcOutline{
				{Index: 1}, // arc chưa mở rộng không được làm vị trí chương tiếp theo bị trôi
				{
					Index: 2,
					Chapters: []domain.OutlineEntry{
						{Chapter: 7, Title: "Chương 7 Tiêu đề thật"},
					},
				},
			},
		},
	}); err != nil {
		t.Fatalf("save layered outline: %v", err)
	}

	got := chapterTitle(s, 7, "# Tiêu đề dự phòng từ nội dung\n\nNội dung", func(string, error) {})
	if got != "# Tiêu đề dự phòng từ nội dung" {
		t.Fatalf("phải giữ dòng đầu thực tế của bản cuối, không được đổi sang tiêu đề kế hoạch phân tầng, nhận được %q", got)
	}
	if got := chapterTitle(s, 7, "", func(string, error) {}); got != "" {
		t.Fatalf("khi không có bản cuối hay tiêu đề tóm tắt thì không được dùng đại cương để bịa tiêu đề: %q", got)
	}
}

func TestChapterTitlePrefersFinalHeading(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{{Chapter: 1, Title: "Tiêu đề kế hoạch"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Summaries.SaveSummary(domain.ChapterSummary{Chapter: 1, Title: "Tiêu đề bản cuối"}); err != nil {
		t.Fatal(err)
	}
	got := chapterTitle(s, 1, "# Tiêu đề nội dung\n\nNội dung", func(string, error) {})
	if got != "# Tiêu đề nội dung" {
		t.Fatalf("chapterTitle = %q, want final heading", got)
	}
	if got := chapterTitle(s, 1, " \n\t", func(string, error) {}); got != "Tiêu đề bản cuối" {
		t.Fatalf("không có dòng đầu dùng được thì phải rơi về tiêu đề tóm tắt: %q", got)
	}
}

func TestChapterTitleDoesNotHideCorruptSummary(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), "summaries", "01.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	var loadErrors []string
	title := chapterTitle(s, 1, "# Chương 1 Nổi gió\n\nNội dung", func(name string, err error) {
		if err != nil {
			loadErrors = append(loadErrors, name)
		}
	})
	if title != "# Chương 1 Nổi gió" || !containsString(loadErrors, "summary:1") {
		t.Fatalf("ưu tiên nội dung nhưng lỗi đọc artifact vẫn phải báo lên: title=%q errors=%v", title, loadErrors)
	}
}

func containsString(items []string, sub string) bool {
	for _, item := range items {
		if strings.Contains(item, sub) {
			return true
		}
	}
	return false
}

func writeSessionLine(t *testing.T, root, rel string, msg agentcore.Message) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir session: %v", err)
	}
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal session: %v", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}
}
