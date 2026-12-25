package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/subagent"

	"github.com/voocel/ainovel-cli/internal/arbiter"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/flow"
	"github.com/voocel/ainovel-cli/internal/notify"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/tools"
)

// engine là động cơ thực thi xác định: đọc sự thật → Route → kiểm tra tiền đề → chạy thẳng Worker →
// kiểm tra tiến triển → lặp; tình huống ngữ nghĩa thì hỏi Arbiter khi cần. Nó thực thi quyết định, không tham gia phán đoán văn học
// (docs/engine-rfc.md). Tuần tự trên một goroutine, trạng thái điều khiển chỉ đổi ở biên vòng lặp.
type engine struct {
	store   *storepkg.Store
	workers *subagent.Runner

	arbiterModel    agentcore.ChatModel
	failurePrompt   string
	planStartPrompt string // system prompt của phán định khởi động: khi phán định chưa từng hoàn tất, engine dựa vào StartPrompt để phán định bù tại chỗ
	style           string // tên phong cách, truyền cho DecidePlanStart khi phán định bù
	// reconsult đưa can thiệp đã quá hạn trở lại đường phán định đầy đủ của host (lưu bền vững/kiểm toán/áp dụng đủ mọi động tác) —
	// engine chỉ bỏ lệnh phân công quá hạn, không tự làm một lượt phán định lại khiếm khuyết.
	reconsult func(text string)

	observer  *observer
	budget    *BudgetSentinel
	gate      *ChapterAdvanceGate
	refresh   func() // làm mới RestorePack trước mỗi lần phân công writer
	emitEvent func(Event)
	notify    func(kind, level, title, body string)
	onPause   func(summary string) // engine tự tạm dừng (bế tắc/phán định thất bại abort): đi theo ngữ nghĩa tạm dừng thống nhất của host (lifecycle=paused)
	onDone    func()               // run kết thúc (bất kỳ lý do nào); host định trạng thái cuối theo sự thật trong store

	mu      sync.Mutex
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	running bool
	pending []controlOp       // các động tác điều khiển của can thiệp, commit ở biên
	next    *flow.Instruction // lệnh ưu tiên thực thi ở vòng kế (plan_start / arbiter dispatch)
	// deferGateForNext chỉ sống chết cùng next: hold+dispatch phải chạy trước editor/writer đi kèm
	// để nó dựng hàng đợi làm lại, sau đó Gate mới phán đoán được rewrites_drained.
	deferGateForNext bool

	// Theo dõi bế tắc: sau khi vòng trước chạy xong mà Route vẫn sinh cùng một khóa lệnh thì cộng dồn.
	// Lệnh của Router là hình chiếu của hậu điều kiện nhiệm vụ; hoàn thành thật thì lệnh kế sẽ khác.
	lastKey string
	repeats int
	// Thử lại khi thất bại: cùng khóa lệnh chỉ thử lại một lần, thất bại nữa thì hỏi Arbiter.
	failedKey string
	// Giữ lỗi Worker gần nhất của cùng lệnh, để phán định bế tắc thấy được nguyên nhân thất bại thật.
	lastWorkerErrorKey string
	lastWorkerError    error
}

// deadlockConsultAt / deadlockAbortAt: repeats đạt ngưỡng trước thì hỏi Arbiter, đạt ngưỡng sau thì ngắt cứng.
// Engine xác định bắt buộc phải đưa ra chặn trên rõ ràng cho vòng lặp không tiến triển (RFC §5).
const (
	deadlockConsultAt = 3
	deadlockAbortAt   = 5
)

// controlOp là động tác sửa trạng thái điều khiển trong phán định can thiệp (commit ở biên; RFC §3).
// text/facts giữ ngữ cảnh hỏi gốc: khi đối chiếu dispatch thất bại thì hỏi lại với sự kiện mới.
type controlOp struct {
	hold     *arbiter.AdvanceHoldOp
	reopen   *arbiter.ReopenOp
	dispatch *arbiter.DispatchOp
	text     string
	facts    arbiter.InterventionFacts
}

// start khởi động vòng lặp engine; đang chạy rồi thì no-op (trả về false).
func (e *engine) start(initial *flow.Instruction) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	ctx = agentcore.WithToolProgress(ctx, e.observer.workerProgress)
	e.cancel = cancel
	e.running = true
	// initial rỗng thì không ghi đè e.next — can thiệp lúc dừng máy có thể đã qua applyControlOp xếp vào
	// một lệnh phân công theo phán định (như editor làm lại), start(nil) mà xóa nó thì Route sẽ phân writer viết tiếp,
	// trái với ý người dùng.
	if initial != nil {
		e.next = initial
		e.deferGateForNext = false
	}
	e.lastKey, e.repeats, e.failedKey = "", 0, ""
	e.lastWorkerErrorKey, e.lastWorkerError = "", nil
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		e.run(ctx)
	}()
	return true
}

// abort hủy vòng lặp hiện tại (ngữ nghĩa tạm dừng; checkpoint bảo đảm không mất gì).
func (e *engine) abort() {
	e.mu.Lock()
	cancel := e.cancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// wait đợi goroutine Engine hiện tại thoát hẳn. Host.Close sẽ cancel trước rồi mới gọi hàm này,
// bảo đảm công cụ ghi và runEnded đều kết thúc rồi mới đóng kênh sự kiện và thoát tiến trình.
func (e *engine) wait() {
	e.wg.Wait()
}

func (e *engine) isRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

// enqueue xếp động tác điều khiển của can thiệp vào hàng đợi biên (khi engine đang chạy); trả về false nghĩa là không chạy,
// bên gọi nên tự thực thi ngay.
func (e *engine) enqueue(op controlOp) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running {
		return false
	}
	e.pending = append(e.pending, op)
	return true
}

