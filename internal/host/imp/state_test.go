package imp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

func mustLoadState(t *testing.T, w *Workspace) Facts {
	t.Helper()
	f, err := LoadState(w)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	return f
}

func TestNextActionChain(t *testing.T) {
	cases := []struct {
		name string
		f    Facts
		want Action
	}{
		{"rỗng", Facts{}, ActionIngest},
		{"đã lập workspace chờ phân tách", Facts{WorkspaceReady: true}, ActionSegment},
		{"đã phân tách chờ xác nhận", Facts{WorkspaceReady: true, Segmented: true}, ActionAwaitConfirmation},
		{"đã xác nhận chờ phân tích", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3}, ActionAnalyze},
		{"phân tích chưa đủ", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3, AnalyzedChapters: 2}, ActionAnalyze},
		{"phân tích đủ chờ tổng hợp", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3, AnalyzedChapters: 3}, ActionSynthesize},
		{"tổng hợp xong uncertain chờ phán quyết", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3, AnalyzedChapters: 3, Synthesized: true, StoryUncertain: true}, ActionAwaitStoryResolution},
		{"uncertain đã phán quyết chờ phát hành", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3, AnalyzedChapters: 3, Synthesized: true, StoryUncertain: true, StoryResolved: true}, ActionPublish},
		{"trạng thái rõ chờ phát hành", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3, AnalyzedChapters: 3, Synthesized: true}, ActionPublish},
		{"khớp toàn bộ", Facts{WorkspaceReady: true, Segmented: true, Confirmed: true, ExpectedChapters: 3, AnalyzedChapters: 3, Synthesized: true, Published: true}, ActionDone},
		{"trạng thái cuối đã phát hành bỏ qua thượng nguồn cũ", Facts{Published: true}, ActionDone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := NextAction(c.f)
			if got != c.want {
				t.Fatalf("NextAction=%s want=%s", got, c.want)
			}
			// Không đổi với cùng một bản chụp sự thật.
			if NextAction(c.f) != got {
				t.Fatal("NextAction không ổn định với cùng Facts")
			}
		})
	}
}

