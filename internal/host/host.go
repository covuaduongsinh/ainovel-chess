package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/subagent"
	"github.com/voocel/ainovel-cli/assets"
	"github.com/voocel/ainovel-cli/internal/agents"
	"github.com/voocel/ainovel-cli/internal/agents/ctxpack"
	"github.com/voocel/ainovel-cli/internal/arbiter"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/comicdraw"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/dossier"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/host/adapt"
	"github.com/voocel/ainovel-cli/internal/host/comic"
	"github.com/voocel/ainovel-cli/internal/host/exp"
	"github.com/voocel/ainovel-cli/internal/host/imp"
	"github.com/voocel/ainovel-cli/internal/host/sim"
	"github.com/voocel/ainovel-cli/internal/host/tts"
	"github.com/voocel/ainovel-cli/internal/imggen"
	runtimelog "github.com/voocel/ainovel-cli/internal/logger"
	modelreg "github.com/voocel/ainovel-cli/internal/models"
	"github.com/voocel/ainovel-cli/internal/notify"
	"github.com/voocel/ainovel-cli/internal/revision"
	"github.com/voocel/ainovel-cli/internal/rules"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/tools"
	"github.com/voocel/ainovel-cli/internal/userrules"
	"github.com/voocel/ainovel-cli/internal/utils"
	"github.com/voocel/ainovel-cli/internal/vbee"
)

// Host là lớp vỏ runtime: vòng đời / cổng nhận can thiệp / chiếu sự kiện / quản lý mô hình.
// Điều phối và thực thi nằm ở engine (vòng lặp xác định); phán định ngữ nghĩa nằm ở arbiter (LLM-as-function).
type Host struct {
	cfg             bootstrap.Config
	bundle          assets.Bundle
	store           *storepkg.Store
	bookLease       *bookLease
	styleStats      *tools.StyleStatsIndex
	models          *bootstrap.ModelSet
	engine          *engine
	thinkingApplier agents.ApplyThinking // Khi /model chỉnh cường độ suy luận thì đồng bộ tới các Worker
	writerRestore   *ctxpack.WriterRestorePack
	userRules       *userrules.Service
	observer        *observer
	usage           *UsageTracker
	usageCancel     context.CancelFunc  // Dừng autoSaveLoop và kích hoạt flush lần cuối
	budget          *BudgetSentinel     // Chính sách ngân sách; nil khi chưa bật (các phương thức an toàn với nil)
	gate            *ChapterAdvanceGate // Thành phần chính sách thống nhất cho giấy phép chương và lệnh tạm dừng một lần
	notifier        *notify.Notifier    // Cảnh báo không người trực; nil khi chưa bật (Send an toàn với nil)
	configPath      string              // Đích ghi cấu hình: /config, /model ghi vào đúng tệp đang có hiệu lực (có tệp cấp dự án thì ghi vào đó, không thì toàn cục)
	logCleanup      func()
	fileLogErr      error

	events   chan Event
	streamCh chan string
	done     chan struct{}

	mu         sync.Mutex
	lifecycle  lifecycle
	cocreating bool   // Chiếm dụng đồng sáng tác giai đoạn: chặn can thiệp đồng thời của import/simulate/continue trong cửa sổ paused
	exclusive  string // Chiếm dụng của tác vụ nền độc quyền (nhập/mô phỏng/chuyển thể/sách nói...): khác rỗng nghĩa là đang có tác vụ chạy, chặn các lối vào độc quyền khác
	// exclusiveCancel là hàm hủy của tác vụ độc quyền hiện tại: dừng cứng do ngân sách / tạm dừng thủ công phải
	// dừng được cả tác vụ nhập đang tốn tiền chứ không chỉ Engine — abortWithEvent hủy nó khi Engine không chạy
	// (callback abort của sentinel ngân sách và Abort thủ công dùng chung một cơ chế dừng). releaseExclusive xóa kèm.
	exclusiveCancel context.CancelFunc
	// starting chiếm chỗ cho cửa sổ khởi động lạnh. lifecycle chỉ chuyển sang running trong startEngine,
	// SAU phán định khởi động — mà bước đó là một cuộc gọi LLM. Nếu chỉ soi lifecycle thì hai lần
	// khởi động cách nhau vài giây đều lọt qua cổng, cùng đặt lại tiến độ và ghi đè phán định của nhau.
	starting  bool
	closeOnce sync.Once
	asyncWG   sync.WaitGroup
	closing   bool

	interMu sync.Mutex // Phán định can thiệp tuần tự FIFO (mỗi thời điểm nhiều nhất một lượt hỏi đang bay)

	outputMu     sync.RWMutex
	outputClosed bool

	// runCtx ràng buộc các cuộc gọi LLM phán định phía host (phán định khởi động / phân loại can thiệp); Close hủy nó,
	// tránh lúc thoát vẫn còn phán định đang bay mà không ngắt được.
	runCtx    context.Context
	runCancel context.CancelFunc
}

type lifecycle string

const (
	lifecycleIdle      lifecycle = "idle"
	lifecycleRunning   lifecycle = "running"
	lifecyclePaused    lifecycle = "paused"
	lifecycleCompleted lifecycle = "completed"
)

// prepareLLMTimeout là trần thời gian cho các cuộc gọi LLM ở đường khởi động/khôi phục (chuẩn hóa quy tắc,
// chuẩn hóa/soạn hồ sơ nhân vật). Cả đề cương dài làm đầu vào thì một cuộc gọi có thể mất vài phút nên chừa dư; hết giờ thì GIÁNG CẤP (giữ văn bản gốc), không chặn việc mở sách.
const prepareLLMTimeout = 5 * time.Minute

// New tạo Host.
func New(cfg bootstrap.Config, bundle assets.Bundle, options ...NewOption) (*Host, error) {
	cfg.FillDefaults()
	if err := cfg.ValidateBase(); err != nil {
		return nil, err
	}
	var opts newOptions
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}

	bookLease, err := acquireBookLease(cfg.OutputDir)
	if err != nil {
		return nil, err
	}
	keepBookLease := false
	var logCleanup func()
	defer func() {
		if keepBookLease {
			return
		}
		if err := bookLease.Close(); err != nil {
			slog.Error("Nhả quyền chiếm thư mục tiểu thuyết thất bại", "module", "host", "dir", cfg.OutputDir, "err", err)
		}
		if logCleanup != nil {
			logCleanup()
		}
	}()

	var fileLogErr error
	if opts.logFile != "" {
		logCleanup, fileLogErr = runtimelog.SetupFile(cfg.OutputDir, opts.logFile, opts.logAlsoStderr, opts.logAttrs...)
		if fileLogErr != nil {
			logCleanup = nil
			slog.Warn("Không dùng được log ra tệp, tiếp tục dùng log của tiến trình hiện tại", "module", "host", "file", opts.logFile, "err", fileLogErr)
		}
	}

	slog.Info("Khởi động", "module", "boot", "provider", cfg.Provider, "model", cfg.ModelName, "output", cfg.OutputDir)

	store := storepkg.NewStore(cfg.OutputDir)
	if err := store.Init(); err != nil {
		return nil, fmt.Errorf("init store: %w", err)
	}
	if err := upgradeProject(store); err != nil {
		return nil, err
	}
	// RunMeta là nguồn sự thật của mọi ngữ nghĩa điều khiển, phải kiểm tra xong trước khi dựng mô hình/tác vụ nền.
	// advance mode không nhận diện được thì trả lỗi có cấu trúc ngay; cấm đoán mò rồi hạ cấp mà ghi đĩa tiếp.
	if err := store.RunMeta.Init(cfg.Style, cfg.Provider, cfg.ModelName); err != nil {
		return nil, fmt.Errorf("init run meta: %w", err)
	}
	// Khởi goroutine nền để làm mới metadata mô hình từ OpenRouter (cửa sổ/giá), cache đĩa 24h.
	modelreg.StartPricingRefresh(modelreg.DefaultRegistry(), bootstrap.DefaultConfigDir())

	models, err := bootstrap.NewModelSet(cfg)
	if err != nil {
		return nil, fmt.Errorf("create models: %w", err)
	}
	slog.Info("Mô hình sẵn sàng", "module", "boot", "summary", models.Summary())

	usage := NewUsageTracker(models, store)
	// Ưu tiên đọc meta/usage.json; các trường hợp sau đều đi qua sessions/*.jsonl để bù đắp một lần:
	//   - File không tồn tại (trước lần lưu bền vững đầu tiên)
	//   - Schema version không khớp (bỏ định dạng cũ sau khi nâng cấp tương lai)
	//   - File tồn tại nhưng hỏng / lỗi IO (không để dữ liệu xấu làm lũy kế về zero vĩnh viễn)
	// Sau khi bù đắp xong lập tức SaveNow để cố định kết quả, lần khởi động tiếp theo Load trực tiếp.
	loaded, loadErr := usage.LoadFromStore()
	if loadErr != nil {
		slog.Warn("Tải usage thất bại, sẽ thử bù đắp từ sessions", "module", "usage", "err", loadErr)
	}
	if !loaded {
		if n, err := usage.ReplaySessions(cfg.OutputDir); err != nil {
			slog.Warn("usage replay thất bại", "module", "usage", "err", err)
		} else if n > 0 {
			slog.Info("usage bù đắp từ session hoàn tất", "module", "usage", "messages", n)
			if err := usage.SaveNow(); err != nil {
				slog.Warn("Lưu usage sau bù đắp thất bại", "module", "usage", "err", err)
			}
		}
	}
	usageCtx, usageCancel := context.WithCancel(context.Background())
	usage.StartAutoSave(usageCtx)

	// onGuardBlock khai báo trước: chỉ gắn được closure nổi sự kiện sau khi dựng xong h.
	var onGuardBlock func(agent, reason string, consecutive int32)
	styleStats := tools.NewStyleStatsIndex(store)
	workers, restore, applyThinking := agents.BuildWorkers(cfg, store, styleStats, models, bundle, usage.Record,
		func(agent, reason string, consecutive int32) {
			if onGuardBlock != nil {
				onGuardBlock(agent, reason, consecutive)
			}
		})
	store.Signals.ClearStaleSignals()

	h := &Host{
		cfg:             cfg,
		bundle:          bundle,
		store:           store,
		bookLease:       bookLease,
		styleStats:      styleStats,
		models:          models,
		thinkingApplier: applyThinking,
		writerRestore:   restore,
		userRules:       userrules.NewService(store, models.Default, rules.DefaultOptions()),
		usage:           usage,
		usageCancel:     usageCancel,
		configPath:      bootstrap.EffectiveConfigPath(),
		logCleanup:      logCleanup,
		fileLogErr:      fileLogErr,
		events:          make(chan Event, 100),
		streamCh:        make(chan string, 256),
		done:            make(chan struct{}, 4),
		lifecycle:       lifecycleIdle,
	}
	h.runCtx, h.runCancel = context.WithCancel(context.Background())
	h.observer = newObserver(store, h.emitEvent, h.emitDelta, h.emitClear)
	workers.SetEventObserver(func(meta subagent.RunMeta, ev agentcore.Event) {
		h.observer.handleWorkerEvent(meta.Agent, ev)
	})
	// Arbiter phía host và Worker dùng chung chuỗi ToolProgress → observer → bàn làm việc.
	h.runCtx = agentcore.WithToolProgress(h.runCtx, h.observer.workerProgress)
	if cfg.Notify.IsEnabled() {
		h.notifier = notify.New(cfg.Notify.Command, cfg.Notify.Events)
	}
	// Sentinel ngân sách: Engine gọi thẳng HandleBoundary ở biên mỗi vòng lặp (không còn đi qua đăng ký sự kiện).
	if sentinel := NewBudgetSentinel(cfg.Budget,
		func() float64 { c, _, _, _, _ := usage.Totals(); return c },
		func(reason string) { h.abortWithEvent(reason, "error") },
		func(level, summary string) {
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: level})
			h.notifier.Send(notify.Notification{Kind: notify.KindBudget, Level: level, Title: "ainovel: ngân sách", Body: summary})
		},
	); sentinel != nil {
		h.budget = sentinel
		usage.SetOnCost(sentinel.OnCost)
		// Cảnh báo vùng mù tính phí: khi mô hình không báo usage thì chi phí luôn 0, ngân sách không bao giờ kích hoạt — cầu chì chưa nối phải báo người.
		usage.SetOnMissingUsage(func() {
			const blind = "Vùng mù ngân sách: mô hình không trả dữ liệu usage, thống kê chi phí bằng 0, ngưỡng ngân sách sẽ không kích hoạt (mô hình tùy chỉnh hãy xác nhận giá trong registry hoặc include_usage của upstream)"
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: blind, Level: "warn"})
			h.notifier.Send(notify.Notification{Kind: notify.KindBudget, Level: "warn", Title: "ainovel: ngân sách", Body: blind})
		})
	}
	// Cổng tiến chương thống nhất: thực thi hold một lần, và chặn chương mới chưa được phép ở chế độ review.
	h.gate = NewChapterAdvanceGate(store,
		func(reason string) {
			h.abortWithEvent(reason, "info")
			h.notifier.Send(notify.Notification{Kind: notify.KindAdvanceGate, Level: "info", Title: "ainovel: chờ nghiệm thu", Body: reason})
		},
		func(level, summary string) {
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: level})
			h.notifier.Send(notify.Notification{Kind: notify.KindAdvanceGate, Level: level, Title: "ainovel: tiến chương", Body: summary})
		},
	)
	// Nổi sự kiện StopGuard chặn: blocked là động tác tự chữa tần suất cao, chỉ vào luồng sự kiện trong màn hình (đẩy thông báo sẽ ngập);
	// escalated / hard_stop nghĩa là tác vụ con lượt này bỏ đi, sự kiện + notify phát theo cặp (kiến trúc §2.3).
	onGuardBlock = func(agent, reason string, n int32) {
		switch reason {
		case "escalated":
			body := fmt.Sprintf("%s liên tiếp %d lần chạy không mà chưa ghi sản phẩm bắt buộc xuống đĩa, tác vụ lượt này kết thúc, trả lại cho Engine xử lý", agent, n)
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Agent: agent, Summary: "StopGuard leo thang: " + body, Level: "warn"})
			h.notifier.Send(notify.Notification{Kind: notify.KindStopGuard, Level: "warn", Title: "ainovel: StopGuard", Body: body})
		case "hard_stop":
			body := fmt.Sprintf("%s bị provider từ chối trả lời (safety/content_filter), tác vụ lượt này dừng ngay", agent)
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Agent: agent, Summary: "StopGuard leo thang: " + body, Level: "warn"})
			h.notifier.Send(notify.Notification{Kind: notify.KindStopGuard, Level: "warn", Title: "ainovel: StopGuard", Body: body})
		default: // blocked
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Agent: agent,
				Summary: fmt.Sprintf("StopGuard: %s định kết thúc khi chưa hoàn thành sản phẩm bắt buộc, đã chặn và nhắc (liên tiếp lần thứ %d)", agent, n), Level: "info"})
		}
	}
	// Engine: động cơ thực thi xác định (docs/engine-rfc.md). arbiter dùng mô hình Default (hạn chế tạm thời,
	// xem engine-arbiter.md §4.2).
	h.engine = &engine{
		store:           store,
		workers:         workers,
		arbiterModel:    newUsageTrackedModel(models.Default, "arbiter", usage.Record),
		failurePrompt:   bundle.Prompts.ArbiterFailure,
		planStartPrompt: bundle.Prompts.ArbiterPlanStart,
		style:           cfg.Style,
		// Hỏi lại đồng bộ: chặn vòng lặp engine một lượt phán định (vài giây), đổi lấy "can thiệp có hiệu lực trước phần sáng tác sau đó".
		reconsult: h.handleIntervention,
		observer:  h.observer,
		budget:    h.budget,
		gate:      h.gate,
		refresh:   h.refreshWriterRestore,
		emitEvent: h.emitEvent,
		notify: func(kind, level, title, body string) {
			h.notifier.Send(notify.Notification{Kind: kind, Level: level, Title: title, Body: body})
		},
		onPause: func(summary string) { h.abortWithEvent(summary, "warn") },
		onDone:  h.runEnded,
	}

	keepBookLease = true
	return h, nil
}