func (e *engine) run(ctx context.Context) {
	defer func() {
		e.mu.Lock()
		e.running = false
		e.cancel = nil
		leftover := e.pending
		e.pending = nil
		e.mu.Unlock()
		// Race lúc thoát: động tác can thiệp sót lại do enqueue đồng thời với lúc thoát không được âm thầm bỏ đi —
		// hold/reopen là các lần ghi sự thật idempotent, dùng ctx riêng thực thi bù; dispatch thì không còn engine để phân công,
		// nên khôi phục PendingSteer (host có thể đã xóa theo nhánh "xếp hàng thành công"), lần
		// Resume/Continue sau phát lại cả can thiệp.
		for _, op := range leftover {
			if op.dispatch != nil {
				if op.text != "" {
					if err := e.store.RunMeta.SetPendingSteer(op.text); err != nil {
						slog.Warn("Ghi trả can thiệp sót lại thất bại", "module", "engine", "err", err)
					}
				}
				e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
					Summary: "Engine đã dừng, phân công theo phán định chưa được thực thi; đã giữ can thiệp lại, sẽ tự phán định lại khi tiếp tục sáng tác"})
				op.dispatch = nil
			}
			if op.hold != nil || op.reopen != nil {
				if err := e.applyControlOp(context.Background(), op); err != nil {
					e.emitEvent(Event{Time: time.Now(), Category: "ERROR", Level: "error",
						Summary: "Thực thi bù can thiệp lúc engine thoát thất bại: " + err.Error()})
				}
			}
		}
		e.onDone()
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		// hold+dispatch phải để lệnh phân công đi kèm dựng sự thật làm lại trước; các trường hợp khác kiểm tra Gate
		// thống nhất trước khi phân công, bảo đảm boundary hold và review chưa cấp phép không chạy dư một Worker nào.
		deferGate := e.applyPendingOps(ctx) || e.nextDefersGate()
		if !deferGate {
			if e.gate.HandleBoundary() {
				return
			}
		}

		inst := e.takeNext()
		if inst == nil {
			state, err := flow.LoadState(e.store)
			if err != nil {
				e.pauseWithNotify(notify.KindWorkerFailure, "Đọc sự thật định tuyến thất bại, đã tạm dừng: "+err.Error())
				return
			}
			// Lượt kiểm tra lại của đợt làm lại sau khi mở lại sách có thể đã ghi đĩa mà tiến trình chưa kịp ghi lại trạng thái hoàn thành.
			// Dùng lại phán đoán hoàn kết phía công cụ, khi khôi phục không cần phân công mô hình quyết định một phần kết thúc đã xong.
			if state.Progress != nil && state.Progress.Phase == domain.PhaseWriting &&
				state.Progress.ReopenedFromComplete && len(state.Progress.PendingRewrites) == 0 {
				complete, reconcileErr := tools.ReconcileRewrittenBook(e.store, state.Progress)
				if reconcileErr != nil {
					e.pauseWithNotify(notify.KindWorkerFailure, "Khôi phục trạng thái hoàn kết sau khi làm lại thất bại, đã tạm dừng: "+reconcileErr.Error())
					return
				}
				if complete {
					continue
				}
			}
			// Tóm tắt tập có thể đã ghi đĩa mà tiến trình chưa kịp MarkComplete. Khi mọi sản phẩm tổng hợp đã đủ
			// thì bù phán đoán hoàn kết theo sự thật trước rồi mới giao cho Router, tránh tập khép lại bị phân nhầm đi mở tập mới.
			if state.AggregateRefresh == nil && state.Progress != nil && state.Progress.Layered &&
				state.Progress.Phase == domain.PhaseWriting && state.ArcBoundary != nil &&
				state.ArcBoundary.IsVolumeEnd && state.HasArcReview && state.HasArcSummary && state.HasVolumeSummary {
				complete, reconcileErr := tools.ReconcileLayeredCompletion(e.store)
				if reconcileErr != nil {
					e.pauseWithNotify(notify.KindWorkerFailure, "Khôi phục trạng thái hoàn kết thất bại, đã tạm dừng: "+reconcileErr.Error())
					return
				}
				if complete {
					continue
				}
			}
			inst = flow.Route(state)
		}
		if inst == nil {
			var err error
			inst, err = e.planStartFallback(ctx)
			if err != nil {
				e.pauseWithNotify(notify.KindPlanStart, "Đọc sự thật để khôi phục hoạch định thất bại, đã tạm dừng: "+err.Error())
				return
			}
		}
		if inst == nil {
			// Tình huống ngữ nghĩa hoặc trạng thái cuối: hoàn thành sách → tổng kết xác định; còn lại (Steering sót lại...)
			// → tự dừng máy, chờ người dùng Continue / can thiệp.
			return
		}
		replaced, err := e.precheck(inst)
		if err != nil {
			e.pauseWithNotify(notify.KindWorkerFailure, "Kiểm tra tiền đề phân công thất bại, đã tạm dừng: "+err.Error())
			return
		}
		if replaced != nil {
			inst = replaced
		}
		allowed, gateErr := e.gate.Allow(inst)
		if gateErr != nil {
			e.pauseWithNotify(notify.KindAdvanceGate, "Lỗi điều khiển tiến chương, đã tạm dừng: "+gateErr.Error())
			return
		}
		if !allowed {
			return
		}
		if stop := e.trackDeadlock(ctx, &inst); stop {
			return
		}
		if inst == nil {
			continue // phán định bế tắc yêu cầu tính lại định tuyến
		}

		err = e.runWorker(ctx, inst)
		if ctx.Err() != nil {
			return
		}
		e.rememberWorkerError(inst, err)
		if err != nil {
			// trackDeadlock đã ghi trước lần thử này trước khi phân công. Lỗi chưa đi vào thực thi ngữ nghĩa
			// hữu hiệu của Worker không được tính là "cùng nhiệm vụ không tiến triển".
			e.discardNonSemanticDeadlockAttempt(inst, err)
			if stop := e.handleWorkerError(ctx, inst, err); stop {
				return
			}
		}

		// Biên chính sách: cầm lỗ ngân sách ưu tiên hơn tạm dừng nghiệm thu/tiến chương.
		if e.budget.HandleBoundary() {
			return
		}
		if e.gate.HandleBoundary() {
			return
		}
	}
}

