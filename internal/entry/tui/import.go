package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/voocel/ainovel-cli/internal/host"
	"github.com/voocel/ainovel-cli/internal/host/imp"
)

// importState là trạng thái modal trong quá trình chạy lệnh /import.
//
// Modal được tạo khi bắt đầu nhập, theo dõi luồng sự kiện; sau khi hoàn thành hoặc lỗi vẫn hiển thị trên màn hình chờ người dùng nhấn Esc để đóng.
// Esc trong khi đang chạy kích hoạt hủy (ctx.Cancel), giao cho runner kết thúc tại điểm sự kiện tiếp theo.
type importState struct {
	reqID      int
	source     string
	stage      imp.Stage
	current    int
	total      int
	startedAt  time.Time
	finishedAt time.Time
	history    []importLine
	totalLines int // số dòng log tích lũy (vẫn đếm tiếp sau khi history đạt importHistoryMax)
	err        error
	done       bool // trạng thái kết thúc (hoàn thành/lỗi)
	paused     bool // pipeline dừng ở điểm chờ, kênh sự kiện đã đóng: panel đóng được, chưa phải trạng thái kết thúc
	frame      int  // frame đồng bộ animation chính: ngôi sao đuôi và đếm ngược tính lại theo từng tick
	cancel     context.CancelFunc
	viewport   viewport.Model
}

type importLine struct {
	at      time.Time
	stage   imp.Stage
	current int
	total   int
	message string
	level   string    // "warn" cảnh báo thử lại/lùi chờ
	key     string    // khác rỗng thì các dòng liền nhau cùng key cập nhật tại chỗ (khớp cơ chế ID của panel sự kiện)
	retryAt time.Time // khác zero = mốc thử lại kế tiếp, lúc render tính số giây còn lại để đếm ngược
	err     error

	rendered  string // kết quả render đã cache theo renderedW; lịch sử có thể tới hàng nghìn dòng, dàn lại toàn bộ mỗi tick sẽ treo panel
	renderedW int
}

// importHistoryMax là trần số dòng log giữ trong bộ nhớ của panel: sách cả nghìn chương hiển thị và phát hành từng chương
// sẽ tăng không giới hạn, vừa tốn bộ nhớ vừa làm chậm render. Tệp log (logs/import.log) luôn giữ bản chép đầy đủ.
const importHistoryMax = 1000

func newImportState(reqID int, source string, width, height int, cancel context.CancelFunc) *importState {
	boxW, boxH := reportModalSize(width, height)
	contentW := paddedModalContentWidth(boxW)
	vp := viewport.New(contentW, boxH-4)
	s := &importState{
		reqID:     reqID,
		source:    source,
		startedAt: time.Now(),
		stage:     imp.StageIngesting,
		cancel:    cancel,
		viewport:  vp,
	}
	s.refresh(contentW)
	return s
}

func (s *importState) appendEvent(ev imp.Event, contentW int) {
	s.stage = ev.Stage
	s.current = ev.Current
	s.total = ev.Total
	if ev.Err != nil {
		s.err = ev.Err
	}
	line := importLine{
		at: ev.Time, stage: ev.Stage, current: ev.Current, total: ev.Total,
		message: ev.Message, level: ev.Level, key: ev.Key, retryAt: ev.RetryAt, err: ev.Err,
	}
	// Cùng Key và liền kề → cập nhật tại chỗ (7 lần lùi chờ nhảy trên một dòng); bị dòng tiến độ khác chen giữa thì xuống dòng mới, giữ thứ tự thời gian.
	if ev.Key != "" && len(s.history) > 0 && s.history[len(s.history)-1].key == ev.Key {
		s.history[len(s.history)-1] = line
	} else {
		s.totalLines++
		s.history = append(s.history, line)
		if len(s.history) > importHistoryMax {
			s.history = append(s.history[:0], s.history[len(s.history)-importHistoryMax:]...)
		}
	}
	if ev.Stage == imp.StageDone || ev.Stage == imp.StageError {
		s.done = true
		s.finishedAt = ev.Time
	}
	s.refresh(contentW)
}