// ── Vòng đời ──

// PrepareUserRules tạo snapshot quy tắc người dùng của cuốn sách này ở chế độ mới tạo (xác định từ phía khởi động, không vào Run sáng tác chính).
//
// Tham số đầu vào là yêu cầu sáng tác **thô** của người dùng — thứ cần chuẩn hóa là chính quy tắc của người dùng,
// không phải giàn giáo khởi động. Phải gọi một lần trước StartPrepared (cả hai đường tạo mới quick/cocreate đều đi qua đây).
//
// Chuẩn hóa thất bại chỉ hạ cấp không báo lỗi (đường tăng cường); chỉ khi snapshot không thể ghi xuống đĩa mới trả error dừng mở sách —
// các lần chạy tiếp theo sẽ không có nguồn sự thật ổn định (xem thiết kế §Thất bại và hạ cấp).
//
// ctx thuộc về bên gọi (người dùng bấm Dừng thì hủy được); prepareContext áp thêm runCtx và trần thời gian.
func (h *Host) PrepareUserRules(ctx context.Context, rawPrompt string) error {
	if err := h.refuseNewBookOverExisting(); err != nil {
		return err
	}
	// Chuẩn hóa là cuộc gọi LLM đầu tiên của kỳ khởi động: phải hủy được và phải có trần thời gian —
	// llmretry với lỗi retryable (429/5xx/hết giờ) sẽ thử lại mãi tới khi ctx kết thúc,
	// context.Background() trần sẽ khiến provider bị giới hạn tốc độ kéo dài làm kẹt vĩnh viễn ở đây (issue #125).
	// Hết giờ thì rơi vào đường degraded sẵn có: thà hạ cấp thành raw preferences còn hơn chặn việc mở sách.
	ctx, cancel := h.prepareContext(ctx)
	defer cancel()
	svc := userrules.NewService(h.store, h.models.Default, rules.DefaultOptions())
	snap, err := runObservedStep(h.observer, "SYSTEM", "rules", "Chuẩn hóa quy tắc",
		func() (*rules.Snapshot, error) { return svc.Build(ctx, rawPrompt) })
	if err != nil {
		return fmt.Errorf("ghi snapshot quy tắc người dùng thất bại, không thể tiếp tục: %w", err)
	}
	logUserRulesSnapshot(snap)
	// Chuẩn hóa thất bại là hạ cấp im lặng (normalizeOrDegrade) — không báo lỗi nhưng quy tắc chưa được cấu trúc hóa,
	// người dùng có quyền biết yêu cầu của mình chỉ đang có hiệu lực ở dạng nguyên văn.
	if snap != nil && snap.Status == rules.StatusDegraded {
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
			Summary: "Một số quy tắc chưa chuẩn hóa được, đã áp dụng nguyên văn làm sở thích phong cách",
			Detail:  strings.Join(snap.Uncertain, "; ")})
	}
	return nil
}

// prepareContext dẫn xuất context cho các cuộc gọi LLM chuẩn bị: hủy khi bên gọi hủy, khi Host đóng (runCtx)
// hoặc khi chạm trần prepareLLMTimeout.
func (h *Host) prepareContext(ctx context.Context) (context.Context, context.CancelFunc) {
	prepared, cancel := context.WithTimeout(h.runCtx, prepareLLMTimeout)
	stop := context.AfterFunc(ctx, cancel)
	return prepared, func() {
		stop()
		cancel()
	}
}

// PrepareDossier tạo hồ sơ "nhân vật thật" (mỏ neo sự thật) của cuốn sách này khi bắt đầu sáng tác.
// Xác định từ phía khởi động (không qua Engine), gọi một lần trước StartPrepared cùng chỗ với PrepareUserRules.
//
// Khi enabled=false vẫn ghi một hồ sơ tắt để downstream nhất quán (novel_context bỏ qua khi !Enabled).
// Khi bật: chuẩn hóa sourceText người dùng đã duyệt thành dữ kiện có cấu trúc rồi lưu với Confirmed=true.
// Chuẩn hóa thất bại chỉ giáng cấp (giữ tư liệu thô), chỉ lỗi ghi đĩa mới trả error.
func (h *Host) PrepareDossier(ctx context.Context, subject, sourceText string, enabled bool) error {
	// Phải chặn trước khi ghi: nếu không, bấm nhầm "Bắt đầu" sẽ ghi đè hồ sơ của cuốn sách đang có.
	if err := h.refuseNewBookOverExisting(); err != nil {
		return err
	}
	if !enabled {
		return h.store.Dossier.Save(&domain.Dossier{Enabled: false, Fidelity: domain.FidelityAnchored})
	}
	ctx, cancel := h.prepareContext(ctx)
	defer cancel()
	svc := dossier.NewService(h.models.Default)
	d, err := svc.NormalizeSource(ctx, subject, sourceText)
	if err != nil {
		return fmt.Errorf("chuẩn hóa hồ sơ nhân vật thất bại: %w", err)
	}
	d.Enabled = true
	d.Draft = false
	d.Confirmed = true
	if err := h.store.Dossier.Save(&d); err != nil {
		return fmt.Errorf("ghi hồ sơ nhân vật thất bại, không thể tiếp tục: %w", err)
	}
	slog.Info("Đã tạo hồ sơ nhân vật thật", "module", "dossier", "subject", d.Subject, "facts", len(d.Facts))
	return nil
}

// DraftDossier để AI soạn nháp hồ sơ từ tên nhân vật, phục vụ nút "Soạn hồ sơ" trên giao diện.
// KHÔNG ghi store — chỉ trả bản nháp để người dùng duyệt/sửa; hồ sơ chính thức được lưu ở PrepareDossier.
func (h *Host) DraftDossier(ctx context.Context, subject string) (domain.Dossier, error) {
	ctx, cancel := h.prepareContext(ctx)
	defer cancel()
	svc := dossier.NewService(h.models.Default)
	return svc.DraftFromSubject(ctx, subject)
}

// ensureUserRules đảm bảo snapshot tồn tại trên đường khôi phục; thiếu thì tạo theo
// system_defaults + file rules.
func (h *Host) ensureUserRules() {
	// Cùng nguồn với PrepareUserRules: khi thiếu snapshot, GetOrBuild sẽ đi qua Build và gọi LLM,
	// nên cũng phải hủy được + có trần thời gian, nếu không đường khôi phục tái hiện lỗi kẹt câm của issue #125.
	ctx, cancel := h.prepareContext(h.runCtx)
	defer cancel()
	svc := userrules.NewService(h.store, h.models.Default, rules.DefaultOptions())
	snap, err := svc.GetOrBuild(ctx)
	if err != nil {
		slog.Warn("Đọc/tạo snapshot quy tắc người dùng thất bại, runtime sẽ dùng mặc định tích hợp", "module", "rules", "err", err)
		return
	}
	logUserRulesSnapshot(snap)
}

// logUserRulesSnapshot phản hồi khởi động: để người dùng thấy hệ thống hiểu quy tắc như thế nào (dùng lại log, không thêm cơ chế mới).
func logUserRulesSnapshot(snap *rules.Snapshot) {
	if snap == nil {
		return
	}
	slog.Info("Snapshot quy tắc người dùng",
		"module", "rules",
		"status", string(snap.Status),
		"nguon", snap.Sources,
		"cum_tu_cam", len(snap.Structured.ForbiddenPhrases),
		"tu_met_moi", len(snap.Structured.FatigueWords),
	)
	if snap.Status == rules.StatusDegraded {
		slog.Warn("Một số quy tắc không thể phân tích, đang chạy theo raw preferences (có thể tạo lại snapshot)",
			"module", "rules", "uncertain", snap.Uncertain)
	}
}

// StartPrepared bắt đầu sáng tác bằng yêu cầu **thô** của người dùng: phán định plan_start chọn nhà hoạch định và
// mở rộng yêu cầu, kết quả phán định được cố định thành
// sự thật (PlanStartRecord) trước rồi mới khởi động Engine — khôi phục luôn dựa vào sự thật đã ghi đĩa, không làm lại phán định đã có.
// Sự thật đầu vào (StartPrompt) ghi đĩa trước phán định: khi phán định thất bại, nó là căn cứ để engine phán định bù,
// khởi động thất bại vẫn tự chữa được từ mọi lối khôi phục (Resume/tiếp tục), không phải ngõ cụt.
func (h *Host) StartPrepared(rawRequirement string) error {
	h.mu.Lock()
	if h.lifecycle == lifecycleRunning || h.starting {
		h.mu.Unlock()
		return fmt.Errorf("already running")
	}
	if h.cocreating {
		h.mu.Unlock()
		return fmt.Errorf("đang đồng sáng tác giai đoạn, hãy kết thúc đồng sáng tác trước")
	}
	if h.exclusive != "" {
		ex := h.exclusive
		h.mu.Unlock()
		// Chặn trước khi đặt lại tiến độ: startEngine đằng nào cũng từ chối khi có tác vụ độc quyền.
		return fmt.Errorf("đang %s, hãy hoàn tất rồi mới bắt đầu sáng tác", ex)
	}
	h.starting = true
	h.mu.Unlock()
	// Nhả chỗ khi thoát: đường thành công đã đặt lifecycle=running nên cổng vẫn đóng,
	// đường lỗi thì phải nhả để người dùng bấm lại được.
	defer func() {
		h.mu.Lock()
		h.starting = false
		h.mu.Unlock()
	}()

	rawRequirement = strings.TrimSpace(rawRequirement)
	if rawRequirement == "" {
		return fmt.Errorf("prompt is required")
	}
	if err := h.refuseNewBookOverExisting(); err != nil {
		return err
	}
	// Cổng chặn nhập phải đứng trước bước đặt lại tiến độ và phán định khởi động bên dưới: nếu không sẽ phí một lần gọi mô hình, đổi trạng thái của sách nhập dở rồi mới bị chặn.
	if err := h.refuseOverUnfinishedImport(); err != nil {
		return err
	}
	if err := h.budget.Refuse(); err != nil {
		return err
	}
	if err := h.store.Checkpoints.Reset(); err != nil {
		return fmt.Errorf("reset checkpoints: %w", err)
	}
	if err := h.store.Progress.Init(0); err != nil {
		return fmt.Errorf("init progress: %w", err)
	}
	// Sự thật đầu vào ghi đĩa trước phán định: phán định thất bại (mô hình trục trặc...) thì StartPrompt vẫn còn,
	// khi khôi phục/tiếp tục engine dựa vào đó phán định bù (planStartFallback), khởi động thất bại không còn là ngõ cụt.
	if err := h.store.RunMeta.SetStartPrompt(rawRequirement); err != nil {
		return fmt.Errorf("ghi nhận yêu cầu sáng tác: %w", err)
	}

	// Phán định khởi động: thất bại thì báo lỗi rõ ràng và dừng (lúc khởi động người dùng đang có mặt, báo lỗi tốt hơn đoán mò).
	start := time.Now()
	decision, derr := runObservedDecision(h.observer, "Phán định khởi động", func() (arbiter.PlanStartDecision, error) {
		return arbiter.DecidePlanStart(h.runCtx, h.arbiterModel(),
			h.bundle.Prompts.ArbiterPlanStart, rawRequirement, h.cfg.Style)
	})
	rec := storepkg.DecisionRecord{Kind: "plan_start", Decider: "arbiter", Input: rawRequirement,
		Reason: decision.Reason, DurationMs: time.Since(start).Milliseconds()}
	if derr == nil {
		if data, err := json.Marshal(decision); err == nil {
			rec.Decision = data
		}
	} else {
		rec.Error = derr.Error()
	}
	var recErr error
	if rec, recErr = h.store.Decisions.Append(rec); recErr != nil {
		slog.Warn("Ghi nhật ký kiểm toán phán định khởi động thất bại", "module", "host", "err", recErr)
	}
	if derr != nil {
		return fmt.Errorf("phán định khởi động thất bại: %w", derr)
	}
	if err := h.store.RunMeta.SetPlanStart(domain.PlanStartRecord{
		RawPrompt: rawRequirement, Planner: decision.Planner, PlannerTask: decision.Task, DecisionID: rec.ID,
	}); err != nil {
		return fmt.Errorf("ghi nhận phán định khởi động: %w", err)
	}

	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM",
		Summary: fmt.Sprintf("Bắt đầu sáng tác (nhà hoạch định: %s — %s)", decision.Planner, decision.Reason), Level: "info"})
	if !h.startEngine(&flow.Instruction{Agent: decision.Planner, Task: decision.Task, Reason: decision.Reason}) {
		return fmt.Errorf("Engine đang chạy hoặc đang dừng, không thể khởi động sách mới")
	}
	return nil
}