func (e *engine) takeNext() *flow.Instruction {
	e.mu.Lock()
	defer e.mu.Unlock()
	inst := e.next
	e.next = nil
	e.deferGateForNext = false
	return inst
}

func (e *engine) nextDefersGate() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.next != nil && e.deferGateForNext
}

// planStartFallback phủ hai cửa sổ thiếu sự thật hoạch định khiến Route không suy ra được nhà hoạch định:
//  1. Phán định đã ghi đĩa, save_foundation đầu tiên chưa xảy ra → chạy tiếp theo PlanStartRecord đã cố định,
//     không phán định lại (RFC §6); foundation đầu tiên ghi đĩa xong thì tier đã có, nhánh bổ sung tiếp quản.
//  2. Phán định chưa từng hoàn tất (mô hình trục trặc lúc khởi động) nhưng còn sự thật đầu vào StartPrompt → phán định bù tại chỗ.
//     Đây là thử lại của phán định lần đầu, không vi phạm "khôi phục không dựa vào phán định lại" — kỷ luật đó nhắm vào phán định đã có.
//     Phán định bù thất bại thì tạm dừng tường minh: khởi động thất bại không được phép dừng máy câm lặng.
func (e *engine) planStartFallback(ctx context.Context) (*flow.Instruction, error) {
	progress, err := e.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("load progress: %w", err)
	}
	if progress == nil {
		return nil, nil
	}
	if progress.Phase == domain.PhaseWriting || progress.Phase == domain.PhaseComplete {
		return nil, nil
	}
	meta, err := e.store.RunMeta.Load()
	if err != nil {
		return nil, fmt.Errorf("load run meta: %w", err)
	}
	if meta == nil || meta.PlanningTier != "" {
		return nil, nil
	}
	missing, err := e.store.FoundationMissing()
	if err != nil {
		return nil, fmt.Errorf("load foundation state: %w", err)
	}
	if len(missing) == 0 {
		return nil, nil
	}
	if meta.PlanStart != nil {
		return &flow.Instruction{
			Agent:  meta.PlanStart.Planner,
			Task:   meta.PlanStart.PlannerTask,
			Reason: "Bắt đầu hoạch định theo phán định khởi động đã cố định",
		}, nil
	}
	if meta.StartPrompt == "" {
		return nil, nil
	}
	return e.retryPlanStart(ctx, meta.StartPrompt), nil
}

// retryPlanStart phán định bù quyết định khởi động rồi cố định lại (phán định ghi thành sự thật trước rồi mới thực thi, cùng cấu trúc với StartPrepared).
func (e *engine) retryPlanStart(ctx context.Context, prompt string) *flow.Instruction {
	start := time.Now()
	decision, derr := runObservedDecision(e.observer, "Phán định khởi động bù", func() (arbiter.PlanStartDecision, error) {
		return arbiter.DecidePlanStart(ctx, e.arbiterModel, e.planStartPrompt, prompt, e.style)
	})
	rec := storepkg.DecisionRecord{Kind: "plan_start", Decider: "arbiter", Input: prompt,
		Reason: decision.Reason, DurationMs: time.Since(start).Milliseconds()}
	if derr == nil {
		if data, err := json.Marshal(decision); err == nil {
			rec.Decision = data
		}
	} else {
		rec.Error = derr.Error()
	}
	rec, recErr := e.store.Decisions.Append(rec)
	if recErr != nil {
		slog.Warn("Ghi nhật ký kiểm toán phán định khởi động bù thất bại", "module", "engine", "err", recErr)
	}
	if derr != nil {
		e.pauseWithNotify(notify.KindPlanStart, "Phán định khởi động thất bại, đã tạm dừng (hãy kiểm tra cấu hình mô hình/mạng rồi tiếp tục): "+derr.Error())
		return nil
	}
	if err := e.store.RunMeta.SetPlanStart(domain.PlanStartRecord{
		RawPrompt: prompt, Planner: decision.Planner, PlannerTask: decision.Task, DecisionID: rec.ID,
	}); err != nil {
		e.pauseWithNotify(notify.KindPlanStart, "Không ghi được phán định khởi động xuống đĩa, đã tạm dừng: "+err.Error())
		return nil
	}
	e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "info",
		Summary: fmt.Sprintf("Đã bổ sung phán định khởi động (nhà hoạch định: %s — %s)", decision.Planner, decision.Reason)})
	return &flow.Instruction{Agent: decision.Planner, Task: decision.Task, Reason: decision.Reason}
}

