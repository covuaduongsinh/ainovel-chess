package imp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/store"
)

// spyCommitter ghi số lần gọi Execute, dùng cho test đường lũy đẳng/khôi phục khi phát hành.
type spyCommitter struct{ calls int }

func (s *spyCommitter) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	s.calls++
	return json.RawMessage(`{}`), nil
}

func TestCheckFoundationConflictsNormalizesBookMetadata(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Book.Save(domain.BookMetadata{Title: "Sách thử", Synopsis: "Giới thiệu thử"}); err != nil {
		t.Fatal(err)
	}
	f := &Foundation{Book: domain.BookMetadata{Title: " Sách thử ", Synopsis: " Giới thiệu thử "}}
	if err := checkFoundationConflicts(st, f); err != nil {
		t.Fatalf("thông tin tác phẩm giống nhau sau chuẩn hóa không được xung đột: %v", err)
	}
}

// TestPublishChapterHandlesStalePendingCommit canh khôi phục tại cửa sổ crash khi phát hành: crash rơi
// giữa MarkChapterComplete và ClearPendingCommit sẽ còn sót pending_commit trỏ tới chương này.
// Chương đã xong nếu bị bỏ qua luôn sẽ né nhánh dọn của công cụ commit, Execute của chương sau từ chối bằng ErrToolConflict,
// lần nào chạy lại việc nhập cũng chết đúng chỗ đó: khi trúng phần sót vẫn phải đi qua đường lũy đẳng của công cụ một lần.
func TestPublishChapterHandlesStalePendingCommit(t *testing.T) {
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.StartChapter(1); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.MarkChapterComplete(1, 100, "mystery", "quest"); err != nil {
		t.Fatal(err)
	}
	f := ImportedChapterFacts{Chapter: 1, Summary: "s", CoreEvent: "c", HookType: "mystery", DominantStrand: "quest"}

	// Không còn sót: chương đã xong được bỏ qua không tốn gì, không gọi commit.
	spy := &spyCommitter{}
	if err := publishChapter(context.Background(), st, spy, 1, "Nội dung", f); err != nil {
		t.Fatalf("chương đã xong phải được bỏ qua lũy đẳng: %v", err)
	}
	if spy.calls != 0 {
		t.Fatalf("không còn sót thì không được gọi commit, được %d lần", spy.calls)
	}

	// Phần sót trỏ tới chương này: bắt buộc đi qua đường lũy đẳng của commit một lần để dọn xong.
	if err := st.Signals.SavePendingCommit(domain.PendingCommit{Chapter: 1}); err != nil {
		t.Fatal(err)
	}
	if err := publishChapter(context.Background(), st, spy, 1, "Nội dung", f); err != nil {
		t.Fatalf("đường dọn phần sót không được thất bại: %v", err)
	}
	if spy.calls != 1 {
		t.Fatalf("trúng phần sót phải gọi commit đúng một lần, được %d lần", spy.calls)
	}
}
