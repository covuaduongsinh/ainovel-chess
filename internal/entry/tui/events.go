package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/diag"
	"github.com/voocel/ainovel-cli/internal/host"
	"github.com/voocel/ainovel-cli/internal/store"
	buildversion "github.com/voocel/ainovel-cli/internal/version"
)

// Kiểu thông điệp
type (
	eventMsg       host.Event
	snapshotMsg    host.UISnapshot
	doneMsg        struct{ complete bool } // complete=true toàn bộ sách hoàn thành, false dừng do lỗi
	abortResultMsg struct{ stopped bool }
	bootstrapMsg   struct {
		existing  bool // đã có tác phẩm; dù khôi phục thành công hay không cũng phải vào bàn làm việc
		resumed   bool
		completed bool // thư mục là sách đã hoàn thành: đáp xuống bàn làm việc trạng thái hoàn thành, không về trang chào
		err       error
	}
	reportLoadedMsg struct {
		reqID      int
		report     diag.Report
		exportPath string // đường dẫn tuyệt đối file chẩn đoán đã ẩn danh; rỗng = xuất thất bại
		exportErr  error
		finishedAt time.Time
	}
	startResultMsg   struct{ err error }
	cocreateDeltaMsg struct {
		reqID int
		kind  string // host.CoCreateProgressThinking | host.CoCreateProgressReply
		text  string
	}
	// cocreateStreamItem là payload nội bộ của deltaCh, gửi kind stream và văn bản tích lũy cùng nhau đến TUI.
	cocreateStreamItem struct {
		kind string
		text string
	}
	cocreateDoneMsg struct {
		reqID int
		reply host.CoCreateReply
		err   error
	}
	steerResultMsg      struct{ err error }
	continueResultMsg   struct{ err error }
	spinnerTickMsg      time.Time
	eventSpinnerTickMsg time.Time // tick spinner của sự kiện đang tiến hành trong luồng sự kiện (nhanh hơn, độc lập với thanh đầu/ngôi sao)
	streamDeltaMsg      string    // delta token stream
	streamClearMsg      struct{}  // xóa buffer stream (bắt đầu tin nhắn mới)
	streamFlushTickMsg  struct{}  // giới hạn tốc độ làm mới stream (chỉ lên lịch khi có dữ liệu chờ làm mới)
	quitResetMsg        struct{}  // đặt lại timeout Ctrl+C kép
	updateCheckMsg      struct {
		result *buildversion.CheckResult
		err    error
	}
)

// --- Hàm Cmd ---

// checkForUpdate chạy nền hỏi phiên bản mới ở upstream (timeout 5s, giới hạn tần suất bằng cache 24h). Lỗi trả về theo thông điệp,
// Update ghi log nhưng không làm phiền giao diện người dùng.
func checkForUpdate(currentVersion string) tea.Cmd {
	return func() tea.Msg {
		configDir := bootstrap.DefaultConfigDir()
		if configDir == "" {
			return updateCheckMsg{err: fmt.Errorf("không xác định được thư mục cache kiểm tra cập nhật")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := buildversion.CheckUpdate(ctx, buildversion.CheckOptions{
			CurrentVersion: currentVersion,
			CachePath:      filepath.Join(configDir, "update-check.json"),
		})
		return updateCheckMsg{result: res, err: err}
	}
}

// updateNotesPreviewWidth là chiều rộng tóm tắt một dòng dùng chung cho trang chào và luồng sự kiện. Văn bản release từ xa
// không đưa thẳng vào terminal: trước hết bỏ ANSI/ký tự điều khiển, rồi cắt tường minh, tránh chuỗi điều khiển terminal và dòng quá dài.
const updateNotesPreviewWidth = 56

func formatUpdateNotice(result *buildversion.CheckResult) string {
	notice := fmt.Sprintf("Đã có phiên bản mới %s", result.Latest)
	if preview := updateNotesPreview(result.Notes); preview != "" {
		notice += " · " + preview
	}
	return notice + " · chạy ainovel-cli update để nâng cấp"
}

func updateNotesPreview(notes string) string {
	plain := ansi.Strip(notes)
	plain = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, plain)
	for _, rawLine := range strings.Split(plain, "\n") {
		line := strings.TrimSpace(rawLine)
		line = strings.TrimSpace(strings.TrimLeft(line, "#>*-"))
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			return truncate(line, updateNotesPreviewWidth)
		}
	}
	return ""
}