// precheck là hiện thân xác định của ToolGate cũ: lệnh phân công không hợp lệ thì viết lại thẳng, không cần lời dạy bảo.
func (e *engine) precheck(inst *flow.Instruction) (*flow.Instruction, error) {
	progress, err := e.store.Progress.Load()
	if err != nil {
		return nil, fmt.Errorf("load progress: %w", err)
	}
	if progress != nil && progress.Phase == domain.PhaseComplete {
		// Ở kỳ hoàn thành sách, lối ra hợp lệ duy nhất là reopen (động tác can thiệp), mọi lệnh phân công đều bị bỏ.
		slog.Warn("Bỏ lệnh phân công ở kỳ hoàn thành sách", "module", "engine", "agent", inst.Agent)
		return &flow.Instruction{}, nil // đặt rỗng: vòng sau Route về nil và tự dừng máy
	}
	if inst.Agent == "writer" {
		if progress == nil || progress.Phase != domain.PhaseWriting {
			phase := "<nil>"
			if progress != nil {
				phase = string(progress.Phase)
			}
			return nil, fmt.Errorf("writer chỉ được phân công ở giai đoạn writing (phase hiện tại=%s): %w", phase, errInvalidWriteTarget)
		}
		ch, err := writerTargetChapter(e.store)
		if err != nil {
			return nil, err
		}
		if ch > 0 {
			if err := tools.EnsureChapterExpanded(e.store, ch); err != nil {
				if !errors.Is(err, errs.ErrToolPrecondition) {
					return nil, err
				}
				// Chương đích chưa được mở rộng → xác định chuyển phân công cho architect_long mở rộng (lời dạy bảo của gate cũ
				// là nói cho LLM nghe; Engine làm thẳng việc đúng).
				return &flow.Instruction{
					Agent:  "architect_long",
					Task:   fmt.Sprintf("Cung kế tiếp đang ở dạng bộ khung (%s). Gọi expand_next_arc để mở cung kế tiếp; nếu tập hiện tại đã viết xong thì dùng save_foundation(type=append_volume) để thêm và mở tập kế tiếp.", err),
					Reason: "Chương đích chưa được mở rộng, phải mở trước rồi mới viết tiếp",
				}, nil
			}
		}
		e.refresh()
	}
	return nil, nil
}

// writerTargetChapter suy ra chương mà lần phân công writer kế tiếp sẽ thực sự viết (đầu hàng đợi viết lại, không thì chương kế).
func writerTargetChapter(st *storepkg.Store) (int, error) {
	progress, err := st.Progress.Load()
	if err != nil {
		return 0, fmt.Errorf("load progress: %w", err)
	}
	if progress == nil {
		return 0, fmt.Errorf("progress chưa được khởi tạo")
	}
	if len(progress.PendingRewrites) > 0 {
		return progress.PendingRewrites[0], nil
	}
	return progress.NextChapter(), nil
}

// trackDeadlock duy trì bộ đếm bế tắc: cùng Agent+Task xuất hiện liên tiếp nghĩa là vòng trước
// chưa thỏa hậu điều kiện định tuyến. Các checkpoint trung gian plan/draft/edit bên trong Worker
// chỉ dùng để khôi phục và quan sát, không được đặt lại bộ đếm cấp Engine (issue #84).
// repeats đạt ngưỡng thì hỏi Arbiter, đạt trần cứng thì ngắt thẳng.
// Trả về stop=true nghĩa là phải kết thúc vòng lặp; inst có thể bị Arbiter viết lại (reroute) hoặc đặt nil (tính lại).
func (e *engine) trackDeadlock(ctx context.Context, inst **flow.Instruction) (stop bool) {
	in := *inst
	if in == nil || in.Agent == "" {
		*inst = nil
		return false
	}
	key := instructionKey(in)
	if key == e.lastKey {
		e.repeats++
	} else {
		e.lastKey, e.repeats = key, 1
	}
	if e.repeats < deadlockConsultAt {
		return false
	}
	if e.repeats >= deadlockAbortAt {
		e.pauseStuck(notify.KindDeadlock, in, fmt.Sprintf("Ngắt bế tắc: lệnh lặp %d lần liên tiếp không tiến triển (%s), đã tạm dừng chờ người can thiệp", e.repeats, in.Agent))
		return true
	}
	// Arbiter tư vấn bế tắc (repeats ∈ [consultAt, abortAt)). Phán định retry không xóa bộ đếm.
	facts := e.failureFacts("deadlock", in, e.workerErrorFor(in))
	decision, err := runObservedDecision(e.observer, "Phán định bế tắc", func() (arbiter.FailureDecision, error) {
		return arbiter.DecideFailure(ctx, e.arbiterModel, e.failurePrompt, facts)
	})
	e.recordFailureDecision("deadlock", in, facts, decision, err)
	if err != nil {
		e.pauseWithNotify(notify.KindDeadlock, "Phán định bế tắc thất bại, đã tạm dừng chờ người can thiệp: "+err.Error())
		return true
	}
	switch decision.Action {
	case "retry":
		return false
	case "reroute":
		*inst = &flow.Instruction{Agent: decision.Dispatch.Agent, Task: decision.Dispatch.Task, Reason: decision.Reason}
		return false
	default: // abort
		e.pauseStuck(notify.KindDeadlock, in, "Phán định bế tắc: "+decision.Reason)
		return true
	}
}

