package imp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/logger"
	"github.com/voocel/ainovel-cli/internal/store"
)

// Phiên bản prompt/schema đưa vào InputDigest các giai đoạn; tăng khi nâng hợp đồng prompt để artifact hạ nguồn tự mất hiệu lực.
const (
	segmentPromptVersion = "seg-v2" // v2: ranh giới chỉ đặt ở chỗ phân cách thật, tiêu đề chép nguyên từng chữ (đi kèm kiểm tra hồi chiếu tiêu đề)
	analyzePromptVersion = "analyze-v1"
	confirmMethodAuto    = "auto_authorized"
	confirmMethodUser    = "user_confirmed" // xác nhận thủ công tường minh bằng y sau khi xem trước trên TUI
)

// Prompts là system prompt của các hàm ngữ nghĩa. Tổng hợp chia hai giai đoạn: Synthesize ra BookSynthesis toàn sách,
// Range ra RangeDigest của khoảng liên tiếp cho sách dài; cấu trúc đầu ra khác nhau, phải dùng đúng prompt tương ứng.
type Prompts struct {
	Segment    string
	Analyze    string
	Synthesize string
	Range      string
}

// RunBudgets là ngân sách đầu vào/đầu ra của các hàm ngữ nghĩa. Phiên bản đầu dùng hằng số thận trọng;
// sau này nên suy ra từ context window / giới hạn completion của mô hình architect hiện tại, để lô tự lớn theo năng lực (RFC §9.2/§21).
type RunBudgets struct {
	MaxUnitBytes         int
	SegmentChunkBytes    int
	SegmentContextMargin int
	SegmentMaxTokens     int
	Analyze              AnalyzeBudget
	SynthesizeRangeBytes int
	SynthesizeMaxTokens  int
}

// DefaultRunBudgets trả về ngân sách mặc định thận trọng, làm dự phòng khi không biết năng lực mô hình (thăm dò thất bại).
func DefaultRunBudgets() RunBudgets {
	return RunBudgets{
		MaxUnitBytes:         8000,
		SegmentChunkBytes:    24000,
		SegmentContextMargin: 20,
		SegmentMaxTokens:     8192,
		Analyze:              AnalyzeBudget{ContextBytes: 24000, MaxOutputTokens: 8000, PerChapterOutput: 900, PromptOverhead: 2000},
		SynthesizeRangeBytes: 16000,
		SynthesizeMaxTokens:  8192,
	}
}

// ModelRuntime mang sự thật về năng lực mô hình cần cho các lần gọi ngữ nghĩa của imp, do Host tiêm sau khi thăm dò tại biên (RFC §13/§17).
// Để ngân sách tự lớn theo context, thinking gửi theo năng lực; khi toàn giá trị zero thì lùi về mặc định thận trọng,
// hành vi như trước khi nối năng lực. Đầu ra có cấu trúc không phát response_format theo năng lực provider (xem chú thích callProfile).
type ModelRuntime struct {
	ContextTokens int                     // giới hạn ngữ cảnh đầu vào (token)
	Thinking      agentcore.ThinkingLevel // đã resolve theo năng lực; ThinkingAuto("") nghĩa là không gửi tường minh
}

// profile dẫn xuất tùy chọn năng lực gọi (thinking) của runtime này.
func (rt ModelRuntime) profile() callProfile {
	return callProfile{thinking: rt.Thinking}
}

// Caller là hạng mô hình của một hàm ngữ nghĩa: mô hình + sự thật năng lực của mô hình đó (RFC §13.1/§17).
// segment/analyze/synthesize mỗi cái giữ hạng riêng, ngân sách và tùy chọn gọi dẫn xuất theo hạng riêng,
// cửa sổ nhỏ của hạng rẻ chỉ ràng buộc hàm của nó, không kéo lùi các giai đoạn khác.
type Caller struct {
	Model   callModel
	Runtime ModelRuntime
}

// maxOutputTokens là giới hạn đầu ra cho mỗi lần gọi nhập, bằng giới hạn đầu ra mặc định của agent viết (agentcore 65536):
// nhà cung cấp nhận request viết thì nhận request nhập. Không lấy giới hạn completion trong danh mục mô hình: đó là giá trị
// cổng tổng hợp khai báo, không phải giới hạn của interface nhà cung cấp (vd giá trị danh mục của GLM vượt xa 131072 của interface Zhipu, sẽ bị 400 ngay).
const maxOutputTokens = 65536

