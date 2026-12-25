package web

import (
	"log/slog"
	"sync"

	"github.com/voocel/ainovel-cli/assets"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/host"
)

// sessionManager quản lý vòng đời của "phiên dự án" đang mở trong Web: tại một thời điểm chỉ có
// đúng một host.Host + Server + hub gắn với một thư mục dự án. Đổi dự án = đóng phiên cũ hoàn toàn
// rồi dựng phiên mới, sau đó swap handler trên cùng cổng (tận dụng swapHandler sẵn có).
//
// host.Host cố tình là vỏ mỏng gắn cứng một thư mục suốt vòng đời; mọi logic "chuyển dự án" nằm ở
// tầng này, không đụng vào package host.
type sessionManager struct {
	swap    *swapHandler
	cfg     bootstrap.Config
	version string
	root    string // thư mục cha chứa các dự án (mặc định là cha của cfg.OutputDir)

	mu       sync.Mutex
	cur      *Server
	curClean func() // dọn dẹp phiên hiện tại (đóng hub + Close host)
}

func newSessionManager(swap *swapHandler, cfg bootstrap.Config, version, root string) *sessionManager {
	return &sessionManager{
		swap:    swap,
		cfg:     cfg,
		version: version,
		root:    root,
	}
}

// open mở (hoặc chuyển sang) dự án tại dir: đóng phiên cũ, dựng host mới, swap sang workbench.
func (sm *sessionManager) open(dir string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	sm.closeCurrentLocked()

	pcfg := sm.cfg
	pcfg.OutputDir = dir
	// Tài sản văn phong nạp theo từng dự án: <thư mục sách>/style/ ghi đè được giọng văn của riêng cuốn đó.
	bundle := assets.Load(pcfg.Style, assets.DefaultLoadOptions(dir))

	eng, err := host.New(pcfg, bundle, host.WithFileLog("web.log", false))
	if err != nil {
		return err
	}
	if logErr := eng.FileLogError(); logErr != nil {
		slog.Warn("không dùng được log ra tệp", "module", "web", "err", logErr)
	}

	srv := newServer(eng, pcfg, bundle, sm.version)
	srv.sm = sm
	go srv.hub.run()

	sm.cur = srv
	sm.curClean = func() {
		// Thứ tự bắt buộc: dừng hub TRƯỚC (điểm dừng tất định, tránh spurious done/Snapshot),
		// rồi mới Close host.
		srv.hub.close()
		srv.hub.wait()
		srv.hub.dropAllClients()
		eng.Close()
	}
	sm.swap.set(srv.handler())
	return nil
}

// showPicker đóng phiên hiện tại và chuyển giao diện về màn chọn dự án.
func (sm *sessionManager) showPicker() {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.closeCurrentLocked()
	sm.swap.set(recoverMiddleware(newPickerMux(sm)))
}

// closeCurrent đóng phiên hiện tại (nếu có). An toàn khi gọi qua defer lúc RunWeb thoát.
func (sm *sessionManager) closeCurrent() {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.closeCurrentLocked()
}

func (sm *sessionManager) closeCurrentLocked() {
	if sm.curClean != nil {
		sm.curClean()
		sm.curClean = nil
	}
	sm.cur = nil
}
