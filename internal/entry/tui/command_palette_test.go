package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/voocel/ainovel-cli/internal/host"
)

func restrictedCommandModel(t *testing.T, name string) Model {
	t.Helper()
	m := Model{mode: modeRunning, textarea: textarea.New(), eventIndex: map[string]int{}, snapshot: host.UISnapshot{IsRunning: true}}
	m.textarea.SetValue("/" + name)
	m.updateCommandPalette()
	if len(m.compItems) == 0 || m.compItems[0].Name != name {
		t.Fatalf("expected /%s: %+v", name, m.compItems)
	}
	return m
}

func TestCommandPaletteBlocksIdleCommandsAndExplainsPause(t *testing.T) {
	for _, spec := range commandRegistryInstance().Visible() {
		if !spec.NeedsIdle {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			m := restrictedCommandModel(t, spec.Name)
			items := m.commandPaletteItems()
			out := ansi.Strip(renderCommandPalette(100, items, m.compIdx))
			if !strings.Contains(out, "tạm không dùng được") || !strings.Contains(out, "Esc đóng panel") || !strings.Contains(out, "bấm Esc lần nữa để tạm dừng") || strings.Contains(out, "Tab/Enter chấp nhận") {
				t.Fatalf("panel phải giải thích cách tạm dừng, không được gợi ý chạy ngay: %s", out)
			}
			for _, key := range []tea.KeyType{tea.KeyEnter, tea.KeyTab} {
				next, cmd, handled := m.handleCommandPaletteKey(tea.KeyMsg{Type: key})
				got := next.(Model)
				if !handled || cmd != nil || !got.compActive || got.textarea.Value() != "/"+spec.Name || len(got.events) != 0 {
					t.Fatalf("ứng viên không khả dụng không được hoàn thành hay thực thi: key=%v input=%q active=%v events=%+v", key, got.textarea.Value(), got.compActive, got.events)
				}
			}
			// Trạng thái đổi sau khi tạo ứng viên, phía thực thi vẫn phải từ chối theo trạng thái hiện tại.
			m.clearCommandPalette()
			next, cmd := m.handleSlashCommand(slashCommand{name: spec.Name})
			got := next.(Model)
			if cmd != nil || len(got.events) != 1 || !strings.Contains(got.events[0].Summary, "Hãy bấm Esc để tạm dừng sáng tác") {
				t.Fatalf("nhập trực tiếp cũng phải hướng dẫn thao tác tạm dừng: %+v", got.events)
			}
		})
	}
}

func TestCommandPaletteTracksPauseWithoutRetyping(t *testing.T) {
	m := restrictedCommandModel(t, "simulate")
	// Dùng xử lý thông điệp thật để cập nhật trạng thái, không tạo lại từ khóa hay ứng viên.
	next, _, _ := m.handleRuntimeMsg(abortResultMsg{stopped: true})
	m = next.(Model)
	if hint := m.commandPaletteItems()[0].Unavailable; !strings.Contains(hint, "Đang tạm dừng") || strings.Contains(hint, "bấm Esc") {
		t.Fatalf("đang tạm dừng thì phải chờ, không được nhắc phát lệnh tạm dừng nữa: %q", hint)
	}
	next, _, _ = m.handleRuntimeMsg(doneMsg{})
	m = next.(Model)
	items := m.commandPaletteItems()
	if items[0].Unavailable != "" {
		t.Fatalf("tạm dừng xong không được còn hạn chế: %+v", items[0])
	}
	out := ansi.Strip(renderCommandPalette(100, items, m.compIdx))
	if strings.Contains(out, "tạm không dùng được") || !strings.Contains(out, "Tab/Enter chấp nhận") {
		t.Fatalf("sau tạm dừng phải trở lại gợi ý thao tác bình thường: %s", out)
	}
	next, cmd, handled := m.handleCommandPaletteKey(tea.KeyMsg{Type: tea.KeyEnter})
	got := next.(Model)
	if !handled || cmd != nil || got.compActive || got.textarea.Value() != "/simulate " {
		t.Fatalf("tạm dừng xong phải khôi phục hoàn thành lệnh: %+v", got.compItems)
	}
}

func TestCommandPaletteKeepsRuntimeCommandsAvailable(t *testing.T) {
	m := restrictedCommandModel(t, "help")
	if hint := m.commandPaletteItems()[0].Unavailable; hint != "" {
		t.Fatalf("lệnh không đòi trạng thái rảnh phải vẫn dùng được: %q", hint)
	}
	next, _, handled := m.handleCommandPaletteKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !handled || next.(Model).help == nil {
		t.Fatal("đang chạy vẫn phải mở được trợ giúp")
	}
}

func TestCommandPaletteDoesNotRelockAfterLatePauseResult(t *testing.T) {
	m := restrictedCommandModel(t, "simulate")
	next, _, _ := m.handleRuntimeMsg(doneMsg{})
	m = next.(Model)
	next, _, _ = m.handleRuntimeMsg(abortResultMsg{stopped: true})
	m = next.(Model)
	if m.abortPending || m.commandPaletteItems()[0].Unavailable != "" {
		t.Fatal("đã tạm dừng xong thì phản hồi đến muộn không được khóa lại lệnh")
	}
}

func TestIdleCommandsWaitForHostPausingAndStartup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		starting bool
		state    string
		want     string
	}{
		{"pausing", false, "pausing", "Đang tạm dừng"},
		{"starting", true, "starting", "Đang khởi động"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{starting: tc.starting, snapshot: host.UISnapshot{RuntimeState: tc.state}, eventIndex: map[string]int{}}
			next, cmd := m.handleSlashCommand(slashCommand{name: "simulate"})
			got := next.(Model)
			if cmd != nil || got.simulator != nil || len(got.events) != 1 || !strings.Contains(got.events[0].Summary, tc.want) {
				t.Fatalf("phải chờ trạng thái rảnh thực sự rồi mới thực thi: %+v", got.events)
			}
		})
	}
}