// runWorker chạy thẳng subagent một lần: sự kiện DISPATCH + chuyển tiếp tiến độ + phân tích kết quả.
func (e *engine) runWorker(ctx context.Context, inst *flow.Instruction) error {
	e.observer.dispatchStart(inst.Agent, inst.Task, inst.Reason)
	// Nhiệm vụ writer được đánh dấu trước là đang tiến hành (nhất quán với Dispatcher cũ: đề cương trên UI phản ánh ngay "▸ đang viết").
	if inst.Agent == "writer" && inst.Chapter > 0 {
		if err := e.store.Progress.ValidateChapterWork(inst.Chapter); err != nil {
			runErr := fmt.Errorf("%w: %w", errInvalidWriteTarget, err)
			e.observer.dispatchFinish(inst.Agent, runErr)
			return runErr
		}
		if err := e.store.Progress.StartChapter(inst.Chapter); err != nil {
			runErr := fmt.Errorf("%w: đánh dấu chương %d đang tiến hành thất bại: %w", errInvalidWriteTarget, inst.Chapter, err)
			e.observer.dispatchFinish(inst.Agent, runErr)
			return runErr
		}
	}

	// Tiến độ của Worker được chuyển tiếp tới observer qua ToolProgress trong ctx.
	runCtx := agentcore.WithToolProgress(ctx, func(p agentcore.ProgressPayload) {
		e.observer.workerProgress(p)
	})
	_, err := e.workers.Run(runCtx, inst.Agent, inst.Task)
	if err == nil {
		// Thành công thì xóa theo dõi thất bại: lần thất bại sau của cùng khóa lại được hưởng suất "thử lại một lần trước".
		e.failedKey = ""
	}
	e.observer.dispatchFinish(inst.Agent, err)
	return err
}

// handleWorkerError thử lại một lần với cùng lệnh, sau đó giao loại lỗi và sự thật hiện tại cho Arbiter.
// Engine không viết cứng lỗi thực thi nào "chắc chắn không thể khôi phục"; việc đổi phân công theo ngữ nghĩa do mô hình quyết, ranh giới Store tiếp tục
// lo chặn các lần ghi không hợp lệ.
func (e *engine) handleWorkerError(ctx context.Context, inst *flow.Instruction, werr error) (stop bool) {
	msg := werr.Error()

	key := instructionKey(inst)
	if e.failedKey != key {
		// Thất bại lần đầu: thử lại lệnh cũ một lần (vòng sau Route tính lại, dẫn dắt bằng sự thật nên tự nhiên idempotent).
		e.failedKey = key
		return false
	}
	e.failedKey = ""
	facts := e.failureFacts("worker_failure", inst, werr)
	decision, err := runObservedDecision(e.observer, "Phán định thất bại", func() (arbiter.FailureDecision, error) {
		return arbiter.DecideFailure(ctx, e.arbiterModel, e.failurePrompt, facts)
	})
	e.recordFailureDecision("worker_failure", inst, facts, decision, err)
	if err != nil {
		e.pauseWithNotify(notify.KindWorkerFailure, "Không dùng được phán định thất bại, đã tạm dừng chờ người can thiệp: "+msg+contentFilterAdvice(werr))
		return true
	}
	switch decision.Action {
	case "retry":
		return false
	case "reroute":
		e.mu.Lock()
		e.next = &flow.Instruction{Agent: decision.Dispatch.Agent, Task: decision.Dispatch.Task, Reason: decision.Reason}
		e.deferGateForNext = false
		e.mu.Unlock()
		return false
	default: // abort
		e.pauseStuck(notify.KindWorkerFailure, inst, "Phán định thất bại: "+decision.Reason+contentFilterAdvice(werr))
		return true
	}
}

// pauseStuck tạm dừng khi engine bỏ một lệnh: chương làm lại rời hàng đợi trước rồi mới dừng. Chỉ dùng cho lối ra mà engine
// đã phán đoán lệnh đó không đi được (ngắt bế tắc, phán định bế tắc/thất bại abort); trục trặc hạ tầng như không dùng được phán định vẫn đi
// pauseWithNotify — đó là vấn đề bên ngoài, không nên trả giá bằng một chương làm lại.
func (e *engine) pauseStuck(kind string, inst *flow.Instruction, body string) {
	if e.dropStuckRewrite(inst) {
		body += fmt.Sprintf("; chương %d đã rời hàng đợi làm lại (giữ bản hoàn chỉnh trước đó), tiếp tục sáng tác sẽ đi tiếp từ các chương sau", inst.Chapter)
	}
	e.pauseWithNotify(kind, body)
}