func (s *importState) refresh(contentW int) {
	titleStyle := lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	dimStyle := lipgloss.NewStyle().Foreground(colorDim)
	mutedStyle := lipgloss.NewStyle().Foreground(colorMuted)
	okStyle := lipgloss.NewStyle().Foreground(colorSuccess)
	errStyle := lipgloss.NewStyle().Foreground(colorError)
	stageStyle := lipgloss.NewStyle().Foreground(colorAccent2)

	var b strings.Builder
	b.WriteString(titleStyle.Render("Nhập tiểu thuyết ngoại"))
	b.WriteString("\n\n")
	b.WriteString(dimStyle.Render("Tệp nguồn "))
	b.WriteString(s.source)
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("Bắt đầu "))
	b.WriteString(formatReportTime(s.startedAt))
	if !s.finishedAt.IsZero() {
		b.WriteString(dimStyle.Render("  Hoàn thành "))
		b.WriteString(formatReportTime(s.finishedAt))
	}
	b.WriteString("\n\n")

	// Dòng giai đoạn hiện tại
	b.WriteString(mutedStyle.Render("Giai đoạn "))
	b.WriteString(stageStyle.Render(string(s.stage)))
	if s.total > 0 {
		b.WriteString(mutedStyle.Render("  Tiến độ "))
		if s.current > 0 {
			b.WriteString(fmt.Sprintf("%d/%d", s.current, s.total))
		} else {
			b.WriteString(fmt.Sprintf("0/%d", s.total))
		}
	}
	b.WriteString("\n\n")

	// Nhật ký lịch sử. Mỗi dòng một cột biểu tượng ngữ nghĩa (khớp hình thái panel sự kiện):
	// ✗ đỏ=thất bại · ↻ cam=lùi rồi thử lại/hỏi lại khi kiểm tra (cùng khóa thì nhảy tại chỗ) · ✓ xanh=hoàn thành · · xám=tiến độ thường.
	b.WriteString(titleStyle.Render("Nhật ký quy trình"))
	b.WriteString(" ")
	if s.totalLines > len(s.history) {
		b.WriteString(dimStyle.Render(fmt.Sprintf("(%d mục, chỉ hiện %d mục gần nhất, bản đầy đủ xem logs/import.log)", s.totalLines, len(s.history))))
	} else {
		b.WriteString(dimStyle.Render(fmt.Sprintf("(%d mục)", s.totalLines)))
	}
	b.WriteString("\n")
	now := time.Now()
	for i := range s.history {
		ln := &s.history[i]
		// Dòng đã chốt cache kết quả render theo chiều rộng: refresh chạy mỗi tick animation, dàn lại toàn bộ lịch sử hàng nghìn dòng
		// (wrapText + tô màu từng dòng) tốn chi phí bậc hai, giai đoạn publish sẽ giật thấy rõ.
		// Chỉ dòng còn đang đếm ngược mới cần tính lại mỗi tick (quá hạn tính thêm 2s để xóa huy hiệu).
		live := !ln.retryAt.IsZero() && now.Before(ln.retryAt.Add(2*time.Second))
		if ln.rendered == "" || ln.renderedW != contentW || live {
			ln.rendered = renderImportLine(*ln, contentW, now)
			ln.renderedW = contentW
		}
		b.WriteString("\n")
		b.WriteString(ln.rendered)
	}

	running := !s.done && !s.paused
	if running {
		// Con trỏ đuôi: một ngôi sao như panel stream nằm dưới dòng log cuối, nhảy theo từng frame animation chính,
		// hô ứng với dòng chỉ báo "đang chạy" phía trên — nhờ nó ở đuôi log, lúc lùi chờ vẫn thấy ngay pipeline còn sống.
		b.WriteString("\n\n")
		b.WriteString(lipgloss.NewStyle().Foreground(colorAccent).Bold(true).
			Render(streamCursorFrames[s.frame%len(streamCursorFrames)]))
	}

	// Gợi ý kết thúc
	b.WriteString("\n\n")
	switch {
	case s.err != nil:
		b.WriteString(errStyle.Render("Nhập thất bại"))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("Esc đóng panel"))
	case s.paused && s.stage == imp.StageAwaitingConfirmation:
		b.WriteString(okStyle.Render("Cắt chương xong, chờ bạn kiểm tra"))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("y xác nhận cách cắt và tiếp tục; cần chỉnh thì Esc rồi dùng /import --guide=<mô tả bằng ngôn ngữ tự nhiên>; Esc đóng panel"))
	case s.paused:
		// Pipeline dừng ở điểm chờ phân xử, kênh đã đóng: làm theo gợi ý trong panel rồi Esc đóng.
		b.WriteString(okStyle.Render("Việc nhập đã tạm dừng, chờ thao tác của bạn"))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("Tiếp tục theo gợi ý ở trên (như /import --story=open|closed); Esc đóng panel"))
	case s.done:
		b.WriteString(okStyle.Render("Nhập hoàn thành, Foundation và các chương đã sẵn sàng"))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("Esc đóng panel và nối vào cổng viết tiếp (engine dừng ở ranh giới chương kế, chờ bạn duyệt cho qua)"))
	default:
		b.WriteString(dimStyle.Render("Esc hủy nhập"))
	}

	// Chỉ bám đuôi khi người dùng đang ở đáy: refresh giờ chạy mỗi tick (animation/đếm ngược),
	// GotoBottom vô điều kiện sẽ kéo người đang cuộn lên xem về đáy mỗi 350ms.
	atBottom := s.viewport.AtBottom()
	s.viewport.SetContent(b.String())
	if running && atBottom {
		s.viewport.GotoBottom()
	}
}

