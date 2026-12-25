package host

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

// errorKind classifies a runtime error into a stable, short label for log
// filtering and alert routing. Returns "" when no special tag applies.
//
// err is the live error chain (may be nil after JSON serialization); msg is
// the rendered string fallback used when the chain has been flattened
// (e.g. inside sub-agent JSON results).
func errorKind(err error, msg string) string {
	if kind := agentcore.ErrorKind(err); kind != "" && kind != "unknown" {
		return kind
	}
	if msg == "" {
		return ""
	}
	if kind := agentcore.ErrorKind(errors.New(msg)); kind != "unknown" {
		return kind
	}
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "tool argument validation failed"):
		return "tool_validation"
	case strings.Contains(lower, "too many concurrent requests"):
		return "overloaded"
	// providerError của litellm gắn loại lỗi có cấu trúc vào cuối văn bản.
	// Bản thân HTTP/2 INTERNAL_ERROR không có từ khóa để phân loại, giữ dấu network tường minh này là đủ.
	case strings.Contains(lower, "[network,"):
		return "network"
	}
	return ""
}

// Bộ đếm ID sự kiện tăng đơn điệu; kết hợp với timestamp tạo ID ổn định.
var eventIDCounter uint64

func nextEventID() string {
	return fmt.Sprintf("e%d", atomic.AddUint64(&eventIDCounter, 1))
}

// activeCall ghi ID, thời điểm bắt đầu và summary của một lần gọi đang tiến hành.
// summary được điền lại vào finish Event khi hoàn thành, đảm bảo replay (runtime queue) có thể khôi phục nội dung dòng.
type activeCall struct {
	id      string
	start   time.Time
	summary string
	depth   int
}

// observer chiếu lệnh phân công của Engine và tiến độ của Worker vào các kênh xuất của Host.
// Đây là observer thuần túy, không tham gia bất kỳ quyết định điều khiển nào.
type observer struct {
	emitEv  func(Event)
	emitD   func(string)
	emitC   func()
	store   *storepkg.Store // Dùng để lưu runtime queue (ReplayQueue tiêu thụ)
	agents  map[string]*agentState
	agentMu sync.Mutex

	streamThinking      bool
	lastThinkingByAgent map[string]string          // agent → văn bản thinking tích lũy gần nhất (dùng để trích delta gia tăng)
	dispatchStarts      map[string]*activeCall     // dispatched agent → lần gọi DISPATCH đang tiến hành
	modelStarts         map[string]*activeCall     // agent → phản hồi mô hình đang tiến hành
	toolStarts          map[string]*activeCall     // agent → lần gọi TOOL đang tiến hành
	streamExtractors    map[string]*agentExtractor // agent → bộ trích nội dung từ tham số JSON của lần gọi công cụ hiện tại
	retryEvents         map[string]string          // retry scope → event ID, cập nhật tại chỗ trên cùng một dòng (2/7)
	streamHasContent    bool                       // streamRound hiện tại đã xuất nội dung chưa (để xét có cần ngăn cách đoạn không)
	streamLastByte      byte                       // byte cuối của lần xuất luồng gần nhất (để bổ sung ngắt dòng chính xác)
}

// agentExtractor ghi lại tên công cụ và instance bộ trích mà một agent đang trích xuất hiện tại.
// Tên công cụ dùng để phát hiện "lần gọi công cụ mới bắt đầu", tránh cache bị ô nhiễm bởi dư cặn vòng trước.
type agentExtractor struct {
	tool       string
	ext        *jsonFieldExtractor
	emittedAny bool // extractor này đã sản xuất nội dung nào chưa; dùng để bổ sung ngăn cách đoạn trước lần xuất đầu tiên
}

type agentState struct {
	name    string
	state   string
	tool    string
	summary string
	turn    int
	context AgentContextSnapshot
	updated time.Time
}

func newObserver(s *storepkg.Store, emitEv func(Event), emitD func(string), emitC func()) *observer {
	return &observer{
		emitEv:              emitEv,
		emitD:               emitD,
		emitC:               emitC,
		store:               s,
		agents:              make(map[string]*agentState),
		lastThinkingByAgent: make(map[string]string),
		dispatchStarts:      make(map[string]*activeCall),
		modelStarts:         make(map[string]*activeCall),
		toolStarts:          make(map[string]*activeCall),
		streamExtractors:    make(map[string]*agentExtractor),
		retryEvents:         make(map[string]string),
	}
}

// ── Lối vào do Engine dẫn trực tiếp ──
//
// Engine chạy thẳng Worker, nguồn sự kiện chia làm hai đường:
//  1. dispatchStart/dispatchFinish — Engine gọi thẳng ở ranh giới phân công (dòng DISPATCH)
//  2. workerProgress — chuyển tiếp tiến độ của Worker (ToolProgress trong ctx),
//     do handleToolUpdate xử lý thống nhất TOOL/chính văn streaming/thinking/retry/context
//     (dòng TOOL/chính văn streaming/thinking/retry/context).

