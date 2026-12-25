package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/voocel/ainovel-cli/internal/host/imp"
)

// TestImportHistoryCoalescesRetryLines giữ cơ chế cập nhật tại chỗ của dòng thử lại: sự kiện liền nhau cùng Key chỉ chiếm một dòng
// ("lần thứ N" nhảy trên một dòng), bị dòng tiến độ thường chen giữa thì xuống dòng mới, giữ thứ tự thời gian.
func TestImportHistoryCoalescesRetryLines(t *testing.T) {
	s := newImportState(1, "book.txt", 100, 40, nil)
	base := len(s.history)
	retry := func(msg string) imp.Event {
		return imp.Event{Time: time.Now(), Stage: imp.StageSegmenting, Message: msg, Level: "warn", Key: "retry:segmenting"}
	}
	s.appendEvent(retry("thử lại sau 1s (lần 1)"), 80)
	s.appendEvent(retry("thử lại sau 2s (lần 2)"), 80)
	s.appendEvent(retry("thử lại sau 4s (lần 3)"), 80)
	if got := len(s.history) - base; got != 1 {
		t.Fatalf("thử lại liền nhau cùng Key phải gộp thành 1 dòng, được %d", got)
	}
	if last := s.history[len(s.history)-1]; last.message != "thử lại sau 4s (lần 3)" {
		t.Fatalf("dòng gộp phải cập nhật thành thông điệp mới nhất, được %q", last.message)
	}
	// Sau khi dòng tiến độ thường chen giữa, lần thử lại mới xuống dòng riêng.
	s.appendEvent(imp.Event{Time: time.Now(), Stage: imp.StageAnalyzing, Message: "Phân tích lô liên tục từ chương 1..."}, 80)
	s.appendEvent(retry("thử lại sau 1s (lần 1)"), 80)
	if got := len(s.history) - base; got != 3 {
		t.Fatalf("sau khi bị chen giữa, thử lại phải xuống dòng mới, tổng 3 dòng, được %d", got)
	}
}

// TestRenderImportLineWrapsWithoutClipping giữ chi tiết lỗi hiện đầy đủ: nội dung xuống dòng theo chiều rộng còn lại
// sau tiền tố, dòng tiếp canh thẳng, không dòng nào vượt contentW — viewport cắt cứng dòng quá rộng,
// mà trạng thái HTTP/provider/model trong lỗi chính là căn cứ tra lỗi, cắt mất thì báo lỗi vô ích.
func TestRenderImportLineWrapsWithoutClipping(t *testing.T) {
	ln := importLine{
		at:      time.Now(),
		stage:   imp.StageSegmenting,
		message: "Khoảng cắt L1..L171",
		err: errors.New("imp: gọi model thất bại (tham số yêu cầu không hợp lệ, HTTP 400, openrouter, deepseek/deepseek-chat): " +
			"Provider returned error: invalid request payload with a very long gateway message tail"),
	}
	const contentW = 80
	out := renderImportLine(ln, contentW, time.Now())
	// Xuống dòng có thể ngắt ở ký tự bất kỳ, bỏ khoảng trắng rồi so sánh, chỉ kiểm nội dung không mất chữ nào.
	norm := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' {
				return -1
			}
			return r
		}, s)
	}
	for _, want := range []string{"HTTP 400", "openrouter", "gateway message tail"} {
		if !strings.Contains(norm(out), norm(want)) {
			t.Fatalf("nội dung dòng thiếu %q: %q", want, out)
		}
	}
	for i, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > contentW {
			t.Fatalf("dòng %d rộng %d vượt %d, sẽ bị viewport cắt: %q", i, w, contentW, line)
		}
	}
	// Terminal hẹp: tiền tố (thời gian+biểu tượng+tên giai đoạn dài) có thể chiếm quá nửa dòng, nội dung phải xuống dòng riêng chứ không ép theo sàn gây quá rộng.
	ln.stage = imp.StageAwaitingConfirmation
	const narrowW = 40
	for i, line := range strings.Split(renderImportLine(ln, narrowW, time.Now()), "\n") {
		if w := lipgloss.Width(line); w > narrowW {
			t.Fatalf("terminal hẹp dòng %d rộng %d vượt %d: %q", i, w, narrowW, line)
		}
	}
}

// TestRenderImportLineMultilineBlock giữ cách dàn thông điệp nhiều dòng (bản xem trước cắt chương): dòng tiếp thụt nhẹ
// cả khối (2 cột), không được canh theo chiều rộng tiền tố — tiền tố 40+ cột sẽ dồn cả danh sách chương sang nửa phải panel, nửa trái trống.
func TestRenderImportLineMultilineBlock(t *testing.T) {
	ln := importLine{
		at:      time.Now(),
		stage:   imp.StageAwaitingConfirmation,
		current: 157, total: 157,
		message: "Đã cắt 157 chương, hãy kiểm tra:\n  Chương 1 Dẫn nhập\n  Chương 2 Tôi cố ý\n",
	}
	const contentW = 100
	out := strings.Split(renderImportLine(ln, contentW, time.Now()), "\n")
	if len(out) != 3 {
		t.Fatalf("phải gồm dòng tiền tố + 2 dòng nội dung, được %d dòng: %q", len(out), out)
	}
	for i, line := range out[1:] {
		if w := lipgloss.Width(line); w > contentW {
			t.Fatalf("dòng %d quá rộng %d: %q", i+1, w, line)
		}
		if strings.HasPrefix(line, strings.Repeat(" ", 20)) {
			t.Fatalf("dòng tiếp của khối nhiều dòng không được canh theo chiều rộng tiền tố: %q", line)
		}
		if !strings.HasPrefix(line, "  ") {
			t.Fatalf("dòng tiếp của khối nhiều dòng phải thụt nhẹ 2 cột: %q", line)
		}
	}
}

