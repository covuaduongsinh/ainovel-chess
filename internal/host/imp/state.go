package imp

import (
	"fmt"
	"os"

	"github.com/voocel/ainovel-cli/internal/store"
)

// Action là hành động xác định kế tiếp mà NextAction suy ra từ các sự thật của workspace.
// Trạng thái bền không ghi enum giai đoạn dễ trôi lệch; hành động kế chỉ suy ra từ artifact (RFC §6.2).
type Action string

const (
	ActionIngest               Action = "ingest"
	ActionSegment              Action = "segment"
	ActionAwaitConfirmation    Action = "await_confirmation"
	ActionAnalyze              Action = "analyze"
	ActionSynthesize           Action = "synthesize"
	ActionAwaitStoryResolution Action = "await_story_resolution"
	ActionPublish              Action = "publish"
	ActionDone                 Action = "done"
)

// Facts là bản chụp sự thật tối thiểu đọc từ workspace, đủ để quyết định hành động kế tiếp.
// Tách quyết định thuần (NextAction) khỏi IO (LoadState): NextAction cho cùng Facts luôn ra cùng kết quả (RFC §20.1).
type Facts struct {
	WorkspaceReady   bool // đủ bộ ba manifest + intent + source
	Segmented        bool
	Confirmed        bool
	ExpectedChapters int // tổng số chương đã xác nhận khi phân tách (điền từ giai đoạn hai)
	AnalyzedChapters int // số phân tích liên tục từ chương 1 có InputDigest khớp (điền từ giai đoạn ba)
	Synthesized      bool
	StoryUncertain   bool
	StoryResolved    bool
	Published        bool // artifact chính thức khớp hoàn toàn với synthesis (điền từ giai đoạn năm)
}

// NextAction đi theo đường ống tuyến tính cố định, trả về hành động đầu tiên còn thiếu hoặc chưa đạt. Hàm thuần, không IO.
func NextAction(f Facts) Action {
	switch {
	case f.Published:
		// Phát hành là trạng thái cuối: kho chính thức đã đối soát khớp toàn bộ, workspace chỉ còn là lưu trữ kiểm toán. Artifact thượng nguồn
		// bị cũ do nâng phiên bản prompt / chỉ dẫn không còn yêu cầu làm lại: nếu không, nâng phiên bản sẽ kéo sách đã phát hành
		// ngược về giữa đường, và cổng chặn xuyên khởi động lại của Engine sẽ khóa nó vĩnh viễn.
		return ActionDone
	case !f.WorkspaceReady:
		return ActionIngest
	case !f.Segmented:
		return ActionSegment
	case !f.Confirmed:
		return ActionAwaitConfirmation
	case f.AnalyzedChapters < f.ExpectedChapters:
		return ActionAnalyze
	case !f.Synthesized:
		return ActionSynthesize
	case f.StoryUncertain && !f.StoryResolved:
		return ActionAwaitStoryResolution
	default:
		return ActionPublish
	}
}

// artifactFresh kiểm tra artifact tồn tại và InputDigest bằng want cần dựng lại hiện tại;
// thiếu, parse lỗi, lệch schema hoặc digest đều coi là không còn mới (cần làm lại).
func artifactFresh[T any](w *Workspace, rel, want string) (bool, error) {
	a, err := readArtifact[T](w, rel)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return a.InputDigest == want, nil
}