// refuseNewBookOverExisting từ chối mở sách mới trong thư mục đã có chương hoàn thành: StartPrepared sẽ đặt lại
// checkpoints và progress, bấm nhầm là âm thầm xóa sạch chuỗi tiến độ của cả cuốn (điển hình nhất là nhập xong
// còn ở trang chào rồi bấm nhầm Enter). Chỉ xét số chương đã hoàn thành — tàn dư của giai đoạn hoạch định / khởi động
// thất bại chưa có chương nào thì cho qua, giữ đường tự chữa: thử lại Ctrl+S cùng phiên đồng sáng tác và phán định bù khi khôi phục.
func (h *Host) refuseNewBookOverExisting() error {
	progress, err := h.store.Progress.Load()
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if progress == nil || len(progress.CompletedChapters) == 0 {
		return nil
	}
	book, err := h.store.Book.Load()
	if err != nil {
		return err
	}
	if book == nil {
		return fmt.Errorf("thư mục đầu ra đã có chương nhưng thiếu thông tin tác phẩm")
	}
	name := book.Title
	return fmt.Errorf("thư mục đầu ra đã có tiến độ sáng tác %[2]d chương của《%[1]s》, tạo mới sẽ đặt lại tiến độ và checkpoint: muốn viết tiếp hãy dùng lối khôi phục (khởi động lại ứng dụng sẽ tự khôi phục), muốn viết sách mới hãy đổi thư mục đầu ra",
		name, len(progress.CompletedChapters))
}

// refuseOverUnfinishedImport là cổng chặn xuyên qua các lần khởi động lại: khi còn vùng làm việc nhập chưa xong thì cấm
// Engine thường tiêu thụ trạng thái xuất bản dở (RFC §12.5).
func (h *Host) refuseOverUnfinishedImport() error {
	active, done, err := imp.ResumeStatus(h.store)
	if err != nil {
		return fmt.Errorf("đọc trạng thái nhập thất bại, đã chặn sáng tác thường ghi đè sản phẩm hiện có: %w", err)
	}
	if active && !done {
		return errors.New("còn lần nhập tiểu thuyết bên ngoài chưa hoàn tất, hãy chạy /import để khôi phục cho xong rồi mới tiếp tục sáng tác")
	}
	return nil
}

// startEngine là lối khởi động engine thống nhất (Start/Resume/Continue/khởi động lại do can thiệp dùng chung).
// lifecycle phải được đặt thành running trước khi goroutine chạy: engine có thể kết thúc ngay (hoàn thành/không có định tuyến),
// runEnded sẽ đưa lifecycle về trạng thái cuối; nếu đảo thứ tự, runEnded chạy trước rồi ở đây mới ghi running
// thì UI mãi hiện "đang chạy" trong khi engine thực ra đã dừng.
func (h *Host) startEngine(initial *flow.Instruction) bool {
	if err := h.refuseOverUnfinishedImport(); err != nil {
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn", Summary: err.Error()})
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return false
	}
	// Khi tác vụ nền độc quyền (nhập/mô phỏng...) đang chạy, engine không được chạy chen để tránh tranh ghi. Đây là chốt chặn cuối thống nhất của
	// mọi đường khởi động engine (Resume/Continue khởi động lại/tự tiếp sức/next) — kiểm tra ở lối vào là lớp đầu, đây là lớp cuối.
	if h.exclusive != "" {
		return false
	}
	// lifecycle có thể đã là paused nhưng goroutine Engine cũ vẫn đang chạy các defer thoát.
	// Phải đối chiếu cả trạng thái thật của Engine; nếu không sẽ đổi lifecycle về running trong khi start
	// thực chất là no-op, rồi runEnded cũ lại đưa nó về idle.
	if h.engine.isRunning() {
		return false
	}
	previous := h.lifecycle
	h.lifecycle = lifecycleRunning
	if !h.engine.start(initial) {
		h.lifecycle = previous
		return false
	}
	return true
}

// Reopen ép mở lại cuốn sách đã hoàn kết về trạng thái sáng tác. Hoàn kết và mở lại đều là quyết định nặng: hoàn kết có thể do
// kiến trúc sư phán định, mở lại chỉ do người dùng chủ động (/reopen), không qua mô hình phán định. direction khác rỗng thì ghi thành
// can thiệp chờ xử lý, khi khôi phục sẽ được Arbiter phán định rồi tiêm vào trước (cùng kênh với can thiệp lúc dừng máy), sau đó mới chạy tiếp engine (định tuyến cuối tập giao việc mở tập mới).
func (h *Host) Reopen(direction string) error {
	h.mu.Lock()
	switch {
	case h.lifecycle == lifecycleRunning:
		h.mu.Unlock()
		return fmt.Errorf("engine sáng tác đang chạy, không cần mở lại")
	case h.cocreating:
		h.mu.Unlock()
		return fmt.Errorf("đang đồng sáng tác giai đoạn, hãy kết thúc đồng sáng tác trước")
	case h.exclusive != "":
		ex := h.exclusive
		h.mu.Unlock()
		return fmt.Errorf("đang %s, hãy hoàn tất rồi mới mở lại", ex)
	}
	h.mu.Unlock()
	if err := h.requireCleanChapters(); err != nil {
		return err
	}

	if err := h.store.Progress.ReopenContinue(); err != nil {
		return err
	}
	reopenEvent := Event{Time: time.Now(), Category: "SYSTEM", Summary: "Đã mở lại cuốn sách về trạng thái sáng tác (người dùng hủy phán định hoàn kết)", Level: "info"}
	if d := strings.TrimSpace(direction); d != "" {
		reopenEvent.Detail = reopenEvent.Summary + "\nHướng viết tiếp: " + d
	}
	h.emitEvent(reopenEvent)
	if d := strings.TrimSpace(direction); d != "" {
		if err := h.store.RunMeta.SetPendingSteer(d); err != nil {
			return fmt.Errorf("đã mở lại, nhưng ghi nhận hướng viết tiếp thất bại: %v, hãy nhập lại hướng đó ở ô nhập", err)
		}
	}
	return nil
}

// Resume chế độ khôi phục: tạo resume prompt từ checkpoint + progress rồi khởi động.
func (h *Host) Resume() (string, error) {
	h.mu.Lock()
	if h.lifecycle == lifecycleRunning || h.starting {
		h.mu.Unlock()
		return "", fmt.Errorf("already running")
	}
	if h.cocreating {
		h.mu.Unlock()
		return "", fmt.Errorf("đang đồng sáng tác giai đoạn, hãy kết thúc đồng sáng tác trước")
	}
	if h.exclusive != "" {
		ex := h.exclusive
		h.mu.Unlock()
		return "", fmt.Errorf("đang %s, hãy hoàn tất rồi mới khôi phục sáng tác", ex)
	}
	h.mu.Unlock()
	label, err := resumeLabel(h.store)
	if err != nil {
		return "", err
	}
	if label == "" {
		return "", nil // Chế độ tạo mới, không có khôi phục
	}
	if err := h.requireCleanChapters(); err != nil {
		return label, err
	}
	if err := h.budget.Refuse(); err != nil {
		return "", err
	}

	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Khôi phục sáng tác: " + label, Level: "info"})
	for _, w := range h.store.CheckConsistency() {
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Cảnh báo nhất quán: " + w, Level: "warn"})
	}
	// Đảm bảo snapshot quy tắc người dùng tồn tại; đã có thì chỉ là một lần đọc rẻ.
	h.ensureUserRules()
	h.refreshWriterRestore()
	// Can thiệp chờ xử lý (để lại lúc dừng máy / sót lại do sập khi đang phán định) phải được phán định trước khi engine chạy tiếp —
	// nếu không engine có thể kịp viết ra chương trái với can thiệp trước khi có phán định. Thực thi đồng bộ (chặn vài giây là chấp nhận được,
	// UI đã hiện "Khôi phục sáng tác"); doIntervention thành công thì tự xóa PendingSteer và kéo engine lên theo
	// restart=true. Không có can thiệp chờ → chạy tiếp thẳng.
	meta, err := h.store.RunMeta.Load()
	if err != nil {
		return label, fmt.Errorf("đọc can thiệp chờ xử lý: %w", err)
	}
	if meta != nil && meta.PendingSteer != "" {
		if err := h.doIntervention(meta.PendingSteer, true); err != nil {
			return label, err
		}
	} else {
		// Chỉ khôi phục sự thật, không khôi phục hội thoại (RFC §6): Engine tính lại định tuyến từ store rồi chạy tiếp.
		if !h.startEngine(nil) {
			return label, fmt.Errorf("Engine đang hoàn tất lần dừng trước, hãy thử khôi phục lại sau giây lát")
		}
	}
	// lifecycle do startEngine / runEnded quản lý, ở đây không ghi đè nữa —
	// khi engine kết thúc ngay (sách đã hoàn thành...) thì ghi đè sẽ kéo trạng thái cuối về running.
	return label, nil
}

// handleIntervention khớp với callback hỏi lại không có giá trị trả về của Engine; lỗi đã được doIntervention phát thành sự kiện.
func (h *Host) handleIntervention(text string) {
	_ = h.doIntervention(text, false)
}

// doIntervention là đường phán định thống nhất cho can thiệp của người dùng: Collect → Decide → thực thi.
// Tuần tự FIFO (mỗi thời điểm nhiều nhất một lượt hỏi đang bay); answer/rules thực thi ngay, các động tác điều khiển
// (hold/reopen/dispatch) thì xếp hàng chờ commit ở biên khi engine đang chạy, thực thi ngay khi dừng máy.
// restart=true (ngữ nghĩa Continue) thì xử lý can thiệp xong đảm bảo engine chạy.
func (h *Host) doIntervention(text string, restart bool) error {
	h.interMu.Lock()
	defer h.interMu.Unlock()

	// Bảo vệ khi sập: lưu bền vững trước khi phán định (PendingSteer), áp dụng thành công hoặc đã báo lỗi trực tiếp thì xóa nguyên tử
	// (ClearHandledSteer đồng thời đặt lại FlowSteering). Sập giữa lúc phán định → lần Resume sau phát lại.
	if err := h.store.RunMeta.SetPendingSteer(text); err != nil {
		wrapped := fmt.Errorf("lưu bền vững can thiệp thất bại, đã dừng phán định: %w", err)
		h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Agent: "arbiter",
			Summary: wrapped.Error(), Detail: wrapped.Error(), Level: "error"})
		return wrapped
	}
	clearPending := func() error {
		if err := h.store.ClearHandledSteer(); err != nil {
			return fmt.Errorf("xóa can thiệp đã xử lý thất bại: %w", err)
		}
		return nil
	}

	facts, err := arbiter.CollectInterventionFacts(h.store)
	if err != nil {
		wrapped := fmt.Errorf("thu thập sự kiện cho can thiệp thất bại, chưa gọi Arbiter: %w", err)
		h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Agent: "arbiter",
			Summary: wrapped.Error(), Detail: wrapped.Error(), Level: "error"})
		return wrapped
	}
	facts.Running = h.engine.isRunning()

	start := time.Now()
	decision, derr := runObservedDecision(h.observer, "Phán định can thiệp", func() (arbiter.InterventionDecision, error) {
		return arbiter.DecideIntervention(h.runCtx, h.arbiterModel(),
			h.bundle.Prompts.ArbiterIntervention, facts, text)
	})

	rec := storepkg.DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: text,
		Reason: decision.Reason, DurationMs: time.Since(start).Milliseconds()}
	if cp := h.store.Checkpoints.LatestGlobal(); cp != nil {
		rec.CheckpointSeq = cp.Seq
	}
	if data, err := json.Marshal(facts); err == nil {
		rec.Facts = data
	}
	if derr == nil {
		if data, err := json.Marshal(decision); err == nil {
			rec.Decision = data
		}
	} else {
		rec.Error = derr.Error()
	}
	if _, err := h.store.Decisions.Append(rec); err != nil {
		wrapped := fmt.Errorf("ghi nhật ký kiểm toán phán định can thiệp thất bại, từ chối thực thi: %w", err)
		h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Agent: "arbiter",
			Summary: wrapped.Error(), Detail: wrapped.Error(), Level: "error"})
		return wrapped
	}

	if derr != nil {
		// Thà không làm còn hơn làm sai: không sinh ra bất kỳ lần ghi nào. Lỗi gọi và
		// lỗi kiểm tra đầu ra dùng chung một kênh error, phải hiện lại nguyên văn, không được ngụy trang chung thành "không hiểu được".
		// Đã báo trực tiếp → xóa pending (nếu không lần Resume sau sẽ tự phát lại đúng can thiệp thất bại đó).
		h.emitEvent(newInterventionFailureEvent(derr))
		if err := clearPending(); err != nil {
			return fmt.Errorf("%v; %w", derr, err)
		}
		return derr
	}

	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Phán định: " + decision.Reason, Level: "info"})
	if decision.Answer != "" {
		h.emitEvent(Event{Time: time.Now(), Category: "ANSWER", Agent: "arbiter", Summary: decision.Answer, Detail: decision.Answer, Level: "info"})
	}
	// Bất kỳ động tác nào lưu thất bại → giữ PendingSteer (khi khôi phục phát lại cả câu và phán định lại;
	// hold/reopen idempotent, dispatch hỏi lại theo sự kiện mới nên phát lại an toàn).
	var actionErr error
	if decision.Rules != "" {
		if snap, _, err := h.userRules.AddRuntimeRule(h.runCtx, decision.Rules); err != nil {
			h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Summary: "Ghi quy tắc viết thất bại: " + err.Error(), Level: "error"})
			actionErr = err
		} else if snap != nil {
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Quy tắc viết đã được cập nhật và lưu lại", Level: "info"})
		}
	}

	if decision.Hold != nil || decision.Reopen != nil || decision.Dispatch != nil {
		op := controlOp{hold: decision.Hold, reopen: decision.Reopen, dispatch: decision.Dispatch, text: text, facts: facts}
		if !h.engine.enqueue(op) {
			// Engine không chạy: thực thi ngay; lưu thất bại → giữ PendingSteer, khi khôi phục phát lại cả can thiệp.
			if err := h.engine.applyControlOp(context.Background(), op); err != nil {
				h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
					Summary: "Thực thi can thiệp thất bại, đã giữ lại; sẽ tự thử lại khi khôi phục/tiếp tục"})
				return err
			}
			// reopen/dispatch thể hiện ý muốn tiếp tục sáng tác, kéo engine lên.
			if decision.Reopen != nil || decision.Dispatch != nil {
				restart = true
			}
		}
	}
	if actionErr != nil {
		// Giữ PendingSteer: khi khôi phục/tiếp tục phát lại cả câu và phán định lại.
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
			Summary: "Một phần can thiệp chưa thành công, đã giữ can thiệp lại; sẽ tự thử lại khi khôi phục/tiếp tục"})
		return actionErr
	}
	// Các động tác đã áp dụng/xếp hàng thành công, xóa bảo vệ sập (sau khi xếp hàng, thất bại phía engine hoặc race lúc thoát do engine
	// ghi trả PendingSteer lo liệu).
	if err := clearPending(); err != nil {
		h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Level: "error", Summary: err.Error()})
		return err
	}

	if restart && !h.engine.isRunning() {
		if err := h.budget.Refuse(); err != nil {
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: err.Error(), Level: "warn"})
			return err
		}
		h.refreshWriterRestore()
		if !h.startEngine(nil) {
			// Lúc này can thiệp đã có hiệu lực và đã xóa PendingSteer, chỉ là engine chưa kéo lên ngay được — không được nói dối là "đã lưu".
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
				Summary: "Can thiệp đã có hiệu lực nhưng Engine chưa chạy tiếp ngay được; hãy tiếp tục ở ô nhập sau giây lát hoặc khởi động lại ứng dụng để khôi phục"})
			return fmt.Errorf("can thiệp đã có hiệu lực nhưng Engine chưa chạy tiếp ngay được")
		}
	}
	return nil
}