// dropStuckRewrite đưa chương làm lại bị kẹt ra khỏi hàng đợi. PendingRewrites là sự thật bền vững; engine bỏ lệnh này
// mà không cho nó rời hàng đợi thì khởi động lại sẽ phát lại ngay đúng lệnh chết đó, khóa vĩnh viễn cả cuốn sách (issue #110).
// Trả về true nghĩa là đã thật sự rời hàng đợi.
func (e *engine) dropStuckRewrite(inst *flow.Instruction) bool {
	if inst == nil || inst.Agent != "writer" || inst.Chapter <= 0 {
		return false
	}
	progress, err := e.store.Progress.Load()
	if err != nil || progress == nil || !slices.Contains(progress.PendingRewrites, inst.Chapter) {
		return false
	}
	if err := e.store.Progress.CompleteRewrite(inst.Chapter); err != nil {
		slog.Warn("Đưa chương làm lại bị kẹt ra khỏi hàng đợi thất bại", "module", "engine", "chapter", inst.Chapter, "err", err)
		return false
	}
	return true
}

// discardNonSemanticDeadlockAttempt hủy lần thử ngữ nghĩa mà trackDeadlock ghi trước cho lượt phân công này.
// Chỉ loại trừ các loại lỗi ổn định do cuộc gọi mô hình chưa thực thi trọn vẹn; content_filter
// vẫn theo đường tự chữa cũ, còn các trường hợp thật sự không tiến triển như max_turns, stop_guard, hủy vẫn được đếm.
func (e *engine) discardNonSemanticDeadlockAttempt(inst *flow.Instruction, werr error) {
	if inst == nil || !isNonSemanticWorkerFailure(werr) {
		return
	}
	key := instructionKey(inst)
	if e.lastKey != key || e.repeats <= 0 {
		return
	}
	e.repeats--
	if e.repeats == 0 {
		e.lastKey = ""
	}
}

// isNonSemanticWorkerFailure chỉ nhận diện lỗi "lần thực thi mô hình này chưa sinh ra ngữ nghĩa để phán đoán".
// Ưu tiên dựa vào hợp đồng chuỗi lỗi của agentcore; khi chuỗi lỗi bị nhà cung cấp làm phẳng thì dùng lại phân loại của log.
func isNonSemanticWorkerFailure(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, agentcore.ErrContextOverflow) || errors.Is(err, agentcore.ErrStreamPartial) {
		return true
	}
	providerErr := agentcore.ClassifyProvider(err)
	classified := errors.Is(providerErr, agentcore.ErrProviderStreamIdle) ||
		errors.Is(providerErr, agentcore.ErrProviderQuota) ||
		errors.Is(providerErr, agentcore.ErrProviderRateLimit) ||
		errors.Is(providerErr, agentcore.ErrProviderTimeout) ||
		errors.Is(providerErr, agentcore.ErrProviderAuth) ||
		errors.Is(providerErr, agentcore.ErrProviderNetwork) ||
		errors.Is(providerErr, agentcore.ErrProviderOverloaded)
	return classified || errorKind(err, err.Error()) == "overloaded"
}

func instructionKey(inst *flow.Instruction) string {
	if inst == nil {
		return ""
	}
	return inst.Agent + "\x00" + inst.Task
}

func (e *engine) rememberWorkerError(inst *flow.Instruction, workerErr error) {
	if workerErr == nil || inst == nil {
		e.lastWorkerErrorKey, e.lastWorkerError = "", nil
		return
	}
	e.lastWorkerErrorKey, e.lastWorkerError = instructionKey(inst), workerErr
}

func (e *engine) workerErrorFor(inst *flow.Instruction) error {
	if e.lastWorkerErrorKey != instructionKey(inst) {
		return nil
	}
	return e.lastWorkerError
}

// contentFilterAdvice đính kèm lối ra người dùng làm được vào lần tạm dừng do kiểm duyệt nội dung chặn.
// Kiểm duyệt là hộp đen của nhà cung cấp, kiểm tra trước/né tránh đều không khả thi, chỉ có thể đưa quyết định tới tay người dùng;
// bản thân việc bị chặn không ngắt sớm — đổi ngữ cảnh rồi phân công lại có tỉ lệ tự chữa thật (đo ở ch21-24),
// nên đi hết "thử lại miễn phí → phán định" rồi mới tạm dừng.
func contentFilterAdvice(werr error) string {
	if !errors.Is(werr, agentcore.ErrProviderContentFilter) {
		return ""
	}
	return ". Đây là kiểm duyệt nội dung của nhà cung cấp chặn (không phải lỗi cục bộ), có thể chọn: /model chuyển sang nhà cung cấp không có tầng kiểm duyệt rồi nhập \"tiếp tục\"; hoặc sửa câu chữ bản nháp chương này (drafts/) rồi tiếp tục; thử lại nguyên trạng nhiều khả năng vẫn bị chặn"
}

// errInvalidWriteTarget đánh dấu đích viết không hợp lệ bị kiểm tra tiền đề của runWorker chặn, để chuỗi lỗi và
// sự kiện cho Arbiter giữ ngữ nghĩa ổn định; thử lại hay đổi phân công vẫn do quy trình thất bại thống nhất quyết định.
var errInvalidWriteTarget = errors.New("đích viết không hợp lệ")