// LoadState đọc bản chụp sự thật hiện tại từ workspace (chỉ workspace, không gồm Store chính thức).
// Ngắt mạch tuyến tính: mỗi bước kiểm tra InputDigest của artifact khớp với digest dựng lại được từ thượng nguồn hiện tại, lệch ở bước nào coi như bước đó chưa xong,
// sự thật phía sau giữ false, để NextAction làm lại từ đây: nhờ vậy "đổi phân tách/phiên bản prompt/nguồn" tự vô hiệu hạ nguồn (RFC §6.2/§6.3 / bất biến 1).
// Published do phía gọi bổ sung bằng đối soát phát hành chính thức (thống nhất qua CollectFacts).
func LoadState(w *Workspace) (Facts, error) {
	var f Facts
	if !w.Active() {
		return f, nil
	}
	if !(w.has(fileManifest) && w.has(fileIntent) && w.has(fileSource)) {
		return f, nil
	}
	src, err := w.LoadSource()
	if err != nil {
		return f, fmt.Errorf("đọc bản chụp nguồn nhập: %w", err)
	}
	f.WorkspaceReady = true
	guidance, err := w.LoadGuidance()
	if err != nil {
		return f, fmt.Errorf("đọc chỉ dẫn phân tách: %w", err)
	}

	// segmentation: ràng buộc nguồn đã chuẩn hóa + chỉ dẫn người dùng + phiên bản prompt phân tách. Chỉ dẫn đổi (--guide nhận diện lại) tự vô hiệu phân tách cũ.
	segArt, err := readArtifact[Segmentation](w, fileSegmentation)
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("đọc artifact phân tách: %w", err)
	}
	if segArt.InputDigest != segmentInputDigest(Digest(src), guidance, segmentPromptVersion) {
		return f, nil
	}
	f.Segmented = true
	seg := &segArt.Payload
	f.ExpectedChapters = len(seg.Chapters)

	// confirmation: ràng buộc byte thô của artifact segmentation.
	segRaw, err := w.readBytes(fileSegmentation)
	if err != nil {
		return f, fmt.Errorf("đọc nguyên văn artifact phân tách: %w", err)
	}
	confirmed, err := artifactFresh[Confirmation](w, fileConfirmation, Digest(segRaw))
	if err != nil {
		return f, fmt.Errorf("đọc xác nhận phân tách: %w", err)
	}
	if !confirmed {
		return f, nil
	}
	f.Confirmed = true

	// Phân tích từng chương: số chương liên tục có InputDigest khớp danh tính phân tách/phiên bản/chính văn.
	f.AnalyzedChapters, err = analyzedChaptersStrict(w, seg, src, segArt.InputDigest, analyzePromptVersion)
	if err != nil {
		return f, err
	}
	if f.AnalyzedChapters < f.ExpectedChapters {
		return f, nil
	}

	// synthesis: ràng buộc các sự thật từng chương theo thứ tự.
	facts, err := loadPriorFactsStrict(w, f.ExpectedChapters)
	if err != nil {
		return f, err
	}
	synArt, err := readArtifact[BookSynthesis](w, fileSynthesis)
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("đọc artifact tổng hợp toàn sách: %w", err)
	}
	if synArt.InputDigest != synthesisInputDigest(facts) {
		return f, nil
	}
	f.Synthesized = true
	f.StoryUncertain = synArt.Payload.StoryStatus == storyUncertain

	// story resolution: khi uncertain thì ràng buộc byte thô của artifact synthesis, hoặc do intent chọn sẵn.
	synRaw, err := w.readBytes(fileSynthesis)
	if err != nil {
		return f, fmt.Errorf("đọc nguyên văn artifact tổng hợp toàn sách: %w", err)
	}
	resolved, err := artifactFresh[StoryResolution](w, fileStoryResolve, Digest(synRaw))
	if err != nil {
		return f, fmt.Errorf("đọc phán quyết trạng thái truyện: %w", err)
	}
	if resolved {
		f.StoryResolved = true
	} else if in, iErr := w.LoadIntent(); iErr != nil {
		return f, fmt.Errorf("đọc ý định nhập: %w", iErr)
	} else if in.StoryResolution != "" {
		f.StoryResolved = true
	}
	return f, nil
}

// CollectFacts kết hợp sự thật của workspace với đối soát phát hành chính thức, là điểm vào sự thật thống nhất của ResumeStatus/ResumeSummary/runner.
// Số chương kỳ vọng khi đối soát ưu tiên lấy từ phân tách còn mới; khi phân tách mất khớp do nâng phiên bản prompt / chỉ dẫn
// thì lùi về số chương đã xác nhận trong artifact lúc đó: các chương chính thức của sách đã phát hành được ghi đúng theo phân tách ấy,
// tính lại digest bằng phiên bản hiện tại thì ngược lại chẳng đối soát được gì.
func CollectFacts(st *store.Store, w *Workspace) (Facts, error) {
	f, err := LoadState(w)
	if err != nil {
		return f, err
	}
	expected := f.ExpectedChapters
	if expected == 0 {
		if segArt, err := readArtifact[Segmentation](w, fileSegmentation); err == nil {
			expected = len(segArt.Payload.Chapters)
		}
	}
	f.Published, err = isPublished(st, expected)
	return f, err
}

