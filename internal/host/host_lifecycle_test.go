package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

func TestUpgradeProjectMigratesLegacyBook(t *testing.T) {
	dir := t.TempDir()
	st := storepkg.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	premise := "# 《Sổ Thọ Nguyên》\n\n## Xung đột cốt lõi\n\nPhàm nhân đổi thọ nguyên lấy linh tính, giằng xé giữa cầu sinh và giữ lấy nhân tính.\n\n## Mục tiêu nhân vật chính\n\nSống sót."
	if err := st.Outline.SavePremise(premise); err != nil {
		t.Fatalf("SavePremise: %v", err)
	}
	progress := []byte(`{"novel_name":"Sổ Thọ Nguyên"}`)
	if err := os.WriteFile(filepath.Join(dir, "meta", "progress.json"), progress, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := upgradeProject(st); err != nil {
		t.Fatalf("upgradeProject: %v", err)
	}
	book, err := st.Book.Load()
	if err != nil {
		t.Fatalf("Load book: %v", err)
	}
	if book == nil || book.Title != "Sổ Thọ Nguyên" || book.Synopsis != "Phàm nhân đổi thọ nguyên lấy linh tính, giằng xé giữa cầu sinh và giữ lấy nhân tính." {
		t.Fatalf("unexpected migrated book: %+v", book)
	}
	if checkpoint := st.Checkpoints.LatestByStep(domain.GlobalScope(), "book"); checkpoint == nil {
		t.Fatal("book checkpoint was not recorded")
	}
	version, err := st.LoadProjectFormatVersion()
	if err != nil || version != storepkg.CurrentProjectFormatVersion {
		t.Fatalf("format version = %d, err = %v", version, err)
	}
}

// Sách cũ có thể để trống novel_name: khi đó tên và giới thiệu phải lấy từ premise, không được chặn việc mở sách.
func TestUpgradeProjectLegacyBookWithoutNovelName(t *testing.T) {
	st := storepkg.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Outline.SavePremise("# Sổ Thọ Nguyên\n\n## Xung đột cốt lõi\n\nĐổi thọ nguyên lấy linh tính."); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Dir(), "meta", "progress.json"), []byte(`{"novel_name":""}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := upgradeProject(st); err != nil {
		t.Fatalf("upgradeProject: %v", err)
	}
	book, err := st.Book.Load()
	if err != nil || book == nil || book.Title != "Sổ Thọ Nguyên" || book.Synopsis != "Đổi thọ nguyên lấy linh tính." {
		t.Fatalf("Phải lấy tên và giới thiệu từ premise: %+v err=%v", book, err)
	}
}

func TestUpgradeProjectRepairsMissingV2ChapterRecord(t *testing.T) {
	dir := t.TempDir()
	st := storepkg.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProjectFormatVersion(storepkg.ChapterRecordProjectFormatVersion); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	facts := domain.ChapterFacts{
		Title: "Chương một", Summary: "Mở đầu sách cũ", KeyEvents: []string{"Lên đường"},
		HookType: "mystery", DominantStrand: "quest",
	}
	if err := st.Drafts.SaveDraft(1, "Chính văn lịch sử đã tiếp nhận"); err != nil {
		t.Fatal(err)
	}
	if err := st.Drafts.SaveFinalChapter(1, "Chính văn lịch sử đã tiếp nhận"); err != nil {
		t.Fatal(err)
	}
	if err := st.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter: 1, Title: facts.Title, Summary: facts.Summary, KeyEvents: facts.KeyEvents,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.StartChapter(1); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.MarkChapterComplete(1, 6, facts.HookType, facts.DominantStrand); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Checkpoints.AppendArtifact(domain.ChapterScope(1), "commit", "chapters/01.md"); err != nil {
		t.Fatal(err)
	}
	if err := upgradeProject(st); err != nil {
		t.Fatal(err)
	}
	version, err := st.LoadProjectFormatVersion()
	if err != nil || version != storepkg.CurrentProjectFormatVersion {
		t.Fatalf("format version = %d, err = %v", version, err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || record.Content != "Chính văn lịch sử đã tiếp nhận" {
		t.Fatalf("chapter record = %+v, err = %v", record, err)
	}
}

func TestInterventionStopsWhenPersistenceFails(t *testing.T) {
	dir := t.TempDir()
	st := storepkg.NewStore(dir)
	if err := st.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := st.RunMeta.Init("default", "test", "model"); err != nil {
		t.Fatalf("RunMeta.Init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta", "run.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &Host{store: st, events: make(chan Event, 4)}
	err := h.doIntervention("Sửa tính cách nhân vật chính", false)
	if err == nil || !strings.Contains(err.Error(), "lưu bền vững can thiệp thất bại") {
		t.Fatalf("expected persistence error, got %v", err)
	}
	// Steer công khai phải chờ tác vụ bất đồng bộ và trả đúng lỗi nghiệp vụ đó cho TUI; không được chỉ báo goroutine
	// khởi động thành công, nếu không giao diện mãi không nhận được thất bại thật.
	err = h.Steer("Sửa tính cách nhân vật chính")
	if err == nil || !strings.Contains(err.Error(), "lưu bền vững can thiệp thất bại") {
		t.Fatalf("Steer should return persistence error, got %v", err)
	}
}

func TestCloseWaitsForRegisteredAsyncWork(t *testing.T) {
	h := &Host{
		observer: &observer{},
		engine:   &engine{},
		events:   make(chan Event, 1),
		streamCh: make(chan string, 1),
		done:     make(chan struct{}, 1),
	}
	started := make(chan struct{})
	release := make(chan struct{})
	if !h.launchAsync(func() {
		close(started)
		<-release
	}) {
		t.Fatal("launchAsync unexpectedly refused")
	}
	<-started
	closed := make(chan struct{})
	go func() {
		h.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned before async work finished")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close did not return after async work finished")
	}
}

// Web bản cũ đổi tên sách chỉ sửa novel_name, không sửa premise; premise cũng có thể thiếu mục giới thiệu.
// Cả hai trường hợp đều phải nâng cấp được, lấy tên người dùng đã đặt.
func TestUpgradeProjectLegacyRenamedBook(t *testing.T) {
	for name, tc := range map[string]struct{ premise, synopsis string }{
		"đổi tên":        {"# Tên cũ\n\n## Xung đột cốt lõi\n\nMâu thuẫn chính.", "Mâu thuẫn chính."},
		"thiếu mục":      {"# Tên mới\n\n## Mục tiêu nhân vật chính\n\nSống sót.", "Tên mới"},
		"thiếu tiêu đề": {"Chỉ có văn bản.", "Tên mới"},
	} {
		t.Run(name, func(t *testing.T) {
			st := storepkg.NewStore(t.TempDir())
			if err := st.Init(); err != nil {
				t.Fatal(err)
			}
			if err := st.Outline.SavePremise(tc.premise); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(st.Dir(), "meta", "progress.json"), []byte(`{"novel_name":"Tên mới"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := upgradeProject(st); err != nil {
				t.Fatalf("upgradeProject: %v", err)
			}
			book, err := st.Book.Load()
			if err != nil || book == nil || book.Title != "Tên mới" || book.Synopsis != tc.synopsis {
				t.Fatalf("book = %+v err = %v", book, err)
			}
		})
	}
}