// budgetsFromRuntime dẫn xuất ngân sách các hàm ngữ nghĩa từ giới hạn context thật của mô hình (RFC §9.2/§21).
// Nhờ vậy "đổi mô hình mạnh hơn thì lô tự lớn, số lần gọi giảm" mới đúng; không biết năng lực thì lùi về mặc định thận trọng.
func budgetsFromRuntime(rt ModelRuntime) RunBudgets {
	if rt.ContextTokens <= 0 {
		return DefaultRunBudgets()
	}
	const bytesPerToken = 3 // quy đổi thận trọng cho văn bản UTF-8: token→byte (ước lượng thấp dung lượng thì an toàn hơn)
	// Đầu ra chiếm tối đa 1/4 ngữ cảnh, để mô hình cửa sổ nhỏ không bị phần dành cho đầu ra đẩy mất đầu vào.
	out := min(rt.ContextTokens/4, maxOutputTokens)
	// Ngân sách đầu vào: ngữ cảnh trừ đầu ra nhìn thấy và ~10% dành cho suy luận/hệ thống, rồi quy đổi sang byte.
	reserve := rt.ContextTokens / 10
	inTokens := rt.ContextTokens - out - reserve
	if inTokens < 2000 {
		inTokens = 2000
	}
	inBytes := inTokens * bytesPerToken
	return RunBudgets{
		MaxUnitBytes:         min(inBytes/2, 32000),
		SegmentChunkBytes:    inBytes,
		SegmentContextMargin: 20,
		SegmentMaxTokens:     out,
		Analyze: AnalyzeBudget{
			ContextBytes:     inBytes,
			MaxOutputTokens:  out,
			PerChapterOutput: 900,
			PromptOverhead:   2000,
		},
		SynthesizeRangeBytes: inBytes,
		SynthesizeMaxTokens:  out,
	}
}

// Confirmation là artifact xác nhận phân tách, ràng buộc với segmentation hiện tại (RFC §8.4).
type Confirmation struct {
	Method   string `json:"method"`
	Chapters int    `json:"chapters"`
}

// StoryResolution là phán quyết của người dùng cho trạng thái truyện uncertain, ràng buộc với synthesis hiện tại (RFC §10.4).
type StoryResolution struct {
	Choice string `json:"choice"` // open / closed
}

// Deps là phụ thuộc hẹp của runner (RFC §17). Ba hàm ngữ nghĩa mỗi cái khai báo hạng mô hình riêng;
// Host mặc định dùng architect cho tất cả, tầng cấu hình có thể trỏ các hàm thiên về cơ học sang hạng rẻ hơn (RFC §13.1).
type Deps struct {
	Store         *store.Store
	CommitChapter ChapterCommitter
	Segment       Caller
	Analyze       Caller
	Synthesize    Caller // range digest và book synthesis cùng hạng (cùng giai đoạn tổng hợp)
	Prompts       Prompts
	Budgets       RunBudgets
}

// budgetsFromDeps dẫn xuất ngân sách theo năng lực hạng riêng của từng hàm ngữ nghĩa (RFC §9.2/§13.1).
func budgetsFromDeps(d Deps) RunBudgets {
	seg := budgetsFromRuntime(d.Segment.Runtime)
	ana := budgetsFromRuntime(d.Analyze.Runtime)
	syn := budgetsFromRuntime(d.Synthesize.Runtime)
	return RunBudgets{
		MaxUnitBytes:         seg.MaxUnitBytes,
		SegmentChunkBytes:    seg.SegmentChunkBytes,
		SegmentContextMargin: seg.SegmentContextMargin,
		SegmentMaxTokens:     seg.SegmentMaxTokens,
		Analyze:              ana.Analyze,
		SynthesizeRangeBytes: syn.SynthesizeRangeBytes,
		SynthesizeMaxTokens:  syn.SynthesizeMaxTokens,
	}
}

// Run thực thi đường ống nhập đầy đủ: LoadState → NextAction → thực hiện một hành động → đọc lại sự thật.
// Chạy trong goroutine riêng; kênh sự kiện trả về do hàm này đóng.
func Run(ctx context.Context, deps Deps, opts Options) (<-chan Event, error) {
	if deps.Store == nil || deps.CommitChapter == nil ||
		deps.Segment.Model == nil || deps.Analyze.Model == nil || deps.Synthesize.Model == nil {
		return nil, fmt.Errorf("deps không đầy đủ")
	}
	if deps.Budgets == (RunBudgets{}) {
		deps.Budgets = budgetsFromDeps(deps)
	}
	// Log luồng nhập tách thành tệp riêng: toàn bộ ghi chép của một lần nhập (sự kiện, thử lại, chuỗi lỗi đầy đủ) không trộn
	// với log engine/TUI, khi điều tra chỉ cần xem một tệp này. Tạo thất bại phải báo lại: bảng điều khiển sẽ chỉ người dùng
	// xem logs/import.log, lùi âm thầm là trỏ tới một tệp không tồn tại (Debug-First).
	log, closeLog, logErr := logger.FileLogger(deps.Store.Dir(), "import.log")
	log.Info("imp runtime mô hình nhập",
		"segment_ctx", deps.Segment.Runtime.ContextTokens,
		"analyze_ctx", deps.Analyze.Runtime.ContextTokens,
		"synthesize_ctx", deps.Synthesize.Runtime.ContextTokens,
		"analyze_max_output", deps.Budgets.Analyze.MaxOutputTokens,
		"analyze_context_bytes", deps.Budgets.Analyze.ContextBytes)
	events := make(chan Event, 32)
	go func() {
		defer close(events)
		defer closeLog()
		r := &runner{deps: deps, opts: opts, events: events, ws: OpenWorkspace(deps.Store.Dir()), log: log}
		if logErr != nil {
			r.emit(StageIngesting, 0, 0, fmt.Sprintf("Không tạo được tệp log nhập (%v), lần này ghi vào log mặc định", logErr), nil)
		}
		r.run(ctx)
	}()
	return events, nil
}

