package imp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/store"
	"github.com/voocel/ainovel-cli/internal/tools"
)

// testDeps dựng Deps tối thiểu với ba hàm ngữ nghĩa dùng chung một hạng mock.
func testDeps(st *store.Store, m callModel) Deps {
	c := Caller{Model: m}
	return Deps{
		Store:         st,
		CommitChapter: tools.NewCommitChapterTool(st, tools.NewStyleStatsIndex(st)),
		Segment:       c,
		Analyze:       c,
		Synthesize:    c,
		Prompts:       Prompts{Segment: "seg", Analyze: "ana", Synthesize: "syn", Range: "range"},
	}
}

// TestRunEndToEnd dùng mô hình mock chạy toàn bộ đường ống ingest→segment→analyze→synthesize→publish,
// lưu qua commit_chapter thật, kiểm chứng Foundation chính thức và toàn bộ chương đã sẵn sàng.
func TestRunEndToEnd(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("store init: %v", err)
	}
	src := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung một\nChương 2\nNội dung hai\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	seg := boundariesJSON(
		boundaryFixture("L1", "", kindChapter, "Chương 1"),
		boundaryFixture("L3", "", kindChapter, "Chương 2"),
	)
	ana := `{"chapters":[` + factsJSON(1, "Chương 1") + `,` + factsJSON(2, "Chương 2") + `]}`
	syn := synthesisFixtureJSON(2, storyClosed)
	m := &mockModel{responses: []string{seg, ana, syn}}

	ch, err := Run(context.Background(), testDeps(st, m), Options{SourcePath: src, AutoConfirm: true, ContinueAfter: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var runErr error
	var doneSeen bool
	for ev := range ch {
		if ev.Stage == StageError {
			runErr = ev.Err
		}
		if ev.Stage == StageDone {
			doneSeen = true
		}
	}
	if runErr != nil {
		t.Fatalf("đường ống thất bại: %v", runErr)
	}
	if !doneSeen {
		t.Fatal("không nhận được StageDone")
	}
	// Trạng thái chính thức sẵn sàng: thông tin tác phẩm, premise và đề cương phẳng phủ đủ chương đã lưu (world_rules rỗng hợp lệ, không yêu cầu).
	if book, _ := st.Book.Load(); book == nil || book.Synopsis == "" {
		t.Fatalf("thông tin tác phẩm chưa được lưu: %+v", book)
	}
	if p, _ := st.Outline.LoadPremise(); p == "" {
		t.Fatal("premise chưa được lưu")
	}
	if o, _ := st.Outline.LoadOutline(); len(o) != 2 {
		t.Fatalf("đề cương phẳng phải phủ 2 chương, được %d", len(o))
	}
	prog, _ := st.Progress.Load()
	if prog == nil || len(prog.CompletedChapters) != 2 {
		t.Fatalf("phải hoàn thành 2 chương: %+v", prog)
	}
	if active, done, err := ResumeStatus(st); err != nil || !active || !done {
		t.Fatalf("ResumeStatus phải là active&done, được active=%v done=%v", active, done)
	}
	// --continue: không đặt Hold hoàn tất nhập (giao cho host tiếp sức tự động).
	if meta, _ := st.RunMeta.Load(); meta != nil && meta.AdvanceHold != nil {
		t.Fatalf("--continue không được để lại Hold hoàn tất nhập: %+v", meta.AdvanceHold)
	}
}

// TestRunSetsCompletionHold kiểm chứng nhập không có --continue xong thì đặt Hold boundary (RFC §12.4).
// Hold là bảo đảm duy nhất "nhập xong không viết tiếp nhầm", bắt buộc lưu bền trong đường phát hành.
func TestRunSetsCompletionHold(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("store init: %v", err)
	}
	src := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung một\nChương 2\nNội dung hai\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seg := boundariesJSON(
		boundaryFixture("L1", "", kindChapter, "Chương 1"),
		boundaryFixture("L3", "", kindChapter, "Chương 2"),
	)
	ana := `{"chapters":[` + factsJSON(1, "Chương 1") + `,` + factsJSON(2, "Chương 2") + `]}`
	syn := synthesisFixtureJSON(2, storyClosed)
	m := &mockModel{responses: []string{seg, ana, syn}}

	ch, err := Run(context.Background(), testDeps(st, m), Options{SourcePath: src, AutoConfirm: true}) // không có --continue
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for ev := range ch {
		if ev.Stage == StageError {
			t.Fatalf("đường ống thất bại: %v", ev.Err)
		}
	}
	meta, err := st.RunMeta.Load()
	if err != nil {
		t.Fatalf("load run meta: %v", err)
	}
	if meta == nil || meta.AdvanceHold == nil {
		t.Fatalf("nhập xong phải đặt Hold boundary, được %+v", meta)
	}
}