func newInterventionFailureEvent(err error) Event {
	detail := err.Error()
	return Event{
		Time:     time.Now(),
		Category: "ERROR",
		Agent:    "arbiter",
		Summary:  "Phán định can thiệp thất bại: " + detail + " (chưa thay đổi gì)",
		Detail:   detail,
		Kind:     errorKind(err, detail),
		Level:    "error",
	}
}

// arbiterModel trả về mô hình phán định có theo dõi mức dùng (token/chi phí vào hệ thống ngân sách và usage).
func (h *Host) arbiterModel() agentcore.ChatModel {
	return newUsageTrackedModel(h.models.Default, "arbiter", h.usage.Record)
}

// Continue được gọi khi người dùng nhập ở khung nhập sau khi dừng máy: phán định can thiệp + đảm bảo engine chạy lại.
func (h *Host) Continue(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("text is required")
	}
	h.mu.Lock()
	if h.starting {
		h.mu.Unlock()
		return fmt.Errorf("đang khởi động sáng tác, hãy chờ giây lát")
	}
	if h.cocreating {
		h.mu.Unlock()
		return fmt.Errorf("đang đồng sáng tác giai đoạn, hãy kết thúc đồng sáng tác trước")
	}
	if h.exclusive != "" {
		ex := h.exclusive
		h.mu.Unlock()
		// Trong lúc có tác vụ độc quyền phải chặn trước khi phán định: nếu không Arbiter đã đổi PendingSteer/quy tắc/trạng thái điều khiển rồi engine mới bị cổng chặn.
		return fmt.Errorf("đang %s, hãy hoàn tất rồi mới tiếp tục sáng tác", ex)
	}
	h.mu.Unlock()
	if err := h.requireCleanChapters(); err != nil {
		return err
	}
	if err := h.budget.Refuse(); err != nil {
		return err
	}

	err, launched := h.runAsync(func() error {
		h.emitEvent(Event{Time: time.Now(), Category: "USER", Summary: "[Tiếp tục] " + text, Level: "info"})
		return h.doIntervention(text, true)
	})
	if !launched {
		return fmt.Errorf("Host đang đóng, không thể tiếp tục sáng tác")
	}
	return err
}

// SetAdvanceMode chuyển chế độ tiến chương một cách xác định. Nó chỉ ghi ý định vận hành của người dùng,
// không gọi Arbiter, cũng không ngầm khởi động Engine đã tạm dừng.
func (h *Host) SetAdvanceMode(mode domain.ChapterAdvanceMode) error {
	h.interMu.Lock()
	defer h.interMu.Unlock()
	if err := h.store.RunMeta.SetAdvanceMode(mode); err != nil {
		return err
	}
	label := "tự động tiến"
	if mode == domain.ChapterAdvanceReview {
		label = "nghiệm thu từng chương"
	}
	summary := "Đã chuyển chế độ tiến chương sang " + label
	h.mu.Lock()
	state := h.lifecycle
	h.mu.Unlock()
	if mode == domain.ChapterAdvanceAuto && state != lifecycleRunning && state != lifecycleCompleted {
		summary += "; hiện vẫn đang tạm dừng, nhập lệnh tiếp tục để chạy lại"
	}
	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: "info"})
	return nil
}

// AdvanceOneChapter cấp phép đúng một chương cụ thể ở chế độ nghiệm thu từng chương rồi khởi động Engine.
func (h *Host) AdvanceOneChapter() error {
	h.interMu.Lock()
	defer h.interMu.Unlock()

	h.mu.Lock()
	running, cocreating, ex := h.lifecycle == lifecycleRunning, h.cocreating, h.exclusive
	h.mu.Unlock()
	if running || h.engine.isRunning() {
		return fmt.Errorf("sáng tác vẫn đang chạy hoặc đang hoàn tất việc tạm dừng, hãy chạy /next sau giây lát")
	}
	if cocreating {
		return fmt.Errorf("đang đồng sáng tác giai đoạn, hãy kết thúc đồng sáng tác trước")
	}
	if ex != "" {
		return fmt.Errorf("đang %s, hãy hoàn tất rồi mới chạy /next", ex)
	}
	if err := h.requireCleanChapters(); err != nil {
		return err
	}
	meta, err := h.store.RunMeta.Load()
	if err != nil {
		return err
	}
	if meta == nil {
		return fmt.Errorf("RunMeta chưa được khởi tạo")
	}
	if meta.AdvanceMode != domain.ChapterAdvanceReview {
		return fmt.Errorf("/next chỉ dùng ở chế độ nghiệm thu từng chương, hãy chạy /review on trước")
	}
	if meta.AdvanceHold != nil {
		return fmt.Errorf("vẫn còn ý định tạm dừng một lần chờ xử lý (%s), hãy khôi phục hoặc hoàn tất can thiệp hiện tại trước", meta.AdvanceHold.Reason)
	}
	if err := h.budget.Refuse(); err != nil {
		return err
	}
	progress, err := h.store.Progress.Load()
	if err != nil {
		return err
	}
	if progress == nil || progress.Phase != domain.PhaseWriting {
		phase := "<nil>"
		if progress != nil {
			phase = string(progress.Phase)
		}
		return fmt.Errorf("giai đoạn hiện tại không thể cấp phép chương mới (phase=%s)", phase)
	}
	target := progress.NextChapter()
	if target <= 0 {
		return fmt.Errorf("không suy ra được chương kế tiếp từ tiến độ hiện tại")
	}
	if err := h.store.RunMeta.GrantAdvancePermit(target); err != nil {
		return err
	}
	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM",
		Summary: fmt.Sprintf("Đã cho phép viết chương %d; sau khi chương này được commit sẽ hoàn tất phần thẩm định và bảo trì cấu trúc cung/tập cần thiết rồi lại chờ cho phép", target), Level: "info"})
	h.refreshWriterRestore()
	if !h.startEngine(nil) {
		// Giấy phép lưu bền vững theo số chương và idempotent với cùng đích, nên bên gọi thử lại sau không bị cấp phép trùng.
		return fmt.Errorf("giấy phép chương đã lưu nhưng Engine vẫn đang hoàn tất lần dừng trước; hãy thử lại /next sau giây lát")
	}
	return nil
}

// Steer gửi can thiệp của người dùng (dùng được bất cứ lúc nào khi đang chạy; khi dừng máy thì phán định xong mới tùy động tác mà quyết định có kéo engine lên không).
// Đây là cuộc gọi CHẶN tới khi có kết quả phán định: TUI chờ qua tea.Cmd nên nhận được lỗi phán định/lưu trữ thật mà không treo giao diện.
func (h *Host) Steer(text string) error {
	err, launched := h.runAsync(func() error {
		h.emitEvent(Event{Time: time.Now(), Category: "USER", Summary: "[Người dùng can thiệp] " + text, Level: "info"})
		return h.doIntervention(text, false)
	})
	if !launched {
		return fmt.Errorf("Host đang đóng, không thể gửi can thiệp")
	}
	return err
}

// Abort tạm dừng vòng lặp engine hiện tại.
func (h *Host) Abort() bool {
	return h.abortWithEvent("Người dùng tạm dừng sáng tác thủ công", "warn")
}

// abortWithEvent thực thi tạm dừng với sự kiện lý do được chỉ định. Dừng máy do ngân sách và tạm dừng thủ công dùng chung cơ chế dừng,
// chỉ khác văn bản sự kiện (dừng do ngân sách = lệnh Abort người dùng ký trước, ngữ nghĩa tương đương tạm dừng thủ công).
func (h *Host) abortWithEvent(summary, level string) bool {
	h.mu.Lock()
	running := h.lifecycle == lifecycleRunning
	if running {
		h.lifecycle = lifecyclePaused
	}
	cancelExclusive := h.exclusiveCancel
	h.mu.Unlock()
	if running {
		h.engine.abort()
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: level})
		return true
	}
	// Engine không chạy nhưng tác vụ độc quyền (nhập...) đang chạy: nó cũng đang tốn tiền, dừng cứng do ngân sách / tạm dừng thủ công
	// phải dừng được nó — nếu không chính sách ngân sách vô nghĩa với việc nhập (docs/import-pipeline.md §13.1).
	if cancelExclusive != nil {
		cancelExclusive()
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: level})
		return true
	}
	return false
}

// Close kết thúc engine và đóng các kênh sự kiện.
//
// Ngữ nghĩa persistence Usage: hủy autoSaveLoop trước (nó tự flush trạng thái dirty lần cuối),
// rồi bổ sung một SaveNow đồng bộ để kết thúc. Vài trăm token cuối của cuộc gọi LLM in-flight bị mất
// sau khi kết thúc sẽ được session jsonl replay tự bù ở lần khởi động tiếp theo.
func (h *Host) Close() {
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closing = true
		cancelExclusive := h.exclusiveCancel
		h.mu.Unlock()

		if h.runCancel != nil {
			h.runCancel() // Ngắt các cuộc gọi phán định phía host đang bay và việc chuyển tiếp của supervisor
		}
		if cancelExclusive != nil {
			cancelExclusive()
		}
		h.engine.abort()
		h.engine.wait()
		h.asyncWG.Wait()

		if h.usageCancel != nil {
			h.usageCancel()
			h.usageCancel = nil
		}
		h.usage.WaitAutoSave()
		if err := h.usage.SaveNow(); err != nil {
			slog.Warn("Ghi usage trước khi thoát thất bại", "module", "usage", "err", err)
		}
		h.closeOutputChannels()
		if err := h.bookLease.Close(); err != nil {
			slog.Error("Nhả quyền chiếm thư mục tiểu thuyết thất bại", "module", "host", "dir", h.cfg.OutputDir, "err", err)
		}
		if h.logCleanup != nil {
			h.logCleanup()
			h.logCleanup = nil
		}
	})
}

// FileLogError trả về lỗi khởi tạo log ra tệp ở giai đoạn dựng; không đổi trong suốt vòng đời Host.
func (h *Host) FileLogError() error {
	return h.fileLogErr
}