type runner struct {
	deps   Deps
	opts   Options
	events chan Event
	ws     *Workspace
	act    Action       // hành động đang thực hiện, để artifact thất bại ghi giai đoạn
	log    *slog.Logger // log riêng cho việc nhập (logs/import.log); nil thì lùi về logger mặc định
}

func (r *runner) emit(stage Stage, current, total int, msg string, err error) {
	r.send(Event{Time: time.Now(), Stage: stage, Current: current, Total: total, Message: msg, Err: err})
}

func (r *runner) send(ev Event) {
	r.logEvent(ev)
	// Sự kiện trạng thái cuối và điểm dừng mang tín hiệu thành/bại hoặc cần hành động duy nhất (mất xem trước xác nhận hay nhắc --story thì người dùng không biết phải làm gì),
	// bắt buộc phải đến nơi; chỉ sự kiện tiến độ trung gian mới được bỏ khi ùn ứ.
	if ev.Stage == StageError || ev.Stage == StageDone ||
		ev.Stage == StageAwaitingConfirmation || ev.Stage == StageAwaitingStoryStatus {
		r.events <- ev
		return
	}
	select {
	case r.events <- ev:
	default: // kênh đầy thì bỏ tiến độ, tuyệt đối không chặn đường ống
	}
}

// logEvent ghi mỗi sự kiện tiến độ vào log riêng của việc nhập (<gốc sách>/logs/import.log): dòng thử lại trên bảng bị ghi đè tại chỗ,
// bảng biến mất khi nhấn Esc, log là bản ghi quy trình đầy đủ duy nhất để điều tra sau (§14.1).
func (r *runner) logEvent(ev Event) {
	log := r.log
	if log == nil {
		log = slog.Default()
	}
	args := []any{"stage", string(ev.Stage)}
	if ev.Total > 0 {
		args = append(args, "progress", fmt.Sprintf("%d/%d", ev.Current, ev.Total))
	}
	if ev.Err != nil {
		args = append(args, "err", ev.Err)
	}
	level := slog.LevelInfo
	switch {
	case ev.Stage == StageError:
		level = slog.LevelError // trạng thái cuối thất bại là dòng cần lọc ra nhất trong log, không được ghi thành INFO
	case ev.Level == "warn":
		level = slog.LevelWarn
	}
	log.Log(context.Background(), level, ev.Message, args...)
}

func (r *runner) fail(msg string, err error) {
	r.saveFailure(err)
	r.emit(StageError, 0, 0, msg, err)
}

// saveFailure ghi thống nhất các thất bại có kèm phản hồi thô vào failures/ (điểm ghi thứ ba của RFC §14.2),
// mọi hàm ngữ nghĩa như segment/synthesize dùng chung phương án này; đường vớt khi phân tích bị cắt đã tự ghi metadata chi tiết hơn tại chỗ.
// Thất bại không có phản hồi thô (IO, hủy, kiểm tra tiền đề) không có đầu ra mô hình để lưu nên không ghi.
func (r *runner) saveFailure(err error) {
	var se *errSemantic
	var tr *errTruncated
	switch {
	case errors.As(err, &se):
		r.ws.writeFailure(FailureMeta{Stage: string(r.act), Detail: err.Error()}, se.Raw)
	case errors.As(err, &tr):
		r.ws.writeFailure(FailureMeta{Stage: string(r.act), Detail: err.Error(), StopReason: "length"}, tr.Raw)
	}
}

// facts kết hợp sự thật workspace với đối soát phát hành chính thức.
func (r *runner) facts() (Facts, error) {
	return CollectFacts(r.deps.Store, r.ws)
}