func TestLoadStateReflectsWorkspace(t *testing.T) {
	book := t.TempDir()
	// Chưa lập workspace: không hoạt động → ingest.
	w := OpenWorkspace(book)
	if NextAction(mustLoadState(t, w)) != ActionIngest {
		t.Fatal("sách rỗng phải ingest trước")
	}
	// Sau khi lập: workspace ready, chưa phân tách → segment.
	src := filepath.Join(book, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, _, err := Ingest(book, src, Intent{})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	f := mustLoadState(t, ws)
	if !f.WorkspaceReady || f.Segmented {
		t.Fatalf("sự thật sau khi lập workspace không khớp: %+v", f)
	}
	if NextAction(f) != ActionSegment {
		t.Fatal("sau khi lập workspace phải segment")
	}
}

func TestLoadStateReportsCorruptArtifact(t *testing.T) {
	book := t.TempDir()
	src := filepath.Join(book, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, _, err := Ingest(book, src, Intent{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.writeAtomic(fileSegmentation, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(ws); err == nil || !strings.Contains(err.Error(), "artifact phân tách") {
		t.Fatalf("artifact hỏng không được giả dạng chưa phân tách: %v", err)
	}
}

func TestIngestSnapshotConsistent(t *testing.T) {
	book := t.TempDir()
	src := filepath.Join(book, "book.txt")
	content := "Chương 1\r\nNội dung một\r\n\r\nChương 2\r\nNội dung hai"
	if err := os.WriteFile(src, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, m, err := Ingest(book, src, Intent{})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if m.Encoding != encodingUTF8 || m.SourceName != "book.txt" {
		t.Fatalf("manifest không khớp: %+v", m)
	}
	snap, err := ws.LoadSource()
	if err != nil {
		t.Fatal(err)
	}
	// Bản chụp nguồn phải đã chuẩn hóa, và digest khớp manifest.
	if string(snap) != "Chương 1\nNội dung một\n\nChương 2\nNội dung hai" {
		t.Fatalf("bản chụp nguồn chưa chuẩn hóa: %q", snap)
	}
	if Digest(snap) != m.NormalizedSHA256 {
		t.Fatal("digest bản chụp nguồn không khớp manifest")
	}
}

// TestGuidanceChangeInvalidatesSegmentation canh §18.3: chỉ dẫn phân tách là đầu vào ngữ nghĩa của segmentation,
// chỉ dẫn đổi làm phân tách cũ (và toàn bộ hạ nguồn) tự mất khớp rồi làm lại, không cần quy tắc vô hiệu thủ công.
func TestGuidanceChangeInvalidatesSegmentation(t *testing.T) {
	book := t.TempDir()
	src := filepath.Join(book, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, _, err := Ingest(book, src, Intent{})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	norm, err := ws.LoadSource()
	if err != nil {
		t.Fatal(err)
	}
	seg := Segmentation{Chapters: []ChapterSpan{{Number: 1, Title: "Chương 1", Start: 0, End: len(norm)}}}
	if err := writeArtifact(ws, fileSegmentation, segmentInputDigest(Digest(norm), "", segmentPromptVersion), seg); err != nil {
		t.Fatal(err)
	}
	if !mustLoadState(t, ws).Segmented {
		t.Fatal("không có chỉ dẫn thì phân tách phải còn hiệu lực")
	}
	if err := ws.writeAtomic(fileGuidance, []byte("màn chuyển cảnh cũng là chương độc lập")); err != nil {
		t.Fatal(err)
	}
	if mustLoadState(t, ws).Segmented {
		t.Fatal("chỉ dẫn đổi thì phân tách cũ phải mất hiệu lực (cần nhận diện lại)")
	}
}

// TestResumeSummary canh lời nhắc khởi động §18.2: không có workspace thì trả rỗng; dừng giữa chừng thì mô tả theo giai đoạn,
// để người dùng không phải đợi tới khi việc sáng tác bị cổng chặn mới phát hiện sách kẹt giữa chừng.
func TestResumeSummary(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if got := ResumeSummary(st); got != "" {
		t.Fatalf("không có workspace nhập phải trả rỗng, được %q", got)
	}
	src := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, _, err := Ingest(dir, src, Intent{})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if got := ResumeSummary(st); !strings.Contains(got, "chưa phân tách xong") {
		t.Fatalf("vừa lập workspace phải nhắc chưa phân tách xong, được %q", got)
	}
	// Phân tách + xác nhận sẵn sàng, phân tích 0/1 → nhắc tiến độ phân tích.
	norm, _ := ws.LoadSource()
	seg := Segmentation{Chapters: []ChapterSpan{{Number: 1, Title: "Chương 1", Start: 0, End: len(norm)}}}
	if err := writeArtifact(ws, fileSegmentation, segmentInputDigest(Digest(norm), "", segmentPromptVersion), seg); err != nil {
		t.Fatal(err)
	}
	raw, _ := ws.readBytes(fileSegmentation)
	if err := writeArtifact(ws, fileConfirmation, Digest(raw), Confirmation{Method: confirmMethodAuto, Chapters: 1}); err != nil {
		t.Fatal(err)
	}
	if got := ResumeSummary(st); !strings.Contains(got, "đã phân tích 0/1 chương") {
		t.Fatalf("phải nhắc tiến độ phân tích, được %q", got)
	}
}

// TestResumeStatusPublishedIsTerminal canh trạng thái cuối đã phát hành (sự cố thực tế): sách đã phát hành đầy đủ rồi,
// nâng segmentPromptVersion làm artifact phân tách của workspace bị cũ, ResumeStatus không được vì vậy mà phán sách về
// "đang nhập dở": nếu không, cổng chặn xuyên khởi động lại của startEngine sẽ vĩnh viễn từ chối viết tiếp sách đã phát hành.
func TestResumeStatusPublishedIsTerminal(t *testing.T) {
	dir := t.TempDir()
	st := store.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "book.txt")
	if err := os.WriteFile(src, []byte("Chương 1\nNội dung\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, _, err := Ingest(dir, src, Intent{})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	norm, _ := ws.LoadSource()
	// Ghi phân tách bằng số phiên bản cũ: mô phỏng digest mất khớp do nâng prompt sau khi phát hành.
	seg := Segmentation{Chapters: []ChapterSpan{{Number: 1, Title: "Chương 1", Start: 0, End: len(norm)}}}
	if err := writeArtifact(ws, fileSegmentation, segmentInputDigest(Digest(norm), "", "seg-v0"), seg); err != nil {
		t.Fatal(err)
	}
	// Chưa phát hành + phân tách cũ: vẫn là nhập dở, cổng phải chặn.
	if active, done, err := ResumeStatus(st); err != nil || !active || done {
		t.Fatalf("workspace cũ chưa phát hành phải bị phán là chưa xong (active=%v done=%v)", active, done)
	}
	// Kho chính thức đã ghi đủ theo phân tách đó → đối soát phát hành đạt, trạng thái cuối không bị thượng nguồn cũ ảnh hưởng.
	if err := st.Book.Save(domain.BookMetadata{Title: "Sách thử", Synopsis: "Giới thiệu thử"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Outline.SavePremise("Tiền đề"); err != nil {
		t.Fatal(err)
	}
	if err := st.Outline.SaveOutline([]domain.OutlineEntry{{Chapter: 1, Title: "Chương 1"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Save(&domain.Progress{CompletedChapters: []int{1}}); err != nil {
		t.Fatal(err)
	}
	if active, done, err := ResumeStatus(st); err != nil || !active || !done {
		t.Fatalf("sách đã phát hành phải được phán là nhập xong (active=%v done=%v)", active, done)
	}
	if got := ResumeSummary(st); got != "" {
		t.Fatalf("sách đã phát hành không được nhắc nhập chưa xong, được %q", got)
	}
}

func TestImportPreconditions(t *testing.T) {
	// Sách rỗng thì qua.
	empty := store.NewStore(t.TempDir())
	if err := checkImportPreconditions(empty); err != nil {
		t.Fatalf("sách rỗng phải qua kiểm tra tiền đề: %v", err)
	}
	// Có chương hoàn thành thì bị từ chối.
	nonEmpty := store.NewStore(t.TempDir())
	if err := nonEmpty.Progress.Save(&domain.Progress{CompletedChapters: []int{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if err := checkImportPreconditions(nonEmpty); err == nil {
		t.Fatal("sách không rỗng phải bị từ chối nhập")
	}
	withBook := store.NewStore(t.TempDir())
	if err := withBook.Book.Save(domain.BookMetadata{Title: "Tác phẩm sẵn có", Synopsis: "Giới thiệu sẵn có"}); err != nil {
		t.Fatal(err)
	}
	if err := checkImportPreconditions(withBook); err == nil {
		t.Fatal("đã có thông tin tác phẩm thì phải bị từ chối nhập")
	}
}