// runEnded được engine.onDone gọi lại khi vòng lặp engine kết thúc (bất kỳ lý do nào): định trạng thái cuối theo sự thật trong store.
//   - Phase=Complete  → đánh dấu completed, phát sự kiện "sáng tác hoàn thành"
//   - Khác            → đánh dấu idle/paused, phát sự kiện "sáng tác dừng"
func (h *Host) runEnded() {
	h.observer.finalize()

	h.mu.Lock()
	progress, err := h.store.Progress.Load()
	if err != nil {
		if h.lifecycle == lifecycleRunning {
			h.lifecycle = lifecycleIdle
		}
		h.mu.Unlock()
		h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Level: "error",
			Summary: "Đọc tiến độ thất bại khi engine kết thúc: " + err.Error()})
		h.signalDone()
		return
	}
	book, err := h.store.Book.Load()
	if err != nil {
		h.lifecycle = lifecycleIdle
		h.mu.Unlock()
		h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Level: "error",
			Summary: "Đọc thông tin tác phẩm thất bại khi engine kết thúc: " + err.Error()})
		h.signalDone()
		return
	}
	if progress != nil && progress.Phase == domain.PhaseComplete {
		if book == nil {
			h.lifecycle = lifecycleIdle
			h.mu.Unlock()
			h.emitEvent(Event{Time: time.Now(), Category: "ERROR", Level: "error",
				Summary: "Thiếu thông tin tác phẩm khi engine kết thúc"})
			h.signalDone()
			return
		}
		h.lifecycle = lifecycleCompleted
		// Tổng kết khi hoàn thành: sinh xác định (store đã có đủ sự thật, không tốn lần gọi LLM nào; cuối RFC).
		summary := completionSummary(*progress, *book)
		h.mu.Unlock()
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: "success"})
		h.notifier.Send(notify.Notification{
			Kind: notify.KindRunEnd, Level: "info", Title: "ainovel: sáng tác hoàn thành",
			Body: h.runEndBody("", summary),
		})
	} else {
		wasRunning := h.lifecycle == lifecycleRunning
		if wasRunning {
			h.lifecycle = lifecycleIdle
		}
		completed := 0
		title := ""
		if progress != nil {
			completed = len(progress.CompletedChapters)
		}
		if book != nil {
			title = book.Title
		}
		h.mu.Unlock()
		if wasRunning {
			summary := fmt.Sprintf("Engine dừng (đã hoàn thành %d chương)", completed)
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: summary, Level: "warn"})
			h.notifier.Send(notify.Notification{
				Kind: notify.KindRunEnd, Level: "warn", Title: "ainovel: sáng tác dừng",
				Body: h.runEndBody(title, summary),
			})
		}
	}

	h.signalDone()
}

// signalDone báo một lượt chạy đã kết thúc. Phải đi qua cùng cổng chắn với emit*: nếu kênh đã đóng,
// một `h.done <- struct{}{}` trong select vẫn panic.
func (h *Host) signalDone() {
	h.outputMu.RLock()
	defer h.outputMu.RUnlock()
	if h.outputClosed {
		return
	}
	select {
	case h.done <- struct{}{}:
	default:
	}
}

// runEndBody lắp ráp nội dung thông báo run_end: tên sách + tóm tắt tiến độ + chi phí lũy kế.
func (h *Host) runEndBody(title, summary string) string {
	if name := strings.TrimSpace(title); name != "" {
		summary = "《" + name + "》" + summary
	}
	cost, _, _, _, _ := h.usage.Totals()
	if cost > 0 {
		summary += fmt.Sprintf(" · Chi phí $%.2f", cost)
	}
	return summary
}

// ── Kênh ──

// StreamClearSentinel gửi một tin duy nhất qua streamCh để báo hiệu "xóa round streaming hiện tại".
// Không dùng clearCh riêng nữa — hai kênh không có thứ tự khiến ✻ header thường rơi vào cuối round trước.
const StreamClearSentinel = "\x00\x00CLEAR\x00\x00"

func (h *Host) Events() <-chan Event  { return h.events }
func (h *Host) Stream() <-chan string { return h.streamCh }
func (h *Host) Done() <-chan struct{} { return h.done }
func (h *Host) Dir() string           { return h.store.Dir() }

// ── Phát sự kiện ──

func (h *Host) emitEvent(ev Event) {
	h.outputMu.RLock()
	defer h.outputMu.RUnlock()
	if h.outputClosed {
		return
	}
	// Khóa đọc bảo đảm sự kiện trước khi đóng được ghi trọn vẹn; sự kiện sau khi đóng bị từ chối thẳng.
	LogEvent(ev)
	select {
	case h.events <- ev:
	default:
		select {
		case <-h.events:
		default:
		}
		select {
		case h.events <- ev:
		default:
		}
	}
}

func (h *Host) emitDelta(delta string) {
	h.outputMu.RLock()
	defer h.outputMu.RUnlock()
	if h.outputClosed {
		return
	}
	select {
	case h.streamCh <- delta:
	default:
		select {
		case <-h.streamCh:
		default:
		}
		select {
		case h.streamCh <- delta:
		default:
		}
	}
}

func (h *Host) closeOutputChannels() {
	h.outputMu.Lock()
	defer h.outputMu.Unlock()
	if h.outputClosed {
		return
	}
	h.outputClosed = true
	close(h.done)
	close(h.events)
	close(h.streamCh)
}

func (h *Host) emitClear() {
	// Đi qua streamCh bằng "sentinel", đảm bảo đến TUI theo thứ tự trên cùng một kênh với emitDelta.
	h.emitDelta(StreamClearSentinel)
}

// ── Snapshot (Tổng hợp trạng thái TUI) ──

func (h *Host) Snapshot() UISnapshot {
	h.mu.Lock()
	state := h.lifecycle
	provider, model, _ := h.models.CurrentSelection("default")
	modelWindow, _ := h.cfg.ResolveContextWindow(provider, model)
	thinkingLevel := h.cfg.ResolveReasoningEffort("default")
	style := h.cfg.Style
	h.mu.Unlock()

	// Phân giải động cửa sổ ngữ cảnh của mô hình hiện tại, Snapshot lần tiếp theo sau khi /model hoặc /config chuyển sẽ tự phản ánh.
	cost, tokIn, tokOut, cacheRead, cacheWrite := h.usage.Totals()
	saved := h.usage.SavedUSD()
	overallCapable := h.usage.OverallCacheCapable()
	recentRead, recentInput, recentSamples := h.usage.OverallRecent()
	perAgent := h.usage.PerAgent()
	cacheStats := make([]AgentCacheStat, 0, len(perAgent))
	for _, a := range perAgent {
		cacheStats = append(cacheStats, AgentCacheStat{
			Role:            a.Role,
			Input:           a.Input,
			Output:          a.Output,
			CacheRead:       a.CacheRead,
			CacheWrite:      a.CacheWrite,
			Cost:            a.Cost,
			Saved:           a.Saved,
			CacheCapable:    a.CacheCapable,
			RecentCacheRead: a.RecentCacheRead,
			RecentInput:     a.RecentInput,
			RecentSamples:   a.RecentSamples,
		})
	}
	perModel := h.usage.PerModel()
	modelStats := make([]AgentCacheStat, 0, len(perModel))
	for _, a := range perModel {
		modelStats = append(modelStats, AgentCacheStat{
			Model:        a.Model,
			Input:        a.Input,
			Output:       a.Output,
			CacheRead:    a.CacheRead,
			CacheWrite:   a.CacheWrite,
			Cost:         a.Cost,
			Saved:        a.Saved,
			CacheCapable: a.CacheCapable,
		})
	}

	snap := UISnapshot{
		Provider:               provider,
		ModelName:              model,
		ModelContextWindow:     modelWindow,
		ThinkingLevel:          thinkingLevel,
		Style:                  style,
		RuntimeState:           string(state),
		IsRunning:              state == lifecycleRunning,
		TotalInputTokens:       tokIn,
		TotalOutputTokens:      tokOut,
		TotalCacheReadTokens:   cacheRead,
		TotalCacheWriteTokens:  cacheWrite,
		TotalCostUSD:           cost,
		TotalSavedUSD:          saved,
		BudgetLimitUSD:         h.budget.Limit(),
		OverallCacheCapable:    overallCapable,
		OverallRecentCacheRead: recentRead,
		OverallRecentInput:     recentInput,
		OverallRecentSamples:   recentSamples,
		TotalCacheBreaks:       h.usage.OverallCacheBreaks(),
		CachePerAgent:          cacheStats,
		CachePerModel:          modelStats,
		MissingAssistantUsage:  h.usage.MissingAssistantUsage(),
	}

	if book, _ := h.store.Book.Load(); book != nil {
		snap.BookTitle = book.Title
		snap.Synopsis = utils.TruncateRunes(book.Synopsis, 200)
	}
	progress, _ := h.store.Progress.Load()
	if progress != nil {
		snap.Phase = string(progress.Phase)
		snap.Flow = string(progress.Flow)
		snap.CurrentChapter = progress.CurrentChapter
		snap.TotalChapters = progress.TotalChapters
		snap.CompletedCount = len(progress.CompletedChapters)
		snap.TotalWordCount = progress.TotalWordCount
		snap.InProgressChapter = progress.InProgressChapter
		snap.PendingRewrites = progress.PendingRewrites
		snap.RewriteReason = progress.RewriteReason
		snap.Layered = progress.Layered
		if progress.CurrentVolume > 0 {
			snap.CurrentVolumeArc = fmt.Sprintf("Tập %d·Cung %d", progress.CurrentVolume, progress.CurrentArc)
		}
	}
	if meta, _ := h.store.RunMeta.Load(); meta != nil {
		snap.PendingSteer = meta.PendingSteer
		snap.AdvanceMode = string(meta.AdvanceMode)
		snap.AdvancePermitChapter = meta.AdvancePermitChapter
		if meta.AdvanceHold != nil {
			snap.HasAdvanceHold = true
			snap.AdvanceHoldReason = meta.AdvanceHold.Reason
		}
	}

	snap.Agents = h.observer.agentSnapshots()
	snap.StatusLabel = deriveStatusLabel(snap)

	// Nhãn khôi phục
	if label, err := resumeLabel(h.store); err == nil && label != "" {
		snap.RecoveryLabel = label
	}

	h.fillDetails(&snap, progress)

	return snap
}

// fillDetails điền khu vực chi tiết: thiết định, nhân vật, commit/review/tóm tắt gần nhất.
func (h *Host) fillDetails(snap *UISnapshot, progress *domain.Progress) {
	if premise, _ := h.store.Outline.LoadPremise(); premise != "" {
		snap.Premise = utils.TruncateRunes(premise, 80)
	}
	if outline, _ := h.store.Outline.LoadOutline(); len(outline) > 0 {
		completed := make(map[int]struct{})
		if progress != nil {
			completed = make(map[int]struct{}, len(progress.CompletedChapters))
			for _, chapter := range progress.CompletedChapters {
				completed[chapter] = struct{}{}
			}
		}
		for _, e := range outline {
			title := e.Title
			if _, ok := completed[e.Chapter]; ok {
				committedTitle, err := h.store.Summaries.LoadSummaryTitle(e.Chapter)
				if err != nil {
					slog.Warn("Chiếu tiêu đề chương thất bại", "module", "host.snapshot", "chapter", e.Chapter, "err", err)
				} else if strings.TrimSpace(committedTitle) != "" {
					title = committedTitle
				}
			}
			snap.Outline = append(snap.Outline, OutlineSnapshot{
				Chapter: e.Chapter, Title: title, CoreEvent: e.CoreEvent,
			})
		}
	}
	if progress != nil && progress.Layered {
		if compass, _ := h.store.Outline.LoadCompass(); compass != nil {
			snap.CompassDirection = compass.EndingDirection
			snap.CompassScale = compass.EstimatedScale
		}
		if volumes, _ := h.store.Outline.LoadLayeredOutline(); len(volumes) > 0 {
			for _, v := range volumes {
				if v.Index > progress.CurrentVolume {
					snap.NextVolumeTitle = v.Title
					break
				}
			}
		}
	}
	if chars, _ := h.store.Characters.Load(); len(chars) > 0 {
		for _, c := range chars {
			label := c.Name
			if c.Role != "" {
				label += " (" + c.Role + ")"
			}
			snap.Characters = append(snap.Characters, label)
		}
	}
	if progress != nil && len(progress.CompletedChapters) > 0 {
		cast, err := h.store.BuildCast(progress.CompletedChapters)
		if err != nil {
			slog.Warn("Chiếu danh sách nhân vật phụ thất bại", "module", "host.snapshot", "err", err)
		}
		snap.SupportingCount = len(cast)
		recent := domain.RecentCast(cast, 5)
		for _, e := range recent {
			label := e.Name
			if e.BriefRole != "" {
				label += " (" + e.BriefRole + ")"
			}
			snap.RecentSupporting = append(snap.RecentSupporting, label)
		}
	}
	if progress != nil && len(progress.CompletedChapters) > 0 {
		lastCh := progress.CompletedChapters[len(progress.CompletedChapters)-1]
		wc := progress.ChapterWordCounts[lastCh]
		snap.LastCommitSummary = fmt.Sprintf("Chương %d %d chữ", lastCh, wc)
	}
	currentCh := 1
	if progress != nil && len(progress.CompletedChapters) > 0 {
		currentCh = progress.CompletedChapters[len(progress.CompletedChapters)-1]
	}
	if review, err := h.store.World.LoadLastReview(currentCh); err == nil && review != nil {
		snap.LastReviewSummary = fmt.Sprintf("verdict=%s %d vấn đề", review.Verdict, len(review.Issues))
		if len(review.AffectedChapters) > 0 {
			snap.LastReviewSummary += fmt.Sprintf(" ảnh hưởng %v", review.AffectedChapters)
		}
	}
	if cp := h.store.Checkpoints.LatestGlobal(); cp != nil {
		snap.LastCheckpointName = fmt.Sprintf("%s.%s", cp.Scope, cp.Step)
	}
	if progress != nil {
		for i := len(progress.CompletedChapters) - 1; i >= 0 && len(snap.RecentSummaries) < 2; i-- {
			ch := progress.CompletedChapters[i]
			if summary, err := h.store.Summaries.LoadSummary(ch); err == nil && summary != nil {
				snap.RecentSummaries = append(snap.RecentSummaries,
					fmt.Sprintf("Chương %d: %s", ch, utils.TruncateRunes(summary.Summary, 50)))
			}
		}
	}
}

func deriveStatusLabel(s UISnapshot) string {
	switch {
	case s.Phase == string(domain.PhaseComplete):
		return "COMPLETE"
	case s.Flow == string(domain.FlowReviewing):
		return "REVIEW"
	case s.Flow == string(domain.FlowRewriting) || s.Flow == string(domain.FlowPolishing):
		return "REWRITE"
	case s.RuntimeState == "running":
		return "RUNNING"
	default:
		return "READY"
	}
}

// ── Quản lý mô hình ──

func (h *Host) ConfiguredProviders() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	providers := make([]string, 0, len(h.cfg.Providers))
	for name := range h.cfg.Providers {
		providers = append(providers, name)
	}
	sort.Strings(providers)
	return providers
}

func (h *Host) ConfiguredModels(provider string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg.CandidateModels(provider)
}