// profileFor dẫn xuất tùy chọn gọi của một hạng, và hiển thị lại việc lùi thử lại/hỏi lại vào luồng sự kiện của giai đoạn tương ứng:
// lùi thử lại có thể im lặng cộng dồn hơn 2 phút, không hiển thị thì người dùng tưởng bị treo (§14.1).
// Key chỉ cấp cho lùi thử lại request (kèm hạn chót): đó là trạng thái tạm thời trong cùng một lần gọi, UI cập nhật tại chỗ một dòng ("lần thứ N" nhảy số).
// Hỏi lại do kiểm tra là sự kiện ngữ nghĩa xuyên lần gọi: phân tách gọi theo từng khối, mỗi khối hỏi lại độc lập, dùng chung Key thì khối sau đè khối trước,
// mất manh mối điều tra (thực tế bảng chỉ còn một dòng với unit_id đổi liên tục), nên mỗi cái một dòng để giữ lịch sử.
func (r *runner) profileFor(c Caller, stage Stage) callProfile {
	prof := c.Runtime.profile()
	prof.log = r.log
	prof.notify = func(msg string, retryAt time.Time) {
		ev := Event{Time: time.Now(), Stage: stage, Message: msg, Level: "warn", RetryAt: retryAt}
		if !retryAt.IsZero() {
			ev.Key = "retry:" + string(stage)
		}
		r.send(ev)
	}
	prof.progress = func(current, total int, msg string) {
		r.send(Event{Time: time.Now(), Stage: stage, Current: current, Total: total, Message: msg})
	}
	return prof
}

// applyGuidance lưu chỉ dẫn --guide tường minh lần này thành đầu vào ngữ nghĩa của workspace (RFC §18.3).
// Chỉ dẫn là một trong các đầu vào của InputDigest segmentation: nội dung đổi tự làm phân tách cũ và toàn bộ hạ nguồn mất khớp rồi làm lại,
// không viết quy tắc vô hiệu thủ công. Khi workspace chưa lập thì bỏ qua, vòng lặp sau ingest sẽ ghi.
func (r *runner) applyGuidance() error {
	g := strings.TrimSpace(r.opts.Guidance)
	if g == "" || !r.ws.Active() {
		return nil
	}
	existing, err := r.ws.LoadGuidance()
	if err != nil {
		return fmt.Errorf("đọc chỉ dẫn phân tách sẵn có: %w", err)
	}
	if existing == g {
		return nil
	}
	// Sau khi bắt đầu phát hành thì artifact chính thức không ghi đè được (§12.2): lúc đó phân tách lại chắc chắn đụng tường "từ chối ghi đè" ở publish,
	// và trước khi đụng tường còn phải trả lại cả chuỗi gọi mô hình phân tách/phân tích/tổng hợp: đưa thất bại lên sớm ở chỗ chi phí bằng không.
	// book là lần ghi đầu tiên của phát hành, nó tồn tại nghĩa là phát hành đã bắt đầu (kiểm tra tiền đề khi nhập đảm bảo sách ban đầu trống).
	book, err := r.deps.Store.Book.Load()
	if err != nil {
		return fmt.Errorf("đọc book chính thức: %w", err)
	}
	if book != nil {
		return fmt.Errorf("Foundation chính thức đã bắt đầu phát hành, phân tách lại bằng --guide sẽ xung đột với nội dung đã phát hành và bị từ chối ghi đè, không nhận thêm chỉ dẫn phân tách")
	}
	return r.ws.writeAtomic(fileGuidance, []byte(g))
}

// checkSourceIdentity chặn trường hợp "workspace đang dở mà lại truyền tệp nguồn khác": ingest chỉ chạy khi chưa có workspace,
// nếu không so, /import B.txt sẽ âm thầm chạy tiếp từ điểm dừng của A, phát hành xong A mà không đọc byte nào của B (RFC §12.1/§18.2).
// Truyền lại đường dẫn của cùng một tệp là thói quen thường gặp (/import cùng đường dẫn để khôi phục), nên so theo digest nội dung thay vì từ chối mọi đường dẫn.
func (r *runner) checkSourceIdentity() error {
	if r.opts.SourcePath == "" || !r.ws.Active() {
		return nil
	}
	m, err := r.ws.LoadManifest()
	if err != nil {
		return nil // bộ ba danh tính không đọc được thì để chẩn đoán hỏng của ingest lo, không báo lỗi lặp ở đây
	}
	raw, err := os.ReadFile(r.opts.SourcePath)
	if err != nil {
		return fmt.Errorf("đọc tệp nguồn %s: %w", r.opts.SourcePath, err)
	}
	if Digest(raw) != m.RawSHA256 {
		return fmt.Errorf("đang có lần nhập %q chưa xong, nội dung tệp nguồn lần này khác: hãy hoàn tất hoặc bỏ lần nhập cũ (xóa meta/import/) rồi mới nhập sách mới", m.SourceName)
	}
	return nil
}