func (e *engine) failureFacts(kind string, inst *flow.Instruction, workerErr error) arbiter.FailureFacts {
	f := arbiter.FailureFacts{Kind: kind, Agent: inst.Agent, Task: inst.Task, Repeats: e.repeats}
	if workerErr != nil {
		f.Error = workerErr.Error()
		f.ErrorKind = errorKind(workerErr, f.Error)
		if f.ErrorKind == "" {
			f.ErrorKind = "unknown"
		}
	}
	missing, err := e.store.FoundationMissing()
	if err != nil {
		f.FactWarnings = append(f.FactWarnings, "đọc trạng thái thiết định nền tảng thất bại: "+err.Error())
	} else {
		f.FoundationGap = missing
	}
	p, err := e.store.Progress.Load()
	if err != nil {
		f.FactWarnings = append(f.FactWarnings, "đọc tiến độ sáng tác thất bại: "+err.Error())
	}
	if p != nil {
		f.Phase = string(p.Phase)
		f.NextChapter = p.NextChapter()
		f.PendingQueue = p.PendingRewrites
	}
	return f
}

func (e *engine) recordFailureDecision(kind string, inst *flow.Instruction, facts arbiter.FailureFacts, d arbiter.FailureDecision, derr error) {
	rec := storepkg.DecisionRecord{Kind: kind, Decider: "arbiter", Input: inst.Agent + ": " + inst.Task, Reason: d.Reason}
	if data, err := json.Marshal(facts); err == nil {
		rec.Facts = data
	}
	if derr == nil {
		if data, err := json.Marshal(d); err == nil {
			rec.Decision = data
		}
	} else {
		rec.Error = derr.Error()
	}
	if _, err := e.store.Decisions.Append(rec); err != nil {
		slog.Warn("Ghi nhật ký kiểm toán phán định thất bại", "module", "engine", "kind", kind, "err", err)
	}
}

// applyPendingOps commit các động tác điều khiển của can thiệp ở biên vòng lặp; rút cạn theo vòng — hỏi lại đồng bộ
// (reconsult) có thể thêm động tác mới trong lúc áp dụng, phải tiêu hóa hết trong cùng biên này, nếu không ở giữa sẽ
// phân công dư một worker (can thiệp phải có hiệu lực trước phần sáng tác sau đó).
// Trả về việc có hold+dispatch phải thực thi lệnh phân công đi kèm trước hay không; nếu có thì bên gọi hoãn kiểm tra Gate.
func (e *engine) applyPendingOps(ctx context.Context) (deferGate bool) {
	for {
		e.mu.Lock()
		ops := e.pending
		e.pending = nil
		e.mu.Unlock()
		if len(ops) == 0 {
			return deferGate
		}
		for _, op := range ops {
			pairedHoldDispatch := op.hold != nil && !op.hold.Cancel && op.dispatch != nil
			err := e.applyControlOp(ctx, op)
			if err != nil {
				// Lưu động tác thất bại: host đã xóa PendingSteer theo nhánh "xếp hàng thành công",
				// ở đây ghi trả cả can thiệp, khi khôi phục/tiếp tục sẽ phán định lại và thử lại (động tác idempotent + hỏi lại theo sự kiện mới).
				if op.text != "" {
					if serr := e.store.RunMeta.SetPendingSteer(op.text); serr != nil {
						slog.Warn("Ghi trả can thiệp thất bại", "module", "engine", "err", serr)
					}
				}
				e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
					Summary: "Thực thi can thiệp thất bại, đã giữ lại; sẽ tự thử lại khi khôi phục/tiếp tục"})
			} else if pairedHoldDispatch && e.nextDefersGate() {
				// Chỉ khi cả hold và lệnh phân công đi kèm đều ghi thành công mới được vòng qua Gate lần này.
				// Ghi hold thất bại hoặc lệnh phân công bị bỏ vì sự kiện quá hạn mà vẫn vòng qua thì đều khiến
				// Worker không được bảo vệ đi tiếp.
				deferGate = true
			}
		}
	}
}