// TestRunRejectsDifferentSource canh việc chặn đổi nguồn (RFC §12.1/§18.2): workspace đang dở mà truyền tệp nguồn
// nội dung khác phải báo lỗi rõ: ingest chỉ chạy khi chưa có workspace, không so sẽ âm thầm chạy tiếp từ điểm dừng của sách cũ,
// phát hành xong sách cũ mà không đọc byte nào của tệp mới. Truyền lại đường dẫn cùng một tệp là thói quen khôi phục thường gặp, so theo digest nội dung để cho qua.
func TestRunRejectsDifferentSource(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(a, []byte("Chương 1\nNội dung một\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Ingest(dir, a, Options{}.intent()); err != nil {
		t.Fatalf("dựng workspace: %v", err)
	}
	b := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(b, []byte("Một cuốn sách hoàn toàn khác\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch, err := Run(context.Background(), testDeps(st, &mockModel{responses: []string{"{}"}}), Options{SourcePath: b})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var runErr error
	for ev := range ch {
		if ev.Stage == StageError {
			runErr = ev.Err
		}
	}
	if runErr == nil || !strings.Contains(runErr.Error(), "tệp nguồn lần này khác") {
		t.Fatalf("tệp nguồn khác phải bị từ chối rõ ràng, được %v", runErr)
	}
}

// TestConfirmNotesGate canh ngưỡng dung lỗi của --yes: phân tách đã xảy ra dung lỗi ngữ nghĩa (Notes khác rỗng) thì cấu trúc
// đã bị sửa tất định, không được --yes chưa xem trước cho qua mù; nhấn y sau khi xem trước trên TUI (AcceptSegmentation) thì cho qua,
// phương thức xác nhận ghi user_confirmed để truy nguồn.
func TestConfirmNotesGate(t *testing.T) {
	newRunner := func(opts Options, notes []string) *runner {
		ws := &Workspace{dir: t.TempDir()}
		if err := ws.writeJSON(fileIntent, Intent{}); err != nil {
			t.Fatal(err)
		}
		seg := Segmentation{Chapters: []ChapterSpan{{Number: 1, Title: "Chương 1", End: 10}}, Notes: notes}
		if err := writeArtifact(ws, fileSegmentation, "d", seg); err != nil {
			t.Fatal(err)
		}
		return &runner{opts: opts, events: make(chan Event, 8), ws: ws}
	}
	r := newRunner(Options{AutoConfirm: true}, []string{"Chỗ giữ chỗ không chính văn đã gộp vào đoạn trước"})
	if r.confirm() {
		t.Fatal("--yes không được cho qua phân tách có ghi chú dung lỗi")
	}
	if ev := <-r.events; !strings.Contains(ev.Message, "không tự cho qua") {
		t.Fatalf("bản xem trước phải nêu lý do không cho qua: %q", ev.Message)
	}
	if !newRunner(Options{AutoConfirm: true}, nil).confirm() {
		t.Fatal("--yes phải cho qua phân tách không có ghi chú dung lỗi")
	}
	r = newRunner(Options{AcceptSegmentation: true}, []string{"Chỗ giữ chỗ không chính văn đã gộp vào đoạn trước"})
	if !r.confirm() {
		t.Fatal("y thủ công sau khi xem trước phải cho qua phân tách có ghi chú dung lỗi")
	}
	conf, err := readArtifact[Confirmation](r.ws, fileConfirmation)
	if err != nil {
		t.Fatal(err)
	}
	if conf.Payload.Method != confirmMethodUser {
		t.Fatalf("xác nhận thủ công phải ghi user_confirmed, được %q", conf.Payload.Method)
	}
}

// TestStoryChoiceIgnoresStaleResolution canh #5: tổng hợp lại thì phán quyết truyện cũ mất hiệu lực,
// storyChoice không được âm thầm áp open/closed cũ lên synthesis mới (nếu không người dùng không được hỏi lại).
func TestStoryChoiceIgnoresStaleResolution(t *testing.T) {
	ws := OpenWorkspace(t.TempDir())
	if err := ws.writeJSON(fileIntent, Intent{}); err != nil {
		t.Fatal(err)
	}
	if err := writeArtifact(ws, fileSynthesis, "d", BookSynthesis{Premise: "p1", StoryStatus: storyUncertain}); err != nil {
		t.Fatal(err)
	}
	raw, _ := ws.readBytes(fileSynthesis)
	if err := writeArtifact(ws, fileStoryResolve, Digest(raw), StoryResolution{Choice: storyClosed}); err != nil {
		t.Fatal(err)
	}
	r := &runner{ws: ws}
	if got, err := r.storyChoice(); err != nil || got != storyClosed {
		t.Fatalf("phán quyết gắn với synthesis hiện tại phải trả closed, được %q", got)
	}
	// Tổng hợp lại: ghi lại synthesis → InputDigest của phán quyết cũ mất khớp, phải bị bỏ qua, quay về "cần hỏi lại" (trả rỗng).
	if err := writeArtifact(ws, fileSynthesis, "d", BookSynthesis{Premise: "p2", StoryStatus: storyUncertain}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.storyChoice(); err != nil || got != "" {
		t.Fatalf("tổng hợp lại xong phán quyết cũ phải mất hiệu lực và trả rỗng, được %q", got)
	}
}

// TestBudgetsFromDepsPerTier canh núm chỉnh hạng (RFC §13.1): ngân sách mỗi hàm ngữ nghĩa dẫn xuất theo hạng riêng,
// cửa sổ nhỏ của hạng rẻ chỉ ràng buộc hàm của nó, không kéo lùi giai đoạn khác.
func TestBudgetsFromDepsPerTier(t *testing.T) {
	small := ModelRuntime{ContextTokens: 32000}
	big := ModelRuntime{ContextTokens: 400000}
	b := budgetsFromDeps(Deps{
		Segment:    Caller{Runtime: small},
		Analyze:    Caller{Runtime: big},
		Synthesize: Caller{Runtime: big},
	})
	if b.SegmentChunkBytes >= b.Analyze.ContextBytes {
		t.Fatalf("cửa sổ hạng nhỏ của segment chỉ được ràng buộc chính nó: seg=%d analyze=%d", b.SegmentChunkBytes, b.Analyze.ContextBytes)
	}
	if b.Analyze.MaxOutputTokens != maxOutputTokens || b.SegmentMaxTokens != 8000 {
		t.Fatalf("ngân sách đầu ra phải lấy theo giới hạn hạng riêng: analyze=%d segment=%d", b.Analyze.MaxOutputTokens, b.SegmentMaxTokens)
	}
}

// TestRunSavesFailureOnContractViolation canh §14.2: vi phạm hợp đồng Schema native
// phải phơi ra ngay, và ghi phản hồi thô cùng metadata vào failures/.
func TestRunSavesFailureOnContractViolation(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &nativeImportModel{mockModel: &mockModel{responses: []string{"đây không phải JSON"}}}
	ch, err := Run(context.Background(), testDeps(st, m), Options{SourcePath: src, AutoConfirm: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var failed bool
	for ev := range ch {
		if ev.Stage == StageError {
			failed = true
		}
	}
	if !failed {
		t.Fatal("đầu ra không hợp lệ phải kết thúc bằng StageError")
	}
	ws := OpenWorkspace(dir)
	if !ws.has("failures/last-response.txt") {
		t.Fatal("phải lưu phản hồi thô của lần gọi mô hình cuối")
	}
	var meta FailureMeta
	if err := ws.readJSON("failures/last.json", &meta); err != nil {
		t.Fatalf("đọc metadata thất bại: %v", err)
	}
	if meta.Stage != string(ActionSegment) {
		t.Fatalf("metadata thất bại phải ghi giai đoạn segment, được %q", meta.Stage)
	}
}

// TestRunGuidanceResegments canh §18.3: khôi phục kèm --guide làm phân tách cũ tự mất khớp,
// nhận diện lại theo chỉ dẫn mới và dừng lại ở bước xác nhận; InputDigest của phân tách mới gắn với văn bản chỉ dẫn.
func TestRunGuidanceResegments(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung một\nChương 2\nNội dung hai\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	drain := func(ch <-chan Event) (awaiting bool) {
		for ev := range ch {
			if ev.Stage == StageError {
				t.Fatalf("đường ống thất bại: %v", ev.Err)
			}
			if ev.Stage == StageAwaitingConfirmation {
				awaiting = true
			}
		}
		return awaiting
	}
	// Lần nhập tương tác đầu: mô hình cắt cả sách thành 1 chương, dừng ở xác nhận.
	one := boundariesJSON(boundaryFixture("L1", "", kindChapter, "Chương 1"))
	ch, err := Run(context.Background(), testDeps(st, &mockModel{responses: []string{one}}), Options{SourcePath: src})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !drain(ch) {
		t.Fatal("lần nhập đầu phải dừng ở xác nhận phân tách")
	}
	// Khôi phục kèm chỉ dẫn: phân tách cũ mất khớp → nhận diện lại thành 2 chương, dừng lại ở xác nhận.
	two := boundariesJSON(
		boundaryFixture("L1", "", kindChapter, "Chương 1"),
		boundaryFixture("L3", "", kindChapter, "Chương 2"),
	)
	guidance := "Chương 2 cũng là một chương độc lập"
	ch2, err := Run(context.Background(), testDeps(st, &mockModel{responses: []string{two}}), Options{Guidance: guidance})
	if err != nil {
		t.Fatalf("Run khôi phục: %v", err)
	}
	if !drain(ch2) {
		t.Fatal("nhận diện lại xong phải dừng ở xác nhận phân tách")
	}
	ws := OpenWorkspace(dir)
	art, err := readArtifact[Segmentation](ws, fileSegmentation)
	if err != nil {
		t.Fatalf("đọc artifact phân tách: %v", err)
	}
	if len(art.Payload.Chapters) != 2 {
		t.Fatalf("phải cắt thành 2 chương theo chỉ dẫn, được %d", len(art.Payload.Chapters))
	}
	norm, _ := ws.LoadSource()
	if art.InputDigest != segmentInputDigest(Digest(norm), guidance, segmentPromptVersion) {
		t.Fatal("InputDigest của phân tách mới phải gắn với văn bản chỉ dẫn")
	}
}

// TestBudgetsFromRuntime kiểm chứng ngân sách kép lớn theo dung lượng thật của mô hình, không biết năng lực thì lùi về mặc định thận trọng (RFC §9.2/§21).
func TestBudgetsFromRuntime(t *testing.T) {
	if got := budgetsFromRuntime(ModelRuntime{}); got != DefaultRunBudgets() {
		t.Fatal("không biết năng lực phải lùi về mặc định thận trọng")
	}
	small := budgetsFromRuntime(ModelRuntime{ContextTokens: 32000})
	big := budgetsFromRuntime(ModelRuntime{ContextTokens: 1000000})
	if big.Analyze.ContextBytes <= small.Analyze.ContextBytes {
		t.Fatalf("context lớn hơn phải nới ngân sách đầu vào analyze: small=%d big=%d", small.Analyze.ContextBytes, big.Analyze.ContextBytes)
	}
	// Ngân sách đầu ra nới theo 1/4 ngữ cảnh nhưng không vượt giới hạn giống agent viết, tránh vượt giới hạn interface nhà cung cấp.
	if small.Analyze.MaxOutputTokens != 8000 || big.Analyze.MaxOutputTokens != maxOutputTokens {
		t.Fatalf("ngân sách đầu ra: small=%d big=%d", small.Analyze.MaxOutputTokens, big.Analyze.MaxOutputTokens)
	}
}

// TestProfileForKeyPolicy canh phạm vi gộp sự kiện: lùi thử lại request (kèm hạn chót) cùng Key nhảy tại chỗ;
// hỏi lại do kiểm tra là sự kiện ngữ nghĩa xuyên lần gọi, không mang Key, mỗi cái một dòng: phân tách gọi theo khối, dùng chung Key thì khối sau đè khối trước,
// bảng chỉ còn một dòng với unit_id đổi liên tục, mất hết manh mối; step là sự kiện tiến độ thường (không có mức cảnh báo).
func TestProfileForKeyPolicy(t *testing.T) {
	r := &runner{events: make(chan Event, 3)}
	prof := r.profileFor(Caller{}, StageSegmenting)
	prof.notify("lùi thử lại", time.Now().Add(time.Second))
	prof.notify("hỏi lại", time.Time{})
	prof.step(2, 12, "Phân tách khối %d/%d...", 2, 12)
	backoff, reask, step := <-r.events, <-r.events, <-r.events
	if backoff.Key == "" || backoff.Level != "warn" || backoff.RetryAt.IsZero() {
		t.Fatalf("lùi thử lại request phải là sự kiện warn kèm Key và hạn chót: %+v", backoff)
	}
	if reask.Key != "" || reask.Level != "warn" {
		t.Fatalf("hỏi lại do kiểm tra phải là sự kiện warn không mang Key (một dòng riêng): %+v", reask)
	}
	if step.Level != "" || step.Current != 2 || step.Total != 12 {
		t.Fatalf("step phải là sự kiện tiến độ thường: %+v", step)
	}
}

// TestCallProfileOptions kiểm chứng callProfile chỉ lo ngân sách đầu ra và thinking; response_format
// do callStructured chọn theo sự thật mô hình và Contract, không được lắp lặp trong Profile.
func TestCallProfileOptions(t *testing.T) {
	if got := (callProfile{}).callOptions(100); len(got) != 1 {
		t.Fatalf("giá trị zero chỉ được mang maxTokens, được %d option", len(got))
	}
	if got := (callProfile{thinking: "high"}).callOptions(100); len(got) != 2 {
		t.Fatalf("thinking phải mang 2 option, được %d", len(got))
	}
}