func (r *runner) run(ctx context.Context) {
	if err := r.checkSourceIdentity(); err != nil {
		r.fail("Kiểm tra danh tính tệp nguồn", err)
		return
	}
	var previous *Facts
	for {
		if ctx.Err() != nil {
			r.fail("Người dùng hủy", ctx.Err())
			return
		}
		if err := r.applyGuidance(); err != nil {
			r.fail("Ghi chỉ dẫn phân tách", err)
			return
		}
		facts, err := r.facts()
		if err != nil {
			r.fail("Đọc trạng thái nhập", err)
			return
		}
		if previous != nil && facts == *previous {
			r.fail("Việc nhập bị đình trệ", fmt.Errorf("thực hiện hành động xong mà sự thật không đổi, hành động kế vẫn là %q", NextAction(facts)))
			return
		}
		snapshot := facts
		previous = &snapshot
		act := NextAction(facts)
		r.act = act
		err = nil
		switch act {
		case ActionIngest:
			err = r.ingest(ctx)
		case ActionSegment:
			err = r.segment(ctx)
		case ActionAwaitConfirmation:
			if !r.confirm() {
				return // chế độ tương tác: chờ người dùng xác nhận, dừng ở đây
			}
		case ActionAnalyze:
			err = r.analyze(ctx)
		case ActionSynthesize:
			err = r.synthesize(ctx)
		case ActionAwaitStoryResolution:
			if !r.resolveStoryStatus() {
				return // không có phán quyết tường minh: dừng ở đây, chờ --story=open|closed
			}
		case ActionPublish:
			err = r.publish(ctx)
		case ActionDone:
			r.emit(StageDone, 0, 0, "Nhập hoàn tất, chờ nghiệm thu rồi viết tiếp", nil)
			return
		default:
			err = fmt.Errorf("hành động không rõ %q", act)
		}
		if err != nil {
			r.fail("Nhập thất bại", err)
			return
		}
	}
}

func (r *runner) ingest(ctx context.Context) error {
	// Đến ingest mà thư mục đã tồn tại = bộ ba danh tính (manifest/source/intent) thiếu hoặc hỏng:
	// createWorkspace sẽ từ chối với "đã tồn tại (/import không tham số sẽ khôi phục)", chạy lại không tham số lại vì
	// WorkspaceReady=false mà quay về đây đòi đường dẫn nguồn: hai lời nhắc chỏi nhau, người dùng hết đường.
	if r.ws.Active() {
		return fmt.Errorf("meta/import/ đã tồn tại nhưng danh tính workspace không dùng được (manifest/source/intent thiếu hoặc hỏng), hãy xác nhận thủ công rồi xóa thư mục đó và nhập lại")
	}
	if err := checkImportPreconditions(r.deps.Store); err != nil {
		return err
	}
	if r.opts.SourcePath == "" {
		return fmt.Errorf("nhập mới cần đường dẫn tệp nguồn")
	}
	r.emit(StageIngesting, 0, 0, "Đang đọc, giải mã, chuẩn hóa và chụp lại tệp nguồn...", nil)
	_, m, err := Ingest(r.deps.Store.Dir(), r.opts.SourcePath, r.opts.intent())
	if err != nil {
		return err
	}
	r.emit(StageIngesting, 0, 0, fmt.Sprintf("Bản chụp nguồn đã sẵn sàng: %s (bảng mã %s, %d byte)", m.SourceName, m.Encoding, m.SizeBytes), nil)
	return nil
}

func (r *runner) segment(ctx context.Context) error {
	src, err := r.ws.LoadSource()
	if err != nil {
		return err
	}
	units := buildSourceUnits(src, r.deps.Budgets.MaxUnitBytes)
	guidance, err := r.ws.LoadGuidance()
	if err != nil {
		return fmt.Errorf("đọc chỉ dẫn phân tách: %w", err)
	}
	r.emit(StageSegmenting, 0, 0, fmt.Sprintf("Đang nhận diện ngữ nghĩa ranh giới chương (%d đơn vị tọa độ)...", len(units)), nil)
	digest := segmentInputDigest(Digest(src), guidance, segmentPromptVersion)
	// Danh tính cache khối ràng buộc thêm MaxUnitBytes: bảng unit được xác định duy nhất bởi (nguồn chuẩn hóa, MaxUnitBytes), đổi hạng
	// mô hình làm MaxUnitBytes đổi sẽ tạo lại phân mảnh ảo của dòng siêu dài: chuỗi ID (L1.1…) và đầu khối tái hiện được nhưng phạm vi byte
	// đã đổi, chỉ khớp theo ID đầu mút sẽ tái dùng ranh giới cũ bị lệch (anchor mất khớp thì thất bại tất định hoặc cắt sai âm thầm).
	chunkIdentity := fmt.Sprintf("%s\x00units:%d", digest, r.deps.Budgets.MaxUnitBytes)
	seg, err := Segment(ctx, r.deps.Segment.Model, r.deps.Prompts.Segment, src, units, guidance,
		r.deps.Budgets.SegmentChunkBytes, r.deps.Budgets.SegmentContextMargin, r.deps.Budgets.SegmentMaxTokens,
		r.profileFor(r.deps.Segment, StageSegmenting), r.ws, chunkIdentity)
	if err != nil {
		return err
	}
	if err := writeArtifact(r.ws, fileSegmentation, digest, *seg); err != nil {
		return err
	}
	// Phân tách cuối đã lưu, cache cấp khối hoàn thành sứ mệnh; dọn thất bại không ảnh hưởng tính đúng (digest vẫn khớp) nhưng phải để lại dấu vết.
	if cerr := r.ws.clearDir(dirSegmentChunks); cerr != nil {
		r.emit(StageSegmenting, 0, 0, fmt.Sprintf("Dọn cache cấp khối thất bại (không ảnh hưởng kết quả phân tách): %v", cerr), nil)
	}
	r.emit(StageSegmenting, len(seg.Chapters), len(seg.Chapters),
		fmt.Sprintf("Phân tách hoàn thành: %d chương, %d vùng phụ", len(seg.Chapters), len(seg.Matter)), nil)
	return nil
}