// applyControlOp thực thi một động tác điều khiển (hold ghi thẳng RunMeta, reopen gọi lõi công cụ, dispatch đối chiếu trước).
// Khi engine không chạy, host gọi thẳng hàm này trên đường can thiệp; trả về lỗi lưu đầu tiên (bên gọi dựa vào đó quyết định
// có giữ PendingSteer để phát lại khi khôi phục hay không).
func (e *engine) applyControlOp(ctx context.Context, op controlOp) error {
	var firstErr error
	fail := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	if op.dispatch != nil {
		// Expect phải được đối chiếu trước khi ghi các động tác đi kèm như hold. Nếu không, lệnh phân công quá hạn sẽ để lại hold cũ,
		// xung đột với hold do phán định lại theo sự kiện mới, cuối cùng chỉ tạm dừng mà bỏ sót phần sửa.
		fresh, err := arbiter.CollectInterventionFacts(e.store)
		if err != nil {
			return fmt.Errorf("làm mới sự kiện can thiệp: %w", err)
		}
		if fresh.Phase != op.facts.Phase || fresh.Flow != op.facts.Flow ||
			fresh.QueueHead() != op.facts.QueueHead() {
			e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Level: "warn",
				Summary: "Phân công theo phán định đã lỗi thời (sự kiện đã tiến triển), phán định lại theo sự kiện mới nhất"})
			e.recordStale(op)
			if op.text != "" && e.reconsult != nil {
				// Hỏi lại đồng bộ: can thiệp phải có hiệu lực trước phần sáng tác sau đó — bất đồng bộ sẽ khiến engine phân công
				// thêm một worker trước khi phán định mới hạ xuống. Động tác mới được applyPendingOps rút cạn ngay trong biên này.
				e.reconsult(op.text)
			}
			return nil
		}
	}
	if op.hold != nil {
		if op.hold.Cancel {
			meta, err := e.store.RunMeta.Load()
			if err != nil {
				e.emitEvent(Event{Time: time.Now(), Category: "ERROR", Summary: "Đọc lệnh tạm dừng một lần thất bại: " + err.Error(), Level: "error"})
				return err
			}
			if meta != nil && meta.AdvanceHold != nil {
				if err := e.store.RunMeta.ClearAdvanceHold(*meta.AdvanceHold); err != nil {
					e.emitEvent(Event{Time: time.Now(), Category: "ERROR", Summary: "Hủy lệnh tạm dừng một lần thất bại: " + err.Error(), Level: "error"})
					return err
				}
			}
			e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Đã hủy lệnh tạm dừng một lần", Level: "info"})
		} else {
			hold := domain.AdvanceHold{After: op.hold.After, TargetChapter: op.hold.TargetChapter, Reason: op.hold.Reason}
			if err := e.store.RunMeta.SetAdvanceHold(hold); err != nil {
				e.emitEvent(Event{Time: time.Now(), Category: "ERROR", Summary: "Đặt lệnh tạm dừng một lần thất bại: " + err.Error(), Level: "error"})
				return err // hold chưa ghi đĩa thì dispatch liên quan không được thực thi
			}
			e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: "Đã đặt lệnh tạm dừng một lần: " + op.hold.Reason, Level: "info"})
		}
	}
	if op.reopen != nil {
		if err := tools.ReopenBook(e.store, op.reopen.Chapters, op.reopen.Reason); err != nil {
			e.emitEvent(Event{Time: time.Now(), Category: "ERROR", Summary: "Mở lại sách để làm lại thất bại: " + err.Error(), Level: "error"})
			fail(err)
		} else {
			e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM",
				Summary: fmt.Sprintf("Đã mở lại sách để làm lại: chương %v vào hàng đợi", op.reopen.Chapters), Level: "info"})
		}
	}
	if op.dispatch != nil {
		// Expect đã được đối chiếu trước mọi lần ghi trạng thái đi kèm. CheckpointSeq chỉ để kiểm toán, không tham gia
		// đối chiếu: khi can thiệp tới thì worker phần lớn đang chạy, seq tất yếu tiến lên.
		e.mu.Lock()
		// Cửa sổ đã biết (biên best-effort, xem engine-arbiter.md mục làm rõ ③): từ đây lệnh phân công nằm trong bộ nhớ,
		// bị giết cứng trước khi worker khởi động (kill -9, defer không chạy) sẽ mất ý định phân công lần này —
		// thoát bình thường/Abort thì defer của run ghi trả PendingSteer lo liệu.
		e.next = &flow.Instruction{Agent: op.dispatch.Agent, Task: interventionDispatchTask(op.dispatch.Task, op.text), Reason: "Phán định can thiệp của người dùng"}
		e.deferGateForNext = op.hold != nil && !op.hold.Cancel
		e.mu.Unlock()
	}
	return firstErr
}

// interventionDispatchTask giữ nguyên can thiệp gốc của người dùng, tránh Arbiter vô ý mở rộng
// mục tiêu sửa khi thuật lại nhiệm vụ. Phía sau có thể đọc ngữ cảnh rộng hơn để phán đoán, nhưng chỉ được coi nguyên văn là nguồn ủy quyền hành động.
func interventionDispatchTask(task, original string) string {
	task = strings.TrimSpace(task)
	if strings.TrimSpace(original) == "" {
		return task
	}
	return task + "\n\nCan thiệp gốc của người dùng (nguồn ủy quyền duy nhất cho lần sửa này; ngữ cảnh chỉ dùng để hiểu, không được mở rộng mục tiêu hay phạm vi):\n" + original
}

func (e *engine) recordStale(op controlOp) {
	rec := storepkg.DecisionRecord{Kind: "decision_stale", Decider: "engine", Input: op.text}
	if data, err := json.Marshal(op.facts); err == nil {
		rec.Facts = data
	}
	if _, err := e.store.Decisions.Append(rec); err != nil {
		slog.Warn("Ghi bản ghi stale thất bại", "module", "engine", "err", err)
	}
}

// pauseWithNotify là engine tự tạm dừng (ngắt bế tắc/phán định thất bại abort): thông báo ngoài màn hình + đi theo ngữ nghĩa
// tạm dừng thống nhất của host (onPause → abortWithEvent: lifecycle=paused + sự kiện trong màn hình + cancel ctx).
func (e *engine) pauseWithNotify(kind, body string) {
	e.notify(kind, "warn", "ainovel: engine tạm dừng", body)
	if e.onPause != nil {
		e.onPause(body)
		return
	}
	e.emitEvent(Event{Time: time.Now(), Category: "SYSTEM", Summary: body, Level: "warn"})
	e.abort()
}

// completionSummary là báo cáo kết thúc xác định khi hoàn thành sách, không tốn cuộc gọi LLM.
func completionSummary(progress domain.Progress, book domain.BookMetadata) string {
	var b strings.Builder
	fmt.Fprintf(&b, "《%s》sáng tác hoàn thành: %d chương %d chữ", book.Title, len(progress.CompletedChapters), progress.TotalWordCount)
	return b.String()
}