// renderImportLine render một dòng log quy trình: dấu thời gian + cột biểu tượng ngữ nghĩa + giai đoạn (+ tiến độ) + nội dung.
// Nội dung xuống dòng theo chiều rộng còn lại sau tiền tố, dòng tiếp canh theo đầu nội dung; quá rộng chỉ xuống dòng, tuyệt đối không cắt —
// viewport cắt cứng dòng quá rộng, mà trạng thái HTTP/provider/model trong lỗi chính là căn cứ tra lỗi, cắt mất thì báo lỗi vô ích.
func renderImportLine(ln importLine, contentW int, now time.Time) string {
	dimStyle := lipgloss.NewStyle().Foreground(colorDim)
	mutedStyle := lipgloss.NewStyle().Foreground(colorMuted)
	okStyle := lipgloss.NewStyle().Foreground(colorSuccess)
	errStyle := lipgloss.NewStyle().Foreground(colorError)
	warnStyle := lipgloss.NewStyle().Foreground(colorReview)
	stageStyle := lipgloss.NewStyle().Foreground(colorAccent2)

	var p strings.Builder
	p.WriteString(dimStyle.Render(ln.at.Format("15:04:05")))
	p.WriteString(" ")
	switch {
	case ln.err != nil:
		p.WriteString(errStyle.Bold(true).Render("✗"))
	case ln.level == "warn":
		p.WriteString(warnStyle.Bold(true).Render("↻"))
	case ln.stage == imp.StageDone:
		p.WriteString(okStyle.Bold(true).Render("✓"))
	default:
		p.WriteString(dimStyle.Render("·"))
	}
	p.WriteString(" ")
	p.WriteString(stageStyle.Render(string(ln.stage)))
	if ln.total > 0 && ln.current > 0 {
		p.WriteString(mutedStyle.Render(fmt.Sprintf(" %d/%d", ln.current, ln.total)))
	}
	p.WriteString(" ")
	prefix := p.String()

	var text string
	style := lipgloss.NewStyle()
	switch {
	case ln.err != nil:
		text = ln.message + " — " + ln.err.Error()
		style = errStyle
	case ln.level == "warn":
		text = ln.message
		if cd := retryCountdown(ln.retryAt, now); cd != "" {
			text += " · " + cd
		}
		style = warnStyle
	default:
		text = ln.message
	}
	// Tô màu từng dòng rồi tự ghép: lipgloss với chuỗi nhiều dòng sẽ đệm mọi dòng bằng dòng rộng nhất trong khối,
	// tiền tố chỉ ở dòng đầu nên render cả khối sẽ làm dòng đầu vượt contentW và bị viewport cắt.
	prefixW := lipgloss.Width(prefix)
	wrapW := contentW - prefixW
	if wrapW < 20 {
		// Terminal hẹp thì tiền tố (thời gian + biểu tượng + tên giai đoạn dài + tiến độ) đã chiếm quá nửa dòng: nội dung xuống dòng riêng, thụt nhẹ,
		// chiều rộng xuống dòng luôn bị contentW ràng buộc — ép theo sàn 20 cột sẽ làm dòng đầu quá rộng và bị viewport cắt,
		// cắt đúng phần đuôi lỗi chứa trạng thái HTTP/provider cần để tra lỗi.
		var out strings.Builder
		out.WriteString(prefix)
		for _, l := range strings.Split(wrapText(text, max(10, contentW-4)), "\n") {
			out.WriteString("\n    ")
			out.WriteString(style.Render(l))
		}
		return out.String()
	}
	// Thông điệp nhiều dòng (như bản xem trước cắt chương): dòng đầu theo sau tiền tố, các dòng còn lại thụt nhẹ — nếu canh theo
	// chiều rộng tiền tố, tiền tố 40+ cột sẽ dồn cả khối sang nửa phải panel, nửa trái trống trơn.
	head, body := text, ""
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		head, body = text[:i], strings.TrimRight(text[i+1:], "\n")
	}
	lines := strings.Split(wrapText(head, wrapW), "\n")
	var out strings.Builder
	out.WriteString(prefix)
	out.WriteString(style.Render(lines[0]))
	pad := strings.Repeat(" ", prefixW)
	for _, l := range lines[1:] {
		out.WriteString("\n")
		out.WriteString(pad)
		out.WriteString(style.Render(l))
	}
	if body != "" {
		for _, l := range strings.Split(wrapText(body, contentW-2), "\n") {
			out.WriteString("\n  ")
			out.WriteString(style.Render(l))
		}
	}
	return out.String()
}