// confirm xử lý xác nhận phân tách. --yes tự chấp nhận và ghi artifact confirmation; nếu không thì hiển thị xem trước và dừng.
func (r *runner) confirm() bool {
	seg, err := readArtifact[Segmentation](r.ws, fileSegmentation)
	if err != nil {
		r.fail("Đọc kết quả phân tách", err)
		return false
	}
	in, err := r.ws.LoadIntent()
	if err != nil {
		r.fail("Đọc ý định nhập", err)
		return false
	}
	accept := r.opts.AcceptSegmentation
	auto := r.opts.AutoConfirm || (in != nil && in.AutoConfirm)
	// Phân tách đã xảy ra dung lỗi ngữ nghĩa (Notes khác rỗng: hấp thụ chương rỗng/bù điểm đầu/khử trùng trùng khớp) không được --yes cho qua mù:
	// cấu trúc đã bị sửa một cách tất định, phải kiểm tra thủ công, nếu không ghi chú dung lỗi chẳng ai thấy dưới --yes, tức là sửa âm thầm.
	// Sau khi xem trước trên TUI, nhấn y đi qua AcceptSegmentation (phán quyết tường minh đã xem trước), không chịu giới hạn này.
	blockedByNotes := auto && !accept && len(seg.Payload.Notes) > 0
	if blockedByNotes {
		auto = false
	}
	if !auto && !accept {
		msg := buildConfirmPreview(&seg.Payload)
		if blockedByNotes {
			msg += "  ! Có ghi chú dung lỗi phân tách, --yes không tự cho qua, hãy kiểm tra thủ công\n"
		}
		r.emit(StageAwaitingConfirmation, len(seg.Payload.Chapters), len(seg.Payload.Chapters), msg, nil)
		return false
	}
	raw, err := r.ws.readBytes(fileSegmentation)
	if err != nil {
		r.fail("Đọc artifact phân tách", err)
		return false
	}
	method, doneMsg := confirmMethodAuto, "Đã tự chấp nhận phân tách (--yes)"
	if accept {
		method, doneMsg = confirmMethodUser, "Đã xác nhận phân tách (kiểm tra thủ công)"
	}
	conf := Confirmation{Method: method, Chapters: len(seg.Payload.Chapters)}
	if err := writeArtifact(r.ws, fileConfirmation, Digest(raw), conf); err != nil {
		r.fail("Ghi artifact xác nhận", err)
		return false
	}
	r.emit(StageAwaitingConfirmation, len(seg.Payload.Chapters), len(seg.Payload.Chapters), doneMsg, nil)
	return true
}

// buildConfirmPreview lắp bản xem trước xác nhận phân tách: số chương, vùng phụ, toàn bộ tiêu đề chương và dấu uncertain (RFC §8.4).
// Liệt kê đầy đủ, viewport của bảng cuộn xem được; không đặt giới hạn cắt.
func buildConfirmPreview(seg *Segmentation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Đã phân tách %d chương", len(seg.Chapters))
	if len(seg.Matter) > 0 {
		fmt.Fprintf(&b, ", %d vùng phụ", len(seg.Matter))
	}
	if len(seg.Uncertain) > 0 {
		fmt.Fprintf(&b, " (%d chương còn nghi vấn)", len(seg.Uncertain))
	}
	b.WriteString(", hãy kiểm tra:\n")
	uncertain := make(map[int]bool, len(seg.Uncertain))
	for _, n := range seg.Uncertain {
		uncertain[n] = true
	}
	for _, c := range seg.Chapters {
		fmt.Fprintf(&b, "  Chương %d %s", c.Number, c.Title)
		if uncertain[c.Number] {
			b.WriteString("  [nghi vấn]")
		}
		b.WriteByte('\n')
	}
	for _, mt := range seg.Matter {
		fmt.Fprintf(&b, "  [%s] %s\n", mt.Kind, mt.Title)
	}
	// Ghi chú dung lỗi của giai đoạn phân tách (vd tiêu đề giữ chỗ không có chính văn bị gộp vào đoạn trước) phải hiện ở điểm dừng thủ công, nếu không việc hấp thụ thành sửa âm thầm.
	for _, n := range seg.Notes {
		fmt.Fprintf(&b, "  ! %s\n", n)
	}
	// Gợi ý thao tác (y xác nhận / --guide phân tách lại / Esc) do khối tạm dừng của TUI render thống nhất, ở đây chỉ để sự thật, tránh hai bản chữ lệch nhau.
	return b.String()
}