func listenEvents(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-rt.Events()
		if !ok {
			return nil
		}
		return eventMsg(ev)
	}
}

func listenDone(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		_, ok := <-rt.Done()
		if !ok {
			return nil
		}
		snap := rt.Snapshot()
		return doneMsg{complete: snap.Phase == "complete"}
	}
}

func tickSnapshot(rt *host.Host) tea.Cmd {
	return tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
		return snapshotMsg(rt.Snapshot())
	})
}

func fetchSnapshot(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		return snapshotMsg(rt.Snapshot())
	}
}

func bootstrapRuntime(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		snapshot := rt.Snapshot()
		msg := bootstrapMsg{
			existing:  snapshot.Phase != "" || snapshot.BookTitle != "",
			completed: snapshot.Phase == "complete",
		}
		label, err := rt.Resume()
		if err != nil {
			msg.err = err
			return msg
		}
		if label == "" {
			if msg.existing {
				return msg
			}
			return nil
		}
		msg.resumed = true
		return msg
	}
}

// resumeBook chạy bù một lần cổng khôi phục trong phiên (Resume của bootstrap chỉ chạy một lần lúc khởi động):
// đóng panel sau khi nhập xong, hay /reopen mở lại đều nhờ nó đáp về bàn sáng tác. Không phát lại hàng đợi sự kiện — sự kiện của phiên này
// đã được listenEvents thường trực hiển thị, phát lại sẽ lặp. Can thiệp đang chờ (như hướng viết tiếp do /reopen ghi nhận)
// được Resume đưa qua Arbiter phân xử trước rồi mới chạy tiếp engine.
func resumeBook(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		snapshot := rt.Snapshot()
		label, err := rt.Resume()
		return bootstrapMsg{
			existing: snapshot.Phase != "" || snapshot.BookTitle != "", completed: snapshot.Phase == "complete",
			resumed: label != "", err: err,
		}
	}
}

func startRuntime(rt *host.Host, prompt string) tea.Cmd {
	return func() tea.Msg {
		// Phía khởi động tạo xác định snapshot quy tắc người dùng cho cuốn sách này (chuẩn hóa bằng prompt gốc), phải trước StartPrepared.
		if err := rt.PrepareUserRules(context.Background(), prompt); err != nil {
			return startResultMsg{err: err}
		}
		err := rt.StartPrepared(prompt)
		return startResultMsg{err: err}
	}
}

func runCoCreate(rt *host.Host, state *cocreateState) tea.Cmd {
	history := state.session.History()
	ctx, cancel := context.WithCancel(context.Background())
	state.cancel = cancel
	state.deltaCh = make(chan cocreateStreamItem, 64)
	state.doneCh = make(chan cocreateDoneMsg, 1)
	// Cộng tác giai đoạn mang tóm tắt trạng thái câu chuyện, tạo ra "brief hướng đi tiếp theo"; khởi động lạnh làm rõ yêu cầu từ đầu. Cả hai có chữ ký giống nhau.
	stream := rt.CoCreateStream
	if state.stage {
		stream = rt.StageCoCreateStream
	}
	start := func() tea.Msg {
		go func() {
			reply, err := stream(ctx, history, func(kind, text string) {
				select {
				case state.deltaCh <- cocreateStreamItem{kind: kind, text: text}:
				default:
				}
			})
			state.doneCh <- cocreateDoneMsg{reply: reply, err: err}
			close(state.deltaCh)
			close(state.doneCh)
		}()
		return nil
	}
	return tea.Batch(start, listenCoCreateDelta(state), listenCoCreateDone(state))
}

func listenCoCreateDelta(state *cocreateState) tea.Cmd {
	if state == nil || state.deltaCh == nil {
		return nil
	}
	// Lấy tham chiếu cục bộ của channel: tránh trường hợp sau này state.deltaCh bị reassign
	// closure listen cũ đọc nhầm channel mới (dù luồng hiện tại không kích hoạt, không nên để lại bẫy bảo trì).
	reqID := state.reqID
	ch := state.deltaCh
	return func() tea.Msg {
		item, ok := <-ch
		if !ok {
			return nil
		}
		return cocreateDeltaMsg{reqID: reqID, kind: item.kind, text: item.text}
	}
}