func renderImportModal(width, height int, s *importState, frame int) string {
	if s == nil {
		return ""
	}
	boxW, boxH := reportModalSize(width, height)
	contentW := paddedModalContentWidth(boxW)
	running := !s.done && !s.paused
	if s.viewport.Width != contentW {
		s.viewport.Width = contentW
		s.refresh(contentW)
	}
	vpH := boxH - 4
	if running {
		vpH -= 2 // dòng chỉ báo hoạt động phía trên + dòng trống
	}
	if s.viewport.Height != vpH {
		s.viewport.Height = vpH
	}

	hint := "  ↑↓ cuộn · Esc hủy/đóng"
	switch {
	case s.paused && s.stage == imp.StageAwaitingConfirmation:
		hint = "  ↑↓ cuộn · y xác nhận cắt chương · Esc đóng"
	case running:
		hint = "  ↑↓ cuộn · Esc hủy"
	}

	body := strings.Split(s.viewport.View(), "\n")
	if running {
		// Chỉ báo hoạt động khi đang chạy: một ngôi sao như panel stream + thời gian đã dùng, cập nhật tần số thấp theo animation chính.
		// Đặt ở dòng cố định ngoài viewport — nội dung viewport chỉ làm mới theo sự kiện, animation đặt trong đó sẽ không động;
		// thiếu nó, panel đứng im trong lúc gọi model lâu/lùi thử lại, người dùng tưởng bị treo.
		star := lipgloss.NewStyle().Foreground(colorAccent).Bold(true).
			Render(streamCursorFrames[frame%len(streamCursorFrames)])
		status := lipgloss.NewStyle().Foreground(colorMuted).
			Render(fmt.Sprintf(" Đang chạy · đã %s", formatElapsed(time.Since(s.startedAt))))
		body = append([]string{star + status, ""}, body...)
	}
	modal := renderPaddedModalFrame(boxW, boxH, "Nhập tiểu thuyết ngoại", hint, body)
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, modal)
}

