package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/voocel/ainovel-cli/internal/host"
)

func TestRenderTopBarShowsVersion(t *testing.T) {
	out := renderTopBar(host.UISnapshot{
		Provider:  "openrouter",
		ModelName: "test-model",
		BookTitle: "Tiểu thuyết thử nghiệm",
	}, 120, "", "v1.2.3")
	if !strings.Contains(out, "ainovel-cli v1.2.3") {
		t.Fatalf("top bar missing version: %q", out)
	}
}

func TestRenderDetailContentShowsSynopsis(t *testing.T) {
	out := ansi.Strip(renderDetailContent(host.UISnapshot{Synopsis: "Cậu bé tìm bình minh trong đêm dài."}, 40))
	if !strings.Contains(out, "Giới thiệu") || !strings.Contains(out, "Cậu bé tìm bình minh trong đêm dài.") {
		t.Fatalf("detail panel missing synopsis: %q", out)
	}
}

func TestSameDetailSnapshotDetectsOutlineStateChanges(t *testing.T) {
	base := host.UISnapshot{Outline: []host.OutlineSnapshot{{Chapter: 1, Title: "Chương một"}}}
	if !sameDetailSnapshot(base, base) {
		t.Fatal("chi tiết giống nhau không được kích hoạt dựng lại")
	}
	changed := base
	changed.InProgressChapter = 1
	if sameDetailSnapshot(base, changed) {
		t.Fatal("trạng thái chương thay đổi phải dựng lại chi tiết")
	}
}

func TestRenderErrorEventKeepsOneLineSummary(t *testing.T) {
	out := ansi.Strip(renderEventLine(host.Event{
		Time:     time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC),
		Category: "ERROR",
		Summary:  "commit_chapter lỗi tham số: " + strings.Repeat("Tần Việt phát hiện manh mối trong tài liệu ", 20),
	}, 60, 0))
	if strings.Contains(out, "\n") {
		t.Fatalf("sự kiện ERROR phải giữ tóm tắt một dòng, got %q", out)
	}
	if !strings.HasSuffix(out, "...") {
		t.Fatalf("tóm tắt ERROR quá rộng phải được TUI cắt, got %q", out)
	}
}

func TestRenderAnswerKeepsFullTextAndAlignsContinuation(t *testing.T) {
	answer := strings.Repeat("Phân tích nội dung cần hiển thị đầy đủ. ", 20) + "\r\n\r\nHãy dùng /reopen để mở tập mới."
	for _, width := range []int{50, 61, 81, 100} {
		ev := host.Event{Time: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC), Category: "ANSWER", Summary: answer}
		out := ansi.Strip(renderEventLine(ev, width, 0))
		lines := strings.Split(out, "\n")
		if len(lines) < 3 {
			t.Fatalf("câu trả lời phải xuống dòng theo chiều rộng: %s", out)
		}
		var recovered strings.Builder
		for i, line := range lines {
			if lipgloss.Width(line) > width {
				t.Fatalf("câu trả lời không được quá rộng: width=%d line=%q", width, line)
			}
			prefix := strings.Repeat(" ", 11)
			if i == 0 {
				prefix = "12:00:00 ✦ "
			}
			if !strings.HasPrefix(line, prefix) {
				t.Fatalf("dòng tiếp của câu trả lời phải canh theo nội dung: %q", line)
			}
			recovered.WriteString(strings.TrimPrefix(line, prefix))
		}
		if strings.Join(strings.Fields(recovered.String()), "") != strings.Join(strings.Fields(answer), "") {
			t.Fatalf("mất nội dung trả lời hoặc hướng dẫn thao tác: %s", out)
		}
		following := host.Event{Time: ev.Time.Add(time.Second), Category: "SYSTEM", Summary: "trạng thái sau"}
		if flow := ansi.Strip(renderEventContent([]host.Event{ev, following}, width, 0)); !strings.HasSuffix(flow, "\n12:00:01 ⚙ trạng thái sau") {
			t.Fatalf("sự kiện sau phải xuống dòng riêng: %s", flow)
		}
	}
}

func TestRenderRunningModelShowsStateAndElapsed(t *testing.T) {
	out := ansi.Strip(renderEventLine(host.Event{
		ID:       "model-1",
		Time:     time.Now().Add(-65 * time.Second),
		Category: "MODEL",
		Summary:  "đang nghĩ",
		Depth:    1,
	}, 60, 0))
	if !strings.Contains(out, "đang nghĩ") || !strings.Contains(out, "(1m5s)") {
		t.Fatalf("phản hồi model đang chạy phải hiện trạng thái và thời gian thực, got %q", out)
	}
}