func (h *Host) CurrentModelSelection(role string) (string, string, bool) {
	return h.models.CurrentSelection(role)
}

func (h *Host) SwitchModel(role, provider, model string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if provider == "" || model == "" {
		return fmt.Errorf("provider and model are required")
	}
	if err := h.models.Swap(role, provider, model); err != nil {
		return err
	}
	if role == "" || role == "default" {
		h.cfg.Provider = provider
		h.cfg.ModelName = model
	} else {
		if h.cfg.Roles == nil {
			h.cfg.Roles = make(map[string]bootstrap.RoleConfig)
		}
		rc := h.cfg.Roles[role]
		rc.Provider = provider
		rc.Model = model
		h.cfg.Roles[role] = rc
	}
	// Đổi mô hình không sửa ý định cường độ suy luận đã lưu: chỉ kẹp theo năng lực mô hình mới khi phát xuống.
	if h.configPath != "" {
		if err := bootstrap.SaveConfig(h.configPath, h.cfg); err != nil {
			slog.Warn("Lưu cấu hình thất bại", "module", "host", "err", err)
		}
	}
	h.applyThinkingLocked(role)
	// Khi chuyển sang mô hình chưa đăng ký, in một dòng warn nhắc người dùng đang dùng dự phòng 128k — truyện dài dễ bị nén sớm.
	logRole := role
	if logRole == "" {
		logRole = "default"
	}
	window, source := h.cfg.ResolveContextWindow(provider, model)
	bootstrap.LogContextWindowChoice(logRole, model, window, source)

	// Không có ngữ cảnh thường trú cần đồng bộ: ContextManager của writer/architect/editor đi qua
	// ContextManagerFactory, lần spawn sau tự dựng lại theo cửa sổ của mô hình mới.

	h.emitEvent(Event{
		Time:     time.Now(),
		Category: "SYSTEM",
		Summary:  fmt.Sprintf("Đã chuyển mô hình: %s → %s/%s", role, provider, model),
		Level:    "info",
	})
	return nil
}

// concreteThinkingRoles là các role cụ thể có thể áp dụng cường độ suy luận (nhất quán với định tuyến của agents.ApplyThinking).
// Khi chỉnh default thì áp dụng lại lần lượt theo ResolveReasoningEffort của từng role.
var concreteThinkingRoles = []string{"architect", "writer", "editor"}

// CurrentThinking trả về chuỗi gốc cường độ suy luận đang có hiệu lực của một role (để panel /model đồng bộ giá trị hiện tại).
func (h *Host) CurrentThinking(role string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg.ResolveReasoningEffort(strings.ToLower(strings.TrimSpace(role)))
}

func (h *Host) AvailableThinking(role string) []agentcore.ThinkingLevel {
	h.mu.Lock()
	model := h.models.ForRole(strings.ToLower(strings.TrimSpace(role)))
	h.mu.Unlock()
	return agents.AvailableThinkingForModel(model)
}

// resolveThinkingForRoleLocked tính cường độ suy luận thực sự có hiệu lực của một role: lấy ý định gốc
// (ResolveReasoningEffort: cấp role → mặc định cấp cao nhất), rồi kẹp theo năng lực mô hình hiện tại của role đó.
// Việc kẹp chỉ xảy ra trên "đường có hiệu lực" này, không ghi ngược cấu hình — phần lưu trữ luôn giữ ý định gốc của người dùng.
func (h *Host) resolveThinkingForRoleLocked(role string) agentcore.ThinkingLevel {
	parsed, _ := agents.ParseThinkingLevel(h.cfg.ResolveReasoningEffort(role))
	resolved, _ := agents.ResolveThinkingForModel(h.models.ForRole(role), parsed)
	return resolved
}

// applyThinkingLocked phát cường độ có hiệu lực xuống live agent; mỗi role tự kẹp theo mô hình của mình.
func (h *Host) applyThinkingLocked(role string) {
	if h.thinkingApplier == nil {
		return
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" || role == "default" {
		for _, r := range concreteThinkingRoles {
			h.thinkingApplier(r, h.resolveThinkingForRoleLocked(r))
		}
		return
	}
	h.thinkingApplier(role, h.resolveThinkingForRoleLocked(role))
}

// SetRoleThinking đặt cường độ suy luận cho một role (hoặc default): kiểm tra → lưu → đồng bộ live agent → sự kiện.
// Cấu trúc soi gương SwitchModel; trực giao với việc chọn mô hình, chỉnh riêng được. level rỗng = không ghi đè (kế thừa).
func (h *Host) SetRoleThinking(role, level string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	parsed, err := agents.ParseThinkingLevel(level)
	if err != nil {
		return err
	}
	role = strings.ToLower(strings.TrimSpace(role))
	// Lưu trữ giữ ý định gốc: lưu thẳng cường độ người dùng chọn, việc kẹp chỉ xảy ra khi phát xuống (applyThinkingLocked) theo năng lực mô hình.
	if role == "" || role == "default" {
		h.cfg.ReasoningEffort = string(parsed)
	} else {
		if h.cfg.Roles == nil {
			h.cfg.Roles = make(map[string]bootstrap.RoleConfig)
		}
		rc := h.cfg.Roles[role]
		rc.ReasoningEffort = string(parsed)
		h.cfg.Roles[role] = rc
	}
	if h.configPath != "" {
		if err := bootstrap.SaveConfig(h.configPath, h.cfg); err != nil {
			slog.Warn("Lưu cấu hình thất bại", "module", "host", "err", err)
		}
	}

	// Đồng bộ live: role cụ thể áp dụng trực tiếp; default thì duyệt các role cụ thể và áp dụng lại theo ResolveReasoningEffort
	// (role đã bị ghi đè ở cấp role giữ nguyên, chưa bị ghi đè thì nhận default mới).
	h.applyThinkingLocked(role)

	logRole := role
	if logRole == "" {
		logRole = "default"
	}
	shown := string(parsed)
	if shown == "" {
		shown = "Mặc định (kế thừa)"
	}
	h.emitEvent(Event{
		Time:     time.Now(),
		Category: "SYSTEM",
		Summary:  fmt.Sprintf("Đã chuyển cường độ suy luận: %s → %s", logRole, shown),
		Level:    "info",
	})
	return nil
}

// ── Phát lại sự kiện ──

func (h *Host) ReplayQueue(afterSeq int64) ([]domain.RuntimeQueueItem, error) {
	if h.store == nil || h.store.Runtime == nil {
		return nil, nil
	}
	return h.store.Runtime.LoadQueueAfter(afterSeq)
}

// ── Đồng sáng tác ──

// CoCreateStream đồng sáng tác khởi động lạnh: làm rõ yêu cầu từ con số 0, tạo ra chỉ thị sáng tác cho cả cuốn sách.
func (h *Host) CoCreateStream(ctx context.Context, history []CoCreateMessage, onProgress func(kind, text string)) (CoCreateReply, error) {
	return coCreateStream(ctx, h.models, h.store.Sessions, coCreateSystemPrompt, history, onProgress)
}

// StageCoCreateStream đồng sáng tác giai đoạn: lập kế hoạch hướng đi tiếp theo dựa trên nội dung đã viết.
// System prompt = prompt giai đoạn + tóm tắt trạng thái truyện hiện tại, để trợ lý biết "đã viết gì rồi".
func (h *Host) StageCoCreateStream(ctx context.Context, history []CoCreateMessage, onProgress func(kind, text string)) (CoCreateReply, error) {
	return coCreateStream(ctx, h.models, h.store.Sessions, stageSystemPrompt(h.store), history, onProgress)
}

// stagePlanPrefix gói "brief hướng đi tiếp theo" do đồng sáng tác sinh ra thành một can thiệp hoạch định giai đoạn, giao Arbiter phán định.
// Chỉ dán dấu sự thật [Hoạch định giai đoạn] + phát biểu trung tính, không viết chết "làm sao triển khai" — định tuyến cụ thể (compass / architect /
// user_rules) giao cho tiêu chí "Hoạch định giai đoạn" của arbiter-intervention.md, tránh tạo nguồn sự thật thứ hai với prompt,
// cũng không chặn yêu cầu phong cách đi qua user_rules (giữ "phán định phân loại thuộc về LLM"). Continue rồi xếp chồng thêm tiền tố [Người dùng can thiệp].
const stagePlanPrefix = "[Hoạch định giai đoạn] Tôi tạm dừng sáng tác, cùng trợ lý đồng sáng tác rà soát hướng đi tiếp theo dưới đây, hãy theo phân loại can thiệp của bạn mà phán định cách triển khai, rồi tiếp tục sáng tác. Hướng đi tiếp theo như sau:\n\n"

// PauseForCoCreate vào đồng sáng tác giai đoạn: đặt cờ chiếm dụng đồng sáng tác, nếu đang chạy thì tạm dừng Engine luôn.
// Trả về false nếu không thể vào (cả sách đã hoàn thành hoặc đã trong đồng sáng tác), bên gọi bỏ qua là được.
// Cờ chiếm dụng chặn các can thiệp đồng thời import/simulate/start/resume/continue trong cửa sổ đồng sáng tác —
// sau khi tạm dừng lúc đang chạy thì lifecycle=paused, loại trừ ==running hiện có mất hiệu lực, dựa vào cờ này bù vào;
// đã dừng (idle/paused) cũng cho phép vào, lập kế hoạch xong chạy tiếp qua Continue.
func (h *Host) PauseForCoCreate() bool {
	h.mu.Lock()
	if h.cocreating || h.lifecycle == lifecycleCompleted {
		h.mu.Unlock()
		return false
	}
	h.cocreating = true
	running := h.lifecycle == lifecycleRunning
	h.mu.Unlock()

	// Khi đang chạy thì tái sử dụng abortWithEvent để dừng máy (running→paused + Abort + sự kiện), cùng thứ tự với
	// tạm dừng thủ công, không sao chép lại; đã dừng (idle/paused) chỉ đặt cờ, lập kế hoạch xong chạy tiếp qua Continue.
	if running {
		h.abortWithEvent("Vào đồng sáng tác giai đoạn, sáng tác đã tạm dừng", "info")
	} else {
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Vào đồng sáng tác giai đoạn", Level: "info"})
	}
	return true
}

// ResumeFromCoCreate kết thúc đồng sáng tác giai đoạn: tiêm hướng đi tiếp theo do đồng sáng tác tạo ra làm can thiệp và khôi phục sáng tác.
// Sau khi xóa cờ chiếm dụng thì tái sử dụng đường tiêm khi dừng máy của Continue (chịu ràng buộc tiền đề ngân sách).
// Ghi chú: khi draft rỗng thì trả về sớm, không xóa cờ là cố ý (đồng sáng tác chưa kết thúc); guard canStart() phía TUI
// dùng cùng tiêu chí "không rỗng" với chỗ này, bảo đảm đường này không tới được, cocreating sẽ không bị rò.
func (h *Host) ResumeFromCoCreate(draft string) error {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return fmt.Errorf("draft is required")
	}
	h.mu.Lock()
	if !h.cocreating {
		h.mu.Unlock()
		return fmt.Errorf("not in co-create")
	}
	h.cocreating = false
	h.mu.Unlock()

	// abort của PauseForCoCreate là bất đồng bộ: đợi vòng lặp engine hội tụ thật rồi mới tiếp tục, trở về tiền đề "dừng máy thật sự"
	// nhất quán với Continue sau khi tạm dừng thủ công. Cửa sổ đồng sáng tác ở thang thời gian tương tác người-máy nên polling ngắn không ai nhận ra.
	for h.engine.isRunning() {
		time.Sleep(20 * time.Millisecond)
	}

	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Đồng sáng tác giai đoạn hoàn tất, đã tiêm hướng đi tiếp theo và khôi phục sáng tác", Level: "info"})
	return h.Continue(stagePlanPrefix + draft)
}

// CancelCoCreate bỏ đồng sáng tác giai đoạn: xóa cờ chiếm dụng, giữ trạng thái tạm dừng (người dùng có thể tiếp tục ở ô nhập hoặc khởi động lại Resume).
func (h *Host) CancelCoCreate() {
	h.mu.Lock()
	if !h.cocreating {
		h.mu.Unlock()
		return
	}
	h.cocreating = false
	h.mu.Unlock()
	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Đã thoát đồng sáng tác giai đoạn, sáng tác vẫn tạm dừng (có thể tiếp tục ở ô nhập)", Level: "info"})
}

// ── Công cụ ──

func (h *Host) refreshWriterRestore() {
	if h.writerRestore != nil {
		h.writerRestore.Refresh(h.store)
	}
}

func (h *Host) CheckChapterRevisions() ([]int, error) {
	pending, err := h.store.Revisions.LoadPending()
	if err != nil {
		return nil, fmt.Errorf("đọc bản ghi khôi phục chỉnh sửa: %w", err)
	}
	if pending != nil {
		chapters := make([]int, 0, len(pending.Items))
		for _, item := range pending.Items {
			chapters = append(chapters, item.Chapter)
		}
		return chapters, nil
	}
	changes, err := revision.Scan(h.store)
	if err != nil {
		return nil, err
	}
	return revision.ChangedChapters(changes), nil
}

func (h *Host) SyncChapterRevisions(ctx context.Context) (*revision.Result, error) {
	if err := h.acquireExclusive("đồng bộ chỉnh sửa chương"); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.exclusiveCancel = cancel
	h.mu.Unlock()
	defer h.releaseExclusive()

	pending, err := h.store.Revisions.LoadPending()
	if err != nil {
		return nil, err
	}
	if pending == nil {
		changes, err := revision.Scan(h.store)
		if err != nil {
			return nil, err
		}
		if len(changes) == 0 {
			return &revision.Result{}, nil
		}
		if err := h.budget.Refuse(); err != nil {
			return nil, err
		}
	}
	model := h.models.ForRoleWithFailover("editor", func(ev bootstrap.FailoverEvent) {
		slog.Warn("Chỉnh sửa chương chuyển provider", "module", "revision", "role", ev.Role,
			"reason", ev.Reason, "from", fmt.Sprintf("%s/%s", ev.FromProvider, ev.FromModel),
			"to", fmt.Sprintf("%s/%s", ev.ToProvider, ev.ToModel), "err", ev.Err)
	})
	model = newUsageTrackedModel(model, "editor", h.usage.Record)
	service := revision.NewService(h.store, model, h.bundle.Prompts.RevisionAnalyze, h.styleStats)
	return service.Sync(ctx)
}