// formatElapsed render thời gian đã dùng dạng mm:ss (quá 1 giờ thì thành h:mm:ss).
func formatElapsed(d time.Duration) string {
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	sec := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%02d:%02d", m, sec)
}

func (m Model) handleImportKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.importer == nil {
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc:
		// Còn đang chạy (chưa kết thúc, chưa tạm dừng) → Esc hủy, để runner thu dọn; đã kết thúc hoặc đã dừng ở điểm chờ
		// (kênh đóng) → Esc đóng panel. Thiếu nhánh paused thì sau khi dừng chờ panel không đóng được (kẹt).
		if !m.importer.done && !m.importer.paused && m.importer.cancel != nil {
			m.importer.cancel()
			return m, nil
		}
		succeeded := m.importer.stage == imp.StageDone && m.importer.err == nil
		m.importer = nil
		// Nhập khởi phát từ trang chào đã thành công: trang chào không có lối viết tiếp (Resume của bootstrap chỉ chạy
		// một lần lúc khởi động), khi đóng panel thì chạy bù khôi phục để người dùng đáp xuống cổng Hold "nhập xong" ở bàn làm việc,
		// thay vì ở lại trang chào nơi lỡ bấm Enter là "mở sách mới".
		if succeeded && m.mode == modeNew {
			return m, tea.Batch(m.textarea.Focus(), resumeBook(m.runtime))
		}
		return m, m.textarea.Focus()
	case tea.KeyUp:
		m.importer.viewport.ScrollUp(1)
	case tea.KeyDown:
		m.importer.viewport.ScrollDown(1)
	case tea.KeyPgUp:
		m.importer.viewport.HalfPageUp()
	case tea.KeyPgDown:
		m.importer.viewport.HalfPageDown()
	case tea.KeyRunes:
		// Ở điểm dừng xác nhận cắt chương, bấm y = chạy lại /import --yes tại chỗ (khôi phục không cần đường dẫn), cho qua cách cắt hiện tại một lần.
		if len(msg.Runes) == 1 && (msg.Runes[0] == 'y' || msg.Runes[0] == 'Y') &&
			m.importer.paused && m.importer.stage == imp.StageAwaitingConfirmation {
			return m.confirmImportSegmentation()
		}
	}
	return m, nil
}

// confirmImportSegmentation rút "cho qua sau khi đã xem bản xem trước" thành một phím: chạy lại việc nhập tại chỗ kèm
// AcceptSegmentation (khôi phục không trạng thái, pipeline tiếp tục từ chỗ thiếu confirmation). Khác với --yes ở chỗ
// đây là "phán quyết tường minh đã xem bản xem trước" — cách cắt có ghi chú dung sai (Notes) thì --yes không cho qua, y cho qua;
// chỉ có hiệu lực với Options lần này, không ghi intent.json, cách cắt mới do --guide tạo sau đó vẫn dừng để kiểm.
// Dùng lại tên tệp nguồn và nhật ký quy trình của panel cũ để vẫn cuộn xem được bản xem trước chương khi phân tích tiếp.
func (m Model) confirmImportSegmentation() (tea.Model, tea.Cmd) {
	prev := m.importer
	m.importSeq++
	state, listenCmd, err := startImportRun(m.runtime, m.importSeq, imp.Options{AcceptSegmentation: true}, m.width, m.height)
	if err != nil {
		m.applyEvent(host.Event{
			Time: time.Now(), Category: "ERROR", Summary: "Xác nhận cắt chương thất bại: " + err.Error(), Level: "error",
		})
		return m, nil
	}
	state.source = prev.source
	state.history = append([]importLine(nil), prev.history...)
	state.totalLines = prev.totalLines
	boxW, _ := reportModalSize(m.width, m.height)
	state.refresh(paddedModalContentWidth(boxW))
	m.importer = state
	return m, listenCmd
}