// Phản hồi model chỉ chiếm một dòng khi chờ: trả về thành công thì rời luồng sự kiện, cập nhật cùng ID sau đó rơi đúng dòng; thất bại thì giữ.
func TestFinishedModelResponseLeavesTheEventStream(t *testing.T) {
	m := Model{eventIndex: map[string]int{}}
	start := time.Now()
	m.applyEventProjection(host.Event{ID: "model-1", Time: start, Category: "MODEL", Summary: "chờ model", Depth: 1})
	m.applyEventProjection(host.Event{ID: "model-1", Time: start, FinishedAt: start.Add(time.Second), Category: "MODEL", Summary: "model phản hồi", Depth: 1})
	m.applyEventProjection(host.Event{ID: "tool-1", Time: start, Category: "TOOL", Summary: "draft_chapter", Depth: 1})
	m.applyEventProjection(host.Event{ID: "model-2", Time: start, Category: "MODEL", Summary: "chờ model", Depth: 1})
	m.applyEventProjection(host.Event{ID: "model-2", Time: start, FinishedAt: start.Add(time.Second), Failed: true, Category: "MODEL", Summary: "model phản hồi lỗi: hết giờ", Depth: 1})
	m.applyEventProjection(host.Event{ID: "tool-1", FinishedAt: start.Add(time.Second), Category: "TOOL"})
	if len(m.events) != 2 || m.events[0].ID != "tool-1" || m.events[0].Running() || m.events[1].ID != "model-2" || !m.events[1].Failed {
		t.Fatalf("events = %+v", m.events)
	}
}

// TestRenderStatusBar giữ hợp đồng thông tin của thanh trạng thái đáy: danh tính model (cửa sổ+suy luận), token phiên,
// chi phí/ngân sách, thư mục sách đều phải có (khẳng định trên văn bản thuần sau khi bóc style).
func TestRenderStatusBar(t *testing.T) {
	out := ansi.Strip(renderStatusBar(host.UISnapshot{
		Provider:           "openrouter",
		ModelName:          "test-model",
		ModelContextWindow: 200000,
		ThinkingLevel:      "medium",
		TotalInputTokens:   1_234_000,
		TotalOutputTokens:  89_300,
		TotalCostUSD:       0.31,
		BudgetLimitUSD:     5,
		TotalSavedUSD:      0.12,
	}, "/tmp/output", 120))
	for _, want := range []string{"test-model(200K,med)", "↑1.2M", "↓89.3k", "$0.31/$5.00", "tiết kiệm $0.12", "./output"} {
		if !strings.Contains(out, want) {
			t.Fatalf("thanh trạng thái thiếu %q: %q", want, out)
		}
	}
}

func TestRenderStatusBarAutoThinkingAndEmpty(t *testing.T) {
	out := ansi.Strip(renderStatusBar(host.UISnapshot{
		ModelName:          "test-model",
		ModelContextWindow: 128000,
	}, "", 120))
	if !strings.Contains(out, "test-model(128K,auto)") {
		t.Fatalf("thiếu chú mức suy luận auto: %q", out)
	}
	if out := ansi.Strip(renderStatusBar(host.UISnapshot{}, "", 120)); out != "READY" {
		t.Fatalf("snapshot rỗng phải lùi về READY, được %q", out)
	}
}

func TestRenderUsageLineSeparatesFullWidthNameAndTokens(t *testing.T) {
	out := renderUsageLine("gpt-5.6-sol", bodyTextColor, 5300, 0, 0.23, 32)
	if !strings.Contains(out, "gpt-5.6-sol 5.3k") {
		t.Fatalf("model name and tokens should have a visible gap: %q", out)
	}
}

func TestTruncateByDisplayWidth(t *testing.T) {
	// CJK thuần cắt theo chiều rộng hiển thị: ngân sách 10 cột = 3 chữ Hán (6 cột) + "..."(3 cột), cắt theo rune sẽ tràn tới 17 cột
	got := truncate("临港市公共算法伦理审计员", 10)
	if w := lipgloss.Width(got); w > 10 {
		t.Errorf("truncate tràn chiều rộng cột: %d > 10 (%q)", w, got)
	}
	if !strings.HasSuffix(got, "...") {
		t.Errorf("cắt khi quá rộng phải kèm dấu ba chấm: %q", got)
	}
	// Hành vi ASCII giống bản cài đặt cũ
	if got := truncate("abcdef", 6); got != "abcdef" {
		t.Errorf("chưa quá rộng thì không được cắt: %q", got)
	}
	if got := truncate("abcdefgh", 6); got != "abc..." {
		t.Errorf("cắt ASCII: got %q want %q", got, "abc...")
	}
}

func TestRenderDetailContentWrapsCJK(t *testing.T) {
	long := "Thẩm Nghiên (nhân vật chính; kiểm toán viên đạo đức thuật toán công cộng của thành phố Lâm Cảng, phụ trách điều tra sự cố đêm bão, kiên trì công lý theo thủ tục)"
	const contentW = 40
	out := renderDetailContent(host.UISnapshot{
		Characters:       []string{long},
		SupportingCount:  1,
		RecentSupporting: []string{long},
		RecentSummaries:  []string{"Chương 6: " + long},
	}, contentW)
	for line := range strings.SplitSeq(out, "\n") {
		if w := lipgloss.Width(line); w > contentW {
			t.Errorf("dòng tràn chiều rộng panel: %d > %d (%q)", w, contentW, line)
		}
	}
	// Mô tả dài phải gập thành nhiều dòng (dòng tiếp thụt treo), không được cắt mất thông tin
	joined := strings.ReplaceAll(strings.ReplaceAll(out, "\n", ""), " ", "")
	if !strings.Contains(joined, "kiêntrìcônglýtheothủtục") {
		t.Errorf("sau khi gập phải giữ đủ mô tả, đầu ra thực tế:\n%s", out)
	}
}