func (h *Host) requireCleanChapters() error {
	chapters, err := h.CheckChapterRevisions()
	if err != nil {
		return fmt.Errorf("kiểm tra chỉnh sửa chương từ bên ngoài: %w", err)
	}
	if len(chapters) > 0 {
		return fmt.Errorf("phát hiện nội dung chương đã bị sửa từ bên ngoài: %v; hãy chạy /sync trước", chapters)
	}
	return nil
}

// ImportFrom khởi động một lần nhập tiểu thuyết bên ngoài theo kiểu biên dịch ngữ nghĩa: ingest → segment → analyze → synthesize → publish.
// Mô hình chỉ phán định ngữ nghĩa mở (ranh giới/sự kiện/tổng hợp), Go nắm tọa độ/độ phủ/tính idempotent; loại trừ với Engine đang chạy,
// nhập xong thì AdvanceHold quyết định có viết tiếp hay không.
// Kênh sự kiện trả về do imp.Run đóng, bên gọi chịu trách nhiệm tiêu thụ (đầy thì bỏ để tránh chặn goroutine của pipeline).
func (h *Host) ImportFrom(ctx context.Context, opts imp.Options) (<-chan imp.Event, error) {
	// Kiểm tra ngân sách trước khi khởi động, cùng kỷ luật với Start/Resume/Continue: nhập là chuỗi gọi mô hình từ đầu tới cuối,
	// đã vượt ngân sách thì không được khởi động (§13.1 "đưa vào sentinel ngân sách hiện có").
	if err := h.budget.Refuse(); err != nil {
		return nil, err
	}
	if err := h.acquireExclusive("nhập tiểu thuyết"); err != nil {
		return nil, err
	}
	// Đăng ký hàm hủy: dừng cứng do ngân sách / tạm dừng thủ công đi qua abortWithEvent để hủy context riêng của việc nhập
	// (nếu không sentinel chỉ tạm dừng Engine vốn không chạy, còn việc nhập cứ tiếp tục tốn tiền).
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.exclusiveCancel = cancel
	h.mu.Unlock()

	deps := imp.Deps{
		Store:         h.store,
		CommitChapter: tools.NewCommitChapterTool(h.store, h.styleStats),
		Segment:       h.importCaller("segment"),
		Analyze:       h.importCaller("analyze"),
		Synthesize:    h.importCaller("synthesize"),
		Prompts: imp.Prompts{
			Segment:    h.bundle.Prompts.ImportSegment,
			Analyze:    h.bundle.Prompts.ImportAnalyze,
			Synthesize: h.bundle.Prompts.ImportSynthesize,
			Range:      h.bundle.Prompts.ImportRange,
		},
	}
	ch, err := imp.Run(ctx, deps, opts)
	if err != nil {
		h.releaseExclusive()
		return nil, err
	}
	return h.superviseImport(ch, opts), nil
}

// ImportResumeHint trả về một dòng nhắc về lần nhập chưa xong (không có thì chuỗi rỗng), để TUI/Web chủ động báo khi khởi động (RFC §18.2).
// Chỉ gọi một lần khi khởi động: bên trong tính lại InputDigest của từng sản phẩm trong vùng làm việc, không hợp đưa vào polling snapshot.
func (h *Host) ImportResumeHint() string {
	return imp.ResumeSummary(h.store)
}

// importCaller phân giải bậc mô hình của một hàm ngữ nghĩa khi nhập (RFC §13.1): cấu hình roles có import_<fn>
// thì dùng bậc đó (mức dùng cũng ghi vào role đó), không thì rơi về architect. Đây là cấu hình gọi, không đổi hợp đồng ngữ nghĩa nào.
func (h *Host) importCaller(fn string) imp.Caller {
	role := "import_" + fn
	if _, _, explicit := h.models.CurrentSelection(role); !explicit {
		role = "architect"
	}
	model := h.models.ForRoleWithFailover(role, func(ev bootstrap.FailoverEvent) {
		slog.Warn("Nhập chuyển provider", "module", "import", "role", ev.Role,
			"reason", ev.Reason,
			"from", fmt.Sprintf("%s/%s", ev.FromProvider, ev.FromModel),
			"to", fmt.Sprintf("%s/%s", ev.ToProvider, ev.ToModel),
			"err", ev.Err)
	})
	model = newUsageTrackedModel(model, role, h.usage.Record)
	return imp.Caller{Model: model, Runtime: h.importModelRuntime(role, model)}
}

// importModelRuntime dò năng lực gọi của mô hình ở bậc role được chọn, cho imp dùng để tự thích ứng hai ngân sách / thinking (RFC §13/§21).
// Trường nào dò thất bại thì để giá trị không, phía imp lùi về mặc định thận trọng, bảo đảm không có thông tin năng lực vẫn chạy đúng.
// Đầu ra có cấu trúc do llmcontract của imp đọc trực tiếp sự thật mô hình trước mỗi request, không lưu đệm trùng trong Runtime.
func (h *Host) importModelRuntime(role string, model agentcore.ChatModel) imp.ModelRuntime {
	var rt imp.ModelRuntime
	provider, name, _ := h.models.CurrentSelection(role)
	if name == "" {
		name = bootstrap.ModelName(model)
		provider = bootstrap.ModelProvider(model)
	}
	// Trần context: Info() của mô hình được bọc không chứa cửa sổ, nên phân giải theo cấu hình và registry.
	rt.ContextTokens, _ = h.cfg.ResolveContextWindow(provider, name)
	// thinking: resolve theo reasoning effort của role và năng lực mô hình; không hỗ trợ thì không gửi (cùng chính sách với arbiter).
	if level, err := agents.ParseThinkingLevel(h.cfg.ResolveReasoningEffort(role)); err == nil {
		if resolved, ok := agents.ResolveThinkingForModel(model, level); ok {
			rt.Thinking = resolved
		}
	}
	return rt
}

// Simulate đọc thư mục simulate và tạo hoặc cập nhật tăng dần hồ sơ mô phỏng lối viết.
func (h *Host) Simulate(ctx context.Context) (<-chan sim.Event, error) {
	if err := h.acquireExclusive("tạo hồ sơ mô phỏng lối viết"); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.exclusiveCancel = cancel
	h.mu.Unlock()

	wd, err := os.Getwd()
	if err != nil {
		h.releaseExclusive()
		return nil, fmt.Errorf("get working dir: %w", err)
	}
	deps := sim.Deps{
		Store: h.store,
		LLM:   h.models.ForRole("architect"),
		Prompts: sim.Prompts{
			Source: h.bundle.Prompts.SimulationSource,
			Merge:  h.bundle.Prompts.SimulationMerge,
		},
	}
	ch, err := sim.Run(ctx, deps, sim.Options{SourceDir: filepath.Join(wd, "simulate")})
	if err != nil {
		h.releaseExclusive()
		return nil, err
	}
	return superviseExclusive(h, ch), nil
}

// Adapt chuyen mot du an sach da hoan thanh thanh bo san pham lam video (kich ban,
// phan canh, thiet ke nhan vat/dao cu, concept, animation, cac bang prompt, consistency).
// Giong Import/Simulate: tac vu LLM-nang chay dai, xung dot voi Engine nen chiem cho doc quyen;
// kenh su kien tra ve duoc adapt.Run dong, caller chiu trach nhiem tieu thu (day thi huy).
func (h *Host) Adapt(ctx context.Context, opts adapt.Options) (<-chan adapt.Event, error) {
	ctx, err := h.beginExclusive(ctx, "chuyển thể video")
	if err != nil {
		return nil, err
	}
	deps := adapt.Deps{
		Store: h.store,
		LLM:   h.models.ForRole("architect"),
		Prompts: adapt.Prompts{
			Concept:     h.bundle.Prompts.AdaptConcept,
			Character:   h.bundle.Prompts.AdaptCharacter,
			Prop:        h.bundle.Prompts.AdaptProp,
			Consistency: h.bundle.Prompts.AdaptConsistency,
			Screenplay:  h.bundle.Prompts.AdaptScreenplay,
			Storyboard:  h.bundle.Prompts.AdaptStoryboard,
		},
	}
	ch, err := adapt.Run(ctx, deps, opts)
	if err != nil {
		h.releaseExclusive()
		return nil, err
	}
	return superviseExclusive(h, ch), nil
}

// Comic chuyen mot du an sach da hoan thanh thanh TRANG TRUYEN TRANH xuat ban duoc:
// kich ban trang-khung, bo cuc, prompt anh, trang da dan chu (PNG + SVG) va cac goi
// PDF / CBZ / EPUB3 fixed-layout.
//
// Giong Adapt: tac vu LLM-nang chay dai, xung dot voi Engine nen chiem cho doc quyen.
// Khac Adapt: co buoc dung anh nen can bo font nhung; giai doan 1 khong tiem ImageSource
// (Deps.Img = nil) nen cac khung dung anh giu cho va KHONG ton tien sinh anh.
func (h *Host) Comic(ctx context.Context, opts comic.Options) (<-chan comic.Event, error) {
	f := assets.LoadComicFonts()
	fonts, err := comicdraw.NewFontSet(f.Dialogue, f.SFX, f.Narration, f.Bold)
	if err != nil {
		return nil, fmt.Errorf("nap bo font truyen tranh: %w", err)
	}
	if ctx, err = h.beginExclusive(ctx, "tạo truyện tranh"); err != nil {
		return nil, err
	}
	deps := comic.Deps{
		Store: h.store,
		LLM:   h.models.ForRole("architect"),
		Fonts: fonts,
		Prompts: comic.Prompts{
			Style:     h.bundle.Prompts.ComicStyle,
			Character: h.bundle.Prompts.ComicCharacter,
			Script:    h.bundle.Prompts.ComicScript,
		},
	}
	// Giai doan 2: co khoa anh thi cam nguon sinh anh vao. Khong co thi Img=nil va cac
	// khung dung anh giu cho — dung buoc lai, khong phai loi.
	h.mu.Lock()
	cc := h.cfg.Comic
	h.mu.Unlock()
	if cc.ImageEnabled() {
		deps.Img = comic.NewGeminiSource(h.newImageClient(cc))
	}
	// ImageSize trong cau hinh la MAC DINH cua nguoi dung; Options moi la quyet dinh cua
	// lan chay nay. Truoc day truong cau hinh nay khong duoc tieu thu o dau ca.
	if strings.TrimSpace(opts.ImageSize) == "" {
		opts.ImageSize = strings.TrimSpace(cc.ImageSize)
	}
	ch, err := comic.Run(ctx, deps, opts)
	if err != nil {
		h.releaseExclusive()
		return nil, err
	}
	return superviseExclusive(h, ch), nil
}

// newImageClient dung client sinh anh tu cau hinh hien tai.
func (h *Host) newImageClient(cc bootstrap.ComicConfig) *imggen.Client {
	return imggen.NewClient(imggen.Options{
		APIKey:     cc.APIKey,
		BaseURL:    cc.BaseURL,
		Model:      cc.Model,
		Dialect:    cc.Dialect,
		KeyInQuery: cc.KeyInQuery,
	})
}

// ComicConfig tra ve cau hinh sinh anh hien tai.
func (h *Host) ComicConfig() bootstrap.ComicConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg.Comic
}

// SetComicConfig ghi cau hinh sinh anh vao tep cau hinh dang co hieu luc (mirror SetVbeeConfig).
func (h *Host) SetComicConfig(cc bootstrap.ComicConfig) error {
	if err := cc.Validate(); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Comic = cc
	h.cfg.FillDefaults()
	if h.configPath != "" {
		if err := bootstrap.SaveConfig(h.configPath, h.cfg); err != nil {
			slog.Warn("Luu cau hinh sinh anh truyen tranh that bai", "module", "host", "err", err)
			return err
		}
	}
	return nil
}

// ComicImageModels liet ke cac model sinh anh de UI goi y.
func (h *Host) ComicImageModels() [][2]string { return imggen.KnownModels }

// ComicEstimate dem so khung THAT tu bang prompt da sinh, de UI uoc tinh chi phi.
// Chi doc dia, khong goi LLM lan API anh → khong chiem cho doc quyen.
func (h *Host) ComicEstimate(from, to int) (comic.Estimate, error) {
	return comic.EstimateCost(filepath.Join(h.store.Dir(), "truyen-tranh"), from, to)
}

// ComicTestImage sinh DUNG MOT anh nho de kiem chung khoa API va phuong ngu day.
//
// Bat buoc phai co truoc khi chay ca sach: Google dang co HAI be mat API cho viec sinh anh
// va tai lieu da gan nhan duong cu la "Legacy". Mot anh thu ton vai xu, con chay ca cuon
// roi moi phat hien sai phuong ngu thi mat ca tram do la.
func (h *Host) ComicTestImage(ctx context.Context) ([]byte, string, error) {
	h.mu.Lock()
	cc := h.cfg.Comic
	h.mu.Unlock()
	if !cc.ImageEnabled() {
		return nil, "", fmt.Errorf("chua cau hinh khoa API sinh anh")
	}
	c := h.newImageClient(cc)
	res, err := c.Generate(ctx, imggen.Request{
		Prompt:      "A single simple wooden chess pawn on a plain cream background, warm watercolor children's book illustration",
		Negative:    "text, letters, watermark, signature",
		AspectRatio: "1:1",
		ImageSize:   "1K",
	})
	if err != nil {
		return nil, "", err
	}
	return res.Image, res.MimeType, nil
}