// ResumeStatus cho biết có workspace nhập đang hoạt động hay không, và nó đã hoàn tất hẳn chưa (gồm cả đối soát phát hành chính thức).
// Dùng cho cổng chặn Engine xuyên khởi động lại (RFC §12.5): khi active && !done thì cấm luồng sáng tác thường tiêu thụ trạng thái phát hành dở.
func ResumeStatus(st *store.Store) (active, done bool, err error) {
	w := OpenWorkspace(st.Dir())
	if !w.Active() {
		return false, false, nil
	}
	f, err := CollectFacts(st, w)
	if err != nil {
		return true, false, err
	}
	return true, NextAction(f) == ActionDone, nil
}

// ResumeSummary sinh một dòng nhắc về lần nhập chưa xong (RFC §18.2); không có thì trả chuỗi rỗng.
// Để host chủ động thông báo ở màn hình khởi động/chào mừng, tránh người dùng chỉ phát hiện sách kẹt giữa chừng khi việc sáng tác bị cổng chặn từ chối.
func ResumeSummary(st *store.Store) string {
	w := OpenWorkspace(st.Dir())
	if !w.Active() {
		return ""
	}
	f, err := CollectFacts(st, w)
	if err != nil {
		return "Phát hiện lỗi đọc trạng thái nhập: " + err.Error() + "; hãy chạy /import để xem và sửa"
	}
	var state string
	switch NextAction(f) {
	case ActionDone:
		return ""
	case ActionIngest, ActionSegment:
		state = "chưa phân tách xong"
	case ActionAwaitConfirmation:
		state = fmt.Sprintf("đã phân tách %d chương, chờ kiểm tra xác nhận", f.ExpectedChapters)
	case ActionAnalyze:
		state = fmt.Sprintf("đã phân tích %d/%d chương", f.AnalyzedChapters, f.ExpectedChapters)
	case ActionSynthesize:
		state = "đã phân tích xong từng chương, chờ tổng hợp toàn sách"
	case ActionAwaitStoryResolution:
		state = "chờ xác định trạng thái truyện (--story=open|closed)"
	case ActionPublish:
		state = "đã tổng hợp xong, chờ phát hành trạng thái chính thức"
	}
	return "Phát hiện lần nhập chưa hoàn tất (" + state + "), gõ /import để khôi phục từ điểm dừng"
}

// checkImportPreconditions kiểm tra điều kiện tiên quyết cho lần nhập mới (RFC §12.1):
// không có thông tin tác phẩm sẵn có, chương đã hoàn thành hay PendingCommit đang dở. Ngữ nghĩa trộn tiểu thuyết sẵn có với văn bản ngoài không rõ ràng, phiên bản đầu từ chối thẳng.
func checkImportPreconditions(st *store.Store) error {
	book, err := st.Book.Load()
	if err != nil {
		return fmt.Errorf("đọc thông tin tác phẩm: %w", err)
	}
	if book != nil {
		return fmt.Errorf("đã có tác phẩm \"%s\", từ chối gộp tiểu thuyết bên ngoài vào sách không rỗng", book.Title)
	}
	prog, err := st.Progress.Load()
	if err != nil {
		return fmt.Errorf("đọc tiến độ: %w", err)
	}
	if prog != nil && len(prog.CompletedChapters) > 0 {
		return fmt.Errorf("đã có %d chương hoàn thành, từ chối gộp tiểu thuyết bên ngoài vào sách không rỗng", len(prog.CompletedChapters))
	}
	pending, err := st.Signals.LoadPendingCommit()
	if err != nil {
		return fmt.Errorf("đọc commit đang dở: %w", err)
	}
	if pending != nil {
		return fmt.Errorf("đang có commit chương dở dang, hãy hoàn tất hoặc dọn trước khi nhập")
	}
	return nil
}