func (r *runner) analyze(ctx context.Context) error {
	src, err := r.ws.LoadSource()
	if err != nil {
		return err
	}
	segArt, err := readArtifact[Segmentation](r.ws, fileSegmentation)
	if err != nil {
		return err
	}
	seg := &segArt.Payload
	total := len(seg.Chapters)
	// Digest từng chương chỉ ràng buộc chính văn chương đó, không gồm ngữ cảnh lô và ledger trước. Nếu chương K cần phân tích lại do thiếu/lệch,
	// các artifact cũ phía sau có digest vẫn khớp sẽ bị tái dùng kèm ledger đã mất hiệu lực. Trước khi phân tích, dọn phần đuôi vượt tiền tố còn mới,
	// buộc "phân tích lại chương nào là vô hiệu toàn bộ phân tích sau nó", sau đó phân tích tiến không sinh đuôi cũ nữa (RFC §9.6 / #4a).
	if err := discardAnalysesAfter(r.ws, analyzedChapters(r.ws, seg, src, segArt.InputDigest, analyzePromptVersion), total); err != nil {
		return err
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := analyzedChapters(r.ws, seg, src, segArt.InputDigest, analyzePromptVersion)
		if start >= total {
			break
		}
		r.emit(StageAnalyzing, start, total, fmt.Sprintf("Đang phân tích lô liên tiếp từ chương %d...", start+1), nil)
		done, err := AnalyzeNext(ctx, r.deps.Analyze.Model, r.deps.Prompts.Analyze, r.ws, src, seg, segArt.InputDigest, analyzePromptVersion, r.deps.Budgets.Analyze, r.profileFor(r.deps.Analyze, StageAnalyzing))
		if err != nil {
			return err
		}
		if done == 0 {
			break
		}
	}
	r.emit(StageAnalyzing, total, total, "Trích sự thật từng chương hoàn thành", nil)
	return nil
}

func (r *runner) synthesize(ctx context.Context) error {
	segArt, err := readArtifact[Segmentation](r.ws, fileSegmentation)
	if err != nil {
		return err
	}
	total := len(segArt.Payload.Chapters)
	facts := loadPriorFacts(r.ws, total)
	if len(facts) != total {
		return fmt.Errorf("phân tích từng chương chưa đủ: %d/%d", len(facts), total)
	}
	r.emit(StageSynthesizing, 0, total, "Đang quy nạp phân tầng ngữ nghĩa toàn sách...", nil)
	syn, err := Synthesize(ctx, r.deps.Synthesize.Model, r.deps.Prompts.Synthesize, r.deps.Prompts.Range, r.ws, facts,
		r.deps.Budgets.SynthesizeRangeBytes, r.deps.Budgets.SynthesizeMaxTokens, r.profileFor(r.deps.Synthesize, StageSynthesizing))
	if err != nil {
		return err
	}
	if err := writeArtifact(r.ws, fileSynthesis, synthesisInputDigest(facts), *syn); err != nil {
		return err
	}
	r.emit(StageSynthesizing, total, total, fmt.Sprintf("Tổng hợp hoàn thành: %d tập, trạng thái truyện %s", len(syn.Structure), syn.StoryStatus), nil)
	return nil
}

func (r *runner) publish(ctx context.Context) error {
	synArt, err := readArtifact[BookSynthesis](r.ws, fileSynthesis)
	if err != nil {
		return err
	}
	segArt, err := readArtifact[Segmentation](r.ws, fileSegmentation)
	if err != nil {
		return err
	}
	seg := &segArt.Payload
	src, err := r.ws.LoadSource()
	if err != nil {
		return err
	}
	total := len(seg.Chapters)
	facts := loadPriorFacts(r.ws, total)
	if len(facts) != total {
		return fmt.Errorf("phân tích chưa đủ trước khi phát hành: %d/%d", len(facts), total)
	}
	closed, err := r.resolveStory(&synArt.Payload)
	if err != nil {
		return err
	}
	manifest, err := r.ws.LoadManifest()
	if err != nil {
		return err
	}
	f, err := AssembleFoundation(&synArt.Payload, facts, closed, manifest.SourceName)
	if err != nil {
		return err
	}
	r.emit(StageValidating, 0, total, "Lắp ráp Foundation đã qua kiểm tra", nil)

	r.emit(StagePublishing, 0, total, "Đang phát hành Foundation chính thức...", nil)
	if err := publishFoundation(r.deps.Store, f); err != nil {
		return err
	}
	// Hold hoàn tất nhập phải được lưu bền trước mọi commit chương: nếu crash giữa "commit chương cuối" và "đặt Hold",
	// khởi động lại sẽ thấy isPublished=true → coi là nhập xong nhưng thiếu Hold, Engine sẽ viết tiếp sách nhập như một lần dừng thường.
	// Đặt sau publishFoundation (đã khởi tạo RunMeta) và trước commit chương thì đóng kín khe đó; chạy lại phát hành sẽ đặt lại
	// lũy đẳng (--continue không đặt Hold, giao cho tiếp sức tự động, RFC §12.4).
	if err := r.setCompletionHold(); err != nil {
		return fmt.Errorf("tạo Hold hoàn tất nhập: %w", err)
	}
	for i, c := range seg.Chapters {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.emit(StagePublishing, c.Number, total, fmt.Sprintf("Phát hành chương %d/%d: %s", c.Number, total, c.Title), nil)
		if err := publishChapter(ctx, r.deps.Store, r.deps.CommitChapter, c.Number, seg.Content(src, i), facts[i]); err != nil {
			return err
		}
	}
	return nil
}