// importEventMsg gửi một lần imp.Event.
type importEventMsg struct {
	reqID int
	ev    imp.Event
	ch    <-chan imp.Event // tiếp tục lắng nghe thông điệp tiếp theo trên cùng kênh
}

// importClosedMsg là tín hiệu kênh sự kiện đã đóng (goroutine nhập dừng). Dù dừng ở trạng thái kết thúc hay điểm chờ,
// nó báo chắc chắn rằng panel có thể đóng, tránh chỉ nhận trạng thái kết thúc khiến panel kẹt sau khi dừng chờ.
type importClosedMsg struct {
	reqID int
}

// startImport khởi động một lần nhập tiểu thuyết ngoại: phân tích tham số → tạo modal state → lắng nghe luồng sự kiện.
func startImport(rt *host.Host, reqID int, args []string, width, height int) (*importState, tea.Cmd, error) {
	opts, err := parseImportArgs(args)
	if err != nil {
		return nil, nil, err
	}
	return startImportRun(rt, reqID, opts, width, height)
}

// startImportRun khởi động việc nhập với Options cho sẵn (các lần vào lại nội bộ như xác nhận bằng y không qua phân tích tham số).
// width/height dùng để khởi tạo viewport; hàm cancel gắn vào state để Esc hủy.
func startImportRun(rt *host.Host, reqID int, opts imp.Options, width, height int) (*importState, tea.Cmd, error) {
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := rt.ImportFrom(ctx, opts)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	state := newImportState(reqID, opts.SourcePath, width, height, cancel)
	return state, listenImportEvent(reqID, ch), nil
}

func listenImportEvent(reqID int, ch <-chan imp.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return importClosedMsg{reqID: reqID}
		}
		return importEventMsg{reqID: reqID, ev: ev, ch: ch}
	}
}

// parseImportArgs phân tích tham số dạng `/import <path> [--yes] [--story=open|closed] [--continue] [--guide=<mô tả>]`.
// Không có tham số nghĩa là "khôi phục từ vùng làm việc đang hoạt động", đường dẫn nguồn không bắt buộc khi khôi phục (RFC §18).
// --guide là hướng dẫn cắt chương bằng ngôn ngữ tự nhiên, được chứa khoảng trắng: mọi thứ từ --guide= trở đi gộp vào văn bản hướng dẫn, phải đặt cuối.
func parseImportArgs(args []string) (imp.Options, error) {
	var opts imp.Options
	for i := range args {
		a := args[i]
		switch {
		case a == "--yes":
			opts.AutoConfirm = true
		case a == "--continue":
			opts.ContinueAfter = true
		case strings.HasPrefix(a, "--story="):
			v := strings.TrimPrefix(a, "--story=")
			if v != "open" && v != "closed" {
				return imp.Options{}, fmt.Errorf("--story chỉ nhận open hoặc closed: %q", v)
			}
			opts.StoryResolution = v
		case strings.HasPrefix(a, "--guide="):
			parts := append([]string{strings.TrimPrefix(a, "--guide=")}, args[i+1:]...)
			g := strings.TrimSpace(strings.Join(parts, " "))
			if g == "" {
				return imp.Options{}, fmt.Errorf("--guide cần hướng dẫn cắt chương bằng ngôn ngữ tự nhiên, ví dụ --guide=Màn chuyển X cũng là một chương riêng")
			}
			opts.Guidance = g
			return opts, nil
		case strings.HasPrefix(a, "--"):
			return imp.Options{}, fmt.Errorf("Tùy chọn không rõ %q (hỗ trợ: --yes / --story=open|closed / --continue / --guide=<hướng dẫn cắt>)", a)
		default:
			if opts.SourcePath != "" {
				return imp.Options{}, fmt.Errorf("Chỉ nhận một đường dẫn tệp nguồn: thừa %q", a)
			}
			opts.SourcePath = a
		}
	}
	return opts, nil
}