// dispatchStart ghi nhận một lượt phân công Worker bắt đầu và phát dòng DISPATCH.
func (o *observer) dispatchStart(agent, task, reason string) {
	summary := dispatchSummary(agent, task)
	o.updateAgent(agent, func(a *agentState) {
		a.state = "working"
		a.tool = ""
		a.summary = fmt.Sprintf("engine → %s", summary)
	})
	id := nextEventID()
	o.dispatchStarts[agent] = &activeCall{id: id, start: time.Now(), summary: summary}
	o.emitAndLog(Event{
		ID:       id,
		Time:     time.Now(),
		Category: "DISPATCH",
		Agent:    agent,
		Summary:  summary,
		Detail:   dispatchDetail(task, reason),
		Level:    "info",
	})
}

// dispatchFinish đưa dòng DISPATCH về trạng thái hoàn thành và đặt lại trạng thái Worker;
// dọn các dòng MODEL / TOOL chưa kết thúc dưới tên Worker đó.
func (o *observer) dispatchFinish(agent string, runErr error) {
	o.updateAgent(agent, func(a *agentState) {
		a.state = "idle"
		a.tool = ""
	})
	delete(o.lastThinkingByAgent, agent)
	if call, ok := o.modelStarts[agent]; ok {
		delete(o.modelStarts, agent)
		o.emitCallFinish(call, "MODEL", agent, runErr)
	}
	if call, ok := o.toolStarts[agent]; ok {
		delete(o.toolStarts, agent)
		delete(o.streamExtractors, agent)
		o.emitCallFinish(call, "TOOL", agent, runErr)
	}
	if call, ok := o.dispatchStarts[agent]; ok {
		delete(o.dispatchStarts, agent)
		o.emitCallFinish(call, "DISPATCH", agent, runErr)
	}
	o.streamClear()
}

// workerProgress khớp chuyển tiếp tiến độ của Worker vào luồng xử lý ToolExecUpdate sẵn có.
func (o *observer) workerProgress(p agentcore.ProgressPayload) {
	payload := p
	o.handleToolUpdate(agentcore.Event{Type: agentcore.EventToolExecUpdate, Progress: &payload})
}

func (o *observer) finalize() {
	o.agentMu.Lock()
	defer o.agentMu.Unlock()
	for _, a := range o.agents {
		a.state = "idle"
		a.tool = ""
	}
}

func (o *observer) retryEventID(scope string, attempt int) string {
	if strings.TrimSpace(scope) == "" {
		scope = "engine"
	}
	if o.retryEvents == nil {
		o.retryEvents = make(map[string]string)
	}
	if attempt <= 1 || o.retryEvents[scope] == "" {
		o.retryEvents[scope] = nextEventID()
	}
	return o.retryEvents[scope]
}

// emitAndLog dùng cho trạng thái "bắt đầu" của sự kiện loại gọi: gửi cho TUI nhưng không ghi vào runtime queue,
// tránh replay bị trùng "bắt đầu một dòng, hoàn thành lại một dòng". slog được host.emitEvent ghi tập trung.
func (o *observer) emitAndLog(ev Event) {
	o.emitEv(ev)
}

// persistEvent ghi sự kiện vào runtime queue (slog được host.emitEvent ghi tập trung).
func (o *observer) persistEvent(ev Event) {
	if o.store == nil || o.store.Runtime == nil {
		return
	}
	priority := domain.RuntimePriorityBackground
	switch {
	case ev.Level == "error":
		priority = domain.RuntimePriorityControl
	case ev.Category == "SYSTEM" || ev.Category == "ERROR":
		priority = domain.RuntimePriorityControl
	}
	if _, err := o.store.Runtime.AppendQueue(domain.RuntimeQueueItem{
		Time:     ev.Time,
		Priority: priority,
		Category: ev.Category,
		Summary:  ev.Summary,
		Payload:  ev,
	}); err != nil {
		slog.Warn("Lưu sự kiện runtime thất bại", "module", "observer", "category", ev.Category, "err", err)
	}
}

func (o *observer) updateAgent(name string, fn func(*agentState)) {
	if name == "" {
		return
	}
	o.agentMu.Lock()
	defer o.agentMu.Unlock()
	a, ok := o.agents[name]
	if !ok {
		a = &agentState{name: name, state: "idle"}
		o.agents[name] = a
	}
	fn(a)
	a.updated = time.Now()
}

func (o *observer) agentSnapshots() []AgentSnapshot {
	o.agentMu.Lock()
	defer o.agentMu.Unlock()
	snaps := make([]AgentSnapshot, 0, len(o.agents))
	for _, a := range o.agents {
		snaps = append(snaps, AgentSnapshot{
			Name:      a.name,
			State:     a.state,
			Summary:   a.summary,
			Tool:      a.tool,
			Turn:      a.turn,
			Context:   a.context,
			UpdatedAt: a.updated,
		})
	}
	return snaps
}