// storyChoice trả về phán quyết hiệu lực cho trạng thái uncertain: ưu tiên phán quyết đã lưu gắn với synthesis hiện tại, rồi opts lần này, rồi intent ban đầu.
// Phán quyết đã lưu phải kiểm tra InputDigest khớp synthesis hiện tại: tổng hợp lại thì phán quyết cũ mất hiệu lực, không được âm thầm áp open/closed cũ
// lên kết quả mới, nếu không người dùng không được hỏi lại (RFC §10.4). --story tường minh (intent) là chỉ thị thường trực xuyên các lần tổng hợp, được giữ.
func (r *runner) storyChoice() (string, error) {
	if raw, err := r.ws.readBytes(fileSynthesis); err == nil {
		if art, aerr := readArtifact[StoryResolution](r.ws, fileStoryResolve); aerr == nil && art.InputDigest == Digest(raw) {
			return art.Payload.Choice, nil
		} else if aerr != nil && !os.IsNotExist(aerr) {
			return "", fmt.Errorf("đọc phán quyết trạng thái truyện: %w", aerr)
		}
	} else {
		return "", fmt.Errorf("đọc artifact tổng hợp: %w", err)
	}
	if r.opts.StoryResolution != "" {
		return r.opts.StoryResolution, nil
	}
	in, err := r.ws.LoadIntent()
	if err != nil {
		return "", fmt.Errorf("đọc ý định nhập: %w", err)
	}
	return in.StoryResolution, nil
}

// resolveStoryStatus lưu story-resolution.json (gắn với synthesis hiện tại) khi uncertain và đã có phán quyết tường minh,
// để NextAction hạ nguồn tự cho qua; không có phán quyết thì hiển thị đang chờ và dừng.
func (r *runner) resolveStoryStatus() bool {
	choice, err := r.storyChoice()
	if err != nil {
		r.fail("Đọc phán quyết trạng thái truyện", err)
		return false
	}
	if choice != storyOpen && choice != storyClosed {
		r.emit(StageAwaitingStoryStatus, 0, 0, "Tổng hợp xác định trạng thái truyện là uncertain, hãy chỉ rõ bằng --story=open|closed rồi thử lại", nil)
		return false
	}
	raw, err := r.ws.readBytes(fileSynthesis)
	if err != nil {
		r.fail("Đọc kết quả tổng hợp", err)
		return false
	}
	if err := writeArtifact(r.ws, fileStoryResolve, Digest(raw), StoryResolution{Choice: choice}); err != nil {
		r.fail("Lưu phán quyết trạng thái truyện", err)
		return false
	}
	return true
}

// resolveStory dựa vào kết quả tổng hợp và phán quyết tường minh của người dùng để cho trạng thái khép truyện (RFC §10.4).
func (r *runner) resolveStory(syn *BookSynthesis) (bool, error) {
	switch syn.StoryStatus {
	case storyClosed:
		return true, nil
	case storyOpen:
		return false, nil
	case storyUncertain:
		choice, err := r.storyChoice()
		if err != nil {
			return false, err
		}
		switch choice {
		case storyClosed:
			return true, nil
		case storyOpen:
			return false, nil
		default:
			return false, fmt.Errorf("trạng thái truyện uncertain, cần --story=open|closed")
		}
	default:
		return false, fmt.Errorf("story_status không rõ: %q", syn.StoryStatus)
	}
}

// setCompletionHold đặt Hold hoàn tất nhập một lần; chỉ --continue mới bỏ qua (RFC §12.4).
// Lỗi bắt buộc phải truyền lên: Hold là bảo đảm duy nhất "nhập xong không viết tiếp nhầm", thất bại âm thầm là mất bảo vệ.
func (r *runner) setCompletionHold() error {
	in, err := r.ws.LoadIntent()
	if err != nil {
		return fmt.Errorf("đọc ý định nhập: %w", err)
	}
	if r.opts.ContinueAfter || (in != nil && in.ContinueAfterImport) {
		return nil
	}
	return r.deps.Store.RunMeta.SetAdvanceHold(domain.AdvanceHold{
		After:  domain.AdvanceHoldAtBoundary,
		Reason: "Nhập tiểu thuyết bên ngoài hoàn tất, chờ nghiệm thu rồi viết tiếp",
	})
}