func listenCoCreateDone(state *cocreateState) tea.Cmd {
	if state == nil || state.doneCh == nil {
		return nil
	}
	reqID := state.reqID
	ch := state.doneCh
	return func() tea.Msg {
		result, ok := <-ch
		if !ok {
			return nil
		}
		result.reqID = reqID
		return result
	}
}

func steerRuntime(rt *host.Host, text string) tea.Cmd {
	return func() tea.Msg {
		return steerResultMsg{err: rt.Steer(text)}
	}
}

func continueRuntime(rt *host.Host, text string) tea.Cmd {
	return func() tea.Msg {
		err := rt.Continue(text)
		return continueResultMsg{err: err}
	}
}

// resumeFromCoCreate tiêm brief hướng đi tiếp theo từ cộng tác giai đoạn và khôi phục sáng tác.
// Tái sử dụng continueResultMsg: thành công thì tiếp tục với listenDone, thất bại hiển thị lỗi.
func resumeFromCoCreate(rt *host.Host, draft string) tea.Cmd {
	return func() tea.Msg {
		err := rt.ResumeFromCoCreate(draft)
		return continueResultMsg{err: err}
	}
}

// cancelCoCreate hủy bỏ cộng tác giai đoạn: xóa cờ chiếm dụng, giữ trạng thái tạm dừng. Sự kiện hồi lưu qua kênh events, không cần trả thông điệp.
func cancelCoCreate(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		rt.CancelCoCreate()
		return nil
	}
}

func abortRuntime(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		return abortResultMsg{stopped: rt.Abort()}
	}
}

func loadReport(dir string, reqID int) tea.Cmd {
	return func() tea.Msg {
		s := store.NewStore(dir)
		// Diagnose = chẩn đoán sáng tác + phát hiện runtime, Finding của runtime cũng vào báo cáo trên màn hình.
		rep, rc := diag.Diagnose(s)
		// Tái sử dụng rep+rc để ghi file chẩn đoán đã ẩn danh (xuất thất bại không ảnh hưởng báo cáo trên màn hình).
		exportPath, exportErr := diag.WriteExport(s, rep, rc)
		return reportLoadedMsg{
			reqID:      reqID,
			report:     rep,
			exportPath: exportPath,
			exportErr:  exportErr,
			finishedAt: time.Now(),
		}
	}
}

func tickSpinner() tea.Cmd {
	return tea.Tick(350*time.Millisecond, func(t time.Time) tea.Msg {
		return spinnerTickMsg(t)
	})
}

// tickEventSpinner điều khiển spinner của dòng "đang tiến hành" trong luồng sự kiện. Độc lập với tickSpinner, nhịp nhanh hơn (150ms).
func tickEventSpinner() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(t time.Time) tea.Msg {
		return eventSpinnerTickMsg(t)
	})
}

// tickStreamFlush gộp các delta stream trong một cửa sổ 16ms. Nó được khởi động bởi delta chờ làm mới đầu tiên,
// làm mới xong là dừng, lúc rảnh không đánh thức TUI liên tục.
func tickStreamFlush() tea.Cmd {
	return tea.Tick(16*time.Millisecond, func(t time.Time) tea.Msg {
		return streamFlushTickMsg{}
	})
}

func listenStream(rt *host.Host) tea.Cmd {
	return func() tea.Msg {
		delta, ok := <-rt.Stream()
		if !ok {
			return nil
		}
		// sentinel được phân phát dưới dạng streamClearMsg, đảm bảo đến TUI theo thứ tự emit trong cùng kênh với delta thông thường.
		// Khi dùng hai kênh, clearCh và streamCh không có thứ tự, header ✻ thường bị nhét nhầm vào cuối đoạn thinking trước.
		if delta == host.StreamClearSentinel {
			return streamClearMsg{}
		}
		return streamDeltaMsg(delta)
	}
}