// Audiobook tao sach noi (moi chuong mot tep MP3) tu cac chuong da hoan thanh, qua API TTS Vbee.
//
// Giong Adapt: tac vu chay dai, chi DOC store roi ghi file ra {novelDir}/audio/.
// Khac Adapt: KHONG goi LLM — chi phi nam o tin dung Vbee (tinh theo so ky tu), khong di
// qua UsageTracker/Budget cua sach.
//
// Van chiem cho doc quyen du khong ghi state store (khac Export): day la tac vu
// TON TIEN chay nhieu phut, khong nen chong len luot viet cua Engine.
func (h *Host) Audiobook(ctx context.Context, opts tts.Options) (<-chan tts.Event, error) {
	h.mu.Lock()
	vc := h.cfg.Vbee
	h.mu.Unlock()

	if !vc.Configured() {
		return nil, fmt.Errorf("chua cau hinh Vbee (app_id / access_token) — mo hop thoai Sach noi tren Web de nhap, hoac sua muc \"vbee\" trong ~/.ainovel/config.json")
	}
	opts = applyVbeeDefaults(opts, vc)
	if strings.TrimSpace(opts.VoiceCode) == "" {
		return nil, fmt.Errorf("chua chon giong doc — chon trong hop thoai Sach noi hoac dat vbee.voice_code trong cau hinh")
	}
	ctx, err := h.beginExclusive(ctx, "tạo sách nói")
	if err != nil {
		return nil, err
	}
	ch, err := tts.Run(ctx, tts.Deps{Store: h.store, Vbee: h.newVbeeClient(vc)}, opts)
	if err != nil {
		h.releaseExclusive()
		return nil, err
	}
	return superviseExclusive(h, ch), nil
}

// applyVbeeDefaults lay tham so tu cau hinh cho nhung truong nguoi dung khong chi dinh.
func applyVbeeDefaults(opts tts.Options, vc bootstrap.VbeeConfig) tts.Options {
	if strings.TrimSpace(opts.VoiceCode) == "" {
		opts.VoiceCode = vc.VoiceCode
	}
	if opts.Speed == 0 {
		opts.Speed = vc.Speed
	}
	if opts.Bitrate == 0 {
		opts.Bitrate = vc.Bitrate
	}
	if opts.SampleRate == 0 {
		opts.SampleRate = vc.SampleRate
	}
	if opts.OutputFormat == "" {
		opts.OutputFormat = vc.OutputFormat
	}
	if opts.WebhookURL == "" {
		opts.WebhookURL = vc.WebhookURL
	}
	return opts
}

// newVbeeClient dung client tu cau hinh hien tai.
func (h *Host) newVbeeClient(vc bootstrap.VbeeConfig) *vbee.Client {
	return vbee.NewClient(vbee.Options{
		AppID:       vc.AppID,
		AccessToken: vc.AccessToken,
		BaseURL:     vc.BaseURL,
		VoicesURL:   vc.VoicesURL,
	})
}

// VbeeVoices liet ke giong doc kha dung. Chi doc + tuc thoi → KHONG guard (giong Export).
//
// Luu y: endpoint nay nam o HOST KHAC voi endpoint TTS, nen co the 401 rieng trong khi
// TTS van chay. Nguoi goi phai coi loi o day la khong nghiem trong.
func (h *Host) VbeeVoices(ctx context.Context, q vbee.VoiceQuery) ([]vbee.Voice, error) {
	h.mu.Lock()
	vc := h.cfg.Vbee
	h.mu.Unlock()
	if !vc.Configured() {
		return nil, fmt.Errorf("chua cau hinh Vbee (app_id / access_token)")
	}
	return h.newVbeeClient(vc).ListAllVoices(ctx, q)
}

// VbeePreview tong hop dong bo mot cau ngan de kiem tra thong tin xac thuc va nghe thu giong.
// Che do sync KHONG can webhookUrl va chi ton vai chuc ky tu tin dung — dung lam smoke test
// truoc khi chay ca cuon sach.
func (h *Host) VbeePreview(ctx context.Context, voiceCode, text string) ([]byte, error) {
	h.mu.Lock()
	vc := h.cfg.Vbee
	h.mu.Unlock()
	if !vc.Configured() {
		return nil, fmt.Errorf("chua cau hinh Vbee (app_id / access_token)")
	}
	if strings.TrimSpace(voiceCode) == "" {
		voiceCode = vc.VoiceCode
	}
	if strings.TrimSpace(voiceCode) == "" {
		return nil, fmt.Errorf("chua chon giong doc")
	}
	if strings.TrimSpace(text) == "" {
		text = "Xin chao, day la giong doc thu cua Vbee."
	}
	return h.newVbeeClient(vc).SpeakSync(ctx, vbee.SpeechRequest{
		Text:         text,
		VoiceCode:    voiceCode,
		OutputFormat: "mp3",
		Speed:        vc.Speed,
	})
}

// VbeeConfig tra ve cau hinh Vbee hien tai. Viec che thong tin bi mat la trach nhiem
// cua tang giao dien (dung bootstrap.MaskSecret).
func (h *Host) VbeeConfig() bootstrap.VbeeConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg.Vbee
}

// SetVbeeConfig cap nhat thong tin xac thuc Vbee cho phien hien tai VA ghi lai
// tep cau hinh dang co hieu luc (h.configPath) — mirror SwitchModel: doi luc chay thi luu luon.
//
// Luu y: SaveConfig ghi lai ca tep nen cac dong chu thich "//" trong config.json se mat.
// Day la hanh vi co san cua SwitchModel/SetRoleThinking, khong phai moi.
func (h *Host) SetVbeeConfig(v bootstrap.VbeeConfig) error {
	if err := v.Validate(); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Vbee = v
	h.cfg.FillDefaults()
	if h.configPath != "" {
		if err := bootstrap.SaveConfig(h.configPath, h.cfg); err != nil {
			slog.Warn("Luu cau hinh Vbee that bai", "module", "host", "err", err)
			return err
		}
	}
	return nil
}

// ImportSimulationProfile nhập hồ sơ mô phỏng lối viết đã tạo trước đó.
func (h *Host) ImportSimulationProfile(ctx context.Context, path string) (<-chan sim.Event, error) {
	if err := h.acquireExclusive("nhập hồ sơ mô phỏng lối viết"); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.exclusiveCancel = cancel
	h.mu.Unlock()
	ch, err := sim.RunImport(ctx, h.store, path)
	if err != nil {
		h.releaseExclusive()
		return nil, err
	}
	return superviseExclusive(h, ch), nil
}

// acquireExclusive chiếm nguyên tử chỗ của tác vụ nền độc quyền (import/simulate/revision/adapt/comic/audiobook): từ chối khi Engine đang chạy,
// khi đang trong cửa sổ đồng sáng tác giai đoạn, hoặc khi đã có tác vụ độc quyền khác chạy. Thành công là đã ghi nhận chiếm dụng, tác vụ xong phải gọi releaseExclusive để nhả —
// nếu không hai lần nhập, hoặc nhập + mô phỏng, sẽ đồng thời tranh sửa cùng một trạng thái.
func (h *Host) acquireExclusive(action string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.closing:
		return fmt.Errorf("Host đang đóng, không thể %s", action)
	// Bắt buộc kiểm tra engine.isRunning(): Abort đặt lifecycle=paused trước rồi mới chờ goroutine thoát bất đồng bộ,
	// trong cửa sổ đó lifecycle không còn là running nhưng engine vẫn có thể đang ghi store (cùng kỷ luật với cổng khởi động).
	case h.lifecycle == lifecycleRunning || h.engine.isRunning():
		return fmt.Errorf("engine sáng tác đang chạy hoặc đang dừng, hãy tạm dừng/chờ giây lát rồi mới %s", action)
	case h.starting:
		return fmt.Errorf("đang khởi động sáng tác, không thể %s", action)
	case h.cocreating:
		return fmt.Errorf("đang đồng sáng tác giai đoạn, hãy kết thúc đồng sáng tác trước khi %s", action)
	case h.exclusive != "":
		return fmt.Errorf("đang %s, hãy hoàn tất trước khi %s", h.exclusive, action)
	}
	h.exclusive = action
	return nil
}

// beginExclusive chiếm chỗ độc quyền và đăng ký hàm hủy của tác vụ, trả về context dẫn xuất.
func (h *Host) beginExclusive(ctx context.Context, action string) (context.Context, error) {
	if err := h.acquireExclusive(action); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.exclusiveCancel = cancel
	h.mu.Unlock()
	return ctx, nil
}

// releaseExclusive nhả chỗ của tác vụ nền độc quyền (kèm hàm hủy đã đăng ký).
func (h *Host) releaseExclusive() {
	h.mu.Lock()
	cancel := h.exclusiveCancel
	h.exclusive = ""
	h.exclusiveCancel = nil
	h.mu.Unlock()
	if cancel != nil {
		cancel() // Tác vụ đã kết thúc: giải phóng context dẫn xuất; vô hại với runner đã thoát
	}
}

// superviseExclusive chuyển tiếp sự kiện của tác vụ độc quyền, nhả chỗ chiếm dụng khi kênh đóng (tác vụ kết thúc).
func superviseExclusive[T any](h *Host, src <-chan T) <-chan T {
	out := make(chan T, 32)
	if !h.launchAsync(func() {
		defer close(out)
		defer h.releaseExclusive()
		for ev := range src {
			select {
			case out <- ev:
			case <-h.runCtx.Done():
				// Trong lúc đóng vẫn tiếp tục rút cạn kênh nguồn, tránh producer bị chặn ở sự kiện cuối nên không thoát được.
				for range src {
				}
				return
			}
		}
	}) {
		close(out)
		h.releaseExclusive()
	}
	return out
}

// superviseImport là chủ sở hữu duy nhất của việc "nhập xong có tiếp sức hay không": chuyển tiếp sự kiện nhập, khi hoàn thành thì nhả chỗ độc quyền trước,
// rồi mới quyết định và thực thi tiếp sức, cuối cùng ghi kết quả tiếp sức thật vào trường Continued của sự kiện StageDone. TUI/Web chỉ dựa vào đó để hiển thị,
// không còn suy đoán trạng thái chạy từ cờ --continue cục bộ (loại bỏ race do Runner/Host/TUI mỗi bên tự diễn giải).
func (h *Host) superviseImport(src <-chan imp.Event, opts imp.Options) <-chan imp.Event {
	out := make(chan imp.Event, 32)
	if !h.launchAsync(func() {
		defer close(out)
		released := false
		release := func() {
			if !released {
				released = true
				h.releaseExclusive()
			}
		}
		defer release()
		for ev := range src {
			if ev.Stage == imp.StageDone {
				release() // Nhả chỗ độc quyền trước thì startEngine của bước tiếp sức mới qua được cổng độc quyền
				ev.Continued = h.continueAfterImport(opts)
			}
			select {
			case out <- ev:
			case <-h.runCtx.Done():
				for range src {
				}
				return
			}
		}
	}) {
		close(out)
		h.releaseExclusive()
	}
	return out
}

// launchAsync ghi nhận một tác vụ nền trong vòng đời Host. closing và WaitGroup.Add được bảo vệ bởi cùng một
// khóa, bảo đảm sau khi Close bắt đầu Wait sẽ không xuất hiện Add mới.
func (h *Host) launchAsync(fn func()) bool {
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return false
	}
	h.asyncWG.Add(1)
	h.mu.Unlock()
	go func() {
		defer h.asyncWG.Done()
		fn()
	}()
	return true
}

// runAsync tái sử dụng việc ghi nhận tác vụ nền sẵn có của Host, đồng thời trả lỗi nghiệp vụ về cho bên gọi.
func (h *Host) runAsync(fn func() error) (error, bool) {
	result := make(chan error, 1)
	if !h.launchAsync(func() { result <- fn() }) {
		return nil, false
	}
	return <-result, true
}

// continueAfterImport quyết định và thực thi việc tự tiếp sức thật của --continue, trả về Engine đã khởi động hay chưa.
// Ý định tiếp sức có hiệu lực = opts lần này hoặc intent lưu trong vùng làm việc (phủ tình huống sập rồi chạy /import không tham số để khôi phục);
// chỉ tiếp sức ở chế độ tiến chương auto, do hoạch định mở rộng cung thích ứng đón tiếp truyện còn mở, hoặc cho truyện đã kết tổng kết; review thì để người dùng /next.
func (h *Host) continueAfterImport(opts imp.Options) bool {
	want := opts.ContinueAfter
	if !want {
		in, err := imp.OpenWorkspace(h.store.Dir()).LoadIntent()
		if err != nil {
			h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
				Summary: "Nhập đã hoàn tất, nhưng đọc ý định tự tiếp sức thất bại: " + err.Error()})
		} else if in != nil {
			want = in.ContinueAfterImport
		}
	}
	if !want {
		return false
	}
	meta, err := h.store.RunMeta.Load()
	if err != nil || meta == nil {
		slog.Warn("Đọc RunMeta cho việc tự tiếp sức sau khi nhập thất bại", "module", "host", "err", err)
		return false
	}
	if meta.AdvanceMode != domain.ChapterAdvanceAuto {
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "info",
			Summary: "Nhập hoàn tất; hiện ở chế độ nghiệm thu từng chương, nhập lệnh tiếp tục hoặc /next để viết tiếp"})
		return false
	}
	h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "info", Summary: "Nhập hoàn tất, tự động viết tiếp"})
	if !h.startEngine(nil) {
		h.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
			Summary: "Tự động viết tiếp thất bại, hãy nhập lệnh tiếp tục để khôi phục thủ công"})
		return false
	}
	return true
}

// Export xuất các chương đã hoàn thành ra file bên ngoài.
//
// Khác với ImportFrom: xuất là thao tác chỉ đọc (không thay đổi Progress / Checkpoint),
// do đó **không yêu cầu Engine dừng** — có thể xuất "sản phẩm hiện tại" bất cứ lúc nào trong khi đang viết.
// Chỉ đọc snapshot nhất quán của Progress.CompletedChapters + bản thảo cuối chương + đề cương + premise.
func (h *Host) Export(ctx context.Context, opts exp.Options) (*exp.Result, error) {
	return exp.Run(ctx, exp.Deps{Store: h.store}, opts)
}