// TestWrapTextResetsAtNewlines giữ việc xuống dòng của thông điệp nhiều dòng: tại '\n' phải đặt lại bộ đếm chiều rộng, nếu không chỉ cần
// một dòng kích ngắt là mọi dòng sau đều bị hiểu nhầm là quá rộng và bị chèn xuống dòng giả+thụt, cả bản xem trước bị vỡ.
func TestWrapTextResetsAtNewlines(t *testing.T) {
	in := strings.Repeat("宽", 30) + "\n短行一\n短行二"
	out := wrapText(in, 20)
	for i, l := range strings.Split(out, "\n") {
		if w := lipgloss.Width(l); w > 20 {
			t.Fatalf("dòng %d rộng %d vượt 20: %q", i, w, l)
		}
	}
	if !strings.Contains(out, "\n短行一\n短行二") {
		t.Fatalf("các dòng ngắn vốn có không được bị vỡ: %q", out)
	}
}

// TestImportEscResumeGate giữ điểm đáp của Esc ở panel nhập: nhập khởi phát từ trang chào thành công, đóng panel
// phải chạy bù một lần khôi phục (Resume của bootstrap chỉ chạy lúc khởi động), nếu không người dùng kẹt ở trang chào không có
// lối viết tiếp; trạng thái kết thúc lỗi và trường hợp ở bàn làm việc chỉ đóng panel; đang chạy thì Esc vẫn là hủy chứ không đóng.
func TestImportEscResumeGate(t *testing.T) {
	esc := tea.KeyMsg{Type: tea.KeyEsc}
	// tea.Batch chạy xong trả BatchMsg (lệnh con không được thực thi), nhờ đó phân biệt "focus+khôi phục" với chỉ focus.
	isBatch := func(cmd tea.Cmd) bool {
		_, ok := cmd().(tea.BatchMsg)
		return ok
	}
	newM := func(mode appMode, st *importState) Model {
		return Model{mode: mode, importer: st, textarea: textarea.New()}
	}

	m := newM(modeNew, &importState{done: true, stage: imp.StageDone})
	next, cmd := m.handleImportKey(esc)
	if next.(Model).importer != nil {
		t.Fatal("Esc ở trạng thái kết thúc phải đóng panel")
	}
	if !isBatch(cmd) {
		t.Fatal("nhập từ trang chào thành công, đóng panel phải kèm lệnh khôi phục")
	}

	m = newM(modeNew, &importState{done: true, stage: imp.StageError, err: errors.New("boom")})
	if _, cmd := m.handleImportKey(esc); isBatch(cmd) {
		t.Fatal("trạng thái kết thúc lỗi không được kích hoạt khôi phục (sách có thể chưa nhập được)")
	}

	m = newM(modeRunning, &importState{done: true, stage: imp.StageDone})
	if _, cmd := m.handleImportKey(esc); isBatch(cmd) {
		t.Fatal("bàn làm việc có cổng riêng, không được kích hoạt khôi phục lặp lại")
	}

	canceled := false
	m = newM(modeNew, &importState{cancel: func() { canceled = true }})
	next, _ = m.handleImportKey(esc)
	if !canceled || next.(Model).importer == nil {
		t.Fatal("Esc khi đang chạy phải hủy nhập và giữ panel chờ runner thu dọn")
	}
}

// TestRetryCountdown giữ hợp đồng render đếm ngược (panel sự kiện và panel nhập dùng chung):
// chưa đặt hạn hoặc đã tới thì trả rỗng (yêu cầu đang trên đường); thời gian còn lại làm tròn lên giây, giảm từng giây và không xuất hiện 0s.
func TestRetryCountdown(t *testing.T) {
	now := time.Now()
	if got := retryCountdown(time.Time{}, now); got != "" {
		t.Fatalf("hạn bằng zero phải trả rỗng, được %q", got)
	}
	if got := retryCountdown(now.Add(-time.Second), now); got != "" {
		t.Fatalf("đã tới hạn phải trả rỗng, được %q", got)
	}
	if got := retryCountdown(now.Add(7500*time.Millisecond), now); got != "thử lại sau 8s" {
		t.Fatalf("7.5s phải làm tròn lên 8s, được %q", got)
	}
	if got := retryCountdown(now.Add(300*time.Millisecond), now); got != "thử lại sau 1s" {
		t.Fatalf("chưa tới 1s phải hiện 1s, được %q", got)
	}
}

// TestParseImportArgsGuide giữ việc phân tích --guide: hướng dẫn tự nhiên được chứa khoảng trắng (các token sau đó gộp hết vào),
// kết hợp được với tùy chọn khác (đặt cuối), nội dung rỗng thì báo lỗi.
func TestParseImportArgsGuide(t *testing.T) {
	opts, err := parseImportArgs([]string{"--guide=Màn chuyển X", "cũng là", "chương riêng"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Guidance != "Màn chuyển X cũng là chương riêng" {
		t.Fatalf("hướng dẫn chứa khoảng trắng phải gộp nguyên, được %q", opts.Guidance)
	}
	opts, err = parseImportArgs([]string{"book.txt", "--yes", "--guide=Gộp lời tựa vào chương một"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.AutoConfirm || opts.SourcePath != "book.txt" || opts.Guidance != "Gộp lời tựa vào chương một" {
		t.Fatalf("phân tích khi kết hợp tùy chọn khác không khớp: %+v", opts)
	}
	if _, err := parseImportArgs([]string{"--guide="}); err == nil {
		t.Fatal("--guide rỗng phải báo lỗi")
	}
}
